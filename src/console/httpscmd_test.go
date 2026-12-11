package main

import (
	"strings"
	"testing"
)

// caddyErrors replaced jq: only error lines' error field, the last three lines, control and
// format characters gone, each cut to 300 characters (not bytes).
func TestCaddyErrors(t *testing.T) {
	long := strings.Repeat("é", 400)
	journal := strings.Join([]string{
		`{"level":"info","error":"not an error line"}`,
		`not json at all`,
		`{"level":"error","msg":"no error field"}`,
		`{"level":"error","error":null}`,
		`{"level":"error","error":"first"}`,
		`{"level":"error","error":"second"}`,
		`{"level":"error","error":{"code":7}}`,
		`{"level":"error","error":"esc\u001b[31m bel\u0007 csi\u009b bidi‮ end"}`,
		`{"level":"error","error":"` + long + `"}`,
		``,
	}, "\n")
	got := caddyErrors(journal)
	want := []string{`{"code":7}`, "esc[31m bel csi bidi end", strings.Repeat("é", 300)}
	if len(got) != len(want) {
		t.Fatalf("got %d lines %q, want %q", len(got), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d: got %q, want %q", i, got[i], want[i])
		}
	}
	// An error with a line break counts as two output lines, as jq -r | tail -n 3 saw it.
	got = caddyErrors(`{"level":"error","error":"a"}` + "\n" + `{"level":"error","error":"b\nc\nd"}`)
	if strings.Join(got, "|") != "b|c|d" {
		t.Errorf("line breaks: got %q", got)
	}
}
