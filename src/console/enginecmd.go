package main

// The engine commands (status, start, restart, stop, logs, fetch-logs, doctor, config, options,
// selftest, api-key, hf-token), ported from the old bash tool. Halogen's files under /srv are
// read and written only as halogen, and its scripts run under halogen's own manager with no
// input and cleaned output.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const engineUsage = `usage: sudo halos <command>   (the Halogen server and its models)
  status [--json]             Halogen's services, the Flash checkpoint served, the model id
  start | restart | stop      start, restart or stop Halogen
  logs [<lines>]              Halogen's log (follows on a terminal)
  fetch-logs [<lines>]        the model download's log
  doctor                      check the settings and the machine before a start
  config                      the settings Halogen receives
  options [--new]             every option this release offers, set, commented or new
  selftest [--json]           the hardware checklist (changes nothing)
  api-key [status | on | off [--yes]]
                              bare: print the API key apps send; on/off: whether Halogen asks for it
  hf-token [--remove]         save (or remove) a Hugging Face read token for downloads
`

// engineCommands are the commands engineMain takes (main.go hands them over).
var engineCommands = map[string]bool{"status": true, "start": true, "restart": true, "stop": true,
	"logs": true, "fetch-logs": true, "doctor": true, "config": true, "options": true,
	"selftest": true, "api-key": true, "hf-token": true}

const (
	officialFlash = "qwen38-flash-next-v2.hgn"
	// officialName is the official files' folder under /srv/models/flash, not your checkpoint.
	officialName = "qwen3.8-flash-next"
	officialDir  = "flash/" + officialName
	flashMinGiB  = 100
	defaultID    = "halogen-qwen3.8-flash-next"
	// officialShown is how lists show the official checkpoint (owner, 2026-12-13): its Hugging Face
	// repository's name, not "official". Both names choose it; the choice file still says official.
	officialShown = "halogen-qwen3.8-flash-next"
	officialRepo  = "peonist-ai/" + officialShown
)

// engineEnv is where the engine commands look; test hooks as halos's, ignored under sudo.
type engineEnv struct {
	configs, models, state, meminfo, keyOff, searchDrop string
	allowed, locked, template, selftest                 string
	compact                                             string
}

func engineHooks(hook func(string, string) string) engineEnv {
	return engineEnv{
		configs:    hook("HALOGEN_CONFIGS_DIR", "/srv/configs"),
		models:     hook("HALOGEN_MODELS_DIR", "/srv/models"),
		state:      hook("HALOGEN_STATE_DIR", "/var/lib/halogen"),
		meminfo:    hook("HALOGEN_MEMINFO", "/proc/meminfo"),
		keyOff:     hook("HALOS_API_KEY_OFF_FILE", "/etc/halos/api-key-off"),
		searchDrop: hook("HALOGEN_SEARCH_DROPIN", webSearchDrop),
		allowed:    hook("HALOGEN_ALLOWED_FILE", "/usr/share/halogen/options.allowed"),
		locked:     hook("HALOGEN_LOCKED_FILE", "/usr/share/halogen/locked.env"),
		template:   hook("HALOGEN_ENV_TEMPLATE", "/usr/share/halogen/halogen.env.default"),
		selftest:   "/usr/libexec/halogen/selftest", // never a hook: root runs it
		compact:    hook("HALOS_COMPACT_FILE", "/proc/sys/vm/compact_memory"),
	}
}

func engineMain(e osEnv, args []string, stdin io.Reader, stdout, stderr io.Writer) (code int) {
	r := &osRun{osEnv: e}
	r.in, r.inFile, r.out, r.err = bufio.NewReader(oneByte{stdin}), stdin, stdout, stderr
	defer func() {
		if p := recover(); p != nil {
			x, ok := p.(osExit)
			if !ok {
				panic(p)
			}
			code = x.code
		}
	}()
	cmd, words := args[0], args[1:]
	for _, w := range words {
		if w == "-h" || w == "--help" {
			fmt.Fprint(stdout, engineUsage+featureUsage+settingsUsage+flashUsage+previewUsage+modelUsage+pullsUsage)
			return 0
		}
	}
	if r.uid != 0 {
		r.die("Run it with sudo: sudo halos %s", strings.Join(args, " "))
	}
	switch cmd {
	case "status":
		r.statusCmd(words)
	case "start", "restart":
		r.noWords(cmd, words)
		r.gpuLock("")
		r.startHalogen(cmd)
	case "stop":
		r.noWords(cmd, words)
		r.exitWith(r.wait(r.unit("stop", "halogen.service")))
	case "logs", "fetch-logs":
		r.logsCmd(cmd, words)
	case "doctor":
		r.noWords(cmd, words)
		r.doctorCmd()
	case "config":
		r.noWords(cmd, words)
		r.configCmd()
	case "options":
		r.optionsCmd(words)
	case "selftest":
		r.selftestCmd(words)
	case "api-key":
		r.apiKeyCmd(words)
	case "hf-token":
		r.hfTokenCmd(words)
	case "records":
		r.recordsCmd(words)
	case "cache":
		r.cacheCmd(words)
	case "web-search":
		r.webSearchCmd(words)
	case "bench":
		r.benchCmd(words)
	case "settings":
		r.settingsCmd(words)
	case "flash":
		r.flashCmd(words)
	case "model":
		r.modelCmd(words)
	case "preview":
		r.previewCmd(words)
	case "pulls":
		r.pullsCmd(words)
	}
	return 0
}

func (r *osRun) noWords(cmd string, words []string) {
	if len(words) > 0 {
		fmt.Fprintf(r.err, "usage: halos %s\n", cmd)
		panic(osExit{2})
	}
}

// exitWith ends halos with a child's exit status (bash's set -e on a failing command).
func (r *osRun) exitWith(err error) {
	if err == nil {
		return
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ee.ExitCode() > 0 {
			panic(osExit{ee.ExitCode()})
		}
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			panic(osExit{128 + int(ws.Signal())}) // as bash reports a child killed by a signal
		}
	}
	fmt.Fprintln(r.err, "halos:", err)
	panic(osExit{1})
}

// --- running things as halogen ----------------------------------------------------------------

// asUserManager runs systemctl or systemd-run as halogen against halogen's own service manager:
// systemctl over its private socket, systemd-run (which needs the bus for --wait and --pipe) over
// halogen's user bus. Never through --machine=halogen@.host: that route opens a PAM login per
// call and failed under halosd on freyja ("Failed to start transient service unit: Connection
// reset by peer", "Transport endpoint is not connected"). Always in a session of its own, so no
// process of halogen's has root's terminal (wait passes Ctrl-C and the rest on), and with
// a clean environment: halogen can read the environ of its own processes.
func asUserManager(name string, args ...string) *exec.Cmd {
	uid := halogenUID()
	run := "/run/user/" + uid
	path := os.Getenv("PATH")
	if path == "" {
		path = "/usr/sbin:/usr/bin"
	}
	a := []string{"--reuid=" + uid, "--regid=" + uid, "--clear-groups", "env", "-i", "-C", "/",
		"PATH=" + path, "LANG=C.UTF-8", "XDG_RUNTIME_DIR=" + run, "DBUS_SESSION_BUS_ADDRESS=unix:path=" + run + "/bus",
		"setsid", "-w", name, "--user"}
	cmd := exec.Command("setpriv", append(a, args...)...)
	aloneCmds.Store(cmd, true)
	return cmd
}

// aloneCmds are the commands started in a session of their own: a Ctrl-C at the terminal no
// longer reaches them, so wait passes INT/TERM/HUP on itself.
var aloneCmds sync.Map

// lineCleaner writes what a command of halogen's prints, line by line through cleanText: its
// text comes partly from halogen's own service manager.
type lineCleaner struct {
	w   io.Writer
	buf []byte
}

func (l *lineCleaner) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p...)
	if i := bytes.LastIndexByte(l.buf, '\n'); i >= 0 {
		io.WriteString(l.w, cleanText(string(l.buf[:i+1])))
		l.buf = l.buf[i+1:]
	}
	if len(l.buf) > 4096 {
		io.WriteString(l.w, cleanText(string(l.buf)))
		l.buf = l.buf[:0]
	}
	return len(p), nil
}

func (l *lineCleaner) flush() {
	if len(l.buf) > 0 {
		io.WriteString(l.w, cleanText(string(l.buf))+"\n")
		l.buf = l.buf[:0]
	}
}

// unit is systemctl in halogen's service manager. Its output comes through a pipe, cleaned, so it
// never holds root's terminal; no input, so no password agent.
func (r *osRun) unit(args ...string) *exec.Cmd {
	cmd := asUserManager("systemctl", args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, &lineCleaner{w: r.out}, &lineCleaner{w: r.err}
	return cmd
}

// startHalogen runs reset-failed first: the unit's start limit is for crash loops, and your own
// restarts must not lock Halogen out.
// A restart stops Halogen first and compacts memory before it starts again (Halogen's FLAGS.md,
// HALOGEN_FRAG_WARN_BLOCKS: free memory is in small pieces for minutes after a large process
// ends, and the start then stalls compacting it; freyja warned of 259 free 2 MiB blocks).
func (r *osRun) startHalogen(verb string) {
	r.exitWith(r.halogenUp(verb))
}

// halogenUp is reset-failed, then for a restart a stop, the compaction and the restart (restart
// starts a stopped unit, so it stays the word the journal shows); for a start the compaction only
// while Halogen isn't running (compaction under a live engine pauses its GPU queues). A signal
// during the stop waits until the restart is queued, so a dropped SSH session never leaves
// Halogen stopped; it ends halos after that.
func (r *osRun) halogenUp(verb string) error {
	asUserManager("systemctl", "reset-failed", "halogen.service").Run()
	if verb != "restart" {
		if s := r.unitState("halogen.service"); s == "inactive" || s == "failed" {
			r.compactMemory()
		}
		return r.wait(r.unit(verb, "halogen.service"))
	}
	held := make(chan os.Signal, 4)
	signal.Notify(held, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	prev := r.trapping
	r.trapping = true
	r.wait(r.unit("stop", "halogen.service"))
	r.compactMemory()
	r.trapping = prev
	err := r.wait(r.unit("restart", "halogen.service"))
	signal.Stop(held)
	select {
	case s := <-held:
		if !r.trapping {
			panic(osExit{128 + int(s.(syscall.Signal))})
		}
	default:
	}
	return err
}

// compactMemory asks the kernel to compact free memory; quietly does nothing where it may not.
func (r *osRun) compactMemory() {
	if r.eng.compact == "" {
		return
	}
	if f, err := os.OpenFile(r.eng.compact, os.O_WRONLY|os.O_TRUNC, 0); err == nil {
		f.WriteString("1")
		f.Close()
	}
}

// ownerCmd is a plain program run as halogen, from / (runuser keeps root's working folder, which
// halogen may not enter: podman and find then fail with "cannot chdir"). With a limit, under
// timeout (-k 1). Every "as halogen" in the commands goes through it.
func ownerCmd(limit string, args ...string) *exec.Cmd {
	argv := append([]string{"-u", "halogen", "--", "env", "-C", "/"}, args...)
	if limit == "" {
		return exec.Command("runuser", argv...)
	}
	return exec.Command("timeout", append([]string{"-k", "1", limit, "runuser"}, argv...)...)
}

// asOwner runs a plain program as halogen; stderr is dropped.
func (r *osRun) asOwner(stdin io.Reader, args ...string) ([]byte, error) {
	cmd := ownerCmd("", args...)
	cmd.Stdin = stdin
	out, err := cmd.Output()
	r.checkSig()
	return out, err
}

// readAsOwner reads one of halogen's files as halogen, at most limit bytes and 5 seconds, so a
// planted link to /dev/zero or a FIFO can't fill root's memory or hang it.
func (r *osRun) readAsOwner(file string, limit int) (string, bool) {
	out, err := r.asOwner(nil, "timeout", "-k", "1", "5", "head", "-c", strconv.Itoa(limit), "--", file)
	return string(out), err == nil
}

// cleanText drops control characters but tab and line breaks; a carriage return becomes a line
// break.
func cleanText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for len(s) > 0 {
		c, n := utf8.DecodeRuneInString(s)
		s = s[n:]
		switch {
		case c == utf8.RuneError && n <= 1:
		case c == '\r':
			b.WriteByte('\n')
		case c == '\t' || c == '\n' || c == ' ':
			b.WriteRune(c)
		case unicode.IsGraphic(c) && !unicode.Is(unicode.Cf, c):
			b.WriteRune(c)
		}
	}
	return b.String()
}

// printable keeps printable characters only (tr -cd '[:print:]'), on one line.
func printable(s string) string {
	return strings.Map(func(c rune) rune {
		if c == '\t' || c == '\n' || c == '\r' {
			return -1
		}
		if c == ' ' || (unicode.IsGraphic(c) && !unicode.Is(unicode.Cf, c)) {
			return c
		}
		return -1
	}, s)
}

// halogenRun runs one of halOS's scripts as halogen, under its user manager, with no terminal:
// input /dev/null, output cleaned line by line to w. Otherwise it could write escape codes to
// root's terminal or push keystrokes into root's shell.
func (r *osRun) halogenRun(w io.Writer, extra ...string) error {
	cmd := asUserManager("systemd-run", append([]string{"--pipe", "--wait", "--quiet"}, extra...)...)
	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		pw.Close()
		pr.Close()
		return err
	}
	pw.Close()
	// Read the output beside the wait, so signals are handled while the script still writes.
	done := make(chan struct{})
	go func() {
		defer close(done)
		br := bufio.NewReader(pr)
		for {
			line, rerr := br.ReadString('\n')
			if line != "" {
				io.WriteString(w, cleanText(line))
			}
			if rerr != nil {
				return
			}
		}
	}()
	err = r.wait(cmd)
	<-done
	pr.Close()
	return err
}

// halogenOut is halogenRun into a string.
func (r *osRun) halogenOut(extra ...string) (string, error) {
	var b bytes.Buffer
	err := r.halogenRun(&b, extra...)
	return b.String(), err
}

// takeLock takes one of root's locks in the lock folder (gpu, https, network), held until halos
// ends; false when another command holds it.
func (r *osRun) takeLock(name string) bool {
	r.lockFolder()
	f, err := os.OpenFile(r.lockDir+"/"+name+".lock", os.O_WRONLY|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		r.die("can't open the lock %s/%s.lock: %v", r.lockDir, name, err)
	}
	if unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		f.Close()
		return false
	}
	r.locks = append(r.locks, f)
	return true
}

// gpuLock is root's lock for work that stops or restarts Halogen, held until halos ends.
func (r *osRun) gpuLock(extra string) {
	if !r.takeLock("gpu") {
		fmt.Fprintf(r.err, "Another command is using the GPU or restarting Halogen (a flash check, or a flash use about to restart it).%s Wait for it to end, then try again.\n", extra)
		panic(osExit{75})
	}
}

// lockFolder makes root's lock folder, or checks it is a real folder of root's, mode 0700.
func (r *osRun) lockFolder() {
	if err := os.MkdirAll(r.lockDir, 0o700); err != nil {
		r.die("can't make %s: %v", r.lockDir, err)
	}
	fi, err := os.Lstat(r.lockDir)
	if err != nil || !fi.IsDir() {
		r.die("%s isn't a folder", r.lockDir)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != os.Geteuid() {
		r.die("%s isn't a folder of root's", r.lockDir)
	}
	if err := os.Chmod(r.lockDir, 0o700); err != nil {
		r.die("can't set %s to 0700: %v", r.lockDir, err)
	}
}

// --- what is served -----------------------------------------------------------------------------

var safeName = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// flashRaw is what flash use saved: official, auto (also when nothing is saved) or a checkpoint.
func (r *osRun) flashRaw() string {
	out, _ := r.readAsOwner(r.eng.configs+"/flash-checkpoint", 4096)
	line, _, _ := strings.Cut(out, "\n")
	c := safeName.ReplaceAllString(line, "")
	if c == "" {
		return "auto"
	}
	return c
}

// memGiB is MemTotal in whole GiB, 0 when unknown.
func (r *osRun) memGiB() int {
	b, err := os.ReadFile(r.eng.meminfo)
	if err != nil {
		return 0
	}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) >= 2 && f[0] == "MemTotal:" {
			n, _ := strconv.ParseInt(f[1], 10, 64)
			return int(n / 1048576)
		}
	}
	return 0
}

// flashAuto is auto as render-config decides it: Qwen3.8-27B under 100 GiB once downloaded,
// else official.
func (r *osRun) flashAuto() string {
	m := r.memGiB()
	if m > 0 && m < flashMinGiB {
		if _, err := r.asOwner(nil, "test", "-f", r.eng.models+"/flash/qwen3.8-27b/halos.info"); err == nil {
			return "qwen3.8-27b"
		}
	}
	return "official"
}

func (r *osRun) chosenFlash() string {
	if c := r.flashRaw(); c != "auto" {
		return c
	}
	return r.flashAuto()
}

func lastIn(out, key string) string {
	v := ""
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, key+"=") {
			v = strings.TrimPrefix(l, key+"=")
		}
	}
	return v
}

// servedFlash is the checkpoint Halogen serves as render-config decides it (official or yours),
// and why it fell back to the official one if it did.
func (r *osRun) servedFlash() (name, why string) {
	out, _ := r.halogenOut("/usr/libexec/halogen/render-config", "--show")
	ck := lastIn(out, "HALOGEN_CHECKPOINT")
	switch {
	case lastIn(out, "HALOGEN_SERVE_MODEL") == "flint" || strings.HasPrefix(ck, "/models/preview/"):
		// halos preview: no Flash checkpoint serves until preview off.
		return "preview", "a preview model serves instead (sudo halos preview; back to the Flash models: sudo halos preview off)"
	case ck == "/models/"+officialDir+"/"+officialFlash || ck == "":
		name = "official"
	case strings.HasPrefix(ck, "/models/flash/") && strings.Contains(strings.TrimPrefix(ck, "/models/flash/"), "/"):
		name, _, _ = strings.Cut(strings.TrimPrefix(ck, "/models/flash/"), "/")
	default:
		name = "unknown"
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "halogen-config: ") && strings.Contains(l, "official one") {
			why = printable(strings.TrimPrefix(l, "halogen-config: "))
		}
	}
	if why == "" {
		why = "see sudo halos config and sudo halos logs"
	}
	return name, why
}

// unitState is a unit's state in halogen's service manager, one word.
func (r *osRun) unitState(u string) string {
	out, _ := asUserManager("systemctl", "is-active", u).Output()
	l, _, _ := strings.Cut(string(out), "\n")
	s := keepOnly(l, lowerLetters+"-")
	if s == "" {
		return "unknown"
	}
	return s
}

func (r *osRun) flashInfo(name, key string) string {
	out, _ := r.readAsOwner(r.eng.models+"/flash/"+name+"/halos.info", 1<<20)
	return printable(lastIn(out, key))
}

// modelIDNow is the model id Halogen answers to, as render-config gives it.
func (r *osRun) modelIDNow() string {
	out, _ := r.halogenOut("/usr/libexec/halogen/render-config", "--show")
	if id := printable(lastIn(out, "HALOGEN_MODEL_ID")); id != "" {
		return id
	}
	return defaultID
}

// halogenEnv reads halogen.env as halogen, once a run, at most 1 MiB.
func (r *osRun) halogenEnv() (string, bool) {
	if r.env == nil {
		v, ok := r.readAsOwner(r.eng.configs+"/halogen.env", 1<<20)
		r.env = &envRead{v, ok}
	}
	return r.env.text, r.env.ok
}

type envRead struct {
	text string
	ok   bool
}

var (
	setLineRe  = regexp.MustCompile(`^[ \t\v\f\r]*(HALOGEN_[A-Z0-9_]+)=`)
	anyLineRe  = regexp.MustCompile(`^#?[ \t\v\f\r]*(HALOGEN_[A-Z0-9_]+)=`)
	modelIDSet = regexp.MustCompile(`^[ \t\v\f\r]*HALOGEN_MODEL_ID=.`)
)

