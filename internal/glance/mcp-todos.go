package glance

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

const externalMCPHost = "todo.szczurek.priv.pl"

var mcpLogger = slog.New(slog.NewJSONHandler(os.Stdout, nil))

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

func isPrivateOrLocalIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

func parseHeaderIP(raw string) net.IP {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	}
	return net.ParseIP(strings.Trim(s, "[]"))
}

func isExternalMCPHost(hostHeader string) bool {
	host := strings.TrimSpace(hostHeader)
	if host == "" {
		return false
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
	return host == externalMCPHost
}

func extractClientIP(r *http.Request) net.IP {
	remoteIP := parseHeaderIP(r.RemoteAddr)

	// If request arrived from a trusted local/private reverse proxy (e.g. Caddy),
	// prefer CF-Connecting-IP, then X-Real-IP, then the rightmost non-private IP
	// in X-Forwarded-For (never parts[0], which is attacker-spoofable).
	if isPrivateOrLocalIP(remoteIP) {
		if cfIP := parseHeaderIP(r.Header.Get("CF-Connecting-IP")); cfIP != nil {
			return cfIP
		}
		if realIP := parseHeaderIP(r.Header.Get("X-Real-IP")); realIP != nil {
			return realIP
		}
		if xffValues := r.Header.Values("X-Forwarded-For"); len(xffValues) > 0 {
			joined := strings.Join(xffValues, ",")
			parts := strings.Split(joined, ",")
			var rightmostPrivate net.IP
			for i := len(parts) - 1; i >= 0; i-- {
				ip := parseHeaderIP(parts[i])
				if ip == nil {
					continue
				}
				if !isPrivateOrLocalIP(ip) {
					return ip
				}
				if rightmostPrivate == nil {
					rightmostPrivate = ip
				}
			}
			if rightmostPrivate != nil {
				return rightmostPrivate
			}
		}
	}

	return remoteIP
}

func clientIPString(r *http.Request) string {
	if ip := extractClientIP(r); ip != nil {
		return ip.String()
	}
	return ""
}

func isLocalNetworkRequest(r *http.Request) bool {
	remoteIP := parseHeaderIP(r.RemoteAddr)
	if !isPrivateOrLocalIP(remoteIP) {
		return false
	}

	if isExternalMCPHost(r.Host) {
		return false
	}

	if strings.TrimSpace(r.Header.Get("CF-Connecting-IP")) != "" {
		return false
	}

	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		if ip := parseHeaderIP(xri); !isPrivateOrLocalIP(ip) {
			return false
		}
	}

	if xffValues := r.Header.Values("X-Forwarded-For"); len(xffValues) > 0 {
		joined := strings.Join(xffValues, ",")
		for _, part := range strings.Split(joined, ",") {
			trimmed := strings.TrimSpace(part)
			if trimmed == "" {
				continue
			}
			if ip := parseHeaderIP(trimmed); !isPrivateOrLocalIP(ip) {
				return false
			}
		}
	}

	return isPrivateOrLocalIP(extractClientIP(r))
}

func extractProvidedMCPToken(r *http.Request) (token string, authPresent bool) {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if auth != "" {
		if len(auth) >= 6 && strings.EqualFold(auth[:6], "Bearer") {
			rest := strings.TrimSpace(auth[6:])
			if rest == "" {
				return "", false
			}
			if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
				return strings.TrimSpace(auth[7:]), true
			}
		}
		return "", true
	}

	if hdr := strings.TrimSpace(r.Header.Get("X-MCP-Token")); hdr != "" {
		return hdr, true
	}

	return "", false
}

func isValidMCPToken(r *http.Request, expectedToken string) bool {
	expectedToken = strings.TrimSpace(expectedToken)
	if expectedToken == "" {
		return false
	}

	provided, _ := extractProvidedMCPToken(r)
	if provided == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(expectedToken)) == 1
}

func authorizeMCPRequestWithReason(r *http.Request) (allowed bool, authMode string, failReason string) {
	if isLocalNetworkRequest(r) {
		return true, "local_lan", ""
	}

	provided, authPresent := extractProvidedMCPToken(r)
	if !authPresent {
		return false, "", "missing_token"
	}

	expectedToken := strings.TrimSpace(os.Getenv("MCP_TOKEN"))
	if expectedToken == "" || provided == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(expectedToken)) != 1 {
		return false, "", "invalid_token"
	}

	return true, "token", ""
}

