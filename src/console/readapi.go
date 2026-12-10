package main

// The read-only API (`sudo halos api <what>`) and the built-in MCP server (`sudo halos mcp`).
// Both give the same facts as the console's screens, as JSON, and change nothing: no action of
// halosd is reachable from here. Secrets never appear: the API key and the HF token are never
// read, the UPS line gives only its target, tang only its addresses. The MCP server speaks
// JSON-RPC 2.0 over standard input and output (MCP's stdio transport), so a coding agent can
// use it today over SSH (ssh <admin>@<machine> sudo halos mcp) and later over halOS's own
// mTLS transport.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

type SystemView struct {
	CPUPercent    float64 `json:"cpu_percent"`
	MemTotal      uint64  `json:"mem_total_bytes"`
	MemAvailable  uint64  `json:"mem_available_bytes"`
	SwapTotal     uint64  `json:"swap_total_bytes"`
	SwapFree      uint64  `json:"swap_free_bytes"`
	Load          string  `json:"load"`
	UptimeSeconds int64   `json:"uptime_seconds"`
	GPU           GPU     `json:"gpu"`
	CPUTempC      *int64  `json:"cpu_temp_c,omitempty"`
	PowerProfile  string  `json:"power_profile"`
	NPU           bool    `json:"npu"`
	Disks         []Disk  `json:"disks"`
}

type StatusView struct {
	Time     time.Time     `json:"time"`
	Host     string        `json:"host"`
	Endpoint string        `json:"endpoint,omitempty"`
	OS       *OSInfo       `json:"os,omitempty"`
	OSError  string        `json:"os_error,omitempty"`
	Halogen  HalogenStatus `json:"halogen"`
	System   SystemView    `json:"system"`
}

type SettingView struct {
	Group   string `json:"group"`
	Name    string `json:"name"`
	Value   string `json:"value"`
	Source  string `json:"source"`
	Default string `json:"default,omitempty"`
	About   string `json:"about,omitempty"`
	Takes   string `json:"takes,omitempty"`
	Change  string `json:"change"`
}

type LogView struct {
	Time     time.Time `json:"time"`
	Unit     string    `json:"unit"`
	Priority int       `json:"priority"`
	Text     string    `json:"text"`
}

func readSystem(c Config) SystemView {
	var v SystemView
	a, _ := readCPU(c.Proc)
	time.Sleep(500 * time.Millisecond)
	b, _ := readCPU(c.Proc)
	v.CPUPercent = math.Round(cpuPercent(a, b)*10) / 10
	if m, err := readMem(c.Proc); err == nil {
		v.MemTotal, v.MemAvailable, v.SwapTotal, v.SwapFree = m.Total, m.Available, m.SwapTotal, m.SwapFree
	}
	v.Load = readLoad(c.Proc)
	v.UptimeSeconds = int64(readUptime(c.Proc).Seconds())
	v.GPU = readGPU(c.Sys)
	if t, ok := readCPUTemp(c.Sys); ok {
		v.CPUTempC = &t
	}
	v.PowerProfile = readWord(c.Sys + "/firmware/acpi/platform_profile")
	v.NPU = npuPresent(c.Dev)
	v.Disks = readDisks(c.Mounts)
	return v
}

func apiStatus(ctx context.Context, c Config) StatusView {
	h, _ := os.Hostname()
	v := StatusView{Time: time.Now().UTC(), Host: cut(clean(h), 64), Endpoint: readEndpoint(ctx, c)}
	if o, err := readOS(ctx, c); err == nil {
		v.OS = &o
	} else {
		v.OSError = cut(clean(err.Error()), 200)
	}
	v.Halogen, _ = readHalogen(ctx, c)
	v.System = readSystem(c)
	return v
}

