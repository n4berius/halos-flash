package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func metricsText(c [11]float64, ps, gs float64) string {
	var b strings.Builder
	for i, n := range engCounters {
		fmt.Fprintf(&b, "%s %v\n", n, c[i])
	}
	fmt.Fprintf(&b, "llamacpp:prompt_tokens_seconds %v\nllamacpp:predicted_tokens_seconds %v\n", ps, gs)
	return b.String()
}

func eq(p *float64, want float64) bool { return p != nil && *p == want }

// Ported from halogen-dashboard's rates.rs tests: the same numbers must come out.
func TestEngineRates(t *testing.T) {
	var k engTracker
	var c [11]float64
	c[7], c[8] = 100_000, 100_000
	k.sample(1000, parseMetrics(metricsText(c, 0, 0)), "up")
	c[0], c[1], c[2], c[3], c[4], c[5] = 2, 1000, 100, 1000, 130, 91
	f, _ := k.sample(11_000, parseMetrics(metricsText(c, 2000, 50)), "up")
	s := f.s
	if !eq(s.GenSpeed, 50) || !eq(s.PrefillSpeed, 2000) || !eq(s.Throughput, 10) || !eq(s.PrefillThroughput, 100) ||
		!eq(s.RequestsPerMin, 12) || !eq(s.MeanService, 1.25) || !eq(s.CacheHitRate, 0.5) || !eq(s.DraftAcceptance, 0.7) {
		b, _ := json.Marshal(s)
		t.Fatalf("rates: %s", b)
	}
}

// Halogen 0.23 counts tokens while a request runs: the time comes from tokens / gauge then, and
// a seconds total that jumps at the end of the request, with no new tokens, isn't added again.
func TestEngineLiveCounters(t *testing.T) {
	var k engTracker
	var c [11]float64
	k.sample(1000, parseMetrics(metricsText(c, 0, 0)), "up")
	c[1] = 2000
	k.sample(2000, parseMetrics(metricsText(c, 1000, 0)), "up")
	c[0], c[7] = 1, 2
	f, _ := k.sample(3000, parseMetrics(metricsText(c, 0, 0)), "up")
	if f.s.Totals.PromptTokens != 2000 || k.Exact[0] != 2 || !eq(f.s.PrefillSpeed, 1000) {
		b, _ := json.Marshal(f.s)
		t.Fatalf("live prefill: exact %v %s", k.Exact[0], b)
	}
}

func TestEngineRestartsAndOutages(t *testing.T) {
	var k engTracker
	all := func(v float64) (c [11]float64) {
		for i := range c {
			c[i] = v
		}
		return
	}
	k.sample(1000, parseMetrics(metricsText(all(100), 0, 0)), "up")
	f, restart := k.sample(2000, parseMetrics(metricsText(all(2), 0, 0)), "up")
	if !restart || f.s.Totals.Requests != 102 {
		t.Fatalf("restart: %v %v", restart, f.s.Totals.Requests)
	}
	if f, restart = k.sample(3000, parseMetrics(metricsText(all(3), 0, 0)), "up"); restart || f.s.Totals.Requests != 103 {
		t.Fatalf("after restart: %v %v", restart, f.s.Totals.Requests)
	}
	// Idle: throughput 0, speeds undefined; an outage clears the rates, and none bridge it.
	k = engTracker{}
	z := metricsText([11]float64{}, 0, 0)
	k.sample(1000, parseMetrics(z), "up")
	f, _ = k.sample(2000, parseMetrics(z), "up")
	if !eq(f.s.Throughput, 0) || f.s.GenSpeed != nil || f.s.MeanService != nil {
		t.Fatalf("idle: %+v", f.s)
	}
	if f, _ = k.sample(3000, nil, "down"); f.s.Totals != nil || f.s.Status != "down" {
		t.Fatalf("outage: %+v", f.s)
	}
	if f, _ = k.sample(4000, parseMetrics(z), "up"); f.s.Throughput != nil {
		t.Fatalf("a rate bridged the outage: %v", *f.s.Throughput)
	}
	// The running totals survive a restart of the collector (tracker.json).
	b, _ := json.Marshal(k)
	var k2 engTracker
	if json.Unmarshal(b, &k2) != nil || k2.Seg != k.Seg || k2.Prev == nil {
		t.Fatalf("checkpoint: %s", b)
	}
}

