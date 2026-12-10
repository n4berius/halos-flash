package main

// Downloads as background jobs: halos flash pull and halos model pull no longer hold the terminal
// (or halosd, or the console) for the hours a checkpoint can take. Each pull is a transient
// service in halogen's own service manager, halos-pull-<id>.service, running the same helper as
// before (flash-checkpoint pull, model-pull) with the same locks, pins and hash checks; nothing
// about how a download is checked changes. halos only starts it, reads its state from systemd,
// its output from the journal, and stops it when asked.
//
//   - Root's record of each job is /run/halos-locks/pulls/<id>.json (in the GPU lock's folder,
//     which only root writes): what was asked, by whom, and whether it was stopped. A reboot ends
//     the jobs and the records together.
//   - The unit keeps its state after it ends (RemainAfterExit), so "done" and "failed" (with the
//     exit status) come from systemd, not from anything the helper prints. Ended jobs are listed
//     for a day, then forgotten.
//   - The output is read from the journal as data and cleaned: halogen's helper and its
//     containers write it.
//
// halos pulls lists them; halos pulls follow <id> shows one as it goes (Ctrl-C leaves it running);
// halos pulls stop <id> stops one. halosd's pull, pull-stop and pulls actions run these, and the
// console's Settings screen uses them.

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const pullsUsage = `  pulls [--json] | follow <id> | stop <id> [--yes]
                              the downloads running in the background (flash pull, model pull)
`

func init() { engineCommands["pulls"] = true }

var (
	pullIDRe = regexp.MustCompile(`^[0-9a-f]{8}$`)
	hfRepoRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9][A-Za-z0-9._-]*$`)
	soFarRe  = regexp.MustCompile(`^\s*([0-9][0-9.,]*[A-Za-z]{0,3})\s+so far$`)
	keyLine  = regexp.MustCompile(`^[a-z_]+=\S*$`)
)

const (
	pullKeep     = 24 * time.Hour // ended jobs are listed this long
	pullLines    = 12             // the last lines of each job in halos pulls --json
	pullOutLimit = 8 << 20        // the most of a job's journal read at once
)

// pullJob is root's record of one download.
type pullJob struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind"` // flash or npu
	Args    []string `json:"args"` // what the helper was given after pull
	By      string   `json:"by,omitempty"`
	Started int64    `json:"started"`
	Stopped bool     `json:"stopped,omitempty"` // halos pulls stop asked
	Ended   int64    `json:"ended,omitempty"`   // when halos first saw it ended
}

// pullStatus is a job as halos pulls --json says it.
type pullStatus struct {
	pullJob
	Target string   `json:"target"`
	State  string   `json:"state"` // running, stopping, done, failed, stopped, gone
	Exit   int      `json:"exit,omitempty"`
	SoFar  string   `json:"so_far,omitempty"`
	Result string   `json:"result,omitempty"` // the checkpoint's name (flash) or path (npu)
	Lines  []string `json:"lines,omitempty"`
}

func (j pullJob) unit() string { return "halos-pull-" + j.ID + ".service" }

