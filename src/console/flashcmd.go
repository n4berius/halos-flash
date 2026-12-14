package main

// sudo halos flash: your own Flash checkpoints under /srv/models/flash, beside the official one,
// which is always kept. Ported from the old bash tool. Files are read as halogen, and every
// change runs as halogen through flash-checkpoint, which checks again under the checkpoint's lock.

import (
	"fmt"
	"os"
	"os/signal"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

const flashUsage = `  flash [list [--all] | pull <hf-repo>|27b|35b-a3b [--detach] | use <name> | drafter [<name>] [<choice>] |
         verify <name> | check <name> | convert-stop [<name>] | remove <name>] [--yes]
                              your own Flash checkpoints beside the official one
`

func init() { engineCommands["flash"] = true }

const (
	draftHT4 = "qwen38-flash-next-drafter-r2-ht4.hgn" // Halogen 0.20.7's official draft head
	draftR2  = "qwen38-flash-next-drafter-r2.hgn"     // 0.20.6's, used when still beside the official checkpoint
)

func peonistName(fam string) string {
	switch fam {
	case "27b":
		return "qwen3.8-27b"
	case "35b-a3b":
		return "qwen4-35b-a3b"
	}
	return "official"
}

// defaultModelID is a checkpoint's model id when halogen.env sets none, as render-config gives it.
func (r *osRun) defaultModelID(name string) string {
	if name == "official" {
		return defaultID
	}
	info, _ := r.readAsOwner(r.eng.models+"/flash/"+name+"/halos.info", 1<<20)
	env, _ := r.halogenEnv()
	set, _, _ := envLines(env)
	return ownModelID(name, info, readUsr(r.set.npuCatalog), set["HALOGEN_NPU_MODELS"])
}

// restartNow asks before a restart (q: what to say first) unless --yes.
func (r *osRun) restartNow(q string) {
	if r.yes {
		return
	}
	if !r.terminal() {
		r.fail("Nothing changed: add --yes to confirm without a terminal.")
	}
	fmt.Fprintf(r.err, "%s This restarts Halogen, which stops answering for a few minutes. Go ahead? [y/N] ", q)
	if a, _ := r.readLine(); a != "y" && a != "Y" {
		r.say("Nothing changed.")
		panic(osExit{1})
	}
}

// askDelete asks before deleting (unless --yes); no answer ends halos with 0, as the old script did.
func (r *osRun) askDelete(q, noTerminal string) {
	if r.yes {
		return
	}
	if !r.terminal() {
		r.fail("%s", noTerminal)
	}
	fmt.Fprintf(r.err, "%s [y/N] ", q)
	if a, _ := r.readLine(); a != "y" && a != "Y" {
		panic(osExit{0})
	}
}

// ownFlash are your checkpoints' folder names under /srv/models/flash, sorted.
func (r *osRun) ownFlash() []string {
	names := withoutOfficial(r.ownerNames(r.eng.models+"/flash", "d", plainName))
	sort.Strings(names)
	return names
}

// withoutOfficial drops the official files' folder from a list of names under /srv/models/flash.
func withoutOfficial(names []string) []string {
	out := names[:0]
	for _, n := range names {
		if n != officialName {
			out = append(out, n)
		}
	}
	return out
}

func (r *osRun) flashCmd(words []string) {
	args := r.splitYes(words)
	sub := "list"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	arg := func(i int) string {
		if i < len(args) {
			return args[i]
		}
		return ""
	}
	switch sub {
	case "pull":
		r.flashPull(args)
	case "verify":
		name := arg(0)
		if !plainName.MatchString(name) {
			r.usage(2, "usage: halos flash verify <name>")
		}
		r.exitWith(r.halogenRun(r.out, "/usr/libexec/halogen/flash-checkpoint", "verify", name))
		// Halogen reads the checkpoint's files only when it starts.
		if r.chosenFlash() == name {
			r.say("Halogen serves %s: restart it to use the checked files: sudo halos restart", name)
		}
	case "check":
		r.flashCheck(arg(0))
	case "list":
		r.flashList(arg(0) == "--all")
	case "use":
		later := false
		if len(args) == 2 && args[1] == "--later" {
			later, args = true, args[:1]
		}
		if len(args) > 1 {
			r.usage(2, "usage: halos flash use <name>|flash-next|27b|35b-a3b|official|auto [--later] [--yes]")
		}
		if later {
			r.flashUseLater(arg(0))
			return
		}
		r.flashUse(arg(0))
	case "drafter":
		r.flashDrafter(arg(0), arg(1))
	case "convert-stop":
		r.flashConvertStop(arg(0))
	case "remove":
		r.flashRemove(arg(0))
	default:
		r.usage(2, "usage: halos flash pull <hf-repo>|27b|35b-a3b [--revision <rev>] [--as <name>] [--file <checkpoint.hgn|build.gguf>] [--keep-gguf] | convert-stop [<name>] [--yes] | list | use <name>|flash-next|35b-a3b|27b|official|auto [--later] [--yes] | drafter [<name>] [official|official-r2|off|<file>] [--yes] | verify <name> | check <name> [--yes] | remove <name> [--yes]")
	}
}

// flashPull downloads a checkpoint as halogen; its output shows as it comes and the name it
// gives (name=) says how to serve it.
func (r *osRun) flashPull(words []string) {
	args, detach := pullArgs(words)
	s, out, ok := r.runPull("flash", args, detach)
	if detach {
		return
	}
	if s.State == "running" { // Ctrl-C or a closed terminal: the job goes on
		panic(osExit{130})
	}
	name := lastIn(out, "name")
	if !ok || !plainName.MatchString(name) {
		panic(osExit{1})
	}
	r.say("")
	r.namesNow()
	r.say("To serve it: sudo halos flash use %s", name)
}

// flashCheck measures a checkpoint against the official one with Halogen's ppl, which loads the
// model and needs the GPU to itself: Halogen stops meanwhile.
func (r *osRun) flashCheck(name string) {
	if !plainName.MatchString(name) || name == "official" {
		r.usage(2, "usage: halos flash check <name> [--yes]")
	}
	if r.flashInfo(name, "repo") == "" {
		r.fail("No checkpoint called %s. See: sudo halos flash list", name)
	}
	if fam := r.flashFamily(name); fam != "flash-next" {
		r.fail("%s is a %s checkpoint. flash check compares a checkpoint with the official Qwen3.8-Flash-Next one, so it can't check this model.", name, familyLabel(fam))
	}
	if r.unitState("halogen-fetch.service") == "activating" {
		r.fail("Halogen is downloading models (sudo halos fetch-logs). Check %s when that is done.", name)
	}
	r.say("This measures %s against the official checkpoint on a public test text (wikitext-2),", name)
	r.say("with Halogen's ppl. It needs the GPU, so Halogen stops answering for about 15 minutes, or")
	r.say("about 25 the first time on a Halogen version, when the official checkpoint is measured too.")
	r.askYes(fmt.Sprintf("Stop Halogen and measure %s?", name))
	// After the answer, so an open question blocks nothing, and before the clean-up is armed,
	// so a second check can't stop the first's measurement.
	r.gpuLock("")
	// Before Halogen stops: the name, the verify result and the test text (downloaded once).
	r.exitWith(r.halogenRun(r.out, "/usr/libexec/halogen/flash-checkpoint", "check-prepare", name))
	// From here on Halogen comes back whatever happens (Ctrl-C, a dropped session, a closed
	// pipe). The clean-up stops the measurement first, so it never shares the GPU with Halogen,
	// and starts Halogen before printing, since printing may fail. A Halogen you stopped stays so.
	wasRunning := r.unit("is-active", "--quiet", "halogen.service")
	wasRunning.Stdout, wasRunning.Stderr = nil, nil
	running := wasRunning.Run() == nil
	// INT/TERM/HUP end it with 130 once the running step is over, whatever the child's exit
	// status (systemd-run may handle a Ctrl-C and exit 0).
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	r.trapping = true
	defer func() { r.trapping = false }()
	interrupted := func() {
		select {
		case <-sigs:
			panic(osExit{130})
		default:
		}
	}
	// A closed pipe must fail a write, not kill halos with SIGPIPE before the clean-up runs.
	pipe := make(chan os.Signal, 1)
	signal.Notify(pipe, syscall.SIGPIPE)
	defer signal.Stop(pipe)
	defer func() {
		stop := r.unit("stop", "halogen-flash-check.service")
		stop.Stdin, stop.Stdout, stop.Stderr = nil, nil, nil
		stop.Run()
		if running {
			start := r.unit("reset-failed", "halogen.service")
			start.Stdin, start.Stdout, start.Stderr = nil, nil, nil
			start.Run()
			r.compactMemory() // the check's ppl just freed a large GPU allocation
			start = r.unit("start", "halogen.service")
			start.Stdin, start.Stdout, start.Stderr = nil, nil, nil
			start.Run()
			r.say("\nHalogen is starting again; follow it with: sudo halos logs")
		} else {
			r.say("\nHalogen was not running before the check, so it is left stopped.")
		}
	}()
	interrupted()
	err := r.wait(r.unit("stop", "halogen.service"))
	interrupted()
	r.exitWith(err)
	// A named unit the clean-up can stop, ended after 3 hours. Its output is cleaned, so the
	// tokens it prints can't drive root's terminal.
	err = r.halogenRun(r.out, "--unit=halogen-flash-check", "--collect", "-p", "RuntimeMaxSec=3h",
		"/usr/libexec/halogen/flash-checkpoint", "check", name)
	interrupted()
	r.exitWith(err)
}

var byName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,11}$`)
var plainNumber = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?([eE]-?[0-9]+)?$`)

