package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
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
	if healthUp(context.Background(), Config{Health: srv.URL}) || hit {
		t.Fatalf("a redirect was followed: %v", hit)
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
	// One device mounted three times (its top folder wins over binds of subfolders), a second
	// device with a space in its path, and what isn't on a block device.
	os.MkdirAll(d+"/a b/c", 0o755)
	write(t, d+"/mountinfo", strings.Join([]string{
		"1 0 0:30 / / ro - composefs composefs ro",
		"2 1 253:0 /ostree/deploy/default/etc " + d + "/etc rw - xfs /dev/mapper/halos-root rw",
		"3 1 253:0 / " + d + " rw shared:1 - xfs /dev/mapper/halos-root rw",
		"4 1 253:0 /x /a rw - xfs /dev/mapper/halos-root rw",
		`5 1 259:2 / ` + d + `/a\040b rw - vfat /dev/nvme0n1p1 rw`,
		"6 1 0:5 / /dev/shm rw - tmpfs tmpfs rw",
		"7 1 0:50 / /mnt/nas rw - nfs4 nas:/x rw",
		"8 1 0:60 / " + d + "/a\\040b/c rw - fuse.x /dev/sda1 rw",
		"broken line",
	}, "\n")+"\n")
	ds := readDisks(d + "/mountinfo")
	if len(ds) != 2 || ds[0].Mount != d || ds[0].Device != "halos-root" || ds[0].FSType != "xfs" ||
		ds[1].Mount != d+"/a b" || ds[1].Device != "nvme0n1p1" {
		t.Fatalf("disks: %+v", ds)
	}
	if readDisks(d+"/none") != nil {
		t.Fatal("no mount table")
	}
}