func (j pullJob) target() string {
	for i := 0; i < len(j.Args); i++ {
		a := j.Args[i]
		if pullValueFlag[a] {
			i++ // its value
			continue
		}
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return ""
}

// The helpers' flags that take a value (flash-checkpoint pull, model-pull), and those that don't.
var pullValueFlag = map[string]bool{"--revision": true, "--as": true, "--file": true}
var pullBareFlag = map[string]bool{"--keep-gguf": true, "--qad": true}

// command is how the job was started, for the notes halos prints.
func (j pullJob) command() string {
	what := "flash pull"
	if j.Kind == "npu" {
		what = "model pull"
	}
	return "sudo halos " + what + " " + strings.Join(j.Args, " ")
}

func (s pullStatus) ended() bool {
	return s.State != "running" && s.State != "stopping" && s.State != "unknown"
}

func (r *osRun) pullsDir() string { return r.lockDir + "/pulls" }

// pullHelper is the program a kind of job runs, as halogen.
func pullHelper(kind string) []string {
	if kind == "npu" {
		return []string{"/usr/libexec/halogen/model-pull"}
	}
	return []string{"/usr/libexec/halogen/flash-checkpoint", "pull"}
}

func halogenUID() string {
	if u, err := user.Lookup("halogen"); err == nil {
		return u.Uid
	}
	return "970"
}

// readPullJobs reads root's records; anything that isn't one is skipped.
func (r *osRun) readPullJobs() []pullJob {
	ents, err := os.ReadDir(r.pullsDir())
	if err != nil {
		return nil
	}
	var jobs []pullJob
	for _, e := range ents {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !pullIDRe.MatchString(id) || !e.Type().IsRegular() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(r.pullsDir(), e.Name()))
		var j pullJob
		if err != nil || len(b) > 64<<10 || json.Unmarshal(b, &j) != nil || j.ID != id || (j.Kind != "flash" && j.Kind != "npu") {
			continue
		}
		jobs = append(jobs, j)
	}
	sort.Slice(jobs, func(a, b int) bool { return jobs[a].Started < jobs[b].Started })
	return jobs
}

func (r *osRun) writePullJob(j pullJob) error {
	b, _ := json.Marshal(j)
	t, err := os.CreateTemp(r.pullsDir(), ".job-")
	if err != nil {
		return err
	}
	if _, err := t.Write(b); err != nil || t.Close() != nil {
		os.Remove(t.Name())
		return errors.New("couldn't write the job's record")
	}
	return os.Rename(t.Name(), filepath.Join(r.pullsDir(), j.ID+".json"))
}

func (r *osRun) pullJob(id string) (pullJob, bool) {
	for _, j := range r.readPullJobs() {
		if j.ID == id {
			return j, true
		}
	}
	return pullJob{}, false
}

// unitState asks halogen's service manager about a job's unit: its state, and the exit status
// once it ended.
func (r *osRun) pullUnitState(j pullJob) (state string, exit int) {
	out, err := r.manager("show", j.unit(), "--property=LoadState,ActiveState,SubState,Result,ExecMainStatus").Output()
	p := map[string]string{}
	for _, l := range strings.Split(string(out), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok {
			p[k] = v
		}
	}
	exit, _ = strconv.Atoi(p["ExecMainStatus"])
	switch {
	case err != nil || p["LoadState"] == "":
		// The manager didn't answer (a unit it doesn't know still gets LoadState=not-found):
		// not known, and not ended.
		return "unknown", 0
	case p["LoadState"] == "not-found":
		if j.Stopped {
			return "stopped", 0
		}
		return "gone", 0 // removed meanwhile (reset-failed, or by hand): how it ended isn't known
	case p["ActiveState"] == "deactivating":
		return "stopping", 0
	case p["ActiveState"] == "activating" || p["ActiveState"] == "reloading" ||
		p["ActiveState"] == "active" && p["SubState"] != "exited":
		return "running", 0
	case j.Stopped:
		return "stopped", exit
	case p["ActiveState"] == "active" || p["Result"] == "success" && exit == 0:
		return "done", 0
	}
	if exit == 0 {
		exit = 1 // killed, or timed out: a failure all the same
	}
	return "failed", exit
}

// pullOutput reads a job's lines from the journal after a cursor (all of them with ""), cleaned;
// the cursor of the last line read comes back.
func (r *osRun) pullOutput(j pullJob, cursor string) ([]string, string) {
	args := []string{"--no-pager", "-q", "-o", "json", "_UID=" + halogenUID(), "_SYSTEMD_USER_UNIT=" + j.unit()}
	if cursor != "" {
		args = append(args, "--after-cursor="+cursor)
	}
	cmd := exec.Command("journalctl", args...)
	pr, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil, cursor
	}
	var lines []string
	rd := bufio.NewReaderSize(io.LimitReader(pr, pullOutLimit), 64<<10)
	for {
		raw, err := readLongLine(rd, 4<<20) // a line past the cap is skipped, not the rest
		if err != nil {
			break
		}
		if raw == nil {
			continue
		}
		var e struct {
			Cursor  string `json:"__CURSOR"`
			Message any    `json:"MESSAGE"`
		}
		if json.Unmarshal(raw, &e) != nil {
			continue
		}
		if e.Cursor != "" {
			cursor = e.Cursor
		}
		msg := ""
		switch m := e.Message.(type) {
		case string:
			msg = m
		case []any: // a line that isn't text: journald keeps its bytes
			b := make([]byte, 0, len(m))
			for _, x := range m {
				if f, ok := x.(float64); ok && f >= 0 && f < 256 {
					b = append(b, byte(f))
				}
			}
			msg = string(b)
		}
		for _, l := range strings.Split(strings.TrimRight(cleanText(msg), "\n"), "\n") {
			lines = append(lines, cut(l, 400))
		}
	}
	cmd.Process.Kill()
	cmd.Wait()
	return lines, cursor
}

