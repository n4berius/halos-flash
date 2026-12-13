package main

// The Settings screen's pickers and boxes for the Halogen model part (halsetup.go): the Flash
// checkpoint by family and author, the draft heads, the NPU model checklist, saved settings, a
// help box (?) and the review of every change waiting (S), which saves them together.

import (
	"fmt"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// The Settings rows that open a picker instead of the editor.
const (
	rowFlash    = "Flash checkpoint"
	rowDrafter  = "Draft heads"
	rowNPU      = "NPU models"
	rowProfiles = "Saved settings"
	modelGroup  = "Halogen: model"
)

func isHSRow(name string) bool {
	return name == rowFlash || name == rowDrafter || name == rowNPU || name == rowProfiles || name == rowPulls || name == rowPreview
}

const (
	hsFlash = iota
	hsDrafter
	hsNPU
	hsProfiles
	hsHelp
	hsReview
)

// hsPicker is what shows over the Settings list: a picker, the help box or the review.
type hsPicker struct {
	kind   int
	sel    int
	top    int // the help box's first line
	typing bool
	input  []rune
	err    string
	title  string
	lines  []string // the help box's text
	back   *hsPicker

	ask     *Request // a download to start or stop, asked first (pullview.go)
	askText string
}

// selRow: the selected line of a list, reverse video on the text console.
func selRow(w int) lipgloss.Style {
	if vt {
		return lipgloss.NewStyle().Reverse(true).Width(w)
	}
	return lipgloss.NewStyle().Background(cBarBg).Width(w)
}

// readAll reads the Settings list and what halos settings --state says (checkpoints, saved
// settings, halogen.env's hash). The 30 s refresh reads only the list.
func (m *model) readAll() tea.Cmd {
	return tea.Batch(m.readSettings(), m.readSetup(), m.readPulls())
}

func (m *model) openHS(kind int) {
	if !m.hs.loaded {
		m.notice = "Still reading the checkpoints and saved settings…"
		if m.hs.err != "" {
			m.notice = m.hs.err + " (r reads again)"
		}
		return
	}
	if kind == hsPulls { // needs nothing else read: the jobs come from halos pulls
		m.hsView, m.notice = &hsPicker{kind: kind}, ""
		return
	}
	if kind == hsNPU && !m.hs.edition {
		m.notice = "This is the no-NPU edition: no models run on the NPU. To use them: sudo halos npu on (the Edition setting)."
		return
	}
	p := &hsPicker{kind: kind}
	switch kind {
	case hsPreview:
		for i, r := range m.previewRows() {
			if !r.off && r.e.Name == m.hs.st.Preview {
				p.sel = i
			}
		}
	case hsFlash:
		items := m.flashItems()
		for i, it := range items {
			if it.row != nil && it.row.name == m.hs.chosen() {
				p.sel = i
			}
		}
		p.sel = nextSelectable(items, p.sel, 1)
	}
	m.hsView, m.notice = p, ""
}

// --- the Flash list ------------------------------------------------------------------------

// flashItem: one line of the Flash picker: a family heading, an author, or a checkpoint.
type flashItem struct {
	head string
	by   string
	row  *flashRow
}

func (m *model) flashItems() []flashItem {
	auto := flashRow{name: "auto", status: "", ok: true,
		note: "chosen by memory: Qwen3.8-27B on a machine with less than 100 GiB when it is downloaded, else the official checkpoint"}
	items := []flashItem{{row: &auto}}
	for _, f := range m.hs.flashRows() {
		items = append(items, flashItem{head: f.label})
		by := ""
		for i := range f.rows {
			r := f.rows[i]
			if r.by != by {
				by = r.by
				items = append(items, flashItem{by: by})
			}
			items = append(items, flashItem{row: &r})
		}
	}
	return items
}

func nextSelectable(items []flashItem, from, dir int) int {
	for i := from; i >= 0 && i < len(items); i += dir {
		if items[i].row != nil {
			return i
		}
	}
	for i := from; i >= 0 && i < len(items); i -= dir {
		if items[i].row != nil {
			return i
		}
	}
	return 0
}

// --- keys ----------------------------------------------------------------------------------

func (m *model) hsKey(k string) tea.Cmd {
	p := m.hsView
	if k == "ctrl+c" && !m.kiosk {
		m.cancel()
		return tea.Quit
	}
	if p.typing {
		switch k {
		case "esc", "ctrl+c":
			p.typing, p.input, p.err = false, nil, ""
		case "enter":
			if p.kind == hsNPU { // your own NPU checkpoint's repository
				repo := strings.TrimSpace(string(p.input))
				if why := checkRepo(repo); why != "" {
					p.err = why
					return nil
				}
				p.typing, p.input = false, nil
				askPull(p, Request{Action: "pull", Args: []string{"npu", repo}},
					"Download "+repo+" from Hugging Face in the background? Halogen's probe picks its folder and fetches its NPU programs; Halogen keeps serving. Tick it here once it is done. Enter or y downloads, Esc doesn't.")
				return nil
			}
			name := string(p.input)
			if !profileName.MatchString(name) {
				p.err = "Use letters, digits, dots, dashes and underscores (up to 64), starting with a letter or digit."
				return nil
			}
			if !contains(m.hs.profSave, name) {
				m.hs.profSave = append(m.hs.profSave, name)
			}
			delete(m.hs.profDel, name)
			p.typing, p.input, p.err = false, nil, ""
			m.hsView = nil
			m.notice = "Saved settings " + name + " wait to be written: S saves them with the other changes (the settings as they are after saving)."
		case "backspace":
			if len(p.input) > 0 {
				p.input = p.input[:len(p.input)-1]
			}
		case "ctrl+u":
			p.input = nil
		default:
			if utf8.RuneCountInString(k) == 1 && clean(k) == k && (len(p.input) < 64 || p.kind == hsNPU && len(p.input) < 200) {
				p.input = append(p.input, []rune(k)...)
				p.err = ""
			}
		}
		return nil
	}
	if p.kind == hsHelp {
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
			m.hsView = p.back
			return nil
		}
		p.top = clamp(p.top, 0, max(0, len(p.lines)-1))
		return nil
	}
	if p.ask != nil {
		return m.answerAsk(p, k)
	}
	if k == "esc" || (k == "ctrl+c" && m.kiosk) {
		m.hsView = nil
		return nil
	}
	if k == "?" || k == "f1" {
		m.hsView = &hsPicker{kind: hsHelp, back: p}
		m.hsView.title, m.hsView.lines = m.pickerHelp(p)
		return nil
	}
	switch p.kind {
	case hsFlash:
		return m.flashKey(p, k)
	case hsDrafter:
		m.drafterKey(p, k)
	case hsNPU:
		m.npuKey(p, k)
	case hsProfiles:
		m.profilesKey(p, k)
	case hsReview:
		return m.reviewKey(k)
	case hsPulls:
		return m.pullsKey(p, k)
	case hsPreview:
		m.previewKey(p, k)
	}
	return nil
}

