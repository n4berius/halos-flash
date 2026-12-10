package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Paths and commands the console reads. Fixed in production; the tests point them elsewhere.
type Config struct {
	Proc        string // /proc
	Sys         string // /sys
	Dev         string // /dev
	Halos       string // this program as installed (/usr/bin/halos): the selftest and halosd's actions
	Bootc       string // bootc
	Systemctl   string // systemctl
	Release     string // the image's release.env
	Configs     string // /var/srv/configs (Halogen's: read as halogen)
	Models      string // /var/srv/models (Halogen's: read as halogen)
	Etc         string // /etc
	VarLib      string // /var/lib/halos (root's)
	History     string // halos-history.service's state folder (its own user's)
	Usr         string // /usr/share/halogen (templates, option kinds, allowed options)
	HalogenUID  int    // the halogen user; -1 in tests (run as the caller)
	Self        string // this program, run as halogen to read its files
	Endpoint    string // the helper that prints where other machines reach Halogen
	Journal     string // journalctl
	Engine      string // halos-engine.service's live numbers (snapshot.json, its own user's)
	EngineHist  string // halos-engine.service's state folder: Halogen's history (its own user's)
	Health      string // Halogen's /health, straight to the engine
	Mounts      string // the mount table read for Storage (Proc's self/mountinfo)
	Socket      string // halosd's socket, which applies the Settings screen's changes
	Auth        string // halos-auth: the kiosk's sign-in (PAM)
	Boot        string // /boot: GRUB's files and the boot entries (recovery.go)
	GrubCfg     string // halOS's recovery entry, copied to /boot/grub2/custom.cfg
	Unshare     string // unshare(1), for changes to /boot in a mount namespace of their own; "" in tests
	Cryptsetup  string // cryptsetup, to check the boot menu password isn't the disk's passphrase; "" in tests
	Cryptenroll string // systemd-cryptenroll: the recovery passphrase of a TPM-only disk (diskpass.go)
	Getent      string // getent: who is an admin (first-boot setup, accounts.go)
	Useradd     string // useradd, chpasswd, userdel: the first admin account
	Chpasswd    string
	Userdel     string
	Usermod     string // usermod, gpasswd: an account's role (accountmgmt.go)
	Gpasswd     string
	Loginctl    string // ends a demoted or removed account's sessions; "" in tests
	Homes       string // where the first admin's home folder goes (/var/home)
}

