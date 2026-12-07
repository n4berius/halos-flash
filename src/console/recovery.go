package main

// Phase 5: the way back in when nothing else works, and lockdown.
//
// Recovery boot (owner's choice): a boot menu password (GRUB's user.cfg, user "root") and a
// menu entry that only that password opens. The entry saves halos_recovery in GRUB's
// environment block and restarts; the next boot's menu entries then carry
// "halos.recovery ..." on their kernel line, because the image's kargs.d gives every boot entry
// the GRUB variable $halos_recovery (Fedora's blscfg expands variables in a BLS options line
// when it builds the menu; unset, it adds nothing). That boot starts halos-recovery.service
// instead of the console on the display: a root shell. The service clears the variable first,
// so the boot after it is a normal one. It works for every release still on the disk (the
// older ones stay in the menu), since nothing in the entry names a kernel.
//
// GRUB reads user.cfg through bootupd's 01_users.cfg and custom.cfg through its 41_custom.cfg;
// the boot entries themselves stay unrestricted (blscfg adds them without --users), so a
// normal boot never asks for the password. Editing an entry or GRUB's command line asks.
//
// Lockdown: /etc/halos/lockdown makes sshd and every login prompt (getty, autovt, serial
// getty) skip their start (ConditionPathExists in drop-ins), so the display's console, enrolled
// laptops and the recovery boot are the ways in. It needs the recovery boot first.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	recoveryVar    = "halos_recovery"
	recoveryArgs   = "halos.recovery systemd.setenv=SYSTEMD_SULOGIN_FORCE=1"
	recoveryMarker = "# halOS recovery boot"
	envblkHeader   = "# GRUB Environment Block\n"
	envblkSize     = 1024
	// GRUB's grub2-mkpasswd-pbkdf2 uses 10,000 rounds; /boot isn't encrypted, so the hash can
	// be read off a disk taken out, and more rounds make guessing it slower. GRUB checks it
	// once, when someone opens a protected entry.
	pbkdf2Rounds = 100000
)

var grubHashRe = regexp.MustCompile(`^grub\.pbkdf2\.sha512\.[0-9]{4,7}\.[0-9A-F]{128}\.[0-9A-F]{128}$`)

func (c Config) grubDir() string      { return filepath.Join(c.Boot, "grub2") }
func (c Config) lockdownFlag() string { return filepath.Join(c.Etc, "halos/lockdown") }

// grubHash is the line GRUB's password_pbkdf2 takes, as grub2-mkpasswd-pbkdf2 prints it.
func grubHash(password string, rounds int) (string, error) {
	salt := make([]byte, 64)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha512.New, password, salt, rounds, 64)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("grub.pbkdf2.sha512.%d.%s.%s", rounds, strings.ToUpper(hex.EncodeToString(salt)),
		strings.ToUpper(hex.EncodeToString(key))), nil
}

// validBootPassword: what GRUB's keyboard can type the same way everywhere (US layout,
// printable ASCII, no space), 8 to 64 characters.
func validBootPassword(p string) error {
	if len(p) < 8 || len(p) > 64 {
		return errors.New("use 8 to 64 characters")
	}
	for _, r := range p {
		if r < 0x21 || r > 0x7e {
			return errors.New("use only letters, digits and the symbols of a US keyboard, no spaces: GRUB reads the keyboard as US")
		}
	}
	return nil
}

// --- GRUB's environment block ----------------------------------------------------------------

// parseEnvblk reads grubenv: the header, then name=value lines, padded with '#' to 1024 bytes.
func parseEnvblk(b []byte) ([]string, error) {
	if len(b) != envblkSize || !bytes.HasPrefix(b, []byte(envblkHeader)) {
		return nil, errors.New("not a GRUB environment block (1024 bytes, its header first)")
	}
	var lines []string
	for _, l := range strings.Split(string(b[len(envblkHeader):]), "\n") {
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if !strings.Contains(l, "=") {
			return nil, errors.New("a line without = in the GRUB environment block")
		}
		lines = append(lines, l)
	}
	return lines, nil
}