func moveSel(sel int, k string, n int) int {
	switch k {
	case "up", "k":
		sel--
	case "down", "j":
		sel++
	case "pgup", "b":
		sel -= 10
	case "pgdown":
		sel += 10
	case "home", "g":
		sel = 0
	case "end", "G":
		sel = n - 1
	}
	return clamp(sel, 0, max(0, n-1))
}

func (m *model) flashKey(p *hsPicker, k string) tea.Cmd {
	items := m.flashItems()
	if k == "x" {
		if it := items[clamp(p.sel, 0, len(items)-1)]; it.row != nil {
			m.flashPullKey(p, it.row, k)
		}
		return nil
	}
	switch k {
	case "enter", "space":
		it := items[clamp(p.sel, 0, len(items)-1)]
		if it.row == nil {
			return nil
		}
		if m.flashPullKey(p, it.row, k) {
			return nil
		}
		if !it.row.ok {
			p.err = it.row.name + ": " + it.row.note
			return nil
		}
		m.chooseFlash(it.row.name)
		m.hsView = nil
		if m.hs.flash == "" {
			m.notice = "Flash checkpoint: " + shownFlash(it.row.name) + " is what is saved already; nothing to change."
		} else {
			m.notice = "Flash checkpoint → " + shownFlash(it.row.name) + ". It waits to be saved: S shows every change and saves them together."
		}
		return nil
	}
	dir := 1
	if k == "up" || k == "k" || k == "pgup" || k == "b" || k == "home" || k == "g" {
		dir = -1
	}
	was := p.sel
	p.sel = nextSelectable(items, moveSel(p.sel, k, len(items)), dir)
	if p.sel != was {
		p.err = ""
	}
	return nil
}

