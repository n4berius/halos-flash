package main

// halosd (phase 3): `halos daemon`, root, started by halosd.socket on /run/halosd/api.sock. It
// runs a fixed list of actions, each with its arguments checked here, so the console (and, in
// phase 4, the laptop client) can change the machine without a shell. Most actions still run
// halosctl or halogenctl with fixed arguments and --yes: their checks, locks and reverts stay
// where they are. Halogen's options are written here directly, as the settings screen writes
// them (as the halogen user, only if the file didn't change meanwhile).
//
// Protocol: one JSON object per line each way.
//   {"id":1,"action":"power","args":["balanced"]}
//   {"id":1,"ok":true,"exit":0,"output":"..."}
// {"action":"list"} answers with the actions. One action runs at a time; another gets "busy".

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
)

type Request struct {
	ID     int      `json:"id"`
	Action string   `json:"action"`
	Args   []string `json:"args"`
	For    string   `json:"for,omitempty"` // the admin signed in on the display (the console's kiosk)
}

type Response struct {
	ID      int          `json:"id"`
	OK      bool         `json:"ok"`
	Exit    int          `json:"exit"`
	Output  string       `json:"output,omitempty"`
	Error   string       `json:"error,omitempty"`
	Actions []ActionInfo `json:"actions,omitempty"`
}

type ActionInfo struct {
	Name    string     `json:"name"`
	About   string     `json:"about"`
	Args    [][]string `json:"args"` // the choices of each argument; ["<name>"] etc. for a checked word
	Restart bool       `json:"restarts_halogen,omitempty"`
}

// An action: its arguments' choices (nil = a checked word) and what it runs.
type action struct {
	about   string
	args    [][]string
	restart bool
	argv    func(c Config, a []string) []string
	native  func(ctx context.Context, c Config, a []string) (string, error)
	check   func(ctx context.Context, c Config, a []string) error // before it runs, with the arguments checked
	limit   time.Duration
}

var onOffArgs = []string{"on", "off"}

// halosctl takes the command first and its options after it; power, dashboard and fail2ban
// ask nothing and refuse --yes, so only the commands that ask get it.
func halosctl(c Config, a ...string) []string {
	argv := append([]string{c.Halosctl}, a...)
	switch a[0] {
	case "switch", "npu", "upgrade", "https":
		argv = append(argv, "--yes")
	}
	return argv
}
func halogenctl(c Config, a ...string) []string { return append([]string{c.Halogenct}, a...) }

// flashOnDisk: halosd switches only to a checkpoint already downloaded. halogenctl flash use
// would download a listed one first (up to about 68 GB), past halosd's time limit and holding
// its lock; that stays a command to run by hand.
func flashOnDisk(ctx context.Context, c Config, a []string) error {
	name := a[0]
	switch name {
	case "official", "auto", "flash-next":
		return nil
	case "27b":
		name = "qwen3.8-27b"
	case "35b-a3b":
		name = "qwen4-35b-a3b"
	}
	if _, err := readHalogenFile(ctx, c, filepath.Join(c.Models, "flash", name, "halos.info")); err != nil {
		return fmt.Errorf("%s isn't downloaded. To download it and switch: sudo halogenctl flash use %s", name, a[0])
	}
	return nil
}

