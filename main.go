package main

import (
	"bytes"
	"embed"
	"html/template"
	"log"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const localAddress = "127.0.0.1:8080"

//go:embed web/index.html
var pages embed.FS

var page = template.Must(template.New("index.html").Funcs(template.FuncMap{
	"inc":   func(i int) int { return i + 1 }, // 1-based source numbers, matching the [n] citations
	"comma": comma,
	"cites": cites,
	"usd":   usd,
}).ParseFS(pages, "web/index.html"))

const chatCookieName = "chat_id"

// segment is plain answer text, or a citation [Ref] of an existing source.
type segment struct {
	Text string
	Ref  int
}

var citation = regexp.MustCompile(`\s?\[(\d{1,2})\]`)

// cites splits an answer at citations like [2], so the page can link each one
// to its source. A number without a matching source stays plain text.
func cites(answer string, sources int) []segment {
	var out []segment
	last := 0
	for _, m := range citation.FindAllStringSubmatchIndex(answer, -1) {
		n, _ := strconv.Atoi(answer[m[2]:m[3]])
		if n < 1 || n > sources {
			continue
		}
		out = append(out, segment{Text: answer[last:m[0]]}, segment{Ref: n})
		last = m[1]
	}
	return append(out, segment{Text: answer[last:]})
}

type pageData struct {
	Turns               []turn
	Spent               chatUsage
	Draft, Error, Model string
}

func chatID(r *http.Request) string {
	if c, err := r.Cookie(chatCookieName); err == nil {
		return c.Value
	}
	return ""
}

func newHandler(model modelClient) http.Handler {
	chats := newStore()
	show := func(w http.ResponseWriter, status int, id string, data pageData) {
		data.Turns, data.Spent, data.Model = chats.turns(id), chats.spent(id), model.model
		render(w, status, data)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		show(w, http.StatusOK, chatID(r), pageData{})
	})
	mux.HandleFunc("POST /new", func(w http.ResponseWriter, r *http.Request) {
		chats.forget(chatID(r))
		http.SetCookie(w, &http.Cookie{Name: chatCookieName, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		http.Redirect(w, r, "/", http.StatusSeeOther)
	})
	mux.HandleFunc("POST /{$}", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		if err := r.ParseForm(); err != nil {
			show(w, http.StatusBadRequest, chatID(r), pageData{Error: "Could not read the question."})
			return
		}
		q := strings.TrimSpace(r.PostForm.Get("question"))
		if q == "" || utf8.RuneCountInString(q) > 4000 {
			show(w, http.StatusBadRequest, chatID(r), pageData{Draft: q, Error: "Enter a question of 1 to 4,000 characters."})
			return
		}
		id, chat, history, err := chats.begin(chatID(r))
		http.SetCookie(w, &http.Cookie{Name: chatCookieName, Value: id, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		if err != nil {
			show(w, http.StatusConflict, id, pageData{Draft: q, Error: "A previous question is still being answered. Wait for it to finish, then try again."})
			return
		}
		result, err := runTurn(r.Context(), model, chat.session, history, q)
		t := turn{Question: q, Query: result.Query, Sources: result.Sources, Steps: result.Steps, Usage: result.Usage()}
		status := http.StatusOK
		switch {
		case err != nil:
			log.Printf("model request failed: %v", err)
			status = http.StatusBadGateway
			t.Notice = "The model could not answer. Check the server log."
		case len(result.Sources) == 0:
			t.Notice = "No matching sources in this prototype. Try asking about goroutines, defer, nil channels, or starting an HTTP server in Go."
		default:
			t.Answer = result.Answer
		}
		chats.finish(chat, t, result.Messages)
		show(w, status, id, pageData{})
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
