package main

// sudo halos settings: one screen for the Flash checkpoint, its draft head, the NPU models and
// Halogen's settings (group 7 of the Go rewrite). A line-by-line port of the old bash
// script's settings command; the screen itself is still settings-tui (Python curses), which never opens halogen's
// files: halos reads them as halogen into root's private folder, runs the screen on root's
// terminal, and applies its answer (halogen.env written back as halogen, saved settings, the
// checkpoint and draft heads through flash-checkpoint, then one restart when asked).

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
)

const settingsUsage = `  settings [--editor] [--no-restart]
                              one screen for the checkpoint, the NPU models and every setting
`

func init() { engineCommands["settings"] = true }

// settingsEnv is where the screen and its lists are; test hooks as halos's.
type settingsEnv struct {
	tui                             []string // the screen: a command and its first arguments
	npuCatalog, kinds, flashCatalog string
}

func settingsHooks(hook func(string, string) string) settingsEnv {
	const screen = "/usr/bin/python3 -I /usr/libexec/halogen/settings-tui"
	tui := strings.Fields(hook("HALOGEN_SETTINGS_TUI", screen))
	if len(tui) == 0 {
		tui = strings.Fields(screen)
	}
	return settingsEnv{
		tui:          tui,
		npuCatalog:   hook("HALOGEN_NPU_CATALOG", "/usr/share/halogen/npu-models.list"),
		kinds:        hook("HALOGEN_OPTION_KINDS", "/usr/share/halogen/option-kinds"),
		flashCatalog: hook("HALOGEN_FLASH_CATALOG", "/usr/share/halogen/flash-catalog"),
	}
}

const (
	envLimit     = 1 << 20  // halogen.env: a plain file of at most 1 MiB
	profileLimit = 64 << 10 // a saved settings file: at most 64 KiB
	maxProfiles  = 50
)

var profileFile = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}\.env$`)
var profileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
var drafterLine = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*=[A-Za-z0-9][A-Za-z0-9._-]*$`)

// The halogen shell's checks and writes, as halos ran them (expanded by that shell, from its
// arguments). readPlain: a plain file, never a link, one byte past the limit read to tell.
// writeNew: through halogen's own temporary name, so two writers at once can't mix their files.
const (
	readPlain = `[ -f "$1" ] && [ ! -L "$1" ] && head -c "$2" -- "$1"`
	writeNew  = `umask 027; t="$(mktemp "$1.XXXXXX")" && cat > "$t" && chmod 0640 "$t" && mv -fT "$t" "$1" || { rm -f "$t"; exit 1; }`
)

// readOwnerPlain reads one of halogen's files as halogen: a plain file, at most limit+1 bytes,
// within 5 seconds (halogen could swap in a FIFO after the check). ok is false when it can't.
func (r *osRun) readOwnerPlain(file string, limit int) ([]byte, bool) {
	cmd := exec.Command("timeout", "-k", "1", "5", "runuser", "-u", "halogen", "--", "env", "-C", "/",
		"sh", "-c", readPlain, "sh", file, fmt.Sprint(limit+1))
	out, err := cmd.Output()
	r.checkSig()
	return out, err == nil
}

// writeOwner writes data to one of halogen's files as halogen, through its own temporary name.
func (r *osRun) writeOwner(file string, data []byte) bool {
	_, err := r.asOwner(bytes.NewReader(data), "sh", "-c", writeNew, "sh", file)
	return err == nil
}

// ownerNames lists the plain names of one kind of entry (d or f) in one of halogen's folders,
// as halogen.
func (r *osRun) ownerNames(dir, kind string, re *regexp.Regexp, extra ...string) []string {
	args := append([]string{"find", dir, "-mindepth", "1", "-maxdepth", "1", "-type", kind}, extra...)
	out, _ := r.asOwner(nil, append(args, "-printf", `%f\n`)...)
	var names []string
	for _, n := range strings.Split(string(out), "\n") {
		if re.MatchString(n) {
			names = append(names, n)
		}
	}
	return names
}

