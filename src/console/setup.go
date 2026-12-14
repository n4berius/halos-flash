package main

// First-boot setup on the machine's display (the owner's end state: the installer asks one
// question; everything else is set here). While no admin account exists, the kiosk shows these
// screens instead of the dashboard:
//
//   1. the admin account (halosd's first-admin, the one change it takes with no sign-in),
//      after which the new admin counts as signed in on the display;
//   2. the disk's recovery passphrase, only when the one-question installer left a disk that
//      only the TPM unlocks (disk-passphrase, diskpass.go); before the boot menu password, so
//      halos recovery password's own check refuses the same secret for both;
//   3. the boot menu password, which guards the recovery boot (boot-password): on an encrypted
//      disk only, recommended but skippable;
//   4. host name, 5. time zone, 6. network (the Settings screen's actions);
//   7. the model Halogen serves (flash-later: sudo halos flash use --later), chosen before the
//      first download starts, so that download fetches it;
//   8. what is left for later; Enter there ends setup (setup-done removes the marker).
//
// Every step after the first can be skipped (Esc), except the disk's passphrase. Setup cut short
// after the admin step resumes at step 2 on the next start, after a sign-in. Values are checked
// here and again by halosd.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

const (
	stepAdmin = iota
	stepDisk
	stepBoot
	stepHost
	stepZone
	stepNet
	stepModel
	stepDone
)

// setupModelChoices: the model step's list, Peonist's checkpoint of each family. The others
// halOS lists are in the console's Settings once setup is done.
var setupModelChoices = []struct{ arg, title, about string }{
	{"auto", "Chosen by memory (recommended)", "Qwen3.8 Flash-Next when the OS sees 100 GiB or more, else Qwen3.8-27B."},
	{"flash-next", "Qwen3.8 Flash-Next", "Peonist's Flash model: the strongest answers, the largest download (about 118 GB)."},
	{"35b-a3b", "Qwen4-35B-A3B", "Peonist's Qwen4 model: about 17 GiB, fast, 8 requests at once."},
	{"27b", "Qwen3.8-27B", "Peonist's 27B model: about 13 GiB, for less memory."},
}

// setupModels: the arguments flash-later takes (halosd checks them).
var setupModels = func() []string {
	var a []string
	for _, c := range setupModelChoices {
		a = append(a, c.arg)
	}
	return a
}()

type setupField struct {
	label string
	v     []rune
	hide  bool
}

type setupFlow struct {
	step   int
	fields []setupField
	field  int
	start  []string // the values a step began with: unchanged ones aren't sent
	err    string
	busy   bool
	done   []string // what each step did, for the last screen
	netNow string   // the network as it is now (hostNetwork), shown on its step
	begin  setupMsg // the values steps 3 to 5 begin with
	sent   string   // the value a step sent, for the last screen
	pick   int      // the model step's choice (setupModelChoices)
}

// setupMsg: whether setup is needed (no admin), and the values the later steps start with.
type setupMsg struct {
	need            bool
	resume          bool // an admin exists: setup was cut short, and goes on from step 2
	disk            bool // the disk needs its recovery passphrase
	encrypted       bool // the disk is encrypted: the boot menu password is offered
	host, zone, net string
	netNow          string
}

// checkSetup runs once when the kiosk starts.
func (m *model) checkSetup() tea.Cmd {
	if !m.kiosk {
		return nil
	}
	ctx, c, host := m.ctx, m.cfg, m.host
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		need, resume := setupStage(ctx, c)
		if !need && !resume {
			return setupMsg{}
		}
		// The network step starts with what it is now when that reads plainly, else empty
		// (Enter then keeps it as it is).
		disk := diskPassState(ctx, c)
		msg := setupMsg{need: true, resume: resume, host: host, zone: zoneNow(c), disk: disk == "needed", encrypted: disk != "none"}
		msg.netNow = hostNetwork(ctx, c)
		f := strings.Fields(msg.netNow)
		switch {
		case len(f) >= 1 && f[0] == "dhcp":
			msg.net = "dhcp"
		case len(f) == 6 && f[0] == "static" && f[2] == "on" && f[4] == "via" && !strings.Contains(f[1], ","):
			msg.net = "static " + f[1] + " " + f[5]
		}
		return msg
	}
}

// zoneNow: the time zone /etc/localtime names (a link into zoneinfo), else UTC.
func zoneNow(c Config) string {
	t, err := os.Readlink(filepath.Join(c.Etc, "localtime"))
	if err != nil {
		return "UTC"
	}
	if _, z, ok := strings.Cut(t, "zoneinfo/"); ok && validTimeZone(z) {
		return z
	}
	return "UTC"
}

