package main

// The Settings screen's model part, as the old settings screen (settings-tui) had it: the Flash
// checkpoint by family and author, the draft heads of your own checkpoints, the NPU model
// checklist and saved settings. Every change waits in the list of changes (m.preview for
// halogen.env's options, m.hs for the rest) until S shows them all and saves them together
// through halosd's settings-save, with one Halogen restart.
//
// What is on the machine comes from `halos settings --state` (setupstate.go), read as halogen by
// halos itself; the lists halOS ships (flash-catalog, npu-models.list) are read from /usr.

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

const npuKey = "HALOGEN_NPU_MODELS"

// guardOnly: only the agent guard uses it (HALOGEN_AGENT_GUARD adds it at start); it isn't in the
// checklist, and a list that names it keeps it.
var guardOnly = map[string]bool{"halogen-spotter-0.6b": true}

var families = [][2]string{{"flash-next", "Qwen3.8-Flash-Next"}, {"35b-a3b", "Qwen4-35B-A3B"}, {"27b", "Qwen3.8-27B"}, {"loom", "Loom programs"}}

var licences = map[string]string{"apache-2.0": "Apache", "qwen-community-1.0": "Qwen", "swift-open-1.0": "Swift", "mit": "MIT"}

const (
	flagsURL = "https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/FLAGS.md"
	npuURL   = "https://github.com/peonist-ai/halogen-flash-server/blob/main/docs/NPU.md"
)

// hsState: what the machine has (st) and the changes waiting besides halogen.env's options.
type hsState struct {
	st      setupState
	loaded  bool
	err     string
	catalog [][]string // flash-catalog's lines (10 fields each)
	npu     []npuItem  // npu-models.list, then your own checkpoints
	edition bool       // the NPU edition: the template has the NPU model list
	npuDef  string     // the template's NPU model list

	flash    string            // the checkpoint chosen here; "" = unchanged
	drafter  map[string]string // checkpoint -> draft head chosen here
	profSave []string          // saved settings to write (the settings after saving)
	profDel  map[string]bool   // saved settings to delete

	pulls    []pullStatus // downloads now and in the last day (pullview.go)
	pullsErr string
}

type npuItem struct {
	id, about, mem string
	own            bool
}

type hsMsg struct {
	st  setupState
	err error
}

// readSetup runs halos settings --state (root): what is on the machine, read as halogen.
func (m *model) readSetup() tea.Cmd {
	ctx, c := m.ctx, m.cfg
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		cmd := command(ctx, c.Halos, "settings", "--state")
		var out strings.Builder
		cmd.Stdout = &limited{w: &out, n: 8 << 20}
		var errb strings.Builder
		cmd.Stderr = &limited{w: &errb, n: 4096}
		if err := cmd.Run(); err != nil {
			why := strings.TrimSpace(clean(firstLine(errb.String())))
			if why == "" {
				why = err.Error()
			}
			return hsMsg{err: fmt.Errorf("couldn't read the checkpoints and saved settings: %s", cut(why, 160))}
		}
		var st setupState
		if err := json.Unmarshal([]byte(out.String()), &st); err != nil {
			return hsMsg{err: fmt.Errorf("halos settings --state answered something unreadable")}
		}
		return hsMsg{st: st}
	}
}