func envblk(lines []string) ([]byte, error) {
	b := []byte(envblkHeader)
	for _, l := range lines {
		b = append(b, l+"\n"...)
	}
	if len(b) > envblkSize {
		return nil, errors.New("the GRUB environment block is full")
	}
	return append(b, bytes.Repeat([]byte("#"), envblkSize-len(b))...), nil
}

// envSet sets (value != "") or removes one name in the block's lines.
func envSet(lines []string, name, value string) []string {
	var out []string
	for _, l := range lines {
		if n, _, _ := strings.Cut(l, "="); n != name {
			out = append(out, l)
		}
	}
	if value != "" {
		out = append(out, name+"="+value)
	}
	return out
}

// --- What is set up --------------------------------------------------------------------------

type recoveryInfo struct {
	Password bool `json:"password"` // user.cfg holds a boot menu password
	Entry    bool `json:"entry"`    // custom.cfg is halOS's recovery entry
	Entries  int  `json:"entries"`  // boot entries in /boot/loader/entries
	Carry    int  `json:"carry"`    // of those, the ones that carry $halos_recovery
	Next     bool `json:"next"`     // the next boot is a recovery boot
	Now      bool `json:"now"`      // this boot is one
}

func (r recoveryInfo) ready() bool { return r.Password && r.Entry && r.Carry > 0 }

func (r recoveryInfo) String() string {
	switch {
	case r.Now:
		return "this is a recovery boot"
	case r.Next:
		return "on: the next boot is a recovery boot"
	case r.ready() && r.Carry < r.Entries:
		return fmt.Sprintf("on (%d of %d boot entries; older releases have no recovery boot)", r.Carry, r.Entries)
	case r.ready():
		return "on"
	case r.Password && r.Entry:
		return "password set, but no boot entry carries it yet (it comes with the next upgrade)"
	case r.Password:
		return "a boot menu password, but no recovery entry: sudo halos recovery password"
	}
	return "off"
}

func readSmall(path string, limit int64) ([]byte, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > limit {
		return nil, fmt.Errorf("%s isn't a plain file", path)
	}
	return os.ReadFile(path)
}

func recoveryState(c Config) recoveryInfo {
	var r recoveryInfo
	if b, err := readSmall(filepath.Join(c.grubDir(), "user.cfg"), 64<<10); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(l), "GRUB2_PASSWORD="); ok && strings.HasPrefix(v, "grub.pbkdf2.") {
				r.Password = true
			}
		}
	}
	if b, err := readSmall(filepath.Join(c.grubDir(), "custom.cfg"), 64<<10); err == nil {
		r.Entry = strings.HasPrefix(string(b), recoveryMarker)
	}
	if b, err := readSmall(filepath.Join(c.grubDir(), "grubenv"), envblkSize); err == nil {
		if lines, err := parseEnvblk(b); err == nil {
			for _, l := range lines {
				r.Next = r.Next || l == recoveryVar+"="+recoveryArgs
			}
		}
	}
	files, _ := filepath.Glob(filepath.Join(c.Boot, "loader/entries/*.conf"))
	for i, f := range files {
		if i == 32 {
			break
		}
		b, err := readSmall(f, 64<<10)
		if err != nil {
			continue
		}
		r.Entries++
		for _, l := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(l, "options"); ok && hasField(v, "$"+recoveryVar) {
				r.Carry++
				break
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join(c.Proc, "cmdline")); err == nil {
		r.Now = hasField(string(b), "halos.recovery")
	}
	return r
}

func hasField(s, f string) bool {
	for _, w := range strings.Fields(s) {
		if w == f {
			return true
		}
	}
	return false
}

// --- Changing /boot --------------------------------------------------------------------------