func authorizeMCPRequest(r *http.Request) bool {
	allowed, _, _ := authorizeMCPRequestWithReason(r)
	return allowed
}

func (a *application) handleMCPRequest(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	clientIP := clientIPString(r)

	allowed, authMode, failReason := authorizeMCPRequestWithReason(r)
	if !allowed {
		mcpLogger.Warn("mcp.auth_failed",
			"client_ip", clientIP,
			"cf_country", strings.TrimSpace(r.Header.Get("CF-IPCountry")),
			"host", r.Host,
			"method", r.Method,
			"user_agent", r.UserAgent(),
			"reason", failReason,
		)
		w.Header().Set("WWW-Authenticate", `Bearer realm="glance-mcp"`)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"error": map[string]any{
				"code":    -32001,
				"message": "Unauthorized: valid Bearer token (MCP_TOKEN) is required for requests outside the local network",
			},
		})
		return
	}

	logRequest := func(rpcMethod, toolName string, statusCode int) {
		attrs := []any{
			"client_ip", clientIP,
			"auth_mode", authMode,
			"rpc_method", rpcMethod,
		}
		if toolName != "" {
			attrs = append(attrs, "tool_name", toolName)
		}
		attrs = append(attrs,
			"status_code", statusCode,
			"duration_ms", time.Since(start).Milliseconds(),
		)
		mcpLogger.Info("mcp.request", attrs...)
	}

	switch r.Method {
	case http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
		logRequest("DELETE", "", http.StatusNoContent)
		return
	case http.MethodGet:
		mcpLogger.Warn("mcp.invalid_request",
			"client_ip", clientIP,
			"method", r.Method,
			"reason", "method_not_allowed",
		)
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "Method Not Allowed: use POST for MCP JSON-RPC requests", http.StatusMethodNotAllowed)
		return
	case http.MethodPost:
		// handled below
	default:
		mcpLogger.Warn("mcp.invalid_request",
			"client_ip", clientIP,
			"method", r.Method,
			"reason", "method_not_allowed",
		)
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	var req jsonRPCRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		mcpLogger.Warn("mcp.invalid_request",
			"client_ip", clientIP,
			"method", r.Method,
			"reason", "invalid_json",
		)
		writeJSONRPC(w, http.StatusBadRequest, jsonRPCResponse{
			JSONRPC: "2.0",
			Error:   &jsonRPCError{Code: -32700, Message: "Parse error: invalid JSON"},
		})
		return
	}

	if req.JSONRPC != "" && req.JSONRPC != "2.0" {
		mcpLogger.Warn("mcp.invalid_request",
			"client_ip", clientIP,
			"method", r.Method,
			"reason", "invalid_jsonrpc_version",
		)
		writeJSONRPC(w, http.StatusBadRequest, jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonRPCError{Code: -32600, Message: "Invalid Request: jsonrpc must be 2.0"},
		})
		return
	}

	// JSON-RPC notifications have no id and expect 202 Accepted
	if strings.HasPrefix(req.Method, "notifications/") || len(req.ID) == 0 || string(req.ID) == "null" {
		w.WriteHeader(http.StatusAccepted)
		logRequest(req.Method, "", http.StatusAccepted)
		return
	}

	switch req.Method {
	case "initialize":
		var initParams struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &initParams)
		proto := initParams.ProtocolVersion
		if proto == "" {
			proto = "2025-03-26"
		}
		writeJSONRPC(w, http.StatusOK, jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": proto,
				"capabilities": map[string]any{
					"tools": map[string]any{
						"listChanged": false,
					},
				},
				"serverInfo": map[string]any{
					"name":    "glance-todo",
					"version": "1.0.0",
				},
			},
		})
		logRequest(req.Method, "", http.StatusOK)

	case "ping":
		writeJSONRPC(w, http.StatusOK, jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		})
		logRequest(req.Method, "", http.StatusOK)

	case "tools/list":
		tools := append(mcpTodoToolsDefinition(), mcpCalendarToolsDefinition()...)
		writeJSONRPC(w, http.StatusOK, jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": tools,
			},
		})
		logRequest(req.Method, "", http.StatusOK)

	case "tools/call":
		var callParams struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &callParams); err != nil {
			mcpLogger.Warn("mcp.invalid_request",
				"client_ip", clientIP,
				"method", r.Method,
				"reason", "invalid_tool_params",
			)
			writeJSONRPC(w, http.StatusOK, jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &jsonRPCError{Code: -32602, Message: "Invalid params"},
			})
			return
		}
		result := a.executeMCPTodoTool(r.Context(), callParams.Name, callParams.Arguments)
		writeJSONRPC(w, http.StatusOK, jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  result,
		})
		logRequest(req.Method, callParams.Name, http.StatusOK)

	default:
		writeJSONRPC(w, http.StatusOK, jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonRPCError{Code: -32601, Message: fmt.Sprintf("Method not found: %s", req.Method)},
		})
		logRequest(req.Method, "", http.StatusOK)
	}
}

