package main

// Halogen's numbers: `halos collect-engine` (halos-engine.service, a user of its own that can
// reach only this machine) is the one reader of Halogen's /metrics. Two of its gauges are
// worked out over the time since the last read, so a second reader would spoil both
// (halogen-dashboard's ADR 0001, which this replaces). It also reads /health every 2 s and
// /cache every 5 s, and keeps:
//   /run/halos-engine/snapshot.json   the live numbers, every second (the console's Engine screen)
//   <state>/raw-YYYY-MM-DD.csv        a row every 10 s, kept 2 days
//   <state>/min-YYYY-MM-DD.csv        one-minute averages, kept 30 days
//   <state>/events.jsonl              restarts, outages and status changes, kept 30 days
//   <state>/tracker.json              the running totals, so a restart of this service keeps them
//
// The counting (counters carried across Halogen's restarts, exact prefill and decode seconds
// from the windowed gauges, rates over 30 s) is a Go port of halogen-dashboard's collector
// (github.com/Quat3rnion/halogen-dashboard, crates/collector/src/rates.rs and collector.rs,
// by Quaternion, MIT or Apache-2.0).

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

var engCounters = [11]string{
	"halogen:requests_total",
	"llamacpp:prompt_tokens_total",
	"llamacpp:tokens_predicted_total",
	"halogen:prompt_tokens_cached_total",
	"halogen:draft_tokens_total",
	"halogen:draft_tokens_accepted_total",
	"halogen:structured_requests_total",
	"llamacpp:prompt_seconds_total",
	"llamacpp:tokens_predicted_seconds_total",
	"halogen:draft_list_tokens_total",
	"halogen:draft_list_misses_total",
}

var engCacheCounters = [6]string{
	"halogen:cache_hits_total",
	"halogen:cache_misses_total",
	"halogen:cache_evicted_total",
	"halogen:cache_last_message_rewrites_total",
	"halogen:cache_disk_hits_total",
	"halogen:cache_disk_cut_back_total",
}

// engCols are the columns of the engine's history files: the console's tiles, then the KV
// pool, the prompt cache and whether Halogen answered (1 up, 0.5 degraded, 0 down).
var engCols = append(append([]string{}, tileFields...), "kv_used", "kv_reserved", "cache_entries",
	"cache_bytes", "cache_lookup_hit_rate", "up")

const (
	engRecentStep = 2 * time.Second
	engRecentN    = 120 // 4 minutes at engRecentStep, for the sparklines
	engEventsKeep = 100
)

