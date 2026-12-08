package main

// ssh-unlock, tang-unlock, ssh-passwords and setup, ported from halosctl (group 3 of the Go
// rewrite; oscmd.go has the frame). halosctl hands these to halos until it goes.
//
// The helpers do the work, as before: /usr/libexec/halogen/ssh-unlock keeps the unlock keys on
// the EFI partition (#13), /usr/libexec/halogen/tang-unlock the clevis bindings in the LUKS header
// (#44). This decides what to ask them for, asks the person, and records each change.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

// unlockEnv is where these commands look; test hooks as in osHooks.
type unlockEnv struct {
	sshUnlock, tang, dev, keysOnly, state, configs, https, ctl string
}

// keySource is one --github/--gitlab/--codeberg <user> or --key '<public key>'.
type keySource struct{ site, value string }

// --- running helpers ----------------------------------------------------------------------------

// pass runs a command on this terminal and gives its exit status.
func (r *osRun) pass(name string, args ...string) int {
	return exitCode(r.run(name, args...))
}

func exitCode(err error) int {
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ee) && ee.ExitCode() > 0:
		return ee.ExitCode()
	}
	return 1
}

// output runs a command with stdin (nil: none), its error output on ours (or thrown away), and
// gives its output as $(...) does: without the line ends at its end.
func (r *osRun) output(stdin *string, quietErr bool, env []string, name string, args ...string) (string, int) {
	cmd := exec.Command(name, args...)
	if stdin != nil {
		cmd.Stdin = strings.NewReader(*stdin)
	}
	if !quietErr {
		cmd.Stderr = r.err
	}
	if env != nil {
		cmd.Env = append(os.Environ(), env...)
	}
	var out strings.Builder
	cmd.Stdout = &out
	err := r.wait(cmd)
	return strings.TrimRight(out.String(), "\n"), exitCode(err)
}

// indent prints a command's output with three spaces before each line (cmd | sed 's/^/   /').
func (r *osRun) indent(stdin *string, name string, args ...string) int {
	out, code := r.output(stdin, false, nil, name, args...)
	if out != "" {
		for _, l := range strings.Split(out, "\n") {
			r.say("   %s", l)
		}
	}
	return code
}

// must ends the command with a step's failure, as bash's set -e did.
func must(code int) {
	if code != 0 {
		panic(osExit{code})
	}
}

func line(s string) *string { s += "\n"; return &s }

// --- asking -------------------------------------------------------------------------------------

// prompt reads one answer, the prompt on the error output when the input is a terminal (read -rp).
func (r *osRun) prompt(p string) (string, bool) {
	if r.terminal() {
		fmt.Fprint(r.err, p)
	}
	a, ok := r.readLine()
	return strings.TrimSpace(a), ok
}

// ask takes y or n in any case; Enter takes the default; anything else asks again. False at the
// end of input.
func (r *osRun) ask(q, def string) bool {
	for {
		a, ok := r.prompt(q + " ")
		if !ok {
			return false
		}
		switch strings.ToLower(a) {
		case "y", "yes":
			return true
		case "n", "no":
			return false
		case "":
			return def == "y"
		}
		r.say("   Please answer y or n.")
	}
}

// --- shared checks ------------------------------------------------------------------------------

func (r *osRun) encrypted() bool {
	out, _ := exec.Command("lsblk", "-rno", "FSTYPE").Output()
	for _, l := range strings.Split(string(out), "\n") {
		if l == "crypto_LUKS" {
			return true
		}
	}
	return false
}

func (r *osRun) hasTPM() bool {
	for _, n := range []string{"tpmrm0", "tpm0"} {
		if _, err := os.Stat(filepath.Join(r.u.dev, n)); err == nil {
			return true
		}
	}
	return false
}

// --- unlock over SSH ----------------------------------------------------------------------------

// keysFromArgs checks the keys named on the command line.
func (r *osRun) keysFromArgs() string {
	var all []string
	for _, s := range r.src {
		if s.site == "key" {
			out, code := r.output(line(s.value), false, nil, r.u.sshUnlock, "check")
			if code != 0 {
				r.die("--key: not a public key this can use")
			}
			all = append(all, out)
		} else {
			out, code := r.output(nil, false, nil, r.u.sshUnlock, "fetch", s.site, s.value)
			if code != 0 {
				panic(osExit{1})
			}
			all = append(all, out)
		}
	}
	return strings.Join(all, "\n")
}

