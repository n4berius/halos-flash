package main

// History: `halos collect` (halos-history.service, a user of its own with nothing but its
// state folder) writes the machine's numbers every 10 s, and the console's Health screen draws
// them over 1 hour to 30 days. Halogen's own history comes from halos-engine.service
// (engine_collect.go), the only reader of its /metrics, in files of the same form.
//
// Files, one per UTC day, plain CSV with a header naming the columns:
//   raw-YYYY-MM-DD.csv  a row every 10 s, kept 2 days
//   min-YYYY-MM-DD.csv  one-minute averages, kept 30 days
// About 1.3 MB a day raw and 120 KB of minutes: under 10 MB in all.

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var histCols = []string{"cpu", "mem", "swap", "disk_read", "disk_write", "net_rx", "net_tx",
	"gpu", "gtt", "gpu_temp", "cpu_temp", "gpu_power", "load"}

const (
	collectEvery = 10 * time.Second
	rawDays      = 2
	minDays      = 30
	histFileMax  = 16 << 20
)

// counters are the running totals rates are worked out from.
type counters struct {
	t                 time.Time
	cpu               CPUTimes
	rd, wr, rx, tx    uint64
	haveDisk, haveNet bool
}

// diskBytes adds up sectors read and written by whole physical disks (/sys/block/<name>/device
// exists: not partitions, device-mapper, loop or zram, which would count the same bytes twice).
func diskBytes(proc, sys string) (rd, wr uint64, ok bool) {
	b, err := os.ReadFile(filepath.Join(proc, "diskstats"))
	if err != nil {
		return 0, 0, false
	}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) < 10 || strings.ContainsAny(f[2], "/.") {
			continue
		}
		if _, err := os.Stat(filepath.Join(sys, "block", f[2], "device")); err != nil {
			continue
		}
		r, _ := strconv.ParseUint(f[5], 10, 64)
		w, _ := strconv.ParseUint(f[9], 10, 64)
		rd, wr, ok = rd+r*512, wr+w*512, true
	}
	return
}

// netBytes adds up bytes received and sent by physical interfaces (with a device link: not lo,
// bridges, Podman's or Tailscale's).
func netBytes(proc, sys string) (rx, tx uint64, ok bool) {
	b, err := os.ReadFile(filepath.Join(proc, "net/dev"))
	if err != nil {
		return 0, 0, false
	}
	for _, l := range strings.Split(string(b), "\n") {
		name, rest, found := strings.Cut(l, ":")
		name = strings.TrimSpace(name)
		f := strings.Fields(rest)
		if !found || len(f) < 9 || name == "" || strings.ContainsAny(name, "/.") {
			continue
		}
		if _, err := os.Stat(filepath.Join(sys, "class/net", name, "device")); err != nil {
			continue
		}
		r, _ := strconv.ParseUint(f[0], 10, 64)
		t, _ := strconv.ParseUint(f[8], 10, 64)
		rx, tx, ok = rx+r, tx+t, true
	}
	return
}

func readCounters(c Config, now time.Time) counters {
	k := counters{t: now}
	k.cpu, _ = readCPU(c.Proc)
	k.rd, k.wr, k.haveDisk = diskBytes(c.Proc, c.Sys)
	k.rx, k.tx, k.haveNet = netBytes(c.Proc, c.Sys)
	return k
}

func rate(a, b uint64, secs float64) float64 {
	if b < a || secs <= 0 {
		return math.NaN() // a counter that went back (a disk went away): skip one sample
	}
	return float64(b-a) / secs
}

