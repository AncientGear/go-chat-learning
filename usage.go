package main

import (
	"fmt"
	"math"
	"strconv"
)

// wireUsage is the usage block of a Chat Completions response. OpenCode adds
// an "opencode" object with the tokens it billed and the cost it computed.
type wireUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	PromptDetails    struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	OpenCode *struct {
		ListCost *float64 `json:"list_cost"`
		Tokens   *struct {
			Input        int `json:"input"` // excludes cache reads and writes
			Output       int `json:"output"`
			CacheRead    int `json:"cache_read"`
			CacheWrite5m int `json:"cache_write_5m"`
			CacheWrite1h int `json:"cache_write_1h"`
		} `json:"tokens"`
	} `json:"opencode"`
}

// usage is one request's or several requests' tokens. Input includes cached tokens.
// A request that failed before any response (network error, HTTP error) counts
// as a request with no tokens and no cost.
type usage struct {
	Requests              int
	Input, Cached, Output int
	Cost                  float64
	costMissing           bool // some response reported tokens but no cost
}

func (w *wireUsage) normalize() usage {
	u := usage{Requests: 1, costMissing: true}
	if w == nil {
		return u
	}
	u.Input, u.Cached, u.Output = w.PromptTokens, w.PromptDetails.CachedTokens, w.CompletionTokens
	if oc := w.OpenCode; oc != nil {
		if t := oc.Tokens; t != nil {
			u.Input = t.Input + t.CacheRead + t.CacheWrite5m + t.CacheWrite1h
			u.Cached, u.Output = t.CacheRead, t.Output
		}
		if oc.ListCost != nil {
			u.Cost, u.costMissing = *oc.ListCost, false
		}
	}
	return u
}

func (u usage) add(v usage) usage {
	return usage{u.Requests + v.Requests, u.Input + v.Input, u.Cached + v.Cached, u.Output + v.Output, u.Cost + v.Cost, u.costMissing || v.costMissing}
}

func (u usage) CostKnown() bool { return !u.costMissing }

func (u usage) Total() int { return u.Input + u.Output }

// CacheHit is the share of input tokens served from the provider's prompt cache.
func (u usage) CacheHit() int {
	if u.Input == 0 {
		return 0
	}
	return int(math.Round(float64(u.Cached) * 100 / float64(u.Input)))
}

func (u usage) CostText() string {
	if u.costMissing {
		return "cost not reported"
	}
	return usd(u.Cost)
}

// usd shows two significant digits, so tiny per-request costs stay readable.
func usd(v float64) string {
	if v <= 0 {
		return "$0"
	}
	decimals := max(2, int(math.Ceil(-math.Log10(v)))+1)
	return fmt.Sprintf("$%.*f", decimals, v)
}

// comma formats 6425 as "6,425".
func comma(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
