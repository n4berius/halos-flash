package main

import (
	"fmt"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// typeValue marks the pick list's "type a value" line.
const typeValue = "\x00type"

// editor is the Settings screen's preview editor: a pick list or a line to type in, checked
// as the settings screen checks it. Its answer goes into m.preview, never to a file.
type editor struct {
	idx    int
	pick   []Choice
	sel    int
	typing bool
	input  []rune
	err    string
	ask    *Request // applying the tried value through halosd: asked once, Enter applies
	value  string
	// A row with a second value (Kind.Then): first is the first value once chosen; held is a
	// secret's first typing, waiting for the same again.
	first   string
	second  bool
	held    string
	holding bool
}

// kind is the Kind the editor asks for now: the row's, or its second one.
func (e *editor) kind(s Setting) *Kind {
	if e.second && s.Kind != nil {
		return s.Kind.Then
	}
	return s.Kind
}

// setKind fills the pick list (or opens typing) for k, with cur selected.
func (e *editor) setKind(k *Kind, cur string, option bool) {
	e.pick, e.sel, e.typing, e.input, e.err = nil, 0, false, nil, ""
	if option {
		e.pick = append(e.pick, Choice{"", "Halogen's default: remove the line"})
	}
	switch {
	case k != nil && len(k.Choices) > 0:
		e.pick = append(e.pick, k.Choices...)
	case k != nil && len(k.Presets) > 0:
		for _, p := range k.Presets {
			e.pick = append(e.pick, Choice{p, ""})
		}
		e.pick = append(e.pick, Choice{typeValue, "type a value…"})
	default:
		if len(e.pick) > 0 {
			e.pick = append(e.pick, Choice{typeValue, "type a value…"})
		} else {
			e.typing = true
		}
	}
	for i, c := range e.pick {
		if c.Value == cur && cur != "" {
			e.sel = i
		}
	}
	if e.typing && (k == nil || !k.Secret) {
		e.input = []rune(cur)
	}
}

type settingsMsg struct {
	list []Setting
	err  error
}

func (m *model) readSettings() tea.Cmd {
	cfg, ctx, o, h := m.cfg, m.ctx, m.osInfo, m.hal
	return func() tea.Msg { l, err := readSettings(ctx, cfg, o, h); return settingsMsg{l, err} }
}

// appliesHere: halosd can apply some value of this halOS row (apply.go's request), so Enter
// changes it for real rather than only previewing it.
func appliesHere(s Setting) bool {
	if s.option() || !editable(s) { // options wait for S; fixed and ignored ones don't change here
		return false
	}
	probes := []string{s.Value, "on", "off", "self-signed", "bundled", "dhcp", "x", "x\x00y"}
	if s.Kind != nil {
		for _, c := range s.Kind.Choices {
			probes = append(probes, c.Value)
		}
	}
	for _, v := range probes {
		if _, ok := s.request(v); ok {
			return true
		}
	}
	return false
}

func editable(s Setting) bool {
	return !strings.HasPrefix(s.Group, "Halogen: fixed") && !strings.HasPrefix(s.Group, "In halogen.env")
}

// shownSettings: every setting, or with c only those halogen.env sets and those with a change waiting.
func (m *model) shownSettings() []int {
	var out []int
	for i, s := range m.settings {
		_, p := m.preview[s.Name]
		if s.Group == modelGroup && m.hs.loaded {
			_, p = m.hsRowValue(s.Name) // a model row with a change waiting
		}
		if !m.setOnly || s.Source == "halogen.env" || p {
			out = append(out, i)
		}
	}
	return out
}

func (m *model) openEditor(idx int) {
	s := m.settings[idx]
	switch s.Name {
	case rowFlash:
		m.openHS(hsFlash)
		return
	case rowDrafter:
		m.openHS(hsDrafter)
		return
	case rowNPU, npuKey:
		m.openHS(hsNPU)
		return
	case rowProfiles:
		m.openHS(hsProfiles)
		return
	case rowPulls:
		m.openHS(hsPulls)
		return
	case rowPreview:
		m.openHS(hsPreview)
		return
	}
	if !editable(s) {
		m.notice = s.Name + " can't be changed here: " + s.Command
		return
	}
	if s.Name == "UPS" { // its value is a description (target, boot state), and halosd has no ups action yet
		m.notice = "UPS isn't changeable on this screen yet. An admin runs: " + s.Command
		return
	}
	if s.Kind != nil && s.Kind.Kind == "choice" && len(s.Kind.Choices) == 0 {
		m.notice = s.Name + ": this machine offers nothing to choose from."
		return
	}
	e := &editor{idx: idx}
	cur := s.Value
	if v, ok := m.preview[s.Name]; ok {
		cur = v
	}
	if s.Kind != nil && s.Kind.Then != nil {
		cur = "" // a row of two values shows a summary, not a value to start from
	}
	e.setKind(s.Kind, cur, s.option())
	m.edit, m.notice = e, ""
}

// try keeps a value as a preview once it passes the option's check.
func (m *model) try(v string) {
	e := m.edit
	s := m.settings[e.idx]
	if s.Kind != nil && s.Kind.Then != nil {
		m.tryPair(v)
		return
	}
	if v != "" || !s.option() {
		if why := s.Kind.check(v); why != "" {
			e.err = "The value " + why + "."
			return
		}
		if v == "" {
			e.err = "Type a value."
			return
		}
	}
	shown := v
	if v == "" {
		shown = "Halogen's default"
	}
	if s.option() { // halogen.env's options wait, and S saves them all with one restart
		now := ""
		if s.Source == "halogen.env" {
			now = s.Value
		}
		if v == now {
			delete(m.preview, s.Name)
			m.notice = s.Name + " is " + shown + " already; nothing waits for it."
		} else {
			m.preview[s.Name] = v
			m.notice = s.Name + " → " + shown + ". It waits to be saved: S shows every change and saves them together."
		}
		m.edit = nil
		return
	}
	if req, ok := s.request(v); ok {
		e.ask, e.value, e.err = &req, v, ""
		return
	}
	m.preview[s.Name] = v
	m.notice = "Preview only, nothing was saved: " + s.Name + " → " + shown + ". halosd can't change this one; to change it: " + s.Command
	m.edit = nil
}

// tryPair is try for a row of two values: the first is kept and the second asked; a secret
// second value is typed twice. The pair goes to halosd as one request, and a secret never
// goes into the preview or onto the screen.
func (m *model) tryPair(v string) {
	e := m.edit
	s := m.settings[e.idx]
	if !e.second {
		if why := s.Kind.check(v); why != "" || v == "" {
			if v == "" {
				why = "is empty"
			}
			e.err = "The value " + why + "."
			return
		}
		e.first, e.second = v, true
		e.setKind(s.Kind.Then, "", false)
		return
	}
	k := s.Kind.Then
	if k.Secret {
		if why := adminPasswordOK(e.first, v); why != nil {
			e.err, e.input = "The password: "+why.Error()+".", nil
			return
		}
		if !e.holding {
			e.held, e.holding, e.input, e.err = v, true, nil, ""
			return
		}
		if v != e.held {
			e.held, e.holding, e.input, e.err = "", false, nil, "They differ. Type the password again."
			return
		}
	} else if why := k.check(v); why != "" || v == "" {
		if v == "" {
			why = "is empty"
		}
		e.err = "The value " + why + "."
		return
	}
	if req, ok := s.request(e.first + "\x00" + v); ok {
		shown := v
		if k.Secret {
			shown = "(password)"
		}
		e.ask, e.value, e.err, e.held = &req, e.first+": "+shown, "", ""
		return
	}
	e.err = "This can't be applied here: " + s.Command
}

func (m *model) editKey(k string) tea.Cmd {
	e := m.edit
	switch k {
	case "ctrl+c":
		m.cancel()
		return tea.Quit
	case "esc":
		if e.ask != nil {
			m.notice = "Not applied: " + m.settings[e.idx].Name + " stays as it is."
			m.edit = nil
			return nil
		}
		if e.typing && len(e.pick) > 0 {
			e.typing, e.err = false, ""
			return nil
		}
		if e.second { // back to the first value (the account)
			s := m.settings[e.idx]
			first := e.first
			e.second, e.first, e.held, e.holding = false, "", "", false
			e.setKind(s.Kind, first, false)
			return nil
		}
		m.edit = nil
		return nil
	}
	if e.ask != nil {
		if k == "enter" || k == "y" {
			req, name := *e.ask, m.settings[e.idx].Name
			m.edit = nil
			return m.apply(name, req)
		}
		return nil
	}
	if e.typing {
		switch k {
		case "enter":
			m.try(string(e.input))
		case "backspace":
			if len(e.input) > 0 {
				e.input = e.input[:len(e.input)-1]
			}
			e.err = ""
		case "ctrl+u":
			e.input, e.err = nil, ""
		case "space":
			e.input = append(e.input, ' ')
		default:
			if utf8.RuneCountInString(k) == 1 && clean(k) == k && len(e.input) < maxValue {
				e.input = append(e.input, []rune(k)...)
				e.err = ""
			}
		}
		return nil
	}
	switch k {
	case "up", "k":
		e.sel--
	case "down", "j":
		e.sel++
	case "home", "g":
		e.sel = 0
	case "end", "G":
		e.sel = len(e.pick) - 1
	case "enter", "space":
		c := e.pick[e.sel]
		if c.Value == typeValue {
			e.typing, e.input, e.err = true, nil, ""
			return nil
		}
		m.try(c.Value)
		return nil
	}
	e.sel = clamp(e.sel, 0, max(0, len(e.pick)-1))
	return nil
}

func (m *model) settingsKey(k string) tea.Cmd {
	shown := m.shownSettings()
	if m.askRestart {
		m.askRestart = false
		if k == "enter" || k == "y" {
			return m.apply("", Request{Action: "halogen-restart"})
		}
		m.notice = "Halogen wasn't restarted."
		return nil
	}
	switch k {
	case "R":
		m.askRestart, m.notice = true, ""
		return nil
	case "S":
		m.openReview()
		return nil
	case "?", "f1":
		if len(shown) > 0 {
			t, l := m.settingHelp(m.settings[shown[clamp(m.setSel, 0, len(shown)-1)]])
			l = append(append(l, ""), m.settingsKeys()...) // the footer shows only some of them
			m.hsView = &hsPicker{kind: hsHelp, title: t, lines: l}
		}
		return nil
	case "r":
		return m.readAll()
	case "enter", "e":
		if len(shown) > 0 {
			m.openEditor(shown[clamp(m.setSel, 0, len(shown)-1)])
		}
		return nil
	case "c":
		m.setOnly = !m.setOnly
		m.setSel = 0
		return nil
	case "x":
		m.clearChanges()
		m.notice = "Every change waiting was dropped; nothing was saved."
		return nil
	case "up", "k":
		m.setSel--
	case "down", "j":
		m.setSel++
	case "pgup", "b":
		m.setSel -= 10
	case "pgdown", "space":
		m.setSel += 10
	case "home", "g":
		m.setSel = 0
	case "end", "G":
		m.setSel = len(shown) - 1
	}
	m.setSel = clamp(m.setSel, 0, max(0, len(shown)-1))
	return nil
}

// wrapText breaks plain text to width w (no styles inside).
func wrapText(s string, w int) []string {
	if w < 8 {
		w = 8
	}
	var out []string
	for _, para := range strings.Split(s, "\n") {
		line := ""
		for _, word := range strings.Fields(para) {
			for lipgloss.Width(word) > w {
				if line != "" {
					out, line = append(out, line), ""
				}
				head, rest := cutWidth(word, w)
				out, word = append(out, head), rest
			}
			switch {
			case line == "":
				line = word
			case lipgloss.Width(line)+1+lipgloss.Width(word) <= w:
				line += " " + word
			default:
				out, line = append(out, line), word
			}
		}
		out = append(out, line)
	}
	return out
}

// cutWidth splits s at display width w (at least one rune), so wide characters can't overrun.
func cutWidth(s string, w int) (string, string) {
	r := []rune(s)
	n, width := 0, 0
	for n < len(r) {
		cw := lipgloss.Width(string(r[n]))
		if n > 0 && width+cw > w {
			break
		}
		width += cw
		n++
	}
	return string(r[:n]), string(r[n:])
}

func (m *model) settingValue(s Setting) string {
	if isHSRow(s.Name) {
		v, changed := m.hsRowValue(s.Name)
		if changed {
			return sWarn.Render("→ " + v)
		}
		return v
	}
	if v, ok := m.preview[s.Name]; ok {
		if v == "" {
			v = "default"
		}
		return sWarn.Render("→ " + v)
	}
	switch {
	case s.Value == "":
		if s.Default != "" {
			return sDim.Render("default: " + s.Default)
		}
		return sDim.Render("default")
	case s.Source == "halogen.env":
		return sBold.Render(s.Value)
	case !editable(s):
		return sDim.Render(s.Value)
	}
	return s.Value
}

func (m *model) settingsDetail(s Setting, w int) string {
	if isHSRow(s.Name) {
		return m.hsDetail(s, w)
	}
	var b []string
	label := func(l, v string) {
		for i, line := range wrapText(clean(v), max(8, w-11)) {
			if i == 0 {
				b = append(b, sDim.Render(fmt.Sprintf("%-10s ", l))+line)
			} else {
				b = append(b, strings.Repeat(" ", 11)+line)
			}
		}
	}
	if e := m.edit; e != nil && e.ask != nil {
		shown := e.value
		if shown == "" {
			shown = "Halogen's default (the line is commented out)"
		}
		b = append(b, sBold.Render(cut(s.Name, w)), "")
		label("Now", s.Value)
		label("New", shown)
		label("Runs", "halosd: "+describe(*e.ask))
		if ef := effect(*e.ask); ef != "" {
			label("Then", ef)
		}
		b = append(b, "", sWarn.Render(cut("Apply it to this machine?", w)),
			sDim.Render(cut("Enter (or y) applies it now, Esc leaves it as it is.", w)))
		return strings.Join(b, "\n")
	}
	if e := m.edit; e != nil {
		note := "Preview: nothing is saved yet."
		if s.option() {
			note = "The new value waits until S saves every change."
		}
		b = append(b, sBold.Render(cut(s.Name, w)), sWarn.Render(cut(note, w)), "")
		k := e.kind(s)
		if e.second {
			label("For", e.first)
			switch {
			case k != nil && k.Secret && e.holding:
				b = append(b, sDim.Render(cut("The same password again:", w)))
			case k != nil && k.Secret:
				b = append(b, sDim.Render(cut("The password (8 to 256 characters, no colon):", w)))
			}
		}
		if e.typing {
			in := string(e.input)
			if k != nil && k.Secret {
				in = strings.Repeat("•", len(e.input)) // as the sign-in box
			}
			room := max(4, w-4)
			if r := []rune(in); len(r) > room {
				in = "…" + string(r[len(r)-room+1:])
			}
			b = append(b, sAccent.Render("> ")+in+sAccent.Render("█"))
			if e.err != "" {
				b = append(b, wrapStyled(sBad, e.err, w)...)
			}
			if k != nil && k.Hint != "" {
				b = append(b, wrapStyled(sDim, k.Hint, w)...)
			}
			b = append(b, "", sDim.Render(cut("Enter tries it, Esc goes back, Ctrl-U clears.", w)))
		} else {
			for i, c := range e.pick {
				l := c.Value
				if c.Value == typeValue || c.Value == "" {
					l = c.Label
				} else if c.Label != "" {
					l += sDim.Render("  " + c.Label)
				}
				l = cut(l, w-2)
				if i == e.sel {
					l = selRow(w).Render(sAccent.Render(glyph("▸ ", "> ")) + l)
				} else {
					l = "  " + l
				}
				b = append(b, l)
			}
			if e.err != "" {
				b = append(b, wrapStyled(sBad, e.err, w)...)
			}
			b = append(b, "", sDim.Render(cut("↑↓ choose, Enter tries it, Esc cancels.", w)))
		}
		return strings.Join(b, "\n")
	}
	b = append(b, sBold.Render(cut(s.Name, w)))
	if s.About != "" {
		b = append(b, wrapText(s.About, w)...)
	}
	b = append(b, "")
	if s.Value == "" {
		label("Now", s.Source)
	} else {
		label("Now", s.Value+" ("+s.Source+")")
	}
	if s.Default != "" {
		label("Default", s.Default)
	}
	if s.option() && editable(s) {
		label("Takes", s.Kind.takes())
		if s.Kind != nil && s.Kind.Hint != "" {
			label("Hint", s.Kind.Hint)
		}
		if s.Kind != nil && len(s.Kind.Presets) > 0 {
			label("Presets", strings.Join(s.Kind.Presets, ", "))
		}
	}
	if v, ok := m.preview[s.Name]; ok {
		if v == "" {
			v = "Halogen's default"
		}
		if s.option() {
			label("Waiting", v+" (S saves it with the other changes)")
		} else {
			label("Preview", v+" (not saved)")
		}
	}
	switch {
	case !editable(s):
		label("Change it", s.Command)
	case s.option():
		label("Change it", "Enter here; S saves it with the other changes (or: "+s.Command+")")
	case appliesHere(s):
		label("Change it", "Enter here: it applies at once, after a question")
		label("Or run", s.Command)
	default:
		label("Change it", "not on this screen yet; an admin runs: "+s.Command)
	}
	return strings.Join(b, "\n")
}

func wrapStyled(st lipgloss.Style, s string, w int) []string {
	var out []string
	for _, l := range wrapText(clean(s), w) {
		out = append(out, st.Render(l))
	}
	return out
}

func (m *model) viewSettings(h int) string {
	var head []string
	head = append(head, sDim.Render(cut(" Enter changes a setting, ? explains it. Halogen's changes wait until S saves them together.", m.w)))
	if n := m.changeCount(); n > 0 {
		head = append(head, sWarn.Render(cut(fmt.Sprintf(" %d change(s) waiting: S reviews and saves them with one Halogen restart, x drops them", n), m.w)))
	}
	if n := len(m.preview) - len(m.optionChanges()); n > 0 {
		head = append(head, sDim.Render(cut(fmt.Sprintf(" %d preview(s) of switches this screen can't change (their commands are in Details; x clears)", n), m.w)))
	}
	if m.askRestart {
		head = append(head, sWarn.Render(cut(" Restart Halogen now? Requests in progress stop. Enter or y restarts, any other key doesn't.", m.w)))
	}
	if m.notice != "" {
		for _, l := range wrapText(m.notice, m.w-2) {
			head = append(head, sAccent.Render(" "+l))
		}
	}
	if m.setErr != "" {
		head = append(head, sBad.Render(cut(" "+m.setErr, m.w)))
	}
	if m.setOnly {
		head = append(head, sWarn.Render(" Showing what halogen.env sets and previews only (c: all)"))
	}
	if len(m.settings) == 0 {
		return strings.Join(head, "\n") + "\n\n " + sDim.Render("Reading the settings…")
	}
	if m.hsView != nil {
		return strings.Join(head, "\n") + "\n" + m.viewHS(max(6, h-len(head)))
	}
	shown := m.shownSettings()
	sel := clamp(m.setSel, 0, max(0, len(shown)-1))
	wide := m.w >= 110
	lw := m.w
	if wide {
		lw = m.w * 55 / 100
	}
	dw := m.w - 4
	if wide {
		dw = m.w - lw - 4
	}
	var cur Setting
	if len(shown) > 0 {
		cur = m.settings[shown[sel]]
	}
	detail := ""
	if len(shown) > 0 {
		detail = m.settingsDetail(cur, dw)
	}
	rows := h - len(head)
	if !wide && detail != "" {
		dl := strings.Split(detail, "\n")
		limit := max(4, rows/2)
		if m.edit != nil {
			limit = max(limit, rows-2) // the editor needs its choices and its input line
		}
		if len(dl) > limit-2 {
			dl = dl[:limit-2]
		}
		detail = panel("Details", strings.Join(dl, "\n"), m.w, 0)
		rows -= lipgloss.Height(detail)
	}
	rows = max(1, rows)

	// The list, with a heading over each group.
	nw := clamp(lw*35/100, 12, 26)
	var lines []string
	selLine, group := 0, ""
	for n, i := range shown {
		s := m.settings[i]
		if s.Group != group {
			group = s.Group
			lines = append(lines, sAccent.Render(cut(" "+group, lw)))
		}
		name := s.Name
		if strings.HasPrefix(s.Group, "Halogen") {
			name = strings.TrimPrefix(name, "HALOGEN_")
		}
		l := " " + fmt.Sprintf("%-*s", nw, cut(name, nw)) + " " + cut(m.settingValue(s), max(4, lw-nw-3))
		if n == sel {
			selLine = len(lines)
			l = selRow(lw).Render(l)
		}
		lines = append(lines, l)
	}
	start := 0
	if selLine >= rows {
		start = selLine - rows + 1
	}
	if selLine > 0 && start == selLine && start > 0 { // keep the group's heading in view when it fits
		start--
	}
	end := min(len(lines), start+rows)
	list := lines[start:end]
	for len(list) < rows {
		list = append(list, "")
	}
	body := lipgloss.NewStyle().Width(lw).MaxWidth(lw).Render(strings.Join(list, "\n"))
	if wide {
		dh := rows
		body = lipgloss.JoinHorizontal(lipgloss.Top, body, panel("Details", detail, m.w-lw, dh))
		return strings.Join(head, "\n") + "\n" + body
	}
	return strings.Join(head, "\n") + "\n" + body + "\n" + detail
}