func TestDegradedReason(t *testing.T) {
	var h map[string]any
	json.Unmarshal([]byte(`{"status":"engine_unresponsive","engine":{"responds":false,"detail":"PING timeout"}}`), &h)
	if r := degradedReason(h); r != "engine engine_unresponsive: PING timeout" {
		t.Fatal(r)
	}
	json.Unmarshal([]byte(`{"status":"ok","engine":{"responds":true},"npu":{"status":"engine_stalled","error":"one job has held the NPU for 95 s"}}`), &h)
	if r := degradedReason(h); r != "NPU engine_stalled: one job has held the NPU for 95 s" {
		t.Fatal(r)
	}
	json.Unmarshal([]byte(`{"status":"ok","engine":{"responds":true},"npu":{"status":"ok"}}`), &h)
	if r := degradedReason(h); r != "" {
		t.Fatal(r)
	}
}

// The whole collector against a stand-in Halogen: the key goes along, the snapshot and the
// history files are written, and Halogen going away is an outage event.
func TestEngineCollector(t *testing.T) {
	var mu sync.Mutex
	up, reqs, auth := true, 0.0, map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		auth[r.URL.Path] = r.Header.Get("Authorization")
		if !up {
			http.Error(w, "down", 503)
			return
		}
		switch r.URL.Path {
		case "/metrics":
			reqs++
			var c [11]float64
			c[0], c[1], c[2], c[7], c[8] = reqs, 100*reqs, 10*reqs, reqs, reqs
			fmt.Fprint(w, metricsText(c, 100, 10)+"llamacpp:requests_processing 2\nhalogen:cache_entries 3\n")
		case "/health":
			fmt.Fprint(w, `{"status":"ok","model":"","version":{"api":"0.22.3","engine":"0.22.3"},"slots":4,"engine":{"responds":true},"npu":{"status":"ok","models":["d3-nano"],"loaded":[]}}`)
		case "/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"halogen-qwen3.8-flash-next"}]}`)
		case "/cache":
			fmt.Fprint(w, `{"entries":3,"hits":5,"misses":1,"hit_rate":0.83,"pool":{"positions":1000,"used":10}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	d := t.TempDir()
	run, state := filepath.Join(d, "run"), filepath.Join(d, "state")
	os.MkdirAll(run, 0o700)
	os.MkdirAll(state, 0o700)
	k := newEngCollector(srv.URL, "s3cret", run, state)
	t0 := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	for n := 0; n < 40; n++ {
		if err := k.step(context.Background(), t0.Add(time.Duration(n)*time.Second), n); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"/metrics", "/health", "/cache", "/v1/models"} {
		if auth[p] != "Bearer s3cret" {
			t.Fatalf("%s got %q", p, auth[p])
		}
	}
	c := Config{Engine: filepath.Join(run, "snapshot.json"), EngineHist: state}
	s, err := readEngine(c, t0.Add(40*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if s.Info == nil || s.Info.Model != "halogen-qwen3.8-flash-next" || s.Info.Slots != 4 || s.Cache == nil || s.Cache.Entries != 3 ||
		s.Latest == nil || s.Latest.Status != "up" || !eq(s.Latest.BusySlots, 2) || !eq(s.Latest.GenSpeed, 10) || !eq(s.Latest.Throughput, 10) {
		b, _ := json.Marshal(s)
		t.Fatalf("snapshot: %s", b)
	}
	if len(s.Recent["throughput"]) != 20 || s.RecentStep != 2 {
		t.Fatalf("sparklines: %d", len(s.Recent["throughput"]))
	}
	h, err := readSeries(context.Background(), c, t0.Add(40*time.Second), 10, 2*time.Second)
	if err != nil || len(h["throughput"]) != 10 || h["throughput"][9] != 10 {
		t.Fatalf("series: %v %v", h["throughput"], err)
	}
	raw, _ := os.ReadFile(filepath.Join(state, "raw-2026-12-07.csv"))
	if lines := strings.Split(strings.TrimSpace(string(raw)), "\n"); len(lines) != 5 || lines[0] != "t,"+strings.Join(engCols, ",") {
		t.Fatalf("raw rows: %q", raw)
	}
	hist := readHistoryCols(state, engCols, t0, t0.Add(time.Minute), 6)
	if hist["up"][3] != 1 || hist["throughput"][3] != 10 {
		t.Fatalf("history: %v %v", hist["up"], hist["throughput"])
	}
	// Halogen goes away: an outage, down, and the event is kept on disk for the next start.
	mu.Lock()
	up = false
	mu.Unlock()
	k.step(context.Background(), t0.Add(41*time.Second), 41)
	s, _ = readEngine(c, t0.Add(41*time.Second))
	if s.Latest.Status != "down" || len(s.Events) < 2 || s.Events[0].Kind != "status_change" || s.Events[1].Kind != "outage_start" {
		b, _ := json.Marshal(s.Events)
		t.Fatalf("outage: %s %s", s.Latest.Status, b)
	}
	if ev := loadEvents(filepath.Join(state, "events.jsonl"), 10); len(ev) != 2 || ev[0].Kind != "status_change" {
		t.Fatalf("events on disk: %+v", ev)
	}
	// An old snapshot means the collector stopped.
	if _, err := readEngine(c, t0.Add(2*time.Minute)); err == nil || !strings.Contains(err.Error(), "stopped writing") {
		t.Fatalf("stale: %v", err)
	}
	// A link in place of the snapshot is refused.
	os.Remove(c.Engine)
	os.Symlink(filepath.Join(state, "events.jsonl"), c.Engine)
	if _, err := readEngine(c, t0); err == nil {
		t.Fatal("followed a link")
	}
}

// Events are kept newest first; the console keeps the newest and draws them first.
func TestEngineEventsOrder(t *testing.T) {
	var s Snapshot
	for i := 99; i >= 0; i-- {
		s.Events = append(s.Events, Event{T: int64(i), Kind: "restart"})
	}
	s.sanitize()
	if len(s.Events) != maxList || s.Events[0].T != 99 || s.Events[maxList-1].T != int64(100-maxList) {
		t.Fatalf("kept %d events, first %d, last %d", len(s.Events), s.Events[0].T, s.Events[len(s.Events)-1].T)
	}
}

// Text from Halogen is cut, an over-long line in the events file costs only itself, and the
// file stops growing at its limit.
func TestEngineEventsFile(t *testing.T) {
	if got := cutText(strings.Repeat("é", 300)); len(got) > maxStr || !utf8.ValidString(got) {
		t.Fatalf("cutText gave %d bytes", len(got))
	}
	k := newEngCollector("http://127.0.0.1:1", "", t.TempDir(), t.TempDir())
	k.event(Event{T: 1, Kind: "status_change", Detail: strp(strings.Repeat("x", 100<<10))})
	if d := *k.snap.Events[0].Detail; len(d) != maxStr {
		t.Fatalf("a long detail was kept whole: %d bytes", len(d))
	}
	p := filepath.Join(k.dir, "events.jsonl")
	long, _ := json.Marshal(Event{T: 2, Kind: "restart", Detail: strp(strings.Repeat("y", 70<<10))})
	os.WriteFile(p, []byte(`{"t":1,"kind":"restart"}`+"\n"+string(long)+"\n"+`{"t":3,"kind":"outage_start"}`+"\n"), 0o600)
	if ev := loadEvents(p, 10); len(ev) != 2 || ev[0].T != 3 || ev[1].T != 1 {
		t.Fatalf("events around a long line: %+v", ev)
	}
	pruneEvents(p, 2)
	if ev := loadEvents(p, 10); len(ev) != 1 || ev[0].T != 3 {
		t.Fatalf("after the prune: %+v", ev)
	}
	if err := appendLine(p, []byte("x\n"), 1); err == nil {
		t.Fatal("a full file was appended to")
	}
	// Over its limit, the newest part is what is read.
	big := filepath.Join(k.dir, "big.jsonl")
	f, _ := os.Create(big)
	line := []byte(`{"t":5,"kind":"restart","detail":"` + strings.Repeat("z", 1000) + `"}` + "\n")
	for n := int64(0); n <= histFileMax; n += int64(len(line)) {
		f.Write(line)
	}
	f.Write([]byte(`{"t":9,"kind":"outage_end"}` + "\n"))
	f.Close()
	if ev := loadEvents(big, 1); len(ev) != 1 || ev[0].T != 9 {
		t.Fatalf("the newest event past the limit: %+v", ev)
	}
}

// A new UTC day prunes old files, and the last minute of the day goes to that day's file; the
// totals carry on after the collector restarts (tracker.json).
func TestEngineDayChangeAndRestore(t *testing.T) {
	dir := t.TempDir()
	old := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	for _, n := range []string{"raw-" + old.Format("2006-01-02") + ".csv", "min-" + old.Format("2006-01-02") + ".csv"} {
		os.WriteFile(filepath.Join(dir, n), []byte("t\n"), 0o600)
	}
	k := newEngCollector("http://127.0.0.1:1", "", t.TempDir(), dir)
	var c [11]float64
	c[7], c[8] = 100_000, 100_000
	t0 := time.Date(2026, 12, 7, 23, 59, 30, 0, time.UTC)
	for i := 0; i < 60; i++ {
		c[0] = float64(150 + i)
		now := t0.Add(time.Duration(i) * time.Second)
		k.scrapeMetrics(now.UnixMilli(), []byte(metricsText(c, 0, 0)))
	}
	for _, n := range []string{"raw-2026-11-01.csv", "min-2026-11-01.csv"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
			t.Fatalf("%s wasn't pruned", n)
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "min-2026-12-07.csv"))
	if err != nil || !strings.Contains(string(b), fmt.Sprint(t0.Unix()/60*60)) {
		t.Fatalf("the day's last minute isn't in its own file: %v %q", err, b)
	}
	if _, err := os.Stat(filepath.Join(dir, "raw-2026-12-08.csv")); err != nil {
		t.Fatalf("no raw file for the new day: %v", err)
	}
	k2 := newEngCollector("http://127.0.0.1:1", "", t.TempDir(), dir)
	c[0] = 210
	k2.scrapeMetrics(t0.Add(70*time.Second).UnixMilli(), []byte(metricsText(c, 0, 0)))
	if l := k2.snap.Latest; l == nil || l.Totals == nil || l.Totals.Requests != 210 || len(k2.snap.Events) != 0 {
		t.Fatalf("after a restore: %+v %+v", l, k2.snap.Events)
	}
}

// Ported from halogen-dashboard's collector tests: a cache counter that goes down is adjusted
// without a restart event, and the adjustment survives a checkpoint.
func TestEngineCacheReset(t *testing.T) {
	var k engTracker
	var c [11]float64
	c[7], c[8] = 100_000, 100_000
	m := func(rewrites float64) map[string]float64 {
		x := parseMetrics(metricsText(c, 0, 0))
		x[engCacheCounters[3]] = rewrites
		return x
	}
	k.sample(1000, m(100), "up")
	f, restart := k.sample(2000, m(2), "up")
	if restart || f.s.Totals == nil || f.s.Totals.CacheRewrites != 102 {
		t.Fatalf("cache reset: %v %+v", restart, f.s.Totals)
	}
	f, _ = k.sample(3000, m(3), "up")
	b, _ := json.Marshal(k)
	var k2 engTracker
	json.Unmarshal(b, &k2)
	f, _ = k2.sample(4000, m(4), "up")
	if f.s.Totals.CacheRewrites != 104 {
		t.Fatalf("after a checkpoint: %v", f.s.Totals.CacheRewrites)
	}
}

// The Health screen's spans read the history files, and still say when the collector is gone.
func TestEngineHistoryWithoutCollector(t *testing.T) {
	c := Config{Engine: filepath.Join(t.TempDir(), "snapshot.json"), EngineHist: t.TempDir()}
	h, err := readSeries(context.Background(), c, time.Now(), 60, time.Minute)
	if err == nil || h == nil {
		t.Fatalf("no error for a missing collector: %v", err)
	}
}