// bootChange runs one change to /boot in a mount namespace of its own (`halos _boot <op>`
// under unshare), where a read-only /boot can be made writable without changing what the
// rest of the system sees. Tests (no Unshare) run it in this process.
func bootChange(c Config, op string, in []byte) error {
	if c.Unshare == "" {
		return bootStep(c, op, bytes.NewReader(in), false)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Unshare, "--mount", "--propagation", "private", "--", c.Self, "_boot", op)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin", "LANG=C.UTF-8"}
	cmd.Stdin = bytes.NewReader(in)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(cleanLines(string(out)))
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(cut(msg, 400))
	}
	return nil
}

// bootMain is `halos _boot <op>`: root, inside the private mount namespace.
func bootMain(op string, in io.Reader, errOut io.Writer) int {
	if err := bootStep(defaultConfig(), op, in, true); err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	return 0
}

func bootStep(c Config, op string, in io.Reader, remount bool) error {
	if remount {
		if err := writableBoot(c.Boot); err != nil {
			return err
		}
	}
	dir := c.grubDir()
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return fmt.Errorf("%s isn't a folder: is this a halOS install with GRUB?", dir)
	}
	custom := filepath.Join(dir, "custom.cfg")
	ours := func() (bool, error) {
		b, err := readSmall(custom, 64<<10)
		if errors.Is(err, os.ErrNotExist) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		return strings.HasPrefix(string(b), recoveryMarker), nil
	}
	switch op {
	case "password":
		b, _ := io.ReadAll(io.LimitReader(in, 1024))
		hash := strings.TrimSpace(string(b))
		if !grubHashRe.MatchString(hash) {
			return errors.New("that isn't a GRUB password hash")
		}
		ok, err := ours()
		if err != nil || !ok {
			return fmt.Errorf("%s is someone else's (no halOS line at its top); move it away first", custom)
		}
		tmpl, err := readSmall(c.GrubCfg, 64<<10)
		if err != nil || !strings.HasPrefix(string(tmpl), recoveryMarker) {
			return fmt.Errorf("halOS's recovery entry %s is missing", c.GrubCfg)
		}
		if err := ensureEnvblk(dir); err != nil {
			return err
		}
		// The entry before the password: without a password GRUB skips it (its first line).
		if err := writeMode(custom, tmpl, 0o644); err != nil {
			return err
		}
		return writeMode(filepath.Join(dir, "user.cfg"), []byte("GRUB2_PASSWORD="+hash+"\n"), 0o600)
	case "off":
		if err := editEnvblk(dir, ""); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if ok, err := ours(); err == nil && ok {
			if err := os.Remove(custom); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		if err := os.Remove(filepath.Join(dir, "user.cfg")); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	case "next":
		return editEnvblk(dir, recoveryArgs)
	case "clear":
		err := editEnvblk(dir, "")
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return fmt.Errorf("unknown change %q", op)
}

// writableBoot: in the private mount namespace only (never the system's own), remount /boot
// read-write when it is mounted read-only.
func writableBoot(boot string) error {
	self, err1 := os.Readlink("/proc/self/ns/mnt")
	init, err2 := os.Readlink("/proc/1/ns/mnt")
	if err1 != nil || err2 != nil || self == init {
		return errors.New("halos _boot runs only in a mount namespace of its own (halos runs it under unshare)")
	}
	var st unix.Statfs_t
	if err := unix.Statfs(boot, &st); err != nil {
		return err
	}
	if st.Flags&unix.ST_RDONLY == 0 {
		return nil
	}
	if err := unix.Mount("", boot, "", unix.MS_REMOUNT, ""); err != nil {
		return fmt.Errorf("couldn't make %s writable: %v", boot, err)
	}
	return nil
}

func writeMode(path string, data []byte, mode os.FileMode) error {
	if st, err := os.Lstat(path); err == nil && !st.Mode().IsRegular() {
		return fmt.Errorf("%s isn't a plain file", path)
	}
	t, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".")
	if err != nil {
		return err
	}
	defer os.Remove(t.Name())
	if _, err := t.Write(data); err != nil || t.Chmod(mode) != nil || t.Sync() != nil || t.Close() != nil {
		return errors.New("couldn't write " + path)
	}
	if err := os.Rename(t.Name(), path); err != nil {
		return err
	}
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}

