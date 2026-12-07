package main

// The Engine screen: what halogen-dashboard's page showed, drawn in the terminal from the same
// /api/snapshot (live numbers, the prompt cache, the KV pool, the NPU and the event log).

import (
	"fmt"
	"math"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
)

const cellOn, cellOff = "■", "□"

var (
	sFree = lipgloss.NewStyle().Foreground(cBorder)
	sHeld = lipgloss.NewStyle().Foreground(lipgloss.Color("#818CF8"))
)

// cells draws n cells of a style, each followed by a space.
func cells(st lipgloss.Style, glyph string, n int) string {
	n = min(n, 512)
	if n <= 0 {
		return ""
	}
	return st.Render(strings.Repeat(glyph+" ", n))
}

// share is how many of n cells a part of a whole takes: any part above zero gets one.
func share(part, whole float64, n int) int {
	if whole <= 0 || part <= 0 || n <= 0 {
		return 0
	}
	return clamp(int(math.Ceil(part/whole*float64(n)-0.5)), 1, n)
}

// matrixBody draws the slots, the KV pool as a grid of cells (used, reserved beyond that,
// free), its regions (decoding or held between turns) and the prompt cache's entries.
// Halogen reports totals, not where each request sits, so the grid shows how full the pool
// is, not a map of positions.
func (m *model) matrixBody(w, poolRows int) string {
	const lw = 9
	s, in, c := m.snap.Latest, m.snap.Info, m.snap.Cache
	if s == nil || in == nil {
		if m.snapErr != "" {
			return sDim.Render("No numbers from halos-engine.service (" + m.snapErr + ").")
		}
		return sDim.Render("reading…")
	}
	room := max(2, (w-lw)/2) // cells in a row
	// fit leaves room for a note after a row of cells.
	fit := func(note string) int { return max(1, (w-lw-lipgloss.Width(note))/2) }
	var b []string

	// Slots: one cell each, busy first.
	slots := int(min(in.Slots, 64))
	busy := min(slots, int(val(s.BusySlots)))
	note := fmt.Sprintf("%.0f of %d busy", val(s.BusySlots), in.Slots)
	if q := val(s.Queued); q > 0 {
		note += sWarn.Render(fmt.Sprintf(", %.0f queued", q))
	}
	n := fit(note)
	line := cells(sGood, cellOn, min(busy, n)) + cells(sFree, cellOff, min(slots-busy, n-min(busy, n)))
	b = append(b, row("Slots", lw, line+note))

	// KV pool.
	pos, used := float64(in.KVPool), val(s.KVUsed)
	if c != nil && c.Pool.Positions > 0 {
		pos = c.Pool.Positions
		if s.KVUsed == nil {
			used = c.Pool.Used
		}
	}
	if pos > 0 {
		n := room * poolRows
		u := share(used, pos, n)
		r := 0
		if res := val(s.KVReserved); res > used {
			r = min(n-u, share(res-used, pos, n))
		}
		var grid strings.Builder
		for i := 0; i < n; i++ {
			if i > 0 && i%room == 0 {
				grid.WriteString("\n" + strings.Repeat(" ", lw))
			}
			switch {
			case i < u:
				grid.WriteString(sAccent.Render(cellOn + " "))
			case i < u+r:
				grid.WriteString(sWarn.Render(cellOn + " "))
			default:
				grid.WriteString(sFree.Render(cellOff + " "))
			}
		}
		b = append(b, row("KV pool", lw, grid.String()))
		legend := sAccent.Render(cellOn) + fmt.Sprintf(" used %s (%s)", count(used), pctOf(used, pos))
		if res := val(s.KVReserved); s.KVReserved != nil {
			legend += sDim.Render("  ") + sWarn.Render(cellOn) + " reserved " + count(res)
		}
		b = append(b, row("", lw, legend), row("", lw, sDim.Render(count(pos)+" positions in all, one cell ≈ "+count(pos/float64(n)))))
	}
	if c != nil {
		note := sGood.Render(fmt.Sprintf("%.0f decoding", c.Pool.BusyRegions)) + ", " +
			sHeld.Render(fmt.Sprintf("%.0f held between turns", c.Pool.HeldRegions))
		n := fit(note)
		bn := min(int(c.Pool.BusyRegions), n)
		reg := cells(sGood, cellOn, bn) + cells(sHeld, cellOn, min(int(c.Pool.HeldRegions), n-bn))
		b = append(b, row("Regions", lw, reg+note))
	}
	wait := val(s.KVWaiting)
	if s.KVWaiting == nil && c != nil {
		wait = c.Pool.WaitingForRoom
	}
	if wait > 0 {
		b = append(b, row("", lw, sWarn.Render(fmt.Sprintf("%.0f requests waiting for room in the pool", wait))))
	}
	if c != nil && c.MaxEntries > 0 {
		note := fmt.Sprintf("%.0f of %.0f entries", c.Entries, c.MaxEntries)
		n := fit(note)
		e := min(int(min(c.Entries, 64)), n)
		all := int(min(c.MaxEntries, 64))
		b = append(b, row("Cache", lw, cells(sAccent, cellOn, e)+cells(sFree, cellOff, min(all-e, n-e))+note))
	}
	return strings.Join(b, "\n")
}

