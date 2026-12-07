package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func TestKiosk(t *testing.T) {
	c := daemonConfig(t)
	c.Auth = filepath.Join(t.TempDir(), "halos-auth")
	write(t, c.Auth, `#!/bin/bash
IFS= read -r -d '' u; IFS= read -r -d '' p
[ "$p" = "pw" ] || exit 1
[ "$u" = adm1 ] && exit 0
exit 2
`)
	os.Chmod(c.Auth, 0o755)
	c.Socket = filepath.Join(t.TempDir(), "api.sock")
	l, err := net.Listen("unix", c.Socket)
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	d := &daemon{c: c, acts: actions(), allowed: func(uint32) bool { return true },
		logf: func(f string, a ...any) {
			if len(a) > 0 {
				if s, ok := a[0].(string); ok {
					log.WriteString(s + "\n")
				}
			}
		}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go d.serve(ctx, l, 0)

	m := newModel(context.Background(), c)
	m.kiosk = true
	now := time.Unix(1_800_000_000, 0)
	m.now = func() time.Time { return now }
	run(m, m.readOS())
	run(m, m.readHal())
	run(m, m.readSettings())
	m.logs = append(m.logs, LogLine{Time: now, Unit: "halogen", Text: "client 10.1.2.3 asked"})

	// No quitting, and the journal is hidden.
	if m.key("q") != nil || m.ctx.Err() != nil || !strings.Contains(m.notice, "nothing to quit to") {
		t.Fatal("q quit the kiosk")
	}
	m.key("3")
	if out := ansi.Strip(m.render()); strings.Contains(out, "10.1.2.3") || !strings.Contains(out, "Locked") {
		t.Fatalf("the journal showed while locked:\n%s", out)
	}
	m.key("1")
	if strings.Contains(ansi.Strip(m.render()), "10.1.2.3") {
		t.Fatal("the overview showed the journal while locked")
	}

	// A change asks for a sign-in first, then runs.
	m.key("5")
	find := func(name string) int {
		for n, i := range m.shownSettings() {
			if m.settings[i].Name == name {
				return n
			}
		}
		t.Fatalf("no %s", name)
		return 0
	}
	m.setSel = find("HALOGEN_ACCESS_LOG")
	m.key("enter")
	m.key("home")
	m.key("down")
	m.key("enter")
	m.key("y")
	if m.login == nil || m.login.then == nil {
		t.Fatal("no sign-in asked")
	}
	if out := ansi.Strip(m.render()); !strings.Contains(out, "Sign in") || !strings.Contains(out, "Then: set HALOGEN_ACCESS_LOG") {
		t.Fatalf("sign-in not shown:\n%s", out)
	}
	typ := func(s string) {
		for _, r := range s {
			m.key(string(r))
		}
	}
	typ("adm1")
	m.key("enter")
	typ("bad")
	if out := ansi.Strip(m.render()); strings.Contains(out, "bad") || !strings.Contains(out, "•••") {
		t.Fatalf("the password showed:\n%s", out)
	}
	run(m, m.key("enter"))
	if m.login == nil || m.login.err != "Wrong name or password." || len(m.login.pass) != 0 {
		t.Fatalf("wrong password: %+v", m.login)
	}
	typ("pw")
	cmd := m.key("enter")
	msg := cmd()
	_, next := m.Update(msg)
	run(m, next)
	if m.signedIn != "adm1" || !strings.HasPrefix(m.notice, "Done: set HALOGEN_ACCESS_LOG") {
		t.Fatalf("after sign-in: %q %q", m.signedIn, m.notice)
	}
	if !strings.Contains(log.String(), "signed in on the display as adm1") {
		t.Errorf("halosd's journal line: %q", log.String())
	}
	m.key("3")
	if !strings.Contains(ansi.Strip(m.render()), "10.1.2.3") {
		t.Fatal("the journal stayed hidden after sign-in")
	}

	// Five minutes without a key sign out; L signs in and out; a non-admin is refused.
	now = now.Add(6 * time.Minute)
	m.key("1")
	if m.signedIn != "" || !strings.Contains(m.notice, "Signed out") {
		t.Fatal("no sign-out after 5 minutes")
	}
	m.key("L")
	typ("plain")
	m.key("tab")
	typ("pw")
	run(m, m.key("enter"))
	if m.login == nil || !strings.Contains(m.login.err, "isn't an admin") {
		t.Fatalf("non-admin: %+v", m.login)
	}
	m.key("esc")
	if m.login != nil || m.signedIn != "" {
		t.Fatal("esc")
	}
}
