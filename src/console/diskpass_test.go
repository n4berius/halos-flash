package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// diskConfig: a crypttab naming one volume, a cryptsetup whose luksDump prints $d/header.json,
// a systemd-cryptenroll that records its arguments and the passphrases it was given, and the
// Secure Boot variable.
func diskConfig(t *testing.T, header string, secureBoot byte) (Config, string) {
	c := fakeConfig(t)
	d := t.TempDir()
	write(t, c.Etc+"/crypttab", "# comment\nluks-u1 UUID=0f6a1b2c-0000-4000-8000-123456789abc none discard\n")
	write(t, d+"/header.json", header)
	c.Cryptsetup = filepath.Join(d, "cryptsetup")
	write(t, c.Cryptsetup, "#!/bin/sh\n[ \"$*\" = \"luksDump --dump-json-metadata "+c.Dev+"/disk/by-uuid/0f6a1b2c-0000-4000-8000-123456789abc\" ] || exit 9\ncat "+d+"/header.json\n")
	c.Cryptenroll = filepath.Join(d, "cryptenroll")
	write(t, c.Cryptenroll, "#!/bin/sh\necho \"$* new=${NEWPASSWORD:-} old=${PASSWORD:-}\" >> "+d+"/log\n[ ! -e "+d+"/fail ] || { echo 'Failed to unseal secret using TPM2: No such device' >&2; exit 1; }\n")
	os.Chmod(c.Cryptsetup, 0o755)
	os.Chmod(c.Cryptenroll, 0o755)
	write(t, c.Sys+"/firmware/efi/efivars/SecureBoot-8be4df61-93ca-11d2-aa0d-00e098032b8c", string([]byte{6, 0, 0, 0, secureBoot}))
	c.Auth = ""
	return c, d
}

const (
	tpmOnly    = `{"keyslots":{"1":{"type":"luks2"}},"tokens":{"0":{"type":"systemd-tpm2","keyslots":["1"]}}}`
	tpmAndPass = `{"keyslots":{"0":{"type":"luks2"},"1":{"type":"luks2"}},"tokens":{"0":{"type":"systemd-tpm2","keyslots":["1"]}}}`
)

func TestDiskPassState(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ header, want string }{
		{tpmOnly, "needed"},
		{tpmAndPass, "set"},
		{`{"keyslots":{"0":{"type":"luks2"}},"tokens":{}}`, "set"},
		{`{"keyslots":{"1":{}},"tokens":{"0":{"type":"clevis","keyslots":["1"]}}}`, "unknown"}, // tang only: not ours
		{`not json`, "unknown"},
	} {
		c, _ := diskConfig(t, tc.header, 1)
		if got := diskPassState(ctx, c); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.header, got, tc.want)
		}
	}
	c, _ := diskConfig(t, tpmOnly, 1)
	os.Remove(c.Etc + "/crypttab")
	if got := diskPassState(ctx, c); got != "none" {
		t.Errorf("no crypttab: %s", got)
	}
	write(t, c.Etc+"/crypttab", "luks-x /dev/sda3 none\n")
	if got := diskPassState(ctx, c); got != "none" {
		t.Errorf("a volume not named by UUID: %s", got)
	}
}