// gotSetup keeps the machine's state; the changes waiting stay.
func (m *model) gotSetup(msg hsMsg) {
	if msg.err != nil {
		m.hs.err = cut(clean(msg.err.Error()), 200)
		return
	}
	st := msg.st
	st.Chosen, st.Saved = plainOr(st.Chosen, "official"), plainOr(st.Saved, "auto")
	var flash []setupFlash
	for _, f := range st.Flash {
		if plainName.MatchString(f.Name) && f.Name != "official" {
			f.Verified = plainOr(f.Verified, "none")
			var d []string
			for _, x := range f.Drafters {
				if plainName.MatchString(x) {
					d = append(d, x)
				}
			}
			f.Drafters = d
			flash = append(flash, f)
		}
	}
	st.Flash = flash
	if len(st.Profiles) > maxProfiles {
		st.Profiles = nil // halos never sends more
	}
	m.hs.st, m.hs.loaded, m.hs.err = st, true, ""
	m.hs.catalog = readFlashCatalog(filepath.Join(m.cfg.Usr, "flash-catalog"))
	m.hs.npu = nil
	for _, l := range strings.Split(readUsr(filepath.Join(m.cfg.Usr, "npu-models.list")), "\n") {
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		f := strings.Split(l, "\t")
		if plainName.MatchString(f[0]) && !guardOnly[f[0]] {
			it := npuItem{id: f[0]}
			if len(f) > 1 {
				it.about = cut(clean(f[1]), 200)
			}
			if len(f) > 2 {
				it.mem = cut(clean(f[2]), 40)
			}
			m.hs.npu = append(m.hs.npu, it)
		}
	}
	for _, o := range st.Own {
		if ownRe.MatchString("/models/" + o) {
			kind, _, _ := strings.Cut(o, "/")
			m.hs.npu = append(m.hs.npu, npuItem{id: "/models/" + o, about: "your own checkpoint (" + kind + ")", own: true})
		}
	}
	tmpl := readUsr(filepath.Join(m.cfg.Usr, "halogen.env.default"))
	m.hs.edition, m.hs.npuDef = false, ""
	for _, l := range strings.Split(tmpl, "\n") {
		if v, ok := strings.CutPrefix(l, npuKey+"="); ok {
			m.hs.edition, m.hs.npuDef = true, v
		} else if strings.HasPrefix(l, "#"+npuKey+"=") {
			m.hs.edition = true
		}
	}
}

var ownRe = regexp.MustCompile(`^/models/(decider|LFM|custom)/[A-Za-z0-9][A-Za-z0-9._-]*$`)

func plainOr(s, d string) string {
	if plainName.MatchString(s) {
		return s
	}
	return d
}

// readUsr reads one of the image's own files under /usr (at most 1 MiB), "" when it can't.
func readUsr(path string) string {
	b, err := readSmall(path, 1<<20)
	if err != nil {
		return ""
	}
	return string(b)
}

func readFlashCatalog(path string) [][]string {
	var rows [][]string
	seen := map[string]bool{}
	for _, l := range strings.Split(readUsr(path), "\n") {
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		f := strings.Split(l, "\t")
		if len(f) != catFields || !plainName.MatchString(f[catName]) || seen[f[catName]] || familyName(f[catFamily]) == "" {
			continue
		}
		for i := range f {
			f[i] = cut(clean(f[i]), 300)
		}
		seen[f[catName]] = true
		rows = append(rows, f)
	}
	return rows
}

func familyName(fam string) string {
	for _, f := range families {
		if f[0] == fam {
			return f[1]
		}
	}
	return ""
}

// --- the Flash checkpoints -------------------------------------------------------------------

// flashRow is one checkpoint line: listed by halOS, your own, or auto.
type flashRow struct {
	name, fam, by, status, note string
	gib, access, licence, about string
	repo                        string
	ok                          bool        // can be chosen here now
	there                       bool        // on disk
	pull                        bool        // can be downloaded from here now
	job                         *pullStatus // its download, now or in the last day
}

func (h *hsState) own(name string) (setupFlash, bool) {
	for _, f := range h.st.Flash {
		if f.Name == name {
			return f, true
		}
	}
	return setupFlash{}, false
}

func ownStatus(v string) (string, string, bool) {
	switch v {
	case "pass":
		return "on disk", "verified", true
	case "fail":
		return "failed", "failed Halogen's verify", false
	case "no":
		return "unverified", "not verified yet", false
	}
	return "incomplete", "an incomplete download", false
}

// chosen is the checkpoint choice after the changes waiting: auto, official or a name.
func (h *hsState) chosen() string {
	if h.flash != "" {
		return h.flash
	}
	return h.st.Saved
}

