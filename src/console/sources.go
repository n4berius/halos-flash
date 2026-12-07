package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Paths and commands the console reads. Fixed in production; the tests point them elsewhere.
type Config struct {
	Proc      string   // /proc
	Sys       string   // /sys
	Dev       string   // /dev
	Halosctl  string   // halosctl
	Halogenct string   // halogenctl
	Endpoint  string   // the helper that prints where other machines reach Halogen
	Journal   string   // journalctl
	Dashboard string   // halogen-dashboard's own address (127.0.0.1 only)
	Health    string   // Halogen's /health, straight to the engine
	Volumes   []Volume // file systems shown under Storage
}

type Volume struct{ Label, Path string }

func defaultConfig() Config {
	return Config{
		Proc: "/proc", Sys: "/sys", Dev: "/dev",
		Halosctl: "/usr/bin/halosctl", Halogenct: "/usr/bin/halogenctl",
		Endpoint:  "/usr/libexec/halogen/endpoint",
		Journal:   "/usr/bin/journalctl",
		Dashboard: "http://127.0.0.1:18732/api/snapshot",
		Health:    "http://127.0.0.1:18731/health",
		Volumes: []Volume{
			{"system", "/sysroot"}, {"var", "/var"}, {"logs", "/var/log"},
			{"models", "/var/srv/models"}, {"configs", "/var/srv/configs"},
		},
	}
}

// runJSON runs a command with a time limit and no input, and decodes its standard output.
func runJSON(ctx context.Context, timeout time.Duration, v any, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := command(ctx, name, args...)
	var out, errb bytes.Buffer
	cmd.Stdout = &limited{w: &out, n: 1 << 20}
	cmd.Stderr = &limited{w: &errb, n: 4096}
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(clean(errb.String()))
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(cut(msg, 200))
	}
	return json.Unmarshal(out.Bytes(), v)
}

// command runs name in a process group of its own, so the time limit (or quitting) ends
// everything it started, and stops waiting for its output 2 s after that even if a grandchild
// still holds the pipe.
func command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// limited writes at most n bytes and drops the rest.
type limited struct {
	w io.Writer
	n int
}

func (l *limited) Write(p []byte) (int, error) {
	if l.n > 0 {
		k := len(p)
		if k > l.n {
			k = l.n
		}
		l.w.Write(p[:k])
		l.n -= k
	}
	return len(p), nil
}

// --- halOS: halosctl version --json -------------------------------------------------------

type Deployment struct {
	Ref, Version, Digest, Built string
}

type OSInfo struct {
	Release           string                          `json:"release"`
	Edition           string                          `json:"edition"`
	Kernel            string                          `json:"kernel"`
	Channel           *string                         `json:"channel"`
	Halogen           struct{ Version, Image string } `json:"halogen"`
	SignaturesChecked bool                            `json:"signatures_checked"`
	RollbackQueued    bool                            `json:"rollback_queued"`
	Booted            *Deployment                     `json:"booted"`
	Staged            *Deployment                     `json:"staged"`
	Rollback          *Deployment                     `json:"rollback"`
}

func readOS(ctx context.Context, c Config) (OSInfo, error) {
	var o OSInfo
	err := runJSON(ctx, 60*time.Second, &o, c.Halosctl, "version", "--json")
	return o, err
}

// --- Halogen: halogenctl status --json ----------------------------------------------------

type HalogenStatus struct {
	Halogen struct {
		State string `json:"state"`
		Fetch string `json:"fetch"`
	} `json:"halogen"`
	Flash struct {
		Saved          string  `json:"saved"`
		Chosen         string  `json:"chosen"`
		Served         string  `json:"served"`
		ByMemory       bool    `json:"by_memory"`
		FallbackReason *string `json:"fallback_reason"`
		Needs27B       bool    `json:"needs_27b_download"`
	} `json:"flash"`
	MemoryGiB  *int     `json:"memory_gib"`
	ModelID    string   `json:"model_id"`
	ModelIDSet bool     `json:"model_id_set"`
	APIKey     string   `json:"api_key"`
	Duplicates []string `json:"duplicate_settings"`
}

func readHalogen(ctx context.Context, c Config) (HalogenStatus, error) {
	var h HalogenStatus
	err := runJSON(ctx, 60*time.Second, &h, c.Halogenct, "status", "--json")
	return h, err
}

func readEndpoint(ctx context.Context, c Config) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := command(ctx, c.Endpoint).Output()
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(out), "\n")
	return cut(clean(line), 120)
}

