package main

import (
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// One palette, readable on dark and light terminals; status colours mean the same everywhere.
var (
	cAccent = lipgloss.Color("#38BDF8")
	cGood   = lipgloss.Color("#4ADE80")
	cWarn   = lipgloss.Color("#FACC15")
	cBad    = lipgloss.Color("#F87171")
	cDim    = lipgloss.Color("#7C8696")
	cBorder = lipgloss.Color("#3B4252")
	cBarBg  = lipgloss.Color("#1E2430")

	sBold   = lipgloss.NewStyle().Bold(true)
	sDim    = lipgloss.NewStyle().Foreground(cDim)
	sAccent = lipgloss.NewStyle().Foreground(cAccent)
	sGood   = lipgloss.NewStyle().Foreground(cGood)
	sWarn   = lipgloss.NewStyle().Foreground(cWarn)
	sBad    = lipgloss.NewStyle().Foreground(cBad)
	sTitle  = lipgloss.NewStyle().Foreground(cAccent).Bold(true)
)

// vt: the Linux text console (the machine's display). With 16 colours and a small font, shades
// and bold-on-accent text are hard to read, so there the console uses reverse video for the
// selection, plain lines, square corners and ">" for the pointer.
var vt = os.Getenv("TERM") == "linux"

// glyph: fancy outside the text console, plain on it.
func glyph(fancy, plain string) string {
	if vt {
		return plain
	}
	return fancy
}

// sSelected: a selected tab or range.
func sSelected() lipgloss.Style {
	if vt {
		return lipgloss.NewStyle().Reverse(true).Bold(true)
	}
	return lipgloss.NewStyle().Background(cAccent).Foreground(lipgloss.Color("#0B1220")).Bold(true)
}

func boxBorder() lipgloss.Border {
	if vt {
		return lipgloss.NormalBorder()
	}
	return lipgloss.RoundedBorder()
}

func (m *model) titleBar() string {
	left := sTitle.Render(" halOS ") + sDim.Render(glyph("▸ ", "> ")) + sBold.Render(m.host)
	if m.endpoint != "" {
		left += sDim.Render("  " + m.endpoint)
	}
	var tabs []string
	for i, n := range screenNames {
		label := fmt.Sprintf(" %d %s ", i+1, n)
		if i == m.screen {
			tabs = append(tabs, sSelected().Render(label))
		} else {
			tabs = append(tabs, sDim.Render(label))
		}
	}
	right := strings.Join(tabs, "") + " " + sDim.Render(m.now().Format("15:04:05")) + " "
	if lipgloss.Width(right) > m.w-12 { // narrow: only the screen shown, with its number
		right = sSelected().Render(fmt.Sprintf(" %d/%d %s ", m.screen+1, screens, screenNames[m.screen])) + " "
	}
	gap := m.w - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		left = cut(left, max(0, m.w-lipgloss.Width(right)-1))
		gap = max(1, m.w-lipgloss.Width(left)-lipgloss.Width(right))
	}
	line := left + strings.Repeat(" ", gap) + right
	return lipgloss.NewStyle().Width(m.w).Render(line) + "\n" + sDim.Render(strings.Repeat("─", m.w))
}

