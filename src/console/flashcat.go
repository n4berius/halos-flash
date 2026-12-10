package main

// halOS's list of the Flash checkpoints it knows (files/usr/share/halogen/flash-catalog) and the
// checkpoint families, as the old bash script read them, for the settings screen (settingscmd.go) and
// halos flash (flashcmd.go). A line-by-line port of the old script's listed, listed_repo, listed_names,
// listed_there, first_fetch_done, pull_blocked, pull_listed, flash_family and is_peonist.

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

// The catalog's columns: name, family, by, repository, revision, file, licence, access, GiB, about.
const (
	catName = iota
	catFamily
	catBy
	catRepo
	catRevision
	catFile
	catLicence
	catAccess
	catGiB
	catAbout
	catFields
)

var plainName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// catalog is the list's lines of exactly 10 tab-separated fields, comments left out.
func (r *osRun) catalog() [][]string {
	b, err := os.ReadFile(r.set.flashCatalog)
	if err != nil {
		return nil
	}
	var rows [][]string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "#") {
			continue
		}
		if f := strings.Split(l, "\t"); len(f) == catFields {
			rows = append(rows, f)
		}
	}
	return rows
}

// listed is the catalog's line for a name, or nil.
func (r *osRun) listed(name string) []string {
	for _, f := range r.catalog() {
		if f[catName] == name {
			return f
		}
	}
	return nil
}

func (r *osRun) listedField(name string, col int) string {
	if f := r.listed(name); f != nil {
		return f[col]
	}
	return ""
}

var repoChars = regexp.MustCompile(`[^A-Za-z0-9._/-]`)

// listedRepo is the repository a listed checkpoint comes from (release.env's for Peonist's pinned
// ones and the official files).
func (r *osRun) listedRepo(name string) string {
	repo := r.listedField(name, catRepo)
	switch repo {
	case "27b":
		repo = r.releaseValue("HALOGEN_27B_REPO")
	case "35b-a3b":
		repo = r.releaseValue("HALOGEN_35B_REPO")
	case "-":
		repo = r.releaseValue("HALOGEN_WEIGHTS_REPO")
	}
	return repoChars.ReplaceAllString(repo, "")
}

// listedNames are the plain names the catalog lists for a family, in its order.
func (r *osRun) listedNames(fam string) []string {
	var names []string
	for _, f := range r.catalog() {
		if f[catFamily] == fam && plainName.MatchString(f[catName]) {
			names = append(names, f[catName])
		}
	}
	return names
}

// ownerTest runs test(1) as halogen: whether one of halogen's files is there, as halogen sees it.
func (r *osRun) ownerTest(args ...string) bool {
	_, err := r.asOwner(nil, append([]string{"test"}, args...)...)
	return err == nil
}

// flashFamily is a checkpoint's family by what its verify recorded (model=); a pull from before
// that is Flash-Next.
func (r *osRun) flashFamily(name string) string {
	switch r.flashInfo(name, "model") {
	case "qwen3.8-27b":
		return "27b"
	case "qwen4-35b-a3b":
		return "35b-a3b"
	}
	return "flash-next"
}

func familyLabel(fam string) string {
	switch fam {
	case "27b":
		return "Qwen3.8-27B"
	case "35b-a3b":
		return "Qwen4-35B-A3B"
	}
	return "Qwen3.8-Flash-Next"
}

// isPeonist: one of your checkpoints is Peonist's own files (pulled from its repositories, not
// converted here), as render-config tells them apart for the model id.
func (r *osRun) isPeonist(name string) bool {
	return strings.HasPrefix(r.flashInfo(name, "repo"), "peonist-ai/") && r.flashInfo(name, "gguf") == "" &&
		r.flashInfo(name, "converted_with") == ""
}