func (m *model) setupBegin(msg setupMsg) {
	if !msg.need || !m.kiosk {
		return
	}
	m.setup = &setupFlow{netNow: msg.netNow, begin: msg}
	if msg.resume {
		m.setup.done = append(m.setup.done, "Admin account: made earlier (setup went on after a restart)")
		m.setupStep(stepDisk)
		return
	}
	m.setupStep(stepAdmin)
}

// setupStep shows a step's fields.
func (m *model) setupStep(step int) {
	s := m.setup
	if step == stepDisk && !s.begin.disk {
		step = stepBoot
	}
	if step == stepBoot && !s.begin.encrypted { // a plain disk: nothing for the password to guard
		step = stepHost
	}
	s.step, s.field, s.err, s.busy = step, 0, "", false
	for i := range s.fields {
		wipe(s.fields[i].v)
	}
	s.fields, s.start = nil, nil
	f := func(label, v string, hide bool) {
		s.fields = append(s.fields, setupField{label: label, v: []rune(v), hide: hide})
		s.start = append(s.start, v)
	}
	switch step {
	case stepAdmin:
		f("Name      ", "", false)
		f("Password  ", "", true)
		f("Again     ", "", true)
	case stepBoot:
		f("Password  ", "", true)
		f("Again     ", "", true)
	case stepDisk:
		f("Passphrase", "", true)
		f("Again     ", "", true)
	case stepHost:
		f("Host name ", s.begin.host, false)
	case stepZone:
		f("Time zone ", s.begin.zone, false)
	case stepNet:
		f("Network   ", s.begin.net, false)
	case stepModel:
		s.pick = 0
	}
}

// wipe zeroes a field's runes. Only a courtesy: the strings made from them for the request,
// and older arrays append left behind, stay until the garbage collector reuses them.
func wipe(r []rune) {
	for i := range r {
		r[i] = 0
	}
}

func (m *model) setupKey(k string) tea.Cmd {
	s := m.setup
	if s.busy {
		return nil
	}
	if s.step == stepDone {
		if k == "enter" {
			s.err = ""
			cmd := m.apply("setup", Request{Action: "setup-done"}) // nil: the sign-in box opened
			s.busy = cmd != nil
			return cmd
		}
		return nil
	}
	if s.step == stepModel {
		return m.setupModelKey(k)
	}
	in := &s.fields[s.field].v
	switch k {
	case "esc":
		if s.step == stepAdmin {
			s.err = "The admin account can't be skipped: without it nobody can change this machine."
			return nil
		}
		if s.step == stepDisk {
			s.err = "The recovery passphrase can't be skipped: without it the disk's data is lost when the TPM can't unlock it."
			return nil
		}
		if s.step == stepBoot {
			s.done = append(s.done, "Boot menu password: skipped (recommended later: sudo halos recovery password)")
			m.setupStep(s.step + 1)
			return nil
		}
		s.done = append(s.done, setupTitle(s.step)+": skipped")
		m.setupStep(s.step + 1)
	case "tab", "down":
		s.field = (s.field + 1) % len(s.fields)
	case "shift+tab", "up":
		s.field = (s.field + len(s.fields) - 1) % len(s.fields)
	case "enter":
		if s.field < len(s.fields)-1 {
			s.field++
			return nil
		}
		return m.setupSubmit()
	case "backspace":
		if len(*in) > 0 {
			(*in)[len(*in)-1] = 0
			*in = (*in)[:len(*in)-1]
		}
	case "ctrl+u":
		wipe(*in)
		*in = nil
	case "space":
		if s.fields[s.field].hide || s.step == stepNet {
			*in = append(*in, ' ')
		}
	default:
		if utf8.RuneCountInString(k) == 1 && clean(k) == k && len(*in) < 256 {
			*in = append(*in, []rune(k)...)
			s.err = ""
		}
	}
	return nil
}

// setupModelKey: the model step is a list, not a field.
func (m *model) setupModelKey(k string) tea.Cmd {
	s := m.setup
	n := len(setupModelChoices)
	switch k {
	case "esc":
		s.done = append(s.done, setupTitle(s.step)+": skipped (chosen by memory)")
		m.setupStep(s.step + 1)
	case "down", "tab", "j":
		s.pick = (s.pick + 1) % n
		s.err = ""
	case "up", "shift+tab", "k":
		s.pick = (s.pick + n - 1) % n
		s.err = ""
	case "enter":
		c := setupModelChoices[s.pick]
		if c.arg == "auto" { // what a new install does anyway: nothing to send
			s.done = append(s.done, setupTitle(s.step)+": "+c.title)
			m.setupStep(s.step + 1)
			return nil
		}
		s.err, s.sent = "", c.title
		cmd := m.apply("setup", Request{Action: "flash-later", Args: []string{c.arg}})
		s.busy = cmd != nil
		if cmd == nil && m.login == nil {
			s.err = m.notice
		}
		return cmd
	}
	return nil
}