// readLongLine reads one line; a line longer than max comes back nil (skipped). err only at
// the end of the input.
func readLongLine(rd *bufio.Reader, max int) ([]byte, error) {
	var b []byte
	over := false
	for {
		part, isPrefix, err := rd.ReadLine()
		if err != nil {
			if len(b) > 0 && !over {
				return b, nil
			}
			return nil, err
		}
		if !over {
			b = append(b, part...)
			if len(b) > max {
				over, b = true, nil
			}
		}
		if !isPrefix {
			if over {
				return nil, nil
			}
			if b == nil {
				b = []byte{}
			}
			return b, nil
		}
	}
}

// pullStatusOf is a job's state with what its output says.
func (r *osRun) pullStatusOf(j pullJob, lines []string) pullStatus {
	s := pullStatus{pullJob: j, Target: j.target()}
	s.State, s.Exit = r.pullUnitState(j)
	if j.Stopped && !s.ended() {
		s.State = "stopping"
	}
	key := "name"
	if j.Kind == "npu" {
		key = "path"
	}
	for _, l := range lines {
		if m := soFarRe.FindStringSubmatch(l); m != nil {
			s.SoFar = m[1]
		}
		if v, ok := strings.CutPrefix(l, key+"="); ok && (j.Kind == "flash" && plainName.MatchString(v) || j.Kind == "npu" && modelPath.MatchString(v)) {
			s.Result = v
		}
	}
	if s.State != "done" && j.Kind == "flash" {
		s.Result = "" // a name= line comes before the checks finish
	}
	var shown []string
	for _, l := range lines {
		if strings.TrimSpace(l) != "" && !keyLine.MatchString(l) { // name=, path=, fast=1: for halos, not people
			shown = append(shown, l)
		}
	}
	if len(shown) > pullLines {
		shown = shown[len(shown)-pullLines:]
	}
	s.Lines = shown
	return s
}

// pullStatuses: every job, running ones first; ended ones older than a day are forgotten (their
// unit too).
func (r *osRun) pullStatuses() []pullStatus {
	var out []pullStatus
	now := time.Now().Unix()
	for _, j := range r.readPullJobs() {
		lines, _ := r.pullOutput(j, "")
		s := r.pullStatusOf(j, lines)
		if s.ended() {
			if j.Ended == 0 {
				if fresh, ok := r.pullJob(j.ID); ok { // a stop may have been written meanwhile
					j = fresh
					s = r.pullStatusOf(j, lines)
				}
				if j.Ended == 0 && s.ended() {
					j.Ended = now
					s.Ended = now
					r.writePullJob(j)
				}
			}
			if now-j.Ended > int64(pullKeep/time.Second) {
				r.forgetPull(j)
				continue
			}
		}
		out = append(out, s)
	}
	sort.SliceStable(out, func(a, b int) bool { return !out[a].ended() && out[b].ended() })
	return out
}

// forgetPull drops an ended job: its unit (kept by RemainAfterExit) and its record.
func (r *osRun) forgetPull(j pullJob) {
	r.manager("stop", j.unit()).Run()
	r.manager("reset-failed", j.unit()).Run()
	os.Remove(filepath.Join(r.pullsDir(), j.ID+".json"))
}

