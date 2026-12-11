package main

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The release commands' behaviour is checked by tests/os-commands.sh (the old bash tool's tests, with
// fake bootc and skopeo), run here with this test binary standing in for halos.
func TestOSCommandsScript(t *testing.T) { runShellTest(t, "os-commands.sh", "bash", "jq") }

// tests/ups.sh: halos ups against a stand-in NUT server (netcmd.go).
// hostname, timezone and network (hostcmd.go): tests/host-commands.sh.
func TestHostCommandsScript(t *testing.T) { runShellTest(t, "host-commands.sh", "bash") }

func TestUPSScript(t *testing.T) { runShellTest(t, "ups.sh", "bash", "python3") }

// tests/ssh-unlock.sh, tang-unlock.sh and setup.sh: halos ssh-unlock, tang-unlock and setup
// (unlockcmd.go), against the helpers and fakes.
func TestSSHUnlockScript(t *testing.T) {
	runShellTest(t, "ssh-unlock.sh", "bash", "ssh-keygen", "python3")
}
func TestTangUnlockScript(t *testing.T) { runShellTest(t, "tang-unlock.sh", "bash", "jq") }
func TestSetupScript(t *testing.T)      { runShellTest(t, "setup.sh", "bash", "script") }

// tests/https-command.sh: halos https (httpscmd.go), against the real https helper.
func TestHTTPSScript(t *testing.T) { runShellTest(t, "https-command.sh", "bash", "openssl", "jq") }

// tests/engine-commands.sh: the engine commands (status, start, api-key, flash, model...).
func TestEngineCommandsScript(t *testing.T) {
	runShellTest(t, "engine-commands.sh", "bash", "script", "jq", "flock")
}

// tests/settings.sh: halos settings (the console's Settings screen, --editor, --state, --apply, --check-kinds).
func TestSettingsScript(t *testing.T) {
	runShellTest(t, "settings.sh", "bash", "script", "python3", "flock")
}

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
		"HALOGEN_SYS", "HALOS_PROFILE_FILE", "HALOS_PLATFORM_PROFILE", "HALOS_UPS_HELPER", "HALOS_UPS_CONF", "HALOS_UPS_NAP_MS",
		"HALOS_SSH_UNLOCK", "HALOS_TANG_UNLOCK", "HALOGEN_DEV", "HALOS_SSHD_DROPIN", "HALOGEN_STATE_DIR", "HALOGEN_CONFIGS_DIR",
		"HALOS_HTTPS_HELPER", "HALOS_CTL", "HALOS_HTTPS_ETC", "HALOS_ENDPOINT_HELPER", "HALOS_ACME_WAIT", "HALOS_HTTPS_NAP_MS", "HALOS_LOCK_DIR",
		"HALOS_HOSTNAMECTL", "HALOS_TIMEDATECTL", "HALOS_NMCLI", "HALOS_HOSTNAME_FILE", "HALOS_ZONEINFO", "HALOS_PROC_NET", "HALOS_NET_WAIT_MS", "HALOS_LOCALTIME", "HALOS_RESTORECON", "HALOS_DISKPASS_STATE"} {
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
		e.upsHelper != "/usr/libexec/halogen/ups" || e.upsConf != "/etc/ups/upsmon.conf" || e.nap != time.Second || e.uid != os.Geteuid() ||
		e.lockDir != "/run/halos-locks" {
		t.Fatalf("a hook was taken under sudo: %+v", e)
	}
	if e.u != (unlockEnv{sshUnlock: "/usr/libexec/halogen/ssh-unlock", tang: "/usr/libexec/halogen/tang-unlock", dev: "/dev",
		keysOnly: "/etc/ssh/sshd_config.d/20-halos-keys-only.conf", state: "/var/lib/halogen", configs: "/srv/configs",
		https: "/usr/libexec/halogen/https", ctl: "/usr/bin/halos"}) {
		t.Fatalf("an unlock hook was taken under sudo: %+v", e.u)
	}
	if e.httpsEtc != "/etc/halos" || e.endpoint != "/usr/libexec/halogen/endpoint" || e.acmeWait != 300*time.Second || e.httpsNap != time.Second {
		t.Fatalf("an https hook was taken under sudo: %+v", e)
	}
	if e.hostnamectl != "hostnamectl" || e.timedatectl != "timedatectl" || e.nmcli != "nmcli" || e.hostFile != "/etc/hostname" ||
		e.zoneinfo != "/usr/share/zoneinfo" || e.procNet != "/proc/net" || e.netWait != 30*time.Second ||
		e.localtime != "/etc/localtime" || e.restorecon != "restorecon" {
		t.Fatalf("a host-settings hook was taken under sudo: %+v", e)
	}
}