// --- Engine: halogen-dashboard's /api/snapshot ---------------------------------------------
// The dashboard is Halogen's only reader of /metrics (two of its gauges reset on every read),
// so the console asks the dashboard, never /metrics itself.

type Snapshot struct {
	Info *struct {
		Model         string  `json:"model"`
		VersionEngine string  `json:"version_engine"`
		Slots         uint64  `json:"slots"`
		SlotCtx       uint64  `json:"slot_ctx"`
		EngineResp    bool    `json:"engine_responds"`
		UptimeSince   *int64  `json:"uptime_since"`
		PromptCacheMB float64 `json:"prompt_cache_cap_mb"`
	} `json:"info"`
	Latest *Sample `json:"latest"`
}

type Sample struct {
	T                 int64    `json:"t"`
	Status            string   `json:"status"`
	BusySlots         *float64 `json:"busy_slots"`
	Queued            *float64 `json:"queued"`
	KVUse             *float64 `json:"kv_use"`
	GenSpeed          *float64 `json:"gen_speed"`
	Throughput        *float64 `json:"throughput"`
	PrefillSpeed      *float64 `json:"prefill_speed"`
	PrefillThroughput *float64 `json:"prefill_throughput"`
	RequestsPerMin    *float64 `json:"requests_per_min"`
	CacheHitRate      *float64 `json:"prompt_cache_hit_rate"`
	DraftAcceptance   *float64 `json:"draft_acceptance"`
	Totals            *struct {
		Requests        float64 `json:"requests"`
		PromptTokens    float64 `json:"prompt_tokens"`
		PredictedTokens float64 `json:"predicted_tokens"`
	} `json:"totals"`
}

// Only the address asked: no redirects, no proxy from the environment. When the dashboard or
// Halogen is stopped, another local user could listen on its port; the answer is then only
// numbers on the screen (cleaned), never a request somewhere else.
var httpc = &http.Client{
	Timeout:       3 * time.Second,
	Transport:     &http.Transport{Proxy: nil},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func getJSON(ctx context.Context, url string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := httpc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(v)
}

func readSnapshot(ctx context.Context, c Config) (Snapshot, error) {
	var s Snapshot
	err := getJSON(ctx, c.Dashboard, &s)
	return s, err
}

// healthUp asks Halogen's /health directly (no key needed): true when it answers 200.
func healthUp(ctx context.Context, c Config) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Health, nil)
	if err != nil {
		return false
	}
	resp, err := httpc.Do(req)
	if err != nil {
		return false
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// --- System: /proc and /sys ----------------------------------------------------------------

type CPUTimes struct{ Busy, Total uint64 }

func readCPU(proc string) (CPUTimes, error) {
	b, err := os.ReadFile(filepath.Join(proc, "stat"))
	if err != nil {
		return CPUTimes{}, err
	}
	line, _, _ := strings.Cut(string(b), "\n")
	f := strings.Fields(line)
	if len(f) < 5 || f[0] != "cpu" {
		return CPUTimes{}, errors.New("no cpu line")
	}
	var t CPUTimes
	for i, s := range f[1:] {
		v, _ := strconv.ParseUint(s, 10, 64)
		if i >= 8 { // guest and guest_nice are already in user and nice
			break
		}
		t.Total += v
		if i != 3 && i != 4 { // idle, iowait
			t.Busy += v
		}
	}
	return t, nil
}

func cpuPercent(a, b CPUTimes) float64 {
	if b.Total <= a.Total {
		return 0
	}
	return 100 * float64(b.Busy-a.Busy) / float64(b.Total-a.Total)
}

type Mem struct{ Total, Available uint64 } // bytes

func readMem(proc string) (Mem, error) {
	f, err := os.Open(filepath.Join(proc, "meminfo"))
	if err != nil {
		return Mem{}, err
	}
	defer f.Close()
	var m Mem
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		n, _ := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
		switch k {
		case "MemTotal":
			m.Total = n * 1024
		case "MemAvailable":
			m.Available = n * 1024
		}
	}
	return m, sc.Err()
}

func readLoad(proc string) string {
	b, err := os.ReadFile(filepath.Join(proc, "loadavg"))
	if err != nil {
		return ""
	}
	f := strings.Fields(string(b))
	if len(f) < 3 {
		return ""
	}
	return clean(strings.Join(f[:3], " "))
}

func readUptime(proc string) time.Duration {
	b, err := os.ReadFile(filepath.Join(proc, "uptime"))
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0
	}
	s, _ := strconv.ParseFloat(f[0], 64)
	return time.Duration(s) * time.Second
}