func defaultConfig() Config {
	return Config{
		Proc: "/proc", Sys: "/sys", Dev: "/dev",
		Halos: "/usr/bin/halos", Bootc: "/usr/bin/bootc", Systemctl: "/usr/bin/systemctl",
		Release: "/usr/share/halogen/release.env", Configs: "/var/srv/configs", Models: "/var/srv/models",
		Etc: "/etc", VarLib: "/var/lib/halos", History: "/var/lib/private/halos-history", Usr: "/usr/share/halogen", HalogenUID: 970, Self: "/usr/bin/halos", Socket: "/run/halosd/api.sock", Auth: "/usr/libexec/halos/halos-auth", Cryptsetup: "/usr/sbin/cryptsetup",
		Cryptenroll: "/usr/bin/systemd-cryptenroll",
		Endpoint:    "/usr/libexec/halogen/endpoint",
		Journal:     "/usr/bin/journalctl",
		Engine:      "/run/halos-engine/snapshot.json",
		EngineHist:  "/var/lib/private/halos-engine",
		Health:      "http://127.0.0.1:18731/health",
		Mounts:      "/proc/self/mountinfo",
		Boot:        "/boot",
		GrubCfg:     "/usr/share/halos/grub/custom.cfg",
		Unshare:     "/usr/bin/unshare",
		Getent:      "/usr/bin/getent",
		Useradd:     "/usr/sbin/useradd",
		Chpasswd:    "/usr/sbin/chpasswd",
		Userdel:     "/usr/sbin/userdel",
		Usermod:     "/usr/sbin/usermod",
		Gpasswd:     "/usr/bin/gpasswd",
		Loginctl:    "/usr/bin/loginctl",
		Homes:       "/var/home",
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

// --- halOS: bootc and the image's release.env (native.go) -------------------------------------------------------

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

// --- Halogen: its service manager and settings (native.go) ----------------------------------------------------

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

// --- Engine: halos-engine.service's snapshot.json (engine_collect.go) -----------------------
// The collector is Halogen's only reader of /metrics (two of its gauges reset on every read),
// so the console reads what the collector wrote, never /metrics itself.

type Snapshot struct {
	Info   *Info      `json:"info"`
	Cache  *CacheInfo `json:"cache"`
	Latest *Sample    `json:"latest"`
	Events []Event    `json:"events"`
}

type Info struct {
	Model          string   `json:"model"`
	VersionAPI     string   `json:"version_api"`
	VersionEngine  string   `json:"version_engine"`
	Slots          uint64   `json:"slots"`
	SlotCtx        uint64   `json:"slot_ctx"`
	KVPool         uint64   `json:"kv_pool"`
	DrafterDefault string   `json:"drafter_default"`
	PromptCacheMB  float64  `json:"prompt_cache_cap_mb"`
	EngineResp     bool     `json:"engine_responds"`
	NPU            *NPUInfo `json:"npu"`
	UptimeSince    *int64   `json:"uptime_since"`
	LastScrapeOK   *int64   `json:"last_scrape_ok"`
}

// NPUInfo is Halogen's /health "npu" as the collector passes it on: the models it serves and
// those loaded on the NPU now (they load and unload as requests come).
type NPUInfo struct {
	Status   string   `json:"status"`
	Models   []string `json:"models"`
	Loaded   []string `json:"loaded"`
	Queued   float64  `json:"queued"`
	Passes   float64  `json:"passes"`
	Contexts float64  `json:"contexts"`
	Error    *string  `json:"error"`
}

// CacheInfo is Halogen's /cache as the collector keeps it (every 5 s).
type CacheInfo struct {
	T             int64   `json:"t"`
	Entries       float64 `json:"entries"`
	MaxEntries    float64 `json:"max_entries"`
	Bytes         float64 `json:"bytes"`
	Hits          float64 `json:"hits"`
	Misses        float64 `json:"misses"`
	Evicted       float64 `json:"evicted"`
	Refused       float64 `json:"refused"`
	HitRate       float64 `json:"hit_rate"`
	TokenHitRate  float64 `json:"token_hit_rate"`
	PromptTokSave float64 `json:"prompt_tokens_saved"`
	Pool          struct {
		Positions      float64 `json:"positions"`
		Used           float64 `json:"used"`
		BusyRegions    float64 `json:"busy_regions"`
		HeldRegions    float64 `json:"held_regions"`
		WaitingForRoom float64 `json:"waiting_for_room"`
		Relocated      float64 `json:"relocated"`
	} `json:"pool"`
}

type Event struct {
	T      int64   `json:"t"`
	Kind   string  `json:"kind"`
	From   *string `json:"from"`
	To     *string `json:"to"`
	Detail *string `json:"detail"`
}

type Sample struct {
	T                 int64    `json:"t"`
	Status            string   `json:"status"`
	BusySlots         *float64 `json:"busy_slots"`
	Queued            *float64 `json:"queued"`
	KVUsed            *float64 `json:"kv_used"`
	KVReserved        *float64 `json:"kv_reserved"`
	KVUse             *float64 `json:"kv_use"`
	GenSpeed          *float64 `json:"gen_speed"`
	Throughput        *float64 `json:"throughput"`
	PrefillSpeed      *float64 `json:"prefill_speed"`
	PrefillThroughput *float64 `json:"prefill_throughput"`
	RequestsPerMin    *float64 `json:"requests_per_min"`
	MeanService       *float64 `json:"mean_service_time"`
	CacheHitRate      *float64 `json:"prompt_cache_hit_rate"`
	DraftAcceptance   *float64 `json:"draft_acceptance"`
	BusyFor           *float64 `json:"busy_for"`
	KVWaiting         *float64 `json:"kv_waiting"`
	CacheEntries      *float64 `json:"cache_entries"`
	CacheBytes        *float64 `json:"cache_bytes"`
	CacheStatsAge     *float64 `json:"cache_stats_age"`
	CacheDiskOn       *float64 `json:"cache_disk_enabled"`
	CacheDiskBytes    *float64 `json:"cache_disk_bytes"`
	CacheDiskBudget   *float64 `json:"cache_disk_budget"`
	CacheLookupRate   *float64 `json:"cache_lookup_hit_rate"`
	Totals            *Totals  `json:"totals"`
}

// Totals are Halogen's counters since the collector first saw it, carried across its restarts.
type Totals struct {
	Requests           float64 `json:"requests"`
	PromptTokens       float64 `json:"prompt_tokens"`
	PredictedTokens    float64 `json:"predicted_tokens"`
	CachedTokens       float64 `json:"cached_tokens"`
	DraftTokens        float64 `json:"draft_tokens"`
	DraftAccepted      float64 `json:"draft_accepted"`
	StructuredRequests float64 `json:"structured_requests"`
	CacheHits          float64 `json:"cache_hits"`
	CacheMisses        float64 `json:"cache_misses"`
	CacheEvicted       float64 `json:"cache_evicted"`
	CacheRewrites      float64 `json:"cache_rewrites"`
	CacheDiskHits      float64 `json:"cache_disk_hits"`
	CacheDiskCuts      float64 `json:"cache_disk_cut_backs"`
}

// tileFields are the Sample numbers drawn with a history (the Engine screen's tiles).
var tileFields = []string{"gen_speed", "throughput", "prefill_speed", "prefill_throughput", "busy_slots",
	"queued", "busy_for", "kv_use", "prompt_cache_hit_rate", "draft_acceptance", "requests_per_min", "mean_service_time"}

func (s *Sample) field(name string) *float64 {
	return map[string]*float64{
		"gen_speed": s.GenSpeed, "throughput": s.Throughput, "prefill_speed": s.PrefillSpeed,
		"prefill_throughput": s.PrefillThroughput, "busy_slots": s.BusySlots, "queued": s.Queued,
		"busy_for": s.BusyFor, "kv_use": s.KVUse, "prompt_cache_hit_rate": s.CacheHitRate,
		"draft_acceptance": s.DraftAcceptance, "requests_per_min": s.RequestsPerMin, "mean_service_time": s.MeanService,
	}[name]
}

// Only the address asked: no redirects, no proxy from the environment. When Halogen is stopped,
// another local user could listen on its port; the answer is then only whether it said 200.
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

// readEngine reads the collector's snapshot.json: its own user's file, so no link, a plain file,
// at most 4 MiB, and only numbers and short strings come out of it. Older than 15 s means the
// collector has stopped.
func readEngine(c Config, now time.Time) (engSnapshot, error) {
	var s engSnapshot
	b, err := readOwn(c.Engine, 4<<20)
	if err != nil {
		if os.IsNotExist(err) {
			return s, errors.New("no numbers from halos-engine.service yet")
		}
		return s, errors.New(cut(clean(err.Error()), 120))
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return engSnapshot{}, errors.New("halos-engine.service's snapshot doesn't read")
	}
	s.sanitize()
	if age := now.Sub(time.UnixMilli(s.Written)); age > 15*time.Second {
		return s, fmt.Errorf("halos-engine.service stopped writing %s ago", age.Round(time.Second))
	}
	return s, nil
}

func readSnapshot(ctx context.Context, c Config) (Snapshot, error) {
	s, err := readEngine(c, time.Now())
	return s.Snapshot, err
}

// The collector's own user writes the snapshot, so it is trusted with numbers only: every
// number is made finite and kept within
// [0, maxNum] (a negative count would become a huge repeat count when drawn), lists are cut
// and strings shortened before anything uses them.
const (
	maxNum  = 1e12
	maxList = 64
	maxStr  = 256
)

func fnum(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	return min(v, maxNum)
}

func fptr(p *float64) {
	if p != nil {
		*p = fnum(*p)
	}
}

func fstr(s *string) {
	if len(*s) > maxStr {
		*s = (*s)[:maxStr]
	}
}

func fstrp(s *string) {
	if s != nil {
		fstr(s)
	}
}

func flist(l []string) []string {
	if len(l) > maxList {
		l = l[:maxList]
	}
	for i := range l {
		fstr(&l[i])
	}
	return l
}

func (s *Snapshot) sanitize() {
	if in := s.Info; in != nil {
		for _, p := range []*string{&in.Model, &in.VersionAPI, &in.VersionEngine, &in.DrafterDefault} {
			fstr(p)
		}
		in.Slots, in.SlotCtx, in.KVPool = min(in.Slots, 1<<20), min(in.SlotCtx, 1<<40), min(in.KVPool, 1<<40)
		in.PromptCacheMB = fnum(in.PromptCacheMB)
		if n := in.NPU; n != nil {
			fstr(&n.Status)
			fstrp(n.Error)
			n.Models, n.Loaded = flist(n.Models), flist(n.Loaded)
			n.Queued, n.Passes, n.Contexts = fnum(n.Queued), fnum(n.Passes), fnum(n.Contexts)
		}
	}
	if c := s.Cache; c != nil {
		for _, p := range []*float64{&c.Entries, &c.MaxEntries, &c.Bytes, &c.Hits, &c.Misses, &c.Evicted, &c.Refused,
			&c.PromptTokSave, &c.Pool.Positions, &c.Pool.Used, &c.Pool.BusyRegions, &c.Pool.HeldRegions,
			&c.Pool.WaitingForRoom, &c.Pool.Relocated} {
			*p = fnum(*p)
		}
		c.HitRate, c.TokenHitRate = min(fnum(c.HitRate), 1), min(fnum(c.TokenHitRate), 1)
	}
	if l := s.Latest; l != nil {
		fstr(&l.Status)
		for _, p := range []*float64{l.BusySlots, l.Queued, l.KVUsed, l.KVReserved, l.KVUse, l.GenSpeed, l.Throughput,
			l.PrefillSpeed, l.PrefillThroughput, l.RequestsPerMin, l.MeanService, l.CacheHitRate, l.DraftAcceptance,
			l.BusyFor, l.KVWaiting, l.CacheEntries, l.CacheBytes, l.CacheStatsAge, l.CacheDiskOn, l.CacheDiskBytes,
			l.CacheDiskBudget, l.CacheLookupRate} {
			fptr(p)
		}
		if t := l.Totals; t != nil {
			for _, p := range []*float64{&t.Requests, &t.PromptTokens, &t.PredictedTokens, &t.CachedTokens,
				&t.CacheRewrites, &t.CacheDiskHits, &t.CacheDiskCuts, &t.DraftTokens, &t.DraftAccepted,
				&t.StructuredRequests, &t.CacheHits, &t.CacheMisses, &t.CacheEvicted} {
				*p = fnum(*p)
			}
		}
	}
	if len(s.Events) > maxList {
		s.Events = s.Events[:maxList] // newest first
	}
	for i := range s.Events {
		e := &s.Events[i]
		fstr(&e.Kind)
		fstrp(e.From)
		fstrp(e.To)
		fstrp(e.Detail)
	}
}

// readSeries gives Halogen's tile numbers over the n steps before now, oldest first (NaN where
// none): the last 4 minutes from the snapshot's sparklines (2 s apart), longer spans from the
// collector's history files.
func readSeries(ctx context.Context, c Config, now time.Time, n int, step time.Duration) (map[string][]float64, error) {
	if n < 1 || step <= 0 {
		return nil, errors.New("no span")
	}
	if step < engRecentStep || time.Duration(n)*step > engRecentN*engRecentStep {
		h := readHistoryCols(c.EngineHist, engCols, now.Add(-time.Duration(n)*step), now, n)
		// The files alone can't tell a quiet engine from a stopped collector: the snapshot can.
		if _, err := readEngine(c, now); err != nil {
			return h, err
		}
		return h, nil
	}
	s, err := readEngine(c, now)
	if err != nil {
		return nil, err
	}
	group := int(step / engRecentStep)
	out := map[string][]float64{}
	for _, f := range tileFields {
		col := s.Recent[f]
		if len(col) > engRecentN {
			col = col[len(col)-engRecentN:]
		}
		h := make([]float64, 0, n)
		for end := len(col); end > 0 && len(h) < n; end -= group {
			sum, k := 0.0, 0
			for _, v := range col[max(0, end-group):end] {
				if v != nil && !math.IsNaN(*v) && !math.IsInf(*v, 0) {
					sum, k = sum+fnum(*v), k+1
				}
			}
			if k > 0 {
				h = append(h, sum/float64(k))
			} else {
				h = append(h, math.NaN())
			}
		}
		for i, j := 0, len(h)-1; i < j; i, j = i+1, j-1 {
			h[i], h[j] = h[j], h[i]
		}
		out[f] = h
	}
	return out, nil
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

type Mem struct{ Total, Available, SwapTotal, SwapFree uint64 } // bytes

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
		case "SwapTotal":
			m.SwapTotal = n * 1024
		case "SwapFree":
			m.SwapFree = n * 1024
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
	Mount, Device, FSType string
	Used, Total           uint64
}

// readDisks lists every mounted file system that lives on a block device (a source under
// /dev), once each: bind mounts of the same device (bootc's /etc and /var from /sysroot,
// containers' volumes) share its major:minor, and the mount of the device's own top folder
// wins, else the shortest path. Pseudo file systems (proc, tmpfs, overlay, composefs) have no
// /dev source and are left out; so are network file systems, whose statfs could hang.
func readDisks(mountinfo string) []Disk {
	f, err := os.Open(mountinfo)
	if err != nil {
		return nil
	}
	defer f.Close()
	type mnt struct {
		root, point, fstype, source string
	}
	best := map[string]mnt{}
	sc := bufio.NewScanner(io.LimitReader(f, 8<<20))
	sc.Buffer(make([]byte, 64<<10), 64<<10)
	for sc.Scan() {
		// id parent major:minor root mountpoint options [optional...] - fstype source superopts
		pre, post, ok := strings.Cut(sc.Text(), " - ")
		a, b := strings.Fields(pre), strings.Fields(post)
		// The source is whatever the mounter named (FUSE's fsname=/dev/… too), so the file
		// system type must also be a disk's: a FUSE daemon that never answers statfs would
		// otherwise hang this read.
		if !ok || len(a) < 5 || len(b) < 2 || !strings.HasPrefix(b[1], "/dev/") || !diskFS[b[0]] {
			continue
		}
		m := mnt{unescapeMount(a[3]), unescapeMount(a[4]), b[0], unescapeMount(b[1])}
		old, seen := best[a[2]]
		better := !seen ||
			(m.root == "/") != (old.root == "/") && m.root == "/" ||
			(m.root == "/") == (old.root == "/") && len(m.point) < len(old.point)
		if better {
			best[a[2]] = m
		}
	}
	var out []Disk
	for _, m := range best {
		var st syscall.Statfs_t
		if err := syscall.Statfs(m.point, &st); err != nil || st.Blocks == 0 {
			continue
		}
		bs := uint64(st.Bsize)
		dev := strings.TrimPrefix(m.source, "/dev/")
		dev = strings.TrimPrefix(dev, "mapper/")
		out = append(out, Disk{Mount: m.point, Device: dev, FSType: m.fstype,
			Total: st.Blocks * bs, Used: (st.Blocks - st.Bfree) * bs})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Mount < out[j].Mount })
	return out
}

var diskFS = map[string]bool{"xfs": true, "ext2": true, "ext3": true, "ext4": true, "btrfs": true,
	"vfat": true, "exfat": true, "f2fs": true, "ntfs3": true}

// unescapeMount undoes the kernel's octal escapes in mountinfo (\040 for a space).
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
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
	if l.Priority == 3 && (str("CONTAINER_NAME") != "" || strings.HasPrefix(l.Unit, "970/")) {
		l.Priority = stderrLevel(l.Text)
	}
	return l, true
}

