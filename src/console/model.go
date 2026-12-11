package main

import (
	"context"
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

const (
	screenOverview = iota
	screenEngine
	screenLogs
	screenHealth
	screenSettings
	screens
)

var screenNames = []string{"Overview", "Engine", "Logs", "Health", "Settings"}

const (
	sysEvery     = 2 * time.Second
	kioskRepaint = 30 * time.Second // the display's full redraw (Update)
	readyShown   = 20 * time.Second // the "Halogen is ready" box (readyBox)
	// Halogen's units and settings are read directly (no audited halos run), every 30 s.
	// bootc status runs under the os-update audit key, so only at start and on r.
	statusEvery = 30 * time.Second
	histLen     = 120
	maxLogs     = 5000
)

type model struct {
	cfg    Config
	ctx    context.Context
	cancel context.CancelFunc
	now    func() time.Time

	w, h   int
	screen int
	host   string

	refreshing int // reads that r started and that haven't answered yet

	osInfo   OSInfo
	osErr    string
	endpoint string
	hal      HalogenStatus
	halErr   string
	halAt    time.Time

	snap     Snapshot
	snapErr  string
	healthOK bool

	cpuPrev    CPUTimes
	cpu        float64
	mem        Mem
	load       string
	uptime     time.Duration
	gpu        GPU
	cpuTemp    int64
	hasCPUTemp bool
	profile    string
	npu        bool
	disks      []Disk
	hist       map[string][]float64 // tile numbers, one per new engine sample
	lastT      int64
	cpuHist    []float64
	gpuHist    []float64

	off [screens]int // lines scrolled down, per screen (Overview and Engine)

	logSrc    int
	logs      []LogLine
	logCh     chan LogLine
	logCancel context.CancelFunc
	logOff    int // lines scrolled up from the newest

	checks   []Check
	header   *Check
	summary  *Check
	running  bool
	stCh     chan Check
	stDone   chan error
	stErr    string
	stAt     time.Time
	sel      int
	problems bool

	hRange     int // histRanges
	histOS     map[string][]float64
	histHal    map[string][]float64
	histHalErr string
	stView     bool // the Health screen shows the selftest, not the history

	settings   []Setting
	setErr     string
	setSel     int
	setOnly    bool
	preview    map[string]string // values tried in the editor: shown, never saved
	edit       *editor
	notice     string
	applying   string // the request halosd is carrying out, if any
	askRestart bool   // R was pressed on Settings: Enter or y restarts Halogen through halosd

	repainted   time.Time // the display's last full redraw (Update)
	sysSeen     bool      // a system reading came in (so a change of healthOK is news)
	readyUntil  time.Time // the "Halogen is ready" box shows until then (readyBox)
	kiosk       bool      // on the machine's display (halos-kiosk.service): no quit, changes need a sign-in
	help        *hsPicker // the screen's ? help, over the screen (Settings uses hsView's)
	failsPath   string    // the kiosk's wrong tries across restarts (failsFile); "" elsewhere and in tests
	signedIn    string    // the admin signed in on the display
	lastKey     time.Time // the last key while signed in
	signedAt    time.Time // when the sign-in began
	codeUntil   time.Time // an invitation code is in the notice until then
	fails       int       // wrong sign-ins in a row on the display
	waitUntil   time.Time // no sign-in before this, after 3 wrong ones
	login       *login
	pending     *pendingApply // a change chosen before a sign-in, asked about again after it
	setup       *setupFlow    // first-boot setup on the display, while no admin exists (setup.go)
	hs          hsState       // the Halogen model settings (Flash list, draft heads, NPU models, profiles; halsetup.go)
	hsView      *hsPicker     // a picker or box over the Settings screen (halsetupview.go)
	pullTicking bool          // a read of the downloads is due (pullview.go)
}

func newModel(ctx context.Context, cfg Config) *model {
	h, _ := os.Hostname()
	ctx, cancel := context.WithCancel(ctx) // quitting ends every command still running
	return &model{cfg: cfg, ctx: ctx, cancel: cancel, now: time.Now, host: cut(clean(h), 40), w: 100, h: 30,
		hist: map[string][]float64{}, preview: map[string]string{}}
}

// --- messages -----------------------------------------------------------------------------

type sysMsg struct {
	cpu      CPUTimes
	mem      Mem
	load     string
	uptime   time.Duration
	gpu      GPU
	cpuTemp  int64
	hasTemp  bool
	profile  string
	npu      bool
	disks    []Disk
	snap     Snapshot
	snapErr  error
	healthOK bool
}
type sysTick struct{}
type halMsg struct {
	st     HalogenStatus
	err    error
	manual bool // from r: schedules no next read
}
type halTick struct{}
type seriesMsg map[string][]float64
type osMsg struct {
	info     OSInfo
	err      error
	endpoint string
	manual   bool
}
type logMsg struct {
	ch   chan LogLine
	line LogLine
	ok   bool
}
type checkMsg struct {
	ch chan Check
	c  Check
	ok bool
}

// checkDone comes once every line has been read: the run's error is sent before its channel closes.
type checkDone struct {
	ch  chan Check
	err error
}

func (m *model) readSys() tea.Cmd {
	cfg, ctx := m.cfg, m.ctx
	return func() tea.Msg {
		var s sysMsg
		s.cpu, _ = readCPU(cfg.Proc)
		s.mem, _ = readMem(cfg.Proc)
		s.load = readLoad(cfg.Proc)
		s.uptime = readUptime(cfg.Proc)
		s.gpu = readGPU(cfg.Sys)
		s.cpuTemp, s.hasTemp = readCPUTemp(cfg.Sys)
		s.profile = readWord(cfg.Sys + "/firmware/acpi/platform_profile")
		s.npu = npuPresent(cfg.Dev)
		s.disks = readDisks(cfg.Mounts)
		s.snap, s.snapErr = readSnapshot(ctx, cfg)
		if s.snapErr != nil {
			s.healthOK = healthUp(ctx, cfg)
		}
		return s
	}
}

func (m *model) readHal() tea.Cmd {
	cfg, ctx := m.cfg, m.ctx
	return func() tea.Msg { st, err := readHalogen(ctx, cfg); return halMsg{st: st, err: err} }
}

// refreshNow (r): one read at a time; its answer starts no polling loop.
func (m *model) refreshNow() tea.Cmd {
	if m.refreshing > 0 {
		return nil
	}
	m.refreshing = 2
	cfg, ctx := m.cfg, m.ctx
	return tea.Batch(
		func() tea.Msg { st, err := readHalogen(ctx, cfg); return halMsg{st: st, err: err, manual: true} },
		func() tea.Msg {
			info, err := readOS(ctx, cfg)
			return osMsg{info, err, readEndpoint(ctx, cfg), true}
		})
}

func (m *model) readOS() tea.Cmd {
	cfg, ctx := m.cfg, m.ctx
	return func() tea.Msg {
		info, err := readOS(ctx, cfg)
		return osMsg{info, err, readEndpoint(ctx, cfg), false}
	}
}

func after(d time.Duration, msg tea.Msg) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return msg })
}