// flashRows: per family, halOS's list (Peonist's first, then the others in the list's order),
// then your own it doesn't list. One not on disk can't be chosen yet: Enter downloads it in the
// background (pullview.go), and it can be chosen once it is there.
func (h *hsState) flashRows() []struct {
	label string
	rows  []flashRow
} {
	var out []struct {
		label string
		rows  []flashRow
	}
	there := map[string]bool{}
	for _, l := range h.st.Listed {
		there[l.Name] = l.There
	}
	for _, fam := range families {
		var rows []flashRow
		seen := map[string]bool{}
		for _, x := range h.catalog {
			if x[catFamily] != fam[0] {
				continue
			}
			seen[x[catName]] = true
			r := flashRow{name: x[catName], fam: fam[0], by: x[catBy], gib: x[catGiB], access: x[catAccess],
				licence: x[catLicence], about: x[catAbout], repo: x[catRepo]}
			if r.name == "official" {
				r.repo = officialRepo
			} else if r.repo == "-" || r.repo == "27b" || r.repo == "35b-a3b" {
				r.repo = "" // Peonist's pinned repositories: the about line says what it is
			}
			own, isOwn := h.own(r.name)
			switch {
			case r.name == "official":
				r.ok, r.there = true, there["official"]
				if r.there {
					r.status, r.note = "on disk", "Halogen's default, always kept"
				} else {
					r.status, r.note = "at start", "Halogen's default; its next start downloads it (about 118 GB)"
				}
			case isOwn:
				r.status, r.note, r.ok = ownStatus(own.Verified)
				r.there = true
				if !there[r.name] {
					r.note = "this name holds another checkpoint: " + r.note
				}
			default:
				r.status = "download"
				why := ""
				switch {
				case !h.st.PullReady:
					why = "it can be downloaded once Halogen's first download has finished"
				case fam[0] == "flash-next" && !h.st.PullTokenizer:
					why = "it can be downloaded once Halogen's next start has downloaded the official model"
				}
				if why != "" {
					r.status = "later"
					r.note = why
				} else {
					r.pull = true
					r.note = "not downloaded: Enter downloads it in the background (Halogen keeps serving), then choose it here"
				}
				if r.access == "gated" {
					r.note += "; gated: needs your Hugging Face access (sudo halos hf-token)"
				}
				if r.pull {
					pullNote(&r, h.pullFor("flash", r.name))
				}
			}
			rows = append(rows, r)
		}
		for _, f := range h.st.Flash {
			if seen[f.Name] || f.Family != fam[0] {
				continue
			}
			r := flashRow{name: f.Name, fam: fam[0], by: "yours", there: true}
			r.status, r.note, r.ok = ownStatus(f.Verified)
			rows = append(rows, r)
		}
		if len(rows) > 0 {
			out = append(out, struct {
				label string
				rows  []flashRow
			}{fam[1], rows})
		}
	}
	hasOfficial := false
	for _, f := range out {
		for _, r := range f.rows {
			hasOfficial = hasOfficial || r.name == "official"
		}
	}
	if !hasOfficial { // a catalogue that doesn't list it: the official checkpoint is always there
		off := flashRow{name: "official", fam: "flash-next", by: "Peonist", status: "", note: "Halogen's default, always kept", ok: true}
		out = append([]struct {
			label string
			rows  []flashRow
		}{{"Qwen3.8-Flash-Next", []flashRow{off}}}, out...)
	}
	return out
}

// --- draft heads -----------------------------------------------------------------------------

// drafterOf: the draft head a checkpoint of yours drafts with, after the changes waiting.
func (h *hsState) drafterOf(name string) string {
	if v, ok := h.drafter[name]; ok {
		return v
	}
	for _, d := range h.st.Drafter {
		if d[0] == name {
			return d[1]
		}
	}
	return "official"
}

func (h *hsState) savedDrafter(name string) string {
	for _, d := range h.st.Drafter {
		if d[0] == name {
			return d[1]
		}
	}
	return "official"
}

