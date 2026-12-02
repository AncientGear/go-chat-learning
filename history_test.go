package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

type wireMessage struct {
	Role, Content string
	ToolCallID    string                `json:"tool_call_id"`
	Reasoning     string                `json:"reasoning_content"`
	ToolCalls     []struct{ ID string } `json:"tool_calls"`
}

type recordedRequest struct {
	session  string
	messages []wireMessage
}

// fakeDeepSeek always searches first. The query depends on the question:
// "canal" -> "nil channel", "cierro" -> "close nil channel", anything else is
// searched verbatim (so "sql pool" finds nothing). "slow" blocks until release.
type fakeDeepSeek struct {
	mu       sync.Mutex
	requests []recordedRequest
	started  chan struct{}
	release  chan struct{}
}

func (f *fakeDeepSeek) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var payload struct{ Messages []wireMessage }
	_ = json.NewDecoder(r.Body).Decode(&payload)
	f.mu.Lock()
	f.requests = append(f.requests, recordedRequest{r.Header.Get("X-OpenCode-Session"), payload.Messages})
	n := len(f.requests)
	f.mu.Unlock()
	last := payload.Messages[len(payload.Messages)-1]
	if last.Role == "user" {
		if last.Content == "slow" {
			f.started <- struct{}{}
			<-f.release
		}
		query := last.Content
		switch {
		case strings.Contains(query, "cierro"):
			query = "close nil channel"
		case strings.Contains(query, "canal"):
			query = "nil channel"
		case query == "slow":
			query = "defer"
		}
		args, _ := json.Marshal(map[string]string{"query": query})
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{
			"role": "assistant", "content": nil, "reasoning_content": fmt.Sprintf("reasoning-%d", n),
			"tool_calls": []any{map[string]any{"type": "function", "id": fmt.Sprintf("call_%d", n), "function": map[string]string{"name": "search_go_docs", "arguments": string(args)}}},
		}}}})
		return
	}
	question := payload.Messages[len(payload.Messages)-3].Content
	_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{
		"role": "assistant", "content": "Answer to: " + question, "reasoning_content": fmt.Sprintf("reasoning-%d", n),
	}}}})
}

func (f *fakeDeepSeek) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func (f *fakeDeepSeek) request(i int) recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[i]
}

func newHistoryHarness(t *testing.T) (*fakeDeepSeek, http.Handler) {
	t.Helper()
	fake := &fakeDeepSeek{started: make(chan struct{}, 1), release: make(chan struct{})}
	upstream := httptest.NewServer(fake)
	t.Cleanup(upstream.Close)
	return fake, newHandler(modelClient{upstream.Client(), upstream.URL, "test-secret", "test-model"})
}