// pickKeys asks where the keys are until some are found and taken, or the person skips.
func (r *osRun) pickKeys() (string, bool) {
	for {
		r.say("   Where are your SSH public keys? 1) GitHub  2) GitLab  3) Codeberg  4) paste one key  5) skip")
		c, ok := r.prompt("   Choose 1-5: ")
		if !ok {
			return "", false
		}
		var site string
		switch c {
		case "1":
			site = "github"
		case "2":
			site = "gitlab"
		case "3":
			site = "codeberg"
		case "4":
			site = "key"
		case "5":
			return "", false
		default:
			continue
		}
		var picked string
		if site == "key" {
			k, ok := r.prompt("   Paste the public key (one line, such as ssh-ed25519 AAAA... you@computer): ")
			if !ok {
				return "", false
			}
			out, code := r.output(line(k), true, nil, r.u.sshUnlock, "check")
			if code != 0 {
				r.say("   That isn't a public key this can use. Try again, or pick another option.")
				continue
			}
			picked = out
		} else {
			user, ok := r.prompt("   User name on " + site + ": ")
			if !ok {
				return "", false
			}
			out, code := r.output(nil, false, nil, r.u.sshUnlock, "fetch", site, user)
			if code != 0 {
				r.say("   Try another site or user name, or paste a key.")
				continue
			}
			picked = out
		}
		r.say("   Keys found:")
		r.describeKeys(picked)
		if r.ask("   Let these keys unlock the disk? [Y/n]", "y") {
			return picked, true
		}
	}
}

func (r *osRun) describeKeys(keys string) int {
	cmd := exec.Command(r.u.sshUnlock, "describe")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(keys+"\n"), r.out, r.err
	return exitCode(r.wait(cmd))
}

// sshUnlockOn saves the keys; false (without stopping setup) when they can't be saved.
func (r *osRun) sshUnlockOn(keys string) bool {
	if _, code := r.output(line(keys), false, nil, r.u.sshUnlock, "install"); code != 0 {
		fmt.Fprintln(r.err, "   Couldn't save the keys; nothing changed.")
		return false
	}
	// The keys you just chose replace the record (install made a new host key if the old one had changed).
	rec := exec.Command(r.u.sshUnlock, "record")
	rec.Env = append(os.Environ(), "HALOS_RECORD_REPLACE=1")
	rec.Stdout, rec.Stderr = r.out, r.err
	if r.wait(rec) != nil {
		fmt.Fprintln(r.err, "   Couldn't keep their fingerprints on the encrypted disk; sudo halos ssh-unlock record tries again.")
	}
	r.record("ssh-unlock", "off", "on")
	r.indent(nil, r.u.sshUnlock, "status")
	r.sshUnlockHowto()
	return true
}

func (r *osRun) sshUnlockHowto() {
	r.say("   On the computer you unlock from, add the entry above to ~/.ssh/config and the known_hosts")
	r.say("   line to ~/.ssh/known_hosts, once. The early-boot server has a host key of its own, and")
	r.say("   this keeps it apart from the running system's. From the next boot, when the disk waits")
	r.say("   for its passphrase (the TPM couldn't unlock it, or isn't used): ssh <name>-unlock, as")
	r.say("   above, then type the passphrase. Wired network only, with DHCP.")
}

func (r *osRun) sshUnlockShort() string {
	out, _ := r.output(nil, false, nil, r.u.sshUnlock, "status", "--short")
	return out
}

func (r *osRun) sshUnlockCmd(words []string) {
	usage := "ssh-unlock on, off, record, or nothing for its state"
	if len(words) > 1 {
		r.die("%s", usage)
	}
	arg := ""
	if len(words) > 0 {
		arg = words[0]
	}
	if len(r.src) > 0 && arg != "on" {
		r.die("--github, --gitlab, --codeberg and --key go with ssh-unlock on")
	}
	switch arg {
	case "", "status":
		must(r.pass(r.u.sshUnlock, "status"))
	case "record":
		if r.sshUnlockShort() == "off" {
			r.die("unlocking over SSH isn't set up")
		}
		must(r.indent(nil, r.u.sshUnlock, "status"))
		r.confirm("Keep these keys' and host key's fingerprints on the encrypted disk, to notice if they change?")
		must(r.pass(r.u.sshUnlock, "record"))
		r.say("Recorded. The selftest and sudo halos ssh-unlock now warn if they change.")
	case "on":
		if !r.encrypted() {
			r.die("the disk isn't encrypted, so there is nothing to unlock")
		}
		var keys string
		if len(r.src) > 0 {
			keys = r.keysFromArgs()
		} else {
			if !r.terminal() {
				r.die("name the keys (--github <user>, --gitlab <user>, --codeberg <user>, --key '<public key>'), or run it in a terminal")
			}
			k, ok := r.pickKeys()
			if !ok {
				r.say("Nothing changed.")
				panic(osExit{1})
			}
			keys = k
		}
		r.say("These keys may unlock the disk over SSH, replacing any set before:")
		must(r.describeKeys(keys))
		r.confirm("Turn on unlocking over SSH with them?")
		if !r.sshUnlockOn(keys) {
			panic(osExit{1})
		}
	case "off":
		if r.sshUnlockShort() == "off" {
			r.say("Unlocking over SSH is already off.")
			return
		}
		r.confirm("Turn off unlocking over SSH?")
		must(r.pass(r.u.sshUnlock, "remove"))
		r.record("ssh-unlock", "on", "off")
		r.say("Off: from the next boot, no SSH server runs before the disk is unlocked.")
	default:
		r.die("%s", usage)
	}
}