// A signal while a helper runs waits for the helper (its own traps put things back), as bash did:
// TERM then ends halos with 143; Ctrl-C only when the helper died of it.
func TestWaitForChildOnSignal(t *testing.T) {
	r := &osRun{}
	code := func(name string, args ...string) (c int, took time.Duration) {
		start := time.Now()
		defer func() {
			took = time.Since(start)
			if p := recover(); p != nil {
				c = p.(osExit).code
			}
		}()
		cmd := exec.Command(name, args...)
		go func() { time.Sleep(100 * time.Millisecond); syscall.Kill(os.Getpid(), syscall.SIGTERM) }()
		return exitCode(r.wait(cmd)), 0
	}
	if c, took := code("sh", "-c", "sleep 0.5; exit 0"); c != 143 || took < 400*time.Millisecond {
		t.Fatalf("TERM: code %d after %v, want 143 after the child ended", c, took)
	}
	cmd := exec.Command("sh", "-c", "trap 'exit 3' INT; sleep 0.5 & wait")
	go func() { time.Sleep(100 * time.Millisecond); syscall.Kill(os.Getpid(), syscall.SIGINT) }()
	if err := r.wait(cmd); exitCode(err) != 0 { // the INT went to halos only; the child ends normally
		t.Fatalf("INT: %v", err)
	}
	r.trapping = true
	if c, _ := code("sh", "-c", "sleep 0.3"); c != 0 {
		t.Fatalf("trapping: wait ended halos (%d)", c)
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

// Tab completion (files/usr/share/bash-completion/completions/halos) offers every command halos
// takes at the top and nothing else; tests/completion.sh checks the subcommands and names.
func TestCompletionTopLevel(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash isn't installed")
	}
	if os.Getenv("HALOS_TEST_NO_REPO") == "1" {
		t.Skip("no repository here (the image build)")
	}
	want := map[string]bool{"console": true, "api": true, "mcp": true, "do": true, "remote": true, "recovery": true, "disk-passphrase": true, "accounts": true}
	for c := range osCommands {
		want[c] = true
	}
	for c := range engineCommands {
		want[c] = true
	}
	cmd := exec.Command("bash", "-c", `. "$1"; COMP_WORDS=(halos ''); COMP_CWORD=1; COMPREPLY=(); _halos; printf '%s\n' "${COMPREPLY[@]}"`,
		"bash", "../../files/usr/share/bash-completion/completions/halos")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, w := range strings.Fields(string(out)) {
		got[w] = true
		if !want[w] {
			t.Errorf("completion offers %q, which halos doesn't take", w)
		}
	}
	for w := range want {
		if !got[w] {
			t.Errorf("completion doesn't offer %q", w)
		}
	}
}

// upsTarget finds halOS's upsmon.conf by its first line, in this release's wording and in the
// older releases' (an upgraded machine keeps its file), and nothing else.
func TestUPSTargetMarkers(t *testing.T) {
	d := t.TempDir()
	for first, want := range map[string]string{
		"# halOS: written by sudo halos ups on (halOS).":    "ups@nas.lan:3493",
		"# halOS: written by sudo halosctl ups on (halOS).": "ups@nas.lan:3493",
		"# someone else's file":                             "",
	} {
		p := filepath.Join(d, "upsmon.conf")
		if err := os.WriteFile(p, []byte(first+"\nMONITOR ups@nas.lan:3493 1 upsmon pw secondary\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := upsTarget(p); got != want {
			t.Errorf("%q: %q, want %q", first, got, want)
		}
	}
}

// halos do's completion offers list and every halosd action that halos do can send (no secret
// ones), the API's history spans and log sources.
func TestCompletionDoActions(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash isn't installed")
	}
	if os.Getenv("HALOS_TEST_NO_REPO") == "1" {
		t.Skip("no repository here (the image build)")
	}
	offer := func(words ...string) map[string]bool {
		t.Helper()
		cmd := exec.Command("bash", append([]string{"-c", `. "$1"; shift; COMP_WORDS=("$@" ''); COMP_CWORD=$#; COMPREPLY=(); _halos; printf '%s\n' "${COMPREPLY[@]}"`,
			"bash", "../../files/usr/share/bash-completion/completions/halos"}, words...)...)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, w := range strings.Fields(string(out)) {
			got[w] = true
		}
		return got
	}
	want := map[string]bool{"list": true}
	for name, a := range actions() {
		if !a.secret {
			want[name] = true
		}
	}
	if got := offer("halos", "do"); !maps.Equal(got, want) {
		t.Errorf("halos do offers %v, want %v", slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
	}
	for s := range spans {
		if !offer("halos", "api", "history")[s] {
			t.Errorf("api history doesn't offer %s", s)
		}
	}
	for _, s := range logSources {
		if n := strings.ToLower(strings.ReplaceAll(s.Name, " ", "-")); !offer("halos", "api", "logs")[n] {
			t.Errorf("api logs doesn't offer %s", n)
		}
	}
	if !offer("halos", "console")["--settings"] {
		t.Error("console doesn't offer --settings")
	}
}
