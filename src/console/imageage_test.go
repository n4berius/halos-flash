package main

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func TestImageAge(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	for built, want := range map[string]int{"2026-12-01T12:00:00Z": 10, "2026-10-01T00:00:00Z": 71, "t": -1, "2027-01-01T00:00:00Z": -1} {
		if got := imageAgeDays(&Deployment{Built: built}, now); got != want {
			t.Errorf("%s: %d, want %d", built, got, want)
		}
	}
	if imageAgeDays(nil, now) != -1 {
		t.Error("no deployment has an age")
	}
	m := newModel(t.Context(), Config{})
	m.w = 100
	ch := "linux-next"
	m.osInfo = OSInfo{Release: "0.23.1-1-alpha", Edition: "npu", Channel: &ch,
		Booted: &Deployment{Ref: "ghcr.io/n4berius/halos-flash:linux-next", Built: "2020-01-01T00:00:00Z"}}
	out := ansi.Strip(m.osBody(90))
	for _, want := range []string{"linux-next (ended: sudo halos switch edge)", "days ago: no security fixes since; sudo halos upgrade"} {
		if !strings.Contains(out, want) {
			t.Errorf("Overview lacks %q:\n%s", want, out)
		}
	}
	m.osInfo.Staged = &Deployment{Ref: "ghcr.io/n4berius/halos-flash:edge"}
	if out := ansi.Strip(m.osBody(90)); strings.Contains(out, "no security fixes") {
		t.Errorf("an old image warned with an update staged:\n%s", out)
	}
}