func waitLog(ch chan LogLine) tea.Cmd {
	return func() tea.Msg { l, ok := <-ch; return logMsg{ch, l, ok} }
}

func waitCheck(ch chan Check, done chan error) tea.Cmd {
	return func() tea.Msg {
		c, ok := <-ch
		if !ok {
			return checkDone{ch, <-done}
		}
		return checkMsg{ch, c, ok}
	}
}

// startLogs follows the chosen journal source from its last 300 lines.
func (m *model) startLogs() tea.Cmd {
	if m.logCancel != nil {
		m.logCancel()
	}
	ctx, cancel := context.WithCancel(m.ctx)
	ch := make(chan LogLine, 256)
	m.logCancel, m.logCh, m.logs, m.logOff = cancel, ch, nil, 0
	cfg, src := m.cfg, logSources[m.logSrc]
	go func() {
		defer close(ch)
		if err := followJournal(ctx, cfg, src, 300, ch); err != nil && ctx.Err() == nil {
			ch <- LogLine{Time: time.Now(), Unit: "console", Priority: 3, Text: "journalctl stopped: " + cut(clean(err.Error()), 200)}
		}
	}()
	return waitLog(ch)
}

func (m *model) startSelftest() tea.Cmd {
	if m.running {
		return nil
	}
	ch, done := make(chan Check, 64), make(chan error, 1)
	m.stCh, m.stDone, m.running, m.checks, m.header, m.summary, m.stErr, m.sel = ch, done, true, nil, nil, nil, "", 0
	m.stAt = m.now()
	cfg, ctx := m.cfg, m.ctx
	go func() { err := runSelftest(ctx, cfg, ch); done <- err; close(ch) }()
	return waitCheck(ch, done)
}