func (r *osRun) modelIDSet() bool {
	env, _ := r.halogenEnv()
	for _, l := range strings.Split(env, "\n") {
		if modelIDSet.MatchString(l) {
			return true
		}
	}
	return false
}

// duplicateNames are the allowed settings halogen.env sets on more than one line, sorted.
func (r *osRun) duplicateNames() []string {
	env, _ := r.halogenEnv()
	count := map[string]int{}
	for _, l := range strings.Split(env, "\n") {
		if m := setLineRe.FindStringSubmatch(l); m != nil {
			count[m[1]]++
		}
	}
	allowed := map[string]bool{}
	if b, err := os.ReadFile(r.eng.allowed); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			allowed[l] = true
		}
	}
	var d []string
	for k, n := range count {
		if n > 1 && allowed[k] {
			d = append(d, k)
		}
	}
	sort.Strings(d)
	return d
}

// duplicateSettings prints a note on settings set twice, or nothing.
func (r *osRun) duplicateSettings() {
	if d := r.duplicateNames(); len(d) > 0 {
		fmt.Fprintf(r.out, "\nSet more than once in halogen.env (only the last line counts): %s\nDelete the older lines (sudo nano %s/halogen.env), then: sudo halos restart\n",
			strings.Join(d, " "), r.eng.configs)
	}
}