// rounded is a number from halos.info with d decimals, or "?" for anything else.
func rounded(v string, d int) string {
	if !plainNumber.MatchString(v) {
		return "?"
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return "?"
	}
	return strconv.FormatFloat(f, 'f', d, 64)
}

// flashList shows the checkpoints grouped by model family. --all also lists known checkpoints
// that aren't on disk.
func (r *osRun) flashList(all bool) {
	c := r.chosenFlash()
	served, why := r.servedFlash()
	if served == "preview" {
		r.say("No Flash checkpoint serves now: %s", why)
	}
	if r.flashRaw() == "auto" {
		r.say("Chosen by memory (the OS sees %d GiB; Qwen3.8-27B below %d GiB): %s. To choose yourself: sudo halos flash use <name>|flash-next|27b|35b-a3b", r.memGiB(), flashMinGiB, c)
	}
	mark := func(n string) string {
		if n == served {
			return "yes"
		}
		return "no"
	}
	row := func(a ...any) { fmt.Fprintf(r.out, "  %-24s %-8s %-7s %-12s %-22s %s\n", a...) }
	own := r.ownFlash()
	m := r.eng.models
	for _, fam := range []string{"flash-next", "35b-a3b", "27b", "loom"} {
		if fam == "loom" && !all && !r.anyOwn(own, "loom") && len(r.listedNames("loom")) == 0 {
			continue
		}
		r.say("")
		if fam == "loom" {
			r.say("Loom programs (packages Halogen runs with its Loom engine; pull one by its repository)")
		} else if fam == "flash-next" {
			r.say("%s (sudo halos flash use flash-next for Peonist's)", familyLabel(fam))
		} else {
			r.say("%s (sudo halos flash use %s for Peonist's)", familyLabel(fam), fam)
		}
		row("NAME", "SIZE", "ACTIVE", "BY", "VERIFIED", "SOURCE")
		if fam == "flash-next" {
			size := r.duTotal(m+"/"+officialDir+"/"+officialFlash, m+"/"+officialDir+"/qwen38-flash-next-ngram.hgn", m+"/"+officialDir+"/"+draftHT4, m+"/"+officialDir+"/"+draftR2)
			ov := "at every start"
			if !r.ownerTest("-f", m+"/"+officialDir+"/"+officialFlash) {
				ov, size = "not downloaded", "-"
			}
			if size == "" {
				size = "?"
			}
			row(officialShown, size, mark("official"), "Peonist", ov, printable(r.releaseValue("HALOGEN_WEIGHTS_REPO")))
		}
		// Listed checkpoints not on disk: Peonist's always, the others with --all.
		missing := 0
		for _, name := range r.listedNames(fam) {
			if name == "official" || r.listedThere(name) {
				continue
			}
			by := r.listedField(name, catBy)
			if r.flashInfo(name, "repo") != "" { // another checkpoint holds its name (listed below)
				if all {
					row(name, "-", "-", by, "name taken", fmt.Sprintf("your %s holds another checkpoint; halOS lists %s", name, r.listedRepo(name)))
				}
				continue
			}
			if by != "Peonist" {
				missing++
				if !all {
					continue
				}
			}
			note := r.listedField(name, catGiB) + " GiB"
			if r.listedField(name, catAccess) == "gated" {
				note += ", gated"
			}
			row(name, "-", "no", by, "not downloaded", fmt.Sprintf("sudo halos flash pull %s (%s)", name, note))
		}
		for _, name := range own {
			if r.flashFamily(name) != fam {
				continue
			}
			var v string
			switch r.flashInfo(name, "verified") {
			case "pass":
				v = "yes, with " + r.flashInfo(name, "verified_with")
				if fam == "loom" {
					v = "files checked" // Halogen's verify doesn't read a Loom program; the pull hashed every file
				}
			case "fail":
				v = "FAILED"
			case "no":
				v = "not yet"
			default:
				v = "incomplete pull"
			}
			repo := r.flashInfo(name, "repo")
			// The repository's owner, when it is a plain Hugging Face name.
			by, _, _ := strings.Cut(repo, "/")
			if !byName.MatchString(by) {
				by = "third party"
			}
			if r.isPeonist(name) {
				by = "Peonist"
			}
			src := repo
			if commit := r.flashInfo(name, "commit"); commit != "" {
				if len(commit) > 12 {
					commit = commit[:12]
				}
				src += " at " + commit
			}
			row(name, r.duOf(m+"/flash/"+name, keepSize), mark(name), by, v, src)
		}
		if !all && missing > 0 {
			r.say("  (%d more that halOS knows: sudo halos flash list --all)", missing)
		}
	}
	var checks strings.Builder
	for _, name := range own {
		p := r.flashInfo(name, "checked_ppl")
		if p == "" {
			continue
		}
		t, _ := strconv.ParseFloat(r.flashInfo(name, "checked_top1"), 64)
		if t <= 1 {
			t *= 100
		}
		fmt.Fprintf(&checks, "  %-24s perplexity %s (official %s), same next token %s%%, KL median %s, with Halogen %s\n", name,
			rounded(p, 2), rounded(r.flashInfo(name, "checked_official_ppl"), 2), strconv.FormatFloat(t, 'f', 1, 64),
			rounded(r.flashInfo(name, "checked_kl_median"), 3), r.flashInfo(name, "checked_with"))
	}
	if checks.Len() > 0 {
		r.say("")
		r.say("Quality against the official checkpoint (sudo halos flash check <name>):")
		fmt.Fprint(r.out, checks.String())
	}
	r.say("")
	if c != served {
		r.say("You chose %s, but Halogen serves the official checkpoint: %s", c, why)
	}
	drafted := r.drafterLines()
	anyInfo := false
	for _, name := range own {
		if r.ownerTest("-e", m+"/flash/"+name+"/halos.info") {
			anyInfo = true
			break
		}
	}
	if anyInfo {
		except := ""
		if len(drafted) > 0 {
			except = ", except: " + strings.Join(drafted, " ")
		}
		r.say("Your checkpoints draft with Halogen's official draft head%s (sudo halos flash drafter <name>).", except)
	}
	set := ""
	if r.modelIDSet() {
		set = " (HALOGEN_MODEL_ID in halogen.env)"
	}
	r.say("ACTIVE: the checkpoint Halogen serves. Apps name it %s%s.", r.modelIDNow(), set)
	r.say("Switch with: sudo halos flash use <name>|flash-next|27b|35b-a3b")
	r.say("Add one with: sudo halos flash pull <name above>|<Hugging Face repo>|27b|35b-a3b")
}

