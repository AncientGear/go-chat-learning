package main

import (
	"context"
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

// turnResult is what one question produced. Messages is set only for an
// evidence-backed answer, so only those turns are replayed as history.
type turnResult struct {
	Answer, Query string
	Sources       []source
	Steps         []step // one per model request, in order
	Messages      []message
}

// step is the usage of one model request.
type step struct {
	Label string
	usage
}

// Usage adds up every model request of the turn.
func (r turnResult) Usage() usage {
	var total usage
	for _, s := range r.Steps {
		total = total.add(s.usage)
	}
	return total
}

// runTurn handles one tool round: ask, optionally execute one search, then ask again.
// Only the harness can dispatch the tool; the model sends structured suggestions.
// history holds earlier answered turns, already bounded by the store.
func runTurn(ctx context.Context, model modelClient, session string, history []message, question string) (turnResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var result turnResult
	user := message{Role: "user", Content: question}
	messages := append([]message{{Role: "system", Content: "You help people learn Go. Earlier turns are context for follow-up questions. For each new question, call search_go_docs once with concise Go keywords before answering; include the topic from earlier turns when the question depends on it. After receiving its result, give a final answer in the user's language using only the numbered excerpts as evidence. Cite source numbers, for example [1]. Do not generate links. If the excerpts do not support the answer, say so."}}, history...)
	messages = append(messages, user)
	proposed, spent, err := model.complete(ctx, session, messages)
	result.Steps = append(result.Steps, step{"search request", spent})
	if err != nil {
		return result, err
	}
	if len(proposed.ToolCalls) == 0 {
		return result, nil
	}
	if len(proposed.ToolCalls) != 1 {
		return result, errors.New("expected a single documentation search")
	}
	call := proposed.ToolCalls[0]
	query, err := searchQuery(call)
	if err != nil {
		return result, err
	}
	result.Query = query
	result.Steps[0].Label = `search_go_docs("` + query + `")`
	sources := retrieve(query)
	if len(sources) == 0 {
		return result, nil
	}
	result.Sources = sources // known even if the second request fails, for the trace
	var evidence strings.Builder
	for i, source := range sources {
		fmt.Fprintf(&evidence, "[%d] %s\n%s\n", i+1, source.Title, source.Excerpt)
	}
	proposed.Role = "assistant"
	proposed.ToolCallID = ""
	tool := message{Role: "tool", ToolCallID: call.ID, Content: evidence.String()}
	messages = append(messages, proposed, tool)
	final, spent, err := model.complete(ctx, session, messages)
	result.Steps = append(result.Steps, step{"answer", spent})
	if err != nil {
		return result, err
	}
	if len(final.ToolCalls) != 0 {
		return result, errors.New("documentation search budget exceeded")
	}
	if strings.TrimSpace(final.Content) == "" {
		return result, errors.New("OpenCode Go response contained no answer")
	}
	final.Role = "assistant"
	result.Answer = strings.TrimSpace(final.Content)
	result.Messages = []message{user, proposed, tool, final}
	return result, nil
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