// startPull starts a download in halogen's service manager and keeps root's record of it. A
// running job for the same thing is refused (the helper's own lock would refuse it too, later).
func (r *osRun) startPull(kind string, args []string) pullJob {
	r.lockFolder()
	if err := os.MkdirAll(r.pullsDir(), 0o700); err != nil {
		r.die("can't make %s: %v", r.pullsDir(), err)
	}
	if fi, err := os.Lstat(r.pullsDir()); err != nil || !fi.IsDir() {
		r.die("%s isn't a folder", r.pullsDir())
	}
	j := pullJob{Kind: kind, Args: args, Started: time.Now().Unix()}
	for _, s := range r.pullStatuses() {
		if !s.ended() && s.Kind == kind && s.Target == j.target() {
			fmt.Fprintf(r.err, "%s is downloading already (job %s). Follow it: sudo halos pulls follow %s\n", j.target(), s.ID, s.ID)
			panic(osExit{75})
		}
	}
	if u := os.Getenv("SUDO_USER"); userRe.MatchString(u) {
		j.By = u
	}
	b := make([]byte, 4)
	for {
		rand.Read(b)
		j.ID = hex.EncodeToString(b)
		if _, err := os.Lstat(filepath.Join(r.pullsDir(), j.ID+".json")); errors.Is(err, os.ErrNotExist) {
			break
		}
	}
	if err := r.writePullJob(j); err != nil {
		r.die("%v", err)
	}
	desc := "halOS download: " + kind + " " + cut(clean(j.target()), 120)
	run := append([]string{"--machine=halogen@.host", "--user", "--unit=" + strings.TrimSuffix(j.unit(), ".service"),
		"--description=" + desc, "--quiet",
		// The unit stays after its helper ends, so its exit status can be read (forgetPull removes it).
		"--property=RemainAfterExit=yes",
		// Stopping: the helper's traps remove its container, then systemd kills what's left.
		"--property=TimeoutStopSec=90",
		// A download that never ends is stopped after a day.
		"--property=RuntimeMaxSec=1d"}, pullHelper(kind)...)
	cmd := exec.Command("systemd-run", append(run, args...)...)
	var errb strings.Builder
	cmd.Stderr = &limited{w: &errb, n: 4096}
	if err := cmd.Run(); err != nil {
		os.Remove(filepath.Join(r.pullsDir(), j.ID+".json"))
		r.fail("The download couldn't be started in halogen's service manager: %s", cut(clean(strings.TrimSpace(errb.String())), 300))
	}
	return j
}

// followPull prints a job's output as it comes until it ends. A signal (Ctrl-C, a closed
// terminal) leaves the job running: followPull then says how to come back and returns false.
func (r *osRun) followPull(j pullJob) (pullStatus, []string, bool) {
	return r.followPullWith(j, pullSigs())
}

// pullSigs notes the signals that end the following (not the job). Taken before a job starts,
// so a Ctrl-C while it starts doesn't kill halos with the job half-told.
func pullSigs() chan os.Signal {
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGPIPE)
	return sigs
}

func (r *osRun) followPullWith(j pullJob, sigs chan os.Signal) (pullStatus, []string, bool) {
	defer signal.Stop(sigs)
	detached := func(s os.Signal) (pullStatus, []string, bool) {
		if s != syscall.SIGPIPE {
			fmt.Fprintf(r.err, "\nThe download goes on in the background (job %s). Follow it: sudo halos pulls follow %s  Stop it: sudo halos pulls stop %s\n", j.ID, j.ID, j.ID)
		}
		return pullStatus{pullJob: j, State: "running"}, nil, false
	}
	nap := time.Second
	if n, err := strconv.Atoi(os.Getenv("HALOS_PULL_POLL_MS")); err == nil && n >= 0 && os.Getenv("SUDO_COMMAND") == "" {
		nap = time.Duration(n) * time.Millisecond
	}
	var all []string
	cursor := ""
	for {
		lines, cur := r.pullOutput(j, cursor)
		cursor = cur
		r.showPullLines(lines)
		all = append(all, lines...)
		if len(all) > 4000 {
			all = all[len(all)-4000:]
		}
		st, _ := r.pullUnitState(j)
		select { // a Ctrl-C also reaches the commands just run: their answer means nothing then
		case s := <-sigs:
			return detached(s)
		default:
		}
		if st != "running" && st != "stopping" && st != "unknown" {
			// What came between the read and the end. journald reads the unit's output on its
			// own time, so the last lines (name=, path=) may come a moment after the exit.
			exec.Command("journalctl", "--sync").Run()
			key := "name="
			if j.Kind == "npu" {
				key = "path="
			}
			for try := 0; ; try++ {
				lines, cur := r.pullOutput(j, cursor)
				cursor = cur
				r.showPullLines(lines)
				all = append(all, lines...)
				if st != "done" || try >= 10 || hasPrefixLine(all, key) {
					break
				}
				time.Sleep(200 * time.Millisecond)
			}
			if fresh, ok := r.pullJob(j.ID); ok {
				j = fresh
			}
			return r.pullStatusOf(j, all), all, true
		}
		select {
		case s := <-sigs:
			return detached(s)
		case <-time.After(nap):
		}
	}
}