func (m *model) footer() string {
	if m.help != nil && m.login == nil && m.setup == nil {
		return sDim.Render(cut(" ↑↓ scroll  any other key closes the help", m.w))
	}
	keys := map[int]string{
		screenOverview: "↑↓ PgUp PgDn scroll  r refresh  ? help",
		screenEngine:   "↑↓ PgUp PgDn scroll  r refresh  ? help",
		screenLogs:     "s/S source  ↑↓ PgUp PgDn scroll  End follow  ? help",
		screenHealth:   "r run selftest  f problems only  ↑↓ select  t history  ? help",
		screenSettings: "↑↓ select  Enter change  S save changes  x drop changes  R restart Halogen  c set only  r reread  ? help",
	}[m.screen]
	if m.screen == screenHealth && !m.stView {
		keys = "←/→ span  ↑↓ PgUp PgDn scroll  r reread  t selftest  ? help"
	}
	if m.w < 100 { // an 80-column display: the main keys, the rest in ? help
		keys = map[int]string{
			screenOverview: "↑↓ scroll  r refresh  ? help",
			screenEngine:   "↑↓ scroll  r refresh  ? help",
			screenLogs:     "s/S source  ↑↓ scroll  End follow  ? help",
			screenHealth:   "r run  f problems  t history  ? help",
			screenSettings: "Enter change  S save  R restart  ? help",
		}[m.screen]
		if m.screen == screenHealth && !m.stView {
			keys = "←/→ span  ↑↓ scroll  t selftest  ? help"
		}
	}
	if m.screen == screenSettings && m.hsView != nil && m.edit == nil {
		k := map[int]string{
			hsFlash:    " ↑↓ select  Enter choose or download  x stop download  ? help  Esc back",
			hsPulls:    " ↑↓ select  x stop  r reread  ? help  Enter/Esc back",
			hsPreview:  " ↑↓ select  Enter download or switch  x stop download  ? help  Esc back",
			hsDrafter:  " ↑↓ select  Enter/←→ change  ? help  Esc back",
			hsNPU:      " ↑↓ select  Space tick  d default list  Enter done  ? help  Esc back",
			hsProfiles: " ↑↓ select  Enter load/save as  D delete  ? help  Esc back",
			hsHelp:     " ↑↓ scroll  any other key closes",
			hsReview:   " Enter save (and restart)  n save without restart  ? help  Esc back",
		}[m.hsView.kind]
		if m.hsView.typing {
			k = " Typing a name: Enter keeps it, Esc cancels."
			if m.hsView.kind == hsNPU {
				k = " Typing a repository: Enter asks before it downloads, Esc cancels."
			}
		}
		if m.hsView.ask != nil {
			k = " Enter or y: yes   any other key: no"
		}
		return sDim.Render(cut(k, m.w))
	}
	if m.screen == screenSettings && m.edit != nil {
		if m.edit.ask != nil {
			return sDim.Render(cut(" Enter or y applies it now, Esc leaves it as it is.", m.w))
		}
		return sDim.Render(cut(" Trying a value: Esc cancels. Nothing is saved until you apply it.", m.w))
	}
	end := "  q quit"
	if m.kiosk {
		end = "  L sign in"
		if m.signedIn != "" {
			end = "  L sign out (" + m.signedIn + ")"
		}
	}
	if m.login != nil {
		return sDim.Render(cut(" Signing in: Enter goes on, Tab changes field, Esc cancels.", m.w))
	}
	if m.setup != nil {
		s := " First-boot setup"
		if m.applying != "" {
			s += ": applying " + m.applying + "…"
		}
		return sDim.Render(cut(s, m.w))
	}
	s := " 1-5/Tab screens  " + keys + end
	if m.applying != "" {
		s = " applying " + m.applying + "…  " + keys + end
	}
	return sDim.Render(cut(s, m.w))
}

// panel draws a titled box exactly w cells wide (borders included) with body inside.
func panel(title, body string, w, h int) string {
	st := lipgloss.NewStyle().Border(boxBorder()).BorderForeground(cBorder).
		Padding(0, 1).Width(w)
	if h > 0 {
		st = st.Height(h).MaxHeight(h)
	}
	inner := w - 4
	var lines []string
	for _, l := range strings.Split(body, "\n") {
		lines = append(lines, cut(l, inner))
	}
	box := st.Render(strings.Join(lines, "\n"))
	// The title sits on the top border, Talos-style.
	parts := strings.SplitN(box, "\n", 2)
	if len(parts) == 2 && inner > 4 {
		t := " " + cut(title, inner-2) + " "
		top := lipgloss.NewStyle().Foreground(cBorder).Render(glyph("╭─", "┌─")) + sTitle.Render(t) +
			lipgloss.NewStyle().Foreground(cBorder).Render(strings.Repeat("─", max(0, w-3-lipgloss.Width(t)))+glyph("╮", "┐"))
		box = top + "\n" + parts[1]
	}
	return box
}

