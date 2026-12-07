package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestClean(t *testing.T) {
	in := "ok\x1b]52;c;ZWNobw==\x07 \x9b2J\ttab\u202ertl\xff\u200b\ufeff\u00ad\u2028 end ✓ 日本"
	got := clean(in)
	if got != "ok]52;c;ZWNobw== 2J tabrtl end ✓ 日本" {
		t.Fatalf("clean: %q", got)
	}
	if cut("abcdef", 4) != "abc…" || cut("ab", 4) != "ab" {
		t.Fatal("cut")
	}
}

func write(t *testing.T, path, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestEachLine(t *testing.T) {
	long := strings.Repeat("x", 3<<20)
	var got []string
	eachLine(strings.NewReader("a\n"+long+"\nb\n\nc"), 1<<20, func(b []byte) { got = append(got, string(b)) })
	if strings.Join(got, ",") != "a,b,,c" {
		t.Fatalf("%d lines: %.40q", len(got), got)
	}
}

func TestHTTPNoRedirect(t *testing.T) {
	hit := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusFound)
	}))
	defer srv.Close()
	var v any
	if err := getJSON(context.Background(), srv.URL, &v); err == nil || hit {
		t.Fatalf("a redirect was followed: %v %v", err, hit)
	}
}

// A command that leaves a child holding its output still ends at its time limit.
func TestCommandLimit(t *testing.T) {
	d := t.TempDir()
	write(t, d+"/slow", "#!/bin/sh\nsleep 600 &\nsleep 600\n")
	os.Chmod(d+"/slow", 0o755)
	start := time.Now()
	var v any
	if err := runJSON(context.Background(), 500*time.Millisecond, &v, d+"/slow"); err == nil {
		t.Fatal("no error")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("took %v", time.Since(start))
	}
}

func TestProcAndSys(t *testing.T) {
	d := t.TempDir()
	write(t, d+"/proc/stat", "cpu  100 0 100 700 100 0 0 0 0 0\ncpu0 1 2 3\n")
	write(t, d+"/proc/meminfo", "MemTotal:       131072000 kB\nMemFree: 1 kB\nMemAvailable:    65536000 kB\n")
	write(t, d+"/proc/loadavg", "1.50 0.75 0.25 2/300 4000\n")
	write(t, d+"/proc/uptime", "90061.5 100.0\n")
	card := d + "/sys/class/drm/card1/device"
	write(t, card+"/vendor", "0x1002\n")
	write(t, card+"/gpu_busy_percent", "42\n")
	write(t, card+"/mem_info_gtt_used", "1073741824\n")
	write(t, card+"/mem_info_gtt_total", "4294967296\n")
	write(t, card+"/hwmon/hwmon3/temp1_input", "51000\n")
	write(t, card+"/hwmon/hwmon3/power1_average", "85000000\n")
	write(t, d+"/sys/class/drm/card0/device/vendor", "0x8086\n")
	write(t, d+"/sys/class/hwmon/hwmon1/name", "k10temp\n")
	write(t, d+"/sys/class/hwmon/hwmon1/temp1_input", "63500\n")
	write(t, d+"/dev/accel/accel0", "")

	a, err := readCPU(d + "/proc")
	if err != nil || a.Total != 1000 || a.Busy != 200 {
		t.Fatalf("cpu %+v %v", a, err)
	}
	if p := cpuPercent(CPUTimes{0, 0}, a); p != 20 {
		t.Fatalf("cpu%% %v", p)
	}
	m, _ := readMem(d + "/proc")
	if m.Total != 131072000*1024 || m.Available != 65536000*1024 {
		t.Fatalf("mem %+v", m)
	}
	if readLoad(d+"/proc") != "1.50 0.75 0.25" || readUptime(d+"/proc") != 90061*time.Second {
		t.Fatal("load or uptime")
	}
	g := readGPU(d + "/sys")
	if !g.Found || g.Busy != 42 || g.GTTTotal != 4<<30 || g.TempMilli != 51000 || g.PowerMicro != 85e6 {
		t.Fatalf("gpu %+v", g)
	}
	if v, ok := readCPUTemp(d + "/sys"); !ok || v != 63500 {
		t.Fatal("cpu temp")
	}
	if !npuPresent(d+"/dev") || npuPresent(d+"/nodev") {
		t.Fatal("npu")
	}
	if len(readDisks([]Volume{{"a", d}, {"same", d}, {"gone", d + "/missing"}})) != 1 {
		t.Fatal("disks: one file system, once")
	}
}