func ask(h http.Handler, cookie *http.Cookie, question string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "http://127.0.0.1:8080/", strings.NewReader(url.Values{"question": {question}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	out := httptest.NewRecorder()
	h.ServeHTTP(out, req)
	return out
}

func chatCookie(t *testing.T, out *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range out.Result().Cookies() {
		if c.Name == "chat_id" {
			if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Value == "" {
				t.Fatalf("chat cookie must be HttpOnly, SameSite=Strict, Path=/: %+v", c)
			}
			return c
		}
	}
	t.Fatal("response did not set the chat_id cookie")
	return nil
}

func roles(msgs []wireMessage) string {
	var r []string
	for _, m := range msgs {
		r = append(r, m.Role)
	}
	return strings.Join(r, ",")
}

func TestFollowUpIncludesPreviousTurn(t *testing.T) {
	fake, h := newHistoryHarness(t)
	q1, q2 := "¿Qué pasa si leo de un canal sin inicializar?", "¿Y si lo cierro antes de leer?"
	first := ask(h, nil, q1)
	if first.Code != 200 {
		t.Fatalf("first turn: HTTP %d", first.Code)
	}
	cookie := chatCookie(t, first)
	second := ask(h, cookie, q2)
	if second.Code != 200 {
		t.Fatalf("second turn: HTTP %d", second.Code)
	}
	if fake.count() != 4 {
		t.Fatalf("got %d model requests, want 4", fake.count())
	}
	got := fake.request(2).messages
	if roles(got) != "system,user,assistant,tool,assistant,user" {
		t.Fatalf("follow-up context roles = %s", roles(got))
	}
	if got[1].Content != q1 || got[4].Content != "Answer to: "+q1 || got[5].Content != q2 {
		t.Error("follow-up context lost the previous question, its answer, or the new question")
	}
	if got[2].Reasoning != "reasoning-1" || got[4].Reasoning != "reasoning-2" || got[3].ToolCallID != "call_1" {
		t.Error("previous turn's reasoning_content or tool_call_id was not replayed")
	}
	session := fake.request(0).session
	for i := 1; i < 4; i++ {
		if fake.request(i).session != session {
			t.Error("conversation did not keep one X-OpenCode-Session")
		}
	}
	page := second.Body.String()
	for _, want := range []string{q1, "Answer to: " + q1, q2, "Answer to: " + q2, "close nil channel"} {
		if !strings.Contains(page, want) {
			t.Errorf("page is missing %q", want)
		}
	}
	if strings.Contains(page, "reasoning-") || strings.Contains(page, cookie.Value) {
		t.Error("page leaked reasoning or the conversation cookie")
	}
}

func TestConversationsAreSeparate(t *testing.T) {
	fake, h := newHistoryHarness(t)
	ask(h, nil, "¿Qué pasa si leo de un canal sin inicializar?")
	ask(h, nil, "¿Y si lo cierro antes de leer?")
	if got := roles(fake.request(2).messages); got != "system,user" {
		t.Errorf("a request without the cookie saw history: %s", got)
	}
	if fake.request(0).session == fake.request(2).session {
		t.Error("separate conversations shared an X-OpenCode-Session")
	}
}

func TestAbstainedTurnIsShownButNotSent(t *testing.T) {
	fake, h := newHistoryHarness(t)
	cookie := chatCookie(t, ask(h, nil, "¿Qué pasa si leo de un canal sin inicializar?"))
	abstained := ask(h, cookie, "sql pool")
	if abstained.Code != 200 || !strings.Contains(abstained.Body.String(), "No matching sources") {
		t.Fatalf("abstained turn: HTTP %d", abstained.Code)
	}
	if fake.count() != 3 {
		t.Fatalf("abstained turn made %d model requests in total, want 3", fake.count())
	}
	third := ask(h, cookie, "¿Y si lo cierro antes de leer?")
	if got := roles(fake.request(3).messages); got != "system,user,assistant,tool,assistant,user" {
		t.Errorf("abstained turn reached the model context: %s", got)
	}
	if !strings.Contains(third.Body.String(), "sql pool") {
		t.Error("abstained question disappeared from the page")
	}
}

func TestContextKeepsTheLastSixAnsweredTurns(t *testing.T) {
	fake, h := newHistoryHarness(t)
	var cookie *http.Cookie
	for i := 1; i <= 8; i++ {
		out := ask(h, cookie, fmt.Sprintf("canal %d", i))
		if cookie == nil {
			cookie = chatCookie(t, out)
		}
	}
	got := fake.request(14).messages // first request of turn 8
	if len(got) != 1+6*4+1 || got[1].Content != "canal 2" || got[len(got)-1].Content != "canal 8" {
		t.Errorf("turn 8 context has %d messages starting with %q, want 26 starting with \"canal 2\"", len(got), got[1].Content)
	}
}

func TestPageKeepsTheLastTwentyTurns(t *testing.T) {
	_, h := newHistoryHarness(t)
	var cookie *http.Cookie
	var out *httptest.ResponseRecorder
	for i := 1; i <= 21; i++ {
		out = ask(h, cookie, fmt.Sprintf("sql question %d.", i))
		if cookie == nil {
			cookie = chatCookie(t, out)
		}
	}
	page := out.Body.String()
	if strings.Contains(page, "sql question 1.") || !strings.Contains(page, "sql question 2.") || !strings.Contains(page, "sql question 21.") {
		t.Error("page did not keep exactly the last 20 turns")
	}
}

func TestNewChatForgetsTheConversation(t *testing.T) {
	fake, h := newHistoryHarness(t)
	cookie := chatCookie(t, ask(h, nil, "¿Qué pasa si leo de un canal sin inicializar?"))
	req := httptest.NewRequest("POST", "http://127.0.0.1:8080/new", nil)
	req.AddCookie(cookie)
	out := httptest.NewRecorder()
	h.ServeHTTP(out, req)
	if out.Code != http.StatusSeeOther || out.Header().Get("Location") != "/" {
		t.Fatalf("new chat: HTTP %d, Location %q", out.Code, out.Header().Get("Location"))
	}
	cleared := false
	for _, c := range out.Result().Cookies() {
		cleared = cleared || (c.Name == "chat_id" && c.MaxAge < 0)
	}
	if !cleared {
		t.Error("new chat did not clear the chat_id cookie")
	}
	next := ask(h, cookie, "¿Y si lo cierro antes de leer?")
	if got := roles(fake.request(2).messages); got != "system,user" {
		t.Errorf("old cookie still reached history after new chat: %s", got)
	}
	if strings.Contains(next.Body.String(), "sin inicializar") {
		t.Error("page still shows the forgotten conversation")
	}
}

func TestRejectsAConcurrentTurn(t *testing.T) {
	fake, h := newHistoryHarness(t)
	cookie := chatCookie(t, ask(h, nil, "¿Qué pasa si leo de un canal sin inicializar?"))
	done := make(chan *httptest.ResponseRecorder)
	go func() { done <- ask(h, cookie, "slow") }()
	<-fake.started
	before := fake.count()
	busy := ask(h, cookie, "¿Y si lo cierro antes de leer?")
	if busy.Code != http.StatusConflict || !strings.Contains(busy.Body.String(), "still being answered") {
		t.Errorf("concurrent turn: HTTP %d, want 409", busy.Code)
	}
	if fake.count() != before {
		t.Error("concurrent turn reached the model")
	}
	close(fake.release)
	if slow := <-done; slow.Code != 200 {
		t.Errorf("slow turn: HTTP %d", slow.Code)
	}
}

func TestBusyConversationSurvivesCapacityPressure(t *testing.T) {
	fake, h := newHistoryHarness(t)
	cookie := chatCookie(t, ask(h, nil, "canal original"))

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- ask(h, cookie, "slow") }()
	<-fake.started
	defer func() {
		close(fake.release)
		out := <-done
		if out.Code != http.StatusOK || !strings.Contains(out.Body.String(), "Answer to: slow") {
			t.Errorf("in-flight answer lost: HTTP %d", out.Code)
		}
	}()

	for i := 0; i < 100; i++ {
		if out := ask(h, nil, "sql pool"); out.Code != http.StatusOK {
			t.Fatalf("fill %d: HTTP %d", i, out.Code)
		}
	}

	before := fake.count()
	out := ask(h, cookie, "sql pool")
	if delta := fake.count() - before; out.Code != http.StatusConflict || delta != 0 {
		t.Errorf("same cookie under pressure: HTTP %d, upstream delta %d; want 409 and zero", out.Code, delta)
	}
}

func TestEvictsTheLeastRecentlyUsedConversation(t *testing.T) {
	fake, h := newHistoryHarness(t)
	cookie := chatCookie(t, ask(h, nil, "¿Qué pasa si leo de un canal sin inicializar?"))
	for i := 0; i < 100; i++ {
		ask(h, nil, "sql pool")
	}
	n := fake.count()
	out := ask(h, cookie, "¿Y si lo cierro antes de leer?")
	if got := roles(fake.request(n).messages); got != "system,user" {
		t.Errorf("evicted conversation still reached history: %s", got)
	}
	if strings.Contains(out.Body.String(), "sin inicializar") {
		t.Error("page still shows the evicted conversation")
	}
}
