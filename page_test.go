package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPageFollowsTheFocusedConversationDesign(t *testing.T) {
	h := scriptedModel(t,
		searchReply("nil channel", opencodeUsage(640, 0, 85, 0.000147)),
		answerReply("Bloquea para siempre [1]; cerrarlo provoca un panic [4]. Ver [9].", opencodeUsage(380, 600, 310, 0.000248)),
		searchReply("sql pool", opencodeUsage(300, 0, 20, 0.000042)),
	)
	cookie := chatCookie(t, ask(h, nil, "¿Qué pasa si leo de un canal sin inicializar?"))
	page := ask(h, cookie, "sql pool").Body.String()
	for _, want := range []string{
		`<div class="turn-user">¿Qué pasa si leo de un canal sin inicializar?</div>`,
		// Citations within range link to their source; [9] has no source and stays text.
		`Bloquea para siempre<sup><a href="#a0-1">[1]</a></sup>; cerrarlo provoca un panic<sup><a href="#a0-4">[4]</a></sup>. Ver [9].`,
		`<summary>4 sources from the Go docs</summary>`,
		`<li id="a0-4"><span class="num">4</span><div><a href="https://go.dev/ref/spec#Close">Close</a><q>`,
		// Per-request breakdown names the search the model asked for.
		`<tr><td>1 · search_go_docs(&#34;nil channel&#34;)</td><td>640</td><td>0</td><td>85</td><td>$0.00015</td></tr>`,
		`<tr><td>2 · answer</td><td>980</td><td>600</td><td>310</td><td>$0.00025</td></tr>`,
		// A turn without evidence shows its notice and still its usage.
		`No matching sources in this prototype`,
		"1 model request · 300 input (0 cached · 0% cache hit) · 20 output · $0.000042",
		`<summary>How these numbers work</summary>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page is missing %q", want)
		}
	}
}

func TestEmptyChatOffersStarterQuestionsAndTheme(t *testing.T) {
	_, h := newHistoryHarness(t)
	out := httptest.NewRecorder()
	h.ServeHTTP(out, httptest.NewRequest("GET", "http://127.0.0.1:8080/", nil))
	page := out.Body.String()
	for _, want := range []string{
		`<meta name="color-scheme" content="light dark">`,
		`<input type="radio" name="theme" id="theme-system" value="light dark" checked>`,
		`<input type="radio" name="theme" id="theme-light" value="light">`,
		`<input type="radio" name="theme" id="theme-dark" value="dark">`,
		`<button type="submit" name="question" value="¿Qué pasa si leo de un canal sin inicializar?">`,
		`<button type="submit" name="question" value="¿Cómo levanto un servidor HTTP en Go?">`,
		`<form method="post" action="/new">`,
		"test-model",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("empty chat is missing %q", want)
		}
	}
	if strings.Contains(page, "This chat:") {
		t.Error("empty chat shows a usage total")
	}
}