func TestDiskPassSet(t *testing.T) {
	t.Setenv("SUDO_USER", "")
	dev := "/disk/by-uuid/0f6a1b2c-0000-4000-8000-123456789abc"
	set := func(c Config, in string) (int, string, string) {
		var out, errw strings.Builder
		code := diskPassMain(c, []string{"set"}, strings.NewReader(in), &out, &errw)
		return code, out.String(), errw.String()
	}
	// Secure Boot on: the passphrase is added with the TPM's unlock, then the TPM bound to PCR 7
	// with the new passphrase's; neither reaches the command line.
	c, d := diskConfig(t, tpmOnly, 1)
	code, out, errw := set(c, "my disk pass\n")
	b, _ := os.ReadFile(d + "/log")
	want := "--unlock-tpm2-device=auto --password " + c.Dev + dev + " new=my disk pass old=\n" +
		"--wipe-slot=tpm2 --tpm2-device=auto --tpm2-pcrs=7 " + c.Dev + dev + " new= old=my disk pass\n"
	if code != 0 || string(b) != want || !strings.Contains(out, "only while Secure Boot is on") {
		t.Fatalf("set: %d %q %q\n%s", code, out, errw, b)
	}
	// Secure Boot off: the passphrase only, and it says so.
	c, d = diskConfig(t, tpmOnly, 0)
	code, out, _ = set(c, "my disk pass\n")
	b, _ = os.ReadFile(d + "/log")
	if code != 0 || strings.Count(string(b), "\n") != 1 || !strings.Contains(out, "Secure Boot is off") {
		t.Fatalf("secure boot off: %d %q %s", code, out, b)
	}
	// Refusals: a passphrase already there, not encrypted, a bad passphrase, a failed enroll.
	c, d = diskConfig(t, tpmAndPass, 1)
	if code, _, errw := set(c, "my disk pass\n"); code != 1 || !strings.Contains(errw, "luksChangeKey") {
		t.Errorf("with a passphrase: %d %q", code, errw)
	}
	c, d = diskConfig(t, tpmOnly, 1)
	for _, bad := range []string{"short\n", "naïve passphrase\n", ""} {
		if code, _, _ := set(c, bad); code != 1 {
			t.Errorf("%q passed", bad)
		}
	}
	if _, err := os.Stat(d + "/log"); err == nil {
		t.Error("cryptenroll ran for a refused passphrase")
	}
	write(t, d+"/fail", "")
	if code, _, errw := set(c, "my disk pass\n"); code != 1 || !strings.Contains(errw, "nothing changed") || !strings.Contains(errw, "No such device") {
		t.Errorf("failed enroll: %d %q", code, errw)
	}
	os.Remove(d + "/fail")
	var out2, errw2 strings.Builder
	if code := diskPassMain(c, []string{"status"}, strings.NewReader(""), &out2, &errw2); code != 0 || out2.String() != "needed\n" {
		t.Errorf("status: %d %q", code, out2.String())
	}
	if code := diskPassMain(c, []string{"nonsense"}, strings.NewReader(""), &out2, &errw2); code != 2 {
		t.Errorf("an unknown word: %d", code)
	}
}

// halosd's action: the passphrase on standard input, never logged, never from a laptop or the
// command line of halos do.
func TestDiskPassphraseAction(t *testing.T) {
	c := daemonConfig(t)
	write(t, c.Halos, "#!/bin/sh\necho \"halos $* user=$SUDO_USER\"\nread -r p\necho \"stdin ${#p}\"\n")
	var log []string
	dm := &daemon{c: c, acts: actions(), allowed: func(uint32) bool { return true },
		logf: func(f string, a ...any) { log = append(log, strings.Join(strs(a), " ")) }}
	ctx := context.Background()
	if r := dm.handle(ctx, peer{user: "ann"}, Request{Action: "disk-passphrase", Args: []string{"short"}}); r.OK || !strings.Contains(r.Error, "at least 8") {
		t.Fatalf("short: %+v", r)
	}
	r := dm.handle(ctx, peer{user: "ann"}, Request{Action: "disk-passphrase", Args: []string{"my disk pass"}})
	if !r.OK || r.Output != "halos disk-passphrase set user=ann\nstdin 12" {
		t.Fatalf("set: %+v", r)
	}
	if strings.Contains(strings.Join(log, "\n"), "disk pass") {
		t.Errorf("logged: %q", log)
	}
	if r := dm.handle(ctx, peer{remote: true, role: "admin"}, Request{Action: "disk-passphrase", Args: []string{"my disk pass"}}); r.OK {
		t.Error("from a laptop")
	}
	var out, errw strings.Builder
	if code := runRequest([]string{"disk-passphrase", "my disk pass"}, strings.NewReader("y\n"), &out, &errw, "this machine",
		func(context.Context, Request) (Response, error) { return Response{OK: true}, nil }); code != 2 {
		t.Errorf("halos do took a passphrase: %d", code)
	}
}

