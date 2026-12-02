package glance

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
)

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

func extractClientIP(r *http.Request) net.IP {
	remoteHost := r.RemoteAddr
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		remoteHost = host
	}
	remoteIP := net.ParseIP(strings.Trim(remoteHost, "[]"))

	// If request arrived from a local/private reverse proxy (e.g. Caddy/Nginx),
	// inspect X-Forwarded-For / X-Real-IP to determine the real client IP.
	if isPrivateOrLocalIP(remoteIP) {
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			parts := strings.Split(xff, ",")
			if len(parts) > 0 {
				if fwdIP := net.ParseIP(strings.TrimSpace(parts[0])); fwdIP != nil {
					return fwdIP
				}
			}
		}
		if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
			if realIP := net.ParseIP(xri); realIP != nil {
				return realIP
			}
		}
	}

	return remoteIP
}

func isLocalNetworkRequest(r *http.Request) bool {
	return isPrivateOrLocalIP(extractClientIP(r))
}

func isValidMCPToken(r *http.Request, expectedToken string) bool {
	expectedToken = strings.TrimSpace(expectedToken)
	if expectedToken == "" {
		return false
	}

	var provided string
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
		provided = strings.TrimSpace(auth[7:])
	} else if hdr := strings.TrimSpace(r.Header.Get("X-MCP-Token")); hdr != "" {
		provided = hdr
	}

	if provided == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(expectedToken)) == 1
}

func authorizeMCPRequest(r *http.Request) bool {
	if isLocalNetworkRequest(r) {
		return true
	}
	return isValidMCPToken(r, os.Getenv("MCP_TOKEN"))
}

func (a *application) handleMCPRequest(w http.ResponseWriter, r *http.Request) {
	if !authorizeMCPRequest(r) {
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

	switch r.Method {
	case http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodGet:
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "Method Not Allowed: use POST for MCP JSON-RPC requests", http.StatusMethodNotAllowed)
		return
	case http.MethodPost:
		// handled below
	default:
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	var req jsonRPCRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONRPC(w, http.StatusBadRequest, jsonRPCResponse{
			JSONRPC: "2.0",
			Error:   &jsonRPCError{Code: -32700, Message: "Parse error: invalid JSON"},
		})
		return
	}

	if req.JSONRPC != "" && req.JSONRPC != "2.0" {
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

	case "ping":
		writeJSONRPC(w, http.StatusOK, jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		})

	case "tools/list":
		tools := append(mcpTodoToolsDefinition(), mcpCalendarToolsDefinition()...)
		writeJSONRPC(w, http.StatusOK, jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": tools,
			},
		})

	case "tools/call":
		var callParams struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &callParams); err != nil {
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

	default:
		writeJSONRPC(w, http.StatusOK, jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonRPCError{Code: -32601, Message: fmt.Sprintf("Method not found: %s", req.Method)},
		})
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