func (m *model) readSeries() tea.Cmd {
	cfg, ctx, now := m.cfg, m.ctx, m.now()
	return func() tea.Msg {
		h, err := readSeries(ctx, cfg, now, histLen, sysEvery)
		if err != nil {
			return nil
		}
		return seriesMsg(h)
	}
}

func (m *model) Init() tea.Cmd {
	first := m.readSettings()
	if m.screen == screenSettings { // halos settings: the model rows and downloads too
		first = m.readAll()
	}
	return tea.Batch(m.readSeries(), m.readSys(), m.readHal(), m.readOS(), m.startLogs(), first,
		m.readHist(), after(histEvery, histTick{}), m.checkSetup())
}

func push(h []float64, v float64) []float64 {
	h = append(h, v)
	if len(h) > histLen {
		h = h[len(h)-histLen:]
	}
	return h
}

// Update is update plus the display's full repaints. On tty1 the kernel and systemd may still
// write over the console, and the renderer redraws only lines it thinks changed, leaving broken
// boxes. So the kiosk redraws everything at each setup step and every 30 s; Ctrl-L does it at once.
func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	before := m.shownStep()
	next, cmd := m.update(msg)
	if m.repaint(before, msg) {
		return next, tea.Batch(cmd, tea.ClearScreen)
	}
	return next, cmd
}

// repaint: whether the kiosk redraws the whole screen after msg; before is the earlier setup step.
func (m *model) repaint(before int, msg tea.Msg) bool {
	if !m.kiosk {
		return false
	}
	if _, tick := msg.(sysTick); m.shownStep() != before || tick && m.now().Sub(m.repainted) >= kioskRepaint {
		m.repainted = m.now()
		return true
	}
	return false
}

// shownStep: the setup step showing, or -1 when setup isn't on the screen.
func (m *model) shownStep() int {
	if m.setup == nil {
		return -1
	}
	return m.setup.step
}