// anyOwn: one of your checkpoints is of this family.
func (r *osRun) anyOwn(own []string, fam string) bool {
	for _, n := range own {
		if r.flashFamily(n) == fam {
			return true
		}
	}
	return false
}

// drafterLines are flash-drafter's plain <name>=<choice> lines (read as halogen).
func (r *osRun) drafterLines() []string {
	text, _ := r.readAsOwner(r.eng.configs+"/flash-drafter", envLimit)
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		if drafterLine.MatchString(l) {
			lines = append(lines, l)
		}
	}
	return lines
}

// duTotal is du -ch's total of some of halogen's files, as halogen, or "".
func (r *osRun) duTotal(files ...string) string {
	out, _ := r.asOwner(nil, append([]string{"timeout", "20", "du", "-ch"}, files...)...)
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	f, _, _ := strings.Cut(lines[len(lines)-1], "\t")
	return strings.Map(keepSize, f)
}

// flashUse switches Halogen to one of your checkpoints, a family's name (Peonist's checkpoint),
// official, or auto (by memory).
func (r *osRun) flashUse(name string) {
	if !plainName.MatchString(name) {
		r.usage(2, "usage: halos flash use <name>|flash-next|27b|35b-a3b|official|auto [--yes]")
	}
	// A family's name picks Peonist's own checkpoint of it.
	switch name {
	case "flash-next", officialName, officialShown: // the family, the official files' folder, or its repository's name
		name = "official"
	case "27b", "35b-a3b":
		fam := name
		name = peonistName(fam)
		if repo := r.flashInfo(name, "repo"); repo != "" && (!r.isPeonist(name) || r.flashFamily(name) != fam) {
			r.fail("%s holds %s, not Peonist's %s. Choose it by name (sudo halos flash use %s), or remove it and pull Peonist's: sudo halos flash pull %s", name, repo, familyLabel(fam), name, fam)
		}
	}
	// A listed one not downloaded yet: download it first, then switch (one question for both).
	pulled := false
	if name != "official" && name != "auto" && r.flashInfo(name, "repo") == "" && r.listed(name) != nil {
		if !r.pullListed(name, "then switch Halogen to it") {
			panic(osExit{1})
		}
		r.yes, pulled = true, true
	} else if r.listed(name) != nil && r.flashInfo(name, "repo") != "" && !r.listedThere(name) {
		r.say("Note: %s holds %s, not the %s that halOS lists under this name.", name, r.flashInfo(name, "repo"), r.listedRepo(name))
	}
	// Compare with what was saved, not what auto picks, so "official" still saves the choice and
	// memory no longer decides.
	if name == r.flashRaw() && !pulled {
		r.say("%s is already the active choice.", name)
		return
	}
	m := r.eng.models
	switch name {
	case "auto":
		if g := r.memGiB(); g > 0 && g < flashMinGiB {
			r.say("The OS sees %d GiB, less than the %d GiB the Flash model needs, so Halogen serves Qwen3.8-27B (qwen3.8-27b).", g, flashMinGiB)
			if !r.ownerTest("-f", m+"/flash/qwen3.8-27b/halos.info") {
				r.say("It isn't downloaded yet: the next start downloads it (or now: sudo halos flash pull 27b).")
			}
			if !r.modelIDSet() {
				r.say("Apps then name the model halogen-qwen3.8-27b.")
			}
		} else {
			gib := "?"
			if g > 0 {
				gib = strconv.Itoa(g)
			}
			r.say("The OS sees %s GiB, enough for the Flash model, so Halogen serves the official checkpoint.", gib)
		}
	case "official":
		// A machine that served Qwen3.8-27B by memory never downloaded the Flash model.
		if !r.ownerTest("-f", m+"/"+officialDir+"/"+officialFlash) {
			r.say("The Flash model isn't downloaded yet: Halogen's next start downloads it first (about 118 GB), which can take hours. Follow it with: sudo halos fetch-logs")
		}
	default:
		if r.flashInfo(name, "repo") == "" {
			r.fail("No checkpoint called %s. See: sudo halos flash list", name)
		}
		if r.flashInfo(name, "verified") != "pass" {
			r.fail("%s has not passed Halogen's verify, so it can't be used. Check it: sudo halos flash verify %s", name, name)
		}
		commit := r.flashInfo(name, "commit")
		if len(commit) > 12 {
			commit = commit[:12]
		}
		r.say("%s: %s from %s, commit %s.", name, r.flashInfo(name, "checkpoint"), r.flashInfo(name, "repo"), commit)
		r.say("halOS can't judge a checkpoint's answers. Compare them with the official model's before relying on it.")
		whose := "a third party's"
		if r.isPeonist(name) {
			whose = "Peonist's"
		}
		if r.flashFamily(name) == "loom" {
			r.say("It is a Loom program: Halogen runs it with its Loom engine, which compiles it at the start. Its package brings its own weights, context length and drafting.")
		} else {
			r.say("It is %s %s checkpoint.", whose, familyLabel(r.flashFamily(name)))
		}
		// Only no choice (auto) skips the Flash model's download on a small machine.
		if !r.ownerTest("-f", m+"/"+officialDir+"/"+officialFlash) {
			r.say("Note: the Flash model isn't downloaded, and Halogen's next start downloads it first (about 118 GB), which can take hours.")
		}
	}
	// The model id follows what is served, unless halogen.env names one.
	if name != "auto" {
		if r.modelIDSet() {
			r.say("Apps keep naming the model %s (HALOGEN_MODEL_ID in halogen.env).", r.modelIDNow())
		} else if now, next := r.defaultModelID(r.chosenFlash()), r.defaultModelID(name); now != next {
			r.say("Apps then name the model %s, not %s. To keep one name whatever is served, set HALOGEN_MODEL_ID in halogen.env.", next, now)
		}
	}
	if _, err := os.Lstat(r.feat.previewDrop); err == nil {
		r.say("A preview model is on: Halogen serves %s only after sudo halos preview off.", name)
	}
	r.restartNow(fmt.Sprintf("Switch Halogen to %s?", name))
	// After the answer: the restart below must not come during a flash check's measurement.
	r.gpuLock("")
	// As halogen, under the checkpoint's lock, which checks again: things may have changed while
	// you were asked.
	if r.halogenRun(r.out, "/usr/libexec/halogen/flash-checkpoint", "use", name) != nil {
		r.fail("Nothing changed.")
	}
	r.startHalogen("restart")
	r.say("Switched to %s. Halogen is starting; follow it with: sudo halos logs", name)
	if name != "official" {
		r.say("If it doesn't start, go back with: sudo halos flash use official")
	}
}