// pollLine: one of the engine collector's own polls in Halogen's access log (`"GET /cache
// HTTP/1.1" 200`, every few seconds; also /metrics and /health). Every client reaches Halogen
// through the same bridge address, so only the path and a 2xx answer tell them apart; the
// console's log views leave these out (the journal keeps them). A failed poll still shows.
var pollLine = regexp.MustCompile(`"(GET|HEAD) /(cache|metrics|health)(\?[^ "]*)? HTTP/[0-9.]+" 2[0-9][0-9]\b`)

func isPoll(l LogLine) bool {
	return strings.HasPrefix(l.Unit, "970/") && pollLine.MatchString(l.Text)
}

// stderrLevel: a container's (Halogen's) standard error reaches the journal as errors
// (priority 3) whatever it says, and Halogen writes its whole log there, so the Logs screen
// showed uvicorn's "INFO:" lines and plain notes in red (a real machine, December 2026). The
// line's own level word decides; a line without one is an error only when it says so.
func stderrLevel(t string) int {
	switch u := strings.ToUpper(strings.TrimSpace(t)); {
	case strings.HasPrefix(u, "INFO") || strings.HasPrefix(u, "DEBUG"):
		return 6
	case strings.HasPrefix(u, "WARN"):
		return 4
	case strings.HasPrefix(u, "ERROR") || strings.HasPrefix(u, "CRITICAL") || strings.HasPrefix(u, "FATAL") ||
		strings.HasPrefix(u, "TRACEBACK") || strings.HasPrefix(u, "PANIC"):
		return 3
	case strings.Contains(u, "ERROR") || strings.Contains(u, "FAILED") || strings.Contains(u, "EXCEPTION"):
		return 3
	case strings.Contains(u, "WARNING"):
		return 4
	}
	return 6
}