// parseMetrics reads Prometheus text: name (labels included) and value, finite values only.
func parseMetrics(text string) map[string]float64 {
	m := map[string]float64{}
	for _, l := range strings.Split(text, "\n") {
		f := strings.Fields(l)
		if len(f) < 2 || strings.HasPrefix(f[0], "#") {
			continue
		}
		v, err := strconv.ParseFloat(f[1], 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		m[f[0]] = v
	}
	return m
}

func getf(m map[string]float64, k string) *float64 {
	if v, ok := m[k]; ok {
		return &v
	}
	return nil
}

func ratioP(n, d float64) *float64 {
	if d > 0 {
		v := n / d
		return &v
	}
	return nil
}

func valP(v float64) *float64 { return &v }

type engFrame struct {
	s      Sample
	c      [11]float64
	cc     [6]*float64
	pool   *float64
	seg    int64
	status string
}

// engTracker carries Halogen's counters across its restarts (a counter going down is a
// restart: the totals so far become an offset) and works out rates over the last 30 s.
type engTracker struct {
	Prev     map[string]float64 `json:"prev"`
	Off      [11]float64        `json:"offsets"`
	Adj      [11]float64        `json:"adjusted"`
	COff     [6]float64         `json:"cache_offsets"`
	CAdj     [6]float64         `json:"cache_adjusted"`
	Exact    [2]float64         `json:"exact_seconds"`
	Restarts uint64             `json:"restarts"`
	Seg      int64              `json:"segment"`
	Outage   bool               `json:"outage"`
	hist     []engFrame
}

// sample takes one read of /metrics at t (ms); m nil means it didn't answer.
func (k *engTracker) sample(t int64, m map[string]float64, status string) (engFrame, bool) {
	if k.Prev == nil {
		k.Prev = map[string]float64{}
	}
	if m == nil {
		k.hist = nil
		k.Outage = true
		return engFrame{s: Sample{T: t, Status: "down"}, status: "down"}, false
	}
	restart := false
	for _, n := range engCounters {
		v, ok := m[n]
		p, okp := k.Prev[n]
		if ok && okp && v < p {
			restart = true
		}
	}
	initial := len(k.Prev) == 0
	if initial || k.Outage {
		k.Seg = t
	}
	if restart {
		k.Restarts++
		k.Off = k.Adj
		k.COff = k.CAdj
		k.Prev = map[string]float64{}
	}
	var cc [6]*float64
	for i, n := range engCacheCounters {
		if v, ok := m[n]; ok {
			if p, okp := k.Prev[n]; okp && v < p {
				k.COff[i] = k.CAdj[i]
			}
			k.CAdj[i] = k.COff[i] + v
			cc[i] = valP(k.CAdj[i])
			k.Prev[n] = v
		}
	}
	before := k.Adj
	for i, n := range engCounters {
		if v, ok := m[n]; ok {
			k.Adj[i] = k.Off[i] + v
		}
	}
	for _, x := range []struct {
		s, tok, sec int
		gauge       string
	}{{0, 1, 7, "llamacpp:prompt_tokens_seconds"}, {1, 2, 8, "llamacpp:predicted_tokens_seconds"}} {
		dt := k.Adj[x.tok] - before[x.tok]
		g := m[x.gauge]
		switch {
		case initial:
			k.Exact[x.s] = k.Adj[x.sec]
		case g > 0 && !k.Outage:
			k.Exact[x.s] += dt / g
		default:
			k.Exact[x.s] += math.Max(k.Adj[x.sec]-before[x.sec], 0)
		}
	}
	for _, n := range engCounters {
		if v, ok := m[n]; ok {
			k.Prev[n] = v
		}
	}
	k.Outage = false
	c := k.Adj
	c[7], c[8] = k.Exact[0], k.Exact[1]
	tot := &Totals{Requests: c[0], PromptTokens: c[1], PredictedTokens: c[2], CachedTokens: c[3],
		DraftTokens: c[4], DraftAccepted: c[5], StructuredRequests: c[6],
		CacheHits: k.CAdj[0], CacheMisses: k.CAdj[1], CacheEvicted: k.CAdj[2], CacheRewrites: k.CAdj[3],
		CacheDiskHits: k.CAdj[4], CacheDiskCuts: k.CAdj[5]}
	f := engFrame{status: status, c: c, cc: cc, pool: getf(m, "halogen:kv_pool_positions"), seg: k.Seg, s: Sample{
		T: t, Status: status,
		BusySlots: getf(m, "llamacpp:requests_processing"), Queued: getf(m, "llamacpp:requests_deferred"),
		KVUsed: getf(m, "llamacpp:kv_cache_tokens"), KVReserved: getf(m, "halogen:kv_pool_reserved_tokens"),
		KVUse: getf(m, "llamacpp:kv_cache_usage_ratio"), Totals: tot,
		BusyFor: getf(m, "halogen:busy_for_seconds"), KVWaiting: getf(m, "halogen:kv_pool_waiting_for_room"),
		CacheEntries: getf(m, "halogen:cache_entries"), CacheBytes: getf(m, "halogen:cache_bytes"),
		CacheStatsAge: getf(m, "halogen:cache_stats_age_seconds"), CacheDiskOn: getf(m, "halogen:cache_disk_enabled"),
		CacheDiskBytes: getf(m, "halogen:cache_disk_bytes"), CacheDiskBudget: getf(m, "halogen:cache_disk_budget_bytes"),
	}}
	for len(k.hist) > 1 && k.hist[1].s.T <= t-30_000 {
		k.hist = k.hist[1:]
	}
	if len(k.hist) > 0 {
		applyRates(&f.s, k.hist[0], f)
	}
	k.hist = append(k.hist, f)
	return f, restart
}

func applyRates(s *Sample, first, last engFrame) {
	if first.seg != last.seg || first.status == "down" || last.status == "down" {
		return
	}
	wall := float64(last.s.T-first.s.T) / 1000
	if wall <= 0 {
		return
	}
	var d [11]float64
	for i := range d {
		d[i] = math.Max(last.c[i]-first.c[i], 0)
	}
	s.GenSpeed = ratioP(d[2], d[8])
	s.Throughput = valP(d[2] / wall)
	s.PrefillSpeed = ratioP(d[1], d[7])
	s.PrefillThroughput = valP(d[1] / wall)
	s.RequestsPerMin = valP(d[0] / wall * 60)
	s.MeanService = ratioP(d[7]+d[8], d[0])
	s.CacheHitRate = ratioP(d[3], d[3]+d[1])
	s.DraftAcceptance = ratioP(d[5], d[4])
	if first.cc[0] != nil && last.cc[0] != nil && first.cc[1] != nil && last.cc[1] != nil {
		h := math.Max(*last.cc[0]-*first.cc[0], 0)
		mi := math.Max(*last.cc[1]-*first.cc[1], 0)
		s.CacheLookupRate = ratioP(h, h+mi)
	}
}

// degradedReason is why a /health answer means degraded, or "" when every part says ok.
func degradedReason(h map[string]any) string {
	str := func(v any) string { s, _ := v.(string); return s }
	eng, _ := h["engine"].(map[string]any)
	status, hasStatus := h["status"]
	if (eng != nil && eng["responds"] == false) || (hasStatus && status != nil && status != "ok") {
		st := str(status)
		if st == "" {
			st = "unknown"
		}
		why := ""
		if eng != nil && str(eng["detail"]) != "" {
			why = ": " + str(eng["detail"])
		}
		return "engine " + st + why
	}
	npu, _ := h["npu"].(map[string]any)
	if npu == nil || npu["status"] == "ok" {
		return ""
	}
	st := str(npu["status"])
	if st == "" {
		st = "unknown"
	}
	why := ""
	if e := str(npu["error"]); e != "" {
		why = ": " + e
	}
	return "NPU " + st + why
}

// engCollector is the whole service's state.
type engCollector struct {
	url, key     string
	run, dir     string
	client       *http.Client
	tr           engTracker
	snap         Snapshot
	health       string // up or degraded, from /health
	healthWhy    string
	uptimeSince  *int64
	lastOK       *int64
	outage       bool
	model        string
	recent       map[string][]*float64
	min          minute
	day          string
	lastRaw      time.Time
	lastSave     time.Time
	tick         int
	gaugesFailed int
}

type engCheckpoint struct {
	Tracker     engTracker `json:"tracker"`
	UptimeSince *int64     `json:"uptime_since"`
	LastOK      *int64     `json:"last_scrape_ok"`
	Outage      bool       `json:"outage"`
}

func newEngCollector(url, key, run, dir string) *engCollector {
	k := &engCollector{url: strings.TrimSuffix(url, "/"), key: key, run: run, dir: dir, health: "up",
		recent: map[string][]*float64{}}
	k.client = &http.Client{
		Transport:     &http.Transport{Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	if b, err := readOwn(filepath.Join(dir, "tracker.json"), 1<<20); err == nil {
		var cp engCheckpoint
		if json.Unmarshal(b, &cp) == nil {
			k.tr, k.uptimeSince, k.lastOK, k.outage = cp.Tracker, cp.UptimeSince, cp.LastOK, cp.Outage
		}
	}
	k.snap.Events = loadEvents(filepath.Join(dir, "events.jsonl"), engEventsKeep)
	return k
}

// readOwn reads a file of this service's own folder: no link, plain file, at most n bytes.
func readOwn(p string, n int64) ([]byte, error) {
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a plain file", p)
	}
	return io.ReadAll(io.LimitReader(f, n))
}

// writeOwn replaces a file of the service's own folder through a new name of its own.
func writeOwn(p string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+".*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync() // tracker.json must survive a power cut (the snapshot is on tmpfs: no cost)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(f.Name(), 0o600)
	}
	if err == nil {
		err = os.Rename(f.Name(), p)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

func (k *engCollector) get(ctx context.Context, path string, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, k.url+path, nil)
	if err != nil {
		return nil, err
	}
	if k.key != "" {
		req.Header.Set("Authorization", "Bearer "+k.key)
	}
	resp, err := k.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

func (k *engCollector) event(e Event) {
	e.Detail = cutp(e.Detail)
	e.From, e.To = cutp(e.From), cutp(e.To)
	k.snap.Events = append([]Event{e}, k.snap.Events...)
	if len(k.snap.Events) > engEventsKeep {
		k.snap.Events = k.snap.Events[:engEventsKeep]
	}
	if b, err := json.Marshal(e); err == nil {
		// At most histFileMax: a Halogen that flaps can't fill the disk (the daily prune trims it).
		appendLine(filepath.Join(k.dir, "events.jsonl"), append(b, '\n'), histFileMax)
	}
}

func strp(s string) *string { return &s }

// cutText keeps at most maxStr bytes of text from Halogen (whole characters), so nothing it says
// can grow the events file or the snapshot past what the console reads.
func cutText(s string) string {
	if len(s) <= maxStr {
		return s
	}
	s = s[:maxStr]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

func cutp(p *string) *string {
	if p == nil {
		return nil
	}
	return strp(cutText(*p))
}

// scrapeMetrics is one read of /metrics at t (ms); text nil when it didn't answer.
func (k *engCollector) scrapeMetrics(t int64, text []byte) {
	var m map[string]float64
	if text != nil {
		m = parseMetrics(string(text))
		if _, ok := m["llamacpp:prompt_tokens_total"]; !ok {
			m = nil
		} else if _, ok := m["llamacpp:tokens_predicted_total"]; !ok {
			m = nil
		}
	}
	var old string
	if k.snap.Latest != nil {
		old = k.snap.Latest.Status
	}
	status := k.health
	if m == nil {
		status = "down"
	}
	f, restart := k.tr.sample(t, m, status)
	if restart {
		k.event(Event{T: t, Kind: "restart"})
		k.uptimeSince = &t
	}
	if m == nil && !k.outage {
		k.event(Event{T: t, Kind: "outage_start", Detail: strp("Halogen /metrics did not answer")})
		k.outage = true
	}
	if m != nil {
		if k.outage {
			k.event(Event{T: t, Kind: "outage_end"})
			k.uptimeSince = &t
		}
		k.outage = false
		k.lastOK = &t
		if k.uptimeSince == nil {
			k.uptimeSince = &t
		}
	}
	if old != "" && old != status {
		e := Event{T: t, Kind: "status_change", From: strp(old), To: strp(status)}
		switch status {
		case "degraded":
			e.Detail = strp(k.healthWhy)
		case "down":
			e.Detail = strp("Halogen /metrics did not answer")
		}
		k.event(e)
	}
	if in := k.snap.Info; in != nil {
		in.UptimeSince, in.LastScrapeOK = k.uptimeSince, k.lastOK
	}
	s := f.s
	k.snap.Latest = &s
	k.store(time.UnixMilli(t), f)
	if restart || time.UnixMilli(t).Sub(k.lastSave) >= time.Minute {
		k.lastSave = time.UnixMilli(t)
		if b, err := json.Marshal(engCheckpoint{k.tr, k.uptimeSince, k.lastOK, k.outage}); err == nil {
			writeOwn(filepath.Join(k.dir, "tracker.json"), b)
		}
	}
}

func (k *engCollector) scrapeHealth(body []byte, models []byte) {
	var h map[string]any
	if body == nil || json.Unmarshal(body, &h) != nil || h == nil {
		k.health, k.healthWhy = "degraded", "Halogen /health did not answer"
		return
	}
	k.healthWhy = cutText(degradedReason(h))
	k.health = "up"
	if k.healthWhy != "" {
		k.health = "degraded"
	}
	if k.model == "" && models != nil {
		var v struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if json.Unmarshal(models, &v) == nil && len(v.Data) > 0 {
			k.model = cutText(v.Data[0].ID)
		}
	}
	var in struct {
		Model   string `json:"model"`
		Version struct {
			API    string `json:"api"`
			Engine string `json:"engine"`
		} `json:"version"`
		Slots          uint64 `json:"slots"`
		SlotCtx        uint64 `json:"slot_ctx"`
		KVPool         uint64 `json:"kv_pool_positions"`
		DrafterDefault string `json:"drafter_default"`
		PromptCache    struct {
			CapMB float64 `json:"cap_mb"`
		} `json:"prompt_cache"`
		Engine struct {
			Responds bool `json:"responds"`
		} `json:"engine"`
		NPU *NPUInfo `json:"npu"`
	}
	json.Unmarshal(body, &in)
	info := &Info{Model: cutText(in.Model), VersionAPI: cutText(in.Version.API), VersionEngine: cutText(in.Version.Engine), Slots: in.Slots,
		SlotCtx: in.SlotCtx, KVPool: in.KVPool, DrafterDefault: cutText(in.DrafterDefault), PromptCacheMB: in.PromptCache.CapMB,
		EngineResp: in.Engine.Responds, NPU: in.NPU, UptimeSince: k.uptimeSince, LastScrapeOK: k.lastOK}
	if info.Model == "" {
		info.Model = k.model
	}
	k.snap.Info = info
}

func (k *engCollector) scrapeCache(t int64, body []byte) {
	var c CacheInfo
	if body == nil || json.Unmarshal(body, &c) != nil {
		return
	}
	c.T = t
	k.snap.Cache = &c
}

func engRow(f engFrame) []float64 {
	v := make([]float64, len(engCols))
	for i, col := range engCols {
		v[i] = math.NaN()
		var p *float64
		switch col {
		case "kv_used":
			p = f.s.KVUsed
		case "kv_reserved":
			p = f.s.KVReserved
		case "cache_entries":
			p = f.s.CacheEntries
		case "cache_bytes":
			p = f.s.CacheBytes
		case "cache_lookup_hit_rate":
			p = f.s.CacheLookupRate
		case "up":
			p = valP(map[string]float64{"up": 1, "degraded": 0.5}[f.status])
		default:
			p = f.s.field(col)
		}
		if p != nil {
			v[i] = *p
		}
	}
	return v
}

// store keeps the sparklines' last minutes in memory and a row every 10 s on disk.
func (k *engCollector) store(now time.Time, f engFrame) {
	k.tick++
	if k.tick%int(engRecentStep/time.Second) == 0 {
		for _, col := range tileFields {
			var p *float64
			if v := f.s.field(col); v != nil {
				x := *v
				p = &x
			}
			r := append(k.recent[col], p)
			if len(r) > engRecentN {
				r = r[len(r)-engRecentN:]
			}
			k.recent[col] = r
		}
	}
	// Ticks arrive a little late or early: half a second's slack keeps rows 10 s apart.
	if now.Sub(k.lastRaw) < collectEvery-500*time.Millisecond {
		return
	}
	k.lastRaw = now
	v := engRow(f)
	at := now.Unix() / 60 * 60
	if k.min.at != 0 && k.min.at != at && k.min.sum != nil {
		appendRowCols(k.dir, "min", engCols, time.Unix(k.min.at, 0), csvRow(k.min.at, k.min.avg()))
	}
	if k.min.at != at {
		k.min = minute{at: at}
	}
	k.min.add(v)
	if d := now.UTC().Format("2006-01-02"); d != k.day {
		k.day = d
		prune(k.dir, now)
		pruneEvents(filepath.Join(k.dir, "events.jsonl"), now.Add(-minDays*24*time.Hour).UnixMilli())
	}
	appendRowCols(k.dir, "raw", engCols, now, csvRow(now.Unix(), v))
}

// engSnapshot is what snapshot.json holds: the live snapshot plus the sparklines.
type engSnapshot struct {
	Snapshot
	Recent     map[string][]*float64 `json:"recent"`
	RecentStep int                   `json:"recent_step_s"`
	Restarts   uint64                `json:"restarts"`
	Written    int64                 `json:"written"`
}

func (k *engCollector) publish(now time.Time) error {
	b, err := json.Marshal(engSnapshot{Snapshot: k.snap, Recent: k.recent, RecentStep: int(engRecentStep / time.Second),
		Restarts: k.tr.Restarts, Written: now.UnixMilli()})
	if err != nil {
		return err
	}
	return writeOwn(filepath.Join(k.run, "snapshot.json"), b)
}

// step is one second's work: /metrics every time, /health every 2 s, /cache every 5 s.
func (k *engCollector) step(ctx context.Context, now time.Time, n int) error {
	t := now.UnixMilli()
	if n%2 == 0 {
		h, _ := k.get(ctx, "/health", 3*time.Second)
		var models []byte
		if k.model == "" && h != nil {
			models, _ = k.get(ctx, "/v1/models", 3*time.Second)
		}
		k.scrapeHealth(h, models)
	}
	if n%5 == 0 {
		c, _ := k.get(ctx, "/cache", 3*time.Second)
		k.scrapeCache(t, c)
	}
	m, _ := k.get(ctx, "/metrics", 2*time.Second)
	k.scrapeMetrics(t, m)
	return k.publish(now)
}

// appendLine adds b to p, unless p already holds limit bytes or more.
func appendLine(p string, b []byte, limit int64) error {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a plain file", p)
	}
	if st.Size() >= limit {
		return fmt.Errorf("%s is full", p)
	}
	_, err = f.Write(b)
	return err
}

// eventLines is the events file's lines, its last histFileMax bytes only (so the newest), a line
// longer than 64 KiB skipped rather than ending the read.
func eventLines(p string) ([][]byte, error) {
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a plain file", p)
	}
	skipFirst := false
	if st.Size() > histFileMax {
		if _, err := f.Seek(st.Size()-histFileMax, io.SeekStart); err != nil {
			return nil, err
		}
		skipFirst = true // most likely the end of a line cut in two
	}
	b, err := io.ReadAll(io.LimitReader(f, histFileMax))
	if err != nil {
		return nil, err
	}
	var out [][]byte
	for i, l := range bytes.Split(b, []byte{'\n'}) {
		if (i == 0 && skipFirst) || len(l) == 0 || len(l) > 64<<10 {
			continue
		}
		out = append(out, l)
	}
	return out, nil
}

// loadEvents reads the newest n events, newest first.
func loadEvents(p string, n int) []Event {
	lines, err := eventLines(p)
	if err != nil {
		return nil
	}
	var out []Event
	for _, l := range lines {
		var e Event
		if json.Unmarshal(l, &e) == nil && e.Kind != "" {
			out = append(out, e)
		}
	}
	if len(out) > n {
		out = out[len(out)-n:]
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// pruneEvents drops events older than before (ms).
func pruneEvents(p string, before int64) {
	lines, err := eventLines(p)
	if err != nil {
		return
	}
	var keep bytes.Buffer
	for _, l := range lines {
		var e Event
		if json.Unmarshal(l, &e) == nil && e.T >= before {
			keep.Write(l)
			keep.WriteByte('\n')
		}
	}
	writeOwn(p, keep.Bytes())
}

// collectEngineMain is `halos collect-engine`: halos-engine.service's whole job.
func collectEngineMain() int {
	dir, run := os.Getenv("STATE_DIRECTORY"), os.Getenv("RUNTIME_DIRECTORY")
	if dir == "" || run == "" || strings.Contains(dir+run, ":") {
		fmt.Fprintln(os.Stderr, "halos collect-engine runs as halos-engine.service (it needs its StateDirectory and RuntimeDirectory)")
		return 2
	}
	if os.Geteuid() == 0 {
		fmt.Fprintln(os.Stderr, "halos collect-engine doesn't run as root")
		return 2
	}
	// It holds Halogen's API key: no core file, and its /proc files are root's.
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		fmt.Fprintln(os.Stderr, "halos collect-engine: can't make itself undumpable:", err)
		return 70
	}
	key := ""
	if b, err := readOwn(filepath.Join(run, "api-key"), 4096); err == nil {
		key = strings.Map(func(r rune) rune {
			if r > ' ' && r < 0x7f {
				return r
			}
			return -1
		}, string(b))
	}
	url := os.Getenv("HALOGEN_URL")
	if url == "" {
		url = "http://127.0.0.1:18731"
	}
	k := newEngCollector(url, key, run, dir)
	ctx := context.Background()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	fails := 0
	for n, now := 0, time.Now(); ; n, now = n+1, <-tick.C {
		if err := k.step(ctx, now, n); err != nil {
			fails++
			if fails == 1 || fails%3600 == 0 { // once, then hourly
				fmt.Fprintln(os.Stderr, "halos collect-engine:", cut(clean(err.Error()), 200))
			}
		} else {
			fails = 0
		}
	}
}