func hasPrefixLine(lines []string, prefix string) bool {
	for _, l := range lines {
		if strings.HasPrefix(l, prefix) {
			return true
		}
	}
	return false
}

// pullArgsOK: one target and only the helper's own flags, each with its value, so a typo is
// a usage error here, not a background job that only prints its usage.
func pullArgsOK(kind string, args []string) bool {
	target := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case pullValueFlag[a]:
			if a == "--file" && kind != "flash" || i+1 >= len(args) || args[i+1] == "" || strings.HasPrefix(args[i+1], "-") {
				return false
			}
			i++
		case a == "--keep-gguf" && kind == "flash", a == "--qad" && kind == "npu":
		case strings.HasPrefix(a, "-") || target != "":
			return false
		default:
			target = a
		}
	}
	return hfRepoRe.MatchString(target) || kind == "flash" && plainName.MatchString(target)
}

// showPullLines prints a job's lines for people: name=, path= and fast=1 are for halos.
func (r *osRun) showPullLines(lines []string) {
	for _, l := range lines {
		if !keyLine.MatchString(l) {
			fmt.Fprintln(r.err, l)
		}
	}
}

// endNote says how a followed job ended.
func (r *osRun) endNote(s pullStatus) {
	switch s.State {
	case "stopped":
		fmt.Fprintln(r.err, "The download was stopped. What it had downloaded is kept for the next try of the same pull.")
	case "gone":
		fmt.Fprintln(r.err, "The download's job is gone (removed, or the machine restarted); how it ended isn't known.")
	case "failed":
		fmt.Fprintf(r.err, "The download failed (exit %d).\n", s.Exit)
	}
}

// pullsCmd: halos pulls [--json] | follow <id> | stop <id> [--yes].
func (r *osRun) pullsCmd(words []string) {
	args := r.splitYes(words)
	sub := ""
	if len(args) > 0 {
		sub = args[0]
	}
	switch {
	case len(args) == 0 || sub == "--json" && len(args) == 1:
		r.pullsList(sub == "--json")
	case (sub == "follow" || sub == "stop") && len(args) == 2 && pullIDRe.MatchString(args[1]):
		j, ok := r.pullJob(args[1])
		if !ok {
			r.fail("No download job %s (ended jobs are kept for a day, and none after a restart): sudo halos pulls", args[1])
		}
		if sub == "stop" {
			r.pullStop(j)
			return
		}
		s, _, ended := r.followPull(j)
		if !ended {
			return
		}
		r.endNote(s)
		if s.State == "done" {
			r.say("Done: %s", s.Result)
			if j.Kind == "flash" && s.Result != "" {
				r.say("To serve it: sudo halos flash use %s", s.Result)
			}
			if j.Kind == "npu" && s.Result != "" {
				r.say("To serve it, add %s to HALOGEN_NPU_MODELS (the console's Settings, NPU models).", s.Result)
			}
			return
		}
		panic(osExit{1})
	default:
		r.usage(2, "usage: halos pulls [--json] | follow <id> | stop <id> [--yes]")
	}
}

