package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// The Health screen's history: the machine's numbers from halos-history.service, Halogen's from
// the dashboard, over one of these spans. t switches to the selftest.
var histRanges = []struct {
	Name string
	Span time.Duration
}{{"1h", time.Hour}, {"6h", 6 * time.Hour}, {"24h", 24 * time.Hour}, {"7d", 7 * 24 * time.Hour}, {"30d", 30 * 24 * time.Hour}}

const histEvery = 30 * time.Second

type histMsg struct {
	rng    int
	os     map[string][]float64
	hal    map[string][]float64
	halErr string
}
type histTick struct{}

// histWidth is how many columns each chart gets at the window's width.
func (m *model) histWidth() int {
	if m.w >= 110 {
		return max(10, m.w/2-6)
	}
	return max(10, m.w-6)
}

func (m *model) readHist() tea.Cmd {
	cfg, ctx, now, rng, n := m.cfg, m.ctx, m.now(), m.hRange, m.histWidth()
	return func() tea.Msg {
		span := histRanges[rng].Span
		msg := histMsg{rng: rng, os: readHistory(cfg.History, now.Add(-span), now, n)}
		// The dashboard leaves out its newest bucket (live numbers cover it), so ask one more.
		step := span / time.Duration(n)
		h, err := readSeries(ctx, cfg, now.Add(step), n, step)
		if err != nil {
			msg.halErr = cut(clean(err.Error()), 120)
		}
		msg.hal = h
		return msg
	}
}

// chart draws v (resampled to w columns) in h rows of eighth blocks, 0 at the bottom and top
// at the top (top <= 0: the largest value). A missing value is a blank column.
func chart(v []float64, w, h int, top float64, st lipgloss.Style) []string {
	if w < 1 || h < 1 {
		return nil
	}
	col := make([]float64, w)
	for i := range col {
		col[i] = math.NaN()
		if len(v) > 0 {
			col[i] = v[min(len(v)-1, i*len(v)/w)]
		}
	}
	if top <= 0 {
		for _, x := range col {
			if !math.IsNaN(x) && x > top {
				top = x
			}
		}
	}
	blocks := []rune(" ▁▂▃▄▅▆▇█")
	rows := make([]string, h)
	for r := 0; r < h; r++ {
		var b strings.Builder
		for _, x := range col {
			if math.IsNaN(x) || top <= 0 {
				if r == h-1 {
					b.WriteString(sDim.Render("·"))
				} else {
					b.WriteByte(' ')
				}
				continue
			}
			level := int(math.Round(math.Min(math.Max(x/top, 0), 1) * float64(h*8)))
			if x > 0 && level == 0 {
				level = 1
			}
			fill := clamp(level-(h-1-r)*8, 0, 8)
			b.WriteString(st.Render(string(blocks[fill])))
		}
		rows[r] = b.String()
	}
	return rows
}

type histChart struct {
	title, key string
	top        float64 // fixed scale, or 0 for the largest value
	scale      float64 // multiply before formatting (a fraction shown as %)
	format     func(float64) string
}

func perSec(v float64) string { return bytesStr(v) + "/s" }

var osCharts = []histChart{
	{"CPU", "cpu", 100, 1, func(v float64) string { return fmt.Sprintf("%.0f%%", v) }},
	{"Memory used", "mem", 0, 1, bytesStr},
	{"Swap used", "swap", 0, 1, bytesStr},
	{"Disk read", "disk_read", 0, 1, perSec},
	{"Disk write", "disk_write", 0, 1, perSec},
	{"Network in", "net_rx", 0, 1, perSec},
	{"Network out", "net_tx", 0, 1, perSec},
	{"GPU busy", "gpu", 100, 1, func(v float64) string { return fmt.Sprintf("%.0f%%", v) }},
	{"GPU memory (GTT)", "gtt", 0, 1, bytesStr},
	{"GPU temperature", "gpu_temp", 0, 1, func(v float64) string { return fmt.Sprintf("%.0f°C", v) }},
	{"CPU temperature", "cpu_temp", 0, 1, func(v float64) string { return fmt.Sprintf("%.0f°C", v) }},
	{"GPU power", "gpu_power", 0, 1, func(v float64) string { return fmt.Sprintf("%.0f W", v) }},
	{"Load", "load", 0, 1, func(v float64) string { return fmt.Sprintf("%.2f", v) }},
}