func (r *osRun) settingsCmd(words []string) {
	editor, noRestart := false, false
	if len(words) == 1 && (words[0] == "--state" || words[0] == "--apply") {
		// The console's Settings screen (halsetup.go): what is on the machine as JSON, and its
		// changes applied with no terminal (from halosd's settings-save action).
		if words[0] == "--state" {
			r.settingsState()
		} else {
			r.settingsApply()
		}
		return
	}
	for _, w := range words {
		switch w {
		case "--editor":
			editor = true
		case "--no-restart":
			noRestart = true
		default:
			r.usage(2, "usage: halos settings [--editor] [--no-restart]")
		}
	}
	envFile := r.eng.configs + "/halogen.env"
	if out, ok := r.out.(*os.File); !r.terminal() || !ok || !isTerminal(out) {
		r.fail("settings needs a terminal. Edit the file instead: sudo nano %s", envFile)
	}
	if !r.ownerTest("-r", envFile) {
		r.fail("Cannot read %s. Run it with sudo: sudo halos settings", envFile)
	}
	// Root's private copies (as sudoedit does): nothing of halogen's runs on root's terminal, and
	// root never opens halogen's files itself. The answer goes back as halogen.
	tmp, err := os.MkdirTemp("", "halos-settings.")
	if err != nil {
		r.die("can't make a private folder: %v", err)
	}
	defer os.RemoveAll(tmp)
	// bash's EXIT trap removed the folder on INT/TERM/HUP too: they are noted from here on and
	// end halos between steps (checkSig), so the defer runs.
	r.noteSigs()
	defer signal.Stop(r.sigs)
	before, ok := r.readOwnerPlain(envFile, envLimit)
	if !ok {
		r.fail("Could not read %s (not a plain file?)", envFile)
	}
	if len(before) > envLimit {
		r.fail("%s is larger than 1 MiB; edit it by hand.", envFile)
	}
	envCopy := tmp + "/env"
	if err := os.WriteFile(envCopy, before, 0o600); err != nil {
		r.die("can't write %s: %v", envCopy, err)
	}
	saveEnv := r.envSaver(before)
	if editor {
		r.editEnv(envCopy, before, saveEnv)
		return
	}
	r.writeState(tmp)
	r.copyProfiles(tmp)

	args := append(append([]string{}, r.set.tui[1:]...), "--dir", tmp, "--template", r.eng.template,
		"--allowed", r.eng.allowed, "--catalog", r.set.npuCatalog, "--flash-catalog", r.set.flashCatalog,
		"--kinds", r.set.kinds)
	if noRestart {
		args = append(args, "--no-restart")
	}
	screen := exec.Command(r.set.tui[0], args...)
	screen.Stdin, screen.Stdout, screen.Stderr = r.inFile, r.out, r.err
	switch rc := screenCode(r.wait(screen)); rc {
	case 0:
	case 3:
		r.say("Nothing changed.")
		return
	default:
		r.fail("The settings screen stopped (exit %d); nothing changed. Edit the file instead: sudo halos settings --editor", rc)
	}
	r.applyChoices(tmp, saveEnv, noRestart, false)
}

// envSaver writes a new halogen.env (from a file) as halogen, only if nobody changed the file
// since before was read (another admin, a model pull's offer).
func (r *osRun) envSaver(before []byte) func(string) bool {
	envFile := r.eng.configs + "/halogen.env"
	return func(file string) bool {
		now, ok := r.readOwnerPlain(envFile, envLimit)
		if !ok || !bytes.Equal(now, before) {
			fmt.Fprintf(r.err, "%s changed while you were editing it, so nothing was saved. Run this again.\n", envFile)
			return false
		}
		data, err := os.ReadFile(file)
		if err != nil || !r.writeOwner(envFile, data) {
			fmt.Fprintf(r.err, "Could not write %s.\n", envFile)
			return false
		}
		return true
	}
}

// screenCode is the screen's exit status as bash reported it: 128+n when a signal killed it,
// 127 when it couldn't be started.
func screenCode(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return ee.ExitCode()
	}
	if err != nil {
		return 127
	}
	return 0
}

