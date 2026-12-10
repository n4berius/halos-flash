package main

// What the settings screens need from the machine, and the console's changes applied as one.
//
// halos settings --state prints, as JSON, what the old screen (settings-tui) gets in its state
// file, plus halogen.env and the saved settings: the console's Settings screen (halsetup.go)
// shows the Flash checkpoints, draft heads, NPU models and saved settings from it.
//
// halos settings --apply reads the console's changes as JSON on standard input (halosd's
// settings-save action passes them) and carries them out as the old screen's answer is carried
// out (applyChoices): halogen.env written back as halogen only if it still holds what the console
// read, saved settings, the checkpoint and draft heads through flash-checkpoint, then one restart.

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// setupState is what is on the machine, as plain names only (halogen and its containers write
// these folders).
type setupState struct {
	Running       bool              `json:"running"`
	Chosen        string            `json:"chosen"` // the checkpoint chosen (auto worked out)
	Saved         string            `json:"saved"`  // the choice as saved: auto when none
	Flash         []setupFlash      `json:"flash"`  // your own checkpoints under /srv/models/flash
	Listed        []setupListed     `json:"listed"` // halOS's list, and whether each is on disk as listed
	PullReady     bool              `json:"pull_ready"`
	PullTokenizer bool              `json:"pull_tokenizer"`
	Drafter       [][2]string       `json:"drafter"` // name, choice: the flash-drafter file's lines
	NPUDownloaded []string          `json:"npu_downloaded"`
	Own           []string          `json:"own"` // decider|LFM|custom/<name>
	Env           string            `json:"env,omitempty"`
	EnvSum        string            `json:"env_sha256,omitempty"`
	Profiles      map[string]string `json:"profiles,omitempty"` // name -> the saved file's text
}

type setupFlash struct {
	Name     string   `json:"name"`
	Verified string   `json:"verified"`
	Drafters []string `json:"drafters"`
	Family   string   `json:"family"`
}

type setupListed struct {
	Name  string `json:"name"`
	There bool   `json:"there"`
}

func (r *osRun) setupState() setupState {
	st := setupState{Chosen: r.chosenFlash(), Saved: r.flashRaw(), PullReady: true, PullTokenizer: true}
	st.Running = exec.Command("systemctl", "--user", "--machine=halogen@.host", "is-active", "--quiet", "halogen.service").Run() == nil
	r.checkSig()
	flashDir := r.eng.models + "/flash"
	for _, name := range withoutOfficial(r.ownerNames(flashDir, "d", plainName)) {
		v := r.flashInfo(name, "verified")
		if !plainName.MatchString(v) {
			v = "none"
		}
		info, _ := r.readAsOwner(flashDir+"/"+name+"/halos.info", 65536)
		f := setupFlash{Name: name, Verified: v, Family: r.flashFamily(name), Drafters: []string{}}
		for _, l := range strings.Split(info, "\n") {
			if d, ok := strings.CutPrefix(l, "drafter="); ok && plainName.MatchString(d) {
				f.Drafters = append(f.Drafters, d)
			}
		}
		st.Flash = append(st.Flash, f)
	}
	// The checkpoints halOS knows, whether each is on disk as listed, and whether one can be
	// downloaded now.
	st.PullReady = r.firstFetchDone()
	st.PullTokenizer = r.ownerTest("-f", r.eng.models+"/"+officialDir+"/tokenizer/tokenizer.json")
	for _, fam := range []string{"flash-next", "35b-a3b", "27b"} {
		for _, name := range r.listedNames(fam) {
			st.Listed = append(st.Listed, setupListed{name, r.listedThere(name)})
		}
	}
	drafters, _ := r.readAsOwner(r.eng.configs+"/flash-drafter", envLimit)
	for _, l := range strings.Split(drafters, "\n") {
		if drafterLine.MatchString(l) {
			n, v, _ := strings.Cut(l, "=")
			st.Drafter = append(st.Drafter, [2]string{n, v})
		}
	}
	st.NPUDownloaded = r.ownerNames(r.eng.models+"/npu", "d", plainName)
	for _, kind := range []string{"decider", "LFM", "custom"} {
		for _, n := range r.ownerNames(r.eng.models+"/"+kind, "d", plainName) {
			st.Own = append(st.Own, kind+"/"+n)
		}
	}
	return st
}

