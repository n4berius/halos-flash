package main

// halos model: your own NPU checkpoints under /srv/models/{decider,LFM,custom}. A line-by-line
// port of the old bash script's model command. The work on halogen's folders is done by model-pull, run as
// halogen under its own service manager (halogenRun); root only asks, lists and edits halogen.env
// as halogen.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"regexp"
	"sort"
	"strings"
	"syscall"
)

const modelUsage = `  model pull <hf-repo> [--revision <rev>] [--as <name>] [--qad] [--detach] | list | remove <name>
`

func init() { engineCommands["model"] = true }

var (
	modelPath  = regexp.MustCompile(`^/models/(decider|LFM|custom)/[A-Za-z0-9._-]+$`)
	modelName  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	modelForm  = regexp.MustCompile(`:(fast|qad)$`)
	baseFast   = regexp.MustCompile(`:fast=([A-Za-z0-9._-]+)$`)
	baseQad    = regexp.MustCompile(`:qad=([A-Za-z0-9._-]+)$`)
	baseLine   = regexp.MustCompile(`^/models/(decider|LFM|custom)/[A-Za-z0-9._-]+=[A-Za-z0-9._-]+$`)
	modelKinds = []string{"decider", "LFM", "custom"}
)

func (r *osRun) modelCmd(words []string) {
	sub := "list"
	if len(words) > 0 && words[0] != "" {
		sub = words[0]
	}
	switch sub {
	case "pull":
		r.modelPull(words[1:])
	case "list":
		r.modelList()
	case "remove":
		name := ""
		if len(words) > 1 {
			name = words[1]
		}
		r.modelRemove(name)
	default:
		r.usage(2, "usage: halos model pull <hf-repo> [--revision <rev>] [--as <name>] [--qad] [--detach] | list | remove <name>")
	}
}

// npuModels are the entries of HALOGEN_NPU_MODELS as render-config gives them, without :fast or
// :qad; ok is false when render-config failed (bash's pipefail then made in_use false).
func (r *osRun) npuModels() (active []string, rendered string, ok bool) {
	out, err := r.halogenOut("/usr/libexec/halogen/render-config", "--show")
	for _, l := range strings.Split(out, "\n") {
		v, found := strings.CutPrefix(l, "HALOGEN_NPU_MODELS=")
		if !found {
			continue
		}
		for _, m := range strings.Split(v, ",") {
			active = append(active, modelForm.ReplaceAllString(m, ""))
		}
	}
	return active, out, err == nil
}

func has(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// inUse: the path is in HALOGEN_NPU_MODELS (as served, with or without :fast/:qad).
func (r *osRun) inUse(p string) bool {
	active, _, ok := r.npuModels()
	return ok && has(active, p)
}

// statusOf is a child's exit status as bash's $? gave it (128+n for a signal).
func statusOf(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ee.ExitCode() > 0 {
			return ee.ExitCode()
		}
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
	}
	return 1
}