// journalTail reads the newest lines of a source that keep accepts, at most n of them, and the
// cursor of the newest entry read. It asks journalctl for 20 times as many (at most 10,000):
// the engine collector's polls (isPoll) come about twice a second, so the newest n entries
// alone would hold almost nothing else.
func journalTail(ctx context.Context, c Config, src LogSource, n int, keep func(LogLine) bool) ([]LogLine, string, error) {
	cmd := command(ctx, c.Journal, append([]string{"--no-pager", "-o", "json", "-n", strconv.Itoa(min(n*20, 10000))}, src.Args...)...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, "", err
	}
	if err := cmd.Start(); err != nil {
		return nil, "", err
	}
	var out []LogLine
	cursor := ""
	eachLine(stdout, 1<<20, func(b []byte) {
		var e struct {
			Cursor string `json:"__CURSOR"`
		}
		if json.Unmarshal(b, &e) == nil && e.Cursor != "" {
			cursor = e.Cursor
		}
		if l, ok := parseJournal(b); ok && keep(l) {
			out = append(out, l)
			if len(out) > n {
				out = out[len(out)-n:]
			}
		}
	})
	return out, cursor, cmd.Wait()
}

// shown: a line the log views show. The warnings sources ask journalctl for priority 4 and
// worse; stderrLevel may have lowered a line since.
func shown(src LogSource) func(LogLine) bool {
	warnings := slices.Contains(src.Args, "--priority=warning")
	return func(l LogLine) bool { return (!warnings || l.Priority <= 4) && !isPoll(l) }
}

// followJournal sends the last lines of a source, then new ones, until ctx ends. A line longer
// than 1 MiB is skipped, and the lines after it still come. The last lines come from
// journalTail; the new ones from the entry after its cursor (journalctl -f --no-tail
// --after-cursor), so none is lost or sent twice in between.
func followJournal(ctx context.Context, c Config, src LogSource, n int, out chan<- LogLine) error {
	keep := shown(src)
	send := func(l LogLine) {
		select {
		case out <- l:
		case <-ctx.Done():
		}
	}
	args := []string{"--no-pager", "-o", "json", "-n", strconv.Itoa(n), "-f"}
	if last, cursor, err := journalTail(ctx, c, src, n, keep); err == nil && cursor != "" {
		for _, l := range last {
			send(l)
		}
		args = []string{"--no-pager", "-o", "json", "-f", "--no-tail", "--after-cursor=" + cursor}
	}
	cmd := command(ctx, c.Journal, append(args, src.Args...)...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	eachLine(stdout, 1<<20, func(b []byte) {
		if l, ok := parseJournal(b); ok && keep(l) {
			send(l)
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

// --- Selftest: halos selftest --json --------------------------------------------------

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
	cmd := command(ctx, c.Halos, "selftest", "--json")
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
