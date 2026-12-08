package glance

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestMCPAuthLocalVsExternal(t *testing.T) {
	t.Setenv("MCP_TOKEN", "super-secret-token")

	cases := []struct {
		name       string
		remoteAddr string
		host       string
		xff        string
		xRealIP    string
		cfIP       string
		authHeader string
		wantAllow  bool
	}{
		{"loopback no token", "127.0.0.1:12345", "127.0.0.1:8082", "", "", "", "", true},
		{"LAN 192.168 no token", "192.168.1.50:54321", "192.168.1.105:8082", "", "", "", "", true},
		{"LAN 10.x no token", "10.0.0.5:11111", "192.168.1.105:8082", "", "", "", "", true},
		{"proxied LAN via XFF no token", "127.0.0.1:443", "glance.local", "192.168.1.25", "", "", "", true},
		{"external direct no token", "8.8.8.8:12345", "192.168.1.105:8082", "", "", "", "", false},
		{"proxied external via XFF no token", "127.0.0.1:443", "glance.local", "203.0.113.10, 127.0.0.1", "", "", "", false},
		{"spoofed XFF 127.0.0.1 with CF-Connecting-IP", "192.168.1.113:443", "todo.szczurek.priv.pl", "127.0.0.1", "", "1.2.3.4", "", false},
		{"spoofed XFF 192.168.1.5 with CF-Connecting-IP", "192.168.1.113:443", "todo.szczurek.priv.pl", "192.168.1.5", "", "1.2.3.4", "", false},
		{"spoofed XFF 127.0.0.1 with public tail", "192.168.1.113:443", "glance.local", "127.0.0.1, 203.0.113.10", "", "", "", false},
		{"spoofed XFF 192.168.1.5 with public middle", "192.168.1.113:443", "glance.local", "192.168.1.5, 203.0.113.10, 192.168.1.113", "", "", "", false},
		{"spoofed XFF 127.0.0.1 with X-Real-IP public", "192.168.1.113:443", "glance.local", "127.0.0.1", "1.2.3.4", "", "", false},
		{"spoofed XFF 127.0.0.1 with external Host", "192.168.1.113:443", "todo.szczurek.priv.pl", "127.0.0.1", "", "", "", false},
		{"spoofed XFF 192.168.1.5 with external Host", "192.168.1.113:443", "todo.szczurek.priv.pl", "192.168.1.5", "", "", "", false},
		{"CF-Connecting-IP private still requires token", "192.168.1.113:443", "glance.local", "", "", "127.0.0.1", "", false},
		{"public RemoteAddr with spoofed local headers", "8.8.8.8:12345", "glance.local", "127.0.0.1", "127.0.0.1", "127.0.0.1", "", false},
		{"proxied external wrong token", "192.168.1.113:443", "todo.szczurek.priv.pl", "127.0.0.1, 203.0.113.10", "203.0.113.10", "203.0.113.10", "Bearer wrong", false},
		{"proxied external valid token", "192.168.1.113:443", "todo.szczurek.priv.pl", "127.0.0.1, 203.0.113.10", "203.0.113.10", "203.0.113.10", "Bearer super-secret-token", true},
		{"external direct valid token", "198.51.100.7:9999", "todo.szczurek.priv.pl", "", "", "", "Bearer super-secret-token", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			req.RemoteAddr = tc.remoteAddr
			if tc.host != "" {
				req.Host = tc.host
			}
			if tc.xff != "" {
				req.Header.Set("X-Forwarded-For", tc.xff)
			}
			if tc.xRealIP != "" {
				req.Header.Set("X-Real-IP", tc.xRealIP)
			}
			if tc.cfIP != "" {
				req.Header.Set("CF-Connecting-IP", tc.cfIP)
			}
			if tc.authHeader != "" {
				req.Header.Set("Authorization", tc.authHeader)
			}
			got := authorizeMCPRequest(req)
			if got != tc.wantAllow {
				t.Errorf("authorizeMCPRequest() = %v, want %v", got, tc.wantAllow)
			}
		})
	}
}