// drafterChoices: the official head, the checkpoint's built-in one (off), and the files its
// repository ships. Qwen3.8-27B and Qwen4-35B-A3B have none to choose.
func (h *hsState) drafterChoices(name string) []string {
	f, ok := h.own(name)
	if !ok || f.Family != "flash-next" {
		return []string{"official"}
	}
	out := []string{"official", "off"}
	for _, d := range f.Drafters {
		if d != "official" && d != "off" {
			out = append(out, d)
		}
	}
	if now := h.savedDrafter(name); !contains(out, now) {
		out = append(out, now) // official-r2, or a file chosen by hand
	}
	return out
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// --- the NPU models --------------------------------------------------------------------------

func npuList(v string) []string {
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// npuNow: the NPU model list as halogen.env has it, and after the changes waiting.
func (m *model) npuNow() (orig, now []string) {
	set, _, _ := envLines(m.hs.st.Env)
	orig = npuList(set[npuKey])
	now = orig
	if v, ok := m.preview[npuKey]; ok {
		now = npuList(v)
	}
	return
}

func (m *model) setNPU(list []string) {
	orig, _ := m.npuNow()
	if strings.Join(list, ",") == strings.Join(orig, ",") {
		delete(m.preview, npuKey)
		return
	}
	m.preview[npuKey] = strings.Join(list, ",")
}

// npuItems: the checklist: halOS's list, your own checkpoints, then names the list has that
// neither knows (kept, shown so they can be unticked).
func (m *model) npuItems() []npuItem {
	items := append([]npuItem{}, m.hs.npu...)
	orig, now := m.npuNow()
	for _, id := range append(append([]string{}, orig...), now...) {
		known := guardOnly[id]
		for _, it := range items {
			known = known || it.id == id
		}
		if !known {
			items = append(items, npuItem{id: cut(clean(id), 120), about: "in your list, not in halOS's list or on this machine"})
		}
	}
	return items
}

// --- saved settings --------------------------------------------------------------------------

var profileFlashRe = regexp.MustCompile(`(?m)^#halos flash=([A-Za-z0-9][A-Za-z0-9._-]*)$`)

// profiles: the saved settings there will be after saving, sorted.
func (h *hsState) profiles() []string {
	var out []string
	for n := range h.st.Profiles {
		if profileName.MatchString(n) && !h.profDel[n] {
			out = append(out, n)
		}
	}
	for _, n := range h.profSave {
		if !contains(out, n) {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// loadProfile puts saved settings on the screen as changes waiting: every option of the
// template, the NPU list and the checkpoint. Values the kinds refuse are kept as they are, and
// said.
func (m *model) loadProfile(name string) []string {
	text, ok := m.hs.st.Profiles[name]
	if !ok {
		return []string{"these saved settings are only written when you save; there is nothing to load yet"}
	}
	vals, _, _ := envLines(text)
	var notes []string
	for _, s := range m.settings {
		if !s.option() || !editable(s) || s.Name == npuKey {
			continue
		}
		v := vals[s.Name]
		if v != "" {
			if why := s.Kind.check(v); why != "" {
				notes = append(notes, fmt.Sprintf("%s kept as it is: the saved value %s", strings.TrimPrefix(s.Name, "HALOGEN_"), why))
				continue
			}
		}
		now := ""
		if s.Source == "halogen.env" {
			now = s.Value
		}
		if v == now {
			delete(m.preview, s.Name)
		} else {
			m.preview[s.Name] = v
		}
	}
	if m.hs.edition {
		var list []string
		for _, id := range npuList(vals[npuKey]) {
			if npuIDRe.MatchString(id) && !contains(list, id) {
				list = append(list, id)
			} else {
				notes = append(notes, fmt.Sprintf("the NPU model %s isn't a name the screen takes; left off", cut(clean(id), 60)))
			}
		}
		m.setNPU(list)
	}
	if f := profileFlashRe.FindStringSubmatch(text); f != nil {
		if r, ok := m.hs.findFlash(f[1]); ok && r.ok {
			m.chooseFlash(f[1])
		} else {
			notes = append(notes, fmt.Sprintf("the Flash checkpoint %s can't be chosen now; it stays %s", f[1], shownFlash(m.hs.chosen())))
		}
	}
	return notes
}

var npuIDRe = regexp.MustCompile(`^[A-Za-z0-9/][A-Za-z0-9._:/-]*$`)

func (h *hsState) findFlash(name string) (flashRow, bool) {
	if name == "auto" {
		return flashRow{name: "auto", ok: true}, true
	}
	for _, f := range h.flashRows() {
		for _, r := range f.rows {
			if r.name == name {
				return r, true
			}
		}
	}
	return flashRow{}, false
}

func (m *model) chooseFlash(name string) {
	if name == m.hs.st.Saved {
		m.hs.flash = ""
	} else {
		m.hs.flash = name
	}
}

// --- the changes, together -------------------------------------------------------------------

// optionChanges: halogen.env's options with a value waiting that differs from the file's.
func (m *model) optionChanges() []Setting {
	var out []Setting
	for _, s := range m.settings {
		v, ok := m.preview[s.Name]
		if !ok || !s.option() || !editable(s) {
			continue
		}
		now := ""
		if s.Source == "halogen.env" {
			now = s.Value
		}
		if v != now {
			out = append(out, s)
		}
	}
	return out
}

func (m *model) pendingDrafters() []string {
	var out []string
	for n, v := range m.hs.drafter {
		if v != m.hs.savedDrafter(n) {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// changeCount: how many changes wait (what S saves).
func (m *model) changeCount() int {
	n := len(m.optionChanges()) + len(m.pendingDrafters()) + len(m.hs.profSave)
	for range m.hs.profDel {
		n++
	}
	if m.hs.flash != "" {
		n++
	}
	return n
}

// needsRestart: Halogen would serve anything differently (saved settings alone change nothing).
func (m *model) needsRestart() bool {
	return len(m.optionChanges()) > 0 || m.hs.flash != "" || len(m.pendingDrafters()) > 0
}

// changeLines: what will change, as lines a person reads.
func (m *model) changeLines() []string {
	var out []string
	if m.hs.flash != "" {
		out = append(out, fmt.Sprintf("Flash checkpoint: %s → %s", shownFlash(m.hs.st.Saved), shownFlash(m.hs.flash)))
	}
	for _, n := range m.pendingDrafters() {
		out = append(out, fmt.Sprintf("Draft head of %s: %s → %s", n, m.hs.savedDrafter(n), m.hs.drafterOf(n)))
	}
	for _, s := range m.optionChanges() {
		if s.Name == npuKey {
			orig, now := m.npuNow()
			var added, gone []string
			for _, i := range now {
				if !contains(orig, i) {
					added = append(added, i)
				}
			}
			for _, i := range orig {
				if !contains(now, i) {
					gone = append(gone, i)
				}
			}
			if len(added) > 0 {
				out = append(out, "NPU models added: "+strings.Join(added, ", "))
			}
			if len(gone) > 0 {
				out = append(out, "NPU models removed: "+strings.Join(gone, ", "))
			}
			if len(added)+len(gone) == 0 {
				out = append(out, "NPU models reordered")
			}
			continue
		}
		a, b := s.Value, m.preview[s.Name]
		if s.Source != "halogen.env" {
			a = "default"
		}
		if b == "" {
			b = "default"
		}
		out = append(out, fmt.Sprintf("%s: %s → %s", s.Name, a, b))
	}
	for _, n := range m.hs.profSave {
		what := "new"
		if _, ok := m.hs.st.Profiles[n]; ok {
			what = "replaced"
		}
		out = append(out, fmt.Sprintf("Saved settings %s: %s (the settings as they are after saving)", n, what))
	}
	var del []string
	for n := range m.hs.profDel {
		del = append(del, n)
	}
	sort.Strings(del)
	for _, n := range del {
		out = append(out, "Saved settings "+n+": deleted")
	}
	for i := range out {
		out[i] = clean(out[i])
	}
	return out
}

// changesRequest: halosd's settings-save with every change waiting.
func (m *model) changesRequest(restart bool) (Request, error) {
	ch := setupChanges{EnvSum: m.hs.st.EnvSum, Flash: m.hs.flash, Restart: restart && m.needsRestart()}
	if len(ch.EnvSum) != 64 {
		return Request{}, fmt.Errorf("halogen.env wasn't read; press r")
	}
	for _, s := range m.optionChanges() {
		if ch.Set == nil {
			ch.Set = map[string]*string{}
		}
		if v := m.preview[s.Name]; v == "" {
			ch.Set[s.Name] = nil
		} else {
			ch.Set[s.Name] = &v
		}
	}
	for _, n := range m.pendingDrafters() {
		if ch.Drafter == nil {
			ch.Drafter = map[string]string{}
		}
		ch.Drafter[n] = m.hs.drafterOf(n)
	}
	ch.ProfileSave = append(ch.ProfileSave, m.hs.profSave...)
	for n := range m.hs.profDel {
		ch.ProfileDelete = append(ch.ProfileDelete, n)
	}
	sort.Strings(ch.ProfileDelete)
	b, err := json.Marshal(ch)
	if err != nil {
		return Request{}, err
	}
	req := Request{Action: "settings-save", Args: []string{string(b)}}
	// halosd reads one line of at most 64 KiB; the change set is escaped again inside it.
	if line, err := json.Marshal(req); err != nil || len(b) > 60<<10 || len(line) > 60<<10 {
		return Request{}, fmt.Errorf("the changes are too large to send at once; save some first")
	}
	return req, nil
}

// clearChanges drops every change waiting.
func (m *model) clearChanges() {
	m.preview = map[string]string{}
	m.hs.flash, m.hs.drafter, m.hs.profSave, m.hs.profDel = "", nil, nil, nil
}
