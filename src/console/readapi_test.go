package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestAPI(t *testing.T) {
	c := fakeConfig(t)
	var out bytes.Buffer
	if apiMain(c, []string{"settings", "ups"}, &out) != 0 {
		t.Fatal("settings")
	}
	var list []SettingView
	if err := json.Unmarshal(out.Bytes(), &list); err != nil || len(list) != 1 || !strings.HasPrefix(list[0].Value, "ups@nas.lan:3493") {
		t.Fatalf("settings ups: %v %s", err, out.String())
	}
	out.Reset()
	if apiMain(c, []string{"status"}, &out) != 0 || !strings.Contains(out.String(), `"release": "0.22.2-1-alpha"`) {
		t.Fatalf("status: %s", out.String())
	}
	if strings.Contains(out.String(), "\x1b") {
		t.Fatal("an escape got through")
	}
	out.Reset()
	if apiMain(c, []string{"history", "2h"}, &out) != 1 || apiMain(c, []string{"logs", "secret"}, &out) != 1 || apiMain(c, []string{"shell"}, &out) != 2 {
		t.Fatal("bad arguments accepted")
	}
	out.Reset()
	if apiMain(c, []string{"settings"}, &out) != 0 || strings.Contains(out.String(), "s3cr3t") {
		t.Fatal("the UPS password got out")
	}
}

func TestMCP(t *testing.T) {
	c := fakeConfig(t)
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"settings","arguments":{"filter":"HALOGEN_SLOTS"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"history","arguments":{"span":"2h"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"shell","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"settings","arguments":{"command":"rm"}}}`,
		`not json`,
		`{"jsonrpc":"2.0","id":"x","method":"resources/list"}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"status"}}`,
		`{"jsonrpc":"2.0","id":8,"method":"ping"}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	if err := mcpServe(context.Background(), c, strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 10 {
		t.Fatalf("%d answers:\n%s", len(lines), out.String())
	}
	var r []map[string]any
	for _, l := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatal(err)
		}
		r = append(r, m)
	}
	res := func(i int) map[string]any { m, _ := r[i]["result"].(map[string]any); return m }
	if res(0)["protocolVersion"] != "2025-06-18" {
		t.Errorf("initialize: %v", r[0])
	}
	if tools, _ := res(1)["tools"].([]any); len(tools) != 6 {
		t.Errorf("tools/list: %v", r[1])
	}
	if res(2)["isError"] != false || !strings.Contains(lines[2], "HALOGEN_SLOTS") || strings.Contains(lines[2], "HALOGEN_MTP\\\"") {
		t.Errorf("settings: %s", lines[2])
	}
	if res(3)["isError"] != true {
		t.Errorf("a bad span: %s", lines[3])
	}
	if e, _ := r[4]["error"].(map[string]any); e == nil || e["code"] != -32602.0 {
		t.Errorf("unknown tool: %s", lines[4])
	}
	if res(5)["isError"] != true {
		t.Errorf("an unknown argument: %s", lines[5])
	}
	if e, _ := r[6]["error"].(map[string]any); e == nil || e["code"] != -32700.0 {
		t.Errorf("not json: %s", lines[6])
	}
	if e, _ := r[7]["error"].(map[string]any); e == nil || e["code"] != -32601.0 || r[7]["id"] != "x" {
		t.Errorf("unknown method: %s", lines[7])
	}
	if sc, _ := res(8)["structuredContent"].(map[string]any); sc == nil || sc["host"] == nil {
		t.Errorf("status: %s", lines[8])
	}
	if r[9]["id"] != 8.0 {
		t.Errorf("ping: %s", lines[9])
	}
}