// bar draws pct (0-100) as a w-cell gauge, green, then yellow over 75%, red over 90%.
func bar(pct float64, w int) string {
	if w < 1 {
		return ""
	}
	if math.IsNaN(pct) {
		pct = 0
	}
	pct = max(0, min(100, pct))
	n := int(pct/100*float64(w) + 0.5)
	col := cGood
	if pct > 90 {
		col = cBad
	} else if pct > 75 {
		col = cWarn
	}
	empty := cBorder
	if vt {
		empty = cDim // the border's grey is black among the text console's 16 colours
	}
	return lipgloss.NewStyle().Foreground(col).Render(strings.Repeat("█", n)) +
		lipgloss.NewStyle().Foreground(empty).Render(strings.Repeat(glyph("░", "─"), w-n))
}

var sparks = []rune("▁▂▃▄▅▆▇█")

// spark draws the last w values of h, scaled to their own peak.
func spark(h []float64, w int) string {
	if w < 1 {
		return ""
	}
	if len(h) > w {
		h = h[len(h)-w:]
	}
	peak := 0.0
	for _, v := range h {
		if !math.IsNaN(v) {
			peak = max(peak, v)
		}
	}
	var b strings.Builder
	for i := 0; i < w-len(h); i++ {
		b.WriteRune(' ')
	}
	for _, v := range h {
		if math.IsNaN(v) {
			b.WriteRune(' ')
			continue
		}
		i := 0
		if peak > 0 {
			i = int(v / peak * float64(len(sparks)-1))
		}
		b.WriteRune(sparks[clamp(i, 0, len(sparks)-1)])
	}
	return sAccent.Render(b.String())
}

// row is "label   value" with the label padded to lw cells.
func row(label string, lw int, value string) string {
	return sDim.Render(fmt.Sprintf("%-*s", lw, label)) + value
}

func badge(state string) string {
	switch state {
	case "active", "up", "PASS":
		return sGood.Render("● " + state)
	case "activating", "reloading", "deactivating", "degraded", "WARN", "starting":
		return sWarn.Render("● " + state)
	case "failed", "down", "FAIL":
		return sBad.Render("● " + state)
	default:
		return sDim.Render("○ " + orDash(state))
	}
}

func num(p *float64, format string) string {
	if p == nil {
		return sDim.Render("–")
	}
	return fmt.Sprintf(format, *p)
}

// --- Overview -----------------------------------------------------------------------------

func (m *model) viewOverview(h int) string {
	two := m.w >= 100
	colW := m.w
	if two {
		colW = m.w / 2
	}
	var grid string
	if two {
		eh := max(lipgloss.Height(panel("", m.engineBody(colW-4), colW, 0)), lipgloss.Height(panel("", m.systemBody(m.w-colW-4), m.w-colW, 0)))
		r1 := lipgloss.JoinHorizontal(lipgloss.Top,
			panel("Halogen", m.engineBody(colW-4), colW, eh), panel("System", m.systemBody(m.w-colW-4), m.w-colW, eh))
		oh := max(lipgloss.Height(panel("", m.osBody(colW-4), colW, 0)), lipgloss.Height(panel("", m.matrixBody(m.w-colW-4, 2), m.w-colW, 0)))
		r2 := lipgloss.JoinHorizontal(lipgloss.Top,
			panel("halOS", m.osBody(colW-4), colW, oh), panel("Slots and KV pool", m.matrixBody(m.w-colW-4, 2), m.w-colW, oh))
		grid = lipgloss.JoinVertical(lipgloss.Left, r1, r2)
	} else {
		grid = lipgloss.JoinVertical(lipgloss.Left,
			panel("Halogen", m.engineBody(colW-4), colW, 0), panel("System", m.systemBody(colW-4), colW, 0),
			panel("halOS", m.osBody(colW-4), colW, 0), panel("Slots and KV pool", m.matrixBody(colW-4, 2), colW, 0))
	}
	grid = lipgloss.JoinVertical(lipgloss.Left, grid, panel("Storage", m.diskBody(m.w-4), m.w, 0))
	left := h - lipgloss.Height(grid)
	if left >= 4 {
		grid = lipgloss.JoinVertical(lipgloss.Left, grid,
			panel("Log: "+logSources[m.logSrc].Name, m.logLines(left-2, m.w-4, 0), m.w, left))
	}
	return m.scrolled(grid, h)
}