func count(v float64) string {
	switch {
	case v >= 1e6:
		return fmt.Sprintf("%.2fM", v/1e6)
	case v >= 1e4:
		return fmt.Sprintf("%.1fK", v/1e3)
	default:
		return fmt.Sprintf("%.0f", v)
	}
}

func pctOf(a, b float64) string {
	if b <= 0 {
		return "–"
	}
	p := 100 * a / b
	if p > 0 && p < 1 {
		return fmt.Sprintf("%.1f%%", p)
	}
	return fmt.Sprintf("%.0f%%", p)
}

func bytesStr(v float64) string {
	switch {
	case v >= 1<<30:
		return fmt.Sprintf("%.1f GiB", v/(1<<30))
	case v >= 1<<20:
		return fmt.Sprintf("%.0f MiB", v/(1<<20))
	default:
		return fmt.Sprintf("%.0f KiB", v/(1<<10))
	}
}

func secs(p *float64) string {
	if p == nil {
		return sDim.Render("–")
	}
	v := *p
	switch {
	case v >= 3600:
		return fmt.Sprintf("%.1f h", v/3600)
	case v >= 60:
		return fmt.Sprintf("%.1f min", v/60)
	default:
		return fmt.Sprintf("%.1f s", v)
	}
}

// --- tiles: the live values, each with its last few minutes ---------------------

type tile struct{ label, field, value string }

func (m *model) tiles() []tile {
	s := m.snap.Latest
	if s == nil {
		s = &Sample{}
	}
	slots := num(s.BusySlots, "%.0f")
	if in := m.snap.Info; in != nil && s.BusySlots != nil {
		slots += sDim.Render(fmt.Sprintf(" of %d", in.Slots))
	}
	return []tile{
		{"Generation", "gen_speed", num(s.GenSpeed, "%.1f tok/s")},
		{"Throughput", "throughput", num(s.Throughput, "%.1f tok/s")},
		{"Prefill", "prefill_speed", num(s.PrefillSpeed, "%.0f tok/s")},
		{"Prefill thru", "prefill_throughput", num(s.PrefillThroughput, "%.0f tok/s")},
		{"Busy slots", "busy_slots", slots},
		{"Queued", "queued", num(s.Queued, "%.0f")},
		{"Oldest req", "busy_for", secs(s.BusyFor)},
		{"KV pool", "kv_use", num(pct(s.KVUse), "%.1f%%")},
		{"Cache hits", "prompt_cache_hit_rate", num(pct(s.CacheHitRate), "%.0f%%")},
		{"Drafts kept", "draft_acceptance", num(pct(s.DraftAcceptance), "%.0f%%")},
		{"Requests", "requests_per_min", num(s.RequestsPerMin, "%.1f/min")},
		{"Service", "mean_service_time", secs(s.MeanService)},
	}
}