// editEnv (--editor) opens root's private copy in an editor, and writes it back as halogen.
func (r *osRun) editEnv(copy string, before []byte, saveEnv func(string) bool) {
	var editor string
	for _, e := range []string{os.Getenv("EDITOR"), "nano", "vi"} {
		if e == "" {
			continue
		}
		if p, err := exec.LookPath(e); err == nil {
			editor = p
			break
		}
	}
	if editor == "" {
		r.fail("No editor found.")
	}
	ed := exec.Command(editor, copy)
	ed.Stdin, ed.Stdout, ed.Stderr = r.inFile, r.out, r.err
	if r.wait(ed) == nil {
		if after, err := os.ReadFile(copy); err == nil && !bytes.Equal(after, before) {
			if !saveEnv(copy) {
				panic(osExit{1})
			}
			r.say("Saved. What Halogen will get: sudo halos config. Apply it: sudo halos restart")
			return
		}
	}
	r.say("No change.")
}

// writeState tells the screen what is on the machine, as plain names only (halogen and its
// containers write these folders).
func (r *osRun) writeState(tmp string) {
	if err := os.WriteFile(tmp+"/state", []byte(r.setupState().text()), 0o600); err != nil {
		r.die("can't write the screen's state: %v", err)
	}
}

// copyProfiles copies the saved settings (/srv/configs/profiles/<name>.env, halogen's) for the
// screen: at most 50 plain files of at most 64 KiB each, read as halogen.
func (r *osRun) copyProfiles(tmp string) {
	dir := tmp + "/profiles"
	if err := os.Mkdir(dir, 0o700); err != nil {
		r.die("can't make %s: %v", dir, err)
	}
	names := r.ownerNames(r.eng.configs+"/profiles", "f", profileFile, "-name", "*.env")
	sort.Strings(names)
	if len(names) > maxProfiles {
		names = names[:maxProfiles]
	}
	for _, pf := range names {
		if data, ok := r.readOwnerPlain(r.eng.configs+"/profiles/"+pf, profileLimit); ok && len(data) <= profileLimit {
			os.WriteFile(filepath.Join(dir, pf), data, 0o600)
		}
	}
}

