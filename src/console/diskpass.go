package main

// halos disk-passphrase [status|set]: the recovery passphrase of a disk that only the TPM unlocks.
// The one-question installer (owner's choice, December 2026) encrypts the disk with a random key,
// gives the TPM a key of its own bound to no PCR (installer/guided/save-tpm) and wipes the random
// one, so the disk has no passphrase anybody knows. First-boot setup on the display (or this
// command) then adds the owner's recovery passphrase, for the day the TPM can't unlock (a BIOS
// update, a new motherboard), and binds the TPM's key to PCR 7, the Secure Boot state, so the disk
// unlocks only while this machine boots what Secure Boot lets through.
//
// status prints one word: needed (encrypted, no passphrase, a TPM key), set (a passphrase is
// there), none (not encrypted) or unknown (the header couldn't be read). set reads the passphrase
// twice on a terminal, or one line on standard input (halosd's action).

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const diskPassUsage = `Usage: sudo halos disk-passphrase [status|set]
  status   whether the disk needs a recovery passphrase (needed, set, none)
  set      add the recovery passphrase to a disk only the TPM unlocks, then bind the TPM to
           Secure Boot (PCR 7). Asks twice on a terminal; else reads one line on standard input.
`

// The disk passphrase is typed at boot, before any keyboard layout but US English is loaded:
// printable ASCII, spaces allowed, 8 to 256 characters.
var diskPassRe = regexp.MustCompile(`^[ -~]{8,256}$`)

func validDiskPassphrase(p string) error {
	if len(p) < 8 {
		return errors.New("use at least 8 characters")
	}
	if !diskPassRe.MatchString(p) {
		return errors.New("use letters, digits, spaces and US keyboard symbols only (the disk asks for it before any other keyboard layout loads), 256 characters at most")
	}
	return nil
}

// cryptDevice: the first volume crypttab names by UUID, as halogen-enroll-tpm takes it.
func cryptDevice(c Config) string {
	b, _ := readSmall(filepath.Join(c.Etc, "crypttab"), 64<<10)
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) < 2 || strings.HasPrefix(f[0], "#") {
			continue
		}
		if u, ok := strings.CutPrefix(f[1], "UUID="); ok && uuidLikeRe.MatchString(u) {
			return filepath.Join(c.Dev, "disk/by-uuid", u)
		}
		return ""
	}
	return ""
}

var uuidLikeRe = regexp.MustCompile(`^[0-9a-fA-F-]{8,64}$`)

// diskPassState reads the LUKS header: passphrase slots are key slots no token names.
func diskPassState(ctx context.Context, c Config) string {
	dev := cryptDevice(c)
	if dev == "" {
		return "none"
	}
	if c.Cryptsetup == "" {
		return "unknown"
	}
	tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := command(tctx, c.Cryptsetup, "luksDump", "--dump-json-metadata", dev).Output()
	if err != nil {
		return "unknown"
	}
	var h struct {
		Keyslots map[string]json.RawMessage `json:"keyslots"`
		Tokens   map[string]struct {
			Type     string   `json:"type"`
			Keyslots []string `json:"keyslots"`
		} `json:"tokens"`
	}
	if json.Unmarshal(out, &h) != nil || len(h.Keyslots) == 0 {
		return "unknown"
	}
	byToken, tpm := map[string]bool{}, false
	for _, t := range h.Tokens {
		for _, k := range t.Keyslots {
			byToken[k] = true
		}
		tpm = tpm || t.Type == "systemd-tpm2"
	}
	for k := range h.Keyslots {
		if !byToken[k] {
			return "set"
		}
	}
	if tpm {
		return "needed"
	}
	return "unknown"
}

// secureBootOn reads the SecureBoot EFI variable (4 bytes of attributes, then the value).
func secureBootOn(c Config) bool {
	b, err := readSmall(filepath.Join(c.Sys, "firmware/efi/efivars/SecureBoot-8be4df61-93ca-11d2-aa0d-00e098032b8c"), 64)
	return err == nil && len(b) >= 5 && b[4] == 1
}

