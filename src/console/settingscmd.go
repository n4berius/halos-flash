package main

// sudo halos settings: the console's Settings screen (halos console --settings), which shows the
// Flash checkpoint, its draft heads, the NPU models, saved settings, background downloads and
// every other setting, and saves them together through halosd. The old curses screen
// (settings-tui) is gone (owner's choice, December 2026): one screen for both, with downloads that
// never hold it.
//
// What stays here: --editor (halogen.env in an editor, as sudoedit does: root edits a private copy
// that goes back as halogen, only if nobody changed the file meanwhile), --state and --apply (the
// console's own reads and saves, setupstate.go), and --check-kinds (option-kinds against the
// edition's template, kindcheck.go).

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
)

const settingsUsage = `  settings [--editor]          the console's Settings screen: the checkpoint, the NPU models,
                              downloads and every setting (--editor: halogen.env in an editor)
`

func init() { engineCommands["settings"] = true }

// settingsEnv is where the lists are, and the console that shows them; test hooks as halos's.
type settingsEnv struct {
	console                         string // the halos that runs the console: this one
	npuCatalog, kinds, flashCatalog string
}

func settingsHooks(hook func(string, string) string) settingsEnv {
	self, err := os.Executable()
	if err != nil {
		self = "/usr/bin/halos"
	}
	return settingsEnv{
		console:      hook("HALOS_CONSOLE", self),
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
	if len(words) == 1 {
		switch words[0] {
		case "--state": // the console's Settings screen (halsetup.go): what is on the machine as JSON
			r.settingsState()
			return
		case "--apply": // its changes, applied with no terminal (from halosd's settings-save action)
			r.settingsApply()
			return
		case "--check-kinds":
			r.settingsCheckKinds()
			return
		case "--editor":
			r.settingsEditor()
			return
		}
	}
	if len(words) > 0 {
		r.usage(2, "usage: halos settings [--editor]")
	}
	if out, ok := r.out.(*os.File); !r.terminal() || !ok || !isTerminal(out) {
		r.fail("settings needs a terminal: it opens the console's Settings screen. Without one: sudo halos api settings reads them, and sudo nano %s edits halogen.env", r.eng.configs+"/halogen.env")
	}
	// The console, on its Settings screen, in this process's place (same terminal, same sudo).
	argv := []string{r.set.console, "console", "--settings"}
	if err := syscall.Exec(r.set.console, argv, os.Environ()); err != nil {
		r.fail("Couldn't open the console (%v). Edit the file instead: sudo halos settings --editor", err)
	}
}

// settingsEditor (--editor) opens a private copy of halogen.env in an editor and writes it back
// as halogen, only if nobody changed it meanwhile.
func (r *osRun) settingsEditor() {
	envFile := r.eng.configs + "/halogen.env"
	if !r.terminal() {
		r.fail("--editor needs a terminal. Edit the file instead: sudo nano %s", envFile)
	}
	if !r.ownerTest("-r", envFile) {
		r.fail("Cannot read %s. Run it with sudo: sudo halos settings --editor", envFile)
	}
	// Root's private copy (as sudoedit does): nothing of halogen's runs on root's terminal, and
	// root never opens halogen's files itself. The answer goes back as halogen.
	tmp, err := os.MkdirTemp("", "halos-settings.")
	if err != nil {
		r.die("can't make a private folder: %v", err)
	}
	defer os.RemoveAll(tmp)
	// INT/TERM/HUP are noted from here on and end halos between steps (checkSig), so the defer
	// removes the folder.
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
	r.editEnv(envCopy, before, r.envSaver(before))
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

// applyChoices carries out the console's changes (settingsApply wrote them into tmp as the old
// screen's answer looked): halogen.env, saved settings, the checkpoint and draft heads, and one
// restart when asked. A checkpoint not on disk was refused before (it downloads in the
// background first, from the Settings screen or with halos flash pull).
func (r *osRun) applyChoices(tmp string, saveEnv func(string) bool, noRestart bool) {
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
	if restart && r.ownerTest("-e", r.eng.state+"/setup-pending") {
		// First-boot setup: a restart now would wait for setup's end, then for the whole first
		// download, and hold halosd all that time. Setup starts Halogen when it ends.
		r.say("Saved. Halogen starts with these settings when setup ends.")
	} else if restart {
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
