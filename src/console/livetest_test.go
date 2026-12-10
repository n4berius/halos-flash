package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// halos remote <host> api-key (no on or off) crashed the laptop client, and api-key status asked
// "It restarts Halogen ... Go ahead?" (a real laptop, December 2026). Every action with words now
// has them checked before anything is asked or sent.
func TestRemoteChecksWordsFirst(t *testing.T) {
	for name, a := range actions() {
		if len(a.args) == 0 || a.secret {
			continue
		}
		for _, words := range [][]string{{name}, {name, "status"}, append([]string{name}, make([]string, len(a.args)+1)...)} {
			var out, errw strings.Builder
			sent := false
			code := runRequest(words, strings.NewReader("y\n"), &out, &errw, "freyja",
				func(context.Context, Request) (Response, error) { sent = true; return Response{OK: true}, nil })
			if words[len(words)-1] == "status" && len(a.args) == 1 && a.args[0] == nil {
				continue // a free word ("status" could be a name): halosd's checks decide
			}
			if code != 2 || sent || strings.Contains(out.String(), "Go ahead") {
				t.Errorf("%v: code %d, sent %v, out %q, err %q", words, code, sent, out.String(), errw.String())
			}
		}
	}
	// effect never crashes on missing words.
	for name := range actions() {
		_ = effect(Request{Action: name})
	}
}

func TestStderrLevel(t *testing.T) {
	for text, want := range map[string]int{
		"INFO:     Started server process [901]":           6,
		"head last row: 1 passes split, 2 catch-up rows":   6,
		"WARNING: the KV pool is nearly full":              4,
		"ERROR: Exception in ASGI application":             3,
		"Traceback (most recent call last):":               3,
		"flash_serve: failed to open /models/x.hgn":        3,
		"serve_api: version 0.22.4, engine version 0.22.4": 6,
	} {
		if got := stderrLevel(text); got != want {
			t.Errorf("%q: %d, want %d", text, got, want)
		}
	}
	l, ok := parseJournal([]byte(`{"PRIORITY":"3","CONTAINER_NAME":"halogen","_UID":"970","_SYSTEMD_USER_UNIT":"halogen.service","MESSAGE":"INFO:     Application startup complete."}`))
	if !ok || l.Priority != 6 {
		t.Errorf("a container's INFO line: %+v", l)
	}
	l, _ = parseJournal([]byte(`{"PRIORITY":"3","_SYSTEMD_UNIT":"sshd.service","MESSAGE":"INFO is a word"}`))
	if l.Priority != 3 {
		t.Errorf("a system unit's own priority changed: %+v", l)
	}
}

// When Halogen first answers while the console runs, a box says so for 20 seconds; a key closes
// it. At the console's start (Halogen already up) nothing shows.
func TestReadyBox(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	m := newModel(context.Background(), Config{})
	m.now = func() time.Time { return now }
	m.endpoint = "ai.example.lan"
	m.Update(sysMsg{healthOK: true})
	if m.readyBox() != "" {
		t.Fatal("a box at the start")
	}
	m.Update(sysMsg{healthOK: false})
	m.Update(sysMsg{healthOK: true})
	if !strings.Contains(m.render(), "Halogen is ready") || !strings.Contains(m.render(), "ai.example.lan, port 8731") {
		t.Fatalf("no box:\n%s", m.render())
	}
	m.key("j")
	if m.readyBox() != "" {
		t.Fatal("a key didn't close it")
	}
	m.Update(sysMsg{healthOK: false})
	m.Update(sysMsg{healthOK: true})
	now = now.Add(readyShown)
	if m.readyBox() != "" {
		t.Fatal("still there after 20 s")
	}
}

func TestCollectorPollsHidden(t *testing.T) {
	poll := LogLine{Unit: "970/halogen.service", Text: `INFO:     10.89.0.1:41234 - "GET /cache HTTP/1.1" 200 OK`}
	if !isPoll(poll) {
		t.Fatal("the collector's /cache poll shows")
	}
	for _, l := range []LogLine{
		{Unit: "970/halogen.service", Text: `INFO:     10.89.0.1:41234 - "POST /v1/chat/completions HTTP/1.1" 200 OK`},
		{Unit: "970/halogen.service", Text: `INFO:     10.89.0.1:41234 - "GET /v1/models HTTP/1.1" 200 OK`},
		{Unit: "970/halogen.service", Text: `INFO:     10.89.0.1:41234 - "GET /cache HTTP/1.1" 500 Internal Server Error`},
		{Unit: "970/halogen.service", Text: `INFO:     10.89.0.1:41234 - "GET /cachex HTTP/1.1" 200 OK`},
		{Unit: "sshd.service", Text: `"GET /cache HTTP/1.1" 200`},
	} {
		if isPoll(l) {
			t.Fatalf("hidden: %+v", l)
		}
	}
}

// The log views look past the collector's polls for their last lines, and follow from the
// entry after the last one read.
func TestLogsSkipPollsInBacklog(t *testing.T) {
	d := t.TempDir()
	line := func(cur, msg string) string {
		return `{"__CURSOR":"` + cur + `","__REALTIME_TIMESTAMP":"1700000000000000","PRIORITY":"6","_UID":"970","_SYSTEMD_USER_UNIT":"halogen.service","MESSAGE":"` + msg + `"}`
	}
	var old strings.Builder
	old.WriteString(line("c0", "listening on :8731") + "\n")
	for i := range 20 {
		old.WriteString(line(fmt.Sprintf("c%d", i+1), `INFO:     10.89.0.1:4000 - \"GET /cache HTTP/1.1\" 200 OK`) + "\n")
	}
	write(t, d+"/old", old.String())
	write(t, d+"/new", line("c99", "a new line")+"\n")
	p := filepath.Join(d, "journalctl")
	write(t, p, "#!/bin/sh\necho \"$*\" >> "+d+"/args\ncase \"$*\" in *--after-cursor*) cat "+d+"/new ;; *) cat "+d+"/old ;; esac\n")
	os.Chmod(p, 0o755)
	c := defaultConfig()
	c.Journal = p
	got, err := apiLogs(context.Background(), c, "halogen", 1)
	if err != nil || len(got) != 1 || got[0].Text != "listening on :8731" {
		t.Fatalf("api logs: %v %+v", err, got)
	}
	ch := make(chan LogLine, 10)
	if err := followJournal(context.Background(), c, logSources[0], 1, ch); err != nil {
		t.Fatal(err)
	}
	close(ch)
	var texts []string
	for l := range ch {
		texts = append(texts, l.Text)
	}
	if strings.Join(texts, "|") != "listening on :8731|a new line" {
		t.Fatalf("followed: %q", texts)
	}
	args, _ := os.ReadFile(d + "/args")
	if !strings.Contains(string(args), "-n 20 ") || !strings.Contains(string(args), "-f --no-tail --after-cursor=c20 ") {
		t.Fatalf("journalctl was asked:\n%s", args)
	}
}