func actions() map[string]action {
	simple := func(about string, choices []string, run func(Config, string) []string) action {
		return action{about: about, args: [][]string{choices}, argv: func(c Config, a []string) []string { return run(c, a[0]) }}
	}
	m := map[string]action{
		"power": simple("Set the firmware's power profile (sudo halosctl power)", []string{"low-power", "balanced", "performance"},
			func(c Config, v string) []string { return halosctl(c, "power", v) }),
		"dashboard": simple("Turn the dashboard on or off (sudo halosctl dashboard)", onOffArgs,
			func(c Config, v string) []string { return halosctl(c, "dashboard", v) }),
		"fail2ban": simple("Turn fail2ban on or off (sudo halosctl fail2ban)", onOffArgs,
			func(c Config, v string) []string { return halosctl(c, "fail2ban", v) }),
		"https": simple("HTTPS off or with a self-signed authority (sudo halosctl https); your own certificate and Let's Encrypt need halosctl", []string{"off", "self-signed"},
			func(c Config, v string) []string { return halosctl(c, "https", v) }),
		"switch": simple("Follow another release channel and stage its newest release (sudo halosctl switch); it boots at the next restart", []string{"alpha", "rc", "stable", "edge", "kernel-next", "linux-next"},
			func(c Config, v string) []string { return halosctl(c, "switch", v) }),
		"npu": simple("Stage the NPU or no-NPU edition (sudo halosctl npu); it boots at the next restart", onOffArgs,
			func(c Config, v string) []string { return halosctl(c, "npu", v) }),
		"upgrade": {about: "Download and stage the newest release of this channel (sudo halosctl upgrade); it boots at the next restart",
			argv: func(c Config, a []string) []string { return halosctl(c, "upgrade") }},
		"api-key": {about: "Turn the API key check on or off (sudo halogenctl api-key); restarts a running Halogen", args: [][]string{onOffArgs}, restart: true,
			argv: func(c Config, a []string) []string { return halogenctl(c, "api-key", a[0], "--yes") }},
		"records": {about: "Turn Halogen's request records on or off (sudo halogenctl records); restarts a running Halogen", args: [][]string{onOffArgs}, restart: true,
			argv: func(c Config, a []string) []string { return halogenctl(c, "records", a[0], "--yes") }},
		"cache": {about: "Turn the prompt cache on disk on or off (sudo halogenctl cache); restarts a running Halogen", args: [][]string{onOffArgs}, restart: true,
			argv: func(c Config, a []string) []string { return halogenctl(c, "cache", a[0], "--yes") }},
		"web-search": {about: "Web search off or with SearXNG on this machine (sudo halogenctl web-search); your own SearXNG needs halogenctl", args: [][]string{{"off", "bundled"}}, restart: true,
			argv: func(c Config, a []string) []string { return halogenctl(c, "web-search", a[0], "--yes") }},
		"flash-use": {about: "Serve another Flash checkpoint that is downloaded (sudo halogenctl flash use); restarts Halogen", args: [][]string{nil}, restart: true, check: flashOnDisk,
			argv: func(c Config, a []string) []string { return halogenctl(c, "flash", "use", a[0], "--yes") }},
		"halogen-restart": {about: "Restart Halogen, so saved settings take effect (sudo halogenctl restart)", restart: true,
			argv: func(c Config, a []string) []string { return halogenctl(c, "restart") }},
		"set": {about: "Set one Halogen option in halogen.env (as the settings screen does); takes effect at Halogen's next restart",
			args: [][]string{nil, nil}, native: setOption},
		"unset": {about: "Comment out one Halogen option in halogen.env, so Halogen's default applies at its next restart",
			args: [][]string{nil}, native: setOption},
	}
	return m
}

// checkArgs: the count, each choice, and a checked word for the free ones (a checkpoint name,
// an option name; an option's value is checked against its kind by setOption).
func checkArgs(name string, a action, args []string) error {
	if len(args) != len(a.args) {
		return fmt.Errorf("%s takes %d argument(s)", name, len(a.args))
	}
	for i, choices := range a.args {
		v := args[i]
		if choices != nil {
			ok := false
			for _, ch := range choices {
				ok = ok || v == ch
			}
			if !ok {
				return fmt.Errorf("%s: %q isn't one of %s", name, cut(clean(v), 40), strings.Join(choices, ", "))
			}
			continue
		}
		switch {
		case name == "flash-use" && !(validCheckpoint(v) || v == "official" || v == "auto"):
			return fmt.Errorf("%q isn't a checkpoint name", cut(clean(v), 40))
		case (name == "set" || name == "unset") && i == 0 && !(validName(v) && strings.HasPrefix(v, "HALOGEN_")):
			return fmt.Errorf("%q isn't a Halogen option", cut(clean(v), 40))
		}
	}
	return nil
}

// --- halogen.env, written as the settings screen writes it --------------------------------