// flashUseLater saves the choice for Halogen's next start without restarting it (first-boot
// setup's model step): a checkpoint halOS lists may be chosen before it is downloaded, and
// halogen-fetch downloads it then, before the official files. Until it has passed verify,
// Halogen serves the official checkpoint. Nothing is asked: nothing stops or downloads now.
func (r *osRun) flashUseLater(name string) {
	if !plainName.MatchString(name) {
		r.usage(2, "usage: halos flash use <name>|flash-next|27b|35b-a3b|official|auto --later")
	}
	switch name {
	case "flash-next", officialName, officialShown:
		name = "official"
	case "27b", "35b-a3b":
		fam := name
		name = peonistName(fam)
		if repo := r.flashInfo(name, "repo"); repo != "" && (!r.isPeonist(name) || r.flashFamily(name) != fam) {
			r.fail("%s holds %s, not Peonist's %s. Choose it by name (sudo halos flash use %s --later), or remove it first: sudo halos flash remove %s", name, repo, familyLabel(fam), name, name)
		}
	}
	// A listed one that isn't there, or whose pull was cut short or failed, is pulled at the start.
	onDisk := name == "official" || name == "auto" || r.flashInfo(name, "repo") != "" &&
		(r.listed(name) == nil || r.flashInfo(name, "verified") == "pass")
	if !onDisk && r.listed(name) == nil {
		r.fail("No checkpoint called %s, and halOS lists none by that name. See: sudo halos flash list --all", name)
	}
	if !onDisk && r.listedField(name, catAccess) == "gated" && !r.ownerTest("-s", r.eng.configs+"/hf-token") {
		r.fail("%s is gated and no Hugging Face token is set, so its download would fail. Ask for access on https://huggingface.co/%s, then: sudo halos hf-token", name, r.listedRepo(name))
	}
	if onDisk && name != "official" && name != "auto" && r.flashInfo(name, "verified") != "pass" {
		r.fail("%s has not passed Halogen's verify, so it can't be used. Check it: sudo halos flash verify %s", name, name)
	}
	argv := []string{"/usr/libexec/halogen/flash-checkpoint", "use", name}
	if !onDisk {
		argv = append(argv, "later")
	}
	if r.halogenRun(r.out, argv...) != nil {
		r.fail("Nothing changed.")
	}
	// Halogen's first download waits for setup (setup-pending); when it has already begun, the
	// choice counts from the start after it.
	begun := !r.ownerTest("-e", r.eng.state+"/setup-pending")
	next := "Halogen's next start"
	if begun {
		next = "Halogen's next restart (sudo halos restart)"
	}
	switch {
	case !onDisk && r.listedField(name, catFamily) == "flash-next" && !r.ownerTest("-f", r.eng.models+"/"+officialDir+"/tokenizer/tokenizer.json"):
		r.say("Chose %s. It needs the official model's files, so the start after they are downloaded gets it (then: sudo halos restart). Until then Halogen serves the official checkpoint.", name)
	case !onDisk:
		r.say("Chose %s. %s downloads it first, so Halogen is down for that download (follow it with: sudo halos fetch-logs). If the download fails, Halogen serves the official checkpoint and the start after tries again.", name, next)
	case name == "auto":
		r.say("Chose auto: from its next start, Halogen serves the Flash model when the OS sees %d GiB or more, else Qwen3.8-27B.", flashMinGiB)
	default:
		r.say("Chose %s. Halogen serves it from its next start (now: sudo halos restart).", name)
	}

	// Before the download its model id isn't known yet (halos status says it once served).
	if onDisk && !r.modelIDSet() && name != "auto" {
		r.say("Apps then name the model %s.", r.defaultModelID(name))
	}
}