func (m *model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case sysTick:
		m.expire()
		return m, m.readSys()
	case sysMsg:
		if m.cpuPrev.Total > 0 {
			m.cpu = cpuPercent(m.cpuPrev, msg.cpu)
			m.cpuHist = push(m.cpuHist, m.cpu)
		}
		m.cpuPrev = msg.cpu
		m.mem, m.load, m.uptime, m.gpu = msg.mem, msg.load, msg.uptime, msg.gpu
		m.cpuTemp, m.hasCPUTemp, m.profile, m.npu, m.disks = msg.cpuTemp, msg.hasTemp, msg.profile, msg.npu, msg.disks
		if m.gpu.Found {
			m.gpuHist = push(m.gpuHist, float64(m.gpu.Busy))
		}
		if msg.healthOK && !m.healthOK && m.sysSeen { // Halogen came up while the console ran
			m.readyUntil = m.now().Add(readyShown)
		}
		m.healthOK, m.sysSeen = msg.healthOK, true
		if msg.snapErr != nil {
			m.snap, m.snapErr = Snapshot{}, cut(clean(msg.snapErr.Error()), 120)
		} else {
			m.snap, m.snapErr = msg.snap, ""
			if l := m.snap.Latest; l != nil && l.T != m.lastT {
				m.lastT = l.T
				for _, f := range tileFields {
					v := math.NaN()
					if p := l.field(f); p != nil {
						v = *p
					}
					m.hist[f] = push(m.hist[f], v)
				}
			}
		}
		return m, after(sysEvery, sysTick{})
	case seriesMsg:
		// The past, under whatever came live meanwhile.
		for f, h := range msg {
			m.hist[f] = append(h, m.hist[f]...)
			if len(m.hist[f]) > histLen {
				m.hist[f] = m.hist[f][len(m.hist[f])-histLen:]
			}
		}
	case halTick:
		return m, m.readHal()
	case halMsg:
		if msg.err != nil {
			m.halErr = clean(msg.err.Error())
		} else {
			m.hal, m.halErr, m.halAt = msg.st, "", m.now()
		}
		if msg.manual {
			m.refreshing = max(0, m.refreshing-1)
			return m, nil
		}
		if m.screen == screenSettings && m.edit == nil {
			return m, tea.Batch(after(statusEvery, halTick{}), m.readSettings())
		}
		return m, after(statusEvery, halTick{})
	case osMsg:
		if msg.err != nil {
			m.osErr = clean(msg.err.Error())
		} else {
			m.osInfo, m.osErr = msg.info, ""
		}
		if msg.endpoint != "" {
			m.endpoint = msg.endpoint
		}
		if msg.manual {
			m.refreshing = max(0, m.refreshing-1)
		}
		return m, m.readSettings() // the channel and edition come from here
	case histTick:
		if m.screen == screenHealth && !m.stView {
			return m, tea.Batch(m.readHist(), after(histEvery, histTick{}))
		}
		return m, after(histEvery, histTick{})
	case histMsg:
		if msg.rng == m.hRange {
			m.histOS, m.histHal, m.histHalErr = msg.os, msg.hal, msg.halErr
		}
	case settingsMsg:
		m.settings, m.setErr = msg.list, ""
		if msg.err != nil {
			m.setErr = cut(clean(msg.err.Error()), 200)
		}
		if m.edit != nil && (m.edit.idx >= len(m.settings)) {
			m.edit = nil
		}
	case applyMsg:
		if m.setupApplied(msg) {
			if m.setup == nil { // setup ended: read the settings it changed
				return m, m.readSettings()
			}
			return m, nil
		}
		return m, m.applied(msg)
	case setupMsg:
		m.setupBegin(msg)
	case hsMsg:
		m.gotSetup(msg)
	case pullsMsg:
		return m, m.gotPulls(msg)
	case pullTick:
		return m, m.pullTicked()
	case logMsg:
		if msg.ch != m.logCh || !msg.ok {
			return m, nil // a source left behind, or journalctl ended
		}
		m.logs = append(m.logs, msg.line)
		if len(m.logs) > maxLogs {
			m.logs = m.logs[len(m.logs)-maxLogs:]
		}
		if m.logOff > 0 {
			m.logOff++ // stay on the same lines while scrolled up
		}
		return m, waitLog(msg.ch)
	case checkMsg:
		if msg.ch != m.stCh {
			return m, nil
		}
		c := msg.c
		switch c.Type {
		case "header":
			m.header = &c
		case "summary":
			m.summary = &c
		case "check":
			m.checks = append(m.checks, c)
		}
		return m, waitCheck(msg.ch, m.stDone)
	case checkDone:
		if msg.ch != m.stCh {
			return m, nil
		}
		m.running = false
		if msg.err != nil && m.summary == nil {
			m.stErr = cut(clean(msg.err.Error()), 200)
		}
	case loginMsg:
		return m, m.loggedIn(msg)
	case tea.KeyPressMsg:
		return m, m.key(msg.String())
	}
	return m, nil
}

