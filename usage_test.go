package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// scriptedModel serves the given response bodies in order, one per model request.
func scriptedModel(t *testing.T, bodies ...string) http.Handler {
	t.Helper()
	var mu sync.Mutex
	next := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if next >= len(bodies) {
			t.Errorf("unexpected model request %d", next+1)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(bodies[next]))
		next++
	}))
	t.Cleanup(upstream.Close)
	return newHandler(modelClient{upstream.Client(), upstream.URL, "test-secret", "test-model"})
}

// opencodeUsage is the usage block OpenCode Go documents: tokens.input
// excludes cache reads, and list_cost is the price it computed for the request.
func opencodeUsage(input, cacheRead, output int, listCost float64) string {
	return fmt.Sprintf(`{"prompt_tokens":%d,"completion_tokens":%d,"cost":0,"opencode":{"billing_source":"go","list_cost":%g,"allowance":%g,"tokens":{"input":%d,"output":%d,"reasoning":0,"cache_read":%d,"cache_write_5m":0,"cache_write_1h":0}}}`,
		input, output, listCost, listCost, input, output, cacheRead)
}

func searchReply(query, usage string) string {
	return fmt.Sprintf(`{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"search_go_docs","arguments":%q}}]}}],"usage":%s}`,
		fmt.Sprintf(`{"query":%q}`, query), usage)
}

func answerReply(text, usage string) string {
	return fmt.Sprintf(`{"choices":[{"message":{"role":"assistant","content":%q}}],"usage":%s}`, text, usage)
}

func TestUsagePerAnswerAndForTheChat(t *testing.T) {
	h := scriptedModel(t,
		searchReply("nil channel", opencodeUsage(640, 0, 85, 0.000147)),
		answerReply("Bloquea para siempre [1].", opencodeUsage(380, 600, 310, 0.000245)),
		searchReply("close nil channel", opencodeUsage(400, 1500, 70, 0.0001065)),
		answerReply("Provoca un panic [4].", opencodeUsage(360, 1900, 180, 0.0001677)),
	)
	cookie := chatCookie(t, ask(h, nil, "¿Qué pasa si leo de un canal sin inicializar?"))
	page := ask(h, cookie, "¿Y si lo cierro antes de leer?").Body.String()
	for _, want := range []string{
		"2 model requests · 1,620 input (600 cached · 37% cache hit) · 395 output · $0.00039",
		"2 model requests · 4,160 input (3,400 cached · 82% cache hit) · 250 output · $0.00027",
		"This chat: <strong>6,425 tokens</strong> · <strong>69% cache hit</strong> · <strong>$0.00067</strong> · 2 questions",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page is missing %q", want)
		}
	}
}

func TestUsageWithoutProviderCost(t *testing.T) {
	plain := `{"prompt_tokens":500,"completion_tokens":50,"prompt_tokens_details":{"cached_tokens":200}}`
	h := scriptedModel(t, searchReply("defer", plain), answerReply("Defer runs later [1].", plain))
	page := ask(h, nil, "¿Qué hace defer?").Body.String()
	for _, want := range []string{
		"2 model requests · 1,000 input (400 cached · 40% cache hit) · 100 output · cost not reported",
		"This chat: <strong>1,100 tokens</strong> · <strong>40% cache hit</strong> · <strong>cost not reported</strong> · 1 question",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page is missing %q", want)
		}
	}
}

func TestAbstainedTurnStillCostsTokens(t *testing.T) {
	h := scriptedModel(t, searchReply("sql pool", opencodeUsage(300, 0, 20, 0.000042)))
	page := ask(h, nil, "How do I size a SQL pool?").Body.String()
	for _, want := range []string{
		"1 model request · 300 input (0 cached · 0% cache hit) · 20 output · $0.000042",
		"This chat: <strong>320 tokens</strong> · <strong>0% cache hit</strong> · <strong>$0.000042</strong> · 1 question",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page is missing %q", want)
		}
	}
}