func (m *model) engineBody(w int) string {
	const lw = 13
	h := m.hal
	var b []string
	state := clean(h.Halogen.State)
	if m.halErr != "" && state == "" {
		state = "unknown"
	}
	line := row("Service", lw, badge(state))
	if h.Halogen.Fetch == "active" || h.Halogen.Fetch == "activating" {
		line += sWarn.Render("  downloading/checking")
	}
	b = append(b, line)
	served := clean(shownFlash(h.Flash.Served))
	if served != "" {
		s := served
		if h.Flash.ByMemory {
			s += sDim.Render(" (by memory)")
		}
		b = append(b, row("Checkpoint", lw, s))
	}
	if h.Flash.FallbackReason != nil {
		b = append(b, sWarn.Render("  you chose "+clean(shownFlash(h.Flash.Chosen))+": "+clean(*h.Flash.FallbackReason)))
	}
	id := h.ModelID
	if m.snap.Info != nil && m.snap.Info.Model != "" {
		id = m.snap.Info.Model // what Halogen itself says it serves
	}
	if id != "" {
		b = append(b, row("Model id", lw, clean(id)))
	}
	if h.APIKey == "off" {
		b = append(b, row("API key", lw, sBad.Render("off: anyone who reaches 8731 can use it")))
	}
	if len(h.Duplicates) > 0 {
		b = append(b, sWarn.Render("  set twice in halogen.env: "+clean(strings.Join(h.Duplicates, " "))))
	}
	if m.halErr != "" {
		b = append(b, sBad.Render("  status: "+m.halErr))
	}
	s := m.snap.Latest
	switch {
	case s != nil:
		b = append(b, row("Engine", lw, badge(clean(s.Status))))
		sw := max(0, w-lw-22)
		b = append(b, row("Generation", lw, fmt.Sprintf("%-20s", num(s.Throughput, "%.1f tok/s")))+spark(m.hist["throughput"], sw))
		b = append(b, row("Prefill", lw, fmt.Sprintf("%-20s", num(s.PrefillThroughput, "%.0f tok/s")))+spark(m.hist["prefill_throughput"], sw))
		b = append(b, row("Requests", lw, num(s.RequestsPerMin, "%.1f/min")+sDim.Render("  cache hits ")+num(pct(s.CacheHitRate), "%.0f%%")+
			sDim.Render("  drafts ")+num(pct(s.DraftAcceptance), "%.0f%%")))
	case m.snapErr != "":
		if m.healthOK {
			b = append(b, row("Engine", lw, badge("up")), sDim.Render("  no live numbers: "+cut(m.snapErr, 60)),
				sDim.Render("  (sudo systemctl status halos-engine)"))
		} else {
			b = append(b, row("Engine", lw, badge("down")), sDim.Render("  no answer on /health: sudo halos logs"))
		}
	}
	return strings.Join(b, "\n")
}

func pct(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p * 100
	return &v
}

