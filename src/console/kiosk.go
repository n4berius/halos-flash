package main

// The console on the machine's own display (halos-kiosk.service on tty1): no way out to a shell,
// the journal hidden, and changes locked until an admin signs in (PAM through halos-auth). A
// sign-in lasts until L, or 5 minutes without a key.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

const (
	unlockIdle = 5 * time.Minute
	loginIdle  = time.Minute      // a sign-in box left this long is closed, and its change dropped
	signInMax  = 15 * time.Minute // a sign-in ends after this, keys or not
)

var loginName = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`) // halos-auth's and halosd's rule

type pendingApply struct {
	name string
	req  Request
}

type login struct {
	user, pass []rune
	field      int // 0 the name, 1 the password
	err        string
	busy       bool
	then       *Request // the change that asked for the sign-in
	thenName   string
	at         time.Time // the last key in the box
	fails      int       // wrong tries in a row, for the wait between them
	waitUntil  time.Time
}

type loginMsg struct {
	user string
	code int
}

// expire signs out an idle display, and hides an invitation code after two minutes or at the
// sign-out, so a passer-by can't use it to enrol a laptop as admin. It runs at every key and tick.
func (m *model) expire() {
	if m.signedIn != "" && !m.unlocked() {
		m.signedIn, m.notice = "", "Signed out (5 minutes without a key, or 15 minutes in all)."
		m.codeUntil = time.Time{}
	}
	if !m.codeUntil.IsZero() && (m.now().After(m.codeUntil) || m.kiosk && m.signedIn == "") {
		m.codeUntil = time.Time{}
		if strings.Contains(m.notice, "Code for ") {
			m.notice = "The invitation code is hidden now. If the laptop didn't enrol in time, invite it again."
		}
	}
}

// unlocked: an admin signed in and is active. Outside the kiosk the console is root's already.
func (m *model) unlocked() bool {
	return !m.kiosk || (m.signedIn != "" && m.now().Sub(m.lastKey) < unlockIdle && m.now().Sub(m.signedAt) < signInMax)
}

// failsFile keeps the wrong tries and the wait across a restart of the console
// (halos-kiosk.service's RuntimeDirectory, kept): a restart must not reset the wait.
const failsFile = "/run/halos-kiosk/sign-in"

// loadFails reads "<tries> <wait until, unix seconds>"; anything else counts as no tries.
func (m *model) loadFails() {
	if m.failsPath == "" {
		return
	}
	b, err := readSmall(m.failsPath, 64)
	if err != nil {
		return
	}
	var n int
	var until int64
	if k, _ := fmt.Sscanf(string(b), "%d %d", &n, &until); k == 2 && n >= 0 {
		m.fails = min(n, 999)
		if until > 0 {
			// The wall clock may have stepped back since (first boot's time sync): never more
			// than the longest wait, a minute.
			m.waitUntil = time.Unix(until, 0)
			if w := m.waitUntil.Sub(m.now()); w > time.Minute {
				m.waitUntil = m.now().Add(time.Minute)
			}
		}
	}
}

// saveFails writes them, or removes the file after a sign-in.
func (m *model) saveFails() {
	if m.failsPath == "" {
		return
	}
	if m.fails == 0 {
		os.Remove(m.failsPath)
		return
	}
	var until int64
	if !m.waitUntil.IsZero() {
		until = m.waitUntil.Unix()
	}
	os.MkdirAll(filepath.Dir(m.failsPath), 0o700)
	tmp := m.failsPath + ".new"
	if os.WriteFile(tmp, []byte(fmt.Sprintf("%d %d\n", m.fails, until)), 0o600) == nil {
		os.Rename(tmp, m.failsPath)
	}
}

func (m *model) openLogin(then *Request, name string) {
	m.login = &login{then: then, thenName: name, at: m.now(), fails: m.fails, waitUntil: m.waitUntil}
}

// checkLogin runs halos-auth with the name and password on its standard input.
func (m *model) checkLogin(user, pass string) tea.Cmd {
	ctx, path := m.ctx, m.cfg.Auth
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, path)
		cmd.Dir = "/"
		cmd.Env = []string{"PATH=/usr/sbin:/usr/bin", "LANG=C.UTF-8"}
		cmd.Stdin = strings.NewReader(user + "\x00" + pass + "\x00")
		code := 3
		if err := cmd.Run(); err == nil {
			code = 0
		} else if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() > 0 {
			code = ee.ExitCode()
		}
		return loginMsg{user, code}
	}
}

func (m *model) loginKey(k string) tea.Cmd {
	l := m.login
	if l.busy {
		return nil
	}
	in := &l.user
	if l.field == 1 {
		in = &l.pass
	}
	switch k {
	case "esc":
		m.login, m.notice = nil, "Not signed in; nothing was changed."
	case "tab", "down", "up", "shift+tab":
		l.field = 1 - l.field
	case "enter":
		if l.field == 0 {
			l.field = 1
			return nil
		}
		if len(l.user) == 0 || len(l.pass) == 0 {
			l.err = "Type your name and password."
			return nil
		}
		if w := l.waitUntil.Sub(m.now()); w > 0 {
			l.err = "Too many wrong tries: wait " + w.Round(time.Second).String() + "."
			return nil
		}
		if !loginName.MatchString(string(l.user)) || len(string(l.pass)) > 400 {
			return func() tea.Msg { return loginMsg{string(l.user), 1} }
		}
		l.busy, l.err = true, ""
		return m.checkLogin(string(l.user), string(l.pass))
	case "backspace":
		if len(*in) > 0 {
			*in = (*in)[:len(*in)-1]
		}
	case "ctrl+u":
		*in = nil
	case "space":
		if l.field == 1 {
			l.pass = append(l.pass, ' ')
		}
	default:
		if utf8.RuneCountInString(k) == 1 && clean(k) == k && len(*in) < 256 {
			*in = append(*in, []rune(k)...)
			l.err = ""
		}
	}
	return nil
}

func (m *model) loggedIn(msg loginMsg) tea.Cmd {
	l := m.login
	if l == nil {
		return nil
	}
	l.busy = false
	for i := range l.pass {
		l.pass[i] = 0
	}
	l.pass = nil
	switch msg.code {
	case 0:
		m.signedIn, m.lastKey, m.login, m.fails = msg.user, m.now(), nil, 0
		m.saveFails()
		m.signedAt = m.now()
		m.notice = "Signed in as " + msg.user + ". L signs out; so do 5 minutes without a key, and 15 minutes in all."
		if l.then != nil && l.then.Action == "settings-save" {
			// Show the changes again, so the admin sees what a passer-by may have queued.
			m.openReview()
			if m.hsView != nil {
				m.notice = "Signed in as " + msg.user + ". Check the changes below; Enter saves them, Esc doesn't."
			}
		} else if l.then != nil && (strings.HasPrefix(l.then.Action, "account-") || l.then.Action == "device-invite" ||
			l.then.Action == "reboot" || l.then.Action == "rollback") {
			// An account change (a password too), a restart or a rollback chosen before the sign-in
			// may be a passer-by's: never one key away from applying it. The admin chooses it again.
			m.notice = "Signed in as " + msg.user + ". " + l.thenName + " wasn't applied: open it again (Enter) and type it yourself."
			if l.then.Action == "reboot" || l.then.Action == "rollback" {
				m.notice = "Signed in as " + msg.user + ". " + l.thenName + " wasn't applied: open it again (Enter) and choose it yourself."
			}
		} else if l.then != nil {
			m.pending = &pendingApply{l.thenName, *l.then}
			m.notice = "Signed in as " + msg.user + ". Apply " + describe(*l.then) + "? Enter or y applies it, any other key doesn't."
		}
	case 1, 2:
		// The same answer for a wrong password and a right one of an account that isn't an
		// admin, so the display tells nobody which passwords are right.
		m.fails++
		l.fails = m.fails
		if m.fails >= 3 {
			m.waitUntil = m.now().Add(min(time.Duration(1<<min(m.fails-3, 6))*time.Second*2, time.Minute))
			l.waitUntil = m.waitUntil
		}
		m.saveFails()
		l.err = "Wrong name or password, or not an admin account."
	default:
		l.err = "The password check itself failed. Try again, or restart the machine. An admin finds the details on the Logs screen."
	}
	return nil
}

func (m *model) viewLogin(h int) string {
	l := m.login
	w := min(60, m.w-4)
	field := func(label string, v []rune, on, hide bool) string {
		s := string(v)
		if hide {
			s = strings.Repeat("•", len(v))
		}
		if r := []rune(s); len(r) > w-16 {
			s = "…" + string(r[len(r)-(w-17):])
		}
		line := sDim.Render(label) + s
		if on {
			line = sAccent.Render(glyph("▸ ", "> ")) + line + sAccent.Render("█")
		} else {
			line = "  " + line
		}
		return line
	}
	b := []string{
		"An admin's sign-in is needed to change this machine.",
		"",
		field("Name      ", l.user, l.field == 0, false),
		field("Password  ", l.pass, l.field == 1, true),
		"",
	}
	if l.then != nil {
		b = append(b, sDim.Render(cut("Then: "+describe(*l.then), w)))
	}
	switch {
	case l.busy:
		b = append(b, sWarn.Render("Checking…"))
	case l.err != "":
		b = append(b, wrapStyled(sBad, l.err, w)...)
	}
	b = append(b, "", sDim.Render(cut("Enter goes on, Tab changes field, Esc cancels.", w)))
	box := panel("Sign in", strings.Join(b, "\n"), w+4, 0)
	return lipgloss.Place(m.w, h, lipgloss.Center, lipgloss.Center, box)
}

func (m *model) viewLocked(h int, what string) string {
	return lipgloss.Place(m.w, h, lipgloss.Center, lipgloss.Center,
		panel("Locked", strings.Join(wrapText(what, min(60, m.w-4)-4), "\n")+"\n\nPress L and sign in as an admin to see it.", min(60, m.w-4), 0))
}
