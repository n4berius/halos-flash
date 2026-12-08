package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The release commands' behaviour is checked by tests/os-commands.sh (halosctl's old tests, with
// fake bootc and skopeo), run here with this test binary standing in for halos.
func TestOSCommandsScript(t *testing.T) { runShellTest(t, "os-commands.sh", "bash", "jq") }

// tests/ups.sh: halos ups against a stand-in NUT server (netcmd.go).
func TestUPSScript(t *testing.T) { runShellTest(t, "ups.sh", "bash", "python3") }

// tests/ssh-unlock.sh, tang-unlock.sh and setup.sh: halos ssh-unlock, tang-unlock and setup
// (unlockcmd.go) through halosctl, against the helpers and fakes.
func TestSSHUnlockScript(t *testing.T) {
	runShellTest(t, "ssh-unlock.sh", "bash", "ssh-keygen", "python3")
}
func TestTangUnlockScript(t *testing.T) { runShellTest(t, "tang-unlock.sh", "bash", "jq") }
func TestSetupScript(t *testing.T)      { runShellTest(t, "setup.sh", "bash", "script") }

// runShellTest runs one of tests/*.sh with this test binary as halos.
func runShellTest(t *testing.T, script string, needs ...string) {
	for _, p := range needs {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip(p + " isn't installed")
		}
	}
	if os.Getenv("HALOS_TEST_NO_REPO") == "1" {
		t.Skip("no repository here (the image build)")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "../../tests/"+script)
	cmd.Env = append(os.Environ(), "HALOS_BIN="+self, "HALOS_TEST_AS_HALOS=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Logf("%s", out)
}

// Under sudo the test hooks are ignored: halos reads only the real paths and the real uid.
func TestOSHooksUnderSudo(t *testing.T) {
	for _, k := range []string{"HALOGEN_RELEASE_FILE", "HALOS_HISTORY", "HALOS_POLICY", "HALOS_KEY", "HALOS_IMAGE_KEY",
		"HALOGEN_SYS", "HALOS_PROFILE_FILE", "HALOS_PLATFORM_PROFILE", "HALOS_UPS_HELPER", "HALOS_UPS_CONF", "HALOS_UPS_NAP_MS"} {
		t.Setenv(k, "/tmp/hook")
	}
	t.Setenv("HALOS_FAKE_UID", "4242")
	e := osHooks()
	if e.history != "/tmp/hook" || e.uid != 4242 {
		t.Fatalf("hooks not taken outside sudo: %+v", e)
	}
	t.Setenv("SUDO_COMMAND", "/usr/bin/halos history")
	e = osHooks()
	if e.release != "/usr/share/halogen/release.env" || e.history != "/var/lib/halos/history" || e.policy != "/etc/containers/policy.json" ||
		e.key != "/etc/pki/containers/halos-flash.pub" || e.imageKey != "/usr/etc/pki/containers/halos-flash.pub" || e.sys != "/sys" ||
		e.profile != "/etc/halos/platform-profile" || e.platformProfile != "/usr/libexec/halogen/platform-profile" ||
		e.upsHelper != "/usr/libexec/halogen/ups" || e.upsConf != "/etc/ups/upsmon.conf" || e.nap != time.Second || e.uid != os.Geteuid() {
		t.Fatalf("a hook was taken under sudo: %+v", e)
	}
}

// Under sudo, halos drops every hook from its environment, so the helpers it runs take none.
func TestScrubHooks(t *testing.T) {
	for _, kv := range os.Environ() { // put back afterwards whatever the run has (HALOS_TEST_NO_REPO)
		if k, v, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "HALOS_") || strings.HasPrefix(k, "HALOGEN_") {
			t.Setenv(k, v)
		}
	}
	t.Setenv("HALOS_UPS_ETC", "/tmp/hook")
	t.Setenv("HALOGEN_SYS", "/tmp/hook")
	t.Setenv("SUDO_COMMAND", "")
	scrubHooks()
	if os.Getenv("HALOS_UPS_ETC") == "" {
		t.Fatal("hooks dropped outside sudo")
	}
	t.Setenv("SUDO_COMMAND", "/usr/bin/halos ups")
	scrubHooks()
	if os.Getenv("HALOS_UPS_ETC") != "" || os.Getenv("HALOGEN_SYS") != "" {
		t.Fatal("a hook stayed under sudo")
	}
}

func TestReleaseNames(t *testing.T) {
	for s, want := range map[string]bool{"0.20.7": true, "0.20.7-1-stable": true, "0.20.7-2-alpha": true, "0.19.0-rc.1": true,
		"0.20.7-r2": false, "0.20.7-0-alpha": false, "0.20.7-2-beta": false, "0.20.7-2": false, "0.19; reboot": false} {
		if releaseRe.MatchString(s) != want {
			t.Errorf("%s: want %v", s, want)
		}
	}
}