func TestExtractClientIP(t *testing.T) {
	cases := []struct {
		name       string
		remoteAddr string
		cfIP       string
		xRealIP    string
		xff        string
		wantIP     string
	}{
		{
			name:       "prefers CF-Connecting-IP over X-Real-IP and spoofed XFF",
			remoteAddr: "192.168.1.113:443",
			cfIP:       "1.2.3.4",
			xRealIP:    "5.6.7.8",
			xff:        "127.0.0.1, 9.9.9.9",
			wantIP:     "1.2.3.4",
		},
		{
			name:       "prefers X-Real-IP over spoofed XFF when no CF header",
			remoteAddr: "192.168.1.113:443",
			xRealIP:    "5.6.7.8",
			xff:        "127.0.0.1, 9.9.9.9",
			wantIP:     "5.6.7.8",
		},
		{
			name:       "uses rightmost non-private IP in XFF",
			remoteAddr: "192.168.1.113:443",
			xff:        "127.0.0.1, 198.51.100.1, 203.0.113.10, 192.168.1.113",
			wantIP:     "203.0.113.10",
		},
		{
			name:       "ignores forwarding headers from public RemoteAddr",
			remoteAddr: "198.51.100.42:5555",
			cfIP:       "127.0.0.1",
			xRealIP:    "127.0.0.1",
			xff:        "127.0.0.1",
			wantIP:     "198.51.100.42",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			req.RemoteAddr = tc.remoteAddr
			if tc.cfIP != "" {
				req.Header.Set("CF-Connecting-IP", tc.cfIP)
			}
			if tc.xRealIP != "" {
				req.Header.Set("X-Real-IP", tc.xRealIP)
			}
			if tc.xff != "" {
				req.Header.Set("X-Forwarded-For", tc.xff)
			}
			if got := clientIPString(req); got != tc.wantIP {
				t.Errorf("clientIPString() = %q, want %q", got, tc.wantIP)
			}
		})
	}
}