func (r *osRun) pullsList(asJSON bool) {
	st := r.pullStatuses()
	if asJSON {
		if st == nil {
			st = []pullStatus{}
		}
		b, _ := json.Marshal(st)
		r.out.Write(append(b, '\n'))
		return
	}
	if len(st) == 0 {
		r.say("No downloads now or in the last day. Start one: sudo halos flash pull <name> or sudo halos model pull <repo>")
		return
	}
	r.say("%-9s %-6s %-34s %-9s %-8s %s", "JOB", "KIND", "WHAT", "STATE", "SO FAR", "STARTED")
	for _, s := range st {
		state := s.State
		if s.State == "failed" {
			state = fmt.Sprintf("failed %d", s.Exit)
		}
		r.say("%-9s %-6s %-34s %-9s %-8s %s", s.ID, s.Kind, cut(s.Target, 34), state, s.SoFar,
			time.Unix(s.Started, 0).Format("Jan 2 15:04"))
	}
	r.say("")
	r.say("Follow one: sudo halos pulls follow <job>   Stop one: sudo halos pulls stop <job>")
}

// pullStop stops a running job, after asking unless --yes.
func (r *osRun) pullStop(j pullJob) {
	if st, _ := r.pullUnitState(j); st != "running" && st != "stopping" && st != "unknown" {
		r.say("Job %s isn't running (%s).", j.ID, st)
		return
	}
	if !r.yes {
		if !r.terminal() {
			r.fail("Nothing changed: add --yes to stop it without a terminal.")
		}
		fmt.Fprintf(r.err, "Stop the download of %s (job %s)? [y/N] ", j.target(), j.ID)
		if a, _ := r.readLine(); a != "y" && a != "Y" {
			r.say("Nothing changed.")
			return
		}
	}
	j.Stopped = true
	if err := r.writePullJob(j); err != nil {
		r.die("%v", err)
	}
	cmd := r.manager("stop", j.unit())
	var errb strings.Builder
	cmd.Stderr = &limited{w: &errb, n: 4096}
	if r.wait(cmd) != nil {
		r.fail("Couldn't stop it: %s", cut(clean(strings.TrimSpace(errb.String())), 200))
	}
	r.say("Stopped the download of %s. What it had downloaded is kept for the next try of the same pull.", j.target())
}

// pullArgs takes --detach out of a pull's words.
func pullArgs(words []string) (args []string, detach bool) {
	for _, w := range words {
		if w == "--detach" {
			detach = true
		} else {
			args = append(args, w)
		}
	}
	return args, detach
}

// runPull starts a job and, unless detached, follows it. ok: it ended and succeeded; the output
// comes back for what follows (name=, path=, fast=1, qad=1).
func (r *osRun) runPull(kind string, args []string, detach bool) (s pullStatus, out string, ok bool) {
	if !pullArgsOK(kind, args) {
		if kind == "npu" {
			r.usage(2, "usage: halos model pull <hf-repo, such as LiquidAI/LFM3-1.7B> [--revision <rev>] [--as <name>] [--qad] [--detach]")
		}
		r.usage(2, "usage: halos flash pull <hf-repo>|27b|35b-a3b|<listed name> [--revision <rev>] [--as <name>] [--file <checkpoint.hgn|build.gguf>] [--keep-gguf] [--detach]")
	}
	var sigs chan os.Signal
	if !detach {
		sigs = pullSigs()
	}
	j := r.startPull(kind, args)
	if detach {
		r.say("Downloading %s in the background (job %s); Halogen keeps serving.", j.target(), j.ID)
		r.say("Follow it: sudo halos pulls follow %s   Stop it: sudo halos pulls stop %s", j.ID, j.ID)
		r.say("job=%s", j.ID)
		return pullStatus{pullJob: j, State: "running"}, "", false
	}
	fmt.Fprintf(r.err, "Downloading in the background as job %s; Ctrl-C leaves it running.\n", j.ID)
	s, lines, ended := r.followPullWith(j, sigs)
	if !ended {
		return s, "", false
	}
	r.endNote(s)
	return s, strings.Join(lines, "\n") + "\n", s.State == "done"
}