// editEnv sets key=value (or comments the key out) as settings-tui's EnvFile does: the last
// active line replaced and older ones commented, else the last commented line, else appended
// under a marker.
func editEnv(text, key, value string, remove bool) string {
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	trim := func(l string) string { return strings.TrimLeftFunc(l, unicode.IsSpace) } // Python's \s and lstrip()
	isActive := func(l string) bool { return strings.HasPrefix(trim(l), key+"=") }
	isCommented := func(l string) bool { return strings.HasPrefix(l, "#") && strings.HasPrefix(trim(l[1:]), key+"=") }
	var active, commented []int
	for i, l := range lines {
		if isActive(l) {
			active = append(active, i)
		} else if isCommented(l) {
			commented = append(commented, i)
		}
	}
	if remove {
		for _, i := range active {
			lines[i] = "#" + trim(lines[i])
		}
		return strings.Join(lines, "\n") + "\n"
	}
	nl := key + "=" + value
	switch {
	case len(active) > 0:
		for _, i := range active[:len(active)-1] {
			lines[i] = "#" + trim(lines[i])
		}
		lines[active[len(active)-1]] = nl
	case len(commented) > 0:
		lines[commented[len(commented)-1]] = nl
	default:
		const marker = "# Set with sudo halogenctl settings"
		has := false
		for _, l := range lines {
			has = has || l == marker
		}
		if !has {
			if len(lines) > 0 && lines[len(lines)-1] != "" {
				lines = append(lines, "")
			}
			lines = append(lines, marker)
		}
		lines = append(lines, nl)
	}
	return strings.Join(lines, "\n") + "\n"
}

func sum(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// setOption is the set and unset actions: the option must be one this system allows and the
// value must pass its kind (option-kinds), as the settings screen requires.
func setOption(ctx context.Context, c Config, a []string) (string, error) {
	key := a[0]
	allowed := false
	if b, err := os.ReadFile(filepath.Join(c.Usr, "options.allowed")); err == nil {
		for _, n := range strings.Fields(string(b)) {
			allowed = allowed || n == key
		}
	}
	if !allowed {
		return "", fmt.Errorf("%s isn't an option this system passes to Halogen", key)
	}
	if _, ok := envFile(filepath.Join(c.Usr, "locked.env"))[key]; ok {
		return "", fmt.Errorf("%s is fixed by halOS (locked.env); halogen.env can't change it", key)
	}
	remove := len(a) == 1
	if !remove {
		kb, _ := os.ReadFile(filepath.Join(c.Usr, "option-kinds"))
		if why := parseKinds(string(kb))[key].check(a[1]); why != "" {
			return "", fmt.Errorf("the value %s", why)
		}
	}
	path := filepath.Join(c.Configs, "halogen.env")
	before, err := readHalogenExact(ctx, c, path)
	if err != nil {
		return "", err
	}
	value := ""
	if !remove {
		value = a[1]
	}
	after := editEnv(before, key, value, remove)
	if after == before {
		return "Nothing to change: halogen.env already says so.", nil
	}
	if err := writeHalogenFile(ctx, c, path, sum(before), after); err != nil {
		return "", err
	}
	if remove {
		return "Saved: " + key + " is commented out in halogen.env. It takes effect when Halogen restarts.", nil
	}
	return "Saved " + key + "=" + value + " in halogen.env. It takes effect when Halogen restarts.", nil
}

// readHalogenExact reads a whole file as halogen, refusing one over 1 MiB.
func readHalogenExact(ctx context.Context, c Config, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := asHalogen(ctx, c, nil, c.Self, "_read", path, strconv.Itoa(readLimit+1)) // _read allows one byte more, to tell
	var out strings.Builder
	cmd.Stdout = &limited{w: &out, n: readLimit + 1}
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("couldn't read %s (not a plain file?)", path)
	}
	if out.Len() > readLimit {
		return "", fmt.Errorf("%s is larger than 1 MiB; edit it by hand", path)
	}
	return out.String(), nil
}

// writeHalogenFile replaces a file as halogen (`halos _write <file> <sha256 before>`), only if
// it still holds what was read.
func writeHalogenFile(ctx context.Context, c Config, path, before, text string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := asHalogen(ctx, c, nil, c.Self, "_write", path, before)
	cmd.Stdin = strings.NewReader(text)
	var errb strings.Builder
	cmd.Stderr = &limited{w: &errb, n: 4096}
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(clean(errb.String())); msg != "" {
			return errors.New(cut(msg, 200))
		}
		return err
	}
	return nil
}