func TestParseJournal(t *testing.T) {
	l, ok := parseJournal([]byte(`{"__REALTIME_TIMESTAMP":"1700000000000000","PRIORITY":"4","_UID":"970","_SYSTEMD_USER_UNIT":"halogen.service","MESSAGE":"slow\u001b[2J start\nsecond line"}`))
	if !ok || l.Priority != 4 || l.Unit != "970/halogen" || l.Text != "slow[2J start" || l.Time.Unix() != 1700000000 {
		t.Fatalf("%+v", l)
	}
	// A message that isn't UTF-8 comes as an array of bytes.
	l, ok = parseJournal([]byte(`{"MESSAGE":[104,105,27,255],"_SYSTEMD_UNIT":"halos-proxy.service"}`))
	if !ok || l.Text != "hi" || l.Unit != "halos-proxy" || l.Priority != 6 {
		t.Fatalf("%+v", l)
	}
	// A name a process gave itself is bracketed, so it can't pass for a unit.
	l, _ = parseJournal([]byte(`{"MESSAGE":"x","SYSLOG_IDENTIFIER":"sshd"}`))
	if l.Unit != "[sshd]" {
		t.Fatalf("%+v", l)
	}
	if _, ok := parseJournal([]byte("not json")); ok {
		t.Fatal("took a broken line")
	}
}

func TestParseCheck(t *testing.T) {
	c, ok := parseCheck([]byte(`{"type":"check","status":"WARN","name":"gpu\u001b]0;x\u0007","message":"hot"}`))
	if !ok || c.Status != "WARN" || c.Name != "gpu]0;x" || c.Message != "hot" {
		t.Fatalf("%+v", c)
	}
	if _, ok := parseCheck([]byte(`{"status":"PASS"}`)); ok {
		t.Fatal("a line without a type")
	}
}

// The commands and the dashboard, faked: the real halosctl, halogenctl and selftest JSON shapes.
func fakeConfig(t *testing.T) Config {
	d := t.TempDir()
	bin := func(name, body string) string {
		p := filepath.Join(d, name)
		write(t, p, "#!/bin/sh\n"+body+"\n")
		os.Chmod(p, 0o755)
		return p
	}
	c := defaultConfig()
	c.Proc, c.Sys, c.Dev = d+"/proc", d+"/sys", d+"/dev"
	c.Halosctl = bin("halosctl", `[ "$*" = "version --json" ] || exit 2
echo '{"release":"0.22.2-1-alpha","edition":"npu","kernel":"fedora","channel":"alpha","halogen":{"version":"0.22.2","image":"x"},"signatures_checked":true,"rollback_queued":false,"booted":{"ref":"ghcr.io/n4berius/halos-flash:alpha","version":"0.22.2-1-alpha","digest":"sha256:a","built":"t"},"staged":{"ref":"ghcr.io/n4berius/halos-flash:alpha","version":"0.22.2-2-alpha","digest":"sha256:b","built":"t"},"rollback":null}'`)
	c.Halogenct = bin("halogenctl", `case "$*" in
"status --json") echo '{"halogen":{"state":"active","fetch":"inactive"},"flash":{"saved":"auto","chosen":"official","served":"official","by_memory":true,"fallback_reason":null,"needs_27b_download":false},"memory_gib":124,"model_id":"halogen-qwen3.8-flash-next","model_id_set":false,"api_key":"on","duplicate_settings":[]}' ;;
"selftest --json") echo '{"type":"header","edition":"npu","halogen":"0.22.2","kernel":"7.3","board":"AMD board","bios":"1.0"}'
  echo 'stray text the selftest printed'
  echo '{"type":"check","status":"PASS","name":"gpu","message":"found"}'
  echo '{"type":"check","status":"WARN","name":"power-profile","message":"balanced, not performance"}'
  echo '{"type":"summary","passed":1,"warnings":1,"failed":0,"skipped":0}' ;;
*) exit 2 ;; esac`)
	c.Endpoint = bin("endpoint", "echo freyja.lan")
	c.Journal = bin("journalctl", `echo '{"__REALTIME_TIMESTAMP":"1700000000000000","PRIORITY":"6","_SYSTEMD_USER_UNIT":"halogen.service","MESSAGE":"listening on :8731"}'`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/snapshot" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"info":{"model":"halogen-qwen3.8-flash-next","slots":8},"latest":{"t":1,"status":"up","busy_slots":2,"queued":0,"kv_use":0.31,"throughput":61.4,"prefill_throughput":1876,"requests_per_min":4.5,"prompt_cache_hit_rate":0.82,"draft_acceptance":0.64}}`))
	}))
	t.Cleanup(srv.Close)
	c.Dashboard = srv.URL + "/api/snapshot"
	c.Health = "http://127.0.0.1:1/none"
	write(t, d+"/proc/stat", "cpu  100 0 100 700 100 0 0 0 0 0\n")
	write(t, d+"/proc/meminfo", "MemTotal:       131072000 kB\nMemAvailable:    45536000 kB\n")
	write(t, d+"/proc/loadavg", "3.10 2.75 2.25 2/300 4000\n")
	write(t, d+"/proc/uptime", "290061.5 100.0\n")
	card := d + "/sys/class/drm/card1/device"
	write(t, card+"/vendor", "0x1002\n")
	write(t, card+"/gpu_busy_percent", "87\n")
	write(t, card+"/mem_info_gtt_used", "88046829568\n")
	write(t, card+"/mem_info_gtt_total", "120259084288\n")
	write(t, card+"/hwmon/hwmon3/temp1_input", "71000\n")
	write(t, card+"/hwmon/hwmon3/power1_average", "84000000\n")
	write(t, d+"/sys/class/hwmon/hwmon1/name", "k10temp\n")
	write(t, d+"/sys/class/hwmon/hwmon1/temp1_input", "68500\n")
	write(t, d+"/sys/firmware/acpi/platform_profile", "performance\n")
	write(t, d+"/dev/accel/accel0", "")
	c.Volumes = []Volume{{"var", d}}
	return c
}