// ownFlashNext: your own Flash-Next checkpoints, the ones that take a draft head.
func (h *hsState) ownFlashNext() []setupFlash {
	var out []setupFlash
	for _, f := range h.st.Flash {
		if f.Family == "flash-next" {
			out = append(out, f)
		}
	}
	return out
}

func (m *model) drafterKey(p *hsPicker, k string) {
	own := m.hs.ownFlashNext()
	if len(own) == 0 {
		if k == "enter" {
			m.hsView = nil
		}
		return
	}
	switch k {
	case "enter", "space", "right", "l", "left", "h":
		name := own[clamp(p.sel, 0, len(own)-1)].Name
		ch := m.hs.drafterChoices(name)
		i := 0
		for j, c := range ch {
			if c == m.hs.drafterOf(name) {
				i = j
			}
		}
		if k == "left" || k == "h" {
			i = (i + len(ch) - 1) % len(ch)
		} else {
			i = (i + 1) % len(ch)
		}
		if m.hs.drafter == nil {
			m.hs.drafter = map[string]string{}
		}
		if ch[i] == m.hs.savedDrafter(name) {
			delete(m.hs.drafter, name)
		} else {
			m.hs.drafter[name] = ch[i]
		}
		return
	}
	p.sel = moveSel(p.sel, k, len(own))
}

func (m *model) npuKey(p *hsPicker, k string) {
	items := m.npuItems()
	if p.sel == len(items) { // + Download your own NPU checkpoint…
		if k == "enter" || k == "space" {
			p.typing, p.input, p.err = true, nil, ""
			return
		}
		p.sel = moveSel(p.sel, k, len(items)+1)
		return
	}
	switch k {
	case "enter":
		m.hsView = nil
		if _, ok := m.preview[npuKey]; ok {
			m.notice = "NPU models changed. They wait to be saved: S shows every change and saves them together."
		}
		return
	case "space", "x":
		if len(items) == 0 {
			return
		}
		id := items[clamp(p.sel, 0, len(items)-1)].id
		_, now := m.npuNow()
		var list []string
		on := false
		for _, x := range now {
			if x == id {
				on = true
				continue
			}
			list = append(list, x)
		}
		if !on {
			list = append(list, id)
		}
		m.setNPU(list)
		return
	case "d":
		var list []string
		for _, x := range npuList(m.hs.npuDef) {
			if !contains(list, x) {
				list = append(list, x)
			}
		}
		_, now := m.npuNow()
		for _, x := range now { // the agent guard's own model stays where the list names it
			if guardOnly[x] && !contains(list, x) {
				list = append(list, x)
			}
		}
		m.setNPU(list)
		return
	}
	p.sel = moveSel(p.sel, k, len(items)+1)
}

func (m *model) profilesKey(p *hsPicker, k string) {
	names := m.hs.profiles()
	n := len(names) + 1 // the last line saves the settings under a name
	switch k {
	case "enter", "space":
		if p.sel >= len(names) {
			p.typing, p.input, p.err = true, nil, ""
			return
		}
		name := names[p.sel]
		notes := m.loadProfile(name)
		m.hsView = nil
		m.notice = "Loaded " + name + ": its values wait to be saved (S shows them; x drops them)."
		if len(notes) > 0 {
			m.notice += "\n" + strings.Join(notes, "\n")
		}
		return
	case "D", "delete":
		if p.sel >= len(names) {
			return
		}
		name := names[p.sel]
		if contains(m.hs.profSave, name) {
			var keep []string
			for _, x := range m.hs.profSave {
				if x != name {
					keep = append(keep, x)
				}
			}
			m.hs.profSave = keep
		}
		if _, ok := m.hs.st.Profiles[name]; ok {
			if m.hs.profDel == nil {
				m.hs.profDel = map[string]bool{}
			}
			m.hs.profDel[name] = true
		}
		p.sel = clamp(p.sel, 0, max(0, len(m.hs.profiles())))
		return
	}
	p.sel = moveSel(p.sel, k, n)
}

func (m *model) reviewKey(k string) tea.Cmd {
	restart := true
	switch k {
	case "enter", "y":
	case "n":
		restart = false
	default:
		return nil
	}
	req, err := m.changesRequest(restart)
	if err != nil {
		m.hsView.err = err.Error()
		return nil
	}
	m.hsView = nil
	return m.apply("", req)
}

