package main

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// The global ? help: what each screen shows and all its keys, so the footer can stay short.
// Settings' ? explains the selected row instead, and ends with the screen's keys.

// screenHelp is the title and lines of a screen's help.
func (m *model) screenHelp() (string, []string) {
	var title string
	var l []string
	switch m.screen {
	case screenOverview:
		title = "Overview"
		l = []string{
			"The machine at a glance: the release and its updates, Halogen's state and address,",
			"memory, GPU and NPU, storage and the newest log lines.",
			"",
			"Keys:",
			"  ↑↓ k j        scroll one line",
			"  PgUp PgDn     scroll a page (also b and Space)",
			"  Home End      top, bottom (also g and G)",
			"  r             read everything again now (it refreshes by itself every 30 s)",
		}
	case screenEngine:
		title = "Engine"
		l = []string{
			"Halogen's own numbers, as halOS's engine collector reads them every second: requests,",
			"tokens per second, the prompt cache, the NPU models loaded and Halogen's events.",
			"When the collector is stopped, it shows only whether Halogen answers.",
			"",
			"Keys:",
			"  ↑↓ k j        scroll one line",
			"  PgUp PgDn     scroll a page (also b and Space)",
			"  Home End      top, bottom (also g and G)",
			"  r             read again now",
		}
	case screenLogs:
		title = "Logs"
		l = []string{
			"The journal, one source at a time. halOS's own polls of Halogen are left out.",
			"On the machine's display it shows only after an admin signs in: the journal can hold",
			"names and addresses of the machine's clients.",
			"",
			"Keys:",
			"  s →  S ←      next or previous source",
			"  ↑↓ k j        scroll one line (up is older)",
			"  PgUp PgDn     scroll a page (also b and Space)",
			"  Home          the oldest line shown (also g)",
			"  End           follow new lines again (also G)",
		}
	case screenHealth:
		title = "Health"
		l = []string{
			"History: CPU, memory, swap, disks, network, GPU, temperatures and power, kept 30 days",
			"by halos collect. Selftest (t): halOS's checklist of the hardware and its settings.",
			"",
			"Keys (history):",
			"  ← → [ ]       a shorter or longer span",
			"  ↑↓ k j        select a row",
			"  r             read the history again",
			"  t             the selftest",
			"",
			"Keys (selftest):",
			"  r             run the selftest (on the display: after an admin signs in)",
			"  f             problems only, or every line",
			"  ↑↓ k j        select a line",
			"  t             back to the history",
		}
	case screenSettings:
		title = "Settings"
		l = m.settingsKeys()
	}
	l = append(l, "", "Everywhere:", "  1-5, Tab      the screens (Shift-Tab goes back)", "  Ctrl-L        draw the screen again")
	if m.kiosk {
		l = append(l, "  L             sign in or out (changes need an admin's sign-in)")
	} else {
		l = append(l, "  q             quit")
	}
	return title, l
}

// settingsKeys is the Settings list's keys, for its help.
func (m *model) settingsKeys() []string {
	return []string{
		"Keys:",
		"  ↑↓ k j        select a row",
		"  Enter e       change it: halOS rows apply at once (after a question);",
		"                Halogen's options wait until you save them",
		"  ?  F1         help for the selected row",
		"  S             review the waiting changes and save them (one restart)",
		"  x             drop the waiting changes",
		"  R             restart Halogen (asks first)",
		"  c             only the options set in halogen.env, or all",
		"  r             read the settings again",
	}
}

// helpKey handles a key while the screen help is open: scroll, or close.
func (m *model) helpKey(k string) {
	p := m.help
	switch k {
	case "up", "k":
		p.top--
	case "down", "j":
		p.top++
	case "pgup", "b":
		p.top -= 10
	case "pgdown", "space":
		p.top += 10
	default:
		m.help = nil
		return
	}
	p.top = clamp(p.top, 0, max(0, len(p.lines)-1))
}

// helpPanel draws help lines in a panel rows high, scrolled to top, wrapped to the width.
func helpPanel(title string, lines []string, top, w, rows int) string {
	body := []string{}
	for _, l := range lines {
		ind := len(l) - len(strings.TrimLeft(l, " "))
		if lipgloss.Width(l) <= w-6 { // fits: keep its spacing (the examples line up)
			body = append(body, l)
			continue
		}
		for _, x := range wrapText(l, max(10, w-6-ind)) {
			body = append(body, strings.Repeat(" ", ind)+x)
		}
	}
	room := max(1, rows-3)
	top = clamp(top, 0, max(0, len(body)-room))
	end := min(len(body), top+room)
	shown := body[top:end]
	more := "any key closes"
	if len(body) > room {
		more = "↑↓ scroll, any other key closes"
	}
	shown = append(shown, "", sDim.Render(more))
	return panel("Help: "+cut(title, w-14), strings.Join(shown, "\n"), w, rows)
}
