package main

// The console on the machine's own display (`halos console --kiosk`, halos-kiosk.service on
// tty1): the same screens, with no way out to a shell (q and Ctrl-C do nothing), the journal
// hidden, and changes locked until an admin signs in (a wheel account's name and password,
// checked by PAM through halos-auth). A sign-in lasts until L, or 5 minutes without a key.

import (
	"context"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

const unlockIdle = 5 * time.Minute

type login struct {
	user, pass []rune
	field      int // 0 the name, 1 the password
	err        string
	busy       bool
	then       *Request // the change that asked for the sign-in
	thenName   string
}

type loginMsg struct {
	user string
	code int
}

// unlocked: an admin signed in and pressed a key within the last 5 minutes. Outside the kiosk
// the console is already root's (sudo), so it is always unlocked.
func (m *model) unlocked() bool {
	return !m.kiosk || (m.signedIn != "" && m.now().Sub(m.lastKey) < unlockIdle)
}

func (m *model) openLogin(then *Request, name string) {
	m.login = &login{then: then, thenName: name}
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
		m.signedIn, m.lastKey, m.login = msg.user, m.now(), nil
		m.notice = "Signed in as " + msg.user + ". L signs out; 5 minutes without a key does too."
		if l.then != nil {
			return m.apply(l.thenName, *l.then)
		}
	case 1:
		l.err = "Wrong name or password."
	case 2:
		l.err = msg.user + " isn't an admin (the wheel group), so it can't change settings."
	default:
		l.err = "The password check failed. See the journal (sudo journalctl -t halos-auth) from a recovery console."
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
			line = sAccent.Render("▸ ") + line + sAccent.Render("█")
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
		panel("Locked", what+"\n\nPress L and sign in as an admin to see it.", min(60, m.w-4), 0))
}