// tilesBody lays the tiles out in cols columns: label, value, sparkline.
func (m *model) tilesBody(w, cols int) string {
	ts := m.tiles()
	const gap = 2
	cw := (w - gap*(cols-1)) / cols
	const lw, vw = 13, 16
	sw := max(0, cw-lw-vw)
	rows := (len(ts) + cols - 1) / cols
	var b []string
	for r := 0; r < rows; r++ {
		var line string
		for c := 0; c < cols; c++ {
			i := r*cols + c
			if i >= len(ts) {
				break
			}
			t := ts[i]
			v := cut(t.value, vw-1)
			cell := sDim.Render(fmt.Sprintf("%-*s", lw, t.label)) + sBold.Render(v) +
				strings.Repeat(" ", max(1, vw-lipgloss.Width(v))) + spark(m.hist[t.field], sw)
			if c < cols-1 {
				cell += strings.Repeat(" ", max(0, cw+gap-lipgloss.Width(cell)))
			}
			line += cell
		}
		b = append(b, line)
	}
	return strings.Join(b, "\n")
}

// --- prompt cache ---------------------------------------------------------------------------

func (m *model) cacheBody(w int) string {
	const lw = 11
	c, s, in := m.snap.Cache, m.snap.Latest, m.snap.Info
	if c == nil {
		return sDim.Render("No /cache report yet.")
	}
	bw := max(4, w-lw-11)
	var b []string
	if c.MaxEntries > 0 {
		b = append(b, row("Entries", lw, bar(100*c.Entries/c.MaxEntries, bw)+fmt.Sprintf(" %.0f/%.0f", c.Entries, c.MaxEntries)))
	}
	// cap_mb is the size of one entry: the cache is full at max_entries of them.
	if in != nil && in.PromptCacheMB > 0 && c.MaxEntries > 0 {
		full := in.PromptCacheMB * (1 << 20) * c.MaxEntries
		b = append(b, row("Memory", lw, bar(100*c.Bytes/full, bw)+" "+bytesStr(c.Bytes)))
	} else {
		b = append(b, row("Memory", lw, bytesStr(c.Bytes)))
	}
	if s != nil && s.CacheDiskOn != nil {
		if *s.CacheDiskOn > 0 && val(s.CacheDiskBudget) > 0 {
			b = append(b, row("Disk tier", lw, bar(100*val(s.CacheDiskBytes)/val(s.CacheDiskBudget), bw)+" "+bytesStr(val(s.CacheDiskBytes))))
		} else if *s.CacheDiskOn > 0 {
			b = append(b, row("Disk tier", lw, "on, "+bytesStr(val(s.CacheDiskBytes))))
		} else {
			b = append(b, row("Disk tier", lw, sDim.Render("off")))
		}
	}
	b = append(b, row("Lookups", lw, fmt.Sprintf("%s hit, %s missed", count(c.Hits), count(c.Misses))))
	rate := fmt.Sprintf("%.0f%% requests, %.0f%% tokens", c.HitRate*100, c.TokenHitRate*100)
	b = append(b, row("Hit rate", lw, rate))
	if s != nil && s.CacheLookupRate != nil {
		b = append(b, row("Last 30 s", lw, fmt.Sprintf("%.0f%% of lookups hit", *s.CacheLookupRate*100)))
	}
	b = append(b, row("Saved", lw, count(c.PromptTokSave)+" prompt tokens"))
	b = append(b, row("Evicted", lw, count(c.Evicted)+sDim.Render("  refused ")+count(c.Refused)))
	if s != nil && s.Totals != nil && s.CacheDiskOn != nil {
		t := s.Totals
		b = append(b, row("Disk hits", lw, count(t.CacheDiskHits)+sDim.Render("  cut-backs ")+count(t.CacheDiskCuts)))
		b = append(b, row("Rewrites", lw, count(t.CacheRewrites)))
	}
	if s != nil && s.CacheStatsAge != nil {
		age := fmt.Sprintf("%.0f s old", *s.CacheStatsAge)
		if *s.CacheStatsAge > 30 {
			age = sWarn.Render(age + ": the engine hasn't reported lately")
		}
		b = append(b, row("Numbers", lw, age))
	}
	return strings.Join(b, "\n")
}