// Setup shows the disk step only when the disk needs its passphrase, and counts it.
func TestSetupDiskStep(t *testing.T) {
	m := newModel(context.Background(), fakeConfig(t))
	m.kiosk = true
	m.setupBegin(setupMsg{need: true, disk: true, encrypted: true, host: "halos", zone: "UTC"})
	if out := ansi.Strip(m.render()); !strings.Contains(out, "Setup 1 of 6: Admin account") {
		t.Fatalf("first screen:\n%s", out)
	}
	m.signedIn, m.signedAt, m.lastKey = "ann", m.now(), m.now()
	m.setupStep(stepDisk)
	if out := ansi.Strip(m.render()); !strings.Contains(out, "Setup 2 of 6: Disk recovery passphrase") || !strings.Contains(out, "TPM unlocks it") {
		t.Fatalf("disk step:\n%s", out)
	}
	// The passphrase can't be skipped; the boot menu password can (recommended, owner's choice).
	if m.key("esc"); m.setup.step != stepDisk || !strings.Contains(m.setup.err, "can't be skipped") {
		t.Fatalf("disk step skipped: %d %q", m.setup.step, m.setup.err)
	}
	for _, r := range "my disk pass" {
		if r == ' ' {
			m.key("space")
		} else {
			m.key(string(r))
		}
	}
	m.key("enter")
	for _, r := range "my disk pasz" {
		if r != ' ' {
			m.key(string(r))
		} else {
			m.key("space")
		}
	}
	if m.key("enter"); !strings.Contains(m.setup.err, "differ") {
		t.Fatalf("different: %q", m.setup.err)
	}
	m.setupApplied(applyMsg{name: "setup", req: Request{Action: "disk-passphrase", Args: []string{"x"}},
		r: Response{OK: true, Output: "The recovery passphrase is set.\nSecure Boot is off, so ..."}})
	if out := ansi.Strip(m.render()); m.setup.step != stepBoot || !strings.Contains(out, "Setup 3 of 6: Boot menu password") || strings.Contains(out, "my disk") {
		t.Fatalf("after the disk step: %d\n%s", m.setup.step, out)
	}
	if out := ansi.Strip(m.render()); !strings.Contains(out, "Recommended") || !strings.Contains(out, "Esc skips") {
		t.Fatalf("boot step not offered as recommended:\n%s", out)
	}
	if m.key("esc"); m.setup.step != stepHost {
		t.Fatalf("boot step not skippable: %d %q", m.setup.step, m.setup.err)
	}
	if d := strings.Join(m.setup.done, "\n"); !strings.Contains(d, "Disk recovery passphrase: set (Secure Boot is off") || !strings.Contains(d, "Boot menu password: skipped") {
		t.Errorf("summary: %q", m.setup.done)
	}
	// Encrypted with a passphrase already (no TPM): no disk step, the boot step is 2 of 5.
	m.setupBegin(setupMsg{need: true, host: "halos", encrypted: true})
	m.setupStep(stepDisk)
	if out := ansi.Strip(m.render()); m.setup.step != stepBoot || !strings.Contains(out, "Setup 2 of 5: Boot menu password") {
		t.Fatalf("no disk step: %d\n%s", m.setup.step, out)
	}
	// A plain disk: no boot menu password step at all, and the count is four.
	m.setupBegin(setupMsg{need: true, host: "halos"})
	m.setupStep(stepDisk)
	if out := ansi.Strip(m.render()); m.setup.step != stepHost || !strings.Contains(out, "Setup 2 of 4: Host name") {
		t.Fatalf("plain disk: %d\n%s", m.setup.step, out)
	}
}
