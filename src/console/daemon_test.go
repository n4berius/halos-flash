package main

import (
	"context"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// The test binary stands in for `halos _read` and `halos _write` (run as halogen in real use).
func TestMain(m *testing.M) {
	if os.Getenv("HALOS_TEST_AS_HALOS") == "1" { // tests/os-commands.sh runs this binary as halos
		main()
		os.Exit(0)
	}
	if len(os.Args) >= 3 && os.Args[1] == "_read" {
		limit := int64(readLimit)
		if len(os.Args) == 4 {
			limit, _ = strconv.ParseInt(os.Args[3], 10, 64)
		}
		os.Exit(readStep(os.Args[2], limit, os.Stdout))
	}
	if len(os.Args) == 4 && os.Args[1] == "_write" {
		os.Exit(writeStep(os.Args[2], os.Args[3], os.Stdin))
	}
	os.Exit(m.Run())
}

func TestEditEnv(t *testing.T) {
	for _, tc := range []struct {
		in, key, value string
		remove         bool
		want           string
	}{
		{"A=1\nB=2\nA=3\n", "A", "9", false, "#A=1\nB=2\nA=9\n"},
		{"  A=1\n", "A", "9", false, "A=9\n"},
		{"#A=1\n# A=2\nB=2", "A", "9", false, "#A=1\nA=9\nB=2\n"},
		{"B=2\n", "A", "9", false, "B=2\n\n# Set with sudo halos settings\nA=9\n"},
		{"B=2\n\n# Set with sudo halos settings\nA=9\n", "C", "1", false, "B=2\n\n# Set with sudo halos settings\nA=9\nC=1\n"},
		{"B=2\n\n# Set with sudo halogenctl settings\nA=9\n", "C", "1", false, "B=2\n\n# Set with sudo halogenctl settings\nA=9\nC=1\n"},
		{"", "A", "9", false, "# Set with sudo halos settings\nA=9\n"},
		{"A=1\n\tA=2\nAB=3\n", "A", "", true, "#A=1\n#A=2\nAB=3\n"},
		{"AB=1\n", "A", "9", false, "AB=1\n\n# Set with sudo halos settings\nA=9\n"},
	} {
		if got := editEnv(tc.in, tc.key, tc.value, tc.remove); got != tc.want {
			t.Errorf("editEnv(%q, %s, %q, %v) = %q, want %q", tc.in, tc.key, tc.value, tc.remove, got, tc.want)
		}
	}
}

func TestCheckArgs(t *testing.T) {
	acts := actions()
	for _, tc := range []struct {
		name string
		args []string
		ok   bool
	}{
		{"power", []string{"balanced"}, true},
		{"power", []string{"turbo"}, false},
		{"power", nil, false},
		{"power", []string{"balanced", "x"}, false},
		{"switch", []string{"kernel-next"}, true},
		{"switch", []string{"linux-next"}, false},
		{"switch", []string{"--reboot"}, false},
		{"upgrade", nil, true},
		{"reboot", nil, true},
		{"reboot", []string{"now"}, false},
		{"rollback", []string{"--to"}, false},
		{"flash-use", []string{"qwen4-35b-a3b"}, true},
		{"flash-use", []string{"auto"}, true},
		{"flash-use", []string{"--all"}, false},
		{"flash-use", []string{"../x"}, false},
		{"preview-use", []string{"inkling-2-mini"}, true},
		{"preview-use", []string{"--yes"}, false},
		{"preview-use", []string{"../x"}, false},
		{"preview-off", nil, true},
		{"preview-off", []string{"x"}, false},
		{"pull", []string{"preview", "flint-int4"}, true},
		{"pull", []string{"preview", "RecursiveSI/flint-int4"}, false},
		{"pull", []string{"preview", "--detach"}, false},
		{"set", []string{"HALOGEN_SLOTS", "4"}, true},
		{"set", []string{"PATH", "4"}, false},
		{"set", []string{"HALOGEN_SLOTS"}, false},
		{"unset", []string{"HALOGEN_SLOTS"}, true},
		{"unset", []string{"HALOGEN_X=1"}, false},
		{"hostname", []string{"ai.example.lan"}, true},
		{"hostname", []string{"--help"}, false},
		{"hostname", []string{"10.0.0.5"}, false},
		{"timezone", []string{"Europe/Berlin"}, true},
		{"timezone", []string{"../../etc/shadow"}, false},
		{"network-dhcp", nil, true},
		{"network-static", []string{"192.168.1.20/24", "192.168.1.1", "-"}, true},
		{"network-static", []string{"192.168.1.20/24", "192.168.1.1", "192.168.1.1,9.9.9.9"}, true},
		{"network-static", []string{"--yes", "192.168.1.1", "-"}, false},
		{"network-static", []string{"192.168.1.20/24", "10.0.0.1", "-"}, false},
		{"network-static", []string{"192.168.1.20/24", "192.168.1.1", "--device"}, false},
	} {
		err := checkArgs(tc.name, acts[tc.name], tc.args)
		if (err == nil) != tc.ok {
			t.Errorf("checkArgs(%s, %q) = %v, want ok=%v", tc.name, tc.args, err, tc.ok)
		}
	}
}

func TestWriteStep(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "halogen.env")
	write(t, p, "A=1\n")
	if writeStep(p, sum("A=2\n"), strings.NewReader("A=3\n")) != 1 {
		t.Error("a changed file was written")
	}
	if writeStep(p, sum("A=1\n"), strings.NewReader("A=3\n")) != 0 {
		t.Fatal("the write failed")
	}
	if b, _ := os.ReadFile(p); string(b) != "A=3\n" {
		t.Errorf("file holds %q", b)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o640 {
		t.Errorf("mode %v", st.Mode())
	}
	os.Symlink(p, d+"/link")
	if writeStep(d+"/link", sum("A=3\n"), strings.NewReader("x")) != 1 {
		t.Error("a link was written through")
	}
	os.Symlink(d, d+"/dirlink")
	if writeStep(d+"/dirlink/halogen.env", sum("A=3\n"), strings.NewReader("x")) != 1 {
		t.Error("a linked folder was written through")
	}
	if writeStep(p, sum("A=3\n"), strings.NewReader(strings.Repeat("x", readLimit+1))) != 1 {
		t.Error("more than 1 MiB was written")
	}
	if ents, _ := os.ReadDir(d); len(ents) != 3 {
		t.Errorf("left files behind: %v", ents)
	}
}

func daemonConfig(t *testing.T) Config {
	c := fakeConfig(t)
	c.Self, _ = filepath.Abs(os.Args[0])
	d := t.TempDir()
	// The selftest still answers as fakeConfig's halos; every other command is echoed.
	self := c.Halos
	c.Halos = filepath.Join(d, "halos")
	write(t, c.Halos, "#!/bin/sh\n[ \"$1\" = selftest ] && exec "+self+" \"$@\"\n[ \"$1 $2\" = \"settings --state\" ] && exec "+self+" \"$@\"\necho \"halos $*\"\n[ \"$2\" = --apply ] && cat > \""+d+"/applied\"\nprintf 'bad \\033[2J escape\\n' >&2\n[ \"$2\" = performance ] && exit 4\nexit 0\n")
	os.Chmod(c.Halos, 0o755)
	return c
}

func TestSetOption(t *testing.T) {
	c := daemonConfig(t)
	ctx := context.Background()
	env := c.Configs + "/halogen.env"
	if _, err := setOption(ctx, c, []string{"HALOGEN_ACCESS_LOG", "loud"}); err == nil || !strings.Contains(err.Error(), "isn't one of") {
		t.Errorf("a value the kind refuses: %v", err)
	}
	if _, err := setOption(ctx, c, []string{"HALOGEN_ACCESS_LOG", "all\nHALOGEN_X=1"}); err == nil {
		t.Error("a second line got in")
	}
	if _, err := setOption(ctx, c, []string{"HALOGEN_NOT_ALLOWED", "1"}); err == nil {
		t.Error("an option outside options.allowed was set")
	}
	write(t, c.Usr+"/options.allowed", "HALOGEN_SLOTS\nHALOGEN_ACCESS_LOG\nHALOGEN_API_PORT\n")
	if _, err := setOption(ctx, c, []string{"HALOGEN_API_PORT", "1"}); err == nil || !strings.Contains(err.Error(), "fixed by halOS") {
		t.Errorf("a locked option: %v", err)
	}
	out, err := setOption(ctx, c, []string{"HALOGEN_ACCESS_LOG", "quiet"})
	if err != nil || !strings.HasPrefix(out, "Saved HALOGEN_ACCESS_LOG=quiet") {
		t.Fatalf("set: %q %v", out, err)
	}
	b, _ := os.ReadFile(env)
	if !strings.Contains(string(b), "\nHALOGEN_ACCESS_LOG=quiet\n") || strings.Contains(string(b), "=all") {
		t.Errorf("halogen.env: %q", b)
	}
	if out, _ := setOption(ctx, c, []string{"HALOGEN_ACCESS_LOG", "quiet"}); !strings.HasPrefix(out, "Nothing to change") {
		t.Errorf("same value: %q", out)
	}
	if _, err := setOption(ctx, c, []string{"HALOGEN_SLOTS"}); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(env)
	if strings.Contains(string(b), "\nHALOGEN_SLOTS=") || !strings.HasPrefix(string(b), "#HALOGEN_SLOTS=8\n") {
		t.Errorf("unset: %q", b)
	}
	os.Remove(env)
	os.Symlink(c.Usr+"/option-kinds", env)
	if _, err := setOption(ctx, c, []string{"HALOGEN_ACCESS_LOG", "all"}); err == nil {
		t.Error("halogen.env as a link was read")
	}
}

func TestDaemon(t *testing.T) {
	c := daemonConfig(t)
	sock := filepath.Join(t.TempDir(), "api.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	me := uint32(os.Getuid())
	var deny atomic.Bool
	d := &daemon{c: c, acts: actions(), allowed: func(uid uint32) bool { return uid == me && !deny.Load() },
		logf: func(f string, a ...any) { log.WriteString(strings.TrimSpace(strings.ReplaceAll(f, "%s", "_")) + "\n") }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error)
	go func() { done <- d.serve(ctx, l, 0) }()
	ask := func(req Request) Response {
		t.Helper()
		cctx, ccancel := context.WithTimeout(ctx, 10*time.Second)
		defer ccancel()
		r, err := call(cctx, sock, req)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	r := ask(Request{ID: 1, Action: "list"})
	if !r.OK || r.ID != 1 || len(r.Actions) < 10 || r.Actions[0].Name != "account-add" {
		t.Errorf("list: %+v", r)
	}
	r = ask(Request{ID: 2, Action: "power", Args: []string{"balanced"}})
	if !r.OK || r.Exit != 0 || !strings.Contains(r.Output, "halos power balanced") || strings.Contains(r.Output, "\x1b") {
		t.Errorf("power: %+v", r)
	}
	r = ask(Request{ID: 3, Action: "power", Args: []string{"performance"}})
	if r.OK || r.Exit != 4 {
		t.Errorf("a failing action: %+v", r)
	}
	r = ask(Request{ID: 4, Action: "power", Args: []string{"; rm -rf /"}})
	if r.OK || !strings.Contains(r.Error, "isn't one of") {
		t.Errorf("a bad argument: %+v", r)
	}
	r = ask(Request{ID: 5, Action: "shell"})
	if r.OK || !strings.HasPrefix(r.Error, "no such action") {
		t.Errorf("an unknown action: %+v", r)
	}
	r = ask(Request{ID: 6, Action: "set", Args: []string{"HALOGEN_ACCESS_LOG", "off"}})
	if !r.OK {
		t.Errorf("set: %+v", r)
	}
	if b, _ := os.ReadFile(c.Configs + "/halogen.env"); !strings.Contains(string(b), "\nHALOGEN_ACCESS_LOG=off\n") {
		t.Errorf("halogen.env: %q", b)
	}

	// Busy: another action holds the lock.
	d.mu.Lock()
	d.lastMu.Lock()
	d.running = "upgrade"
	d.lastMu.Unlock()
	r = ask(Request{ID: 7, Action: "power", Args: []string{"balanced"}})
	d.lastMu.Lock()
	d.running = ""
	d.lastMu.Unlock()
	d.mu.Unlock()
	if r.OK || !strings.Contains(r.Error, "busy") || !strings.Contains(r.Error, "upgrade") {
		t.Errorf("busy: %+v", r)
	}

	// Not a request, then a caller that isn't allowed.
	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	conn.Write([]byte("hello\n"))
	buf := make([]byte, 200)
	n, _ := conn.Read(buf)
	conn.Close()
	if !strings.Contains(string(buf[:n]), "not a request") {
		t.Errorf("garbage: %q", buf[:n])
	}
	deny.Store(true)
	r = ask(Request{ID: 8, Action: "list"})
	if r.OK || r.Error != "not allowed" {
		t.Errorf("not allowed: %+v", r)
	}

	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
	if !strings.Contains(log.String(), "asked") {
		t.Errorf("log: %q", log.String())
	}
}

func TestDaemonIdle(t *testing.T) {
	c := daemonConfig(t)
	sock := filepath.Join(t.TempDir(), "api.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	d := &daemon{c: c, acts: actions(), allowed: func(uint32) bool { return true }, logf: func(string, ...any) {}}
	d.idleTick = 10 * time.Millisecond
	done := make(chan error)
	go func() { done <- d.serve(context.Background(), l, 50*time.Millisecond) }()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no idle exit")
	}
}

// The Settings screen applies a value through halosd after asking, and R restarts Halogen.
func TestApply(t *testing.T) {
	c := daemonConfig(t)
	c.Socket = filepath.Join(t.TempDir(), "api.sock")
	l, err := net.Listen("unix", c.Socket)
	if err != nil {
		t.Fatal(err)
	}
	d := &daemon{c: c, acts: actions(), allowed: func(uint32) bool { return true }, logf: func(string, ...any) {}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go d.serve(ctx, l, 0)

	m := newModel(context.Background(), c)
	run(m, m.readOS())
	run(m, m.readHal())
	run(m, m.readAll())
	m.screen = screenSettings
	find := func(name string) int {
		for n, i := range m.shownSettings() {
			if m.settings[i].Name == name {
				return n
			}
		}
		t.Fatalf("no %s", name)
		return 0
	}
	m.setSel = find("HALOGEN_ACCESS_LOG")
	m.key("enter")
	m.key("home")
	m.key("down") // quiet
	m.key("enter")
	if m.edit != nil || m.preview["HALOGEN_ACCESS_LOG"] != "quiet" {
		t.Fatal("not waiting")
	}
	m.key("S")
	if m.hsView == nil || m.hsView.kind != hsReview {
		t.Fatalf("no review: %q", m.notice)
	}
	run(m, m.key("enter"))
	if m.applying != "" || !strings.HasPrefix(m.notice, "Saved.") || len(m.preview) != 0 {
		t.Fatalf("save: %q %v", m.notice, m.preview)
	}
	b, _ := os.ReadFile(filepath.Join(filepath.Dir(c.Halos), "applied"))
	if !strings.Contains(string(b), `"set":{"HALOGEN_ACCESS_LOG":"quiet"}`) {
		t.Errorf("what halos settings --apply got: %q", b)
	}

	m.setSel = find("Power profile")
	m.key("enter")
	m.key("end") // performance: the fake halos fails it
	m.key("enter")
	run(m, m.key("enter"))
	if !strings.HasPrefix(m.notice, "Not applied (power performance)") || !strings.Contains(m.notice, "halos power performance") {
		t.Fatalf("a failure: %q", m.notice)
	}

	m.key("R")
	if !strings.Contains(ansi.Strip(m.render()), "Restart Halogen now?") {
		t.Fatal("R doesn't ask")
	}
	run(m, m.key("y"))
	if !strings.Contains(m.notice, "halos restart") {
		t.Fatalf("restart: %q", m.notice)
	}
	m.key("R")
	m.key("n")
	if m.askRestart || m.notice != "Halogen wasn't restarted." {
		t.Fatal("R then n")
	}

	// halosd off: said plainly.
	m.cfg.Socket = filepath.Join(t.TempDir(), "none.sock")
	m.setSel = find("fail2ban")
	m.key("enter")
	m.key("home")
	m.key("enter")
	run(m, m.key("enter"))
	if !strings.HasPrefix(m.notice, "Not applied: halosd doesn't answer") {
		t.Fatalf("no halosd: %q", m.notice)
	}
}

// Each action's command line as halos takes it: the command first, --yes last,
// and only for commands that ask (power and fail2ban refuse it).
func TestActionArgv(t *testing.T) {
	c := defaultConfig()
	acts := actions()
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"power", []string{"balanced"}, "/usr/bin/halos power balanced"},
		{"fail2ban", []string{"on"}, "/usr/bin/halos fail2ban on"},
		{"https", []string{"self-signed"}, "/usr/bin/halos https self-signed --yes"},
		{"switch", []string{"edge"}, "/usr/bin/halos switch edge --yes"},
		{"npu", []string{"off"}, "/usr/bin/halos npu off --yes"},
		{"upgrade", nil, "/usr/bin/halos upgrade --yes"},
		{"rollback", nil, "/usr/bin/halos rollback --yes"},
		{"reboot", nil, "/usr/bin/halos reboot --yes"},
		{"api-key", []string{"off"}, "/usr/bin/halos api-key off --yes"},
		{"records", []string{"on"}, "/usr/bin/halos records on --yes"},
		{"cache", []string{"off"}, "/usr/bin/halos cache off --yes"},
		{"web-search", []string{"bundled"}, "/usr/bin/halos web-search bundled --yes"},
		{"flash-use", []string{"auto"}, "/usr/bin/halos flash use auto --yes"},
		{"preview-use", []string{"flint-int4"}, "/usr/bin/halos preview use flint-int4 --yes"},
		{"preview-off", nil, "/usr/bin/halos preview off --yes"},
		{"pull", []string{"preview", "flint-int4"}, "/usr/bin/halos preview pull flint-int4 --detach"},
		{"halogen-restart", nil, "/usr/bin/halos restart"},
	} {
		if got := strings.Join(acts[tc.name].argv(c, tc.args), " "); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// flash-use refuses a checkpoint that isn't downloaded (halos would download it first).
func TestFlashOnDisk(t *testing.T) {
	c := daemonConfig(t)
	ctx := context.Background()
	write(t, c.Models+"/flash/mine/halos.info", "repo=x\n")
	write(t, c.Models+"/flash/qwen3.8-27b/halos.info", "repo=peonist-ai/x\n")
	for name, ok := range map[string]bool{"official": true, officialShown: true, "auto": true, "flash-next": true, "mine": true, "27b": true,
		"35b-a3b": false, "other": false} {
		err := flashOnDisk(ctx, c, []string{name})
		if (err == nil) != ok {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && !strings.Contains(err.Error(), "sudo halos flash use "+name) {
			t.Errorf("%s: no command in %v", name, err)
		}
	}
}

// preview-use refuses weights that aren't downloaded and checked.
func TestPreviewOnDisk(t *testing.T) {
	c := daemonConfig(t)
	ctx := context.Background()
	write(t, c.Models+"/preview/flint-int4/halos.info", "name=flint-int4\nverified=pass\n")
	write(t, c.Models+"/preview/half/halos.info", "name=half\nverified=fail\n")
	for name, ok := range map[string]bool{"flint-int4": true, "half": false, "none": false} {
		err := previewOnDisk(ctx, c, []string{name})
		if (err == nil) != ok {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && !strings.Contains(err.Error(), "sudo halos preview pull "+name) {
			t.Errorf("%s: no command in %v", name, err)
		}
	}
}

// A change needs someone who logged in; the display's sign-in counts only from the kiosk's
// unit. The command then runs with the admin's login uid, and an audit record names them.
func TestDaemonNeedsLogin(t *testing.T) {
	c := daemonConfig(t)
	wrap := filepath.Join(t.TempDir(), "halos")
	write(t, wrap, "#!/bin/sh\n[ \"$1\" = _as-login ] || exit 9\necho \"login uid $2\"\nshift 2\nexec \"$@\"\n")
	os.Chmod(wrap, 0o755)
	c.Self = wrap
	var records []string
	kiosk := int32(0)
	d := &daemon{c: c, acts: actions(), allowed: func(uint32) bool { return true }, logf: func(string, ...any) {},
		needLogin: true, fromKiosk: func(pid int32) bool { return pid == kiosk && pid != 0 },
		auditf: func(m string) { records = append(records, m) }}
	ctx := context.Background()
	req := Request{Action: "power", Args: []string{"balanced"}}

	r := d.handle(ctx, peer{text: "uid 0, pid 7", pid: 7}, req)
	if r.OK || !strings.Contains(r.Error, "logged in") || len(records) != 0 {
		t.Errorf("no login: %+v %q", r, records)
	}
	req.For = "root" // a service saying it is the display
	if r = d.handle(ctx, peer{pid: 7}, req); r.OK {
		t.Errorf("for: from outside the kiosk: %+v", r)
	}
	kiosk = 7
	// Only a name that is an admin now: root isn't an account, and one removed or made
	// read-only since its sign-in is refused at once.
	if r = d.handle(ctx, peer{pid: 7}, req); r.OK || !strings.Contains(r.Error, "isn't an admin now") {
		t.Errorf("for: root: %+v", r)
	}
	fakeUsers(t, &d.c, usersGroup, usersPasswd, usersShadow)
	req.For = "ann"
	if r = d.handle(ctx, peer{pid: 7}, req); !r.OK || !strings.Contains(r.Output, "halos power balanced") {
		t.Errorf("for: from the kiosk: %+v", r)
	}
	req.For = ""
	r = d.handle(ctx, peer{pid: 8, user: "admin", loginUID: "1000"}, req)
	if !r.OK || !strings.Contains(r.Output, "login uid 1000\nhalos power balanced") {
		t.Errorf("a login: %+v", r)
	}
	if !strings.Contains(records[0], "acct="+hex.EncodeToString([]byte("ann"))) {
		t.Errorf("display record: %q", records[0])
	}
	want := "op=halosd-action acct=" + hex.EncodeToString([]byte("admin")) + " via=local cmd=" +
		hex.EncodeToString([]byte("power balanced")) + " res=requested"
	if len(records) != 2 || records[1] != want {
		t.Errorf("records: %q", records)
	}
	// Reads need no login.
	if r = d.handle(ctx, peer{pid: 9}, Request{Action: "list"}); !r.OK {
		t.Errorf("list: %+v", r)
	}
	// A laptop is named by its certificate and runs without a login uid.
	r = d.handle(ctx, peer{remote: true, role: "admin", user: "remote-lap"}, Request{Action: "power", Args: []string{"balanced"}})
	if !r.OK || strings.Contains(r.Output, "login uid") || !strings.Contains(records[len(records)-1], "via=laptop") {
		t.Errorf("laptop: %+v %q", r, records)
	}
}

func TestInUnit(t *testing.T) {
	if inUnit(0, "x.service") || inUnit(int32(os.Getpid()), "no-such-unit-here.service") {
		t.Error("inUnit")
	}
}

// render-config ignores a value left starting with a quote, so halosd refuses to write one.
func TestUnmatchedQuote(t *testing.T) {
	for v, want := range map[string]bool{`"1.0`: true, `'1.0`: true, `""1.0"`: true, `"'x'"`: true,
		`"1.0"`: false, `1.0"`: false, `say "hi"`: false, `'`: true, `""`: false} {
		if unmatchedQuote(v) != want {
			t.Errorf("%s: %v", v, !want)
		}
		var k *Kind
		if (k.check(v) != "") != want {
			t.Errorf("check %s: %q", v, k.check(v))
		}
	}
}

// The Settings screen's host lines map to halosd's actions; network is local only.
func TestHostRequests(t *testing.T) {
	for _, tc := range []struct {
		name, v string
		want    Request
		ok      bool
	}{
		{"Host name", "ai", Request{Action: "hostname", Args: []string{"ai"}}, true},
		{"Time zone", "UTC", Request{Action: "timezone", Args: []string{"UTC"}}, true},
		{"Network (IPv4)", "dhcp", Request{Action: "network-dhcp"}, true},
		{"Network (IPv4)", "static 192.168.1.20/24 192.168.1.1", Request{Action: "network-static", Args: []string{"192.168.1.20/24", "192.168.1.1", "-"}}, true},
		{"Network (IPv4)", "static 192.168.1.20/24 192.168.1.1 9.9.9.9", Request{Action: "network-static", Args: []string{"192.168.1.20/24", "192.168.1.1", "9.9.9.9"}}, true},
		{"Network (IPv4)", "static 192.168.1.20/24", Request{}, false},
		{"Update", "download", Request{Action: "upgrade"}, true},
		{"Restart the machine", "restart", Request{Action: "reboot"}, true},
		{"Undo the last update", "undo", Request{Action: "rollback"}, true},
		{"Restart the machine", "now", Request{}, false},
	} {
		got, ok := Setting{Name: tc.name}.request(tc.v)
		if ok != tc.ok || ok && (got.Action != tc.want.Action || strings.Join(got.Args, " ") != strings.Join(tc.want.Args, " ")) {
			t.Errorf("%s %q: %+v %v", tc.name, tc.v, got, ok)
		}
	}
	acts := actions()
	if !acts["reboot"].local || !acts["rollback"].local || acts["upgrade"].local {
		t.Error("restart and rollback must be local only (a laptop's certificate must not go back or restart), upgrade not")
	}
	if !acts["network-dhcp"].local || !acts["network-static"].local || !acts["hostname"].local || acts["timezone"].local {
		t.Error("network and the host name must be local only, the time zone not")
	}
	if a := acts["network-static"].argv(Config{Halos: "/usr/bin/halos"}, []string{"192.168.1.20/24", "192.168.1.1", "-"}); strings.Join(a, " ") !=
		"/usr/bin/halos network static 192.168.1.20/24 192.168.1.1 --yes" {
		t.Errorf("argv %q", a)
	}
}

// settings-save: the change set is checked before halos runs, passed on standard input, and the
// journal names what it touches, never a value.
func TestSettingsSave(t *testing.T) {
	c := daemonConfig(t)
	sock := filepath.Join(t.TempDir(), "api.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	d := &daemon{c: c, acts: actions(), allowed: func(uint32) bool { return true },
		logf: func(f string, a ...any) { log.WriteString(fmt.Sprintf(f, a...) + "\n") }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go d.serve(ctx, l, 0)
	ask := func(raw string) Response {
		t.Helper()
		cctx, ccancel := context.WithTimeout(ctx, 10*time.Second)
		defer ccancel()
		r, err := call(cctx, sock, Request{Action: "settings-save", Args: []string{raw}})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	s64 := strings.Repeat("a", 64)
	for raw, why := range map[string]string{
		`not json`:           "aren't readable",
		`{"env_sha256":"x"}`: "which halogen.env",
		`{"env_sha256":"` + s64 + `","set":{"HALOGEN_NOT_ALLOWED":"1"}}`:               "isn't an option",
		`{"env_sha256":"` + s64 + `","set":{"HALOGEN_ACCESS_LOG":"loud"}}`:             "isn't one of",
		`{"env_sha256":"` + s64 + `","set":{"HALOGEN_ACCESS_LOG":"all\nHALOGEN_X=1"}}`: "HALOGEN_ACCESS_LOG",
		`{"env_sha256":"` + s64 + `","flash":"../configs"}`:                            "isn't a checkpoint name",
		`{"env_sha256":"` + s64 + `","flash":"27b"}`:                                   "isn't a checkpoint name",
		`{"env_sha256":"` + s64 + `","drafter":{"my-ft":"/etc/passwd"}}`:               "plain names",
		`{"env_sha256":"` + s64 + `","profile_save":["../x"]}`:                         "saved settings",
	} {
		if r := ask(raw); r.OK || !strings.Contains(r.Error, why) {
			t.Errorf("%s: %+v", raw, r)
		}
	}
	r := ask(`{"env_sha256":"` + s64 + `","set":{"HALOGEN_ACCESS_LOG":"quiet","HALOGEN_MTP":null},"flash":"qwen3.8-27b","drafter":{"my-ft":"off"},"profile_save":["night"],"restart":true}`)
	if !r.OK || !strings.Contains(r.Output, "halos settings --apply") {
		t.Fatalf("save: %+v", r)
	}
	b, _ := os.ReadFile(filepath.Join(filepath.Dir(c.Halos), "applied"))
	if !strings.Contains(string(b), `"HALOGEN_ACCESS_LOG":"quiet"`) {
		t.Errorf("stdin: %q", b)
	}
	if lg := log.String(); strings.Contains(lg, "quiet") || !strings.Contains(lg, "HALOGEN_ACCESS_LOG HALOGEN_MTP") ||
		!strings.Contains(lg, "flash=qwen3.8-27b") || !strings.Contains(lg, "save:night") {
		t.Errorf("journal: %q", lg)
	}
}

// A restart ends halosd too, often before it answers: the console says it is restarting, not
// that it failed; a refusal (a download) still reads as one. Update and Undo read bootc again.
func TestAppliedReboot(t *testing.T) {
	m := newModel(context.Background(), daemonConfig(t))
	reboot := Request{Action: "reboot"}
	m.applied(applyMsg{"Restart the machine", reboot, Response{}, fmt.Errorf("halosd closed the connection")})
	if !strings.HasPrefix(m.notice, "Restarting") {
		t.Fatalf("closed connection: %q", m.notice)
	}
	m.applied(applyMsg{"Restart the machine", reboot, Response{Output: "Restarting now.\nhalos: systemctl reboot failed: signal: terminated"}, nil})
	if !strings.HasPrefix(m.notice, "Restarting") {
		t.Fatalf("killed child: %q", m.notice)
	}
	m.applied(applyMsg{"Restart the machine", reboot, Response{Error: "exit status 1", Output: "halos: not restarting: Halogen is downloading models"}, nil})
	if !strings.HasPrefix(m.notice, "Not applied") {
		t.Fatalf("refusal: %q", m.notice)
	}
	if m.applied(applyMsg{"Undo the last update", Request{Action: "rollback"}, Response{OK: true}, nil}) == nil {
		t.Fatal("no reread after a rollback")
	}
}