// sample is one row of numbers (NaN when unknown), in histCols' order.
func sample(c Config, prev, now counters) []float64 {
	v := make([]float64, len(histCols))
	for i := range v {
		v[i] = math.NaN()
	}
	secs := now.t.Sub(prev.t).Seconds()
	if prev.cpu.Total > 0 && now.cpu.Total > prev.cpu.Total {
		v[0] = cpuPercent(prev.cpu, now.cpu)
	}
	if m, err := readMem(c.Proc); err == nil && m.Total > 0 {
		v[1] = float64(m.Total - min(m.Available, m.Total))
		if m.SwapTotal > 0 {
			v[2] = float64(m.SwapTotal - min(m.SwapFree, m.SwapTotal))
		} else {
			v[2] = 0
		}
	}
	if prev.haveDisk && now.haveDisk {
		v[3], v[4] = rate(prev.rd, now.rd, secs), rate(prev.wr, now.wr, secs)
	}
	if prev.haveNet && now.haveNet {
		v[5], v[6] = rate(prev.rx, now.rx, secs), rate(prev.tx, now.tx, secs)
	}
	if g := readGPU(c.Sys); g.Found {
		v[7], v[8] = float64(g.Busy), float64(g.GTTUsed)
		if g.HasTemp {
			v[9] = float64(g.TempMilli) / 1000
		}
		if g.HasPower {
			v[11] = float64(g.PowerMicro) / 1e6
		}
	}
	if t, ok := readCPUTemp(c.Sys); ok {
		v[10] = float64(t) / 1000
	}
	if f := strings.Fields(readLoad(c.Proc)); len(f) > 0 {
		if l, err := strconv.ParseFloat(f[0], 64); err == nil {
			v[12] = l
		}
	}
	return v
}

func csvRow(t int64, v []float64) string {
	var b strings.Builder
	b.WriteString(strconv.FormatInt(t, 10))
	for _, x := range v {
		b.WriteByte(',')
		if !math.IsNaN(x) && !math.IsInf(x, 0) {
			b.WriteString(strconv.FormatFloat(x, 'g', 6, 64))
		}
	}
	b.WriteByte('\n')
	return b.String()
}

// appendRow adds a row to a day's file, with the header first in a new file. The folder is the
// service's own; a link or anything but a plain file at the name is refused.
func appendRow(dir, kind string, t time.Time, row string) error {
	return appendRowCols(dir, kind, histCols, t, row)
}

// appendRowCols is appendRow for a file with these columns (the engine's, engine_collect.go).
func appendRowCols(dir, kind string, cols []string, t time.Time, row string) error {
	p := filepath.Join(dir, kind+"-"+t.UTC().Format("2006-01-02")+".csv")
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a plain file", p)
	}
	if st.Size() == 0 {
		if _, err := f.WriteString("t," + strings.Join(cols, ",") + "\n"); err != nil {
			return err
		}
	}
	_, err = f.WriteString(row)
	return err
}

var histName = regexp.MustCompile(`^(raw|min)-(\d{4}-\d{2}-\d{2})\.csv$`)