// --- NPU ------------------------------------------------------------------------------------

func (m *model) npuBody(w int) string {
	in := m.snap.Info
	if in == nil {
		return sDim.Render("reading…")
	}
	n := in.NPU
	if n == nil {
		if m.npu {
			return sDim.Render("Halogen reports no NPU models.")
		}
		return sDim.Render("No NPU (no-NPU edition, or none found).")
	}
	var b []string
	st := clean(n.Status)
	if st == "ok" {
		b = append(b, sGood.Render("● ok"))
	} else {
		b = append(b, sBad.Render("● "+orDash(st)))
	}
	if n.Error != nil {
		b = append(b, sBad.Render(clean(*n.Error)))
	}
	loaded := map[string]bool{}
	for _, l := range n.Loaded {
		loaded[l] = true
	}
	for _, name := range n.Models {
		if loaded[name] {
			b = append(b, sGood.Render("■ ")+cut(clean(name), w-12)+sGood.Render("  loaded"))
		} else {
			b = append(b, sFree.Render("□ ")+sDim.Render(cut(clean(name), w-2)))
		}
	}
	if len(n.Models) == 0 {
		b = append(b, sDim.Render("No NPU models configured."))
	}
	b = append(b, "", row("Queued", 10, fmt.Sprintf("%.0f", n.Queued)), row("Passes", 10, count(n.Passes)),
		row("Contexts", 10, fmt.Sprintf("%.0f", n.Contexts)))
	return strings.Join(b, "\n")
}

// --- events ---------------------------------------------------------------------------------

func (m *model) eventsBody(w, n int) string {
	ev := m.snap.Events
	if len(ev) == 0 {
		return sDim.Render("No restarts, outages or status changes yet.")
	}
	var b []string
	// Newest first, as the collector keeps them.
	for i := 0; i < len(ev) && len(b) < n; i++ {
		e := ev[i]
		var text string
		st := lipgloss.NewStyle()
		switch e.Kind {
		case "restart":
			text, st = "Restart", sAccent
		case "outage_start":
			text, st = "Outage started", sBad
		case "outage_end":
			text, st = "Outage ended", sGood
		case "status_change":
			from, to := "–", "–"
			if e.From != nil {
				from = clean(*e.From)
			}
			if e.To != nil {
				to = clean(*e.To)
			}
			text = "Status " + from + " to " + to
			switch to {
			case "down":
				st = sBad
			case "degraded":
				st = sWarn
			case "up":
				st = sGood
			}
		default:
			text = clean(e.Kind)
		}
		t := time.UnixMilli(e.T)
		line := sDim.Render(t.Format("Jan 02 15:04:05")+" ") + st.Render(text)
		if e.Detail != nil {
			line += sDim.Render("  " + clean(*e.Detail))
		}
		b = append(b, cut(line, w))
	}
	return strings.Join(b, "\n")
}

// --- the screen -----------------------------------------------------------------------------

