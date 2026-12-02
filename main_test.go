package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestChatPage(t *testing.T) {
	var calls atomic.Int32
	var firstSession atomic.Value
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer test-secret" || r.Header.Get("User-Agent") != "go-chat-learning/0.1" || r.Header.Get("X-OpenCode-Session") == "" {
			t.Error("unexpected model request method, path, or headers")
		}
		var payload struct {
			Model    string
			Tools    []struct{ Function struct{ Name string } }
			Messages []struct {
				Role, Content string
				ToolCallID    string                `json:"tool_call_id"`
				Reasoning     string                `json:"reasoning_content"`
				ToolCalls     []struct{ ID string } `json:"tool_calls"`
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Model != "test-model" || (len(payload.Messages) != 2 && len(payload.Messages) != 4) || payload.Messages[0].Role != "system" || payload.Messages[1].Role != "user" {
			t.Error("invalid model payload")
			w.WriteHeader(400)
			return
		}
		if len(payload.Tools) != 1 || payload.Tools[0].Function.Name != "search_go_docs" {
			t.Error("invalid model payload")
			w.WriteHeader(400)
			return
		}
		q := payload.Messages[1].Content
		if q == "Skipped search" {
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"Unverified answer"}}]}`))
			return
		}
		if (len(payload.Messages) == 2 && q != "What does defer do?") || q == "Exceeds search budget" {
			query := q
			if q == "Exceeds search budget" {
				query = "defer"
			}
			name := "search_go_docs"
			if q == "¿Qué pasa si leo de un canal `nil`?" {
				query = "nil channel"
			}
			if q == "Invalid tool" {
				name = "not_registered"
			}
			arguments, _ := json.Marshal(map[string]string{"query": query})
			if q == "Invalid arguments" {
				arguments = []byte(`{"query":"  ", "extra":true}`)
			}
			firstSession.Store(r.Header.Get("X-OpenCode-Session"))
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{
				"role": "assistant", "content": nil, "reasoning_content": "test-private-reasoning",
				"tool_calls": []any{map[string]any{"type": "function", "id": "call_test", "function": map[string]string{"name": name, "arguments": string(arguments)}}},
			}}}})
			return
		}
		var evidence string
		if len(payload.Messages) == 4 {
			a, tool := payload.Messages[2], payload.Messages[3]
			if a.Role != "assistant" || len(a.ToolCalls) != 1 || a.ToolCalls[0].ID != "call_test" || a.Reasoning != "test-private-reasoning" || tool.Role != "tool" || tool.ToolCallID != "call_test" || r.Header.Get("X-OpenCode-Session") != firstSession.Load() {
				t.Error("second request did not preserve the assistant message, matching tool call ID, and session")
			}
			evidence = tool.Content
		}
		switch q {
		case "What is a goroutine?":
			if !strings.Contains(evidence, "[1] Go statements") {
				t.Error("missing goroutine tool result")
			}
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"A <goroutine> runs concurrently."}}]}`))
		case "¿Qué pasa si leo de un canal `nil`?":
			t.Logf("Harness result for call_test:\n%s", evidence)
			if !strings.Contains(evidence, "[1] Receive operator") || !strings.Contains(evidence, "Receiving from a nil channel blocks forever.") || strings.Contains(evidence, "Go statements") {
				t.Error("model did not receive the relevant numbered excerpt only")
			}
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"La recepción se bloquea para siempre [1]."}}]}`))
		case "Como creo un servidor?", "¿Cómo levantar un servidor en Go?":
			if !strings.Contains(evidence, "[1] net/http: ListenAndServe") || !strings.Contains(evidence, "http.HandleFunc") || strings.Contains(evidence, "Receive operator") {
				t.Error("model did not receive the Go HTTP server source")
			}
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"Registrá un handler e iniciá net/http [1]."}}]}`))
		case "What does defer do?":
			w.WriteHeader(429)
			_, _ = w.Write([]byte("test-secret private details"))
		default:
			t.Errorf("unexpected prompt: %q", payload.Messages[1].Content)
		}
	}))
	defer upstream.Close()
	handler := newHandler(modelClient{upstream.Client(), upstream.URL + "/chat/completions", "test-secret", "test-model"})
	for _, tc := range []struct {
		name, method, question, origin, want string
		status                               int
		calls                                int32
	}{
		{"shows form", "GET", "", "", `for="question">Ask a Go question</label>`, 200, 0},
		{"answers as plain text", "POST", "What is a goroutine?", "http://127.0.0.1:8080", "A &lt;goroutine&gt; runs concurrently.", 200, 2},
		{"rejects empty question", "POST", " ", "", "Enter a question", 400, 0},
		{"rejects oversized question", "POST", strings.Repeat("a", 4001), "", "Enter a question", 400, 0},
		{"rejects cross-origin form", "POST", "What is a goroutine?", "https://untrusted.example", "Forbidden", 403, 0},
		{"hides upstream details", "POST", "What does defer do?", "", "The model could not answer", 502, 1},
		{"answers using a retrieved excerpt", "POST", "¿Qué pasa si leo de un canal `nil`?", "", "La recepción se bloquea para siempre<sup><a href=\"#a0-1\">[1]</a></sup>.", 200, 2},
		{"routes the original server question", "POST", "Como creo un servidor?", "", "Registrá un handler e iniciá net/http<sup><a href=\"#a0-1\">[1]</a></sup>.", 200, 2},
		{"routes how to start a server in Go", "POST", "¿Cómo levantar un servidor en Go?", "", "Registrá un handler e iniciá net/http<sup><a href=\"#a0-1\">[1]</a></sup>.", 200, 2},
		{"abstains without a match", "POST", "How do I configure a SQL connection pool?", "", "No matching sources in this prototype", 200, 1},
		{"rejects an unregistered tool", "POST", "Invalid tool", "", "The model could not answer", 502, 1},
		{"rejects invalid tool arguments", "POST", "Invalid arguments", "", "The model could not answer", 502, 1},
		{"stops at the search budget", "POST", "Exceeds search budget", "", "The model could not answer", 502, 2},
		{"abstains when the model skips search", "POST", "Skipped search", "", "No matching sources in this prototype", 200, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls.Store(0)
			data := url.Values{"question": {tc.question}}
			req := httptest.NewRequest(tc.method, "http://127.0.0.1:8080/", strings.NewReader(data.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			out := httptest.NewRecorder()
			handler.ServeHTTP(out, req)
			if out.Code != tc.status || !strings.Contains(out.Body.String(), tc.want) {
				t.Errorf("got HTTP %d, want %d and body containing %q", out.Code, tc.status, tc.want)
			}
			if tc.name == "answers using a retrieved excerpt" {
				html := out.Body.String()
				if !strings.Contains(html, `<a href="https://go.dev/ref/spec#Receive_operator">Receive operator</a>`) || !strings.Contains(html, "Receiving from a nil channel blocks forever.") || strings.Contains(html, "#Go_statements") {
					t.Error("page did not show the relevant official source and excerpt only")
				}
			}
			if strings.HasPrefix(tc.name, "routes ") && !strings.Contains(out.Body.String(), `<a href="https://pkg.go.dev/net/http#ListenAndServe">net/http: ListenAndServe</a>`) {
				t.Error("page did not link to the official Go HTTP server documentation")
			}
			if strings.HasPrefix(tc.name, "abstains") && (strings.Contains(out.Body.String(), "Retrieved sources") || strings.Contains(out.Body.String(), "Unverified answer")) {
				t.Error("abstention showed sources or an unsupported answer")
			}
			if strings.Contains(out.Body.String(), "test-secret") || strings.Contains(out.Body.String(), "test-private-reasoning") {
				t.Error("response leaked upstream secret or private provider metadata")
			}
			if got := calls.Load(); got != tc.calls {
				t.Errorf("got %d upstream calls, want %d", got, tc.calls)
			}
		})
	}
}