func TestMCPSecurityLogging(t *testing.T) {
	const secretToken = "very-secret-mcp-token-xyz"
	const wrongToken = "wrong-secret-attempt-999"
	t.Setenv("MCP_TOKEN", secretToken)

	var logBuf bytes.Buffer
	prevLogger := mcpLogger
	mcpLogger = slog.New(slog.NewJSONHandler(&logBuf, nil))
	t.Cleanup(func() {
		mcpLogger = prevLogger
	})

	app := &application{
		configPath: filepath.Join(t.TempDir(), "glance.yml"),
	}
	app.todos = newTodoStore(app.configPath)

	parseLastLog := func(t *testing.T) map[string]any {
		t.Helper()
		lines := strings.Split(strings.TrimSpace(logBuf.String()), "\n")
		if len(lines) == 0 || lines[len(lines)-1] == "" {
			t.Fatalf("expected JSON log line, got empty buffer")
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(lines[len(lines)-1]), &entry); err != nil {
			t.Fatalf("failed to parse JSON log line %q: %v", lines[len(lines)-1], err)
		}
		return entry
	}

	// 1. Spoofed XFF + CF-Connecting-IP without token -> 401 + mcp.auth_failed (missing_token)
	logBuf.Reset()
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.RemoteAddr = "192.168.1.113:45678"
	req.Host = "todo.szczurek.priv.pl"
	req.Header.Set("X-Forwarded-For", "127.0.0.1")
	req.Header.Set("CF-Connecting-IP", "1.2.3.4")
	req.Header.Set("CF-IPCountry", "PL")
	req.Header.Set("User-Agent", "test-scanner/1.0")
	rr := httptest.NewRecorder()
	app.handleMCPRequest(rr, req)

	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rr.Code)
	}
	entry := parseLastLog(t)
	if entry["msg"] != "mcp.auth_failed" || entry["level"] != "WARN" {
		t.Fatalf("unexpected log entry: %+v", entry)
	}
	if entry["client_ip"] != "1.2.3.4" || entry["cf_country"] != "PL" || entry["host"] != "todo.szczurek.priv.pl" || entry["method"] != "POST" || entry["user_agent"] != "test-scanner/1.0" || entry["reason"] != "missing_token" {
		t.Fatalf("unexpected auth_failed fields: %+v", entry)
	}

	// 2. Invalid token -> 401 + mcp.auth_failed (invalid_token), never logs token values
	logBuf.Reset()
	req = httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.RemoteAddr = "192.168.1.113:45678"
	req.Host = "todo.szczurek.priv.pl"
	req.Header.Set("CF-Connecting-IP", "1.2.3.4")
	req.Header.Set("Authorization", "Bearer "+wrongToken)
	rr = httptest.NewRecorder()
	app.handleMCPRequest(rr, req)

	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rr.Code)
	}
	entry = parseLastLog(t)
	if entry["msg"] != "mcp.auth_failed" || entry["reason"] != "invalid_token" {
		t.Fatalf("unexpected invalid_token log: %+v", entry)
	}
	if strings.Contains(logBuf.String(), secretToken) || strings.Contains(logBuf.String(), wrongToken) || strings.Contains(logBuf.String(), "Bearer ") {
		t.Fatalf("log leaked sensitive auth data: %s", logBuf.String())
	}

	// 3. Authorized external tools/call -> 200 + mcp.request (INFO) with auth_mode=token & tool_name
	logBuf.Reset()
	req = httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"todo_list","arguments":{}}}`))
	req.RemoteAddr = "192.168.1.113:45678"
	req.Host = "todo.szczurek.priv.pl"
	req.Header.Set("CF-Connecting-IP", "203.0.113.55")
	req.Header.Set("Authorization", "Bearer "+secretToken)
	rr = httptest.NewRecorder()
	app.handleMCPRequest(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	entry = parseLastLog(t)
	if entry["msg"] != "mcp.request" || entry["level"] != "INFO" {
		t.Fatalf("unexpected mcp.request entry: %+v", entry)
	}
	if entry["client_ip"] != "203.0.113.55" || entry["auth_mode"] != "token" || entry["rpc_method"] != "tools/call" || entry["tool_name"] != "todo_list" || entry["status_code"] != float64(http.StatusOK) {
		t.Fatalf("unexpected mcp.request fields: %+v", entry)
	}
	if _, ok := entry["duration_ms"]; !ok {
		t.Fatalf("expected duration_ms in mcp.request log: %+v", entry)
	}
	if strings.Contains(logBuf.String(), secretToken) || strings.Contains(logBuf.String(), "Bearer ") {
		t.Fatalf("log leaked MCP_TOKEN: %s", logBuf.String())
	}

	// 4. Local LAN request -> 200 + mcp.request (auth_mode=local_lan)
	logBuf.Reset()
	req = httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":3,"method":"ping"}`))
	req.RemoteAddr = "192.168.1.50:5000"
	req.Host = "192.168.1.105:8082"
	rr = httptest.NewRecorder()
	app.handleMCPRequest(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
	entry = parseLastLog(t)
	if entry["msg"] != "mcp.request" || entry["auth_mode"] != "local_lan" || entry["rpc_method"] != "ping" {
		t.Fatalf("unexpected local_lan mcp.request log: %+v", entry)
	}

	// 5. Invalid JSON -> 400 + mcp.invalid_request (WARN)
	logBuf.Reset()
	req = httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(`{not-json`))
	req.RemoteAddr = "192.168.1.50:5000"
	req.Host = "192.168.1.105:8082"
	rr = httptest.NewRecorder()
	app.handleMCPRequest(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rr.Code)
	}
	entry = parseLastLog(t)
	if entry["msg"] != "mcp.invalid_request" || entry["level"] != "WARN" || entry["client_ip"] != "192.168.1.50" || entry["method"] != "POST" || entry["reason"] != "invalid_json" {
		t.Fatalf("unexpected invalid_request log: %+v", entry)
	}

	// 6. Disallowed HTTP method (GET) -> 405 + mcp.invalid_request (WARN)
	logBuf.Reset()
	req = httptest.NewRequest(http.MethodGet, "/mcp", nil)
	req.RemoteAddr = "192.168.1.50:5000"
	req.Host = "192.168.1.105:8082"
	rr = httptest.NewRecorder()
	app.handleMCPRequest(rr, req)

	if rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", rr.Code)
	}
	entry = parseLastLog(t)
	if entry["msg"] != "mcp.invalid_request" || entry["level"] != "WARN" || entry["method"] != "GET" || entry["reason"] != "method_not_allowed" {
		t.Fatalf("unexpected method_not_allowed log: %+v", entry)
	}
}