func (r *osRun) keyIsOff() bool {
	fi, err := os.Stat(r.eng.keyOff)
	return err == nil && fi.Mode().IsRegular()
}

// --- the commands -------------------------------------------------------------------------------

func (r *osRun) statusCmd(words []string) {
	switch {
	case len(words) == 0:
	case len(words) == 1 && words[0] == "--json":
		r.statusJSON()
		return
	default:
		fmt.Fprintln(r.err, "usage: halos status [--json]")
		panic(osExit{2})
	}
	// The service descriptions and status lines come from halogen's own service manager.
	out, _ := asUserManager("systemctl", "--no-pager", "status",
		"halogen-fetch.service", "halogen.service").CombinedOutput()
	io.WriteString(r.out, cleanText(string(out)))
	raw := r.flashRaw()
	c := raw
	if c == "auto" {
		c = r.flashAuto()
	}
	m := r.memGiB()
	if raw == "auto" && c == "official" && m > 0 && m < flashMinGiB {
		fmt.Fprintf(r.out, "\nFlash checkpoint: the OS sees %d GiB, less than the %d GiB the Flash model needs, but Qwen3.8-27B\n", m, flashMinGiB)
		r.say("isn't downloaded yet: the next start downloads it (or now: sudo halos flash pull 27b).")
	}
	served, why := r.servedFlash()
	if served == "preview" {
		r.say("")
		r.say("Flash checkpoint: %s chosen, but %s", shownFlash(c), why)
	} else if c != "official" {
		r.say("")
		switch {
		case raw == "auto":
			r.say("Flash checkpoint: chosen by memory (the OS sees %d GiB, under %d): %s. The Flash model instead: sudo halos flash use official", m, flashMinGiB, c)
			if served != c {
				r.say("Halogen serves the official one (%s): %s", officialShown, why)
			}
		case served == c:
			r.say("Flash checkpoint: %s, your own (%s). If Halogen won't start with it", c, r.flashInfo(c, "repo"))
			r.say("(sudo halos logs), go back to the official one: sudo halos flash use official")
		default:
			r.say("Flash checkpoint: you chose %s, but Halogen serves the official one (%s): %s", c, officialShown, why)
		}
	}
	set := ""
	if r.modelIDSet() {
		set = ", set in halogen.env"
	}
	fmt.Fprintf(r.out, "\nModel id (what apps name): %s%s\n", r.modelIDNow(), set)
	if r.keyIsOff() {
		r.say("\nAPI key: off. Anyone who can reach port 8731 can use the API. On again: sudo halos api-key on")
	}
	r.duplicateSettings()
}