// text is the state file settings-tui reads.
func (st setupState) text() string {
	var b strings.Builder
	line := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	if st.Running {
		line("running yes")
	}
	line("flash-chosen %s", st.Chosen)
	for _, f := range st.Flash {
		var d []string
		for _, x := range f.Drafters {
			d = append(d, x+" ")
		}
		line("flash %s %s %s", f.Name, f.Verified, strings.Join(d, ""))
		switch f.Family {
		case "27b":
			line("flash-27b %s", f.Name)
		case "35b-a3b":
			line("flash-35b %s", f.Name)
		}
	}
	if !st.PullReady {
		line("flash-pull-ready no")
	}
	if !st.PullTokenizer {
		line("flash-pull-tokenizer no")
	}
	for _, l := range st.Listed {
		line("listed %s %s", l.Name, map[bool]string{true: "yes", false: "no"}[l.There])
	}
	for _, d := range st.Drafter {
		line("drafter %s=%s", d[0], d[1])
	}
	for _, n := range st.NPUDownloaded {
		line("npu-downloaded %s", n)
	}
	for _, n := range st.Own {
		line("own %s", n)
	}
	return b.String()
}

// settingsState (halos settings --state): the state, halogen.env and the saved settings as JSON.
func (r *osRun) settingsState() {
	envFile := r.eng.configs + "/halogen.env"
	st := r.setupState()
	env, ok := r.readOwnerPlain(envFile, envLimit)
	if !ok {
		r.fail("Could not read %s (not a plain file?)", envFile)
	}
	if len(env) > envLimit {
		r.fail("%s is larger than 1 MiB; edit it by hand.", envFile)
	}
	st.Env, st.EnvSum = string(env), sum(string(env))
	st.Profiles = map[string]string{}
	names := r.ownerNames(r.eng.configs+"/profiles", "f", profileFile, "-name", "*.env")
	sort.Strings(names)
	if len(names) > maxProfiles {
		names = names[:maxProfiles]
	}
	for _, pf := range names {
		if data, ok := r.readOwnerPlain(r.eng.configs+"/profiles/"+pf, profileLimit); ok && len(data) <= profileLimit {
			st.Profiles[strings.TrimSuffix(pf, ".env")] = string(data)
		}
	}
	b, err := json.Marshal(st)
	if err != nil {
		r.die("%v", err)
	}
	r.out.Write(append(b, '\n'))
}

// setupChanges is what the console asks halos settings --apply to do.
type setupChanges struct {
	EnvSum        string             `json:"env_sha256"`        // halogen.env as the console read it
	Set           map[string]*string `json:"set,omitempty"`     // option -> value; null comments it out
	Flash         string             `json:"flash,omitempty"`   // a checkpoint on disk, official or auto
	Drafter       map[string]string  `json:"drafter,omitempty"` // checkpoint -> official|off|official-r2|<file>
	ProfileSave   []string           `json:"profile_save,omitempty"`
	ProfileDelete []string           `json:"profile_delete,omitempty"`
	Restart       bool               `json:"restart"`
}

const changesLimit = 256 << 10

