package main

// sudo halos preview: Halogen's preview images (owner's choice, 2026-12-13). Peonist ships some
// models as separate image tags beside the regular release: Inkling-2-Mini (0.20.7-inkling-preview)
// and Flint (0.21.0-flint-preview). versions.env pins both by digest. A preview is on while root's
// choice (/etc/halos/preview, the weights' name) and root's Quadlet drop-in (40-preview.conf,
// Image=<the preview image>) are both there; render-config then gives Halogen the preview's weights
// in /srv/models/preview/<name> and only the API's own settings from halogen.env. The weights are
// downloaded and checked as halogen by preview-pull, from preview-catalog(.sums).

import (
	"fmt"
	"os"
	"strings"
)

const previewUsage = `  preview [list | pull <name> [--detach] | use <name> | off | remove <name>] [--yes]
                              Halogen's preview images: Inkling-2-Mini and Flint
`

func init() { engineCommands["preview"] = true }

const (
	previewChoiceFile = "/etc/halos/preview"
	previewDropFile   = "/etc/containers/systemd/users/970/halogen.container.d/40-preview.conf"
	previewCatalogUsr = "/usr/share/halogen/preview-catalog"
	previewHelper     = "/usr/libexec/halogen/preview-pull"
)

// previewEntry is one line of preview-catalog.
type previewEntry struct {
	Name, Model, By, Repo, Rev, Licence, Access, GiB, About string
}

// previewCatalog reads the list of preview weights; lines that aren't nine plain fields are skipped.
func (r *osRun) previewCatalog() []previewEntry {
	return parsePreviewCatalog(readUsr(r.feat.previewCatalog))
}

func parsePreviewCatalog(text string) []previewEntry {
	var out []previewEntry
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "#") {
			continue
		}
		f := strings.Split(l, "\t")
		if len(f) != 9 || !plainName.MatchString(f[0]) || (f[1] != "inkling" && f[1] != "flint") {
			continue
		}
		for i := range f {
			f[i] = printable(f[i])
		}
		out = append(out, previewEntry{f[0], f[1], f[2], f[3], f[4], f[5], f[6], f[7], f[8]})
	}
	return out
}

func (r *osRun) previewEntry(name string) (previewEntry, bool) {
	for _, e := range r.previewCatalog() {
		if e.Name == name {
			return e, true
		}
	}
	return previewEntry{}, false
}

// previewImage is the pinned image a model's preview runs, from the release file.
func (r *osRun) previewImage(model string) string {
	key := map[string]string{"inkling": "HALOGEN_INKLING_IMAGE", "flint": "HALOGEN_FLINT_IMAGE"}[model]
	if key == "" {
		return ""
	}
	img := strings.Trim(r.releaseValue(key), `"'`)
	if !strings.HasPrefix(img, "ghcr.io/peonist-ai/halogen-flash-server@sha256:") || strings.ContainsAny(img, " \t\n") {
		return ""
	}
	return img
}

// previewModelName is how people know a model.
func previewModelName(model string) string {
	if model == "flint" {
		return "Flint"
	}
	return "Inkling-2-Mini"
}

// previewNow is render-config's answer: the preview served (name, model, ready) or "off"; bad when
// the choice and the drop-in don't fit together.
func (r *osRun) previewNow() (name, model string, ready, bad bool) {
	out, err := r.halogenOut("/usr/libexec/halogen/render-config", "--preview")
	if err != nil {
		return "", "", false, true
	}
	f := strings.Fields(lastLine(out))
	if len(f) == 3 && plainName.MatchString(f[0]) {
		return f[0], f[1], f[2] == "ready", false
	}
	return "", "", false, false
}

// previewPulled is whether a preview's weights passed preview-pull's check at the listed commit, as
// halogen sees its halos.info.
func (r *osRun) previewPulled(e previewEntry) bool {
	dir := r.eng.models + "/preview/" + e.Name
	if r.ownerTest("-L", r.eng.models+"/preview") || r.ownerTest("-L", dir) {
		return false
	}
	info, ok := r.readAsOwner(dir+"/halos.info", 1<<16)
	return ok && lastIn(info, "verified") == "pass" && lastIn(info, "commit") == e.Rev && lastIn(info, "model") == e.Model
}