// openReview shows every change waiting; Enter saves them together.
func (m *model) openReview() {
	if m.changeCount() == 0 {
		m.notice = "Nothing waits to be saved."
		return
	}
	if !m.hs.loaded {
		m.notice = "The checkpoints and saved settings aren't read yet (r reads again); nothing can be saved before."
		return
	}
	m.hsView, m.notice = &hsPicker{kind: hsReview}, ""
}

// --- help ----------------------------------------------------------------------------------

func (m *model) settingHelp(s Setting) (string, []string) {
	switch s.Name {
	case rowFlash:
		return m.pickerHelp(&hsPicker{kind: hsFlash, sel: -1})
	case rowDrafter:
		return m.pickerHelp(&hsPicker{kind: hsDrafter, sel: -1})
	case rowNPU, npuKey:
		return m.pickerHelp(&hsPicker{kind: hsNPU, sel: -1})
	case rowProfiles:
		return m.pickerHelp(&hsPicker{kind: hsProfiles, sel: -1})
	case rowPulls:
		return rowPulls, pullsHelp
	case rowPreview:
		return rowPreview, previewHelp
	}
	out := []string{}
	if s.About != "" {
		out = append(out, s.About, "")
	}
	now := s.Value
	if now == "" {
		now = "not set"
	}
	out = append(out, "Now: "+now+" ("+s.Source+")")
	if s.Default != "" {
		out = append(out, "Default: "+s.Default)
	}
	if v, ok := m.preview[s.Name]; ok {
		if v == "" {
			v = "Halogen's default"
		}
		out = append(out, "Waiting to be saved: "+v)
	}
	if s.option() && editable(s) && s.Kind != nil {
		out = append(out, "", "What it takes", "  "+s.Kind.takes())
		for _, c := range s.Kind.Choices {
			if c.Label != "" && c.Label != c.Value {
				out = append(out, fmt.Sprintf("  %-10s %s", c.Value, c.Label))
			} else {
				out = append(out, "  "+c.Value)
			}
		}
		if len(s.Kind.Presets) > 0 {
			out = append(out, "  Presets in the list: "+strings.Join(s.Kind.Presets, ", "))
		}
		if s.Kind.Hint != "" {
			out = append(out, "  "+s.Kind.Hint)
		}
	}
	out = append(out, "", "Examples")
	if s.option() && editable(s) {
		if ex := exampleValue(s); ex != "" {
			out = append(out, "  In halogen.env:    "+s.Name+"="+ex)
		}
		out = append(out, "  Here:              Enter, pick or type a value, then S saves every change",
			"  Back to default:   Enter, then \"Halogen's default\"",
			"  What Halogen gets: sudo halos config",
			"  Edit by hand:      sudo halos settings --editor", "", "Halogen's docs: "+flagsURL)
	} else {
		out = append(out, "  "+s.Command)
	}
	return s.Name, out
}

// exampleValue: a choice or preset other than the default, else what the hint names.
func exampleValue(s Setting) string {
	k := s.Kind
	if k == nil {
		return ""
	}
	var c []string
	for _, x := range k.Choices {
		c = append(c, x.Value)
	}
	c = append(c, k.Presets...)
	for _, v := range c {
		if v != "" && v != s.Value && !strings.HasPrefix(s.Default, v+" ") && v != s.Default {
			return v
		}
	}
	if i := strings.Index(k.Hint, "e.g. "); i >= 0 {
		f := strings.Fields(k.Hint[i+5:])
		if len(f) > 0 {
			return strings.TrimRight(f[0], ".,;")
		}
	}
	return ""
}