// statusJSON: the same facts as status, for halOS's console and scripts. Nothing secret.
func (r *osRun) statusJSON() {
	raw := r.flashRaw()
	c := raw
	if c == "auto" {
		c = r.flashAuto()
	}
	m := r.memGiB()
	served, why := r.servedFlash()
	var reason any
	if served != c {
		reason = why
	}
	var mem any
	if m > 0 {
		mem = m
	}
	key := "on"
	if r.keyIsOff() {
		key = "off"
	}
	dup := r.duplicateNames()
	if dup == nil {
		dup = []string{}
	}
	v := map[string]any{
		"halogen": map[string]any{"state": r.unitState("halogen.service"), "fetch": r.unitState("halogen-fetch.service")},
		"flash": map[string]any{"saved": raw, "chosen": c, "served": served, "by_memory": raw == "auto",
			"fallback_reason": reason, "needs_27b_download": raw == "auto" && c == "official" && m > 0 && m < flashMinGiB},
		"memory_gib": mem, "model_id": r.modelIDNow(), "model_id_set": r.modelIDSet(), "api_key": key,
		"duplicate_settings": dup,
	}
	enc := json.NewEncoder(r.out)
	enc.SetIndent("", "  ")
	enc.Encode(v)
}

var linesRe = regexp.MustCompile(`^(all|\+?[0-9]{1,9})$`) // journalctl -n's forms