func (r *osRun) previewCmd(words []string) {
	args := r.splitYes(words)
	sub := "list"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	one := func(usage string) string {
		if len(args) != 1 || !plainName.MatchString(args[0]) {
			r.usage(2, usage)
		}
		return args[0]
	}
	switch sub {
	case "list":
		if len(args) > 0 {
			r.usage(2, "usage: halos preview [list]")
		}
		r.previewList()
	case "pull":
		r.previewPull(args)
	case "use":
		r.previewUse(one("usage: halos preview use <name> [--yes]"))
	case "off":
		if len(args) > 0 {
			r.usage(2, "usage: halos preview off [--yes]")
		}
		r.previewOff()
	case "remove":
		r.previewRemove(one("usage: halos preview remove <name> [--yes]"))
	default:
		r.usage(2, "usage: halos preview [list | pull <name> [--detach] | use <name> | off | remove <name>] [--yes]")
	}
}

func (r *osRun) previewList() {
	name, model, ready, bad := r.previewNow()
	switch {
	case bad:
		r.say("Preview: the switch is half done or out of date, so Halogen can't start: sudo halos preview off (or use <name> again)")
	case name == "":
		r.say("Preview: off. Halogen serves its regular models (sudo halos flash list).")
	case !ready:
		r.say("Preview: %s (%s), but its weights aren't downloaded and checked: sudo halos preview pull %s", name, previewModelName(model), name)
	default:
		r.say("Preview: Halogen serves %s (%s). Back to the regular models: sudo halos preview off", name, previewModelName(model))
	}
	r.say("")
	for _, m := range []string{"inkling", "flint"} {
		r.say("%s:", previewModelName(m))
		for _, e := range r.previewCatalog() {
			if e.Model != m {
				continue
			}
			mark := "  "
			if e.Name == name {
				mark = "* "
			}
			state := "not downloaded"
			if r.previewPulled(e) {
				state = "downloaded"
			}
			gated := ""
			if e.Access == "gated" {
				gated = ", gated"
			}
			r.say("%s%-30s %s GiB, %s, %s%s: %s", mark, e.Name, e.GiB, state, e.Licence, gated, e.About)
			r.say("    by %s: https://huggingface.co/%s", e.By, e.Repo)
		}
	}
	r.say("")
	r.say("A preview is Peonist's test build of another model, beside the regular release. While one serves,")
	r.say("NPU models, the agent guard and the prompt cache on disk are off, and only the API's own settings")
	r.say("from halogen.env apply. Inkling-2-Mini answers only /v1/chat/completions and /v1/models.")
	r.say("Download: sudo halos preview pull <name>   Serve: sudo halos preview use <name>")
}

func (r *osRun) previewPull(words []string) {
	args, detach := pullArgs(words)
	if len(args) != 1 || !plainName.MatchString(args[0]) {
		r.usage(2, "usage: halos preview pull <name> [--detach]   (the names: sudo halos preview list)")
	}
	if _, ok := r.previewEntry(args[0]); !ok {
		r.fail("No preview called %s. The list: sudo halos preview list", args[0])
	}
	s, out, ok := r.runPull("preview", args, detach)
	if detach {
		return
	}
	if s.State == "running" {
		panic(osExit{130})
	}
	if !ok || !plainName.MatchString(lastIn(out, "name")) {
		panic(osExit{1})
	}
}