// pickerHelp: the help box over a picker; sel -1 = the picker as a whole. The first line is
// the title.
func (m *model) pickerHelp(p *hsPicker) (string, []string) {
	switch p.kind {
	case hsFlash:
		out := []string{"The model Halogen serves on the GPU: Peonist's official Qwen3.8-Flash-Next by default, a smaller or other family, a fine-tune by someone else, or a Loom program (a package Halogen's Loom engine runs, with its own weights). Grouped by family, then by who made it.", ""}
		if p.sel >= 0 {
			items := m.flashItems()
			if it := items[clamp(p.sel, 0, len(items)-1)]; it.row != nil {
				r := it.row
				title := shownFlash(r.name)
				out = []string{}
				if r.by != "" && r.by != "yours" {
					by := "By " + r.by
					if r.repo != "" {
						by += "  (huggingface.co/" + r.repo + ")"
					}
					out = append(out, by)
				} else if r.by == "yours" {
					out = append(out, "Your own checkpoint (pulled or converted on this machine)")
				}
				if r.about != "" {
					out = append(out, r.about)
				}
				if r.status != "" {
					out = append(out, "", "Status: "+r.status)
				}
				out = append(out, "  "+r.note)
				if r.gib != "" {
					access := "open: no Hugging Face account needed"
					if r.access == "gated" {
						access = "gated: accept its terms on Hugging Face, then sudo halos hf-token"
					}
					out = append(out, "", "Facts", "  Size: "+r.gib+" GiB on disk", "  Licence: "+r.licence, "  Access: "+access)
				}
				out = append(out, "", "Examples", "  Choose it here:   Enter, then S saves every change",
					"  From a shell:     sudo halos flash use "+shownFlash(r.name))
				if r.name != "official" && r.name != "auto" && !r.there {
					out = append(out, "  Download it here: Enter (in the background; x stops it)",
						"  From a shell:     sudo halos flash pull "+r.name+" --detach")
				}
				if r.name != "official" && r.name != "auto" {
					out = append(out, "  Test its quality: sudo halos flash check "+r.name,
						"  Remove it:        sudo halos flash remove "+r.name)
				}
				out = append(out, "  All of them:      sudo halos flash list --all")
				return title, out
			}
		}
		out = append(out, "Enter chooses the selected checkpoint; S saves it with the other changes and restarts Halogen once.",
			"Enter on a listed checkpoint that isn't on this machine yet downloads it in the background (Halogen keeps serving; Downloads shows how far it is, x stops it); choose it once it is done.",
			"", "Examples", "  sudo halos flash list --all", "  sudo halos flash use 27b")
		return rowFlash, out
	case hsDrafter:
		return rowDrafter, []string{"The draft head guesses tokens ahead for your own Qwen3.8-Flash-Next checkpoints. Answers stay the same; only the speed changes.", "",
			"official  Peonist's draft head (the default)", "off       the checkpoint's own built-in head", "<file>    a draft head its repository ships",
			"Peonist's checkpoints, Qwen3.8-27B and Qwen4-35B-A3B pick their own.", "",
			"Examples", "  Here:          Enter or ←/→ changes it, then S saves every change",
			"  From a shell:  sudo halos flash drafter <checkpoint> official|off|<file>"}
	case hsNPU:
		out := []string{"Small models on the NPU beside the Flash model: decisions, embeddings, reranking, moderation, speech and pictures. Each takes host memory while in use. Halogen's next start downloads what isn't on disk."}
		if p.sel >= 0 {
			items := m.npuItems()
			if len(items) > 0 {
				it := items[clamp(p.sel, 0, len(items)-1)]
				_, now := m.npuNow()
				on := contains(now, it.id)
				out = []string{it.about, "", "Now: " + map[bool]string{true: "on", false: "off"}[on]}
				if it.mem != "" {
					out = append(out, "Host memory while in use: "+it.mem)
				}
				with := append([]string{}, now...)
				if !on {
					with = append(with, it.id)
				}
				out = append(out, "", "Examples", "  Tick it here:    Space, then S saves every change",
					"  In halogen.env:  "+npuKey+"="+strings.Join(with, ","),
					"  Apps call it by its name ("+it.id+") on the same port as the Flash model.")
				if it.own {
					out = append(out, "  Remove it:       sudo halos model remove "+it.id[strings.LastIndex(it.id, "/")+1:])
				} else {
					out = append(out, "  Your own NPU checkpoints: sudo halos model pull <Hugging Face repo>")
				}
				out = append(out, "", "Halogen's docs: "+npuURL)
				return it.id, out
			}
		}
		out = append(out, "", "Space ticks or unticks a model, d puts back halOS's default list, Enter goes back.",
			"The last line downloads your own NPU checkpoint from Hugging Face in the background (sudo halos model pull <repo> --detach); tick it once it is done.", "", "Halogen's docs: "+npuURL)
		return rowNPU, out
	case hsProfiles:
		return rowProfiles, []string{"Keep the settings under a name and go back to them later: the Flash checkpoint, the NPU models and halogen.env's settings (not the draft heads). They live in /srv/configs/profiles.", "",
			"Enter on a name loads it: its values wait on the screen until S saves them.",
			"The last line saves the settings under a name: what they are after S saves.",
			"D deletes the selected one when S saves.", "",
			"Examples", "  Save the settings for long documents as \"long-context\", and the everyday ones as \"daily\"; load either later."}
	case hsPulls:
		return rowPulls, pullsHelp
	case hsPreview:
		return rowPreview, previewHelp
	case hsReview:
		return "Saving", []string{"Every change is saved together: halogen.env (only if nobody changed it since it was read), the Flash checkpoint, the draft heads and saved settings. Then Halogen restarts once when a change needs it (a stopped Halogen is started).",
			"If halogen.env changed meanwhile, nothing is saved: r reads it again, and the changes stay on the screen.",
			"With n the changes are saved but Halogen keeps running as it is; they take effect at its next start (R restarts it)."}
	}
	return "", nil
}