var sgrOnly = regexp.MustCompile(`\x1b\[[0-9;:]*m`)

// checkFrame: every line fits the window and the only escapes are colours.
func checkFrame(t *testing.T, s string, w, h int) {
	t.Helper()
	lines := strings.Split(s, "\n")
	if len(lines) > h {
		t.Fatalf("%d lines in a %d-line window", len(lines), h)
	}
	for i, l := range lines {
		if lw := ansi.StringWidth(l); lw > w {
			t.Fatalf("line %d is %d cells wide in a %d-cell window: %q", i, lw, w, l)
		}
		rest := sgrOnly.ReplaceAllString(l, "")
		if strings.ContainsAny(rest, "\x1b\x07\x9b\r") {
			t.Fatalf("line %d has a control character: %q", i, l)
		}
	}
}

func drive(t *testing.T, m *model, msgs ...tea.Msg) {
	t.Helper()
	for _, msg := range msgs {
		m.Update(msg)
	}
}

// run runs a command and feeds its message back, like the Bubble Tea loop (one level deep).
func run(m *model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	msg := cmd()
	if b, ok := msg.(tea.BatchMsg); ok {
		for _, c := range b {
			run(m, c)
		}
		return
	}
	m.Update(msg)
}

func TestConsole(t *testing.T) {
	cfg := fakeConfig(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newModel(ctx, cfg)
	m.now = func() time.Time { return time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC) }
	for i := 0; i < 60; i++ {
		v := float64(30 + (i*37)%40)
		m.genHist, m.prefHist, m.gpuHist = push(m.genHist, v), push(m.prefHist, v*30), push(m.gpuHist, v+20)
	}
	run(m, m.readSys())
	run(m, m.readHal())
	run(m, m.readOS())
	m.Update(logMsg{m.logCh, LogLine{Time: time.Unix(1700000000, 0), Unit: "halogen", Priority: 3, Text: "boom\x1b[2J"}, false})
	l1 := LogLine{Time: time.Unix(1700000000, 0), Unit: "halogen", Priority: 6, Text: "ready"}
	ch := make(chan LogLine)
	m.logCh = ch
	m.Update(logMsg{ch, l1, true})

	m.hal.Flash.Served = "official\x1b]52;c;eA==\x07"
	if out := m.render(); strings.Contains(out, "\x1b]52") {
		t.Fatal("an escape in the served name reached the screen")
	}
	m.hal.Flash.Served = "official"
	if m.hal.Halogen.State != "active" || m.osInfo.Release != "0.22.2-1-alpha" || m.endpoint != "freyja.lan" {
		t.Fatalf("sources: %+v %+v %q %q %q", m.hal, m.osInfo, m.endpoint, m.halErr, m.osErr)
	}
	for _, size := range [][2]int{{140, 45}, {100, 30}, {80, 24}, {60, 20}} {
		drive(t, m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for s := 0; s < screens; s++ {
			m.screen = s
			out := m.render()
			checkFrame(t, out, size[0], size[1])
			if s == screenOverview {
				plain := ansi.Strip(out)
				for _, want := range []string{"0.22.2-1-alpha", "official", "halogen-qwen3.8-flash-next", "staged", "freyja.lan", "ready", "61.4 tok/s", "87%", "performance"} {
					if !strings.Contains(plain, want) && size[0] >= 100 {
						t.Fatalf("overview at %v lacks %q:\n%s", size, want, plain)
					}
				}
			}
		}
	}
	// The selftest, streamed; stray output is skipped.
	m.screen = screenHealth
	m.Update(m.key("r")())
	for m.running {
		m.Update(waitCheck(m.stCh, m.stDone)())
	}
	if m.running {
		t.Fatal("still running after the selftest ended")
	}
	if len(m.checks) != 2 || m.summary == nil || m.summary.Warnings != 1 || m.header.Board != "AMD board" {
		t.Fatalf("selftest: %+v %+v", m.checks, m.summary)
	}
	m.key("f")
	if len(m.shownChecks()) != 1 {
		t.Fatal("problems only")
	}
	plain := ansi.Strip(m.render())
	if !strings.Contains(plain, "1 warnings") || !strings.Contains(plain, "balanced, not performance") {
		t.Fatalf("health:\n%s", plain)
	}
	if os.Getenv("HALOS_CONSOLE_PREVIEW") != "" {
		drive(t, m, tea.WindowSizeMsg{Width: 140, Height: 42})
		m.problems = false
		for s, name := range []string{"overview", "logs", "health"} {
			m.screen = s
			os.WriteFile(filepath.Join(os.Getenv("HALOS_CONSOLE_PREVIEW"), name+".ans"), []byte(m.render()), 0o644)
		}
	}
	_ = lipgloss.Width
}
