package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestScreenHelp(t *testing.T) {
	m := newModel(t.Context(), Config{})
	m.w, m.h = 80, 25
	for _, sc := range []int{screenOverview, screenEngine, screenLogs, screenHealth} {
		m.screen = sc
		foot := ansi.Strip(m.footer())
		if !strings.Contains(foot, "? help") || len([]rune(strings.TrimRight(foot, " "))) > 80 || strings.HasSuffix(strings.TrimRight(foot, " "), "…") {
			t.Errorf("screen %d: footer at 80 columns: %q", sc, foot)
		}
		m.key("?")
		if m.help == nil {
			t.Fatalf("screen %d: ? opened no help", sc)
		}
		out := ansi.Strip(m.render())
		if !strings.Contains(out, "Help: ") || !strings.Contains(out, "Everywhere:") && !strings.Contains(out, "scroll") {
			t.Errorf("screen %d: help not drawn:\n%s", sc, out)
		}
		m.key("down")
		if m.help == nil {
			t.Errorf("screen %d: scrolling closed the help", sc)
		}
		m.key("x")
		if m.help != nil || m.screen != sc {
			t.Errorf("screen %d: any other key should only close the help", sc)
		}
	}
	// The display's console: the sign-in key stays on the footer at 80 columns.
	m.kiosk, m.screen = true, screenSettings
	if foot := ansi.Strip(m.footer()); !strings.Contains(foot, "L sign in") || !strings.Contains(foot, "? help") {
		t.Errorf("kiosk Settings footer at 80 columns: %q", foot)
	}
	_, l := m.screenHelp()
	if !strings.Contains(strings.Join(l, "\n"), "R             restart Halogen") {
		t.Errorf("Settings' keys missing from its help: %q", l)
	}
}

func TestZoneCase(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "Europe"), 0o755)
	os.MkdirAll(filepath.Join(root, "America", "Argentina"), 0o755)
	for _, f := range []string{"Europe/Berlin", "America/Argentina/Buenos_Aires", "UTC"} {
		os.WriteFile(filepath.Join(root, f), []byte("TZif"), 0o644)
	}
	for in, want := range map[string]string{"europe/berlin": "Europe/Berlin", "utc": "UTC", "Europe/Berlin": "Europe/Berlin",
		"america/argentina/buenos_aires": "America/Argentina/Buenos_Aires", "mars/olympus": "mars/olympus", "../etc": "../etc"} {
		if got := zoneCase(root, in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

func TestHelpGivesWay(t *testing.T) {
	m := newModel(t.Context(), Config{})
	m.w, m.h, m.kiosk = 80, 25, true
	m.screen = screenLogs
	m.key("?") // locked Logs: nothing to explain, nothing hidden
	if m.help != nil {
		t.Error("help opened behind the locked Logs view")
	}
	m.screen = screenOverview
	m.key("?")
	m.key("L")
	if m.help != nil || m.login == nil || !strings.Contains(ansi.Strip(m.footer()), "Signing in") {
		t.Errorf("the sign-in box under the help: %v %q", m.help != nil, ansi.Strip(m.footer()))
	}
}

func TestSettingsChangeLabel(t *testing.T) {
	m := newModel(t.Context(), Config{})
	cases := []struct {
		s    Setting
		want string
	}{
		{Setting{Name: "HALOGEN_NPU_VERIFY", Group: "Halogen: fixed by halOS", Command: "none: it changes only with the image"}, "Change it  none: it changes only with the image"},
		{Setting{Name: "HALOGEN_MAX_TOK", Group: "Halogen: context", Command: "sudo halos settings"}, "Enter here; S saves it"},
		{Setting{Name: "Power profile", Group: "This machine", Command: "sudo halos power <profile>"}, "Enter here: it applies at once"},
		{Setting{Name: "UPS", Group: "This machine", Command: "sudo halos ups on <ups>@<host>"}, "not on this screen yet"},
	}
	for _, c := range cases {
		if out := ansi.Strip(m.settingsDetail(c.s, 200)); !strings.Contains(out, c.want) {
			t.Errorf("%s: want %q in\n%s", c.s.Name, c.want, out)
		}
	}
	m.settings = []Setting{cases[3].s}
	m.openEditor(0)
	if m.edit != nil || !strings.Contains(m.notice, "isn't changeable on this screen yet") {
		t.Errorf("the UPS row opened an editor: %q", m.notice)
	}
}
