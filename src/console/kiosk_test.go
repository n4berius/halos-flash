package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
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
	fakeUsers(t, &c, "root:x:0:\nwheel:x:10:adm1\nhalos-read:x:980:\n", "root:x:0:0::/root:/bin/bash\nadm1:x:1000:1000::/var/home/adm1:/bin/bash\n", "adm1:$6$x::::::\n")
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
	run(m, m.readAll())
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
	m.key("S")
	m.key("enter")
	if m.login == nil || m.login.then == nil {
		t.Fatal("no sign-in asked")
	}
	if out := ansi.Strip(m.render()); !strings.Contains(out, "Sign in") || !strings.Contains(out, "Then: settings-save (HALOGEN_ACCESS_LOG restart)") {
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
	if m.login == nil || !strings.HasPrefix(m.login.err, "Wrong name or password") || len(m.login.pass) != 0 {
		t.Fatalf("wrong password: %+v", m.login)
	}
	typ("pw")
	run(m, m.key("enter"))
	if m.signedIn != "adm1" || m.pending != nil || m.hsView == nil || m.hsView.kind != hsReview || !strings.Contains(m.notice, "Check the changes below") {
		t.Fatalf("the changes weren't shown again after sign-in: %q", m.notice)
	}
	if out := ansi.Strip(m.render()); !strings.Contains(out, "Review and save") || !strings.Contains(out, "HALOGEN_ACCESS_LOG") {
		t.Fatalf("review after sign-in:\n%s", out)
	}
	if b, _ := os.ReadFile(c.Configs + "/halogen.env"); strings.Contains(string(b), "HALOGEN_ACCESS_LOG=quiet") {
		t.Fatal("the change ran before the admin confirmed it")
	}
	run(m, m.key("y"))
	if !strings.HasPrefix(m.notice, "Saved.") {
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
	if m.login == nil || m.login.err != "Wrong name or password, or not an admin account." {
		t.Fatalf("non-admin: %+v", m.login)
	}
	m.key("esc")
	if m.login != nil || m.signedIn != "" {
		t.Fatal("esc")
	}

	// Ctrl-C in the Settings editor doesn't quit either; the selftest needs a sign-in.
	m.key("5")
	m.setSel = find("HALOGEN_ACCESS_LOG")
	m.key("enter")
	if m.key("ctrl+c") != nil || m.ctx.Err() != nil || m.edit != nil {
		t.Fatal("ctrl+c in the editor quit the kiosk")
	}
	m.key("4")
	m.key("t")
	if m.key("r") != nil || !strings.Contains(m.notice, "needs an admin's sign-in") {
		t.Fatalf("selftest ran while locked: %q", m.notice)
	}

	// A sign-in box left alone closes, and drops the change it holds.
	m.openLogin(&Request{Action: "halogen-restart"}, "")
	now = now.Add(2 * time.Minute)
	m.key("a")
	if m.login != nil || !strings.Contains(m.notice, "dropped") {
		t.Fatal("an old sign-in box stayed")
	}

	// After three wrong tries the next one waits, also after a restart of the console.
	m.fails = 0
	m.failsPath = filepath.Join(t.TempDir(), "sign-in")
	m.key("L")
	for i := 0; i < 3; i++ {
		m.login.user, m.login.pass, m.login.field = []rune("adm1"), []rune("no"), 1
		run(m, m.key("enter"))
	}
	m.login.pass = []rune("pw")
	if m.key("enter") != nil || !strings.HasPrefix(m.login.err, "Too many wrong tries") {
		t.Fatalf("no wait: %+v", m.login)
	}
	again := &model{failsPath: m.failsPath, now: m.now}
	again.loadFails()
	if again.fails != 3 || again.waitUntil.Unix() != m.waitUntil.Unix() {
		t.Fatalf("a restart forgot the wait: %d %v (want 3 %v)", again.fails, again.waitUntil, m.waitUntil)
	}
	// A wall clock stepped back since never makes the wait longer than a minute.
	far := filepath.Join(t.TempDir(), "sign-in")
	os.WriteFile(far, []byte(fmt.Sprintf("5000 %d\n", now.Add(time.Hour).Unix())), 0o600)
	stepped := &model{failsPath: far, now: m.now}
	stepped.loadFails()
	if stepped.fails != 999 || stepped.waitUntil.Sub(now) > time.Minute {
		t.Errorf("a far wait was taken as it is: %d %v", stepped.fails, stepped.waitUntil.Sub(now))
	}
	now = now.Add(time.Minute)
	m.login.at = now
	run(m, m.key("enter"))
	if m.signedIn != "adm1" {
		t.Fatalf("after the wait: %+v", m.login)
	}
	if _, err := os.Stat(m.failsPath); !os.IsNotExist(err) {
		t.Errorf("the tries outlived the sign-in: %v", err)
	}
	// 15 minutes in all, however many keys.
	for i := 0; i < 20; i++ {
		now = now.Add(time.Minute)
		m.key("1")
	}
	if m.signedIn != "" {
		t.Fatal("a sign-in lasted past 15 minutes")
	}
}

// On the display the kiosk redraws the whole screen when a setup step changes and every 30
// seconds, so a line the kernel or systemd wrote over it doesn't stay (a real machine's first-boot
// setup showed boxes drawn half over each other). Outside the kiosk it never does.
func TestKioskRepaints(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for _, kiosk := range []bool{false, true} {
		m := newModel(context.Background(), Config{})
		m.now = func() time.Time { return now }
		m.kiosk = kiosk
		m.repainted = now
		m.setup = &setupFlow{step: stepAdmin}
		if m.repaint(stepAdmin, tea.KeyPressMsg{}) || m.repaint(stepAdmin, sysTick{}) {
			t.Fatalf("kiosk=%v: a redraw with no step change, before 30 s", kiosk)
		}
		if got := m.repaint(-1, tea.KeyPressMsg{}); got != kiosk { // setup just began
			t.Fatalf("kiosk=%v: redraw when setup begins = %v", kiosk, got)
		}
		m.setup.step = stepBoot
		if got := m.repaint(stepAdmin, tea.KeyPressMsg{}); got != kiosk {
			t.Fatalf("kiosk=%v: redraw at a new step = %v", kiosk, got)
		}
		now = now.Add(kioskRepaint)
		if m.repaint(stepBoot, tea.KeyPressMsg{}) {
			t.Fatalf("kiosk=%v: only the system tick redraws by time", kiosk)
		}
		if got := m.repaint(stepBoot, sysTick{}); got != kiosk {
			t.Fatalf("kiosk=%v: redraw after 30 s = %v", kiosk, got)
		}
		if m.repaint(stepBoot, sysTick{}) {
			t.Fatalf("kiosk=%v: a second redraw right after the first", kiosk)
		}
	}
}

// On the Linux text console (TERM=linux) the screens use only characters its font has and reverse
// video for the selected tab.
func TestTextConsoleGlyphs(t *testing.T) {
	old := vt
	defer func() { vt = old }()
	for _, plain := range []bool{false, true} {
		vt = plain
		m := newModel(context.Background(), Config{})
		m.w, m.h = 140, 40
		out := m.render()
		for _, r := range []string{"▸", "░", "╭", "╰"} {
			if strings.Contains(out, r) == plain {
				t.Fatalf("vt=%v: %q shown=%v", plain, r, !plain)
			}
		}
		if plain && !strings.Contains(m.titleBar(), "\x1b[1;7m") && !strings.Contains(m.titleBar(), "\x1b[7;1m") {
			t.Fatalf("the selected tab isn't in reverse video: %q", m.titleBar())
		}
	}
}

// The tests draw the screens as a full terminal shows them, whatever TERM the test runs under.
func init() { vt = false }