func (m *model) key(k string) tea.Cmd {
	if m.readyBox() != "" { // the first key only closes the "Halogen is ready" box
		m.readyUntil = time.Time{}
		return nil
	}
	if m.kiosk {
		if m.login != nil {
			if m.now().Sub(m.login.at) > loginIdle {
				m.login, m.notice = nil, "The sign-in box was left open, so it was closed and its change dropped."
				return nil
			}
			m.login.at = m.now()
			return m.loginKey(k)
		}
		if p := m.pending; p != nil {
			// Ask about the pending change again: someone else may have chosen it before the admin came.
			m.pending = nil
			if k == "enter" || k == "y" {
				cmd := m.apply(p.name, p.req)
				if m.setup != nil {
					m.setup.busy = cmd != nil
				}
				return cmd
			}
			m.notice = "Not applied: " + describe(p.req) + "."
			if m.setup != nil {
				m.setup.err = "Not applied. Enter tries again, Esc skips this step."
			}
			return nil
		}
		m.expire()
		if m.signedIn != "" {
			m.lastKey = m.now()
		}
		if m.setup != nil {
			if k == "ctrl+l" {
				return tea.ClearScreen
			}
			return m.setupKey(k)
		}
		switch k {
		case "q", "ctrl+c":
			if typing := m.edit != nil || (m.hsView != nil && m.hsView.typing); !typing || k == "ctrl+c" {
				if k == "ctrl+c" && (m.edit != nil || m.hsView != nil) {
					m.edit, m.hsView = nil, nil // Esc's job here: Ctrl-C never quits the display's console
					return nil
				}
				m.notice = "This is the machine's own display: there is nothing to quit to."
				return nil
			}
		case "L":
			if m.edit == nil && (m.hsView == nil || !m.hsView.typing) {
				m.help = nil // the sign-in box takes the screen
				if m.signedIn != "" {
					m.signedIn, m.notice = "", "Signed out."
				} else {
					m.openLogin(nil, "")
				}
				return nil
			}
		}
	}
	if m.help != nil {
		m.helpKey(k)
		return nil
	}
	if m.screen == screenSettings && m.edit != nil {
		return m.editKey(k) // typing: every key goes to the editor
	}
	if m.screen == screenSettings && m.hsView != nil {
		return m.hsKey(k) // a picker or box: its keys first
	}
	switch k {
	case "q", "ctrl+c":
		m.cancel()
		return tea.Quit
	case "1", "2", "3", "4", "5":
		return m.goTo(int(k[0] - '1'))
	case "tab":
		return m.goTo((m.screen + 1) % screens)
	case "shift+tab":
		return m.goTo((m.screen + screens - 1) % screens)
	case "ctrl+l":
		return tea.ClearScreen
	case "?", "f1":
		if m.screen != screenSettings && !(m.screen == screenLogs && !m.unlocked()) { // Settings' ? explains the selected row; locked Logs show nothing to explain
			t, l := m.screenHelp()
			m.help = &hsPicker{kind: hsHelp, title: t, lines: l}
			return nil
		}
	}
	switch m.screen {
	case screenOverview, screenEngine:
		switch k {
		case "r":
			return m.refreshNow()
		}
		switch k {
		case "up", "k":
			m.off[m.screen]--
		case "down", "j":
			m.off[m.screen]++
		case "pgup", "b":
			m.off[m.screen] -= 10
		case "pgdown", "space":
			m.off[m.screen] += 10
		case "home", "g":
			m.off[m.screen] = 0
		case "end", "G":
			m.off[m.screen] = 1 << 30 // the view keeps it within the text
		}
		m.off[m.screen] = max(0, m.off[m.screen]) // scrolled caps it at the bottom
	case screenLogs:
		page := m.logRows() - 1
		switch k {
		case "s", "right":
			m.logSrc = (m.logSrc + 1) % len(logSources)
			return m.startLogs()
		case "S", "left":
			m.logSrc = (m.logSrc + len(logSources) - 1) % len(logSources)
			return m.startLogs()
		case "up", "k":
			m.logOff++
		case "down", "j":
			m.logOff--
		case "pgup", "b":
			m.logOff += page
		case "pgdown", "space":
			m.logOff -= page
		case "home", "g":
			m.logOff = len(m.logs)
		case "end", "G":
			m.logOff = 0
		}
		m.logOff = clamp(m.logOff, 0, max(0, len(m.logs)-m.logRows()))
	case screenSettings:
		return m.settingsKey(k)
	case screenHealth:
		if k == "t" {
			m.stView = !m.stView
			if !m.stView {
				return m.readHist()
			}
			return nil
		}
		if !m.stView {
			switch k {
			case "r":
				return m.readHist()
			case "left", "h", "[":
				m.hRange = (m.hRange + len(histRanges) - 1) % len(histRanges)
				m.off[screenHealth] = 0
				return m.readHist()
			case "right", "l", "]":
				m.hRange = (m.hRange + 1) % len(histRanges)
				m.off[screenHealth] = 0
				return m.readHist()
			case "up", "k":
				m.off[m.screen]--
			case "down", "j":
				m.off[m.screen]++
			case "pgup", "b":
				m.off[m.screen] -= 10
			case "pgdown", "space":
				m.off[m.screen] += 10
			case "home", "g":
				m.off[m.screen] = 0
			case "end", "G":
				m.off[m.screen] = 1 << 30
			}
			m.off[m.screen] = max(0, m.off[m.screen])
			return nil
		}
		list := m.shownChecks()
		switch k {
		case "r", "enter":
			if !m.unlocked() {
				m.notice = "Running the selftest needs an admin's sign-in on this display: press L."
				return nil
			}
			return m.startSelftest()
		case "f":
			m.problems = !m.problems
			m.sel = 0
		case "up", "k":
			m.sel--
		case "down", "j":
			m.sel++
		case "pgup":
			m.sel -= 10
		case "pgdown":
			m.sel += 10
		case "home", "g":
			m.sel = 0
		case "end", "G":
			m.sel = len(list) - 1
		}
		m.sel = clamp(m.sel, 0, max(0, len(m.shownChecks())-1))
	}
	return nil
}