var halCharts = []histChart{
	{"Generation speed", "gen_speed", 0, 1, func(v float64) string { return fmt.Sprintf("%.1f tok/s", v) }},
	{"Throughput", "throughput", 0, 1, func(v float64) string { return fmt.Sprintf("%.1f tok/s", v) }},
	{"Prefill speed", "prefill_speed", 0, 1, func(v float64) string { return fmt.Sprintf("%.0f tok/s", v) }},
	{"Requests a minute", "requests_per_min", 0, 1, func(v float64) string { return fmt.Sprintf("%.1f", v) }},
	{"Busy slots", "busy_slots", 0, 1, func(v float64) string { return fmt.Sprintf("%.1f", v) }},
	{"Queued", "queued", 0, 1, func(v float64) string { return fmt.Sprintf("%.1f", v) }},
	{"KV pool in use", "kv_use", 100, 100, func(v float64) string { return fmt.Sprintf("%.0f%%", v) }},
	{"Prompt cache hits", "prompt_cache_hit_rate", 100, 100, func(v float64) string { return fmt.Sprintf("%.0f%%", v) }},
	{"Draft tokens accepted", "draft_acceptance", 100, 100, func(v float64) string { return fmt.Sprintf("%.0f%%", v) }},
	{"Time per request", "mean_service_time", 0, 1, func(v float64) string { return fmt.Sprintf("%.1f s", v) }},
}

func stats(v []float64) (last, avg, peak float64, ok bool) {
	n := 0
	for _, x := range v {
		if math.IsNaN(x) {
			continue
		}
		if !ok || x > peak {
			peak = x
		}
		last, avg, n, ok = x, avg+x, n+1, true
	}
	if n > 0 {
		avg /= float64(n)
	}
	return
}

func (m *model) charts(list []histChart, data map[string][]float64, w, h int, st lipgloss.Style) string {
	var b []string
	for _, c := range list {
		raw := data[c.key]
		v := make([]float64, len(raw))
		for i, x := range raw {
			v[i] = x * c.scale
		}
		last, avg, peak, ok := stats(v)
		title := sBold.Render(c.title)
		info := sDim.Render("no data")
		if ok {
			info = sDim.Render("now ") + c.format(last) + sDim.Render("  avg ") + c.format(avg) + sDim.Render("  peak ") + c.format(peak)
		}
		gap := w - lipgloss.Width(title) - lipgloss.Width(info)
		if gap < 1 {
			info = cut(info, max(0, w-lipgloss.Width(title)-1))
			gap = 1
		}
		b = append(b, title+strings.Repeat(" ", gap)+info)
		b = append(b, chart(v, w, h, c.top, st)...)
	}
	return strings.Join(b, "\n")
}

func (m *model) viewHistory(h int) string {
	var tabs []string
	for i, r := range histRanges {
		if i == m.hRange {
			tabs = append(tabs, lipgloss.NewStyle().Background(cAccent).Foreground(lipgloss.Color("#0B1220")).Bold(true).Render(" "+r.Name+" "))
		} else {
			tabs = append(tabs, sDim.Render(" "+r.Name+" "))
		}
	}
	head := []string{cut(" History "+strings.Join(tabs, "")+sDim.Render("   ←/→ span  t selftest"), m.w)}
	if m.histOS == nil {
		return strings.Join(head, "\n") + "\n\n " + sDim.Render("Reading the history…")
	}
	if _, _, _, ok := stats(m.histOS["cpu"]); !ok {
		head = append(head, sWarn.Render(cut(" No history of this machine yet: halos-history.service saves it every 10 s (sudo systemctl status halos-history).", m.w)))
	}
	if m.histHalErr != "" {
		head = append(head, sWarn.Render(cut(" Halogen's history comes from the dashboard, which didn't answer ("+m.histHalErr+"): sudo halosctl dashboard on", m.w)))
	}
	ch := 2
	if m.h >= 50 {
		ch = 3
	}
	cw := m.histWidth()
	osPanel := panel("This machine", m.charts(osCharts, m.histOS, cw, ch, sAccent), cw+4, 0)
	halPanel := panel("Halogen", m.charts(halCharts, m.histHal, cw, ch, sGood), cw+4, 0)
	var body string
	if m.w >= 110 {
		body = lipgloss.JoinHorizontal(lipgloss.Top, osPanel, halPanel)
	} else {
		body = lipgloss.JoinVertical(lipgloss.Left, osPanel, halPanel)
	}
	top := strings.Join(head, "\n")
	return top + "\n" + m.scrolled(body, max(1, h-len(head)))
}