func (m *model) systemBody(w int) string {
	const lw = 9
	bw := max(4, w-lw-16)
	var b []string
	b = append(b, row("CPU", lw, bar(m.cpu, bw)+fmt.Sprintf(" %3.0f%%", m.cpu)))
	if m.mem.Total > 0 {
		used := m.mem.Total - m.mem.Available
		b = append(b, row("Memory", lw, bar(100*float64(used)/float64(m.mem.Total), bw)+
			fmt.Sprintf(" %s/%s", strings.TrimSuffix(gib(used), " GiB"), gib(m.mem.Total))))
	}
	if g := m.gpu; g.Found {
		b = append(b, row("GPU", lw, bar(float64(g.Busy), bw)+fmt.Sprintf(" %3d%%", g.Busy)))
		if g.GTTTotal > 0 {
			b = append(b, row("GTT", lw, bar(100*float64(g.GTTUsed)/float64(g.GTTTotal), bw)+
				fmt.Sprintf(" %s/%s", strings.TrimSuffix(gib(uint64(g.GTTUsed)), " GiB"), gib(uint64(g.GTTTotal)))))
		}
		var extra []string
		if g.HasTemp {
			extra = append(extra, fmt.Sprintf("GPU %.0f°C", float64(g.TempMilli)/1000))
		}
		if m.hasCPUTemp {
			extra = append(extra, fmt.Sprintf("CPU %.0f°C", float64(m.cpuTemp)/1000))
		}
		if g.HasPower {
			extra = append(extra, fmt.Sprintf("%.0f W", float64(g.PowerMicro)/1e6))
		}
		if len(extra) > 0 {
			b = append(b, row("Sensors", lw, strings.Join(extra, "  ")))
		}
		b = append(b, row("", lw, spark(m.gpuHist, max(0, w-lw))))
	} else {
		b = append(b, row("GPU", lw, sDim.Render("not found")))
	}
	npu := sDim.Render("none")
	if m.npu {
		npu = "present"
	}
	b = append(b, row("NPU", lw, npu)+sDim.Render("  power profile ")+orDash(m.profile))
	b = append(b, row("Load", lw, orDash(m.load))+sDim.Render("  up ")+fmtDur(m.uptime))
	return strings.Join(b, "\n")
}

func (m *model) osBody(w int) string {
	const lw = 11
	o := m.osInfo
	var b []string
	if m.osErr != "" && o.Release == "" {
		return sBad.Render("bootc status: " + m.osErr)
	}
	if o.Release == "" {
		return sDim.Render("reading…")
	}
	ch := sDim.Render("none (pinned)")
	if o.Channel != nil {
		ch = clean(*o.Channel)
	}
	ed := clean(o.Edition) + " edition"
	if o.Kernel == "next" {
		ed += ", " + sWarn.Render("test kernel")
	}
	b = append(b, row("Release", lw, sBold.Render(clean(o.Release))+sDim.Render("  ")+ed))
	if o.Channel != nil && *o.Channel == "linux-next" {
		ch = sWarn.Render("linux-next (ended: sudo halos switch edge)")
	}
	b = append(b, row("Channel", lw, ch)+sDim.Render("  Halogen ")+clean(o.Halogen.Version))
	if d := imageAgeDays(o.Booted, time.Now()); d >= 0 {
		age := fmt.Sprintf("%d days ago", d)
		if d > oldImageDays && o.Staged == nil {
			fix := "sudo halos upgrade"
			if o.Channel == nil {
				fix = "pinned: sudo halos switch stable"
			}
			b = append(b, row("Built", lw, sWarn.Render(age+": no security fixes since; "+fix)))
		} else {
			b = append(b, row("Built", lw, sDim.Render(age)))
		}
	}
	switch {
	case o.RollbackQueued && o.Rollback != nil:
		b = append(b, row("Next boot", lw, dep(o.Rollback)+sWarn.Render(" rollback queued")))
	case o.Staged != nil:
		b = append(b, row("Next boot", lw, dep(o.Staged)+sAccent.Render(" staged: Settings > Updates restarts")))
	default:
		b = append(b, row("Next boot", lw, sDim.Render("no change staged")))
	}
	if o.Rollback != nil {
		b = append(b, row("Rollback", lw, dep(o.Rollback)))
	}
	sig := sGood.Render("checked on every update")
	if !o.SignaturesChecked {
		sig = sWarn.Render("not checked yet: sudo halos upgrade")
	}
	b = append(b, row("Signatures", lw, sig))
	return strings.Join(b, "\n")
}