// goTo shows a screen; Settings is read again on the way in.
func (m *model) goTo(s int) tea.Cmd {
	was := m.screen
	m.screen, m.askRestart = s, false
	if was != s && !m.stickyNotice() {
		m.notice = "" // a note belongs to the screen it was made on
	}
	if s == screenSettings && was != s {
		return m.readAll()
	}
	return nil
}

// stickyNotice: a notice that stays across screens: an invitation code still valid, or a sign-out.
func (m *model) stickyNotice() bool {
	return !m.codeUntil.IsZero() || strings.HasPrefix(m.notice, "Signed out") ||
		strings.HasPrefix(m.notice, "The invitation code is hidden")
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func val(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func (m *model) shownChecks() []Check {
	if !m.problems {
		return m.checks
	}
	var out []Check
	for _, c := range m.checks {
		if c.Status == "WARN" || c.Status == "FAIL" {
			out = append(out, c)
		}
	}
	return out
}

func (m *model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.WindowTitle = "halOS console: " + m.host
	return v
}

func (m *model) render() string {
	if m.w < 40 || m.h < 12 {
		return "The window is too small for the console (40×12 at least)."
	}
	top := m.titleBar()
	foot := m.footer()
	bodyH := m.h - lipgloss.Height(top) - lipgloss.Height(foot)
	var body string
	switch {
	case m.login != nil:
		body = m.viewLogin(bodyH)
	case m.setup != nil:
		body = m.viewSetup(bodyH)
	case m.screen == screenLogs && !m.unlocked():
		body = m.viewLocked(bodyH, "The journal can hold names and addresses of the machine's clients.")
	}
	if body == "" && m.help != nil {
		body = helpPanel(m.help.title, m.help.lines, m.help.top, m.w, bodyH)
	}
	switch {
	case body != "":
	case m.screen == screenEngine:
		body = m.viewEngine(bodyH)
	case m.screen == screenLogs:
		body = m.viewLogs(bodyH)
	case m.screen == screenHealth:
		if m.stView {
			body = m.viewHealth(bodyH)
		} else {
			body = m.viewHistory(bodyH)
		}
	case m.screen == screenSettings:
		body = m.viewSettings(bodyH)
	default:
		body = m.viewOverview(bodyH)
	}
	body = lipgloss.NewStyle().Width(m.w).Height(bodyH).MaxHeight(bodyH).Render(body)
	if box := m.readyBox(); box != "" && m.login == nil && m.setup == nil {
		x := max(0, (m.w-lipgloss.Width(box))/2)
		y := max(0, (bodyH-lipgloss.Height(box))/2)
		body = lipgloss.NewCompositor(lipgloss.NewLayer(body), lipgloss.NewLayer(box).X(x).Y(y).Z(1)).Render()
	}
	return lipgloss.JoinVertical(lipgloss.Left, top, body, foot)
}

// readyBox: for 20 seconds after Halogen first answers, a box says so and where apps reach it.
// It replaces a wall(1) broadcast, which printed over this console. Any key closes it.
func (m *model) readyBox() string {
	if m.readyUntil.IsZero() || !m.now().Before(m.readyUntil) {
		return ""
	}
	lines := []string{sGood.Render("● ") + "Halogen answers requests now."}
	if m.endpoint != "" {
		lines = append(lines, "Apps reach it at "+m.endpoint+", port 8731.")
	}
	lines = append(lines, sDim.Render("Any key closes this."))
	w := 44
	for _, l := range lines {
		w = max(w, lipgloss.Width(l)+4)
	}
	return panel("Halogen is ready", strings.Join(lines, "\n"), min(m.w-4, w), 0)
}

func fmtDur(d time.Duration) string {
	d = d.Round(time.Minute)
	days := int(d.Hours()) / 24
	h := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	if days > 0 {
		return fmt.Sprintf("%dd %dh", days, h)
	}
	return fmt.Sprintf("%dh %02dm", h, mins)
}

func gib(b uint64) string { return fmt.Sprintf("%.1f GiB", float64(b)/(1<<30)) }

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "–"
	}
	return s
}
