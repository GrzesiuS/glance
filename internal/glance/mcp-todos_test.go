package glance

import (
	"bytes"
	"encoding/json"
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
		xff        string
		authHeader string
		wantAllow  bool
	}{
		{"loopback no token", "127.0.0.1:12345", "", "", true},
		{"LAN 192.168 no token", "192.168.1.50:54321", "", "", true},
		{"LAN 10.x no token", "10.0.0.5:11111", "", "", true},
		{"proxied LAN via XFF no token", "127.0.0.1:443", "192.168.1.25", "", true},
		{"external direct no token", "8.8.8.8:12345", "", "", false},
		{"proxied external via XFF no token", "127.0.0.1:443", "203.0.113.10, 127.0.0.1", "", false},
		{"proxied external wrong token", "127.0.0.1:443", "203.0.113.10", "Bearer wrong", false},
		{"proxied external valid token", "127.0.0.1:443", "203.0.113.10", "Bearer super-secret-token", true},
		{"external direct valid token", "198.51.100.7:9999", "", "Bearer super-secret-token", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			req.RemoteAddr = tc.remoteAddr
			if tc.xff != "" {
				req.Header.Set("X-Forwarded-For", tc.xff)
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
