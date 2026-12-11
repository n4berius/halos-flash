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