// oldImageDays: past this, Overview, the selftest and the login screen say the image is old.
const oldImageDays = 30

// imageAgeDays is how many days ago the booted image was built (bootc's image timestamp), or -1.
func imageAgeDays(d *Deployment, now time.Time) int {
	if d == nil {
		return -1
	}
	t, err := time.Parse(time.RFC3339, d.Built)
	if err != nil || t.After(now) {
		return -1
	}
	return int(now.Sub(t).Hours() / 24)
}

// dep names a deployment by its release, and by its channel tag when that differs.
func dep(d *Deployment) string { return depText(d, true) }

// plainDep is dep without colour, for values that are not drawn as they are (Settings rows).
func plainDep(d *Deployment) string { return depText(d, false) }

func depText(d *Deployment, styled bool) string {
	if d == nil {
		return "–"
	}
	ref := clean(d.Ref)
	tag := ""
	if i := strings.LastIndex(ref, ":"); i >= 0 && !strings.Contains(ref[i:], "/") {
		tag = ref[i+1:]
	}
	if i := strings.Index(ref, "@sha256:"); i >= 0 {
		tag = "pinned"
	}
	v := clean(d.Version)
	switch {
	case v == "":
		return orDash(tag)
	case tag == "" || tag == v:
		return v
	case !styled:
		return v + " (" + tag + ")"
	default:
		return v + sDim.Render(" ("+tag+")")
	}
}

// diskBody lists every mounted file system, in two columns when the window is wide.
func (m *model) diskBody(w int) string {
	if len(m.disks) == 0 {
		return sDim.Render("reading…")
	}
	cols := 1
	if w >= 96 && len(m.disks) > 3 {
		cols = 2
	}
	gap := 3
	cw := (w - gap*(cols-1)) / cols
	mw := 8
	for _, d := range m.disks {
		mw = max(mw, ansi.StringWidth(clean(d.Mount)))
	}
	mw = min(mw, max(8, cw*2/5))
	const tail = 22 // " 100% of 1863.0 GiB"
	dw := min(26, max(0, cw-mw-1-tail-10))
	if dw < 10 {
		dw = 0
	}
	bw := max(4, cw-mw-1-tail-dw)
	var cells []string
	for _, d := range m.disks {
		p := 100 * float64(d.Used) / float64(d.Total)
		c := sBold.Render(fmt.Sprintf("%-*s", mw, cut(clean(d.Mount), mw))) + " " + bar(p, bw) +
			fmt.Sprintf(" %3.0f%% of %-10s", p, gib(d.Total))
		if dw > 0 {
			c += sDim.Render(cut(" "+clean(d.Device)+" "+clean(d.FSType), dw))
		}
		cells = append(cells, c)
	}
	rows := (len(cells) + cols - 1) / cols
	var b []string
	for r := 0; r < rows; r++ {
		line := ""
		for c := 0; c < cols; c++ {
			i := c*rows + r
			if i >= len(cells) {
				break
			}
			cell := cells[i]
			if c < cols-1 {
				cell += strings.Repeat(" ", max(0, cw-ansi.StringWidth(cell)+gap))
			}
			line += cell
		}
		b = append(b, line)
	}
	return strings.Join(b, "\n")
}

// --- Logs ---------------------------------------------------------------------------------

func (m *model) logRows() int { return max(1, m.h-4-3) }

// logLines renders the n lines ending off lines above the newest, each cut to w cells.
func (m *model) logLines(n, w, off int) string {
	if !m.unlocked() {
		return sDim.Render("Locked on the display: L and an admin's sign-in show the journal.")
	}
	end := len(m.logs) - off
	start := max(0, end-n)
	var out []string
	for _, l := range m.logs[start:max(start, end)] {
		ts := l.Time.Format("15:04:05")
		unit := fmt.Sprintf("%-14s", cut(l.Unit, 14))
		text := l.Text
		st := lipgloss.NewStyle()
		switch {
		case l.Priority <= 3:
			st = sBad
		case l.Priority == 4:
			st = sWarn
		}
		out = append(out, sDim.Render(ts+" ")+sAccent.Render(unit)+" "+st.Render(cut(text, max(0, w-24))))
	}
	if len(out) == 0 {
		return sDim.Render("no lines yet")
	}
	return strings.Join(out, "\n")
}