// applyChoices carries out the screen's answer: a listed checkpoint downloaded first, then
// halogen.env, saved settings, the checkpoint and draft heads, and one restart when asked.
func (r *osRun) applyChoices(tmp string, saveEnv func(string) bool, noRestart, noPull bool) {
	raw, _ := os.ReadFile(tmp + "/choices")
	var choices [][]string
	restart := false
	for _, l := range strings.Split(string(raw), "\n") {
		if l == "restart yes" {
			restart = true
		}
		if f := strings.Fields(l); len(f) > 0 {
			choices = append(choices, f)
		}
	}
	field := func(f []string, i int) string {
		if i < len(f) {
			return f[i]
		}
		return ""
	}
	// A checkpoint chosen from halOS's list that isn't on disk is downloaded first (you chose it
	// on the screen), while Halogen keeps serving: before the GPU lock (held until this ends) and
	// before anything is saved, so a failed download changes nothing.
	for _, f := range choices {
		name := field(f, 1)
		if f[0] != "flash" || !plainName.MatchString(name) {
			continue
		}
		if name != "official" && r.flashInfo(name, "repo") == "" && r.listed(name) != nil {
			if noPull { // halosd's settings-save: no download (it can outlast the action's limit)
				r.fail("%s isn't downloaded. Download it first: sudo halos flash pull %s. Nothing was saved.", name, name)
			}
			r.yes = true
			if !r.pullListed(name, "then switch Halogen to it") {
				r.fail("Nothing was saved.")
			}
		}
	}
	// Not during a flash check's measurement, and before anything changes, when it restarts.
	if restart {
		r.gpuLock(" Nothing was saved.")
	}
	failed := false
	envFile := r.eng.configs + "/halogen.env"
	profiles := r.eng.configs + "/profiles"
	// Refuse up front what would fail later, so nothing is half saved. The helpers check again.
	for _, f := range choices {
		what, name := f[0], field(f, 1)
		switch {
		case strings.HasPrefix(what, "profile-") && profileName.MatchString(name):
			if r.ownerTest("-L", profiles) || (r.ownerTest("-e", profiles) && !r.ownerTest("-d", profiles)) {
				r.fail("%s isn't a folder, so saved settings can't be changed. Nothing was saved.", profiles)
			}
			if what == "profile-save" {
				if fi, err := os.Lstat(tmp + "/profiles-out/" + name + ".env"); err != nil || !fi.Mode().IsRegular() || fi.Size() > profileLimit {
					r.fail("The settings %s can't be saved (no plain file of at most 64 KiB). Nothing was saved.", name)
				}
			}
		case what == "flash" && plainName.MatchString(name) && name != "official" && name != "auto":
			if r.flashInfo(name, "verified") != "pass" {
				r.fail("%s isn't a checkpoint that passed Halogen's verify (sudo halos flash list). Nothing was saved.", name)
			}
		}
	}
	// The file first: if it can't be saved, nothing else changes either (no checkpoint switch, no
	// restart), since the screen promised the changes together.
	if regular(tmp + "/env.new") {
		if !saveEnv(tmp + "/env.new") {
			panic(osExit{1})
		}
		r.say("Saved %s.", envFile)
	}
	// Saved settings: written and deleted as halogen, in their own folder (never through a link).
	for _, f := range choices {
		what, name := f[0], field(f, 1)
		if !strings.HasPrefix(what, "profile-") || !profileName.MatchString(name) {
			continue
		}
		if r.ownerTest("-L", profiles) || (r.ownerTest("-e", profiles) && !r.ownerTest("-d", profiles)) {
			fmt.Fprintf(r.err, "%s isn't a folder, so saved settings weren't changed.\n", profiles)
			failed = true
			break
		}
		switch what {
		case "profile-save":
			src := tmp + "/profiles-out/" + name + ".env"
			fi, err := os.Lstat(src)
			var data []byte
			if err == nil && fi.Mode().IsRegular() && fi.Size() <= profileLimit {
				data, err = os.ReadFile(src)
			}
			if err == nil && data != nil && r.ownerOK("install", "-d", "-m", "0750", profiles) && r.writeOwner(profiles+"/"+name+".env", data) {
				r.say("Saved settings as %s (%s/%s.env).", name, profiles, name)
			} else {
				fmt.Fprintf(r.err, "Could not save the settings %s.\n", name)
				failed = true
			}
		case "profile-delete":
			if r.ownerOK("rm", "-f", "--", profiles+"/"+name+".env") {
				r.say("Deleted the saved settings %s.", name)
			} else {
				fmt.Fprintf(r.err, "Could not delete the saved settings %s.\n", name)
				failed = true
			}
		}
	}
	// The checkpoint and draft heads, through the same helper as flash use and flash drafter: it
	// checks again, under the checkpoint's lock, that the choice still stands.
	for _, f := range choices {
		name, value := field(f, 1), field(f, 2)
		switch f[0] {
		case "drafter":
			// bash's read put the rest of the line into value, which then wasn't a plain name.
			if len(f) != 3 || !plainName.MatchString(name) || !plainName.MatchString(value) {
				continue
			}
			if r.halogenRun(r.out, "/usr/libexec/halogen/flash-checkpoint", "drafter", name, value) == nil {
				r.say("%s drafts with %s.", name, value)
			} else {
				failed = true
			}
		case "flash":
			if !plainName.MatchString(name) {
				continue
			}
			if r.halogenRun(r.out, "/usr/libexec/halogen/flash-checkpoint", "use", name) == nil {
				r.say("Halogen serves %s from its next start.", name)
			} else {
				failed = true
			}
		}
	}
	// render-config's notes on what it will ignore or change.
	notes, _ := r.halogenOut("/usr/libexec/halogen/render-config", "--show")
	for _, l := range strings.Split(notes, "\n") {
		if strings.HasPrefix(l, "halogen-config:") {
			r.say("%s", l)
		}
	}
	r.duplicateSettings()
	if failed {
		// No restart after a failure; what was saved applies at the next start.
		fmt.Fprintln(r.err, "Partly saved: some changes weren't made (above), so Halogen was not restarted.")
		if restart || !noRestart {
			r.say("What was saved applies at Halogen's next start: sudo halos restart")
		}
		panic(osExit{1})
	}
	if restart {
		r.startHalogen("restart")
		r.say("Halogen is starting with the new settings; follow it with: sudo halos logs")
		r.say("Models not on disk yet are downloaded first (sudo halos fetch-logs).")
	} else if !noRestart {
		r.say("They apply at Halogen's next start: sudo halos restart")
	}
}

// ownerOK runs a plain program as halogen; true when it succeeded.
func (r *osRun) ownerOK(args ...string) bool {
	_, err := r.asOwner(nil, args...)
	return err == nil
}