func (m *model) engineHeader() string {
	in, s := m.snap.Info, m.snap.Latest
	if in == nil {
		if m.snapErr != "" {
			msg := " " + m.snapErr + ". halos-engine.service is where these numbers come from (sudo systemctl status halos-engine)."
			if m.healthOK {
				msg += " Halogen itself answers /health."
			}
			return sWarn.Render(cut(msg, m.w))
		}
		return sDim.Render(" reading…")
	}
	parts := []string{" " + sBold.Render(clean(in.Model))}
	if s != nil {
		parts = append(parts, badge(clean(s.Status)))
	}
	parts = append(parts, sDim.Render("Halogen ")+clean(in.VersionEngine))
	if in.UptimeSince != nil {
		parts = append(parts, sDim.Render("up ")+fmtDur(m.now().Sub(time.UnixMilli(*in.UptimeSince))))
	}
	if in.DrafterDefault != "" {
		parts = append(parts, sDim.Render("drafter ")+clean(in.DrafterDefault))
	}
	parts = append(parts, sDim.Render(fmt.Sprintf("%d slots × %s", in.Slots, count(float64(in.SlotCtx)))))
	if s != nil && s.Totals != nil {
		t := s.Totals
		parts = append(parts, sDim.Render("since start ")+fmt.Sprintf("%s requests, %s generated, %s read",
			count(t.Requests), count(t.PredictedTokens), count(t.PromptTokens)))
	}
	return cut(strings.Join(parts, sDim.Render("  ·  ")), m.w)
}

// viewEngine draws the whole screen and shows the h lines from the scroll offset: a small
// window scrolls (↑↓ PgUp PgDn) instead of losing the panels at the bottom.
func (m *model) viewEngine(h int) string { return m.scrolled(m.engineAll(h), h) }

// scrolled shows the h lines of s from the screen's scroll offset (kept within the text).
func (m *model) scrolled(s string, h int) string {
	lines := strings.Split(s, "\n")
	m.off[m.screen] = clamp(m.off[m.screen], 0, max(0, len(lines)-h))
	o := m.off[m.screen]
	return strings.Join(lines[o:min(len(lines), o+h)], "\n")
}

func (m *model) engineAll(h int) string {
	head := m.engineHeader()
	cols := clamp(m.w/46, 1, 4)
	live := panel("Live", m.tilesBody(m.w-4, cols), m.w, 0)
	var mid string
	switch {
	case m.w >= 130:
		aw := m.w * 9 / 20
		cw := (m.w - aw) / 2
		nw := m.w - aw - cw
		bodies := []string{m.matrixBody(aw-4, 4), m.cacheBody(cw - 4), m.npuBody(nw - 4)}
		hh := 0
		for i, wd := range []int{aw, cw, nw} {
			hh = max(hh, lipgloss.Height(panel("", bodies[i], wd, 0)))
		}
		mid = lipgloss.JoinHorizontal(lipgloss.Top, panel("Slots and KV pool", bodies[0], aw, hh),
			panel("Prompt cache", bodies[1], cw, hh), panel("NPU", bodies[2], nw, hh))
	case m.w >= 80:
		cw := m.w / 2
		cb, nb := m.cacheBody(cw-4), m.npuBody(m.w-cw-4)
		hh := max(lipgloss.Height(panel("", cb, cw, 0)), lipgloss.Height(panel("", nb, m.w-cw, 0)))
		mid = lipgloss.JoinVertical(lipgloss.Left, panel("Slots and KV pool", m.matrixBody(m.w-4, 3), m.w, 0),
			lipgloss.JoinHorizontal(lipgloss.Top, panel("Prompt cache", cb, cw, hh), panel("NPU", nb, m.w-cw, hh)))
	default:
		mid = lipgloss.JoinVertical(lipgloss.Left, panel("Slots and KV pool", m.matrixBody(m.w-4, 2), m.w, 0),
			panel("Prompt cache", m.cacheBody(m.w-4), m.w, 0), panel("NPU", m.npuBody(m.w-4), m.w, 0))
	}
	out := lipgloss.JoinVertical(lipgloss.Left, head, live, mid)
	// Events take what is left, at least their own lines (up to 10): in a small window the
	// screen scrolls to them.
	{
		left := h - lipgloss.Height(out)
		eh := max(3, min(len(m.snap.Events), 10)+2)
		if left >= eh {
			eh = min(left, max(3, len(m.snap.Events)+2))
		}
		out = lipgloss.JoinVertical(lipgloss.Left, out, panel("Events", m.eventsBody(m.w-4, eh-2), m.w, eh))
	}
	return out
}