// asciiPrintable keeps the bytes tr -cd '[:print:]' kept: space to tilde.
func asciiPrintable(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x20 && s[i] <= 0x7e {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// setNPUModels replaces the last HALOGEN_NPU_MODELS line of halogen.env, or adds one, as halogen.
// awk takes the new line as data (ENVIRON), so nothing in the file's old value can run as a command.
const setNPUModels = `umask 027; f=$1
n="$(grep -n "^HALOGEN_NPU_MODELS=" "$f" | tail -n 1 | cut -d: -f1)"
N="${n:-0}" awk 'NR == ENVIRON["N"] { print ENVIRON["NEW"]; done = 1; next } { print }
  END { if (!done) print ENVIRON["NEW"] }' "$f" > "$f.new" && mv -f "$f.new" "$f"`

// modelPull downloads a checkpoint as halogen and offers to serve it. A failed --qad step still
// leaves the checkpoint ready (path= printed): its other forms are offered, and the command ends
// with the failure.
func (r *osRun) modelPull(words []string) {
	args, detach := pullArgs(words)
	s, out, ok := r.runPull("npu", args, detach)
	if detach {
		return
	}
	if s.State == "running" { // Ctrl-C or a closed terminal: the job goes on
		panic(osExit{130})
	}
	rc := 0
	if !ok {
		rc = 1 // model-pull prints path= also when only its 4-bit step (--qad) failed
	}
	p := lastIn(out, "path")
	if !modelPath.MatchString(p) {
		panic(osExit{1})
	}
	r.namesNow()
	lines := strings.Split(out, "\n")
	entry := p
	if has(lines, "fast=1") {
		entry = p + " or " + p + ":fast (faster, small quality cost)"
	}
	// Liquid's own 4-bit file (model pull --qad, Halogen 0.20.6): the fastest form, its weights Liquid's.
	if has(lines, "qad=1") {
		entry += ", or " + p + ":qad (fastest: Liquid's own 4-bit weights, not your checkpoint's)"
	}
	r.say("")
	r.say("To serve it, add %s to HALOGEN_NPU_MODELS in /srv/configs/halogen.env, for example:", entry)
	if r.inUse(p) {
		r.say("  It is already there. To use the new files: sudo halos restart")
		panic(osExit{rc})
	}
	// Printed to root's terminal below, so only printable characters.
	line := ""
	env, _ := r.halogenEnv()
	for _, l := range strings.Split(env, "\n") {
		if strings.HasPrefix(l, "HALOGEN_NPU_MODELS=") {
			line = l
		}
	}
	line = asciiPrintable(line)
	newLine := "HALOGEN_NPU_MODELS=" + strings.TrimPrefix(line, "HALOGEN_NPU_MODELS=")
	newLine = strings.TrimSuffix(newLine, ",")
	if newLine == "HALOGEN_NPU_MODELS=" {
		newLine += p
	} else {
		newLine += "," + p
	}
	r.say("  %s", newLine)
	if r.terminal() {
		fmt.Fprint(r.err, "Make that change and restart Halogen now? [y/N] ")
		if a, _ := r.readLine(); a == "y" || a == "Y" {
			// Not during a flash check's measurement, and before anything is changed.
			r.gpuLock("")
			// NEW reaches halogen's shell through the environment, as bash's NEW=... as_owner did.
			edit := exec.Command("runuser", "-u", "halogen", "--", "env", "-C", "/", "sh", "-c", setNPUModels, "sh", r.eng.configs+"/halogen.env")
			edit.Env = append(os.Environ(), "NEW="+newLine)
			edit.Stdout, edit.Stderr = r.out, r.err
			r.exitWith(edit.Run())
			r.startHalogen("restart")
			r.say("Restarted. The first start converts the checkpoint for the NPU (about a minute).")
		}
	}
	panic(osExit{rc})
}

// ownModels are your own checkpoints of one kind (folder), plain names only, listed as halogen.
func (r *osRun) ownModels(kind string) []string {
	names := r.ownerNames(r.eng.models+"/"+kind, "d", plainName)
	sort.Strings(names)
	return names
}

func (r *osRun) modelList() {
	// What HALOGEN_NPU_MODELS serves now (one read, not one per model), without :fast. Each read
	// may fail (no npu folder yet, the halogen user's services down): still list.
	active, rendered, _ := r.npuModels()
	used := func(p string) string {
		if has(active, p) {
			return "yes"
		}
		return "no"
	}
	// Halogen's NPU models also run when one of your checkpoints is built on them (the fetch notes
	// which, in /var/lib/halogen/own-bases; a :fast id runs on <model>-fast), or when the agent
	// guard adds them. The note is written by halogen, so only plain "path=model" lines count.
	note, _ := r.readAsOwner(r.eng.state+"/own-bases", 1<<20)
	seen := map[string]bool{}
	var bases []string
	for _, l := range strings.Split(note, "\n") {
		l = baseFast.ReplaceAllString(l, "=${1}-fast")
		l = baseQad.ReplaceAllString(l, "=${1}")
		if baseLine.MatchString(l) && !seen[l] {
			seen[l] = true
			bases = append(bases, l)
		}
	}
	sort.Strings(bases)
	var guard []string
	switch strings.ToLower(lastIn(rendered, "HALOGEN_AGENT_GUARD")) {
	case "watch":
		guard = []string{"halogen-spotter-0.6b"}
	case "hold":
		guard = []string{"halogen-spotter-0.6b", "decider-4b"}
	}
	npuUsed := func(name string) string {
		if has(active, name) {
			return "yes"
		}
		var by []string
		for _, l := range bases {
			p, b, _ := strings.Cut(l, "=")
			if b == name && has(active, p) {
				by = append(by, path.Base(p))
			}
		}
		if len(by) > 0 {
			return "yes, for " + strings.Join(by, ", ")
		}
		if has(guard, name) {
			return "yes, agent guard"
		}
		return "no"
	}
	r.say("Your own checkpoints (/srv/models/decider, LFM and custom):")
	n := 0
	for _, kind := range modelKinds {
		// Halogen's container can write these folders, so a name is listed only when it is plain
		// (no terminal control codes reach your screen).
		for _, name := range r.ownModels(kind) {
			if n == 0 {
				fmt.Fprintf(r.out, "  %-28s %-8s %-8s %s\n", "NAME", "FOLDER", "SIZE", "IN USE")
			}
			dir := r.eng.models + "/" + kind + "/" + name
			fmt.Fprintf(r.out, "  %-28s %-8s %-8s %s\n", name, kind, r.duOf(dir, keepSize), used("/models/"+kind+"/"+name))
			n++
		}
	}
	if n == 0 {
		r.say("  None yet. Add one with: sudo halos model pull <Hugging Face repo>")
	}
	r.say("")
	r.say("Halogen's NPU models (/srv/models/npu):")
	names := r.ownerNames(r.eng.models+"/npu", "d", modelName)
	sort.Strings(names)
	if len(names) == 0 {
		r.say("  None downloaded yet.")
	} else {
		fmt.Fprintf(r.out, "  %-28s %s\n", "NAME", "IN USE")
		for _, name := range names {
			fmt.Fprintf(r.out, "  %-28s %s\n", name, npuUsed(name))
		}
	}
	r.say("")
	r.say("IN USE: listed in HALOGEN_NPU_MODELS (sudo halos config); for an NPU model also when one")
	r.say("of your checkpoints runs on it, or the agent guard adds it. Some models also load another's files.")
}

func (r *osRun) modelRemove(name string) {
	// Only a plain model name: anything else could reach outside the three folders.
	if !modelName.MatchString(name) || strings.HasPrefix(name, ".") {
		r.usage(2, "usage: halos model remove <name>, as sudo halos model list shows it")
	}
	// A link is skipped, as model-pull skips it: the folder you are asked about is the one that is
	// deleted, or nothing is.
	dir, kind := "", ""
	for _, k := range modelKinds {
		d := r.eng.models + "/" + k + "/" + name
		if r.ownerTest("-d", d, "-a", "!", "-L", d) {
			dir, kind = d, k
			break
		}
	}
	if dir == "" {
		r.fail("No model called %s. See: sudo halos model list", name)
	}
	if r.inUse("/models/" + kind + "/" + name) {
		r.fail("%s is in HALOGEN_NPU_MODELS. Take it out of /srv/configs/halogen.env first.", name)
	}
	r.askDelete(fmt.Sprintf("Delete %s (%s)?", dir, r.duOf(dir, keepSize)), "Run this in a terminal: it asks before deleting.")
	// As halogen, under the model's lock: not being pulled, still a plain folder (a link planted
	// by a container must not let root delete through it), and not added to HALOGEN_NPU_MODELS
	// while you were asked (#119). Only the folder you were asked about.
	if r.halogenRun(r.out, "/usr/libexec/halogen/model-pull", "--remove", kind, name) != nil {
		panic(osExit{1})
	}
	r.namesNow()
}