// --- the views ----------------------------------------------------------------------------

// hsRowValue: the value of a model row, and whether a change waits.
func (m *model) hsRowValue(name string) (string, bool) {
	if name == rowPulls {
		return m.pullsRowValue(), false
	}
	if !m.hs.loaded {
		if m.hs.err != "" {
			return "couldn't be read", false
		}
		return "reading…", false
	}
	switch name {
	case rowFlash:
		v := shownFlash(m.hs.chosen())
		if m.hs.st.Saved == "auto" && m.hs.flash == "" {
			v += " (serves " + shownFlash(m.hs.st.Chosen) + ")"
		}
		if m.hs.st.Preview != "" {
			v += "; not served while the preview " + m.hs.st.Preview + " is on"
		}
		return v, m.hs.flash != ""
	case rowDrafter:
		own := m.hs.ownFlashNext()
		if len(own) == 0 {
			return "official (no checkpoint of yours takes another)", false
		}
		var parts []string
		for _, f := range own {
			parts = append(parts, f.Name+": "+m.hs.drafterOf(f.Name))
		}
		return strings.Join(parts, ", "), len(m.pendingDrafters()) > 0
	case rowNPU:
		if !m.hs.edition {
			return "none (no-NPU edition)", false
		}
		_, now := m.npuNow()
		_, changed := m.preview[npuKey]
		if len(now) == 0 {
			return "none", changed
		}
		return fmt.Sprintf("%d: %s", len(now), strings.Join(now, ", ")), changed
	case rowPulls:
		return m.pullsRowValue(), false
	case rowPreview:
		return m.previewRowValue(), false
	case rowProfiles:
		p := m.hs.profiles()
		if len(p) == 0 {
			return "none", len(m.hs.profSave)+len(m.hs.profDel) > 0
		}
		return strings.Join(p, ", "), len(m.hs.profSave)+len(m.hs.profDel) > 0
	}
	return "", false
}

func (m *model) hsDetail(s Setting, w int) string {
	v, changed := m.hsRowValue(s.Name)
	var b []string
	b = append(b, sBold.Render(cut(s.Name, w)))
	b = append(b, wrapText(s.About, w)...)
	b = append(b, "")
	for i, l := range wrapText(clean(v), max(8, w-11)) {
		lab := "Now"
		if changed {
			lab = "After save"
		}
		if i > 0 {
			lab = ""
		}
		b = append(b, sDim.Render(fmt.Sprintf("%-10s ", lab))+l)
	}
	if m.hs.err != "" {
		b = append(append(b, ""), wrapStyled(sBad, m.hs.err, w)...)
	}
	b = append(b, "", sDim.Render(cut("Enter opens the list, ? explains it.", w)))
	return strings.Join(b, "\n")
}