// logsCmd shows Halogen's log or the download's. It follows only on a terminal, so a pipe ends.
func (r *osRun) logsCmd(cmd string, words []string) {
	n := "100"
	switch {
	case len(words) == 0:
	case len(words) == 1 && linesRe.MatchString(words[0]):
		n = words[0]
	default:
		fmt.Fprintf(r.err, "usage: halos %s [<lines>]\n", cmd)
		panic(osExit{2})
	}
	args := []string{"journalctl", "--no-pager"}
	if f, ok := r.out.(*os.File); ok {
		if _, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS); err == nil {
			args = append(args, "-f")
		}
	}
	args = append(args, "-n", n)
	if cmd == "logs" {
		// Leave out the engine collector's polls (twice a second), as the console's log views do.
		args = append(args, "--case-sensitive=yes", "--grep", "^(?!.*"+pollPattern+")")
		args = append(args, "_SYSTEMD_USER_UNIT=halogen.service", "+")
	}
	args = append(args, "_SYSTEMD_USER_UNIT=halogen-fetch.service")
	r.execInto(args)
}

// execInto replaces halos with a program, as bash's exec did.
func (r *osRun) execInto(args []string) {
	p, err := exec.LookPath(args[0])
	if err != nil {
		r.die("%s: %v", args[0], err)
	}
	err = syscall.Exec(p, args, os.Environ())
	r.die("%s: %v", args[0], err)
}