// ensureEnvblk makes grubenv when there is none: GRUB's save_env only writes into a file that
// is there.
func ensureEnvblk(dir string) error {
	p := filepath.Join(dir, "grubenv")
	b, err := readSmall(p, envblkSize)
	if errors.Is(err, os.ErrNotExist) {
		blk, _ := envblk(nil)
		return writeMode(p, blk, 0o644)
	}
	if err != nil {
		return err
	}
	_, err = parseEnvblk(b)
	return err
}

func editEnvblk(dir, value string) error {
	p := filepath.Join(dir, "grubenv")
	b, err := readSmall(p, envblkSize)
	if err != nil {
		return err
	}
	lines, err := parseEnvblk(b)
	if err != nil {
		return err
	}
	blk, err := envblk(envSet(lines, recoveryVar, value))
	if err != nil {
		return err
	}
	// In place, as GRUB's save_env and grub2-editenv's block do: GRUB reads /boot without
	// replaying the XFS log, so a renamed file could look old to it after a power cut.
	f, err := os.OpenFile(p, os.O_WRONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.WriteAt(blk, 0); err != nil {
		return err
	}
	return f.Sync()
}

// --- halos recovery --------------------------------------------------------------------------

const recoveryUsage = `usage: sudo halos recovery [status | password | off | next-boot]

  status     whether the recovery boot is set up (the default)
  password   set the boot menu password and the recovery entry (asks twice). GRUB asks for
             user name root and this password when someone opens the recovery entry, edits a
             boot entry or opens GRUB's command line. A normal boot never asks.
  off        remove both (refused while lockdown is on)
  next-boot  make the next boot a recovery boot, from here (to try it)
`

func recoveryMain(c Config, args []string, in io.Reader, out, errOut io.Writer) int {
	op := "status"
	if len(args) == 1 {
		op = args[0]
	}
	if len(args) > 1 {
		fmt.Fprint(errOut, recoveryUsage)
		return 2
	}
	if op == "-h" || op == "--help" || op == "help" {
		fmt.Fprint(out, recoveryUsage)
		return 0
	}
	if os.Geteuid() != 0 && c.Unshare != "" {
		fmt.Fprintln(errOut, "halos: run it with sudo: sudo halos recovery "+op)
		return 1
	}
	fail := func(err error) int { fmt.Fprintln(errOut, "halos recovery: "+err.Error()); return 1 }
	switch op {
	case "status":
		r := recoveryState(c)
		fmt.Fprintln(out, "Recovery boot: "+r.String())
		if !r.Password {
			fmt.Fprintln(out, "Set it up with: sudo halos recovery password")
		}
		return 0
	case "password":
		p, err := askBootPassword(in, out)
		if err != nil {
			return fail(err)
		}
		if what := sameAsOther(context.Background(), c, p, os.Getenv("SUDO_USER")); what != "" {
			return fail(errors.New("that is also " + what + ": use a password of its own, so one leaked password doesn't also open a root shell"))
		}
		fmt.Fprintln(out, "Hashing (a few seconds)...")
		h, err := grubHash(p, pbkdf2Rounds)
		if err != nil {
			return fail(err)
		}
		if err := bootChange(c, "password", []byte(h+"\n")); err != nil {
			return fail(err)
		}
		fmt.Fprintln(out, "Done. At the boot menu, the entry \"halOS recovery\" now asks for user name root and this password,")
		fmt.Fprintln(out, "then restarts into a root shell on the screen. Keep the password somewhere safe.")
		if r := recoveryState(c); r.Carry == 0 {
			fmt.Fprintln(out, "No boot entry carries the recovery switch yet: it comes with the next halOS upgrade.")
		}
		return 0
	case "off":
		if lockdownOn(c) {
			return fail(errors.New("lockdown is on, and the recovery boot is its way back in: turn lockdown off first (sudo halos do lockdown off)"))
		}
		if err := bootChange(c, "off", nil); err != nil {
			return fail(err)
		}
		fmt.Fprintln(out, "The boot menu password and the recovery entry are gone.")
		return 0
	case "next-boot":
		if r := recoveryState(c); !r.ready() {
			return fail(errors.New("the recovery boot isn't set up: " + r.String()))
		}
		if err := bootChange(c, "next", nil); err != nil {
			return fail(err)
		}
		fmt.Fprintln(out, "The next boot is a recovery boot (a root shell on the screen); the one after it is normal again.")
		return 0
	case "clear": // halos-recovery.service, before the shell
		if err := bootChange(c, "clear", nil); err != nil {
			return fail(err)
		}
		return 0
	case "shell": // halos-recovery.service, on tty1
		return recoveryShell(out)
	}
	fmt.Fprint(errOut, recoveryUsage)
	return 2
}

// sameAsOther says which other secret the boot menu password equals, or "": the disk's
// passphrase (cryptsetup --test-passphrase on each volume in crypttab) or the password of the
// admin running the command (halos-auth, PAM; a wrong try is logged like any wrong password).
func sameAsOther(ctx context.Context, c Config, pw, admin string) string {
	if c.Cryptsetup != "" {
		b, _ := readSmall(filepath.Join(c.Etc, "crypttab"), 64<<10)
		for _, l := range strings.Split(string(b), "\n") {
			f := strings.Fields(l)
			if len(f) < 2 || strings.HasPrefix(f[0], "#") {
				continue
			}
			dev := f[1]
			if u, ok := strings.CutPrefix(dev, "UUID="); ok {
				dev = filepath.Join(c.Dev, "disk/by-uuid", u)
			}
			if !strings.HasPrefix(dev, "/") || strings.Contains(dev, "..") {
				continue
			}
			tctx, cancel := context.WithTimeout(ctx, 60*time.Second)
			// No token: cryptsetup tries a volume's tokens first (systemd's TPM one unlocks with no
			// passphrase), and would then say yes to any password.
			cmd := command(tctx, c.Cryptsetup, "open", "--test-passphrase", "--disable-external-tokens",
				"--token-type=halos-none", "--key-file=-", dev)
			cmd.Stdin = strings.NewReader(pw)
			err := cmd.Run()
			cancel()
			if err == nil {
				return "the disk's passphrase"
			}
		}
	}
	if admin != "" && userRe.MatchString(admin) && c.Auth != "" {
		tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		cmd := command(tctx, c.Auth)
		cmd.Stdin = strings.NewReader(admin + "\x00" + pw + "\x00")
		err := cmd.Run()
		var ee *exec.ExitError
		if err == nil || errors.As(err, &ee) && ee.ExitCode() == 2 { // 2: right password, not in wheel
			return admin + "'s password"
		}
	}
	return ""
}

// askBootPassword: twice, not shown, on a terminal; one line from anything else (scripts).
func askBootPassword(in io.Reader, out io.Writer) (string, error) {
	f, isFile := in.(*os.File)
	if isFile {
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
				l, err := bufio.NewReaderSize(f, 256).ReadString('\n')
				return strings.TrimRight(l, "\r\n"), err
			}
			fmt.Fprintln(out, "The boot menu password: 8 to 64 letters, digits and US keyboard symbols, no spaces.")
			for {
				p, err := read("Boot menu password: ")
				if err != nil {
					return "", err
				}
				if err := validBootPassword(p); err != nil {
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
	l, err := bufio.NewReaderSize(io.LimitReader(in, 256), 256).ReadString('\n')
	if err != nil && l == "" {
		return "", errors.New("no password on standard input")
	}
	p := strings.TrimRight(l, "\r\n")
	return p, validBootPassword(p)
}

// recoveryShell: what the display shows in a recovery boot, then root's shell.
func recoveryShell(out io.Writer) int {
	fmt.Fprint(out, "\033[H\033[2J", `halOS recovery boot: a root shell on this screen.

  sudo is not needed here. Some things to do:
    halos do lockdown off        SSH and the login prompts come back (now and at every boot)
    halos recovery status        the boot menu password and this entry
    halosctl rollback            boot the release before this one next time
    passwd <admin user>          a new password for the admin user
    systemctl reboot             leave: the next boot is a normal one

  If halos do doesn't answer: rm /etc/halos/lockdown, then systemctl reboot.
  The shell ends after 15 minutes without a command, and this screen comes back.

`)
	// An audit login id (root's), so the rules that need one record what is done here and
	// halosd takes changes from it. This process has none yet, so the kernel allows it without
	// PAM: the recovery boot must not depend on the PAM stack, a common thing to break.
	runtime.LockOSThread()
	if err := os.WriteFile("/proc/self/loginuid", []byte("0"), 0); err != nil {
		fmt.Fprintln(out, "halos recovery: no audit login id ("+err.Error()+"); halos do may refuse")
	}
	env := []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin", "HOME=/root", "TERM=linux", "LANG=C.UTF-8", "USER=root", "LOGNAME=root", "SHELL=/bin/bash"}
	// recovery.bashrc reads the system's settings and sets TMOUT for this shell only (not
	// exported: in scripts it would end every read after 15 minutes). bash then ends an idle
	// shell, and systemd shows the banner again.
	err := syscall.Exec("/usr/bin/bash", []string{"bash", "--rcfile", "/usr/share/halos/recovery.bashrc", "-i"}, env)
	fmt.Fprintln(out, "halos recovery: no shell: "+err.Error())
	return 1
}

// --- Lockdown ----------------------------------------------------------------------------------

func lockdownOn(c Config) bool {
	st, err := os.Lstat(c.lockdownFlag())
	return err == nil && st.Mode().IsRegular()
}

func lockdownState(c Config) string {
	if !lockdownOn(c) {
		return "off"
	}
	return "on"
}

// generatedSSH are systemd-ssh-generator's sockets (a local AF_UNIX one always, AF_VSOCK in a
// VM, the container export one): halOS's drop-ins keep them from starting under lockdown.
var generatedSSH = []string{"sshd-unix-local.socket", "sshd-vsock.socket", "sshd-unix-export.socket"}

// lockdownOnOff is halosd's `lockdown` action.
func lockdownOnOff(ctx context.Context, c Config, a []string) (string, error) {
	sys := func(args ...string) (string, int) {
		return runAction(ctx, 2*time.Minute, append([]string{c.Systemctl}, args...), "")
	}
	if a[0] == "off" {
		if err := os.Remove(c.lockdownFlag()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		msg := "Lockdown is off: the login prompts on the other screens (Ctrl-Alt-F2 to F6) come back"
		if systemUnit(ctx, c, "is-enabled", "sshd.service") == "enabled" {
			if out, code := sys("start", "sshd.service"); code != 0 {
				return "", fmt.Errorf("the flag is gone, but sshd didn't start: %s", cut(out, 300))
			}
			msg += ", and SSH is on again"
		}
		sys("restart", "getty.target") // serial login prompts the generator made
		for _, u := range generatedSSH {
			if systemUnit(ctx, c, "is-enabled", u) == "generated" { // only those the generator made
				sys("start", u)
			}
		}
		return msg + ".", nil
	}
	if r := recoveryState(c); !r.ready() {
		return "", errors.New("lockdown needs the recovery boot first, its way back in: on the machine, sudo halos recovery password (now: " + r.String() + ")")
	}
	if err := os.MkdirAll(filepath.Dir(c.lockdownFlag()), 0o755); err != nil {
		return "", err
	}
	if err := writePrivate(c.lockdownFlag(), []byte("on\n")); err != nil {
		return "", err
	}
	var failed []string
	if out, code := sys("stop", "sshd.service", "sshd.socket"); code != 0 {
		failed = append(failed, "sshd: "+cut(out, 200))
	}
	for _, u := range generatedSSH { // one at a time: a unit that isn't there fails the whole call
		if systemUnit(ctx, c, "is-active", u) == "active" {
			if out, code := sys("stop", u); code != 0 {
				failed = append(failed, u+": "+cut(out, 200))
			}
		}
	}
	// Only prompts nobody is logged in at: after a login the unit's main process is login (or
	// the shell), and stopping it would end that console session mid-command.
	if idle := idleGettys(ctx, c); len(idle) > 0 {
		if out, code := sys(append([]string{"stop"}, idle...)...); code != 0 {
			failed = append(failed, "login prompts: "+cut(out, 200))
		}
	}
	msg := "Lockdown is on: no new SSH logins and no new login prompts on the other screens (sessions already " +
		"open, over SSH or at a screen, stay until they end). The ways in are the console on the display (sign in with L), enrolled laptops and the " +
		"recovery boot."
	admins := 0
	cs, _ := loadClients(c.apiDir())
	for _, cl := range cs {
		if cl.Role == "admin" {
			admins++
		}
	}
	if admins == 0 {
		msg += "\nNo admin laptop is enrolled: changes now need the display's console or the recovery boot."
	}
	if len(failed) > 0 {
		msg += "\nSome didn't stop now (they won't start again): " + strings.Join(failed, "; ")
	}
	return msg, nil
}

// idleGettys: the running login-prompt units nobody is logged in at: the main process is still
// agetty, or it is kmscon (Fedora's ttys) and every process under it is a login prompt (login or
// agetty) with nothing under that.
func idleGettys(ctx context.Context, c Config) []string {
	out, code := runAction(ctx, 30*time.Second, []string{c.Systemctl, "list-units", "--plain", "--no-legend", "--state=active",
		"getty@*.service", "autovt@*.service", "kmsconvt@*.service", "serial-getty@*.service"}, "")
	if code != 0 {
		return nil
	}
	var idle []string
	for _, l := range strings.Split(out, "\n") {
		u := firstField(l)
		if !strings.HasSuffix(u, ".service") || len(idle) == 64 {
			continue
		}
		pid, _ := runAction(ctx, 10*time.Second, []string{c.Systemctl, "show", "-p", "MainPID", "--value", u}, "")
		if p := strings.TrimSpace(pid); procComm(c, p) == "agetty" || procComm(c, p) == "kmscon" && kmsconIdle(c, p) {
			idle = append(idle, u)
		}
	}
	return idle
}

func procComm(c Config, pid string) string {
	if pid == "" || pid == "0" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(c.Proc, pid, "comm"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func procChildren(c Config, pid string) ([]string, bool) {
	b, err := os.ReadFile(filepath.Join(c.Proc, pid, "task", pid, "children"))
	if err != nil {
		return nil, false
	}
	return strings.Fields(string(b)), true
}

// kmsconIdle: kmscon runs login (or agetty) on its own terminal; after a login, login's child is
// the shell. Unreadable means not idle: a session is never cut by guesswork.
func kmsconIdle(c Config, pid string) bool {
	kids, ok := procChildren(c, pid)
	if !ok {
		return false
	}
	for _, k := range kids {
		if n := procComm(c, k); n != "login" && n != "agetty" {
			return false
		}
		if gk, ok := procChildren(c, k); !ok || len(gk) > 0 {
			return false
		}
	}
	return true
}

func firstField(s string) string {
	if f := strings.Fields(s); len(f) > 0 {
		return f[0]
	}
	return ""
}