func (m *model) viewLogs(h int) string {
	var tabs []string
	for i, s := range logSources {
		if i == m.logSrc {
			tabs = append(tabs, sTitle.Render("["+s.Name+"]"))
		} else {
			tabs = append(tabs, sDim.Render(" "+s.Name+" "))
		}
	}
	state := sGood.Render("following")
	if m.logOff > 0 {
		state = sWarn.Render(fmt.Sprintf("scrolled up %d lines (End: follow)", m.logOff))
	}
	head := " " + strings.Join(tabs, " ") + "   " + state
	rows := max(1, h-2)
	return head + "\n\n" + lipgloss.NewStyle().PaddingLeft(1).Render(m.logLines(rows, m.w-2, m.logOff))
}

// --- Health -------------------------------------------------------------------------------

func statusStyle(s string) lipgloss.Style {
	switch s {
	case "PASS":
		return sGood
	case "WARN":
		return sWarn
	case "FAIL":
		return sBad
	default:
		return sDim
	}
}

func (m *model) viewHealth(h int) string {
	var head []string
	switch {
	case m.running:
		head = append(head, sWarn.Render(fmt.Sprintf(" Running the selftest… %d checks so far", len(m.checks))))
	case m.summary != nil:
		s := m.summary
		head = append(head, fmt.Sprintf(" Selftest at %s: %s  %s  %s  %s", m.stAt.Format("15:04"),
			sGood.Render(fmt.Sprintf("%d passed", s.Passed)), sWarn.Render(fmt.Sprintf("%d warnings", s.Warnings)),
			sBad.Render(fmt.Sprintf("%d failed", s.Failed)), sDim.Render(fmt.Sprintf("%d skipped", s.Skipped))))
	case m.stErr != "":
		head = append(head, sBad.Render(" The selftest didn't finish: "+m.stErr))
	default:
		return "\n " + sBold.Render("Press r to run the selftest.") + "\n\n " +
			sDim.Render("It checks the hardware and the setup and changes nothing (sudo halos selftest).") + "\n " +
			sDim.Render("It takes about a minute.")
	}
	if m.header != nil {
		hd := m.header
		head = append(head, sDim.Render(" "+cut(fmt.Sprintf("%s edition, Halogen %s, kernel %s, %s, BIOS %s",
			hd.Edition, hd.Halogen, hd.Kernel, hd.Board, hd.BIOS), m.w-2)))
	}
	if m.problems {
		head = append(head, sWarn.Render(" Showing warnings and failures only (f: all)"))
	}
	list := m.shownChecks()
	detail := ""
	if len(list) > 0 {
		c := list[clamp(m.sel, 0, len(list)-1)]
		detail = lipgloss.NewStyle().Width(m.w - 4).Render(statusStyle(c.Status).Render(c.Status+" "+c.Name) + ": " + c.Message)
		detail = panel("Details", detail, m.w, 0)
	}
	rows := max(1, h-len(head)-1-lipgloss.Height(detail))
	start := 0
	if m.sel >= rows {
		start = m.sel - rows + 1
	}
	var lines []string
	for i := start; i < len(list) && i < start+rows; i++ {
		c := list[i]
		l := statusStyle(c.Status).Render(fmt.Sprintf(" %-4s ", c.Status)) + sBold.Render(fmt.Sprintf("%-20s", cut(c.Name, 20))) + " " +
			cut(c.Message, max(0, m.w-29))
		if i == m.sel {
			l = selRow(m.w).Render(l)
		}
		lines = append(lines, l)
	}
	for len(lines) < rows {
		lines = append(lines, "")
	}
	return strings.Join(head, "\n") + "\n" + strings.Join(lines, "\n") + "\n" + detail
}