// doctorCmd runs render-config under the service manager (to see the service's real limits),
// then preflight.
func (r *osRun) doctorCmd() {
	out, err := r.halogenOut("/usr/libexec/halogen/render-config")
	if err != nil {
		io.WriteString(r.err, out)
		panic(osExit{1})
	}
	for _, l := range strings.SplitAfter(out, "\n") {
		if strings.HasPrefix(l, "halogen-config:") {
			io.WriteString(r.out, l)
		}
	}
	// While Halogen runs, the GTT it holds is expected, not a leftover from a crash.
	running := "0"
	q := asUserManager("systemctl", "--quiet", "is-active", "halogen.service")
	if q.Run() == nil {
		running = "1"
	}
	r.exitWith(r.halogenRun(r.out, "--setenv=HALOGEN_SERVER_RUNNING="+running, "/usr/libexec/halogen/preflight"))
}

// configCmd shows what Halogen receives, then the locked settings.
func (r *osRun) configCmd() {
	r.exitWith(r.halogenRun(r.out, "/usr/libexec/halogen/render-config", "--show"))
	r.say("--- locked ---")
	b, err := os.ReadFile(r.eng.locked)
	if err != nil {
		r.die("%v", err)
	}
	for _, l := range strings.SplitAfter(string(b), "\n") {
		if l != "" && !strings.HasPrefix(l, "#") {
			io.WriteString(r.out, l)
		}
	}
	r.duplicateSettings()
}