// writeStep is `halos _write <file> <sha256>`, run as halogen: if the file still has that
// hash, replace it with standard input (at most 1 MiB) through a new file beside it, mode 0640.
func writeStep(path, want string, in io.Reader) int {
	if !filepath.IsAbs(path) {
		return 2
	}
	dir := filepath.Dir(path)
	if real, err := filepath.EvalSymlinks(dir); err != nil || real != dir {
		fmt.Fprintln(os.Stderr, "the folder is a link")
		return 1
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		fmt.Fprintln(os.Stderr, "not a plain file")
		return 1
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		f.Close()
		fmt.Fprintln(os.Stderr, "not a plain file")
		return 1
	}
	if st.Size() > readLimit {
		f.Close()
		fmt.Fprintln(os.Stderr, "it is larger than 1 MiB; edit it by hand")
		return 1
	}
	h := sha256.New()
	io.Copy(h, io.LimitReader(f, readLimit+1))
	f.Close()
	if hex.EncodeToString(h.Sum(nil)) != want {
		fmt.Fprintln(os.Stderr, "it changed meanwhile, so nothing was saved; try again")
		return 1
	}
	data, err := io.ReadAll(io.LimitReader(in, readLimit+1))
	if err != nil || len(data) > readLimit {
		return 1
	}
	syscall.Umask(0o027)
	t, err := os.CreateTemp(dir, filepath.Base(path)+".")
	if err != nil {
		fmt.Fprintln(os.Stderr, "couldn't write beside it")
		return 1
	}
	ok := false
	defer func() {
		if !ok {
			os.Remove(t.Name())
		}
	}()
	if _, err := t.Write(data); err != nil || t.Chmod(0o640) != nil || t.Sync() != nil || t.Close() != nil {
		return 1
	}
	if err := os.Rename(t.Name(), path); err != nil {
		return 1
	}
	ok = true
	return 0
}

// --- the daemon -----------------------------------------------------------------------------

type daemon struct {
	c        Config
	acts     map[string]action
	mu       sync.Mutex // one action at a time
	running  string
	last     time.Time // when the daemon last had something to do
	lastMu   sync.Mutex
	conns    sync.WaitGroup
	allowed  func(uid uint32) bool
	idleTick time.Duration // how often the idle exit is looked at (10 s; tests shorten it)
	logf     func(format string, a ...any)
}

func (d *daemon) touch() { d.lastMu.Lock(); d.last = time.Now(); d.lastMu.Unlock() }

func (d *daemon) idleFor() time.Duration {
	d.lastMu.Lock()
	defer d.lastMu.Unlock()
	return time.Since(d.last)
}

func (d *daemon) list() []ActionInfo {
	var out []ActionInfo
	for _, n := range sortedKeys(map[string]string(func() map[string]string {
		m := map[string]string{}
		for k := range d.acts {
			m[k] = ""
		}
		return m
	}())) {
		a := d.acts[n]
		info := ActionInfo{Name: n, About: a.about, Restart: a.restart}
		for _, ch := range a.args {
			if ch == nil {
				ch = []string{"<word>"}
			}
			info.Args = append(info.Args, ch)
		}
		out = append(out, info)
	}
	return out
}