func apiSettings(ctx context.Context, c Config, filter string) ([]SettingView, error) {
	var o OSInfo
	if r, err := readOS(ctx, c); err == nil {
		o = r
	}
	h, _ := readHalogen(ctx, c)
	list, err := readSettings(ctx, c, o, h)
	out := []SettingView{}
	f := strings.ToLower(filter)
	for _, s := range list {
		if f != "" && !strings.Contains(strings.ToLower(s.Name+" "+s.Group), f) {
			continue
		}
		sv := SettingView{Group: s.Group, Name: s.Name, Value: s.Value, Source: s.Source, Default: s.Default, About: s.About, Change: s.Command}
		if s.option() && editable(s) {
			sv.Takes = s.Kind.takes()
		}
		out = append(out, sv)
	}
	return out, err
}

var spans = map[string]time.Duration{"1h": time.Hour, "6h": 6 * time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour}

// apiHistory: the machine's numbers over a span, in at most points steps (averages), oldest
// first; nulls where nothing was saved. Halogen's own history (halos-engine.service's files) isn't
// offered here yet: the Health screen reads it.
func apiHistory(c Config, span string, points int) (map[string]any, error) {
	d, ok := spans[span]
	if !ok {
		return nil, fmt.Errorf("span must be one of 1h, 6h, 24h, 7d, 30d")
	}
	points = max(10, min(points, 500))
	now := time.Now()
	h := readHistory(c.History, now.Add(-d), now, points)
	series := map[string][]*float64{}
	for k, vals := range h {
		s := make([]*float64, len(vals))
		for i, v := range vals {
			if !math.IsNaN(v) && !math.IsInf(v, 0) {
				x := math.Round(v*100) / 100
				s[i] = &x
			}
		}
		series[k] = s
	}
	return map[string]any{"span": span, "from": now.Add(-d).UTC(), "to": now.UTC(), "points": points,
		"step_seconds": int(d.Seconds()) / points, "series": series}, nil
}

func apiLogs(ctx context.Context, c Config, source string, n int) ([]LogView, error) {
	var src *LogSource
	var names []string
	for i := range logSources {
		names = append(names, strings.ToLower(strings.ReplaceAll(logSources[i].Name, " ", "-")))
		if names[i] == source {
			src = &logSources[i]
		}
	}
	if src == nil {
		return nil, fmt.Errorf("source must be one of %s", strings.Join(names, ", "))
	}
	n = max(1, min(n, 500))
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := command(ctx, c.Journal, append([]string{"--no-pager", "-o", "json", "-n", strconv.Itoa(n)}, src.Args...)...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	out := []LogView{}
	eachLine(stdout, 1<<20, func(b []byte) {
		if l, ok := parseJournal(b); ok && len(out) < n && (!slices.Contains(src.Args, "--priority=warning") || l.Priority <= 4) && !isPoll(l) {
			out = append(out, LogView{l.Time.UTC(), l.Unit, l.Priority, l.Text})
		}
	})
	cmd.Wait()
	return out, nil
}

func apiSelftest(ctx context.Context, c Config) map[string]any {
	ch := make(chan Check, 256)
	done := make(chan error, 1)
	go func() { done <- runSelftest(ctx, c, ch); close(ch) }()
	var checks []Check
	var summary *Check
	for x := range ch {
		if x.Type == "summary" {
			x := x
			summary = &x
		} else if x.Type == "check" {
			checks = append(checks, x)
		}
	}
	out := map[string]any{"checks": checks}
	if summary != nil {
		out["summary"] = summary
	}
	if err := <-done; err != nil && summary == nil {
		out["error"] = cut(clean(err.Error()), 200)
	}
	return out
}

func apiEngine(ctx context.Context, c Config) (any, error) {
	s, err := readSnapshot(ctx, c)
	if err != nil {
		return map[string]any{"collector": err.Error(), "halogen_up": healthUp(ctx, c)}, nil
	}
	return s, nil
}

// --- halos api -------------------------------------------------------------------------------

const apiUsage = `usage: sudo halos api status | engine | settings [<filter>] | history <1h|6h|24h|7d|30d> [<points>]
                    | logs <halogen|front-door|warnings|everything> [<lines>] | selftest
`

func apiMain(c Config, args []string, w io.Writer) int {
	ctx := context.Background()
	var v any
	var err error
	switch {
	case len(args) == 1 && args[0] == "status":
		v = apiStatus(ctx, c)
	case len(args) == 1 && args[0] == "engine":
		v, err = apiEngine(ctx, c)
	case len(args) <= 2 && len(args) >= 1 && args[0] == "settings":
		f := ""
		if len(args) == 2 {
			f = args[1]
		}
		v, err = apiSettings(ctx, c, f)
	case (len(args) == 2 || len(args) == 3) && args[0] == "history":
		n := 120
		if len(args) == 3 {
			if n, err = strconv.Atoi(args[2]); err != nil {
				break
			}
		}
		v, err = apiHistory(c, args[1], n)
	case (len(args) == 2 || len(args) == 3) && args[0] == "logs":
		n := 100
		if len(args) == 3 {
			if n, err = strconv.Atoi(args[2]); err != nil {
				break
			}
		}
		v, err = apiLogs(ctx, c, args[1], n)
	case len(args) == 1 && args[0] == "selftest":
		v = apiSelftest(ctx, c)
	default:
		fmt.Fprint(os.Stderr, apiUsage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "halos api:", cut(clean(err.Error()), 200))
		return 1
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return 1
	}
	return 0
}

// --- halos mcp -------------------------------------------------------------------------------

type rpcReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcErr struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResp struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcErr         `json:"error,omitempty"`
}

var mcpVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

type mcpTool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
}

func obj(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

var readOnly = map[string]any{"readOnlyHint": true, "destructiveHint": false, "openWorldHint": false}

func mcpTools() []mcpTool {
	return []mcpTool{
		{Name: "status", Title: "Machine status", Description: "halOS's release, channel and next boot; Halogen's service, checkpoint, model id and API settings; CPU, memory, GPU, temperatures, power profile, NPU and every mounted disk. Read-only.",
			InputSchema: obj(map[string]any{}), Annotations: readOnly},
		{Name: "engine", Title: "Halogen engine", Description: "Halogen's live numbers from halos-engine.service: speeds, slots, queue, KV pool, prompt cache, draft acceptance, NPU models loaded and recent events. Read-only.",
			InputSchema: obj(map[string]any{}), Annotations: readOnly},
		{Name: "settings", Title: "Settings", Description: "halOS's switches and every Halogen option: value, where it comes from, default, what it takes and the command that changes it. Optional filter on name or group. Read-only: changes go through the console or sudo halos.",
			InputSchema: obj(map[string]any{"filter": map[string]any{"type": "string", "maxLength": 80, "description": "Only settings whose name or group contains this text"}}), Annotations: readOnly},
		{Name: "history", Title: "History", Description: "The machine's saved numbers over a span (CPU, memory, swap, disk and network bytes per second, GPU, GTT, temperatures, power, load), averaged into points. Read-only.",
			InputSchema: obj(map[string]any{"span": map[string]any{"type": "string", "enum": []string{"1h", "6h", "24h", "7d", "30d"}},
				"points": map[string]any{"type": "integer", "minimum": 10, "maximum": 500}}, "span"), Annotations: readOnly},
		{Name: "logs", Title: "Journal", Description: "The newest journal lines of one source: halogen (Halogen and its download step), front-door (Caddy), warnings (every service), everything. Read-only.",
			InputSchema: obj(map[string]any{"source": map[string]any{"type": "string", "enum": []string{"halogen", "front-door", "warnings", "everything"}},
				"lines": map[string]any{"type": "integer", "minimum": 1, "maximum": 500}}, "source"), Annotations: readOnly},
		{Name: "selftest", Title: "Selftest", Description: "Runs halOS's hardware and setup checklist (read-only checks, about a minute) and gives each check's status and message.",
			InputSchema: obj(map[string]any{}), Annotations: map[string]any{"readOnlyHint": true, "destructiveHint": false, "openWorldHint": false, "idempotentHint": true}},
	}
}

func mcpCall(ctx context.Context, c Config, name string, raw json.RawMessage) (any, error) {
	var a struct {
		Filter string `json:"filter"`
		Span   string `json:"span"`
		Points int    `json:"points"`
		Source string `json:"source"`
		Lines  int    `json:"lines"`
	}
	if len(raw) > 0 && string(raw) != "null" {
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&a); err != nil {
			return nil, fmt.Errorf("arguments: %s", cut(clean(err.Error()), 120))
		}
	}
	switch name {
	case "status":
		return apiStatus(ctx, c), nil
	case "engine":
		return apiEngine(ctx, c)
	case "settings":
		return apiSettings(ctx, c, cut(a.Filter, 80))
	case "history":
		if a.Points == 0 {
			a.Points = 120
		}
		return apiHistory(c, a.Span, a.Points)
	case "logs":
		if a.Lines == 0 {
			a.Lines = 100
		}
		return apiLogs(ctx, c, a.Source, a.Lines)
	case "selftest":
		return apiSelftest(ctx, c), nil
	}
	return nil, errNoTool
}