var drafterFileChars = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// flashDrafter sets the draft head your checkpoint drafts with: official (the default),
// official-r2, off (its built-in head) or a file its repository ships. Only speed changes.
// Without a name it is the served checkpoint.
func (r *osRun) flashDrafter(name, want string) {
	m := r.eng.models
	// One argument that isn't one of your checkpoints is the choice, for the one Halogen serves.
	if want == "" && (name == "" || name == "official" || !plainName.MatchString(name) || r.flashInfo(name, "repo") == "") {
		want, name = name, r.chosenFlash()
		if name == "official" {
			fmt.Fprintln(r.err, "Halogen serves the official checkpoint, which always drafts with the official draft head.")
			fmt.Fprintln(r.err, "Name one of your checkpoints: sudo halos flash drafter <name> [official|off|<file>] (see sudo halos flash list)")
			panic(osExit{2})
		}
	}
	if !plainName.MatchString(name) || name == "official" {
		r.usage(2, "usage: halos flash drafter [<name>] [official|off|<file>] [--yes] (the official checkpoint always uses the official one)")
	}
	if r.flashInfo(name, "repo") == "" {
		r.fail("No checkpoint called %s. See: sudo halos flash list", name)
	}
	// official only drops a line left from before (the helper checks the header again).
	switch fam := r.flashFamily(name); {
	case fam == "27b" && want != "official":
		r.fail("%s is a Qwen3.8-27B checkpoint, which takes no draft head file: Halogen runs it as it ships.", name)
	case fam == "35b-a3b" && want != "official":
		r.fail("%s is a Qwen4-35B-A3B checkpoint: Halogen drafts with the qwen4-35b-a3b-drafter-v2.hgn (or -v1) beside it when there is one.", name)
	case fam == "loom" && want != "official":
		r.fail("%s is a Loom program: it drafts as its package says, and Halogen's draft heads don't apply to it.", name)
	}
	now := ""
	for _, l := range strings.Split(func() string { t, _ := r.readAsOwner(r.eng.configs+"/flash-drafter", envLimit); return t }(), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok && k == name {
			now = v
		}
	}
	now = drafterFileChars.ReplaceAllString(now, "")
	if now == "" {
		now = "official"
	}
	info, _ := r.readAsOwner(m+"/flash/"+name+"/halos.info", 1<<20)
	var own []string
	for _, l := range strings.Split(info, "\n") {
		if d, ok := strings.CutPrefix(l, "drafter="); ok {
			if d = drafterFileChars.ReplaceAllString(d, ""); d != "" {
				own = append(own, d)
			}
		}
	}
	isOwn := func(f string) bool {
		for _, o := range own {
			if o == f {
				return true
			}
		}
		return false
	}
	// Plain files only, as render-config takes them.
	there := func(f string) bool { return r.ownerTest("-f", f) && !r.ownerTest("-L", f) }
	choices := "official (" + draftHT4 + ")"
	if there(m + "/" + officialDir + "/" + draftR2) {
		choices += ", official-r2 (" + draftR2 + ", Halogen 0.20.6's)"
	}
	choices += ", off (the checkpoint's built-in head)"
	if len(own) > 0 {
		choices += ", or one shipped with it: " + strings.Join(own, " ")
	}
	if want == "" {
		switch now {
		case "official":
			r.say("%s drafts with Halogen's official draft head (the default), %s.", name, draftHT4)
		case "official-r2":
			r.say("%s drafts with Halogen 0.20.6's official draft head, %s.", name, draftR2)
		case "off":
			r.say("%s drafts with its own built-in draft head.", name)
		default:
			r.say("%s drafts with %s, a draft head file from its repository.", name, now)
		}
		r.say("Choices: %s.", choices)
		r.say("Change it: sudo halos flash drafter %s <choice>", name)
		return
	}
	// A file name or path becomes the choice it stands for. Only hash-checked draft heads are
	// allowed: the official ones and those the checkpoint's pull listed.
	given := want
	if strings.HasPrefix(want, "/") {
		p := strings.TrimPrefix(strings.TrimPrefix(want, "/var"), "/srv")
		switch {
		case strings.HasPrefix(p, "/models/flash/"+name+"/"):
			want = strings.TrimPrefix(p, "/models/flash/"+name+"/")
		case p == "/models/"+officialDir+"/"+draftHT4:
			want = "official"
		case p == "/models/"+officialDir+"/"+draftR2:
			want = "official-r2"
		default:
			want = ""
		}
	} else if !isOwn(want) {
		// An official name prefers the checkpoint's own listed copy; the full path under
		// /srv/models picks the official one.
		switch want {
		case draftHT4:
			want = "official"
		case draftR2:
			want = "official-r2"
		}
	}
	switch want {
	case "official", "off":
	case "official-r2":
		if !there(m + "/" + officialDir + "/" + draftR2) {
			want = ""
		}
	default:
		if !plainName.MatchString(want) || !isOwn(want) {
			want = ""
		}
	}
	if want == "" {
		fmt.Fprintf(r.err, "%s can't draft with %s: halOS uses only Halogen's official draft heads in %s and the ones %s's pull downloaded and checked.\n", name, printable(given), m, name)
		fmt.Fprintf(r.err, "Choices: %s.\n", choices)
		r.fail("Nothing changed.")
	}
	// render-config names a draft head only when verify recorded the checkpoint's own precision;
	// say so now, not after a restart that changes nothing.
	if want != "off" {
		switch r.flashInfo(name, "own_precision") {
		case "1":
		case "0":
			// A w4b-style checkpoint: HALOGEN_CK_OVERLAY would pick its precision sidecar instead.
			r.say("Note: %s doesn't carry its own precision, so no draft head file can be given to it; its built-in head drafts.", name)
		default:
			r.say("Note: halOS doesn't know yet whether %s carries its own precision, so it drafts with its built-in head until you run: sudo halos flash verify %s", name, name)
		}
	}
	if want == now {
		r.say("%s already drafts with %s.", name, want)
		return
	}
	if name == r.chosenFlash() {
		r.restartNow(fmt.Sprintf("Switch %s's draft head to %s?", name, want))
		r.gpuLock("")
		if r.halogenRun(r.out, "/usr/libexec/halogen/flash-checkpoint", "drafter", name, want) != nil {
			r.fail("Nothing changed.")
		}
		r.startHalogen("restart")
		r.say("%s now drafts with %s. Halogen is starting; check it with: sudo halos logs 300 | grep -e 'draft head' -e overlay", name, want)
	} else {
		if r.halogenRun(r.out, "/usr/libexec/halogen/flash-checkpoint", "drafter", name, want) != nil {
			r.fail("Nothing changed.")
		}
		r.say("%s drafts with %s from its next start (sudo halos flash use %s).", name, want, name)
	}
	r.say("Answers stay the same; compare the speed with sudo halos bench.")
}

