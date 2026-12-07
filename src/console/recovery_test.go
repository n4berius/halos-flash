package main

import (
	"bytes"
	"context"
	"crypto/pbkdf2"
	"crypto/sha512"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGrubHash(t *testing.T) {
	// PBKDF2-HMAC-SHA512's published vector: what GRUB's password_pbkdf2 computes.
	k, _ := pbkdf2.Key(sha512.New, "password", []byte("salt"), 1, 64)
	if hex.EncodeToString(k) != "867f70cf1ade02cff3752599a3a53dc4af34c7a669815ae5d513554e1c8cf252c02d470a285a0501bad999bfe943c08f050235d7d68b1da55e63f73b60a57fce" {
		t.Fatal("pbkdf2 vector")
	}
	h, err := grubHash("correct horse", 1000)
	if err != nil || !grubHashRe.MatchString(h) || !strings.HasPrefix(h, "grub.pbkdf2.sha512.1000.") {
		t.Fatalf("%q %v", h, err)
	}
	for _, p := range []string{"short", "has space in", "émoji-ish-pass", strings.Repeat("a", 65)} {
		if validBootPassword(p) == nil {
			t.Errorf("%q passed", p)
		}
	}
	if validBootPassword("Tr0ub4dor&3!") != nil {
		t.Error("a good one refused")
	}
}

func TestEnvblk(t *testing.T) {
	b, _ := envblk([]string{"saved_entry=x"})
	if len(b) != 1024 || !bytes.HasPrefix(b, []byte(envblkHeader+"saved_entry=x\n#")) {
		t.Fatalf("%q", b[:40])
	}
	lines, err := parseEnvblk(b)
	if err != nil || len(lines) != 1 {
		t.Fatal(lines, err)
	}
	lines = envSet(lines, recoveryVar, recoveryArgs)
	lines = envSet(lines, recoveryVar, recoveryArgs)
	if len(lines) != 2 || lines[1] != recoveryVar+"="+recoveryArgs {
		t.Fatal(lines)
	}
	if l := envSet(lines, recoveryVar, ""); len(l) != 1 {
		t.Fatal(l)
	}
	if _, err := parseEnvblk(b[:1000]); err == nil {
		t.Error("a short block passed")
	}
	if _, err := envblk([]string{strings.Repeat("x=", 600)}); err == nil {
		t.Error("an overfull block passed")
	}
}

func recoveryConfig(t *testing.T) Config {
	d := t.TempDir()
	c := Config{Boot: filepath.Join(d, "boot"), Etc: filepath.Join(d, "etc"), Proc: filepath.Join(d, "proc"),
		VarLib: filepath.Join(d, "varlib"), Systemctl: "/usr/bin/true", GrubCfg: filepath.Join(d, "custom.cfg")}
	os.WriteFile(c.GrubCfg, []byte(repoFile(t, "../../files/usr/share/halos/grub/custom.cfg")), 0o644)
	for _, p := range []string{"boot/grub2", "boot/loader/entries", "etc/halos", "proc"} {
		os.MkdirAll(filepath.Join(d, p), 0o755)
	}
	os.WriteFile(filepath.Join(c.Proc, "cmdline"), []byte("BOOT_IMAGE=x root=UUID=1 rw\n"), 0o644)
	return c
}

func TestRecoveryBoot(t *testing.T) {
	c := recoveryConfig(t)
	dir := c.grubDir()
	if r := recoveryState(c); r.Password || r.Entry || r.String() != "off" {
		t.Fatal(r)
	}
	if err := bootChange(c, "password", []byte("not a hash\n")); err == nil {
		t.Fatal("a non-hash passed")
	}
	// Someone else's custom.cfg is never replaced.
	os.WriteFile(filepath.Join(dir, "custom.cfg"), []byte("menuentry mine {}\n"), 0o644)
	h, _ := grubHash("Tr0ub4dor&3", 1000)
	if err := bootChange(c, "password", []byte(h+"\n")); err == nil || !strings.Contains(err.Error(), "someone else's") {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(dir, "custom.cfg"))
	if err := bootChange(c, "password", []byte(h+"\n")); err != nil {
		t.Fatal(err)
	}
	u, _ := os.ReadFile(filepath.Join(dir, "user.cfg"))
	if string(u) != "GRUB2_PASSWORD="+h+"\n" {
		t.Fatalf("%q", u)
	}
	if st, _ := os.Stat(filepath.Join(dir, "user.cfg")); st.Mode().Perm() != 0o600 {
		t.Error(st.Mode())
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "grubenv")); len(b) != 1024 {
		t.Error("no grubenv made")
	}
	r := recoveryState(c)
	if !r.Password || !r.Entry || r.ready() || !strings.Contains(r.String(), "no boot entry carries it") {
		t.Fatal(r, r.String())
	}
	os.WriteFile(filepath.Join(c.Boot, "loader/entries/ostree-1.conf"), []byte("title halOS\noptions root=UUID=1 rw $halos_recovery ostree=/ostree/boot.1/x\n"), 0o644)
	os.WriteFile(filepath.Join(c.Boot, "loader/entries/ostree-2.conf"), []byte("title old\noptions root=UUID=1 rw ostree=/ostree/boot.1/y\n"), 0o644)
	if r := recoveryState(c); !r.ready() || r.Carry != 1 || r.Entries != 2 || !strings.Contains(r.String(), "1 of 2") {
		t.Fatal(r, r.String())
	}

	// next-boot and clear only touch halos_recovery in grubenv.
	blk, _ := envblk([]string{"saved_entry=keep"})
	os.WriteFile(filepath.Join(dir, "grubenv"), blk, 0o644)
	if err := bootChange(c, "next", nil); err != nil {
		t.Fatal(err)
	}
	if r := recoveryState(c); !r.Next {
		t.Fatal(r)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "grubenv"))
	if l, _ := parseEnvblk(b); len(l) != 2 || l[0] != "saved_entry=keep" {
		t.Fatal(l)
	}
	if err := bootChange(c, "clear", nil); err != nil {
		t.Fatal(err)
	}
	if r := recoveryState(c); r.Next {
		t.Fatal("still next")
	}
	os.WriteFile(filepath.Join(c.Proc, "cmdline"), []byte("root=UUID=1 halos.recovery systemd.setenv=SYSTEMD_SULOGIN_FORCE=1\n"), 0o644)
	if r := recoveryState(c); !r.Now || r.String() != "this is a recovery boot" {
		t.Fatal(r)
	}

	// Lockdown needs the recovery boot; recovery off is refused while lockdown is on.
	ctx := context.Background()
	if _, err := lockdownOnOff(ctx, c, []string{"on"}); err != nil {
		t.Fatal(err)
	}
	if !lockdownOn(c) {
		t.Fatal("no flag")
	}
	var out, errOut bytes.Buffer
	if recoveryMain(c, []string{"off"}, nil, &out, &errOut) != 1 || !strings.Contains(errOut.String(), "lockdown is on") {
		t.Fatal(errOut.String())
	}
	if msg, err := lockdownOnOff(ctx, c, []string{"off"}); err != nil || lockdownOn(c) || !strings.Contains(msg, "Lockdown is off") {
		t.Fatal(msg, err)
	}
	errOut.Reset()
	if recoveryMain(c, []string{"off"}, nil, &out, &errOut) != 0 {
		t.Fatal(errOut.String())
	}
	for _, f := range []string{"user.cfg", "custom.cfg"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			t.Error(f, "left")
		}
	}
	if _, err := lockdownOnOff(ctx, c, []string{"on"}); err == nil || !strings.Contains(err.Error(), "needs the recovery boot") {
		t.Fatal(err)
	}
	if lockdownOn(c) {
		t.Fatal("flag written without the recovery boot")
	}
}