// optionsCmd lists every option this release offers and whether halogen.env has it; --new
// lists only those it doesn't mention.
func (r *osRun) optionsCmd(words []string) {
	onlyNew := false
	switch {
	case len(words) == 0:
	case len(words) == 1 && words[0] == "--new":
		onlyNew = true
	default:
		fmt.Fprintln(r.err, "usage: halos options [--new]")
		panic(osExit{2})
	}
	// With no readable halogen.env every option would look new.
	env, ok := r.halogenEnv()
	if !ok {
		r.die("cannot read %s/halogen.env. Run it with sudo: sudo halos options %s", r.eng.configs, strings.Join(words, " "))
	}
	have, on := map[string]bool{}, map[string]bool{}
	for _, l := range strings.Split(env, "\n") {
		if m := anyLineRe.FindStringSubmatch(l); m != nil {
			have[m[1]] = true
		}
		if m := setLineRe.FindStringSubmatch(l); m != nil {
			on[m[1]] = true
		}
	}
	b, err := os.ReadFile(r.eng.template)
	if err != nil {
		r.die("%v", err)
	}
	optRe := regexp.MustCompile(`^#?(HALOGEN_[A-Z0-9_]+)=`)
	section, shown, desc, count := "", "", "", 0
	for _, l := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		switch {
		case strings.HasPrefix(l, "## "):
			section = l[3:]
		case strings.HasPrefix(l, "# "):
			desc = l[2:]
		default:
			m := optRe.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			state := "new"
			if on[m[1]] {
				state = "set"
			} else if have[m[1]] {
				state = "commented"
			}
			if !onlyNew || state == "new" {
				if section != shown {
					fmt.Fprintf(r.out, "\n%s\n", section)
					shown = section
				}
				fmt.Fprintf(r.out, "  %-34s %-10s %s\n", m[1], state, desc)
				count++
			}
			desc = ""
		}
	}
	if onlyNew && count == 0 {
		r.say("Nothing new: halogen.env mentions every option this release offers.")
	} else {
		fmt.Fprintf(r.out, "\nset: in effect from halogen.env. commented: in the file, switched off. new: not in your file yet.\nCopy a line from /srv/configs/halogen.env.example into halogen.env, then: sudo halos restart\n")
	}
	r.duplicateSettings()
}

// selftestCmd runs the checklist with an empty environment: its test-hook variables, set for
// root, would point its checks at other files and make them pass.
func (r *osRun) selftestCmd(words []string) {
	args := []string{"/usr/bin/env", "-i", "PATH=/usr/sbin:/usr/bin", "LANG=C.UTF-8", r.eng.selftest}
	switch {
	case len(words) == 0:
	case len(words) == 1 && words[0] == "--json":
		args = append(args, "--json")
	default:
		fmt.Fprintln(r.err, "usage: halos selftest [--json]")
		panic(osExit{2})
	}
	if os.Geteuid() != 0 { // the real uid: the test hook never runs the real selftest
		r.die("Run it with sudo: sudo halos selftest")
	}
	err := syscall.Exec(args[0], args, []string{})
	r.die("%s: %v", args[0], err)
}