// flashConvertStop: what a failed GGUF pull left in flash/.convert.
func (r *osRun) flashConvertStop(name string) {
	conv := r.eng.models + "/flash/.convert"
	if name == "" {
		out, _ := r.asOwner(nil, "find", conv, "-mindepth", "1", "-maxdepth", "1", "-type", "d", "-printf", `%f `)
		if left := printable(string(out)); left != "" {
			r.say("Downloads still on disk, for: %s(delete them with: sudo halos flash convert-stop <name>)", left)
		} else {
			r.say("Nothing downloaded is left over.")
		}
		return
	}
	if !plainName.MatchString(name) {
		r.usage(2, "usage: halos flash convert-stop [<name>]")
	}
	dir := conv + "/" + name
	if !r.ownerTest("-d", dir) {
		r.fail("Nothing downloaded for %s.", name)
	}
	r.askDelete(fmt.Sprintf("Delete the downloaded weights for %s (%s)?", name, r.duOf(dir, keepSize)),
		"Nothing deleted: add --yes to confirm without a terminal.")
	if r.halogenRun(r.out, "/usr/libexec/halogen/flash-checkpoint", "convert-clear", name) != nil {
		panic(osExit{1})
	}
	r.namesNow()
}

func (r *osRun) flashRemove(name string) {
	if !plainName.MatchString(name) {
		r.usage(2, "usage: halos flash remove <name>")
	}
	if name == "official" || name == officialName || name == officialShown {
		r.fail("The official checkpoint is always kept, so going back needs no download.")
	}
	dir := r.eng.models + "/flash/" + name
	if !r.ownerTest("-d", dir) {
		r.fail("No checkpoint called %s. See: sudo halos flash list", name)
	}
	if name == r.chosenFlash() {
		r.fail("%s is in use. Switch first: sudo halos flash use official", name)
	}
	r.askDelete(fmt.Sprintf("Delete %s (%s)?", dir, r.duOf(dir, keepSize)), "Nothing changed: add --yes to confirm without a terminal.")
	// As halogen, under the checkpoint's lock, which checks again; never root, so a
	// planted link can't make root delete through it.
	if r.halogenRun(r.out, "/usr/libexec/halogen/flash-checkpoint", "remove", name) != nil {
		panic(osExit{1})
	}
	r.namesNow()
}
