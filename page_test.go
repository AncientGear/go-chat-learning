package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPageShowsTheAgentTrace(t *testing.T) {
	_, h := newHistoryHarness(t)
	cookie := chatCookie(t, ask(h, nil, "¿Qué pasa si leo de un canal sin inicializar?"))
	page := ask(h, cookie, "sql pool").Body.String()
	for _, want := range []string{
		`Model requested <code class="call">search_go_docs("nil channel")</code>`,
		"Harness validated the call and searched the local catalog: 4 sources",
		"Model answered from the evidence · 2 model requests",
		`<a href="https://go.dev/ref/spec#Close">4 · Close</a>`,
		"Closing the nil channel also causes a run-time panic.",
		`Model requested <code class="call">search_go_docs("sql pool")</code>`,
		"Harness searched the local catalog: no matching sources",
		"No answer shown · 1 model request",
		`<input type="checkbox" id="show-trace" checked>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page is missing %q", want)
		}
	}
}

func TestEmptyChatOffersStarterQuestions(t *testing.T) {
	_, h := newHistoryHarness(t)
	out := httptest.NewRecorder()
	h.ServeHTTP(out, httptest.NewRequest("GET", "http://127.0.0.1:8080/", nil))
	page := out.Body.String()
	for _, want := range []string{
		`<button type="submit" name="question" value="¿Qué pasa si leo de un canal sin inicializar?">`,
		`<button type="submit" name="question" value="¿Cómo levanto un servidor HTTP en Go?">`,
		`<form method="post" action="/new">`,
		"test-model",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("empty chat is missing %q", want)
		}
	}
}