// parseChanges reads and checks the console's changes: plain names, options this edition takes,
// values their kinds accept. kinds and allowed come from the image; locked are halOS's fixed ones.
func parseChanges(raw []byte, allowed map[string]bool, locked map[string]string, kinds map[string]*Kind) (setupChanges, error) {
	var ch setupChanges
	if len(raw) > changesLimit {
		return ch, fmt.Errorf("the changes are larger than %d KiB", changesLimit>>10)
	}
	if err := json.Unmarshal(raw, &ch); err != nil {
		return ch, fmt.Errorf("the changes aren't readable: %v", err)
	}
	if len(ch.EnvSum) != 64 || strings.Trim(ch.EnvSum, "0123456789abcdef") != "" {
		return ch, fmt.Errorf("the changes don't say which halogen.env they were made on")
	}
	for k, v := range ch.Set {
		if !validName(k) || !strings.HasPrefix(k, "HALOGEN_") || !allowed[k] {
			return ch, fmt.Errorf("%s isn't an option this system passes to Halogen", cut(clean(k), 60))
		}
		if _, ok := locked[k]; ok {
			return ch, fmt.Errorf("%s is fixed by halOS (locked.env)", k)
		}
		if v != nil {
			if why := kinds[k].check(*v); why != "" {
				return ch, fmt.Errorf("%s: the value %s", k, why)
			}
			if k == "HALOGEN_NPU_MODELS" {
				for _, id := range strings.Split(*v, ",") {
					if !npuID.MatchString(strings.TrimSpace(id)) {
						return ch, fmt.Errorf("%q isn't an NPU model name", cut(clean(id), 60))
					}
				}
			}
		}
	}
	switch ch.Flash {
	case "", "official", "auto":
	default:
		if !plainName.MatchString(ch.Flash) || len(ch.Flash) > 255 || ch.Flash == "flash-next" || ch.Flash == "27b" || ch.Flash == "35b-a3b" {
			return ch, fmt.Errorf("%q isn't a checkpoint name", cut(clean(ch.Flash), 60))
		}
	}
	if len(ch.Drafter) > 256 {
		return ch, fmt.Errorf("too many draft head choices at once")
	}
	for n, v := range ch.Drafter {
		if !plainName.MatchString(n) || !plainName.MatchString(v) || n == "official" {
			return ch, fmt.Errorf("a draft head choice for %q isn't plain names", cut(clean(n), 60))
		}
	}
	if len(ch.ProfileSave)+len(ch.ProfileDelete) > maxProfiles {
		return ch, fmt.Errorf("too many saved settings at once")
	}
	for _, n := range append(append([]string{}, ch.ProfileSave...), ch.ProfileDelete...) {
		if !profileName.MatchString(n) {
			return ch, fmt.Errorf("%q isn't a name for saved settings", cut(clean(n), 60))
		}
	}
	return ch, nil
}

var npuID = regexp.MustCompile(`^[A-Za-z0-9/][A-Za-z0-9._:/-]*$`)

// summary names what the changes touch, never a value (the journal and the audit log).
func (ch setupChanges) summary() string {
	var p []string
	keys := make([]string, 0, len(ch.Set))
	for k := range ch.Set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	p = append(p, keys...)
	if ch.Flash != "" {
		p = append(p, "flash="+ch.Flash)
	}
	for n := range ch.Drafter {
		p = append(p, "drafter:"+n)
	}
	for _, n := range ch.ProfileSave {
		p = append(p, "save:"+n)
	}
	for _, n := range ch.ProfileDelete {
		p = append(p, "delete:"+n)
	}
	if ch.Restart {
		p = append(p, "restart")
	}
	sort.Strings(p[len(keys):])
	return cut(strings.Join(p, " "), 600)
}