// --- unlock from a tang server ------------------------------------------------------------------

// tangTrust pairs each server with its key's thumbprint: the --thp given for it (in the same
// order), else shown to the person to compare with tang-show-keys on the server.
func (r *osRun) tangTrust(urls, thps []string, mode string) ([]string, bool) {
	var pairs []string
	for i, url := range urls {
		given := ""
		if i < len(thps) {
			given = thps[i]
		}
		out, code := r.output(nil, false, nil, r.u.tang, "thumbprints", url)
		if code != 0 {
			return nil, false
		}
		tp := strings.Split(out, "\n")
		has := func(k string) bool {
			for _, t := range tp {
				if t == k {
					return true
				}
			}
			return false
		}
		if given != "" {
			if !has(given) {
				fmt.Fprintf(r.err, "halos: %s doesn't sign with the key %s; it signs with: %s. If its key was changed on purpose, set it up again with the new one: sudo halos tang-unlock on <server>... --tpm %s --thp <key>\n",
					url, given, strings.Join(tp, " "), or(mode, "and"))
				return nil, false
			}
			pairs = append(pairs, url, given)
			continue
		}
		if r.yes || !r.terminal() {
			fmt.Fprintln(r.err, "halos: give each server's key with --thp (sudo tang-show-keys <port> on the server prints it)")
			return nil, false
		}
		if len(tp) == 1 {
			r.say("   %s signs with the key:", url)
			r.say("     %s", tp[0])
			r.say("   On the tang server, sudo tang-show-keys <port> prints its key. Only trust a match.")
			if !r.ask("   Do they match? [y/N]", "n") {
				r.say("   Not trusted.")
				return nil, false
			}
			pairs = append(pairs, url, tp[0])
			continue
		}
		// Several signing keys: pin exactly the one the person reads from the server, never one
		// picked here (another on the network could have added its own to the list).
		r.say("   %s signs with more than one key:", url)
		for _, a := range tp {
			r.say("     %s", a)
		}
		g, _ := r.prompt("   Paste the key that sudo tang-show-keys <port> prints on the tang server: ")
		if g == "" || !has(g) {
			r.say("   That isn't one of the keys above. Not trusted.")
			return nil, false
		}
		pairs = append(pairs, url, g)
	}
	return pairs, true
}

func (r *osRun) tangExplain(mode string) {
	switch mode {
	case "and":
		r.say("   From the next boot the disk unlocks by itself only when this machine's TPM agrees (Secure Boot")
		r.say("   and the BIOS unchanged) and a tang server answers. The TPM-only unlock is removed. Away from")
		r.say("   your network, or after a BIOS or Secure Boot change, it asks for the passphrase (then:")
		r.say("   sudo halos tang-unlock renew).")
	case "off":
		r.say("   From the next boot the disk unlocks by itself whenever a tang server answers. The TPM-only")
		r.say("   unlock is removed. Away from your network it asks for the passphrase.")
	case "or":
		r.say("   From the next boot the disk unlocks with the TPM as before or, when the TPM can't, from a tang")
		r.say("   server. Taken away whole, the machine still unlocks with its TPM.")
	}
}

// firstFields is cut -d' ' -f1-2.
func firstFields(s string) string {
	f := strings.SplitN(s, " ", 3)
	if len(f) > 2 {
		f = f[:2]
	}
	return strings.Join(f, " ")
}

// tangOn binds to the servers with the mode; false without stopping setup (where a no skips
// the step instead of ending the command).
func (r *osRun) tangOn(mode string, urls, thps []string, setup bool) bool {
	before, _ := r.output(nil, true, nil, r.u.tang, "status", "--short")
	before = firstFields(before)
	pairs, ok := r.tangTrust(urls, thps, mode)
	if !ok {
		return false
	}
	r.tangExplain(mode)
	q := "Unlock from " + strings.Join(urls, " ") + " this way?"
	if setup {
		if !r.ask("   "+q+" [Y/n]", "y") {
			return false
		}
	} else {
		r.confirm(q)
	}
	if r.pass(r.u.tang, append([]string{"bind", mode}, pairs...)...) != 0 {
		return false
	}
	r.record("tang-unlock", or(before, "off"), "on "+mode)
	r.indent(nil, r.u.tang, "status")
	return true
}

