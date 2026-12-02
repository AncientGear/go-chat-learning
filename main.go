package main

import (
	"bytes"
	"embed"
	"html/template"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

const localAddress = "127.0.0.1:8080"

//go:embed web/index.html
var pages embed.FS

var page = template.Must(template.ParseFS(pages, "web/index.html"))

type pageData struct {
	Question, Answer, Error string
	Sources                 []source
}

func newHandler(model modelClient) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		render(w, http.StatusOK, pageData{})
	})
	mux.HandleFunc("POST /{$}", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		if err := r.ParseForm(); err != nil {
			render(w, http.StatusBadRequest, pageData{Error: "Could not read the question."})
			return
		}
		q := strings.TrimSpace(r.PostForm.Get("question"))
		if q == "" || utf8.RuneCountInString(q) > 4000 {
			render(w, http.StatusBadRequest, pageData{Error: "Enter a question of 1 to 4,000 characters."})
			return
		}
		answer, sources, err := runTurn(r.Context(), model, q)
		if err != nil {
			log.Printf("model request failed: %v", err)
			render(w, http.StatusBadGateway, pageData{Question: q, Error: "The model could not answer. Check the server log."})
			return
		}
		if len(sources) == 0 {
			render(w, http.StatusOK, pageData{Question: q, Error: "No matching sources in this prototype. Try asking about goroutines, defer, nil channels, or starting an HTTP server in Go."})
			return
		}
		render(w, http.StatusOK, pageData{Question: q, Answer: answer, Sources: sources})
	})
	protection := http.NewCrossOriginProtection()
	protection.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Forbidden", http.StatusForbidden)
	}))
	originCheck := protection.Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != localAddress {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		originCheck.ServeHTTP(w, r)
	})
}

func render(w http.ResponseWriter, status int, data pageData) {
	var body bytes.Buffer
	if err := page.ExecuteTemplate(&body, "index.html", data); err != nil {
		http.Error(w, "Could not render the page.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(body.Bytes())
}

func main() {
	key := strings.TrimSpace(os.Getenv("OPENCODE_API_KEY"))
	if key == "" {
		log.Fatal("Set OPENCODE_API_KEY before starting the server.")
	}
	model := strings.TrimSpace(os.Getenv("OPENCODE_MODEL"))
	if model == "" {
		model = "deepseek-v4.1-flash"
	}
	client := &http.Client{
		Timeout:       60 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	app := &http.Server{
		Addr:              localAddress,
		Handler:           newHandler(modelClient{client, "https://opencode.ai/inference/go/openai/v1/chat/completions", key, model}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      70 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	log.Printf("Open http://%s (model: %s)", localAddress, model)
	log.Fatal(app.ListenAndServe())
}
