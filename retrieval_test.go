package main

import (
	"slices"
	"testing"
)

func TestRetrieve(t *testing.T) {
	nilChannel := []string{"Receive operator", "Send statements", "Select statements", "Close"}
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"nil channel", nilChannel},
		{"canal nil", nilChannel},
		{"close nil channel", nilChannel},
		{"defer", []string{"Defer statements"}},
		{"http server", []string{"net/http: ListenAndServe"}},
		{"sql connection pool", nil},
	} {
		t.Run(tc.query, func(t *testing.T) {
			var got []string
			for _, s := range retrieve(tc.query) {
				got = append(got, s.Title)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("retrieve(%q) = %q, want %q", tc.query, got, tc.want)
			}
		})
	}
}
