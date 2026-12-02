package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

type modelClient struct {
	http                 *http.Client
	endpoint, key, model string
}

type message struct {
	Role             string     `json:"role"`
	Content          string     `json:"content"`
	ReasoningContent string     `json:"reasoning_content,omitempty"`
	ToolCalls        []toolCall `json:"tool_calls,omitempty"`
	ToolCallID       string     `json:"tool_call_id,omitempty"`
}

type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

func (m modelClient) complete(ctx context.Context, session string, messages []message) (message, usage, error) {
	payload, err := json.Marshal(struct {
		Model     string            `json:"model"`
		Messages  []message         `json:"messages"`
		Tools     []json.RawMessage `json:"tools"`
		MaxTokens int               `json:"max_tokens"`
	}{Model: m.model, Messages: messages, Tools: []json.RawMessage{searchTool}, MaxTokens: 2048})
	if err != nil {
		return message{}, usage{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.endpoint, bytes.NewReader(payload))
	if err != nil {
		return message{}, usage{}, err
	}
	req.Header.Set("Authorization", "Bearer "+m.key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "go-chat-learning/0.1")
	req.Header.Set("X-OpenCode-Session", session)
	res, err := m.http.Do(req)
	if err != nil {
		return message{}, usage{Requests: 1}, errors.New("could not contact OpenCode Go")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return message{}, usage{Requests: 1}, fmt.Errorf("OpenCode Go returned HTTP %d", res.StatusCode)
	}
	var result struct {
		Choices []struct{ Message message }
		Usage   *wireUsage
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&result); err != nil {
		return message{}, usage{Requests: 1}, errors.New("invalid OpenCode Go response")
	}
	// A request that got a response used tokens even if it has no usable choice.
	spent := result.Usage.normalize()
	if len(result.Choices) == 0 {
		return message{}, spent, errors.New("OpenCode Go response contained no choices")
	}
	return result.Choices[0].Message, spent, nil
}