// zoneRoot is where time zones are looked up to fix a typed one's case (a test may change it).
var zoneRoot = "/usr/share/zoneinfo"

// setupSubmit checks the step's values and sends its request.
func (m *model) setupSubmit() tea.Cmd {
	s := m.setup
	v := func(i int) string { return strings.TrimSpace(string(s.fields[i].v)) }
	bad := func(why string) tea.Cmd { s.err = why; return nil }
	var req Request
	switch s.step {
	case stepAdmin:
		name, pw := strings.ToLower(v(0)), string(s.fields[1].v)
		if err := adminNameOK(name); err != nil {
			return bad("The name: " + err.Error() + ".")
		}
		if err := adminPasswordOK(name, pw); err != nil {
			return bad("The password: " + err.Error() + ".")
		}
		if pw != string(s.fields[2].v) {
			return bad("The two passwords differ.")
		}
		req = Request{Action: "first-admin", Args: []string{name, pw}}
	case stepBoot:
		pw := string(s.fields[0].v)
		if err := validBootPassword(pw); err != nil {
			return bad("The boot menu password: " + err.Error() + ".")
		}
		if pw != string(s.fields[1].v) {
			return bad("The two passwords differ.")
		}
		req = Request{Action: "boot-password", Args: []string{pw}}
	case stepDisk:
		pw := string(s.fields[0].v)
		if err := validDiskPassphrase(pw); err != nil {
			return bad("The passphrase: " + err.Error() + ".")
		}
		if pw != string(s.fields[1].v) {
			return bad("The two passphrases differ.")
		}
		req = Request{Action: "disk-passphrase", Args: []string{pw}}
	case stepHost, stepZone, stepNet:
		val := v(0)
		switch s.step {
		case stepHost:
			val = strings.ToLower(val)
		case stepZone:
			val = zoneCase(zoneRoot, val)
		}
		if val == s.start[0] {
			s.done = append(s.done, setupTitle(s.step)+": kept ("+cut(or(val, "as it is"), 50)+")")
			m.setupStep(s.step + 1)
			return nil
		}
		var ok bool
		switch s.step {
		case stepHost:
			if !validHostName(val) {
				return bad("The host name: a-z, 0-9 and dashes, dots between parts, 63 characters at most, not digits only, not localhost.")
			}
			req, ok = Setting{Name: "Host name"}.request(val)
		case stepZone:
			if !validTimeZone(val) {
				return bad("Type a time zone such as Europe/Berlin, America/New_York or UTC.")
			}
			req, ok = Setting{Name: "Time zone"}.request(val)
		case stepNet:
			req, ok = Setting{Name: "Network (IPv4)"}.request(strings.Join(strings.Fields(val), " "))
			if ok && req.Action == "network-static" {
				words := req.Args[:2]
				if req.Args[2] != "-" {
					words = req.Args
				}
				if _, err := parseStatic(words); err != nil {
					return bad(err.Error())
				}
			}
		}
		if !ok {
			return bad("Type dhcp, or static <address>/<prefix> <gateway> [<dns>,...].")
		}
		s.sent = strings.Join(strings.Fields(val), " ")
	}
	s.err = ""
	if s.step == stepAdmin {
		s.busy = true
		return m.send("first-admin", req)
	}
	cmd := m.apply("setup", req) // nil when it opened the sign-in box (the admin's sign-in ended)
	s.busy = cmd != nil
	if cmd == nil && m.login == nil {
		s.err = m.notice // still applying the last one
	}
	return cmd
}

// send is apply without the sign-in: only first-admin uses it (halosd refuses it once an admin
// exists).
func (m *model) send(name string, req Request) tea.Cmd {
	m.applying = describe(req)
	ctx, sock := m.ctx, m.cfg.Socket
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		r, err := call(ctx, sock, req)
		return applyMsg{name, req, r, err}
	}
}