// viewHS draws the picker or box over the Settings list, rows lines high.
func (m *model) viewHS(rows int) string {
	p := m.hsView
	w := m.w
	switch p.kind {
	case hsHelp:
		return helpPanel(p.title, p.lines, p.top, w, rows)
	case hsReview:
		var b []string
		lines := m.changeLines()
		b = append(b, sBold.Render(fmt.Sprintf("%d change(s) to save together:", len(lines))), "")
		for _, l := range lines {
			for i, x := range wrapText(l, w-8) {
				if i == 0 {
					b = append(b, "  "+glyph("•", "*")+" "+x)
				} else {
					b = append(b, "    "+x)
				}
			}
		}
		b = append(b, "")
		if m.needsRestart() && !m.hs.st.Running {
			b = append(b, sWarn.Render("Enter (or y) saves and starts Halogen, which is stopped now."),
				sDim.Render("n saves only (they take effect at Halogen's next start), Esc goes back, ? explains."))
		} else if m.needsRestart() {
			b = append(b, sWarn.Render("Enter (or y) saves and restarts Halogen once: requests in progress stop."),
				sDim.Render("n saves without a restart (they take effect at Halogen's next start), Esc goes back, ? explains."))
		} else {
			b = append(b, sWarn.Render("Enter (or y) saves; Halogen keeps running."), sDim.Render("Esc goes back, ? explains."))
		}
		if p.err != "" {
			b = append(b, wrapStyled(sBad, p.err, w-4)...)
		}
		return panel("Review and save", strings.Join(b, "\n"), w, rows)
	}

	var head, list, detail []string
	sel := 0
	add := func(l string, selected bool) {
		if selected {
			sel = len(list)
			l = selRow(w - 4).Render(l)
		}
		list = append(list, l)
	}
	title := ""
	switch p.kind {
	case hsPulls:
		title = rowPulls
		head, list, detail, sel = m.viewPulls(p, w)
	case hsPreview:
		title = rowPreview
		head, list, detail, sel = m.viewPreview(p, w)
	case hsFlash:
		title = rowFlash
		saved := m.hs.st.Saved
		head = append(head, sDim.Render(cut(fmt.Sprintf("Saved: %s, served now: %s. Enter chooses, ? explains, Esc goes back.", shownFlash(saved), shownFlash(m.hs.st.Chosen)), w-4)))
		cw := clamp((w-4)*30/100, 14, 40)
		hdr := fmt.Sprintf("    %-*s %-10s %5s %-6s %-7s %s", cw, "CHECKPOINT", "STATUS", "GiB", "ACCESS", "LICENCE", "ABOUT")
		head = append(head, sDim.Render(cut(hdr, w-4)))
		items := m.flashItems()
		p.sel = clamp(p.sel, 0, len(items)-1)
		for i, it := range items {
			switch {
			case it.head != "":
				line := " " + it.head + " "
				add(sAccent.Render(line+strings.Repeat("─", max(0, w-6-lipgloss.Width(line)))), false)
			case it.by != "":
				add(sDim.Render("   "+cut(it.by, w-8)), false)
			default:
				r := it.row
				mark := "  "
				switch {
				case r.name == m.hs.chosen() && m.hs.flash != "":
					mark = glyph("→ ", "> ")
				case r.name == m.hs.chosen():
					mark = glyph("● ", "* ")
				}
				lic := r.licence
				if l, ok := licences[strings.ToLower(lic)]; ok {
					lic = l
				}
				about := r.about
				if r.name == "auto" {
					about = r.note
				}
				l := fmt.Sprintf("  %s%-*s %-10s %5s %-6s %-7s %s", mark, cw, cut(shownFlash(r.name), cw), cut(r.status, 10), cut(r.gib, 5),
					cut(r.access, 6), cut(lic, 7), about)
				l = cut(l, w-4)
				if !r.ok {
					l = sDim.Render(l)
				}
				add(l, i == p.sel)
				if i == p.sel {
					who := ""
					switch {
					case r.by == "yours":
						who = "  your own checkpoint"
					case r.by != "" && r.repo != "":
						who = "  by " + r.by + " (huggingface.co/" + r.repo + ")"
					case r.by != "":
						who = "  by " + r.by
					}
					detail = append(detail, sBold.Render(cut(shownFlash(r.name), w-4))+sDim.Render(cut(who, max(0, w-4-lipgloss.Width(shownFlash(r.name))))))
					if r.about != "" && r.name != "auto" {
						detail = append(detail, wrapText(r.about, w-4)...)
					}
					detail = append(detail, wrapStyled(sDim, r.note, w-4)...)
				}
			}
		}
	case hsDrafter:
		title = rowDrafter
		own := m.hs.ownFlashNext()
		if len(own) == 0 {
			head = append(head, wrapText("None of your own checkpoints takes a draft head of its choosing: Peonist's official checkpoint, Qwen3.8-27B and Qwen4-35B-A3B pick their own. Download a Qwen3.8-Flash-Next fine-tune (Flash checkpoint: Enter on a listed one) to choose one here. Esc goes back.", w-4)...)
			break
		}
		head = append(head, sDim.Render(cut("Enter or ←/→ changes the draft head, ? explains, Esc goes back.", w-4)))
		p.sel = clamp(p.sel, 0, len(own)-1)
		nw := clamp((w-4)*40/100, 14, 48)
		for i, f := range own {
			d := m.hs.drafterOf(f.Name)
			if d != m.hs.savedDrafter(f.Name) {
				d = sWarn.Render("→ " + d)
			}
			add(fmt.Sprintf("  %-*s %s", nw, cut(f.Name, nw), d), i == p.sel)
		}
		detail = append(detail, sDim.Render(cut("Choices: "+strings.Join(m.hs.drafterChoices(own[p.sel].Name), ", "), w-4)))
	case hsNPU:
		title = rowNPU
		head = append(head, sDim.Render(cut("Space ticks or unticks, d = halOS's default list, Enter done, ? explains.", w-4)))
		items := m.npuItems()
		orig, now := m.npuNow()
		p.sel = clamp(p.sel, 0, len(items))
		iw := clamp((w-4)*35/100, 14, 44)
		for i, it := range items {
			box := "[ ]"
			if contains(now, it.id) {
				box = "[x]"
			}
			if contains(now, it.id) != contains(orig, it.id) {
				box = sWarn.Render(box)
			}
			down := ""
			if contains(m.hs.st.NPUDownloaded, it.id) || it.own {
				down = "on disk"
			}
			add(fmt.Sprintf("  %s %-*s %-8s %s", box, iw, cut(it.id, iw), down, cut(it.about, max(4, w-iw-22))), i == p.sel)
			if i == p.sel {
				detail = append(detail, wrapText(it.about, w-4)...)
				if it.mem != "" {
					detail = append(detail, sDim.Render("Host memory while in use: "+it.mem))
				}
			}
		}
		add("  "+sAccent.Render("+ Download your own NPU checkpoint…"), p.sel == len(items))
		for _, j := range m.hs.pulls {
			if j.Kind == "npu" && !j.ended() {
				detail = append(detail, sDim.Render(cut("Downloading "+j.Target+": "+pullState(j)+" (Downloads: x stops it)", w-4)))
			}
		}
		if p.typing {
			detail = append(detail, "Repository: "+sAccent.Render("> ")+string(p.input)+sAccent.Render("█"),
				sDim.Render("owner/name on Hugging Face, for example LiquidAI/LFM3-1.7B. Enter asks before it downloads, Esc cancels."))
		}
	case hsProfiles:
		title = rowProfiles
		head = append(head, sDim.Render(cut("Enter loads (or saves under a new name), D deletes, ? explains, Esc goes back.", w-4)))
		names := m.hs.profiles()
		p.sel = clamp(p.sel, 0, len(names))
		for i, n := range names {
			flash := ""
			if t, ok := m.hs.st.Profiles[n]; ok {
				if f := profileFlashRe.FindStringSubmatch(t); f != nil {
					flash = "Flash: " + f[1]
				}
			}
			if contains(m.hs.profSave, n) {
				flash = sWarn.Render("written when you save")
			}
			add(fmt.Sprintf("  %-30s %s", cut(n, 30), flash), i == p.sel)
		}
		if len(m.hs.profDel) > 0 {
			var del []string
			for n := range m.hs.profDel {
				del = append(del, n)
			}
			detail = append(detail, sWarn.Render(cut("Deleted when you save: "+strings.Join(del, ", "), w-4)))
		}
		add("  "+sAccent.Render("+ Save the settings as…"), p.sel == len(names))
		if p.typing {
			detail = append(detail, "Name: "+sAccent.Render("> ")+string(p.input)+sAccent.Render("█"),
				sDim.Render("Enter keeps it (written when you save), Esc cancels."))
		}
	}
	if p.err != "" {
		detail = append(detail, wrapStyled(sBad, p.err, w-4)...)
	}
	if p.ask != nil {
		detail = append(detail, wrapStyled(sWarn, p.askText, w-4)...)
	}
	room := max(1, rows-2-len(head)-len(detail)-1)
	start := 0
	if sel >= room {
		start = sel - room + 1
	}
	if start > 0 && start == sel { // keep a heading above in view
		start--
	}
	end := min(len(list), start+room)
	body := append(append([]string{}, head...), list[start:end]...)
	for len(body) < len(head)+room {
		body = append(body, "")
	}
	if len(detail) > 0 {
		body = append(body, sDim.Render(strings.Repeat("─", max(0, w-4))))
		body = append(body, detail...)
	}
	return panel(title, strings.Join(body, "\n"), w, rows)
}
