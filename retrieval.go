package main

import (
	"slices"
	"strings"
	"unicode"
)

type source struct {
	Title, URL, Excerpt string
	// Each alternative is a group of terms that must all appear in the question.
	keywords [][]string
}

// Any question about nil channels retrieves every nil-channel fact, so the
// model can describe receive, send, select, and close together.
var nilChannelKeywords = [][]string{{"nil", "channel"}, {"nil", "canal"}}

// A deliberately small, curated corpus, not a crawler or a general search index.
var goDocSources = []source{
	{
		Title: "Receive operator", URL: "https://go.dev/ref/spec#Receive_operator",
		Excerpt:  "Receiving from a nil channel blocks forever.",
		keywords: nilChannelKeywords,
	},
	{
		Title: "Send statements", URL: "https://go.dev/ref/spec#Send_statements",
		Excerpt:  "A send on a nil channel blocks forever.",
		keywords: nilChannelKeywords,
	},
	{
		Title: "Select statements", URL: "https://go.dev/ref/spec#Select_statements",
		Excerpt:  "Since communication on nil channels can never proceed, a select with only nil channels and no default case blocks forever.",
		keywords: nilChannelKeywords,
	},
	{
		Title: "Close", URL: "https://go.dev/ref/spec#Close",
		Excerpt:  "Sending to or closing a closed channel causes a run-time panic. Closing the nil channel also causes a run-time panic.",
		keywords: nilChannelKeywords,
	},
	{
		Title: "Go statements", URL: "https://go.dev/ref/spec#Go_statements",
		Excerpt:  "A go statement starts a function call in a separate goroutine. The caller does not wait for it to finish.",
		keywords: [][]string{{"goroutine"}, {"goroutines"}},
	},
	{
		Title: "Defer statements", URL: "https://go.dev/ref/spec#Defer_statements",
		Excerpt:  "A defer statement schedules a function call to run just before the surrounding function returns. Its arguments are evaluated when the defer statement runs; multiple deferred calls execute in reverse order.",
		keywords: [][]string{{"defer"}},
	},
	{
		Title: "net/http: ListenAndServe", URL: "https://pkg.go.dev/net/http#ListenAndServe",
		Excerpt:  `To start a local HTTP server, use the standard library package net/http. Register a handler with http.HandleFunc("/", handler). The handler accepts an http.ResponseWriter and a *http.Request and writes the response to the writer. Then call http.ListenAndServe("127.0.0.1:8081", nil); nil uses the default router where http.HandleFunc registered the handler. ListenAndServe returns an error when it stops, so check that error.`,
		keywords: [][]string{{"servidor", "creo"}, {"servidor", "crear"}, {"servidor", "levantar"}, {"servidor", "http"}, {"http", "server"}, {"listenandserve"}},
	},
}

func retrieve(question string) []source {
	tokens := strings.FieldsFunc(strings.ToLower(question), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
	var matches []source
	for _, candidate := range goDocSources {
		if matchesKeywords(candidate.keywords, tokens) {
			matches = append(matches, candidate)
		}
	}
	return matches
}

func matchesKeywords(alternatives [][]string, tokens []string) bool {
	for _, group := range alternatives {
		all := true
		for _, word := range group {
			if !slices.Contains(tokens, word) {
				all = false
				break
			}
		}
		if all {
			return true
		}
	}
	return false
}