func readInt(path string) (int64, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return v, err == nil
}

func readWord(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return cut(clean(strings.TrimSpace(string(b))), 40)
}

type GPU struct {
	Found                 bool
	Busy                  int64 // percent
	VRAMUsed, VRAMTotal   int64 // bytes
	GTTUsed, GTTTotal     int64
	TempMilli, PowerMicro int64
	HasTemp, HasPower     bool
}

// readGPU finds AMD's GPU (vendor 0x1002 with gpu_busy_percent) among the DRM cards.
func readGPU(sys string) GPU {
	cards, _ := filepath.Glob(filepath.Join(sys, "class/drm/card[0-9]*"))
	sort.Strings(cards)
	for _, card := range cards {
		dev := filepath.Join(card, "device")
		if strings.TrimSpace(readWord(filepath.Join(dev, "vendor"))) != "0x1002" {
			continue
		}
		busy, ok := readInt(filepath.Join(dev, "gpu_busy_percent"))
		if !ok {
			continue
		}
		g := GPU{Found: true, Busy: busy}
		g.VRAMUsed, _ = readInt(filepath.Join(dev, "mem_info_vram_used"))
		g.VRAMTotal, _ = readInt(filepath.Join(dev, "mem_info_vram_total"))
		g.GTTUsed, _ = readInt(filepath.Join(dev, "mem_info_gtt_used"))
		g.GTTTotal, _ = readInt(filepath.Join(dev, "mem_info_gtt_total"))
		hw, _ := filepath.Glob(filepath.Join(dev, "hwmon/hwmon*"))
		sort.Strings(hw)
		for _, h := range hw {
			if v, ok := readInt(filepath.Join(h, "temp1_input")); ok && !g.HasTemp {
				g.TempMilli, g.HasTemp = v, true
			}
			for _, p := range []string{"power1_average", "power1_input"} {
				if v, ok := readInt(filepath.Join(h, p)); ok && !g.HasPower {
					g.PowerMicro, g.HasPower = v, true
				}
			}
		}
		return g
	}
	return GPU{}
}

// readCPUTemp reads the CPU's own sensor (k10temp's Tctl), in millidegrees.
func readCPUTemp(sys string) (int64, bool) {
	hw, _ := filepath.Glob(filepath.Join(sys, "class/hwmon/hwmon*"))
	sort.Strings(hw)
	for _, h := range hw {
		if readWord(filepath.Join(h, "name")) == "k10temp" {
			return readInt(filepath.Join(h, "temp1_input"))
		}
	}
	return 0, false
}

func npuPresent(dev string) bool {
	m, _ := filepath.Glob(filepath.Join(dev, "accel/accel*"))
	return len(m) > 0
}

type Disk struct {
	Label       string
	Used, Total uint64
}

// readDisks gives each volume once (by file system id): on the guided install each is its own.
func readDisks(vols []Volume) []Disk {
	var out []Disk
	seen := map[[2]int32]bool{}
	for _, v := range vols {
		var st syscall.Statfs_t
		if err := syscall.Statfs(v.Path, &st); err != nil || st.Blocks == 0 {
			continue
		}
		if seen[st.Fsid.X__val] {
			continue
		}
		seen[st.Fsid.X__val] = true
		bs := uint64(st.Bsize)
		out = append(out, Disk{Label: v.Label, Total: st.Blocks * bs, Used: (st.Blocks - st.Bfree) * bs})
	}
	return out
}

// --- Journal ------------------------------------------------------------------------------

type LogSource struct {
	Name string
	Args []string
}

var logSources = []LogSource{
	{"Halogen", []string{"_UID=970", "_SYSTEMD_USER_UNIT=halogen.service", "+", "_UID=970", "_SYSTEMD_USER_UNIT=halogen-fetch.service"}},
	{"Front door", []string{"_SYSTEMD_UNIT=halos-proxy.service"}},
	{"Warnings", []string{"--priority=warning"}},
	{"Everything", nil},
}

type LogLine struct {
	Time     time.Time
	Unit     string
	Priority int
	Text     string
}