// settingsApply (halos settings --apply): the console's changes, as one.
func (r *osRun) settingsApply() {
	raw, err := io.ReadAll(io.LimitReader(r.inFile, changesLimit+1))
	if err != nil {
		r.fail("Could not read the changes.")
	}
	allowed := map[string]bool{}
	if b, err := os.ReadFile(r.eng.allowed); err == nil {
		for _, n := range strings.Fields(string(b)) {
			allowed[n] = true
		}
	}
	lb, _ := os.ReadFile(r.eng.locked)
	locked, _, _ := envLines(string(lb))
	kb, _ := os.ReadFile(r.set.kinds)
	ch, err := parseChanges(raw, allowed, locked, parseKinds(string(kb)))
	if err != nil {
		r.fail("Nothing changed: %v.", err)
	}
	// Only checkpoints already on disk: a download (up to about 68 GB) would hold halosd for
	// hours. The console says how to download one first.
	if ch.Flash != "" && ch.Flash != "official" && ch.Flash != "auto" && r.flashInfo(ch.Flash, "repo") == "" {
		r.fail("Nothing changed: %s isn't downloaded. Download it first: sudo halos flash pull %s", ch.Flash, ch.Flash)
	}
	envFile := r.eng.configs + "/halogen.env"
	before, ok := r.readOwnerPlain(envFile, envLimit)
	if !ok || len(before) > envLimit {
		r.fail("Nothing changed: could not read %s (not a plain file, or larger than 1 MiB).", envFile)
	}
	if sum(string(before)) != ch.EnvSum {
		r.fail("Nothing changed: %s changed since the screen read it. Read the settings again (r) and make the changes again.", envFile)
	}
	tmp, err := os.MkdirTemp("", "halos-settings.")
	if err != nil {
		r.die("can't make a private folder: %v", err)
	}
	defer os.RemoveAll(tmp)
	r.noteSigs()
	after := string(before)
	keys := make([]string, 0, len(ch.Set))
	for k := range ch.Set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if v := ch.Set[k]; v == nil {
			after = editEnv(after, k, "", true)
		} else {
			after = editEnv(after, k, *v, false)
		}
	}
	if len(after) > envLimit {
		r.fail("Nothing changed: the new halogen.env would be larger than 1 MiB.")
	}
	if after != string(before) {
		if err := os.WriteFile(tmp+"/env.new", []byte(after), 0o600); err != nil {
			r.die("can't write %s: %v", tmp, err)
		}
	}
	var c strings.Builder
	flash := r.flashRaw() // the choice as saved (auto stays auto), as loading takes it back
	if ch.Flash != "" && ch.Flash != flash {
		fmt.Fprintf(&c, "flash %s\n", ch.Flash)
		flash = ch.Flash
	}
	names := make([]string, 0, len(ch.Drafter))
	for n := range ch.Drafter {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(&c, "drafter %s %s\n", n, ch.Drafter[n])
	}
	for _, n := range ch.ProfileDelete {
		fmt.Fprintf(&c, "profile-delete %s\n", n)
	}
	if len(ch.ProfileSave) > 0 {
		if err := os.Mkdir(tmp+"/profiles-out", 0o700); err != nil {
			r.die("can't make %s: %v", tmp, err)
		}
	}
	for _, n := range ch.ProfileSave {
		// The settings as they are after this save, as the old screen keeps them.
		text := fmt.Sprintf("# halOS saved settings %q: the console's Settings (or sudo halos settings), Saved settings, loads them.\n#halos flash=%s\n", n, flash) + after
		if len(text) > profileLimit {
			r.fail("Nothing changed: halogen.env is too large to keep as saved settings (64 KiB at most).")
		}
		if err := os.WriteFile(filepath.Join(tmp, "profiles-out", n+".env"), []byte(text), 0o600); err != nil {
			r.die("can't write %s: %v", tmp, err)
		}
		fmt.Fprintf(&c, "profile-save %s\n", n)
	}
	if ch.Restart {
		c.WriteString("restart yes\n")
	}
	if err := os.WriteFile(tmp+"/choices", []byte(c.String()), 0o600); err != nil {
		r.die("can't write %s: %v", tmp, err)
	}
	if after == string(before) && c.Len() == 0 {
		r.say("Nothing to change.")
		return
	}
	r.applyChoices(tmp, r.envSaver(before), false, true)
}
