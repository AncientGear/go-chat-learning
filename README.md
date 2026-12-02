# Go Docs Chat

Ask a Go programming question in your browser. DeepSeek can request a search over a small, local catalog of Go documentation. The Go harness validates the request, runs the search, and sends the matching sources back to the model.

## Run locally

1. Install Go 1.25 or newer and have an API key covered by your [OpenCode Go subscription](https://opencode.ai/docs/go/).
2. In Bash, load the key without echoing it or putting it in shell history, then start the server:

   ```bash
   read -rsp 'OpenCode API key: ' OPENCODE_API_KEY; printf '\n'
   export OPENCODE_API_KEY
   go run .
   ```

3. Open <http://127.0.0.1:8080> and ask “¿Qué pasa si leo de un canal `nil`?” The answer should cite `[1]`; the numbered source list should link to the Go specification's **Receive operator** section. The server accepts that exact local address, not `localhost`. To try a standard library topic, ask “¿Cómo levantar un servidor en Go?” and look for the `net/http: ListenAndServe` source. The example uses port `8081` so it can run alongside the chat.

The default model is `deepseek-v4.1-flash`. Set `OPENCODE_MODEL` to override it (for example, `deepseek-v4-pro`). If the provider denies access, check the key's entitlement and the workspace's DeepSeek availability in [OpenCode Go settings](https://opencode.ai/docs/go/#enable-restricted-models). This prototype sends your question to OpenCode Go and consumes your allowance. A valid question starts one model request, even if nothing matches. Only a successful search triggers a second request. Keep it local; it has no user authentication or per-user quotas.

## Follow a request

| File | What to look for |
| --- | --- |
| `main.go` | Validates the browser form, reads the `chat_id` cookie, runs one turn, and renders the whole conversation. **New chat** forgets it. |
| `conversation.go` | In-memory conversation history: what the page shows, what is replayed to the model, and the limits below. |
| `agent.go` | Defines `search_go_docs`, validates the model's request, executes at most one local search, and builds the transcript. |
| `retrieval.go` | The catalog, source URLs, and token matching rules. The retriever sees the **tool query**, which may differ from the user's question. Any nil-channel query returns all four nil-channel facts: receive, send, `select`, and `close`. |
| `retrieval_test.go` | Which sources each query must retrieve, tested without any model. |
| `model.go` | Sends and parses Chat Completions messages. Every request in a conversation uses the same session ID. The browser never receives the API key. |
| `web/index.html` | The chat page: questions and answers, citations like `[4]` linked to their source (only numbers that match a retrieved source), collapsed sources, and per-answer usage with a per-request breakdown. The breakdown names the search the model asked for. The footer shows the chat total. The theme follows the system unless you pick Light or Dark (stored in `localStorage`). A small script adds Enter to send, a pending state, and opens the source list when you click a citation; the page works without it. |
| `page_test.go` | What an answer, a turn without sources, the empty state, and the theme control must render. |
| `main_test.go` | The same HTTP handler uses a fake OpenCode server. |
| `history_test.go` | Follow-up context, separate conversations, the limits, **New chat**, and a second question sent while one is still being answered. |

## Tokens, cache hit, and cost

Each answer shows its model requests, input tokens (and how many came from the provider's prompt cache), output tokens, and cost. The page also shows the chat total, including questions that got no answer: a search that finds nothing still costs one model request.

| Value | Source |
| --- | --- |
| Tokens | `usage.opencode.tokens` from each response: `input` (excluding cache reads), `cache_read`, `output`. Without that block, the standard `prompt_tokens`, `prompt_tokens_details.cached_tokens`, and `completion_tokens`. |
| Cache hit | Cached input tokens ÷ all input tokens. Replayed history is mostly cached, so follow-ups cost less than their size suggests. |
| Cost | `usage.opencode.list_cost`: what OpenCode computed for the request at the model's price, including peak hours. The app has no price table. On a Go plan, requests count toward your allowance instead of being charged, so this is what the request is worth, not a charge. If a response reports no cost, the page says “cost not reported”. |

`usage.go` turns the provider's usage block into these numbers; `usage_test.go` pins them with a fake model.

## Conversation history

Ask “¿Qué pasa si leo de un canal sin inicializar?”, then “¿Y si lo cierro antes de leer?”. The follow-up works because Go sends the earlier turn back to the model. The model has no memory between requests.

| Rule | Why |
| --- | --- |
| Only answered turns are replayed: the question, the tool call (with DeepSeek's `reasoning_content`), the tool result, and the answer. | The model remembers only evidence-backed answers. DeepSeek also requires its earlier `reasoning_content` when a request includes tools. |
| The model sees the last **6** answered turns; the page keeps the last **20** turns. | Every replayed message costs input tokens on every new question and consumes context window. |
| One question at a time per conversation; a second one gets HTTP `409`. | Two concurrent turns would interleave the transcript. |
| At most **100** conversations, the least recently used forgotten first. History lives in memory only. | Bounded memory; restarting the server forgets everything. |

The browser only holds a random `chat_id` cookie (`HttpOnly`, `SameSite=Strict`). The conversation stays on the server.

## Inspect the retrieval-to-model boundary

```bash
go test -v -run '^TestChatPage$/answers_using_a_retrieved_excerpt' .
```

The test uses no key. The fake model requests `search_go_docs({"query":"nil channel"})` rather than repeating the Spanish question. The test prints the retrieved evidence and checks that Go returns it as a `tool` message with the same `tool_call_id` and session ID. It also checks the source link in the returned page. The fake proves the transcript, not that DeepSeek will rewrite every paraphrase correctly.

## Explain the trade-off

- **Retrieval is not generation.** Go picks evidence deterministically; DeepSeek explains it. If the correct passage is missing, debug retrieval. If the right passage is present but the answer is wrong, debug generation.
- **A citation is not proof.** Go controls the candidate links, but it does not yet verify that each statement in the answer is supported by the cited source. The fake model verifies the system boundary, not DeepSeek's factual accuracy.
- **The model proposes; the harness executes.** RAG supplies evidence. The tool loop lets the model choose the search terms, but Go allows only the registered local search. Invalid or extra requests stop the turn. No search or no match means no answer is shown. The limit is one search, at most two model requests, and 60 seconds per question.