// setupApplied moves on after a step's request, or shows why it failed. True when the answer
// was setup's.
func (m *model) setupApplied(msg applyMsg) bool {
	s := m.setup
	if s == nil || msg.name != "setup" && msg.name != "first-admin" {
		return false
	}
	m.applying = ""
	if !stepSends(s.step, msg.req.Action) {
		return true // an answer for a step no longer showing: it was skipped meanwhile
	}
	s.busy = false
	if msg.err != nil || !msg.r.OK {
		why := msg.r.Error
		if msg.err != nil {
			why = clean(msg.err.Error())
		}
		if why == "" {
			why = lastLine(msg.r.Output)
		}
		s.err = "Not done: " + cut(or(why, "it ended with an error"), 300)
		if s.step == stepAdmin && strings.Contains(why, "an admin exists already") || strings.Contains(why, "isn't open on this machine") {
			// Made another way meanwhile: the display asks for a sign-in as always.
			m.setup, m.notice = nil, "Setup is closed: "+cut(why, 200)
			m.openLogin(nil, "")
		}
		return true
	}
	switch s.step {
	case stepAdmin:
		name := msg.req.Args[0]
		m.signedIn, m.signedAt, m.lastKey, m.fails = name, m.now(), m.now(), 0
		m.saveFails()
		s.done = append(s.done, "Admin account: "+name+" (signed in on this display now)")
	case stepBoot:
		s.done = append(s.done, "Boot menu password: set (user name root at the boot menu)")
	case stepDone:
		m.setup = nil
		m.notice = "Setup is done. L signs in or out; the Settings screen (5) changes the rest."
		return true
	case stepDisk:
		d := "Disk recovery passphrase: set"
		if strings.Contains(msg.r.Output, "Secure Boot is off") {
			d += " (Secure Boot is off: the TPM's key isn't bound to it yet)"
		} else if strings.Contains(msg.r.Output, "couldn't be bound") {
			d += " (the TPM's key couldn't be bound to Secure Boot: sudo halogen-enroll-tpm)"
		}
		s.done = append(s.done, d)
	default:
		s.done = append(s.done, setupTitle(s.step)+": "+cut(s.sent, 60))
	}
	m.setupStep(s.step + 1)
	return true
}

// stepSends: the actions a step sends.
func stepSends(step int, action string) bool {
	switch step {
	case stepAdmin:
		return action == "first-admin"
	case stepBoot:
		return action == "boot-password"
	case stepDisk:
		return action == "disk-passphrase"
	case stepHost:
		return action == "hostname"
	case stepZone:
		return action == "timezone"
	case stepNet:
		return action == "network-dhcp" || action == "network-static"
	case stepModel:
		return action == "flash-later"
	case stepDone:
		return action == "setup-done"
	}
	return false
}

func lastLine(s string) string {
	ls := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(ls[len(ls)-1])
}

func setupTitle(step int) string {
	return [...]string{"Admin account", "Disk recovery passphrase", "Boot menu password", "Host name", "Time zone", "Network (IPv4)", "Model", "Done"}[step]
}

