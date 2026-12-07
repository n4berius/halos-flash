package main

import (
	"os"
	"os/exec"
	"testing"
)

// The release commands' behaviour is checked by tests/os-commands.sh (halosctl's old tests, with
// fake bootc and skopeo), run here with this test binary standing in for halos.
func TestOSCommandsScript(t *testing.T) {
	for _, p := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip(p + " isn't installed")
		}
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "../../tests/os-commands.sh")
	cmd.Env = append(os.Environ(), "HALOS_BIN="+self, "HALOS_TEST_AS_HALOS=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Logf("%s", out)
}

func TestReleaseNames(t *testing.T) {
	for s, want := range map[string]bool{"0.20.7": true, "0.20.7-1-stable": true, "0.20.7-2-alpha": true, "0.19.0-rc.1": true,
		"0.20.7-r2": false, "0.20.7-0-alpha": false, "0.20.7-2-beta": false, "0.20.7-2": false, "0.19; reboot": false} {
		if releaseRe.MatchString(s) != want {
			t.Errorf("%s: want %v", s, want)
		}
	}
}