func (r *osRun) tangDevice() string {
	out, code := r.output(nil, false, nil, r.u.tang, "device")
	must(code)
	return out
}

func (r *osRun) tangUnlockCmd(words []string) {
	usage := "tang-unlock on, renew, off, or nothing for its state"
	arg := ""
	if len(words) > 0 {
		arg = words[0]
	}
	switch arg {
	case "", "status":
		if len(words) > 1 {
			r.die("%s", usage)
		}
		must(r.pass(r.u.tang, "status"))
	case "on", "renew":
		if !r.encrypted() {
			r.die("the disk isn't encrypted, so there is nothing to unlock")
		}
		mode, thps := r.tpmMode, append([]string(nil), r.thps...)
		var urls []string
		if arg == "renew" {
			if len(words) != 1 {
				r.die("renew takes no servers: it binds again to those set up")
			}
			out, _ := r.output(nil, false, nil, r.u.tang, "status", "--short")
			cur := strings.Fields(out)
			if len(cur) > 0 && cur[0] == "unknown" {
				r.die("the disk has a clevis binding halOS can't read, so it can't renew it; see: sudo halos tang-unlock")
			}
			if len(cur) == 0 || cur[0] != "on" {
				r.die("unlocking from a tang server isn't set up: sudo halos tang-unlock on <server>")
			}
			if len(cur) > 1 {
				mode = cur[1]
			}
			if len(cur) > 2 {
				urls = cur[2:]
			}
			if len(thps) > len(urls) {
				r.die("more --thp than servers")
			}
			// The keys bound before, as recorded: renew trusts the same keys again without asking
			// (a server whose key changed is refused). A binding from before the record asks.
			if len(thps) == 0 {
				thps = make([]string, len(urls))
				bound, _ := r.output(nil, false, nil, r.u.tang, "bound")
				for _, l := range strings.Split(bound, "\n") {
					ru, rt, _ := strings.Cut(strings.TrimLeft(l, " \t"), " ")
					rt = strings.TrimSpace(rt)
					for i := range urls {
						if urls[i] == ru {
							thps[i] = rt
						}
					}
				}
				if len(thps) == 0 || thps[0] == "" {
					r.say("No recorded keys match the servers bound now (a binding from before the record, or one changed since): compare each key below with tang-show-keys on the server.")
				}
			}
		} else {
			urls = words[1:]
			if s, _ := r.output(nil, false, nil, r.u.tang, "status", "--short"); s == "unknown" {
				r.die("the disk has a clevis binding halOS can't read (made by hand?), which would stay beside the new one; see: sudo clevis luks list -d %s", r.tangDevice())
			}
			// The initramfs asks a tang server only for the machine's own disks (#165).
			tdev := r.tangDevice()
			tran, _ := exec.Command("lsblk", "-rsno", "TRAN", tdev).Output()
			for _, l := range strings.Split(string(tran), "\n") {
				if l == "usb" {
					r.die("the encrypted disk is on USB, and unlocking at boot looks only at the machine's own disks (so a USB stick can't start the network); nothing changed")
				}
			}
			if len(urls) == 0 {
				r.die("name the tang server, such as: sudo halos tang-unlock on http://192.168.1.5:7500")
			}
			if len(thps) > len(urls) {
				r.die("more --thp than servers")
			}
			if mode == "" {
				mode = "off"
				if r.hasTPM() {
					mode = "and"
				}
			}
		}
		switch mode {
		case "and", "or":
			if !r.hasTPM() {
				r.die("no TPM found, so --tpm %s can't work: use --tpm off (the server alone)", mode)
			}
		case "off":
		default:
			r.die("--tpm takes and, or or off")
		}
		// A refusal before the binding changes nothing; tang-unlock says itself what a later failure left.
		if !r.tangOn(mode, urls, thps, false) {
			r.die("see above; sudo halos tang-unlock shows what is set up now")
		}
	case "off":
		if len(words) != 1 {
			r.die("tang-unlock off takes nothing more")
		}
		before, code := r.output(nil, false, nil, r.u.tang, "status", "--short")
		must(code)
		if before == "off" {
			r.say("Unlocking from a tang server is already off.")
			return
		}
		if before == "unknown" {
			r.die("the disk has a clevis binding halOS can't read, so nothing was removed; see: sudo clevis luks list -d %s", r.tangDevice())
		}
		before = firstFields(before)
		r.confirm("Remove the tang bindings? The disk then asks for its passphrase at boot (or uses the TPM, if enrolled).")
		must(r.pass(r.u.tang, "remove"))
		r.record("tang-unlock", before, "off")
		if before == "on or" {
			r.say("Off. The TPM still unlocks the disk at boot.")
		} else {
			r.say("Off. To unlock with the TPM alone again: sudo halogen-enroll-tpm")
		}
	default:
		r.die("%s", usage)
	}
}