// prune deletes day files past their keep, and nothing else.
func prune(dir string, now time.Time) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	today := now.UTC().Truncate(24 * time.Hour)
	for _, e := range ents {
		m := histName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		day, err := time.Parse("2006-01-02", m[2])
		if err != nil {
			continue
		}
		keep := rawDays
		if m[1] == "min" {
			keep = minDays
		}
		if today.Sub(day) >= time.Duration(keep)*24*time.Hour {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// minute averages the samples of one minute, column by column, skipping unknowns.
type minute struct {
	at  int64
	sum []float64
	n   []int
}

func (m *minute) add(v []float64) {
	if m.sum == nil {
		m.sum, m.n = make([]float64, len(v)), make([]int, len(v))
	}
	for i, x := range v {
		if !math.IsNaN(x) {
			m.sum[i] += x
			m.n[i]++
		}
	}
}

func (m *minute) avg() []float64 {
	out := make([]float64, len(m.sum))
	for i := range out {
		out[i] = math.NaN()
		if m.n[i] > 0 {
			out[i] = m.sum[i] / float64(m.n[i])
		}
	}
	return out
}

// collector holds what one collect step needs from the last one.
type collector struct {
	c    Config
	dir  string
	prev counters
	min  minute
	day  string
}

func (k *collector) step(now time.Time) error {
	cur := readCounters(k.c, now)
	if k.prev.t.IsZero() {
		k.prev = cur
		prune(k.dir, now)
		return nil
	}
	v := sample(k.c, k.prev, cur)
	k.prev = cur
	at := now.Unix() / 60 * 60
	if k.min.at != 0 && k.min.at != at && k.min.sum != nil {
		if err := appendRow(k.dir, "min", time.Unix(k.min.at, 0), csvRow(k.min.at, k.min.avg())); err != nil {
			return err
		}
	}
	if k.min.at != at {
		k.min = minute{at: at}
	}
	k.min.add(v)
	if d := now.UTC().Format("2006-01-02"); d != k.day {
		k.day = d
		prune(k.dir, now)
	}
	return appendRow(k.dir, "raw", now, csvRow(now.Unix(), v))
}

// collectMain is `halos collect`: halos-history.service's whole job.
func collectMain(c Config) int {
	dir := os.Getenv("STATE_DIRECTORY")
	if dir == "" || strings.Contains(dir, ":") {
		fmt.Fprintln(os.Stderr, "halos collect runs as halos-history.service (it needs its StateDirectory)")
		return 2
	}
	if os.Geteuid() == 0 {
		fmt.Fprintln(os.Stderr, "halos collect doesn't run as root")
		return 2
	}
	k := &collector{c: c, dir: dir}
	tick := time.NewTicker(collectEvery)
	defer tick.Stop()
	fails := 0
	for now := time.Now(); ; now = <-tick.C {
		if err := k.step(now); err != nil {
			fails++
			if fails == 1 || fails%360 == 0 { // once, then hourly
				fmt.Fprintln(os.Stderr, "halos collect:", cut(clean(err.Error()), 200))
			}
		} else {
			fails = 0
		}
	}
}

// --- reading, by the console (root) ---------------------------------------------------------

// readHistory averages the saved numbers from..to into n buckets per column (NaN where none).
// It reads the minute files for spans over a day, the raw ones otherwise. The files belong to
// the service's own user, so each is opened without following a link, refused unless plain, and
// read only up to 16 MiB; only numbers come out of it.
func readHistory(dir string, from, to time.Time, n int) map[string][]float64 {
	return readHistoryCols(dir, histCols, from, to, n)
}

// readHistoryCols is readHistory for files with these columns (the engine's: engCols).
func readHistoryCols(dir string, histCols []string, from, to time.Time, n int) map[string][]float64 {
	out := map[string][]float64{}
	sums := map[string][]float64{}
	cnts := map[string][]int{}
	for _, col := range histCols {
		sums[col], cnts[col] = make([]float64, n), make([]int, n)
	}
	kind := "raw"
	if to.Sub(from) > 24*time.Hour {
		kind = "min"
	}
	span := float64(to.Unix() - from.Unix())
	for d := from.UTC().Truncate(24 * time.Hour); !d.After(to); d = d.Add(24 * time.Hour) {
		readHistFile(filepath.Join(dir, kind+"-"+d.Format("2006-01-02")+".csv"), func(t int64, cols []string, vals []string) {
			if t < from.Unix() || t >= to.Unix() || span <= 0 {
				return
			}
			b := int(float64(t-from.Unix()) / span * float64(n))
			if b < 0 || b >= n {
				return
			}
			for i, name := range cols {
				if i >= len(vals) || vals[i] == "" {
					continue
				}
				if _, ok := sums[name]; !ok {
					continue
				}
				x, err := strconv.ParseFloat(vals[i], 64)
				if err != nil || math.IsNaN(x) || math.IsInf(x, 0) || x < 0 || x > 1e15 {
					continue
				}
				sums[name][b] += x
				cnts[name][b]++
			}
		})
	}
	for _, col := range histCols {
		h := make([]float64, n)
		for i := range h {
			h[i] = math.NaN()
			if cnts[col][i] > 0 {
				h[i] = sums[col][i] / float64(cnts[col][i])
			}
		}
		out[col] = h
	}
	return out
}

func readHistFile(p string, row func(t int64, cols, vals []string)) {
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return
	}
	sc := bufio.NewScanner(io.LimitReader(f, histFileMax))
	sc.Buffer(make([]byte, 4096), 4096)
	var cols []string
	for sc.Scan() {
		f := strings.Split(sc.Text(), ",")
		if len(f) < 2 || len(f) > 64 {
			continue
		}
		if f[0] == "t" {
			cols = f[1:]
			continue
		}
		t, err := strconv.ParseInt(f[0], 10, 64)
		if err != nil || cols == nil {
			continue
		}
		row(t, cols, f[1:])
	}
}