// apiKeyCmd prints the key, or says or switches whether Halogen requires it. Off is root's
// api-key-off file; the key itself stays.
func (r *osRun) apiKeyCmd(words []string) {
	var args []string
	for _, w := range words {
		if w == "--yes" {
			r.yes = true
		} else {
			args = append(args, w)
		}
	}
	state := "on"
	if r.keyIsOff() {
		state = "off"
	}
	sub := ""
	if len(args) > 0 {
		sub = args[0]
	}
	if len(args) > 1 || (sub != "" && sub != "status" && sub != "on" && sub != "off") || (r.yes && sub != "off" && sub != "on") {
		fmt.Fprintln(r.err, "usage: halos api-key [status | on | off [--yes]]")
		panic(osExit{2})
	}
	switch sub {
	case "":
		out, ok := r.readAsOwner(r.eng.configs+"/api-key", 4096)
		if !ok {
			r.die("can't read %s/api-key", r.eng.configs)
		}
		r.say("%s", printable(out))
		return
	case "status":
		if state == "on" {
			r.say("API key: on. Apps must send it (sudo halos api-key prints it).")
		} else {
			r.say("API key: off. Anyone who can reach port 8731 can use the API. Turn it on: sudo halos api-key on")
		}
		return
	}
	if sub == state {
		r.say("The API key is already %s. If Halogen didn't restart since: sudo halos restart", sub)
		return
	}
	// Web search reaches Halogen's API past the front door, so the key must stay on with it.
	if _, err := os.Lstat(r.eng.searchDrop); sub == "off" && err == nil {
		fmt.Fprintln(r.err, "Web search is on, and its container can reach Halogen's API directly. Turn web search off first: sudo halos web-search off")
		panic(osExit{1})
	}
	if sub == "off" && !r.yes {
		if !r.terminal() {
			fmt.Fprintln(r.err, "Nothing changed: add --yes to confirm without a terminal.")
			panic(osExit{1})
		}
		r.say("With the API key off, anyone who can reach port 8731 can use Halogen: send prompts, read")
		r.say("the replies and fill its memory. The firewall lets every address reach 8731, also over IPv6,")
		r.say("Tailscale or a port forward, and fail2ban has no wrong keys to count. Do this only on a")
		r.say("network you control.")
		r.confirm("Turn the API key off? Halogen restarts if it runs.")
	}
	// The GPU lock first, so a flash check under way never sees Halogen restart under it.
	was := r.halogenRunning()
	if was {
		r.gpuLock("")
	}
	koff := r.eng.keyOff
	if sub == "off" {
		dir := koff[:strings.LastIndex(koff, "/")+1]
		os.MkdirAll(dir, 0o755)
		tmp := koff + ".new"
		os.Remove(tmp)
		werr := os.WriteFile(tmp, []byte("# Written by sudo halos api-key off; removed by api-key on.\n"), 0o644)
		if werr == nil {
			werr = os.Chmod(tmp, 0o644)
		}
		if werr == nil {
			// rename(2) fails on a folder at the name, so the key stays on.
			werr = os.Rename(tmp, koff)
		}
		if werr != nil || !r.keyIsOff() {
			os.Remove(tmp)
			fmt.Fprintf(r.err, "Couldn't write %s (is it a folder?), so the API key stays on.\n", koff)
			panic(osExit{1})
		}
	} else {
		os.Remove(koff)
		if _, err := os.Lstat(koff); err == nil {
			fmt.Fprintf(r.err, "Couldn't remove %s (is it a folder?), so the API key stays off.\n", koff)
			panic(osExit{1})
		}
	}
	r.say("The API key is %s.", sub)
	if was {
		r.startHalogen("restart")
		r.say("Halogen is restarting; follow it with: sudo halos logs")
	} else {
		r.say("It applies when Halogen next starts (sudo halos start).")
	}
}

// halogenRunning asks halogen's service manager. Any answer but running or stopped is an error,
// since "stopped" would skip the restart.
func (r *osRun) halogenRunning() bool {
	cmd := asUserManager("systemctl", "is-active", "halogen.service")
	out, _ := cmd.Output()
	s, _, _ := strings.Cut(string(out), "\n")
	switch s {
	case "active", "activating", "reloading", "deactivating":
		return true
	case "inactive", "failed":
		return false
	}
	if s == "" {
		s = "no answer"
	}
	fmt.Fprintf(r.err, "Couldn't ask halogen's service manager whether Halogen runs (%s). Nothing was changed; try again.\n", printable(s))
	panic(osExit{1})
}

// hfTokenCmd stores a Hugging Face read token for model downloads, as halogen. Never printed.
func (r *osRun) hfTokenCmd(words []string) {
	token := r.eng.configs + "/hf-token"
	switch {
	case len(words) == 0:
	case len(words) == 1 && words[0] == "--remove":
		if _, err := r.asOwner(nil, "rm", "-f", token); err != nil {
			r.die("couldn't remove %s", token)
		}
		r.say("Removed the Hugging Face token.")
		return
	default:
		fmt.Fprintln(r.err, "usage: halos hf-token [--remove]")
		panic(osExit{2})
	}
	tty := r.terminal() // bash's read -p shows its prompt only on a terminal
	if tty {
		fmt.Fprint(r.err, "Hugging Face read token (from huggingface.co/settings/tokens): ")
	}
	v, _ := r.readSecret()
	v = strings.Trim(v, " \t") // as bash's read did
	if tty {
		fmt.Fprintln(r.err)
	}
	if !strings.HasPrefix(v, "hf_") || len(v) < 4 {
		fmt.Fprintln(r.err, "That doesn't look like a token; they start with hf_. Nothing saved.")
		panic(osExit{1})
	}
	// Expanded by halogen's shell, from its arguments.
	_, err := r.asOwner(strings.NewReader(v+"\n"), "sh", "-c", `umask 077; cat > "$1.new" && mv -f "$1.new" "$1"`, "sh", token)
	if err != nil {
		r.die("couldn't save the token in %s", token)
	}
	r.say("Saved. The next download uses it: sudo halos restart")
}

// shownFlash is a checkpoint choice as lists show it: the official one by its repository's name.
func shownFlash(name string) string {
	if name == "official" {
		return officialShown
	}
	return name
}