func (d *daemon) handle(ctx context.Context, who peer, req Request) Response {
	r := Response{ID: req.ID}
	if req.Action == "list" {
		r.OK, r.Actions = true, d.list()
		return r
	}
	a, ok := d.acts[req.Action]
	if !ok {
		r.Error = "no such action: " + cut(clean(req.Action), 40)
		return r
	}
	if err := checkArgs(req.Action, a, req.Args); err != nil {
		r.Error = err.Error()
		return r
	}
	if !d.mu.TryLock() {
		d.lastMu.Lock()
		r.Error = "busy: another action runs (" + d.running + "); try again when it ends"
		if d.running == "" {
			r.Error = "busy: halosd is stopping after its idle time; try again"
		}
		d.lastMu.Unlock()
		return r
	}
	defer d.mu.Unlock()
	d.lastMu.Lock()
	d.running = req.Action
	d.lastMu.Unlock()
	defer func() { d.lastMu.Lock(); d.running = ""; d.lastMu.Unlock() }()
	shown := req.Action + " " + strings.Join(req.Args, " ")
	if req.Action == "set" {
		shown = "set " + req.Args[0] // a value could be private; the name is enough for the log
	}
	if req.For != "" && userRe.MatchString(req.For) {
		who.text += ", signed in on the display as " + req.For
		if who.user == "" {
			who.user = req.For
		}
	}
	d.logf("%s asked: %s", who.text, shown)
	if a.check != nil {
		if err := a.check(ctx, d.c, req.Args); err != nil {
			r.Error, r.Exit = cut(clean(err.Error()), 400), 1
			d.logf("%s: refused", shown)
			return r
		}
	}
	if a.native != nil {
		out, err := a.native(ctx, d.c, req.Args)
		if err != nil {
			r.Error, r.Exit = cut(clean(err.Error()), 400), 1
		} else {
			r.OK, r.Output = true, out
		}
	} else {
		limit := a.limit
		if limit == 0 {
			limit = 45 * time.Minute // switch and upgrade download a whole image
		}
		r.Output, r.Exit = runAction(ctx, limit, a.argv(d.c, req.Args), who.user)
		r.OK = r.Exit == 0
	}
	d.logf("%s: exit %d", shown, r.Exit)
	return r
}

// runAction runs one command with no terminal (its own session), a plain environment, a time
// limit, and its output (both streams) cut to printable text, at most 256 KiB. At the limit the
// whole group gets SIGTERM, so halosctl's and halogenctl's traps put things back (Halogen
// started again, a switch undone), and SIGKILL 30 s later. user (the caller's login name) is
// SUDO_USER, which halosctl's history records.
func runAction(ctx context.Context, limit time.Duration, argv []string, user string) (string, int) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin", "LANG=C.UTF-8", "HOME=/root"}
	if user != "" {
		cmd.Env = append(cmd.Env, "SUDO_USER="+user)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error {
		pg := -cmd.Process.Pid
		syscall.Kill(pg, syscall.SIGTERM)
		go func() { time.Sleep(30 * time.Second); syscall.Kill(pg, syscall.SIGKILL) }()
		return nil
	}
	cmd.WaitDelay = 35 * time.Second
	var out strings.Builder
	w := &limited{w: &out, n: 256 << 10}
	cmd.Stdout, cmd.Stderr = w, w
	err := cmd.Run()
	text := strings.TrimRight(cleanLines(out.String()), "\n")
	var ee *exec.ExitError
	switch {
	case err == nil:
		return text, 0
	case errors.As(err, &ee) && ee.ExitCode() > 0:
		return text, ee.ExitCode()
	case ctx.Err() != nil:
		return text + "\nStopped: it ran longer than " + limit.String() + ".", 124
	}
	return text + "\n" + cut(clean(err.Error()), 200), 1
}

// cleanLines keeps line breaks and cleans each line.
func cleanLines(s string) string {
	ls := strings.Split(strings.ReplaceAll(s, "\r", "\n"), "\n")
	for i, l := range ls {
		ls[i] = clean(l)
	}
	return strings.Join(ls, "\n")
}

// peer is who connected: for the journal, and the login name for halosctl's history.
type peer struct {
	text string // uid, pid and login uid
	user string // the login uid's name, if it is a plain name
}

var userRe = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// peerUID gives the caller's uid and who logged in: halosd runs from systemd, so the audit
// rules on halosctl and halogenctl (auid set) don't record what it runs for them.
func peerUID(conn net.Conn) (uint32, peer, bool) {
	var p peer
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, p, false
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, p, false
	}
	var cred *syscall.Ucred
	var cerr error
	raw.Control(func(fd uintptr) {
		cred, cerr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	})
	if cerr != nil || cred == nil {
		return 0, p, false
	}
	p.text = fmt.Sprintf("uid %d, pid %d", cred.Uid, cred.Pid)
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/loginuid", cred.Pid)); err == nil {
		if l := strings.TrimSpace(string(b)); l != "4294967295" && l != "" {
			p.text += ", login uid " + cut(clean(l), 12)
			if u, err := user.LookupId(l); err == nil && userRe.MatchString(u.Username) {
				p.user = u.Username
				p.text += " (" + u.Username + ")"
			}
		}
	}
	return cred.Uid, p, true
}