// listedThere: a listed checkpoint is on disk, the official files or its folder pulled from the
// listed repository (Peonist's for flash pull 27b and 35b-a3b).
func (r *osRun) listedThere(name string) bool {
	switch repo := r.listedField(name, catRepo); repo {
	case "":
		return false
	case "-":
		return r.ownerTest("-f", r.eng.models+"/"+officialDir+"/"+officialFlash)
	case "27b", "35b-a3b":
		return r.flashInfo(name, "repo") != "" && r.isPeonist(name)
	default:
		return r.flashInfo(name, "repo") == repo
	}
}

// firstFetchDone: Halogen's first download has finished (a pull needs the pinned image, there
// after it, and it waits for first-boot setup).
func (r *osRun) firstFetchDone() bool {
	return !r.ownerTest("-e", r.eng.state+"/setup-pending") && r.ownerTest("-f", r.eng.state+"/fetch-stamp")
}

// pullBlocked says why a listed checkpoint can't be downloaded yet, or nothing.
func (r *osRun) pullBlocked(name string) string {
	if !r.firstFetchDone() {
		return "Halogen's first download hasn't finished yet (sudo halos fetch-logs)"
	}
	if r.listedField(name, catFamily) == "flash-next" && !r.ownerTest("-f", r.eng.models+"/"+officialDir+"/tokenizer/tokenizer.json") {
		return "it needs the official model's tokenizer, which Halogen's next start downloads"
	}
	return ""
}

// pullListed downloads a checkpoint from halOS's list as listed, after saying what it is and
// asking (unless --yes); then is what follows, in the question. Halogen keeps serving meanwhile;
// the pull checks every file and runs Halogen's verify. False when nothing was downloaded.
func (r *osRun) pullListed(name, then string) bool {
	f := r.listed(name)
	if f == nil {
		return false
	}
	by := f[catBy] + "'s"
	if f[catBy] == "Peonist" {
		by = "Peonist's"
	}
	r.say("%s isn't downloaded yet. It is %s %s checkpoint: %s.", name, by, familyLabel(f[catFamily]), f[catAbout])
	table := ""
	if f[catFamily] == "flash-next" || f[catFamily] == "35b-a3b" {
		table = ", plus its lookup table unless it is the official one"
	}
	r.say("Download: about %s GiB for the checkpoint%s, from https://huggingface.co/%s, under its licence (%s).", f[catGiB], table, r.listedRepo(name), f[catLicence])
	if f[catAccess] == "gated" {
		r.say("It is gated: its author must have let your Hugging Face account in, and halOS needs that account's token (sudo halos hf-token).")
	}
	if why := r.pullBlocked(name); why != "" {
		fmt.Fprintf(r.err, "It can't be downloaded now: %s.\n", why)
		return false
	}
	if f[catAccess] == "gated" && !r.ownerTest("-s", r.eng.configs+"/hf-token") {
		fmt.Fprintf(r.err, "No Hugging Face token is set. Ask for access on https://huggingface.co/%s, then: sudo halos hf-token\n", r.listedRepo(name))
		return false
	}
	if !r.yes {
		if !r.terminal() {
			fmt.Fprintln(r.err, "Nothing changed: add --yes to confirm without a terminal.")
			return false
		}
		fmt.Fprintf(r.err, "Download %s now (Halogen keeps serving meanwhile), %s? [y/N] ", name, then)
		if a, _ := r.readLine(); a != "y" && a != "Y" {
			r.say("Nothing changed.")
			return false
		}
	}
	s, _, ok := r.runPull("flash", []string{name}, false)
	if s.State == "running" { // Ctrl-C: the download goes on, the switch doesn't wait for it
		fmt.Fprintf(r.err, "Nothing was switched. Once it is done: sudo halos flash use %s\n", name)
		return false
	}
	if !ok {
		fmt.Fprintln(r.err, "The download didn't finish, so nothing was switched.")
		return false
	}
	r.namesNow()
	return true
}

// namesNow starts halos-status now, so tab completion's list of model names (/run/halos/
// model-names) has a new or removed name at once. Never waited for, and never an error.
func (r *osRun) namesNow() {
	exec.Command("systemctl", "start", "--no-block", "halos-status.service").Run()
}