// previewUse writes the choice, then the drop-in; off removes them the other way round. So a
// drop-in never stands without its choice, which render-config refuses.
func (r *osRun) previewUse(name string) {
	e, ok := r.previewEntry(name)
	if !ok {
		r.fail("No preview called %s. The list: sudo halos preview list", name)
	}
	img := r.previewImage(e.Model)
	if img == "" {
		r.fail("This release names no %s preview image.", previewModelName(e.Model))
	}
	if !r.previewPulled(e) {
		r.fail("%s isn't downloaded and checked yet: sudo halos preview pull %s", name, name)
	}
	if cur, _, ready, bad := r.previewNow(); !bad && cur == name && ready && strings.Contains(r.generated(), " "+img) {
		r.say("Halogen already serves %s.", name)
		return
	}
	note := ""
	if e.Model == "inkling" {
		note = " Inkling-2-Mini comes under Apache-2.0 and Thinking Machines Lab's Acceptable Use Policy (https://thinkingmachines.ai/model-acceptable-use-policy/): if other people use it, tell them they talk to an AI system and what it can't do."
	}
	r.askYes(fmt.Sprintf("Serve the preview %s (%s, by %s) instead of the regular models? NPU models, the agent guard and the prompt cache on disk are off while it serves.%s Halogen restarts.", name, previewModelName(e.Model), e.By, note))
	r.gpuLock("")
	r.writeDropin(r.feat.previewChoice, name)
	r.writeDropin(r.feat.previewDrop, "# Written by sudo halos preview use; removed by preview off.", "[Container]", "Image="+img)
	undo := func(why string) {
		os.Remove(r.feat.previewDrop)
		os.Remove(r.feat.previewChoice)
		r.managerOK("daemon-reload")
		r.fail("%s; the preview is off again. See: sudo halos selftest", why)
	}
	if !r.managerSays("daemon-reload") {
		undo("halogen's service manager didn't reload")
	}
	if !strings.Contains(r.generated(), " "+img) {
		undo("Halogen's service doesn't name the preview image after the reload")
	}
	if r.managerActive("halogen.service", func(s string) {
		fmt.Fprintf(r.err, "Couldn't ask halogen's service manager whether Halogen runs (%s); the preview applies at the next start: sudo halos restart\n", s)
	}) {
		r.startHalogen("restart")
		r.say("Done; Halogen restarted on the preview %s. Its log: sudo halos logs", name)
	} else {
		r.say("Done; Halogen serves the preview %s when it next starts (sudo halos start).", name)
	}
}

func (r *osRun) previewOff() {
	_, err := os.Lstat(r.feat.previewDrop)
	dropThere := err == nil
	if _, err := os.Lstat(r.feat.previewChoice); !dropThere && err != nil {
		r.say("No preview is on: Halogen serves its regular models.")
		return
	}
	r.askYes("Go back to the regular models? Halogen restarts.")
	r.gpuLock("")
	if err := os.Remove(r.feat.previewDrop); err != nil && !os.IsNotExist(err) {
		r.die("can't remove %s: %v", r.feat.previewDrop, err)
	}
	if !r.managerSays("daemon-reload") {
		r.fail("halogen's service manager didn't reload; see: sudo halos selftest")
	}
	if img := strings.Trim(r.releaseValue("HALOGEN_IMAGE"), `"'`); img != "" && !strings.Contains(r.generated(), " "+img) {
		r.fail("Halogen's service doesn't name the regular image after the reload; see: sudo halos selftest")
	}
	if err := os.Remove(r.feat.previewChoice); err != nil && !os.IsNotExist(err) {
		r.die("can't remove %s: %v", r.feat.previewChoice, err)
	}
	if dropThere && r.managerActive("halogen.service", func(s string) {
		fmt.Fprintf(r.err, "Couldn't ask halogen's service manager whether Halogen runs (%s); restart it yourself: sudo halos restart\n", s)
	}) {
		r.startHalogen("restart")
		r.say("Done; Halogen restarted on its regular models.")
	} else {
		r.say("Done; Halogen serves its regular models when it next starts (sudo halos start).")
	}
}

func (r *osRun) previewRemove(name string) {
	if _, ok := r.previewEntry(name); !ok {
		r.fail("No preview called %s. The list: sudo halos preview list", name)
	}
	dir := r.eng.models + "/preview/" + name
	if !r.ownerTest("-d", dir) {
		r.fail("%s isn't downloaded.", name)
	}
	if cur, _, _, _ := r.previewNow(); cur == name {
		r.fail("Halogen serves %s. First: sudo halos preview off", name)
	}
	r.askDelete(fmt.Sprintf("Delete %s (%s)?", dir, r.duOf(dir, keepSize)), "Nothing changed: add --yes to confirm without a terminal.")
	// As halogen, under the preview's lock, which checks again.
	if r.halogenRun(r.out, previewHelper, "remove", name) != nil {
		panic(osExit{1})
	}
}