// A listener on the dashboard's port that isn't the dashboard: hostile numbers and long
// lists must neither crash the console nor make it draw (or allocate) without bound.
func TestHostileSnapshot(t *testing.T) {
	for _, body := range []string{
		`{"info":{"slots":4},"latest":{"busy_slots":-1e18,"kv_used":-5,"kv_reserved":1e300}}`,
		`{"info":{"slots":18446744073709551615,"kv_pool":18446744073709551615,"prompt_cache_cap_mb":1e300},
		  "cache":{"entries":-1e15,"max_entries":1e300,"bytes":1e308,"pool":{"positions":1e300,"used":-1,"busy_regions":-1e15,"held_regions":1e15}},
		  "latest":{"busy_slots":1e300,"queued":-1,"kv_use":-3,"cache_disk_enabled":1,"cache_disk_budget":1e-300,"cache_disk_bytes":1e300}}`,
		`{"info":{"slots":2,"npu":{"status":"ok","models":[` + strings.Repeat(`"x",`, 5000) + `"y"]}},"latest":{}}`,
	} {
		var s Snapshot
		if err := json.Unmarshal([]byte(body), &s); err != nil {
			t.Fatal(err)
		}
		s.sanitize()
		if s.Info.NPU != nil && len(s.Info.NPU.Models) > maxList {
			t.Fatal("NPU list not cut")
		}
		m := newModel(context.Background(), defaultConfig())
		m.snap = s
		for _, size := range [][2]int{{140, 45}, {80, 24}} {
			m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			for sc := 0; sc < screens; sc++ {
				m.screen = sc
				out := m.render()
				checkFrame(t, out, size[0], size[1])
			}
		}
	}
	if bar(math.NaN(), 10) == "" || cells(sGood, "x", 1<<40) == "" {
		t.Fatal("bar or cells")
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

// The dashboard's /api/snapshot in its real shape (docs/collector-api.md at the pinned commit),
// with escapes in strings Halogen writes.
const fakeSnapshot = `{"info":{"halogen_url":"http://127.0.0.1:18731","model":"halogen-qwen3.8-flash-next","version_api":"0.22.2","version_engine":"0.22.2",
"slots":8,"slot_ctx":262144,"kv_pool":1048576,"drafter_default":"mtp","prompt_cache_cap_mb":110,"engine_responds":true,"engine_probe_s":0.2,
"npu":{"status":"ok","models":["d3-lite","lfm3-1.7b","ovisocr3\u001b[2J"],"loaded":["d3-lite"],"queued":1,"passes":5230,"contexts":2},
"uptime_since":1700000000000,"last_scrape_ok":1700000001000},
"cache":{"t":1,"entries":9,"max_entries":24,"bytes":1047506868,"hits":40,"misses":7,"evicted":2,"refused":0,"hit_rate":0.85,"token_hit_rate":0.91,
"prompt_tokens_saved":812345,"pool":{"positions":1048576,"used":325000,"busy_regions":2,"held_regions":7,"waiting_for_room":0,"relocated":0}},
"latest":{"t":1,"status":"up","busy_slots":2,"queued":1,"kv_used":325000,"kv_reserved":420000,"kv_use":0.31,"gen_speed":44.2,"throughput":61.4,
"prefill_speed":1876,"prefill_throughput":1876,"requests_per_min":4.5,"mean_service_time":12.5,"prompt_cache_hit_rate":0.82,"draft_acceptance":0.64,
"busy_for":3.2,"kv_waiting":0,"cache_entries":9,"cache_bytes":1047506868,"cache_stats_age":2,"cache_disk_enabled":1,"cache_disk_bytes":4.5e9,
"cache_disk_budget":68719476736,"cache_lookup_hit_rate":0.8,"totals":{"requests":1234,"prompt_tokens":5.6e6,"predicted_tokens":7.8e5,"cached_tokens":1,
"draft_tokens":1,"draft_accepted":1,"structured_requests":0,"cache_hits":40,"cache_misses":7,"cache_evicted":2,"cache_rewrites":3,"cache_disk_hits":11,"cache_disk_cut_backs":1}},
"events":[{"t":1700000000000,"kind":"restart"},{"t":1700000100000,"kind":"status_change","from":"up","to":"degraded","detail":"NPU engine_stalled\u001b]0;x\u0007"}]}`

// The commands and the dashboard, faked: bootc's and the selftest's real JSON shapes.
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
	c.Bootc = bin("bootc", `[ "$*" = "status --format=json --format-version=1" ] || exit 2
echo '{"spec":{"image":{"image":"ghcr.io/n4berius/halos-flash:alpha","signature":"containerPolicy"}},"status":{"rollbackQueued":false,
"booted":{"image":{"image":{"image":"ghcr.io/n4berius/halos-flash:alpha"},"version":"0.22.2-1-alpha","imageDigest":"sha256:a","timestamp":"t"}},
"staged":{"image":{"image":{"image":"ghcr.io/n4berius/halos-flash:alpha"},"version":"0.22.2-2-alpha\u001b[2J","imageDigest":"sha256:b","timestamp":"t"}},"rollback":null}}'`)
	c.Systemctl = bin("systemctl", `[ "$XDG_RUNTIME_DIR" = /run/user/0 ] || exit 9
case "$*" in
"--user is-active halogen.service") echo active ;;
"--user is-active halogen-fetch.service") echo inactive; exit 3 ;;
"is-active "*|"is-enabled "*) echo inactive; exit 3 ;;
*) exit 2 ;; esac`)
	c.Self = bin("halos", `[ "$1" = _read ] || exit 2
[ $# = 3 ] && exec head -c "$3" -- "$2"
exec cat -- "$2"`)
	c.HalogenUID = -1
	c.Loginctl = ""
	c.Getent = bin("getent", `case "$1" in passwd) echo root:x:0:0::/root:/bin/bash ;; *) exit 2 ;; esac`)
	c.Release, c.Configs, c.Models, c.Etc, c.Usr, c.VarLib = d+"/release.env", d+"/configs", d+"/models", d+"/etc", d+"/usr", d+"/varlib"
	write(t, c.Release, "HALOS_RELEASE=0.22.2-1-alpha\nHALOGEN_VARIANT=npu\nHALOGEN_VERSION=0.22.2\nHALOGEN_IMAGE=\"x\"\n")
	write(t, c.Configs+"/halogen.env", "HALOGEN_SLOTS=8\n#HALOGEN_MTP=1\nHALOGEN_SLOTS=4\nHALOGEN_X=1\nHALOGEN_X=2\nHALOGEN_ACCESS_LOG=all\n")
	write(t, c.Etc+"/ups/upsmon.conf", "# halOS: written by sudo halos ups on (halOS).\nMONITOR ups@nas.lan:3493 1 upsmon s3cr3t-pw secondary\n")
	write(t, c.Etc+"/halos/https.env", "HALOS_HTTPS=self-signed\nHALOS_HTTPS_NAMES=freyja.lan\n")
	write(t, c.Etc+"/halos/platform-profile", "balanced\n")
	write(t, d+"/sys/firmware/acpi/platform_profile_choices", "low-power cool balanced performance\n")
	write(t, c.VarLib+"/tang-unlock.keys", "http://tang.lan abcdefghijklmnopqrstuvwxyzabcdefghijklmnopq\n")
	write(t, c.Usr+"/options.allowed", "HALOGEN_SLOTS\nHALOGEN_MTP\nHALOGEN_KV_SLOTS\nHALOGEN_ACCESS_LOG\n")
	for from, to := range map[string]string{"../../variants/npu/usr/share/halogen/halogen.env.default": "halogen.env.default",
		"../../files/usr/share/halogen/option-kinds": "option-kinds", "../../files/usr/share/halogen/locked.env": "locked.env",
		"../../files/usr/share/halogen/flash-catalog": "flash-catalog", "../../files/usr/share/halogen/npu-models.list": "npu-models.list",
		"../../files/usr/share/halogen/preview-catalog": "preview-catalog"} {
		write(t, filepath.Join(c.Usr, to), repoFile(t, from))
	}
	// halos settings --state: what is on the machine (setupstate.go), as fakeSetupState says.
	env, _ := os.ReadFile(c.Configs + "/halogen.env")
	st := fakeSetupState(string(env))
	sb0, _ := json.Marshal(st)
	write(t, d+"/state.json", string(sb0))
	c.Halos = bin("halos-cmd", `case "$*" in
"settings --state") cat `+d+`/state.json ;;
"selftest --json") echo '{"type":"header","edition":"npu","halogen":"0.22.2","kernel":"7.3","board":"AMD board","bios":"1.0"}'
  echo 'stray text the selftest printed'
  echo '{"type":"check","status":"PASS","name":"gpu","message":"found"}'
  echo '{"type":"check","status":"WARN","name":"power-profile","message":"balanced, not performance"}'
  echo '{"type":"summary","passed":1,"warnings":1,"failed":0,"skipped":0}' ;;
*) exit 2 ;; esac`)
	c.Endpoint = bin("endpoint", "echo freyja.lan")
	c.Journal = bin("journalctl", `echo '{"__REALTIME_TIMESTAMP":"1700000000000000","PRIORITY":"6","_SYSTEMD_USER_UNIT":"halogen.service","MESSAGE":"listening on :8731"}'`)
	// halos-engine.service's snapshot.json: the snapshot, the sparklines' last minutes, when written.
	var snap map[string]any
	if err := json.Unmarshal([]byte(fakeSnapshot), &snap); err != nil {
		t.Fatal(err)
	}
	snap["written"] = time.Now().UnixMilli()
	snap["recent_step_s"] = 2
	snap["recent"] = map[string]any{"gen_speed": []any{40, nil, 44, 99}, "throughput": []any{10, 20, 30, 40}, "kv_use": []any{0.1, 0.2, 0.3, 0.4}}
	sb, _ := json.Marshal(snap)
	c.Engine, c.EngineHist = d+"/engine/snapshot.json", d+"/engine-hist"
	write(t, c.Engine, string(sb))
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
	write(t, d+"/mountinfo", "3 1 253:3 / "+d+" rw - xfs /dev/mapper/halos-models rw\n")
	c.Mounts = d + "/mountinfo"
	c.History = d + "/history"
	return c
}

var sgrOnly = regexp.MustCompile(`\x1b\[[0-9;:]*m`)

// checkFrame: every line fits the window and the only escapes are colours.
// fakeSetupState: a machine with the official checkpoint and Qwen3.8-27B on disk, a fine-tune of
// its own with a draft head of its repository's, an NPU checkpoint of its own and saved settings.
func fakeSetupState(env string) setupState {
	return setupState{Running: true, Chosen: "official", Saved: "auto",
		Flash: []setupFlash{{Name: "my-ft", Verified: "pass", Family: "flash-next", Drafters: []string{"my-ft-drafter.hgn"}},
			{Name: "qwen3.8-27b", Verified: "pass", Family: "27b", Drafters: []string{}},
			{Name: "half-done", Verified: "none", Family: "flash-next", Drafters: []string{}}},
		Listed:    []setupListed{{"official", true}, {"qwen3.8-27b", true}},
		PullReady: true, PullTokenizer: true, Drafter: [][2]string{{"my-ft", "off"}},
		NPUDownloaded: []string{"decider-4b"}, Own: []string{"custom/OvisOCR3"},
		Previews: []setupListed{{"inkling-2-mini", false}, {"flint-v1.1-int4", true}},
		Env:      env, EnvSum: sum(env),
		Profiles: map[string]string{"daily": "HALOGEN_KV_SLOTS=6\nHALOGEN_NPU_MODELS=decider-4b,d3-lite\n#halos flash=qwen3.8-27b\n"}}
}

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
	// The machine's own name, not the test host's: a long one (a self-hosted runner's full name)
	// leaves no room in the title bar for the address the test looks for.
	m.host = "box"
	m.now = func() time.Time { return time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC) }
	for i := 0; i < 60; i++ {
		v := float64(30 + (i*37)%40)
		m.gpuHist = push(m.gpuHist, v+20)
	}
	run(m, m.readSeries())
	if h := m.hist["gen_speed"]; len(h) != 4 || !math.IsNaN(h[1]) || h[2] != 44 || h[3] != 99 {
		t.Fatalf("series: %v", m.hist)
	}
	run(m, m.readSys())
	run(m, m.readSys()) // the same sample again adds nothing
	if h := m.hist["throughput"]; len(h) != 5 || h[4] != 61.4 {
		t.Fatalf("history: %v", h)
	}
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
	if m.hal.Halogen.State != "active" || m.hal.Halogen.Fetch != "inactive" || m.osInfo.Release != "0.22.2-1-alpha" || m.endpoint != "freyja.lan" ||
		m.osInfo.Channel == nil || *m.osInfo.Channel != "alpha" || !m.osInfo.SignaturesChecked || m.osInfo.Staged == nil ||
		m.osInfo.Staged.Version != "0.22.2-2-alpha[2J" || !m.hal.Flash.ByMemory || m.hal.Flash.Served != "official" ||
		strings.Join(m.hal.Duplicates, " ") != "HALOGEN_SLOTS" || m.hal.APIKey != "on" {
		t.Fatalf("sources: %+v %+v %q %q %q", m.hal, m.osInfo, m.endpoint, m.halErr, m.osErr)
	}
	for _, size := range [][2]int{{140, 45}, {100, 30}, {80, 24}, {60, 20}} {
		drive(t, m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for s := 0; s < screens; s++ {
			m.screen = s
			out := m.render()
			checkFrame(t, out, size[0], size[1])
			if s == screenEngine && size[1] >= 45 {
				plain := ansi.Strip(out)
				for _, want := range []string{"44.2 tok/s", "2 of 8 busy", "1 queued", "used 325.0K", "reserved 420.0K", "2 decoding, 7 held",
					"9 of 24 entries", "85% requests", "d3-lite", "loaded", "lfm3-1.7b", "Restart", "Status up to degraded", "4.2 GiB", "1234 requests"} {
					if !strings.Contains(plain, want) {
						t.Fatalf("engine at %v lacks %q:\n%s", size, want, plain)
					}
				}
				if strings.Contains(out, "\x1b[2J") || strings.Contains(out, "\x1b]0") {
					t.Fatal("an escape from the dashboard reached the screen")
				}
			}
			if s == screenEngine && size[1] < 45 {
				m.key("end")
				m.key("pgdown")
				m.key("pgdown")
				m.key("pgdown")
				if out := ansi.Strip(m.render()); !strings.Contains(out, "NPU") || m.off[screenEngine] == 0 || !strings.Contains(out, "Restart") {
					t.Fatalf("engine at %v doesn't scroll to the NPU panel:\n%s", size, out)
				}
				m.key("home")
			}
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
	// Ten volumes, as the guided install makes: at 100×30 they go in two columns and the
	// models volume is on screen, or at least reachable by scrolling.
	g := uint64(1 << 30)
	m.disks = nil
	for _, p := range []string{"/boot", "/boot/efi", "/sysroot", "/var", "/var/home", "/var/log", "/var/log/audit",
		"/var/srv/configs", "/var/srv/logs", "/var/srv/models"} {
		m.disks = append(m.disks, Disk{p, "halos-x", "xfs", g, 4 * g})
	}
	drive(t, m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.screen = screenOverview
	m.key("end")
	if out := ansi.Strip(m.render()); !strings.Contains(out, "/var/srv/models") {
		t.Fatalf("models volume out of reach:\n%s", out)
	}
	m.key("home")
	// The selftest, streamed; stray output is skipped.
	m.screen = screenHealth
	m.key("t") // from the history to the selftest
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
		g := uint64(1 << 30)
		m.disks = []Disk{{"/boot", "nvme0n1p2", "ext4", g / 4, 2 * g}, {"/boot/efi", "nvme0n1p1", "vfat", g / 50, g},
			{"/sysroot", "halos-root", "xfs", 18 * g, 70 * g}, {"/var", "halos-var", "xfs", 9 * g, 40 * g},
			{"/var/home", "halos-home", "xfs", g, 20 * g}, {"/var/log", "halos-log", "xfs", 3 * g, 8 * g},
			{"/var/log/audit", "halos-audit", "xfs", g / 2, 2 * g}, {"/var/srv/configs", "halos-configs", "xfs", g / 10, 4 * g},
			{"/var/srv/logs", "halos-logs", "xfs", g / 5, 4 * g}, {"/var/srv/models", "halos-models", "xfs", 410 * g, 1700 * g}}
		m.problems = false
		for s, name := range []string{"overview", "engine", "logs", "health"} {
			m.screen = s
			os.WriteFile(filepath.Join(os.Getenv("HALOS_CONSOLE_PREVIEW"), name+".ans"), []byte(m.render()), 0o644)
		}
	}
	_ = lipgloss.Width
}

func TestNative(t *testing.T) {
	d := t.TempDir()
	write(t, d+"/f", "abc")
	os.Symlink(d+"/f", d+"/link")
	syscall.Mkfifo(d+"/fifo", 0o600)
	var b strings.Builder
	os.Symlink(d, d+"/dirlink")
	if readStep(d+"/f", readLimit, &b) != 0 || b.String() != "abc" {
		t.Fatal("plain file")
	}
	b.Reset()
	if readStep(d+"/f", 2, &b) != 0 || b.String() != "ab" {
		t.Fatal("plain file")
	}
	for _, p := range []string{d + "/link", d + "/fifo", d, d + "/none", d + "/dirlink/f", "f"} {
		start := time.Now()
		if readStep(p, readLimit, &b) == 0 || time.Since(start) > time.Second {
			t.Fatalf("%s was read", p)
		}
	}
	for ref, want := range map[string]string{"ghcr.io/n4berius/halos-flash:rc-no-npu": "rc", "ghcr.io/x/halos-flash:latest": "stable",
		"ghcr.io/x/halos-flash@sha256:abc": "", "ghcr.io/x/halos-flash:0.22.2-1-alpha": "", "localhost:5000/halos-flash": "", "ghcr.io/x/halos-flash:linux-next-no-npu": "linux-next"} {
		if got := channelName(ref); got != want {
			t.Fatalf("channelName(%s) = %q", ref, got)
		}
	}
	set, com, dups := envLines("HALOGEN_Q=\"x y\"\nHALOGEN_A=1\n # HALOGEN_B=2\nHALOGEN_A=3\nPATH=/x\nhalogen_c=1\nHALOGEN_D=\x1b[2Jx\n")
	if set["HALOGEN_A"] != "3" || !com["HALOGEN_B"] || len(dups) != 1 || set["PATH"] != "" || set["HALOGEN_D"] != "[2Jx" || set["HALOGEN_Q"] != "x y" {
		t.Fatalf("envLines: %v %v %v", set, com, dups)
	}
	// A chosen checkpoint that isn't verified (or isn't there) is served as the official one.
	c := fakeConfig(t)
	ctx := context.Background()
	write(t, c.Configs+"/flash-checkpoint", "mine\n")
	write(t, c.Models+"/flash/mine/halos.info", "verified=pass\nverified=fail\n")
	h, err := readHalogen(ctx, c)
	if err != nil || h.Flash.Served != "official" || h.Flash.FallbackReason == nil || !strings.Contains(*h.Flash.FallbackReason, "not verified") {
		t.Fatalf("unverified: %+v %v", h.Flash, err)
	}
	write(t, c.Models+"/flash/mine/halos.info", "verified=pass\ncheckpoint=model.hgn\n")
	if h, _ = readHalogen(ctx, c); h.Flash.Served != "official" || !strings.Contains(*h.Flash.FallbackReason, "file is missing") {
		t.Fatalf("no file: %+v", h.Flash)
	}
	write(t, c.Models+"/flash/mine/model.hgn", "HGN1")
	if h, _ = readHalogen(ctx, c); h.Flash.Served != "mine" || h.Flash.FallbackReason != nil || h.Flash.ByMemory || h.ModelID != "mine" {
		t.Fatalf("verified: %+v %q", h.Flash, h.ModelID)
	}
	write(t, c.Etc+"/containers/systemd/users/970/halogen.container.d/30-web-search.conf", "")
	write(t, c.Etc+"/halos/api-key-off", "")
	if h, _ = readHalogen(ctx, c); h.APIKey != "on (web search keeps it)" {
		t.Fatal(h.APIKey)
	}
	os.Remove(c.Etc + "/containers/systemd/users/970/halogen.container.d/30-web-search.conf")
	write(t, c.Configs+"/flash-checkpoint", "../../etc\n")
	if h, _ = readHalogen(ctx, c); h.Flash.Served != "official" {
		t.Fatalf("bad name: %+v", h.Flash)
	}
	write(t, c.Etc+"/halos/api-key-off", "")
	if h, _ = readHalogen(ctx, c); h.APIKey != "off" {
		t.Fatal("api key off")
	}
	// Under 100 GiB, auto serves the 27B once it is downloaded.
	os.Remove(c.Configs + "/flash-checkpoint")
	write(t, c.Proc+"/meminfo", "MemTotal:       67108864 kB\nMemAvailable:    45536000 kB\n")
	if h, _ = readHalogen(ctx, c); h.Flash.Served != "official" {
		t.Fatalf("27B missing: %+v", h.Flash)
	}
	write(t, c.Models+"/flash/qwen3.8-27b/halos.info", "verified=pass\ncheckpoint=qwen38-27b-ht4.hgn\nmodel=qwen3.8-27b\nrepo=peonist-ai/halogen-qwen3.8-27b-ht4\n")
	write(t, c.Models+"/flash/qwen3.8-27b/qwen38-27b-ht4.hgn", "HGN1")
	if h, _ = readHalogen(ctx, c); h.Flash.Served != "qwen3.8-27b" || !h.Flash.ByMemory || h.ModelID != "halogen-qwen3.8-27b" {
		t.Fatalf("27B: %+v", h.Flash)
	}
}

func TestSettings(t *testing.T) {
	cfg := fakeConfig(t)
	m := newModel(context.Background(), cfg)
	run(m, m.readOS())
	run(m, m.readHal())
	run(m, m.readSettings())
	if m.setErr != "" || len(m.settings) < 50 {
		t.Fatalf("settings: %d %q", len(m.settings), m.setErr)
	}
	find := func(name string) int {
		for n, i := range m.shownSettings() {
			if m.settings[i].Name == name {
				return n
			}
		}
		t.Fatalf("no %s", name)
		return 0
	}
	got := map[string]Setting{}
	for _, s := range m.settings {
		got[s.Name] = s
	}
	for name, want := range map[string]string{"Update channel": "alpha", "Edition": "npu", "Power profile": "balanced (the firmware says performance)",
		"HTTPS": "self-signed (freyja.lan)", "UPS": "ups@nas.lan:3493 (not started at boot)", "Tang unlock": "on (http://tang.lan)",
		"API key": "on", "Prompt cache on disk": "on", "Web search": "off",
		"Update":              "staged: 0.22.2-2-alpha[2J (alpha), boots at the next restart",
		"Restart the machine": "boots 0.22.2-2-alpha[2J (alpha) (update staged)",
		"HALOGEN_ACCESS_LOG":  "all", "HALOGEN_API_PORT": "8731", "HALOGEN_X": "(hidden: may be a secret)"} {
		if got[name].Value != want {
			t.Fatalf("%s = %q, want %q", name, got[name].Value, want)
		}
	}
	if k := got["HALOGEN_MAX_TOKENS_CAP"]; k.Kind == nil || k.Default == "" || k.About == "" || k.Source != "not set: Halogen's default" {
		t.Fatalf("template option: %+v", k)
	}
	for _, size := range [][2]int{{140, 45}, {100, 30}, {80, 24}, {60, 20}} {
		drive(t, m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m.screen = screenSettings
		for _, k := range []string{"home", "end", "pgup", "down"} {
			m.key(k)
			out := m.render()
			checkFrame(t, out, size[0], size[1])
			if strings.Contains(out, "s3cr3t") {
				t.Fatal("the UPS password reached the screen")
			}
		}
	}
	// A number: a preset list, then a typed value that is checked.
	drive(t, m, tea.WindowSizeMsg{Width: 140, Height: 45})
	m.setSel = find("HALOGEN_MAX_TOKENS_CAP")
	m.key("enter")
	if m.edit == nil || m.edit.typing {
		t.Fatal("no pick list")
	}
	m.key("end")
	m.key("enter") // type a value…
	for _, k := range []string{"1", "2", "x"} {
		m.key(k)
	}
	m.key("enter")
	if m.edit == nil || !strings.Contains(m.edit.err, "whole number") {
		t.Fatalf("not refused: %+v", m.edit)
	}
	m.key("backspace")
	m.key("q") // typed, not quit
	if m.ctx.Err() != nil {
		t.Fatal("q quit while typing")
	}
	m.key("backspace")
	m.key("enter")
	// Halogen's options wait: S saves them all together, with one restart.
	if m.edit != nil || m.preview["HALOGEN_MAX_TOKENS_CAP"] != "12" || !strings.Contains(m.notice, "waits to be saved") {
		t.Fatalf("waiting: %+v %v %q", m.edit, m.preview, m.notice)
	}
	plain := ansi.Strip(m.render())
	if !strings.Contains(plain, "→ 12") || !strings.Contains(plain, "1 change(s) waiting") {
		t.Fatalf("change not shown:\n%s", plain)
	}
	// A choice, and back to the default.
	m.setSel = find("HALOGEN_ACCESS_LOG")
	m.key("enter")
	m.key("home")
	m.key("enter")
	if v, ok := m.preview["HALOGEN_ACCESS_LOG"]; !ok || v != "" || m.edit != nil {
		t.Fatal("default")
	}
	// SSH unlock: halosd can't change it, so it stays a preview with its command.
	m.setSel = find("SSH unlock")
	m.key("enter")
	m.key("home")
	m.key("enter")
	if m.edit != nil || !strings.Contains(m.notice, "sudo halos ssh-unlock") {
		t.Fatalf("ssh unlock: %+v %q", m.edit, m.notice)
	}
	// Fixed ones open nothing; c shows only what halogen.env sets and previews.
	m.setSel = find("HALOGEN_API_PORT")
	m.key("enter")
	if m.edit != nil {
		t.Fatal("a locked setting opened")
	}
	// In a small window the editor's input and choices stay on screen.
	drive(t, m, tea.WindowSizeMsg{Width: 60, Height: 16})
	m.setSel = find("HALOGEN_MODEL_ID")
	m.key("enter")
	m.key("end")
	m.key("enter")
	m.key("x")
	if out := ansi.Strip(m.render()); !strings.Contains(out, "> x") {
		t.Fatalf("typing out of sight:\n%s", out)
	}
	if lines := strings.Split(ansi.Strip(m.render()), "\n"); !strings.Contains(lines[0], "5/5 Settings") {
		t.Fatalf("title: %q", lines[0])
	}
	m.key("esc")
	m.key("esc")
	m.setSel = find("HALOGEN_ACCESS_LOG")
	m.key("enter")
	if out := ansi.Strip(m.render()); !strings.Contains(out, "▸") {
		t.Fatalf("choices out of sight:\n%s", out)
	}
	m.key("esc")
	drive(t, m, tea.WindowSizeMsg{Width: 140, Height: 45})
	m.key("c")
	if n := len(m.shownSettings()); n == 0 || n > 6 {
		t.Fatalf("set only: %d", n)
	}
	m.key("x")
	if len(m.preview) != 0 {
		t.Fatal("x")
	}
	if os.Getenv("HALOS_CONSOLE_PREVIEW") != "" {
		m.key("c")
		m.setSel = find("HALOGEN_MAX_TOKENS_CAP")
		m.preview["HALOGEN_SLOTS"] = "6"
		os.WriteFile(filepath.Join(os.Getenv("HALOS_CONSOLE_PREVIEW"), "settings.ans"), []byte(m.render()), 0o644)
		m.key("enter")
		m.key("down")
		os.WriteFile(filepath.Join(os.Getenv("HALOS_CONSOLE_PREVIEW"), "settings-edit.ans"), []byte(m.render()), 0o644)
	}
}

func TestHistory(t *testing.T) {
	c := fakeConfig(t)
	d := t.TempDir()
	write(t, c.Proc+"/diskstats", " 259 0 nvme0n1 10 0 1000 0 20 0 2000 0\n 259 1 nvme0n1p1 10 0 1000 0 20 0 2000 0\n 253 0 dm-0 1 0 9999 0 1 0 9999 0\n")
	write(t, c.Sys+"/block/nvme0n1/device/x", "")
	write(t, c.Proc+"/net/dev", "Inter-|\n face |\n    lo: 500 1 0 0 0 0 0 0 500 1 0 0 0 0 0 0\n  eno1: 1000 1 0 0 0 0 0 0 4000 1 0 0 0 0 0 0\n")
	write(t, c.Sys+"/class/net/eno1/device/x", "")
	k := &collector{c: c, dir: d}
	t0 := time.Date(2026, 12, 7, 11, 59, 50, 0, time.UTC)
	// Old files go; other names stay.
	write(t, d+"/raw-2026-12-01.csv", "t,cpu\n")
	write(t, d+"/min-2026-11-01.csv", "t,cpu\n")
	write(t, d+"/min-2026-11-20.csv", "t,cpu\n1700000000,5\n")
	write(t, d+"/notes.txt", "")
	if err := k.step(t0); err != nil {
		t.Fatal(err)
	}
	for f, want := range map[string]bool{"raw-2026-12-01.csv": false, "min-2026-11-01.csv": false, "min-2026-11-20.csv": true, "notes.txt": true} {
		if _, err := os.Stat(d + "/" + f); (err == nil) != want {
			t.Fatalf("prune: %s", f)
		}
	}
	write(t, c.Proc+"/stat", "cpu  200 0 200 700 100 0 0 0 0 0\n")
	write(t, c.Proc+"/diskstats", " 259 0 nvme0n1 10 0 3000 0 20 0 2000 0\n 253 0 dm-0 1 0 99999 0 1 0 9999 0\n")
	write(t, c.Proc+"/net/dev", "  eno1: 11000 1 0 0 0 0 0 0 4000 1 0 0 0 0 0 0\n")
	if err := k.step(t0.Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := k.step(t0.Add(70 * time.Second)); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(d + "/raw-2026-12-07.csv")
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 3 || lines[0] != "t,"+strings.Join(histCols, ",") {
		t.Fatalf("raw:\n%s", raw)
	}
	f := strings.Split(lines[1], ",")
	// All 200 new jiffies busy; 2000 sectors read in 10 s; 10000 bytes in on eno1 only.
	if f[1] != "100" || f[4] != "102400" || f[5] != "0" || f[6] != "1000" || f[7] != "0" || f[8] != "87" {
		t.Fatalf("row: %v", f)
	}
	if b, _ := os.ReadFile(d + "/min-2026-12-07.csv"); !strings.Contains(string(b), fmt.Sprintf("\n%d,100,", t0.Add(10*time.Second).Unix())) {
		t.Fatalf("minute:\n%s", b)
	}
	// A link in the folder is neither written through nor read.
	os.Symlink("/etc/passwd", d+"/raw-2026-12-08.csv")
	if err := appendRow(d, "raw", time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC), "1,2\n"); err == nil {
		t.Fatal("wrote through a link")
	}
	h := readHistory(d, t0.Add(-time.Hour), t0.Add(time.Hour), 120)
	got := 0
	for _, x := range h["cpu"] {
		if !math.IsNaN(x) {
			got++
		}
	}
	if got != 1 || len(h["disk_read"]) != 120 || h["disk_read"][61] != 0 {
		t.Fatalf("read back: %d %v", got, h["cpu"][58:62])
	}
	// Hostile numbers are skipped.
	u := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC).Unix()
	write(t, d+"/raw-2026-12-06.csv", fmt.Sprintf("t,cpu,gpu\n%d,NaN,1e300\n%d,-5,7\nx,1\n", u, u+10))
	if h := readHistory(d, time.Unix(u, 0), time.Unix(u+60, 0), 6); !math.IsNaN(h["cpu"][0]) || h["gpu"][1] != 7 || !math.IsNaN(h["gpu"][0]) {
		t.Fatalf("hostile: %v %v", h["cpu"], h["gpu"])
	}
	// The screen, at every size, with and without the dashboard.
	c.History = d
	m := newModel(context.Background(), c)
	m.now = func() time.Time { return t0.Add(2 * time.Minute) }
	m.screen = screenHealth
	for _, size := range [][2]int{{140, 45}, {100, 30}, {80, 24}, {60, 20}} {
		drive(t, m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for r := 0; r < len(histRanges); r++ {
			run(m, m.key("right"))
			checkFrame(t, m.render(), size[0], size[1])
		}
	}
	if m.hRange != 0 || m.histOS == nil || m.histHal == nil || m.histHalErr != "" {
		t.Fatalf("history state: %d %q", m.hRange, m.histHalErr)
	}
	drive(t, m, tea.WindowSizeMsg{Width: 140, Height: 45})
	run(m, m.readHist())
	plain := ansi.Strip(m.render())
	for _, want := range []string{"This machine", "Halogen", "CPU", "now 100%", "Generation speed", "1h"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("history lacks %q:\n%s", want, plain)
		}
	}
	if os.Getenv("HALOS_CONSOLE_PREVIEW") != "" {
		g := float64(1 << 30)
		n := m.histWidth()
		m.histOS, m.histHal = map[string][]float64{}, map[string][]float64{}
		for i := 0; i < n; i++ {
			x := float64(i)
			wave := (math.Sin(x/7) + 1) / 2
			for k, v := range map[string]float64{"cpu": 15 + 60*wave, "mem": 70*g + 20*g*wave, "swap": 0, "disk_read": 40e6 * wave * wave,
				"disk_write": 5e6 + 3e6*math.Cos(x/3), "net_rx": 2e6 * wave, "net_tx": 6e5 * wave, "gpu": 30 + 65*wave, "gtt": 82*g + 6*g*wave,
				"gpu_temp": 55 + 20*wave, "cpu_temp": 50 + 18*wave, "gpu_power": 40 + 50*wave, "load": 2 + 4*wave} {
				m.histOS[k] = append(m.histOS[k], v)
			}
			for k, v := range map[string]float64{"gen_speed": 38 + 10*wave, "throughput": 20 + 60*wave, "prefill_speed": 900 + 900*wave,
				"requests_per_min": 3 + 12*wave, "busy_slots": 1 + 5*wave, "queued": math.Max(0, 3*wave-1.5), "kv_use": 0.2 + 0.6*wave,
				"prompt_cache_hit_rate": 0.7 + 0.2*wave, "draft_acceptance": 0.6 + 0.1*wave, "mean_service_time": 4 + 6*wave} {
				m.histHal[k] = append(m.histHal[k], v)
			}
		}
		os.WriteFile(filepath.Join(os.Getenv("HALOS_CONSOLE_PREVIEW"), "history.ans"), []byte(m.render()), 0o644)
	}
}

func TestKinds(t *testing.T) {
	k := parseKinds(repoFile(t, "../../files/usr/share/halogen/option-kinds"))
	for _, c := range []struct {
		name, v string
		ok      bool
	}{{"HALOGEN_THINKING_BUDGET_MESSAGE", "Time to answer now.", true}, {"HALOGEN_THINKING_BUDGET_MESSAGE", "stop </think>", false},
		{"HALOGEN_THINKING_BUDGET_MESSAGE", "a <|im_end|>", false}, {"HALOGEN_THINKING_BUDGET_MESSAGE", strings.Repeat("x", 2001), false},
		{"HALOGEN_MODEL_ID", " x", false}, {"HALOGEN_MODEL_ID", strings.Repeat("é", 100), true}, {"HALOGEN_KV_SLOTS", "65", false},
		{"HALOGEN_KV_SLOTS", "-1", false}, {"HALOGEN_KV_SLOTS", "8", true}, {"HALOGEN_PLD", "3,3", true}, {"HALOGEN_PLD", "3,9", false},
		{"HALOGEN_ACCESS_LOG", "all", true}, {"HALOGEN_ACCESS_LOG", "loud", false}} {
		if got := k[c.name].check(c.v) == ""; got != c.ok {
			t.Fatalf("%s=%.30q: %v (%s)", c.name, c.v, got, k[c.name].check(c.v))
		}
	}
	for name, kind := range k {
		if kind.Kind == "form" && kind.Form == nil && kind.Not == nil {
			t.Fatalf("%s: a form this console can't check", name)
		}
	}
}

// repoFile reads one of the repository's own files. The image build's console stage has only
// src/console and sets HALOS_TEST_NO_REPO=1, so those tests are skipped there; CI's check job
// (scripts/go-test.sh) runs them with the whole repository.
func repoFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil && os.Getenv("HALOS_TEST_NO_REPO") == "1" && errors.Is(err, os.ErrNotExist) {
		t.Skip("needs the repository's files (scripts/go-test.sh runs it)")
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The Halogen model part of Settings: the Flash list by family and author, draft heads, the NPU
// checklist, saved settings, help, and every change reviewed and sent as one settings-save.
func TestModelSettings(t *testing.T) {
	c := fakeConfig(t)
	m := newModel(context.Background(), c)
	run(m, m.readOS())
	run(m, m.readHal())
	m.key("5") // reads the list and halos settings --state
	run(m, m.readAll())
	if !m.hs.loaded || m.hs.err != "" {
		t.Fatalf("state: %q", m.hs.err)
	}
	drive(t, m, tea.WindowSizeMsg{Width: 140, Height: 45})
	find := func(name string) int {
		for n, i := range m.shownSettings() {
			if m.settings[i].Name == name {
				return n
			}
		}
		t.Fatalf("no %s", name)
		return 0
	}
	if v, _ := m.hsRowValue(rowFlash); v != "auto (serves halogen-qwen3.8-flash-next)" {
		t.Fatalf("flash row: %q", v)
	}

	// The Flash list: families, authors, a listed one not on disk can't be chosen.
	m.setSel = find(rowFlash)
	m.key("enter")
	if m.hsView == nil || m.hsView.kind != hsFlash {
		t.Fatal("no Flash list")
	}
	out := ansi.Strip(m.render())
	for _, want := range []string{"Qwen3.8-Flash-Next", "Qwen4-35B-A3B", "Qwen3.8-27B", "Quat3rnion", "johnlockejrr", "yours", "CHECKPOINT", "my-ft", "CYBER-FROST"} {
		if !strings.Contains(out, want) {
			t.Fatalf("%q missing:\n%s", want, out)
		}
	}
	items := m.flashItems()
	at := func(name string) int {
		for i, it := range items {
			if it.row != nil && it.row.name == name {
				return i
			}
		}
		t.Fatalf("no row %s", name)
		return 0
	}
	m.hsView.sel = at("CYBER-FROST-3.8-HGN")
	m.key("enter") // a listed checkpoint not on disk: asks to download it in the background
	if a := m.hsView.ask; m.hs.flash != "" || a == nil || a.Action != "pull" || strings.Join(a.Args, " ") != "flash CYBER-FROST-3.8-HGN" ||
		!strings.Contains(m.hsView.askText, "in the background") {
		t.Fatalf("a checkpoint not on disk: chosen %q, ask %+v %q", m.hs.flash, m.hsView.ask, m.hsView.askText)
	}
	m.key("esc") // Esc answers no: nothing is sent, the list stays
	if m.hsView == nil || m.hsView.ask != nil || m.hsView.kind != hsFlash || m.hs.flash != "" {
		t.Fatalf("esc at the download question: %+v", m.hsView)
	}
	m.hsView.sel = at("half-done")
	m.key("enter")
	if m.hs.flash != "" {
		t.Fatal("an incomplete download was chosen")
	}
	m.key("?")
	if m.hsView.kind != hsHelp || !strings.Contains(strings.Join(m.hsView.lines, "\n"), "sudo halos flash remove half-done") {
		t.Fatalf("help: %+v", m.hsView)
	}
	m.key("q") // any key closes the help, back to the list
	if m.hsView == nil || m.hsView.kind != hsFlash {
		t.Fatal("help didn't go back to the list")
	}
	m.hsView.sel = at("qwen3.8-27b")
	m.key("enter")
	if m.hsView != nil || m.hs.flash != "qwen3.8-27b" || !strings.Contains(m.notice, "waits to be saved") {
		t.Fatalf("choose: %q %q", m.hs.flash, m.notice)
	}

	// Draft heads: Enter goes through official, off and the repository's own file.
	m.setSel = find(rowDrafter)
	m.key("enter")
	if m.hs.drafterOf("my-ft") != "off" {
		t.Fatalf("saved draft head: %q", m.hs.drafterOf("my-ft"))
	}
	m.key("enter")
	if m.hs.drafterOf("my-ft") != "my-ft-drafter.hgn" {
		t.Fatalf("next: %q", m.hs.drafterOf("my-ft"))
	}
	m.key("esc")

	// The NPU checklist: halOS's list, then your own; Space ticks.
	m.setSel = find(rowNPU)
	m.key("enter")
	npu := m.npuItems()
	if len(npu) < 10 || !npu[len(npu)-1].own || npu[len(npu)-1].id != "/models/custom/OvisOCR3" {
		t.Fatalf("NPU items: %+v", npu[len(npu)-1])
	}
	m.key("space")
	if _, now := m.npuNow(); !contains(now, npu[0].id) {
		t.Fatalf("not ticked: %v", now)
	}
	if out := ansi.Strip(m.render()); !strings.Contains(out, "[x] "+npu[0].id) {
		t.Fatalf("tick not shown:\n%s", out)
	}
	m.key("enter")

	// Saved settings: save under a new name, delete one.
	m.setSel = find(rowProfiles)
	m.key("enter")
	m.key("down") // the "save as" line
	m.key("enter")
	for _, k := range []string{"n", "i", "g", "h", "t"} {
		m.key(k)
	}
	m.key("enter")
	if !contains(m.hs.profSave, "night") || m.hsView != nil {
		t.Fatalf("save as: %v", m.hs.profSave)
	}

	// S: every change at once.
	m.key("S")
	if m.hsView == nil || m.hsView.kind != hsReview {
		t.Fatal("no review")
	}
	out = ansi.Strip(m.render())
	for _, want := range []string{"Flash checkpoint: auto → qwen3.8-27b", "Draft head of my-ft: off → my-ft-drafter.hgn", "NPU models added", "Saved settings night: new", "restarts Halogen once"} {
		if !strings.Contains(out, want) {
			t.Fatalf("%q missing from the review:\n%s", want, out)
		}
	}
	for _, size := range [][2]int{{140, 45}, {100, 30}, {80, 24}, {60, 20}} {
		drive(t, m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		checkFrame(t, m.render(), size[0], size[1])
	}
	req, err := m.changesRequest(true)
	if err != nil || req.Action != "settings-save" {
		t.Fatal(err)
	}
	var ch setupChanges
	if err := json.Unmarshal([]byte(req.Args[0]), &ch); err != nil || ch.Flash != "qwen3.8-27b" || !ch.Restart ||
		ch.Drafter["my-ft"] != "my-ft-drafter.hgn" || ch.Set[npuKey] == nil || ch.EnvSum != m.hs.st.EnvSum || ch.ProfileSave[0] != "night" {
		t.Fatalf("changes: %s", req.Args[0])
	}
	if describe(req) != "settings-save (HALOGEN_NPU_MODELS drafter:my-ft flash=qwen3.8-27b restart save:night)" {
		t.Fatalf("describe shows the changes: %q", describe(req))
	}
	running := m.hs.st.Running
	m.hs.st.Running = false
	if out := ansi.Strip(m.render()); !strings.Contains(out, "saves and starts Halogen") {
		t.Fatalf("a stopped Halogen isn't said to start:\n%s", out)
	}
	m.hs.st.Running = running
	if !actions()["settings-save"].local {
		t.Fatal("settings-save must not be open to laptops")
	}
	m.key("esc")

	// Loading saved settings puts their values on the screen as changes.
	m.key("x")
	if m.changeCount() != 0 {
		t.Fatal("x left changes")
	}
	m.setSel = find(rowProfiles)
	m.key("enter")
	m.key("enter") // daily
	if m.preview["HALOGEN_KV_SLOTS"] != "6" || m.preview["HALOGEN_ACCESS_LOG"] != "" || m.hs.flash != "qwen3.8-27b" || m.preview[npuKey] != "decider-4b,d3-lite" {
		t.Fatalf("load: %v %q %q", m.preview, m.hs.flash, m.notice)
	}
	// Every picker fits every size.
	for _, kind := range []int{hsFlash, hsDrafter, hsNPU, hsProfiles} {
		m.hsView = nil
		m.openHS(kind)
		for _, size := range [][2]int{{140, 45}, {80, 24}, {60, 20}} {
			drive(t, m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			for _, k := range []string{"end", "home", "down"} {
				m.key(k)
				checkFrame(t, m.render(), size[0], size[1])
			}
		}
		m.key("?")
		checkFrame(t, m.render(), 60, 20)
	}
	if dir := os.Getenv("HALOS_CONSOLE_PREVIEW"); dir != "" {
		drive(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
		m.hsView = nil
		m.openHS(hsFlash)
		os.WriteFile(filepath.Join(dir, "settings-flash.ans"), []byte(m.render()), 0o644)
		m.hsView = nil
		m.openHS(hsNPU)
		os.WriteFile(filepath.Join(dir, "settings-npu.ans"), []byte(m.render()), 0o644)
		m.hsView = nil
		m.key("S")
		os.WriteFile(filepath.Join(dir, "settings-review.ans"), []byte(m.render()), 0o644)
	}
}

// TestPreviewSettings: the Preview model row lists preview-catalog by model, downloads one that
// isn't on disk, switches to one that is, and goes back with off, each asked first.
func TestPreviewSettings(t *testing.T) {
	c := fakeConfig(t)
	m := newModel(context.Background(), c)
	run(m, m.readOS())
	run(m, m.readHal())
	m.key("5")
	run(m, m.readAll())
	drive(t, m, tea.WindowSizeMsg{Width: 140, Height: 45})
	if v, _ := m.hsRowValue(rowPreview); v != "off (1 of 2 downloaded)" {
		t.Fatalf("preview row: %q", v)
	}
	for n, i := range m.shownSettings() {
		if m.settings[i].Name == rowPreview {
			m.setSel = n
		}
	}
	m.key("enter")
	if m.hsView == nil || m.hsView.kind != hsPreview {
		t.Fatal("no preview list")
	}
	out := ansi.Strip(m.render())
	for _, want := range []string{"Inkling-2-Mini", "Flint", "Caveling-2-Mini-HGN", "flint-v1.1-int4", "on disk", "download", "WEIGHTS"} {
		if !strings.Contains(out, want) {
			t.Fatalf("%q missing:\n%s", want, out)
		}
	}
	at := func(name string) int {
		for i, r := range m.previewRows() {
			if !r.off && r.e.Name == name || r.off && name == "off" {
				return i
			}
		}
		t.Fatalf("no row %s", name)
		return 0
	}
	m.hsView.sel = at("off")
	m.key("enter")
	if m.hsView.ask != nil || !strings.Contains(m.hsView.err, "No preview is on") {
		t.Fatalf("off while off: %+v %q", m.hsView.ask, m.hsView.err)
	}
	m.hsView.sel = at("inkling-2-mini")
	m.key("enter")
	if a := m.hsView.ask; a == nil || a.Action != "pull" || strings.Join(a.Args, " ") != "preview inkling-2-mini" || !strings.Contains(m.hsView.askText, "in the background") {
		t.Fatalf("download: %+v %q", m.hsView.ask, m.hsView.askText)
	}
	m.key("esc") // no: nothing sent
	if m.hsView == nil || m.hsView.ask != nil || m.applying != "" {
		t.Fatal("Esc didn't drop the question")
	}
	m.hsView.sel = at("Caveling-2-Mini-HGN")
	m.key("enter")
	if a := m.hsView.ask; a == nil || !strings.Contains(m.hsView.askText, "gated") {
		t.Fatalf("a gated one doesn't say so: %q", m.hsView.askText)
	}
	m.key("n")
	m.hsView.sel = at("flint-v1.1-int4")
	m.key("enter")
	if a := m.hsView.ask; a == nil || a.Action != "preview-use" || strings.Join(a.Args, " ") != "flint-v1.1-int4" || !strings.Contains(m.hsView.askText, "restarts") {
		t.Fatalf("switch: %+v %q", m.hsView.ask, m.hsView.askText)
	}
	m.key("n")

	// Serving a preview: the row says so, the Flash row says it isn't served, off asks.
	m.hs.st.Preview, m.hs.st.PreviewReady = "flint-v1.1-int4", true
	if v, _ := m.hsRowValue(rowPreview); v != "flint-v1.1-int4 (serving) (1 of 2 downloaded)" {
		t.Fatalf("preview row: %q", v)
	}
	if v, _ := m.hsRowValue(rowFlash); !strings.Contains(v, "not served while the preview flint-v1.1-int4 is on") {
		t.Fatalf("flash row: %q", v)
	}
	m.hsView.sel = at("off")
	m.key("enter")
	if a := m.hsView.ask; a == nil || a.Action != "preview-off" {
		t.Fatalf("off: %+v", m.hsView.ask)
	}
	m.key("n")
	m.key("?")
	if out := ansi.Strip(m.render()); !strings.Contains(out, "sudo halos preview list") {
		t.Fatalf("no help:\n%s", out)
	}
}

// Review H4: r on Overview starts one read at a time, and its answer schedules no new loop.
func TestRefreshStartsNoLoop(t *testing.T) {
	cfg := fakeConfig(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newModel(ctx, cfg)
	m.screen = screenOverview
	first := m.key("r")
	if first == nil {
		t.Fatal("r read nothing")
	}
	for i := 0; i < 50; i++ {
		if m.key("r") != nil {
			t.Fatal("r started a second read while one runs")
		}
	}
	b, ok := first().(tea.BatchMsg)
	if !ok || len(b) != 2 {
		t.Fatalf("r: %T", first())
	}
	for _, c := range b {
		msg := c()
		if _, cmd := m.update(msg); cmd != nil {
			if _, isHal := msg.(halMsg); isHal {
				t.Fatal("a refresh's answer scheduled another read")
			}
		}
	}
	if m.refreshing != 0 || m.key("r") == nil {
		t.Fatalf("after both answers r should read again (refreshing %d)", m.refreshing)
	}
}
