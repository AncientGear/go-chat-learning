package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const searchToolName = "search_go_docs"

var searchTool = json.RawMessage(`{
  "type": "function",
  "function": {
    "name": "` + searchToolName + `",
    "description": "Search a small Go docs catalog covering goroutines, defer, nil channels, and HTTP servers. Use simple keywords, e.g. nil channel or http server.",
    "parameters": {
      "type": "object",
      "properties": {"query": {"type": "string", "description": "Go topic keywords to search for"}},
      "required": ["query"],
      "additionalProperties": false
    }
  }
}`)

// runTurn handles one tool round: ask, optionally execute one search, then ask again.
// Only the harness can dispatch the tool; the model sends structured suggestions.
func runTurn(ctx context.Context, model modelClient, question string) (string, []source, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	session := rand.Text()
	messages := []message{
		{Role: "system", Content: "You help people learn Go. Call search_go_docs once with concise Go keywords before answering. After receiving its result, give a final answer in the user's language using only the numbered excerpts as evidence. Cite source numbers, for example [1]. Do not generate links. If the excerpts do not support the answer, say so."},
		{Role: "user", Content: question},
	}
	proposed, err := model.complete(ctx, session, messages)
	if err != nil {
		return "", nil, err
	}
	if len(proposed.ToolCalls) == 0 {
		return "", nil, nil
	}
	if len(proposed.ToolCalls) != 1 {
		return "", nil, errors.New("expected a single documentation search")
	}
	call := proposed.ToolCalls[0]
	query, err := searchQuery(call)
	if err != nil {
		return "", nil, err
	}
	sources := retrieve(query)
	if len(sources) == 0 {
		return "", nil, nil
	}
	var evidence strings.Builder
	for i, source := range sources {
		fmt.Fprintf(&evidence, "[%d] %s\n%s\n", i+1, source.Title, source.Excerpt)
	}
	proposed.Role = "assistant"
	proposed.ToolCallID = ""
	messages = append(messages, proposed, message{Role: "tool", ToolCallID: call.ID, Content: evidence.String()})
	final, err := model.complete(ctx, session, messages)
	if err != nil {
		return "", nil, err
	}
	if len(final.ToolCalls) != 0 {
		return "", nil, errors.New("documentation search budget exceeded")
	}
	if strings.TrimSpace(final.Content) == "" {
		return "", nil, errors.New("OpenCode Go response contained no answer")
	}
	return strings.TrimSpace(final.Content), sources, nil
}

func searchQuery(call toolCall) (string, error) {
	if call.Type != "function" || call.Function.Name != searchToolName || strings.TrimSpace(call.ID) == "" || len(call.ID) > 128 {
		return "", errors.New("unsupported documentation tool call")
	}
	var args map[string]string
	if len(call.Function.Arguments) > 64<<10 || json.Unmarshal([]byte(call.Function.Arguments), &args) != nil || len(args) != 1 {
		return "", errors.New("invalid documentation search arguments")
	}
	query := strings.TrimSpace(args["query"])
	if query == "" || utf8.RuneCountInString(query) > 4000 {
		return "", errors.New("invalid documentation search query")
	}
	return query, nil
}