// parseJournal reads one line of journalctl -o json. MESSAGE may be an array of bytes when the
// text isn't valid UTF-8; clean drops what can't be drawn.
func parseJournal(line []byte) (LogLine, bool) {
	var e map[string]json.RawMessage
	if json.Unmarshal(line, &e) != nil {
		return LogLine{}, false
	}
	str := func(k string) string {
		raw, ok := e[k]
		if !ok {
			return ""
		}
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s
		}
		var bs []byte
		var ints []int
		if json.Unmarshal(raw, &ints) == nil {
			for _, i := range ints {
				bs = append(bs, byte(i))
			}
			return string(bs)
		}
		return ""
	}
	l := LogLine{Priority: 6}
	if us, err := strconv.ParseInt(str("__REALTIME_TIMESTAMP"), 10, 64); err == nil {
		l.Time = time.UnixMicro(us)
	}
	if p, err := strconv.Atoi(str("PRIORITY")); err == nil {
		l.Priority = p
	}
	// A user's own unit is named with its owner's uid (halogen's are "970/halogen"), so a unit
	// someone names sshd under their own manager can't pass for the system's; a name the
	// process gave itself (syslog identifier, command) is shown in brackets.
	switch {
	case str("_SYSTEMD_USER_UNIT") != "":
		l.Unit = str("_UID") + "/" + strings.TrimSuffix(str("_SYSTEMD_USER_UNIT"), ".service")
	case str("_SYSTEMD_UNIT") != "":
		l.Unit = strings.TrimSuffix(str("_SYSTEMD_UNIT"), ".service")
	case str("SYSLOG_IDENTIFIER") != "":
		l.Unit = "[" + str("SYSLOG_IDENTIFIER") + "]"
	case str("_COMM") != "":
		l.Unit = "[" + str("_COMM") + "]"
	}
	l.Unit = cut(clean(l.Unit), 24)
	msg := str("MESSAGE")
	msg, _, _ = strings.Cut(msg, "\n")
	l.Text = cut(clean(msg), 2000)
	return l, true
}

// followJournal sends the last lines of a source, then new ones, until ctx ends. A line longer
// than 1 MiB is skipped, and the lines after it still come.
func followJournal(ctx context.Context, c Config, src LogSource, n int, out chan<- LogLine) error {
	args := append([]string{"--no-pager", "-o", "json", "-n", strconv.Itoa(n), "-f"}, src.Args...)
	cmd := command(ctx, c.Journal, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	eachLine(stdout, 1<<20, func(b []byte) {
		if l, ok := parseJournal(b); ok {
			select {
			case out <- l:
			case <-ctx.Done():
			}
		}
	})
	return cmd.Wait()
}

// eachLine calls f with each line of r up to max bytes; longer lines are skipped whole.
func eachLine(r io.Reader, max int, f func([]byte)) {
	br := bufio.NewReaderSize(r, 64*1024)
	var buf []byte
	skip := false
	for {
		part, isPrefix, err := br.ReadLine()
		if len(part) > 0 || (!isPrefix && err == nil) {
			if !skip {
				buf = append(buf, part...)
				if len(buf) > max {
					buf, skip = buf[:0], true
				}
			}
			if !isPrefix {
				if !skip {
					f(buf)
				}
				buf, skip = buf[:0], false
			}
		}
		if err != nil {
			return
		}
	}
}

// --- Selftest: halogenctl selftest --json --------------------------------------------------

type Check struct {
	Type     string `json:"type"`
	Status   string `json:"status"`
	Name     string `json:"name"`
	Message  string `json:"message"`
	Edition  string `json:"edition"`
	Halogen  string `json:"halogen"`
	Kernel   string `json:"kernel"`
	Board    string `json:"board"`
	BIOS     string `json:"bios"`
	Passed   int    `json:"passed"`
	Warnings int    `json:"warnings"`
	Failed   int    `json:"failed"`
	Skipped  int    `json:"skipped"`
}

func parseCheck(line []byte) (Check, bool) {
	var ch Check
	if json.Unmarshal(line, &ch) != nil || ch.Type == "" {
		return Check{}, false
	}
	for _, p := range []*string{&ch.Type, &ch.Status, &ch.Name, &ch.Message, &ch.Edition, &ch.Halogen, &ch.Kernel, &ch.Board, &ch.BIOS} {
		*p = clean(*p)
	}
	ch.Name = cut(ch.Name, 40)
	ch.Message = cut(ch.Message, 2000)
	return ch, true
}

func runSelftest(ctx context.Context, c Config, out chan<- Check) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	cmd := command(ctx, c.Halogenct, "selftest", "--json")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	eachLine(stdout, 1<<20, func(b []byte) {
		if ch, ok := parseCheck(b); ok {
			select {
			case out <- ch:
			case <-ctx.Done():
			}
		}
	})
	return cmd.Wait()
}