var errNoTool = errors.New("no such tool")

// mcpServe answers JSON-RPC requests, one per line, until the input ends. Requests run one at a
// time; notifications get no answer.
func mcpServe(ctx context.Context, c Config, in io.Reader, out io.Writer) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	send := func(id json.RawMessage, result any, e *rpcErr) error {
		return enc.Encode(rpcResp{JSONRPC: "2.0", ID: id, Result: result, Error: e})
	}
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var r rpcReq
		if err := json.Unmarshal([]byte(line), &r); err != nil || r.JSONRPC != "2.0" || r.Method == "" {
			if err := send(json.RawMessage("null"), nil, &rpcErr{-32700, "not a JSON-RPC 2.0 request"}); err != nil {
				return err
			}
			continue
		}
		if len(r.ID) == 0 { // a notification (notifications/initialized, cancelled): nothing to answer
			continue
		}
		var result any
		var e *rpcErr
		switch r.Method {
		case "initialize":
			var p struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			json.Unmarshal(r.Params, &p)
			v := mcpVersions[0]
			for _, s := range mcpVersions {
				if s == p.ProtocolVersion {
					v = s
				}
			}
			result = map[string]any{"protocolVersion": v, "capabilities": map[string]any{"tools": map[string]any{"listChanged": false}},
				"serverInfo":   map[string]any{"name": "halos", "title": "halOS", "version": "1"},
				"instructions": "Read-only facts about this halOS machine (Halogen inference server). Nothing here changes the machine."}
		case "ping":
			result = map[string]any{}
		case "tools/list":
			result = map[string]any{"tools": mcpTools()}
		case "tools/call":
			var p struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if err := json.Unmarshal(r.Params, &p); err != nil {
				e = &rpcErr{-32602, "invalid params"}
				break
			}
			v, err := mcpCall(ctx, c, p.Name, p.Arguments)
			if errors.Is(err, errNoTool) {
				e = &rpcErr{-32602, "unknown tool: " + cut(clean(p.Name), 40)}
				break
			}
			if err != nil {
				result = map[string]any{"content": []map[string]any{{"type": "text", "text": cut(clean(err.Error()), 400)}}, "isError": true}
				break
			}
			b, _ := json.MarshalIndent(v, "", " ")
			res := map[string]any{"content": []map[string]any{{"type": "text", "text": string(b)}}, "isError": false}
			var sc map[string]any // structured content must be an object; lists stay text only
			if json.Unmarshal(b, &sc) == nil {
				res["structuredContent"] = sc
			}
			result = res
		default:
			e = &rpcErr{-32601, "method not found: " + cut(clean(r.Method), 40)}
		}
		if err := send(r.ID, result, e); err != nil {
			return err
		}
	}
	return sc.Err()
}