func diskPassMain(c Config, args []string, in io.Reader, out, errOut io.Writer) int {
	op := "status"
	if len(args) == 1 {
		op = args[0]
	}
	if len(args) > 1 || op != "status" && op != "set" && op != "-h" && op != "--help" && op != "help" {
		fmt.Fprint(errOut, diskPassUsage)
		return 2
	}
	if op == "-h" || op == "--help" || op == "help" {
		fmt.Fprint(out, diskPassUsage)
		return 0
	}
	if os.Geteuid() != 0 && c.Cryptenroll == "/usr/bin/systemd-cryptenroll" {
		fmt.Fprintln(errOut, "halos: run it with sudo: sudo halos disk-passphrase "+op)
		return 1
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintln(errOut, "halos disk-passphrase: "+fmt.Sprintf(format, a...))
		return 1
	}
	ctx := context.Background()
	st := diskPassState(ctx, c)
	if op == "status" {
		fmt.Fprintln(out, st)
		return 0
	}
	switch st {
	case "none":
		return fail("this disk isn't encrypted, so it has no passphrase")
	case "set":
		return fail("the disk has a passphrase already; change it at the machine with: sudo cryptsetup luksChangeKey %s", cryptDevice(c))
	case "unknown":
		return fail("couldn't read the disk's encryption header, so nothing changed")
	}
	p, err := askDiskPassphrase(in, out)
	if err != nil {
		return fail("%v", err)
	}
	if admin := os.Getenv("SUDO_USER"); admin != "" {
		if what := sameAsOther(ctx, Config{Auth: c.Auth}, p, admin); what != "" {
			return fail("that is also %s: use a passphrase of its own", what)
		}
	}
	dev := cryptDevice(c)
	run := func(env []string, a ...string) error {
		tctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		cmd := command(tctx, c.Cryptenroll, a...)
		cmd.Env = append([]string{"PATH=/usr/sbin:/usr/bin", "LANG=C.UTF-8"}, env...)
		o, err := cmd.CombinedOutput()
		if err != nil {
			if m := strings.TrimSpace(cut(clean(string(o)), 300)); m != "" {
				return errors.New(m)
			}
		}
		return err
	}
	// The TPM unlocks the header for the change; the new passphrase comes from the environment,
	// never the command line.
	if err := run([]string{"NEWPASSWORD=" + p}, "--unlock-tpm2-device=auto", "--password", dev); err != nil {
		return fail("the passphrase couldn't be added (%v), so nothing changed", err)
	}
	fmt.Fprintln(out, "The recovery passphrase is set: the disk asks for it at boot whenever the TPM can't unlock it. Keep it somewhere safe.")
	if !secureBootOn(c) {
		fmt.Fprintln(out, "Secure Boot is off, so the TPM's key stays bound to this TPM only (the disk is safe taken out of the machine, not with it). Turn Secure Boot on in the firmware settings, then run: sudo halogen-enroll-tpm")
		return 0
	}
	// Bind the TPM's key to the Secure Boot state, unlocking with the new passphrase. The new key is
	// enrolled first, then the old TPM key wiped, so a failure leaves the old one.
	if err := run([]string{"PASSWORD=" + p}, "--wipe-slot=tpm2", "--tpm2-device=auto", "--tpm2-pcrs=7", dev); err != nil {
		fmt.Fprintf(out, "The TPM's key couldn't be bound to Secure Boot (%v): it stays bound to this TPM only. Try again later with: sudo halogen-enroll-tpm\n", err)
		return 0
	}
	fmt.Fprintln(out, "The TPM now unlocks the disk only while Secure Boot is on with this firmware's keys. After a BIOS or Secure Boot change it asks for the passphrase; then run sudo halogen-enroll-tpm.")
	return 0
}

// askDiskPassphrase reads the passphrase twice with no echo on a terminal, else one line.
func askDiskPassphrase(in io.Reader, out io.Writer) (string, error) {
	if f, ok := in.(*os.File); ok {
		if t, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS); err == nil {
			read := func(prompt string) (string, error) {
				fmt.Fprint(out, prompt)
				quiet := *t
				quiet.Lflag &^= unix.ECHO
				quiet.Lflag |= unix.ICANON
				if err := unix.IoctlSetTermios(int(f.Fd()), unix.TCSETS, &quiet); err != nil {
					return "", err
				}
				defer func() { unix.IoctlSetTermios(int(f.Fd()), unix.TCSETS, t); fmt.Fprintln(out) }()
				l, err := bufio.NewReaderSize(f, 512).ReadString('\n')
				return strings.TrimRight(l, "\r\n"), err
			}
			fmt.Fprintln(out, "The disk's recovery passphrase: at least 8 letters, digits, spaces and US keyboard symbols.")
			for {
				p, err := read("Recovery passphrase: ")
				if err != nil {
					return "", err
				}
				if err := validDiskPassphrase(p); err != nil {
					fmt.Fprintln(out, err)
					continue
				}
				q, err := read("The same again: ")
				if err != nil {
					return "", err
				}
				if p != q {
					fmt.Fprintln(out, "They differ. Again:")
					continue
				}
				return p, nil
			}
		}
	}
	l, err := bufio.NewReaderSize(io.LimitReader(in, 512), 512).ReadString('\n')
	if err != nil && l == "" {
		return "", errors.New("no passphrase on standard input")
	}
	p := strings.TrimRight(l, "\r\n")
	return p, validDiskPassphrase(p)
}
