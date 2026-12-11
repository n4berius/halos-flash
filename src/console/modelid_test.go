package main

import (
	"context"
	"testing"
)

func TestOwnModelID(t *testing.T) {
	list := "# comment\nd3-nano\tsmall\nlfm3-1.7b\tchat\n"
	for _, c := range []struct{ name, info, npu, want string }{
		{"mine", "model=qwen3.8-flash-next\nrepo=someone/x", "", "mine"},
		{"qwen3.8-flash-next-ht43", "model=qwen3.8-flash-next\nrepo=peonist-ai/halogen-qwen3.8-flash-next", "", defaultID},
		{"x", "model=qwen3.8-27b\nrepo=peonist-ai/halogen-qwen3.8-27b-ht4", "", "halogen-qwen3.8-27b"},
		{"y", "model=qwen4-35b-a3b\nrepo=peonist-ai/a\ngguf=f.gguf", "", "y"},
		{"d3-nano", "model=qwen4-35b-a3b\nrepo=me/a", "", "halogen-qwen4-35b-a3b"},
		{"ovis", "repo=me/a", `"d3-nano,/models/custom/ovis:fast"`, defaultID},
	} {
		if got := ownModelID(c.name, c.info, list, c.npu); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestNoticeOnScreenChange(t *testing.T) {
	m := newModel(context.Background(), defaultConfig())
	m.notice = "Saved."
	m.goTo((m.screen + 1) % screens)
	if m.notice != "" {
		t.Errorf("a screen change kept %q", m.notice)
	}
	m.notice = "Signed out."
	m.goTo((m.screen + 1) % screens)
	if m.notice != "Signed out." {
		t.Error("a screen change hid the sign-out")
	}
}