func TestMCPTodoToolsEndToEnd(t *testing.T) {
	tmpDir := t.TempDir()
	app := &application{
		configPath: filepath.Join(tmpDir, "glance.yml"),
	}
	app.todos = newTodoStore(app.configPath)

	callMCP := func(body string, remoteAddr, auth string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(body))
		req.RemoteAddr = remoteAddr
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		rr := httptest.NewRecorder()
		app.handleMCPRequest(rr, req)
		return rr
	}

	// 1. Initialize from LAN without token
	rr := callMCP(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`, "192.168.1.10:5000", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("initialize status = %d, body = %s", rr.Code, rr.Body.String())
	}

	// 2. tools/list
	rr = callMCP(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, "127.0.0.1:5000", "")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "todo_add") {
		t.Fatalf("tools/list failed: %d %s", rr.Code, rr.Body.String())
	}

	// 3. todo_add
	rr = callMCP(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"todo_add","arguments":{"items":["Kupić mleko","Zrobić backup"]}}}`, "127.0.0.1:5000", "")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "Kupić mleko") {
		t.Fatalf("todo_add failed: %d %s", rr.Code, rr.Body.String())
	}

	// 4. todo_toggle by text match
	rr = callMCP(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"todo_toggle","arguments":{"text":"mleko","checked":true}}}`, "127.0.0.1:5000", "")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"checked\": true`) {
		t.Fatalf("todo_toggle failed: %d %s", rr.Code, rr.Body.String())
	}

	// 5. todo_list pending only
	rr = callMCP(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"todo_list","arguments":{"filter":"pending"}}}`, "127.0.0.1:5000", "")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "Zrobić backup") || strings.Contains(rr.Body.String(), "Kupić mleko") {
		t.Fatalf("todo_list pending failed: %d %s", rr.Code, rr.Body.String())
	}

	// 6. todo_clear_completed
	rr = callMCP(`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"todo_clear_completed","arguments":{}}}`, "127.0.0.1:5000", "")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"cleared\": 1`) {
		t.Fatalf("todo_clear_completed failed: %d %s", rr.Code, rr.Body.String())
	}

	// 7. Verify REST API sees the remaining item
	restReq := httptest.NewRequest(http.MethodGet, "/api/todos", nil)
	restRR := httptest.NewRecorder()
	app.handleGetTodosRequest(restRR, restReq)
	var restResp struct {
		Items []todoItem `json:"items"`
	}
	if err := json.Unmarshal(restRR.Body.Bytes(), &restResp); err != nil {
		t.Fatalf("unmarshal REST response: %v", err)
	}
	if len(restResp.Items) != 1 || restResp.Items[0].Text != "Zrobić backup" {
		t.Fatalf("unexpected REST items: %+v", restResp.Items)
	}

	// 8. External request without token must be rejected
	t.Setenv("MCP_TOKEN", "my-token")
	rr = callMCP(`{"jsonrpc":"2.0","id":7,"method":"tools/list"}`, "203.0.113.9:5000", "")
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for external without token, got %d", rr.Code)
	}
}

func TestMCPCalendarTools(t *testing.T) {
	sampleICS := "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:ev-1\r\n" +
		"DTSTART;TZID=Europe/Warsaw:20261202T184000\r\n" +
		"DTEND;TZID=Europe/Warsaw:20261202T191000\r\n" +
		"SUMMARY:Stomatolog\r\n" +
		"LOCATION:Krakow\r\n" +
		"END:VEVENT\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:ev-2\r\n" +
		"DTSTART;VALUE=DATE:20261203\r\n" +
		"DTEND;VALUE=DATE:20261204\r\n" +
		"SUMMARY:Wymien filtry\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"

	icsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(sampleICS))
	}))
	defer icsServer.Close()

	app := &application{
		configPath: filepath.Join(t.TempDir(), "glance.yml"),
		widgetByID: map[uint64]widget{
			1: &googleCalendarWidget{
				ICalURL:  icsServer.URL,
				Timezone: "Europe/Warsaw",
			},
		},
	}

	callMCP := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(body))
		req.RemoteAddr = "127.0.0.1:5000"
		rr := httptest.NewRecorder()
		app.handleMCPRequest(rr, req)
		return rr
	}

	// Verify tools/list exposes calendar_events and calendar_search
	rr := callMCP(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "calendar_events") || !strings.Contains(rr.Body.String(), "calendar_search") {
		t.Fatalf("tools/list missing calendar tools: %d %s", rr.Code, rr.Body.String())
	}

	// Fetch custom date range 2026-12-02 .. 2026-12-03
	rr = callMCP(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"calendar_events","arguments":{"from":"2026-12-02","to":"2026-12-03"}}}`)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "Stomatolog") || !strings.Contains(rr.Body.String(), "Wymien filtry") {
		t.Fatalf("calendar_events failed: %d %s", rr.Code, rr.Body.String())
	}

	// Search by keyword
	rr = callMCP(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"calendar_search","arguments":{"query":"stomatolog","days_back":365,"days_ahead":365}}}`)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "Krakow") {
		t.Fatalf("calendar_search failed: %d %s", rr.Code, rr.Body.String())
	}
}