// --- SSH logins with keys only ------------------------------------------------------------------

// SSH logins with keys only (security audit, #94): a drop-in ahead of Fedora's own (sshd takes the
// first value it reads), checked with sshd -t before sshd reloads.
func (r *osRun) passwordsOff() bool { _, err := os.Stat(r.u.keysOnly); return err == nil }

var sshKeyRe = regexp.MustCompile(`(ssh-ed25519|sk-ssh-ed25519@openssh\.com|ecdsa-sha2-nistp[0-9]+|sk-ecdsa-sha2-nistp256@openssh\.com|ssh-rsa) [A-Za-z0-9+/]+={0,3}`)

// adminHasKey: the admin running this has a key to log in with, so turning passwords off can't
// lock them out.
func (r *osRun) adminHasKey() bool {
	user := os.Getenv("SUDO_USER")
	if user == "" || user == "root" {
		return false
	}
	pw, err := exec.Command("getent", "passwd", user).Output()
	if err != nil {
		return false
	}
	f := strings.Split(strings.TrimRight(string(pw), "\n"), ":")
	if len(f) < 6 || f[5] == "" {
		return false
	}
	home := f[5]
	// sshd ignores keys in a home or .ssh others can write to (StrictModes).
	for _, d := range []string{home, home + "/.ssh"} {
		fi, err := os.Lstat(d)
		if err != nil || !fi.IsDir() || fi.Mode().Perm()&0o022 != 0 {
			return false
		}
	}
	// Read as that user, never following anything as root; a key OpenSSH still accepts.
	ak, _ := exec.Command("runuser", "-u", user, "--", "cat", home+"/.ssh/authorized_keys").Output()
	for _, l := range strings.Split(string(ak), "\n") {
		key := sshKeyRe.FindString(l)
		if key == "" {
			continue
		}
		chk := exec.Command("ssh-keygen", "-l", "-f", "/dev/stdin")
		chk.Stdin = strings.NewReader(key + "\n")
		if chk.Run() == nil {
			return true
		}
	}
	return false
}

// setPasswords turns password logins on or off; false (without stopping setup) when sshd won't
// take it.
func (r *osRun) setPasswords(on bool) bool {
	if !on {
		text := "# halOS: SSH logins with keys only; sudo halos ssh-passwords on allows passwords again.\n" +
			"PasswordAuthentication no\nKbdInteractiveAuthentication no\n"
		if os.WriteFile(r.u.keysOnly+".new", []byte(text), 0o644) != nil || os.Rename(r.u.keysOnly+".new", r.u.keysOnly) != nil {
			return false
		}
		// The setting sshd will use: an earlier file could say yes, and the first value wins.
		eff, err := exec.Command("sshd", "-T").Output()
		if exec.Command("sshd", "-t").Run() != nil || err != nil || !hasLine(string(eff), "passwordauthentication no") {
			os.Remove(r.u.keysOnly)
			fmt.Fprintln(r.err, "sshd didn't take the change (another setting comes first?); nothing changed")
			return false
		}
	} else {
		os.Remove(r.u.keysOnly)
	}
	if r.systemctl("try-reload-or-restart", "sshd.service") != nil {
		fmt.Fprintln(r.err, "sshd couldn't reload; the change applies at its next start")
		return false
	}
	return true
}

func hasLine(text, want string) bool {
	for _, l := range strings.Split(text, "\n") {
		if l == want {
			return true
		}
	}
	return false
}

func (r *osRun) sshPasswordsCmd(words []string) {
	usage := "ssh-passwords on, off, or nothing for its state"
	if len(words) > 1 {
		r.die("%s", usage)
	}
	arg := ""
	if len(words) > 0 {
		arg = words[0]
	}
	switch arg {
	case "":
		if r.passwordsOff() {
			r.say("SSH logins: keys only. Passwords again: sudo halos ssh-passwords on")
		} else {
			r.say("SSH logins: keys or passwords. Keys only: sudo halos ssh-passwords off")
		}
	case "off":
		if r.passwordsOff() {
			r.say("Passwords are already off for SSH logins.")
			return
		}
		if !r.adminHasKey() {
			r.die("your account (%s) has no SSH key in ~/.ssh/authorized_keys, so turning passwords off could lock you out. Add your key first (ssh-copy-id from your computer)", or(clean(os.Getenv("SUDO_USER")), "root"))
		}
		r.say("SSH logins will need a key; passwords keep working at the machine's own screen.")
		r.confirm("Turn off passwords for SSH logins?")
		if !r.setPasswords(false) {
			panic(osExit{1})
		}
		r.record("ssh-passwords", "on", "off")
		r.say("Done: SSH logins now need a key.")
	case "on":
		if !r.passwordsOff() {
			r.say("Passwords are already allowed for SSH logins.")
			return
		}
		r.confirm("Allow passwords for SSH logins again?")
		if !r.setPasswords(true) {
			panic(osExit{1})
		}
		r.record("ssh-passwords", "off", "on")
		r.say("Done: SSH logins take passwords again.")
	default:
		r.die("%s", usage)
	}
}