func writeJSONRPC(w http.ResponseWriter, status int, resp jsonRPCResponse) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(resp)
}

func mcpTextResult(text string, isError bool) map[string]any {
	res := map[string]any{
		"content": []map[string]any{
			{
				"type": "text",
				"text": text,
			},
		},
	}
	if isError {
		res["isError"] = true
	}
	return res
}

func mcpTodoToolsDefinition() []map[string]any {
	return []map[string]any{
		{
			"name":        "todo_list",
			"description": "Pobiera listę zadań TODO z dashboardu Glance. Można filtrować po statusie (all, pending, completed).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"list_id": map[string]any{
						"type":        "string",
						"description": "Opcjonalne ID listy TODO (domyślnie: default).",
					},
					"filter": map[string]any{
						"type":        "string",
						"enum":        []string{"all", "pending", "completed"},
						"description": "Filtr statusu zadań (domyślnie: all).",
					},
				},
			},
		},
		{
			"name":        "todo_add",
			"description": "Dodaje jedno lub wiele zadań do listy TODO w Glance.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"list_id": map[string]any{
						"type":        "string",
						"description": "Opcjonalne ID listy TODO (domyślnie: default).",
					},
					"text": map[string]any{
						"type":        "string",
						"description": "Treść pojedynczego zadania do dodania.",
					},
					"items": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Lista treści wielu zadań do dodania naraz.",
					},
				},
			},
		},
		{
			"name":        "todo_toggle",
			"description": "Oznacza zadanie jako wykonane lub niewykonane (po id lub fragmencie tekstu).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"list_id": map[string]any{
						"type":        "string",
						"description": "Opcjonalne ID listy TODO (domyślnie: default).",
					},
					"id": map[string]any{
						"type":        "string",
						"description": "ID zadania (z todo_list).",
					},
					"text": map[string]any{
						"type":        "string",
						"description": "Fragment treści zadania (używane gdy nie podano id).",
					},
					"checked": map[string]any{
						"type":        "boolean",
						"description": "Opcjonalnie jawny status (true = zrobione, false = do zrobienia). Jeśli pominięto, przełącza stan.",
					},
				},
			},
		},
		{
			"name":        "todo_update",
			"description": "Zmienia treść istniejącego zadania na liście TODO.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"list_id": map[string]any{
						"type":        "string",
						"description": "Opcjonalne ID listy TODO (domyślnie: default).",
					},
					"id": map[string]any{
						"type":        "string",
						"description": "ID zadania.",
					},
					"match_text": map[string]any{
						"type":        "string",
						"description": "Fragment obecnej treści zadania (gdy nie podano id).",
					},
					"text": map[string]any{
						"type":        "string",
						"description": "Nowa treść zadania.",
					},
				},
				"required": []string{"text"},
			},
		},
		{
			"name":        "todo_delete",
			"description": "Usuwa zadanie z listy TODO (po id lub fragmencie tekstu).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"list_id": map[string]any{
						"type":        "string",
						"description": "Opcjonalne ID listy TODO (domyślnie: default).",
					},
					"id": map[string]any{
						"type":        "string",
						"description": "ID zadania do usunięcia.",
					},
					"text": map[string]any{
						"type":        "string",
						"description": "Fragment treści zadania do usunięcia (gdy nie podano id).",
					},
				},
			},
		},
		{
			"name":        "todo_clear_completed",
			"description": "Usuwa wszystkie ukończone (odhaczone) zadania z listy TODO.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"list_id": map[string]any{
						"type":        "string",
						"description": "Opcjonalne ID listy TODO (domyślnie: default).",
					},
				},
			},
		},
	}
}