func TestBootPasswordFromStdin(t *testing.T) {
	c := recoveryConfig(t)
	var out, errOut bytes.Buffer
	if recoveryMain(c, []string{"password"}, strings.NewReader("too short\n"), &out, &errOut) != 1 {
		t.Fatal("a short password passed")
	}
	if recoveryMain(c, []string{"password"}, strings.NewReader("Tr0ub4dor&3\n"), &out, &errOut) != 0 {
		t.Fatal(errOut.String())
	}
	if !recoveryState(c).Password {
		t.Fatal("no password")
	}
	// The template is what GRUB reads: halOS's line first, the entry only with a password.
	tmpl, _ := os.ReadFile(c.GrubCfg)
	for _, want := range []string{recoveryMarker, `if [ -n "${superusers}" ]`, "save_env " + recoveryVar, `set ` + recoveryVar + `="` + recoveryArgs + `"`} {
		if !strings.Contains(string(tmpl), want) {
			t.Errorf("custom.cfg lacks %q", want)
		}
	}
	if strings.Contains(string(tmpl), "--unrestricted") {
		t.Error("the recovery entry must ask for the password")
	}
}

// The boot menu password must not be the disk's passphrase or the admin's own password.
func TestSameAsOther(t *testing.T) {
	c := recoveryConfig(t)
	d := t.TempDir()
	c.Dev = filepath.Join(d, "dev")
	c.Cryptsetup = filepath.Join(d, "cryptsetup")
	write(t, c.Cryptsetup, "#!/bin/sh\n[ \"$*\" = \"open --test-passphrase --disable-external-tokens --token-type=halos-none --key-file=- "+c.Dev+"/disk/by-uuid/u1\" ] || exit 9\n[ \"$(cat)\" = disk-pass1 ]\n")
	c.Auth = filepath.Join(d, "auth")
	write(t, c.Auth, "#!/bin/sh\n[ \"$(tr '\\0' ' ')\" = 'admin admin-pass1 ' ]\n")
	os.Chmod(c.Cryptsetup, 0o755)
	os.Chmod(c.Auth, 0o755)
	os.MkdirAll(c.Etc, 0o755)
	write(t, c.Etc+"/crypttab", "# comment\nluks-x UUID=u1 none discard\n")
	ctx := context.Background()
	for pw, want := range map[string]string{"disk-pass1": "the disk's passphrase", "admin-pass1": "admin's password", "Tr0ub4dor&3": ""} {
		if got := sameAsOther(ctx, c, pw, "admin"); got != want {
			t.Errorf("%s: %q", pw, got)
		}
	}
	if sameAsOther(ctx, c, "admin-pass1", "") != "" {
		t.Error("no admin named, yet checked")
	}
	t.Setenv("SUDO_USER", "admin")
	var out, errOut bytes.Buffer
	if recoveryMain(c, []string{"password"}, strings.NewReader("admin-pass1\n"), &out, &errOut) != 1 ||
		!strings.Contains(errOut.String(), "of its own") || recoveryState(c).Password {
		t.Errorf("the admin's password was taken: %q", errOut.String())
	}
}

func TestKmsconIdle(t *testing.T) {
	proc := t.TempDir()
	c := Config{Proc: proc}
	mk := func(pid, comm, kids string) {
		d := filepath.Join(proc, pid, "task", pid)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(proc, pid, "comm"), []byte(comm+"\n"), 0o644)
		os.WriteFile(filepath.Join(d, "children"), []byte(kids), 0o644)
	}
	mk("10", "kmscon", "11 ")
	mk("11", "login", "")
	if !kmsconIdle(c, "10") {
		t.Fatal("a prompt alone should be idle")
	}
	mk("11", "login", "12 ")
	mk("12", "bash", "")
	if kmsconIdle(c, "10") {
		t.Fatal("a logged-in session must not count as idle")
	}
	mk("20", "kmscon", "21 ")
	mk("21", "bash", "")
	if kmsconIdle(c, "20") || kmsconIdle(c, "99") {
		t.Fatal("anything else, or an unreadable process, is not idle")
	}
}
