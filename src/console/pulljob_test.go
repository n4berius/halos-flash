package main

import (
	"strings"
	"testing"
)

func TestPullArgs(t *testing.T) {
	args, detach := pullArgs([]string{"someone/Repo", "--detach", "--file", "x.hgn"})
	if !detach || strings.Join(args, " ") != "someone/Repo --file x.hgn" {
		t.Fatalf("pullArgs: %q %v", args, detach)
	}
	if _, detach := pullArgs([]string{"27b"}); detach {
		t.Fatal("detach without --detach")
	}
}

func TestPullJobNames(t *testing.T) {
	j := pullJob{ID: "0123abcd", Kind: "flash", Args: []string{"someone/Repo", "--file", "x.hgn"}}
	if j.unit() != "halos-pull-0123abcd.service" || j.target() != "someone/Repo" {
		t.Fatalf("unit %q target %q", j.unit(), j.target())
	}
	for _, s := range []string{"running", "stopping"} {
		if (pullStatus{State: s}).ended() {
			t.Fatalf("%s counts as ended", s)
		}
	}
	for _, s := range []string{"done", "failed", "stopped", "gone"} {
		if !(pullStatus{State: s}).ended() {
			t.Fatalf("%s doesn't count as ended", s)
		}
	}
	for _, id := range []string{"0123abcd", "deadbeef"} {
		if !pullIDRe.MatchString(id) {
			t.Fatalf("%s refused", id)
		}
	}
	for _, id := range []string{"../x", "0123ABCD", "0123abc", "0123abcde", ""} {
		if pullIDRe.MatchString(id) {
			t.Fatalf("%q accepted as a job id", id)
		}
	}
}

func TestPullDaemonArgs(t *testing.T) {
	acts := actions()
	check := func(name string, a []string) error { return checkArgs(name, acts[name], a) }
	ok := [][]string{{"flash", "27b"}, {"flash", "someone/Repo-1.5"}, {"npu", "LiquidAI/LFM3-1.7B"}}
	for _, a := range ok {
		if err := check("pull", a); err != nil {
			t.Fatalf("pull %q refused: %v", a, err)
		}
	}
	bad := [][]string{{"npu", "27b"}, {"flash", "../x"}, {"flash", "-x"}, {"other", "a/b"}, {"flash", "a/b", "c"}, {"flash", "a b/c"}}
	for _, a := range bad {
		if err := check("pull", a); err == nil {
			t.Fatalf("pull %q accepted", a)
		}
	}
	if check("pull-stop", []string{"0123abcd"}) != nil || check("pull-stop", []string{"../x"}) == nil {
		t.Fatal("pull-stop's job id check")
	}
}

func TestKindProblems(t *testing.T) {
	good := "HALOGEN_A\tonoff\t0|1\t\tx\nHALOGEN_B\tint\t1..64\t8\tx\nHALOGEN_C\tform\t[0-9]+\t\tx\n"
	if p := kindProblems(good); len(p) != 0 {
		t.Fatalf("good file: %q", p)
	}
	for _, line := range []string{"HALOGEN_B\tint\t1-64\t\tx", "HALOGEN_C\tform\t([0-9]\t\tx", "HALOGEN_D\tnope\tx\t\tx"} {
		if p := kindProblems(line + "\n"); len(p) == 0 {
			t.Fatalf("%q passed", line)
		}
	}
}