func (a *application) executeMCPTodoTool(ctx context.Context, name string, rawArgs json.RawMessage) map[string]any {
	switch name {
	case "calendar_events":
		return a.executeMCPCalendarEvents(ctx, rawArgs)
	case "calendar_search":
		return a.executeMCPCalendarSearch(ctx, rawArgs)
	}

	store := a.getTodoStore()

	switch name {
	case "todo_list":
		var args struct {
			ListID string `json:"list_id"`
			Filter string `json:"filter"`
		}
		_ = json.Unmarshal(rawArgs, &args)
		items := store.List(args.ListID, args.Filter)
		data, _ := json.MarshalIndent(map[string]any{
			"list_id": normalizeTodoListID(args.ListID),
			"count":   len(items),
			"items":   items,
		}, "", "  ")
		return mcpTextResult(string(data), false)

	case "todo_add":
		var args struct {
			ListID string   `json:"list_id"`
			Text   string   `json:"text"`
			Items  []string `json:"items"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return mcpTextResult("Nieprawidłowe argumenty JSON: "+err.Error(), true)
		}
		var toAdd []string
		if strings.TrimSpace(args.Text) != "" {
			toAdd = append(toAdd, args.Text)
		}
		toAdd = append(toAdd, args.Items...)
		added, err := store.Add(args.ListID, toAdd)
		if err != nil {
			return mcpTextResult(err.Error(), true)
		}
		data, _ := json.MarshalIndent(map[string]any{
			"added": added,
		}, "", "  ")
		return mcpTextResult(string(data), false)

	case "todo_toggle":
		var args struct {
			ListID  string `json:"list_id"`
			ID      string `json:"id"`
			Text    string `json:"text"`
			Checked *bool  `json:"checked"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return mcpTextResult("Nieprawidłowe argumenty JSON: "+err.Error(), true)
		}
		updated, err := store.Toggle(args.ListID, args.ID, args.Text, args.Checked)
		if err != nil {
			return mcpTextResult(err.Error(), true)
		}
		data, _ := json.MarshalIndent(updated, "", "  ")
		return mcpTextResult(string(data), false)

	case "todo_update":
		var args struct {
			ListID    string `json:"list_id"`
			ID        string `json:"id"`
			MatchText string `json:"match_text"`
			Text      string `json:"text"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return mcpTextResult("Nieprawidłowe argumenty JSON: "+err.Error(), true)
		}
		updated, err := store.Update(args.ListID, args.ID, args.MatchText, args.Text)
		if err != nil {
			return mcpTextResult(err.Error(), true)
		}
		data, _ := json.MarshalIndent(updated, "", "  ")
		return mcpTextResult(string(data), false)

	case "todo_delete":
		var args struct {
			ListID string `json:"list_id"`
			ID     string `json:"id"`
			Text   string `json:"text"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return mcpTextResult("Nieprawidłowe argumenty JSON: "+err.Error(), true)
		}
		removed, err := store.Delete(args.ListID, args.ID, args.Text)
		if err != nil {
			return mcpTextResult(err.Error(), true)
		}
		data, _ := json.MarshalIndent(map[string]any{
			"deleted": removed,
		}, "", "  ")
		return mcpTextResult(string(data), false)

	case "todo_clear_completed":
		var args struct {
			ListID string `json:"list_id"`
		}
		_ = json.Unmarshal(rawArgs, &args)
		removedCount, err := store.ClearCompleted(args.ListID)
		if err != nil {
			return mcpTextResult(err.Error(), true)
		}
		data, _ := json.MarshalIndent(map[string]any{
			"cleared": removedCount,
		}, "", "  ")
		return mcpTextResult(string(data), false)

	default:
		return mcpTextResult(fmt.Sprintf("Nieznane narzędzie: %s", name), true)
	}
}