func (d *daemon) serveConn(ctx context.Context, conn net.Conn) {
	defer d.conns.Done()
	defer conn.Close()
	uid, who, ok := peerUID(conn)
	if !ok || !d.allowed(uid) {
		json.NewEncoder(conn).Encode(Response{Error: "not allowed"})
		return
	}
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 64<<10), 64<<10)
	enc := json.NewEncoder(conn)
	enc.SetEscapeHTML(false) // < > & stay one byte, so 256 KiB of output fits the client's line
	for {
		// A client that sends nothing for a minute is dropped, so a stuck one can't keep the
		// daemon from its idle exit. An action's own time doesn't count: the deadline is reset.
		conn.SetReadDeadline(time.Now().Add(time.Minute))
		if !sc.Scan() {
			return
		}
		d.touch()
		var req Request
		var r Response
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			r.Error = "not a request"
		} else {
			r = d.handle(ctx, who, req)
		}
		d.touch()
		conn.SetWriteDeadline(time.Now().Add(time.Minute)) // a client that stops reading is dropped
		if enc.Encode(r) != nil {
			return
		}
	}
}

// listener is systemd's socket (LISTEN_FDS) or, for tests, a path of our own.
func listener() (net.Listener, error) {
	if os.Getenv("LISTEN_PID") == strconv.Itoa(os.Getpid()) && os.Getenv("LISTEN_FDS") == "1" {
		f := os.NewFile(3, "halosd.socket")
		return net.FileListener(f)
	}
	return nil, errors.New("halos daemon runs from halosd.socket (systemd hands it the socket)")
}

func (d *daemon) serve(ctx context.Context, l net.Listener, idle time.Duration) error {
	d.touch()
	go func() {
		tick := d.idleTick
		if tick == 0 {
			tick = 10 * time.Second
		}
		t := time.NewTicker(tick)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				l.Close()
				return
			case <-t.C:
				if idle > 0 && d.idleFor() > idle && d.mu.TryLock() {
					l.Close() // systemd starts it again at the next connection
					d.mu.Unlock()
					return
				}
			}
		}
	}()
	for {
		conn, err := l.Accept()
		if err != nil {
			d.conns.Wait()
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		d.touch()
		d.conns.Add(1)
		go d.serveConn(ctx, conn)
	}
}

func daemonMain(c Config) int {
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "halos daemon runs as root, from halosd.socket")
		return 2
	}
	l, err := listener()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	d := &daemon{c: c, acts: actions(), allowed: func(uid uint32) bool { return uid == 0 },
		logf: func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) }}
	if err := d.serve(context.Background(), l, 10*time.Minute); err != nil {
		fmt.Fprintln(os.Stderr, "halos daemon:", err)
		return 1
	}
	return 0
}

// --- the client side ------------------------------------------------------------------------

// call sends one request to halosd and waits for its answer.
func call(ctx context.Context, sock string, req Request) (Response, error) {
	var r Response
	var dl net.Dialer
	conn, err := dl.DialContext(ctx, "unix", sock)
	if err != nil {
		return r, fmt.Errorf("halosd doesn't answer (%s)", cut(clean(err.Error()), 120))
	}
	defer conn.Close()
	go func() { <-ctx.Done(); conn.Close() }()
	// A refusal ("not allowed") comes before halosd reads anything, so a failed write is
	// reported only when no answer can be read either.
	werr := json.NewEncoder(conn).Encode(req)
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	if !sc.Scan() {
		if werr != nil {
			return r, werr
		}
		if err := sc.Err(); err != nil {
			return r, fmt.Errorf("halosd's answer couldn't be read (%s)", cut(clean(err.Error()), 120))
		}
		return r, errors.New("halosd closed the connection")
	}
	if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
		return r, err
	}
	r.Output, r.Error = cut(cleanLines(r.Output), 256<<10), cut(clean(r.Error), 400)
	return r, nil
}