func (m *model) viewSetup(h int) string {
	s := m.setup
	w := min(72, m.w-4)
	var b []string
	add := func(t string) { b = append(b, wrapStyled(lipgloss.NewStyle(), t, w)...) }
	switch s.step {
	case stepAdmin:
		add("Welcome to halOS. No admin account exists yet, so make one now. The admin signs in on this display to change the machine, and over SSH while SSH is on.")
		add("The name: 1 to 32 of a-z, 0-9, dash and underscore, starting with a letter or underscore; it is kept in lower case. The password: 8 to 256 characters, not the name.")
	case stepBoot:
		add("Recommended: the boot menu password guards the recovery boot, a root shell on this display. Without it, anyone at the keyboard can start one. At the boot menu the user name is root.")
		add("Use 8 to 64 letters, digits and US keyboard symbols, no spaces; not the admin's password. Keep it somewhere safe.")
	case stepDisk:
		add("The disk is encrypted, and this machine's TPM unlocks it at each boot. When it can't (after a BIOS update, or with a new motherboard), the disk asks for this passphrase instead. Without it, the disk's data would then be lost.")
		add("At least 8 letters, digits, spaces and US keyboard symbols (the disk asks before any other keyboard layout loads). Keep it somewhere safe, away from the machine.")
	case stepHost:
		add("The name other machines see. Letters a-z, digits and dashes; dots for a full name (halos.example.lan).")
	case stepZone:
		add("The time zone for the logs and the history, such as Europe/Berlin, America/New_York or UTC.")
	case stepNet:
		add("Now: " + or(s.netNow, "unknown") + ". Left empty, it stays as it is.")
		add("Type dhcp to get an address from the network, or static <address>/<prefix> <gateway> [<dns>,...], such as static 192.168.1.20/24 192.168.1.1 192.168.1.1.")
	case stepModel:
		add("The model Halogen serves. The first download starts when setup ends and fetches the one you choose. The Settings screen (5) changes it later, also to the other checkpoints halOS lists.")
		b = append(b, "")
		for i, c := range setupModelChoices {
			line := "  " + cut(c.title, w-2)
			if i == s.pick {
				line = sAccent.Render(glyph("▸ ", "> ") + cut(c.title, w-2))
			}
			b = append(b, line)
			b = append(b, "    "+sDim.Render(cut(c.about, w-4)))
		}
		b = append(b, "")
		switch {
		case m.pending != nil:
			b = append(b, sWarn.Render(cut("Signed in as "+m.signedIn+". Enter or y applies this step, any other key doesn't.", w)))
		case s.busy:
			b = append(b, sWarn.Render("Applying…"))
		case s.err != "":
			b = append(b, wrapStyled(sBad, s.err, w)...)
		}
		b = append(b, "", sDim.Render(cut("Up and down choose, Enter goes on, Esc skips this step.", w)))
		return lipgloss.Place(m.w, h, lipgloss.Center, lipgloss.Center, panel(m.setupTitleLine(), strings.Join(b, "\n"), w+4, 0))
	case stepDone:
		add("Setup is done:")
		for _, d := range s.done {
			b = append(b, "  "+sDim.Render("•")+" "+cut(d, w-4))
		}
		b = append(b, "")
		add("Enter ends setup and the model download starts; Overview says when it runs.")
		b = append(b, "")
		// Owner's choice (December 2026): the laptop client first, SSH while it is still on.
		host, admin := or(m.endpoint, or(m.host, "<this machine>")), or(m.signedIn, "<admin>")
		add("From your own computer:")
		add("  The halos client: Settings (5) on this display, Remote access, Invite a device gives a code; then on your computer run halos remote enroll " + host + " and type it.")
		add("  SSH, while it is on: ssh " + admin + "@" + host)
		b = append(b, "")
		add("Later, as an admin: the Hugging Face token, HTTPS and other ways to unlock the disk (sudo halos setup).")
		if s.err != "" {
			b = append(b, "")
			b = append(b, wrapStyled(sBad, s.err, w)...)
		}
		b = append(b, "", sDim.Render(cut("Enter: end setup and open the console.", w)))
		return lipgloss.Place(m.w, h, lipgloss.Center, lipgloss.Center, panel("Setup", strings.Join(b, "\n"), w+4, 0))
	}
	b = append(b, "")
	for i, f := range s.fields {
		val := string(f.v)
		if f.hide {
			val = strings.Repeat("•", len(f.v))
		}
		if r := []rune(val); len(r) > w-16 {
			val = "…" + string(r[len(r)-(w-17):])
		}
		line := sDim.Render(f.label) + val
		if i == s.field {
			line = sAccent.Render(glyph("▸ ", "> ")) + line + sAccent.Render("█")
		} else {
			line = "  " + line
		}
		b = append(b, line)
	}
	b = append(b, "")
	switch {
	case m.pending != nil:
		b = append(b, sWarn.Render(cut("Signed in as "+m.signedIn+". Enter or y applies this step, any other key doesn't.", w)))
	case s.busy:
		b = append(b, sWarn.Render("Applying…"))
	case s.err != "":
		b = append(b, wrapStyled(sBad, s.err, w)...)
	}
	keys := "Enter goes on, Tab changes field, Esc skips this step."
	if len(s.fields) == 1 {
		keys = "Enter goes on, Esc skips this step."
	}
	if s.step == stepAdmin || s.step == stepDisk {
		keys = "Enter goes on, Tab changes field."
	}
	b = append(b, "", sDim.Render(cut(keys, w)))
	return lipgloss.Place(m.w, h, lipgloss.Center, lipgloss.Center, panel(m.setupTitleLine(), strings.Join(b, "\n"), w+4, 0))
}

// setupTitleLine: "Setup n of total: step", counting only the steps this machine shows.
func (m *model) setupTitleLine() string {
	s := m.setup
	n, total := s.step+1, stepDone
	for _, gone := range []struct {
		step int
		off  bool
	}{{stepDisk, !s.begin.disk}, {stepBoot, !s.begin.encrypted}} {
		if gone.off {
			total--
			if s.step > gone.step {
				n--
			}
		}
	}
	return fmt.Sprintf("Setup %d of %d: %s", n, total, setupTitle(s.step))
}