// --- first-boot setup ---------------------------------------------------------------------------

func (r *osRun) asHalogen(args ...string) bool {
	return exec.Command("runuser", append([]string{"-u", "halogen", "--"}, args...)...).Run() == nil
}

// setupCmd: first-boot setup: how the disk unlocks, a Hugging Face token, settings, HTTPS. Each
// step can be skipped, and it can run again at any time. On a new install the first download
// waits for it (up to 30 minutes); finishing or --skip lets the download start.
func (r *osRun) setupCmd() {
	marker := r.u.state + "/setup-pending"
	pending := r.asHalogen("test", "-e", marker)
	releaseFetch := func() {
		if !pending {
			return
		}
		if !r.asHalogen("rm", "-f", marker) {
			must(1) // as bash's set -e
		}
		r.say("The first download (about 130 GB) starts now. The login screen shows its progress;")
		r.say("follow the details with: sudo halogenctl fetch-logs")
	}
	if r.skip {
		releaseFetch()
		if !pending {
			r.say("Setup isn't pending; nothing to skip.")
		}
		return
	}
	if !r.terminal() {
		r.die("setup asks questions, so run it in a terminal (or: sudo halos setup --skip)")
	}
	r.say("halOS setup. Each step can be skipped; run sudo halos setup again any time.")

	r.say("")
	r.say("1. How the disk unlocks at boot")
	// The guided installer keeps the choice made there (#13); it sets the defaults below.
	chosen, _ := r.output(nil, true, nil, r.u.sshUnlock, "choice")
	tpmYN, tpmDef, sshYN, sshDef := "[Y/n]", "y", "[Y/n]", "y"
	if chosen == "ssh" || chosen == "none" {
		tpmYN, tpmDef = "[y/N]", "n"
	}
	if chosen == "tpm" || chosen == "none" {
		sshYN, sshDef = "[y/N]", "n"
	}
	var crypt []string
	ls, _ := exec.Command("lsblk", "-rno", "PATH,FSTYPE").Output()
	for _, l := range strings.Split(string(ls), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[1] == "crypto_LUKS" {
			crypt = append(crypt, f[0])
		}
	}
	if len(crypt) == 0 {
		chosen = ""
	}
	switch chosen {
	case "both":
		r.say("   At install you chose: the TPM, and SSH when it can't.")
	case "tpm":
		r.say("   At install you chose: the TPM.")
	case "ssh":
		r.say("   At install you chose: SSH, not the TPM.")
	case "none":
		r.say("   At install you chose: the passphrase at the keyboard.")
	}
	ts, _ := r.output(nil, true, nil, r.u.tang, "status", "--short")
	tf := strings.Fields(ts)
	tmode := ""
	if len(tf) > 1 && tf[0] == "on" {
		tmode = tf[1]
	}
	secureBoot := func() bool { return r.pass(r.u.tang, "secure-boot") == 0 }
	switch {
	case len(crypt) == 0:
		r.say("   The disk isn't encrypted, so there is nothing to unlock.")
	case !secureBoot():
		r.say("   Secure Boot is off, so a TPM unlock would protect nothing (the TPM checks the Secure Boot state). Turn it on in the firmware settings, then: sudo halogen-enroll-tpm")
	case tmode == "and" || tmode == "off":
		// A TPM-only unlock would bypass the network the tang binding was made to need.
		r.say("   It unlocks from a tang server (sudo halos tang-unlock shows how), so no TPM-only unlock is added.")
	case !r.hasTPM():
		r.say("   No TPM found: you type the passphrase at each boot.")
	case tpmEnrolled(crypt[0]):
		r.say("   It unlocks with the TPM already. After a BIOS or Secure Boot change: sudo halogen-enroll-tpm")
	default:
		r.say("   With the TPM this machine unlocks its own disk: that protects a disk taken out of it, not the machine taken whole (INSTALL.md, section 8).")
		if r.ask("   Unlock with the TPM, so no passphrase is needed while Secure Boot and the BIOS stay the same? "+tpmYN, tpmDef) {
			if r.pass("halogen-enroll-tpm") != 0 {
				r.say("   That didn't work; the passphrase still unlocks the disk. Try again later: sudo halogen-enroll-tpm")
			}
		} else {
			r.say("   Kept: you type the passphrase at each boot.")
		}
	}
	if len(crypt) > 0 {
		r.say("   Unlocking from a tang server: a small key server on your own network (on a NAS or another")
		r.say("   machine) gives the disk its key at boot, so the disk unlocks by itself only while it can")
		r.say("   reach that server. A disk or a machine taken away asks for the passphrase.")
		tst, code := r.output(nil, true, nil, r.u.tang, "status", "--short")
		if code != 0 && tst == "" {
			tst = "off"
		}
		switch {
		case tst == "unknown":
			must(r.indent(nil, r.u.tang, "status"))
		case tst != "off":
			r.say("   It's set up already (sudo halos tang-unlock changes it):")
			must(r.indent(nil, r.u.tang, "status"))
		case r.ask("   Set up unlocking from a tang server? [y/N]", "n"):
			srv, _ := r.prompt("   The tang server's address (such as http://192.168.1.5:7500): ")
			// With Secure Boot off the TPM's part would vouch for nothing (and is refused): tang alone.
			sel := "off"
			if r.hasTPM() && secureBoot() {
				sel = "and"
			}
			if srv == "" || !r.tangOn(sel, []string{srv}, nil, true) {
				r.say("   Skipped. Later: sudo halos tang-unlock on <address>")
			}
		default:
			r.say("   Skipped. Later: sudo halos tang-unlock on <address>")
		}
		r.say("   Unlocking over SSH: when the TPM can't unlock the disk (after a BIOS update, say), or on a")
		r.say("   machine without one, you type the passphrase from another computer instead of at a keyboard.")
		sst, code := r.output(nil, true, nil, r.u.sshUnlock, "status", "--short")
		if code != 0 && sst == "" {
			sst = "off"
		}
		if sst != "off" {
			// Set up by the installer: keep the fingerprints now, from the first boot.
			rc := exitCode(exec.Command(r.u.sshUnlock, "verify").Run())
			if rc == 2 && r.wait(exec.Command(r.u.sshUnlock, "record")) == nil {
				r.say("   Recorded their fingerprints on the encrypted disk, to notice if they change.")
			} else if rc == 1 {
				r.say("   WARNING: they differ from the record on the encrypted disk; see sudo halos ssh-unlock")
			}
			r.say("   It's set up already (sudo halos ssh-unlock changes it):")
			must(r.indent(nil, r.u.sshUnlock, "status"))
			r.sshUnlockHowto()
		} else if picked, ok := "", false; r.ask("   Set up unlocking over SSH? "+sshYN, sshDef) && func() bool { picked, ok = r.pickKeys(); return ok }() {
			if !r.sshUnlockOn(picked) {
				r.say("   Try again later: sudo halos ssh-unlock on")
			}
		} else {
			r.say("   Skipped. Later: sudo halos ssh-unlock on")
		}
	}

	if !r.passwordsOff() && r.adminHasKey() {
		r.say("   Your account logs in over SSH with a key. Passwords could be turned off for SSH logins, so")
		r.say("   nobody can guess one (the machine's own screen still takes it).")
		if r.ask("   Allow only keys for SSH logins? [y/N]", "n") && r.setPasswords(false) {
			r.record("ssh-passwords", "on", "off")
			r.say("   Done.")
		} else {
			r.say("   Kept. Later: sudo halos ssh-passwords off")
		}
	}

	r.say("")
	r.say("2. Hugging Face token (optional: higher download limits, and access to gated repositories)")
	r.say("   It stays on this machine, in /srv/configs, and is never printed.")
	token := r.u.configs + "/hf-token"
	if r.asHalogen("test", "-s", token) {
		r.say("   A token is saved. Change it with: sudo halogenctl hf-token")
	} else if r.ask("   Add one now? Create it at huggingface.co/settings/tokens (read access is enough). [y/N]", "n") {
		hf := exec.Command("halogenctl", "hf-token")
		hf.Stdin, hf.Stderr = r.inFile, r.err
		r.wait(hf)
		if r.asHalogen("test", "-s", token) {
			r.say("   Saved.")
		}
	} else {
		r.say("   Skipped. Add one later with: sudo halogenctl hf-token")
	}

	r.say("")
	r.say("3. Models and settings")
	r.say("   One screen for the Flash checkpoint, the NPU models and Halogen's settings, each with its")
	r.say("   default shown. Halogen's defaults suit most people. Later: sudo halogenctl settings")
	// Enter opens it on a new install (setup pending), as the first run is where it helps most.
	setYN, setDef := "[y/N]", "n"
	if pending {
		setYN, setDef = "[Y/n]", "y"
	}
	if r.ask("   Open it now? "+setYN, setDef) {
		// It saves without restarting: this command asks once, at its end (or starts the download).
		if r.pass("halogenctl", "settings", "--no-restart") != 0 {
			r.say("   Something there didn't work (above). Later: sudo halogenctl settings, or --editor for the file")
		}
	} else {
		r.say("   Kept the defaults.")
	}

	r.say("")
	r.say("4. HTTPS for the API")
	// A new install is offered halOS's own authority (#102) with Enter for yes, until this step has
	// been answered once; an upgrade stays on plain HTTP until its owner says yes here or runs sudo
	// halosctl https. "New" is root's own marker, which prepare leaves beside the first-boot one
	// (halogen's setup-pending goes after 30 minutes or with --skip, and halogen could make or
	// remove it). Done by halosctl's https self-signed (it restarts only the front door and puts
	// the old setting back if Caddy doesn't come up).
	newinst := filepath.Dir(r.history) + "/new-install"
	httpsDef, httpsYN := "n", "[y/N]"
	if fi, err := os.Lstat(newinst); err == nil && fi.Mode().IsRegular() && ownedByMe(fi) {
		httpsDef, httpsYN = "y", "[Y/n]"
	}
	mode := func() string {
		m, code := r.output(nil, true, nil, r.u.https, "mode")
		if code != 0 {
			return strings.TrimSpace(m + "\nunknown")
		}
		return m
	}
	switch hmode := mode(); hmode {
	case "off":
		r.say("   Apps and browsers reach Halogen over plain HTTP now, so anyone on the network path can read")
		r.say("   the prompts, the replies and the API key. With HTTPS, apps that use https:// keep them")
		r.say("   private; each app trusts halOS's own authority once (sudo halosctl https ca prints it).")
		if r.ask("   Turn on HTTPS now? "+httpsYN, httpsDef) {
			sw := exec.Command(r.u.ctl, "https", "self-signed", "--yes")
			sw.Stdin, sw.Stderr = r.inFile, r.err
			sw.Stdout = &indenter{w: r.out}
			err := r.wait(sw)
			sw.Stdout.(*indenter).flush()
			if err == nil {
				r.say("   Done.")
			} else {
				switch mode() {
				case "off":
					r.say("   That didn't work, so it's still plain HTTP. Try again later: sudo halosctl https self-signed")
				case "self-signed":
					r.say("   HTTPS is on, but something after the switch failed (above). Check: sudo halosctl https")
				default:
					r.say("   That didn't work (above). Check: sudo halosctl https")
				}
			}
		} else {
			r.say("   Kept plain HTTP. Later: sudo halosctl https self-signed")
		}
	case "self-signed", "custom", "letsencrypt":
		r.say("   HTTPS is on already (%s). Details: sudo halosctl https", hmode)
	case "invalid":
		r.say("   The file /etc/halos/https.env holds an unknown setting, so the front door doesn't start.")
		r.say("   Fix it with: sudo halosctl https off, or sudo halosctl https self-signed")
	default:
		r.say("   The HTTPS setting couldn't be read. See: sudo halosctl https")
	}
	// Answered (or not needed): later runs default to no, like an upgrade.
	os.Remove(newinst)

	r.say("")
	if pending {
		releaseFetch()
	} else if r.ask("Restart Halogen now, so the changes apply? It stops answering for a few minutes. [y/N]", "n") {
		must(r.pass("halogenctl", "restart"))
		r.say("Restarting. The login screen shows when it is ready.")
	} else {
		r.say("Apply changes later with: sudo halogenctl restart")
	}
}

var tpmTokenRe = regexp.MustCompile(`(?m)^[ \t]*[0-9]+: systemd-tpm2`)

func tpmEnrolled(dev string) bool {
	out, _ := exec.Command("cryptsetup", "luksDump", dev).Output()
	return tpmTokenRe.Match(out)
}

func ownedByMe(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Geteuid()
}

// indenter writes each line with three spaces before it as it comes (cmd | sed 's/^/   /').
type indenter struct {
	w    io.Writer
	part []byte
}

func (d *indenter) Write(p []byte) (int, error) {
	d.part = append(d.part, p...)
	for {
		i := bytes.IndexByte(d.part, '\n')
		if i < 0 {
			return len(p), nil
		}
		fmt.Fprintf(d.w, "   %s\n", d.part[:i])
		d.part = d.part[i+1:]
	}
}

func (d *indenter) flush() {
	if len(d.part) > 0 {
		fmt.Fprintf(d.w, "   %s\n", d.part)
		d.part = nil
	}
}
