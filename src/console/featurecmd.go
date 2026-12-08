package main

// Halogen's optional features that were halogenctl's (group 6 of the Go rewrite): request
// records, the prompt cache on disk, web search, and the benchmarks. A line-by-line port of
// files/usr/bin/halogenctl; halogenctl hands these over to halos. As there, root writes only its
// own Quadlet drop-ins and files under /etc; Halogen's files are read and written as halogen,
// its user units are driven through halogen's own service manager (over its private socket), and
// Halogen's tools run as halogen with their output cleaned.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const featureUsage = `  records [stats | on | off | prune <option> [--yes]]
                              Halogen's request records (one line per request)
  cache [status | on | off | clear] [--yes]
                              the prompt cache on disk
  web-search [status | bundled | external <url> | off | restart | edit] [--yes]
                              Halogen's web_search tool, through SearXNG
  bench [--quick] | bench tools [--quick]
                              speed, or tool calls, of the running server
`

// featureCommands join engineCommands (main.go hands them all to engineMain).
var featureCommands = []string{"records", "cache", "web-search", "bench"}

func init() {
	for _, c := range featureCommands {
		engineCommands[c] = true
	}
}

// featureEnv is where these commands look; test hooks as halogenctl's, ignored under sudo.
type featureEnv struct {
	recordsDrop, logs, apiPort, cacheOff, searchConf, searchPort string
	searchWait                                                   int
	fetchAsRoot                                                  bool
}

func featureHooks(hook func(string, string) string) featureEnv {
	f := featureEnv{
		recordsDrop: hook("HALOGEN_RECORDS_DROPIN", "/etc/containers/systemd/users/970/halogen.container.d/20-records.conf"),
		logs:        hook("HALOGEN_LOGS_DIR", "/srv/logs") + "/halogen",
		apiPort:     hook("HALOS_API_LOCAL_PORT", "18731"),
		cacheOff:    hook("HALOGEN_CACHE_OFF_DROPIN", "/etc/containers/systemd/users/halogen.container.d/15-prompt-cache.conf"),
		searchConf:  hook("HALOS_SEARCH_CONF", "/etc/halos/web-search.env"),
		searchPort:  hook("HALOS_SEARCH_LOCAL_PORT", "18730"),
		searchWait:  60,
		fetchAsRoot: hook("HALOS_FETCH_AS_ROOT", "") != "",
	}
	if n, err := strconv.Atoi(hook("HALOS_SEARCH_WAIT", "")); err == nil && n > 0 {
		f.searchWait = n
	}
	return f
}

// splitYes takes --yes out of the words.
func (r *osRun) splitYes(words []string) []string {
	var args []string
	for _, w := range words {
		if w == "--yes" {
			r.yes = true
		} else {
			args = append(args, w)
		}
	}
	return args
}

// askYes asks unless --yes, in halogenctl's words; without a terminal it needs --yes.
func (r *osRun) askYes(q string) {
	if r.yes {
		return
	}
	if !r.terminal() {
		fmt.Fprintln(r.err, "Nothing changed: add --yes to confirm without a terminal.")
		panic(osExit{1})
	}
	fmt.Fprintf(r.err, "%s [y/N] ", q)
	a, _ := r.readLine()
	if a == "y" || a == "Y" {
		return
	}
	r.say("Nothing changed.")
	panic(osExit{1})
}

func (r *osRun) fail(format string, a ...any) {
	fmt.Fprintf(r.err, format+"\n", a...)
	panic(osExit{1})
}

func (r *osRun) usage(code int, line string) {
	fmt.Fprintln(r.err, line)
	panic(osExit{code})
}

// manager is systemctl in halogen's own service manager over its private socket, as login-status
// reads it: through --machine=halogen@.host a daemon-reload failed with "Transport endpoint is not
// connected" (VM test). In a session of its own, so nothing of halogen's holds root's terminal.
func (r *osRun) manager(args ...string) *exec.Cmd {
	uid := "970"
	if u, err := user.Lookup("halogen"); err == nil {
		uid = u.Uid
	}
	return exec.Command("setpriv", append([]string{"--reuid=" + uid, "--regid=" + uid, "--clear-groups", "env", "-C", "/",
		"XDG_RUNTIME_DIR=/run/user/" + uid, "setsid", "-w", "systemctl", "--user"}, args...)...)
}

// managerOK runs a manager command, its output dropped; true when it succeeded.
func (r *osRun) managerOK(args ...string) bool { return r.wait(r.manager(args...)) == nil }

// managerSays is managerOK with systemctl's own error text shown, cleaned (bash showed it for
// daemon-reload, start and restart).
func (r *osRun) managerSays(args ...string) bool {
	cmd := r.manager(args...)
	var b bytes.Buffer
	cmd.Stderr = &b
	err := r.wait(cmd)
	io.WriteString(r.err, cleanText(b.String()))
	return err == nil
}

// boundedOut runs a command and keeps at most limit bytes of its output; a process (halogen's,
// or a container's) answering on a local port can't fill root's memory. Past the limit the
// command is killed.
func boundedOut(limit int64, name string, args ...string) []byte {
	cmd := exec.Command(name, args...)
	pr, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil
	}
	out, _ := io.ReadAll(io.LimitReader(pr, limit))
	cmd.Process.Kill()
	cmd.Wait()
	return out
}

// managerActive is whether a unit of halogen's runs. An answer that is neither running nor
// stopped goes to fail: taking "couldn't ask" for "stopped" would skip a restart, or delete under
// a running server. A unit still stopping counts as running.
func (r *osRun) managerActive(u string, fail func(s string)) bool {
	out, _ := r.manager("is-active", u).Output()
	s, _, _ := strings.Cut(string(out), "\n")
	switch s {
	case "active", "activating", "reloading", "deactivating":
		return true
	case "inactive", "failed":
		return false
	}
	if s == "" {
		s = "no answer"
	}
	fail(printable(s))
	panic(osExit{1})
}

// generated is halogen.service as Quadlet made it, read whole before matching.
func (r *osRun) generated() string {
	out, _ := r.manager("cat", "halogen.service").Output()
	return string(out)
}

// writeDropin writes one of root's Quadlet drop-ins (or root's own settings file): readable by
// halogen whatever root's umask (its Quadlet generator and render-config read it), through a
// .new file renamed into place.
func (r *osRun) writeDropin(file string, lines ...string) {
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		r.die("can't make %s: %v", dir, err)
	}
	// 0755 whatever root's umask (halosd runs with 0077), as install -d -m 0755 did: halogen's
	// Quadlet generator must read it.
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		r.die("%s isn't a folder", dir)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		r.die("can't set %s to 0755: %v", dir, err)
	}
	tmp := file + ".new"
	os.Remove(tmp)
	err := os.WriteFile(tmp, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
	if err == nil {
		err = os.Chmod(tmp, 0o644)
	}
	if err == nil {
		err = os.Rename(tmp, file)
	}
	if err != nil {
		os.Remove(tmp)
		r.die("can't write %s: %v", file, err)
	}
}

func regular(file string) bool {
	fi, err := os.Stat(file)
	return err == nil && fi.Mode().IsRegular()
}

func (r *osRun) releaseValue(key string) string {
	b, _ := os.ReadFile(r.release)
	return lastIn(string(b), key)
}

// duOf is du -sh of one of halogen's folders, as halogen: the size, or "".
func (r *osRun) duOf(dir string, keep func(rune) rune) string {
	out, _ := exec.Command("timeout", "20", "runuser", "-u", "halogen", "--", "env", "-C", "/", "du", "-sh", dir).Output()
	f, _, _ := strings.Cut(string(out), "\t")
	f, _, _ = strings.Cut(f, "\n")
	return strings.Map(keep, f)
}

func keepSize(c rune) rune {
	if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '.' || c == ',' {
		return c
	}
	return -1
}

// --- records ------------------------------------------------------------------------------------

var (
	pruneDays = regexp.MustCompile(`^[0-9]+$`)
	pruneGiB  = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)
	pruneHash = regexp.MustCompile(`^[0-9A-Za-z_][0-9A-Za-z_-]{0,127}$`)
)

const pruneUsage = "usage: halos records prune --days <n> | --gib <g> | --session <hash> | --unit <hash> | --all [--yes]"

// recordsCmd: Halogen's request records (#107), one JSON line per request in /srv/logs/halogen,
// counts only unless HALOGEN_RECORD_TEXT says otherwise. On means a Quadlet drop-in (root's, in
// /etc) mounts that folder at /records; render-config then sets HALOGEN_RECORD_DIR. Off removes it.
func (r *osRun) recordsCmd(words []string) {
	args := r.splitYes(words)
	dropin, logdir := r.feat.recordsDrop, r.feat.logs
	// An answer other than running or stopped stops here: taking it for "stopped" would skip a
	// restart and leave Halogen recording after off.
	running := func() bool {
		return r.managerActive("halogen.service", func(s string) {
			fmt.Fprintf(r.err, "Couldn't ask halogen's service manager whether Halogen runs (%s); nothing restarted. Try again, or: sudo halos restart\n", s)
		})
	}
	mounted := func() bool { return strings.Contains(r.generated(), "srv/logs/halogen:/records") }
	// Whether the running Halogen keeps records (its /health says so), whatever the drop-in says.
	recording := func() bool {
		out := boundedOut(1<<20, "curl", "-sS", "-m", "5", "http://127.0.0.1:"+r.feat.apiPort+"/health")
		var h map[string]any
		if json.Unmarshal(out, &h) != nil {
			return false
		}
		v, ok := h["request_records"]
		return ok && v != nil && v != false
	}
	// Halogen's own tool, as halogen; its output is cleaned (the client names in it come from
	// requests). While Halogen records, inside its container, so two writers never meet; otherwise
	// (off, or stopped) in a one-off container of the pinned image with only the folder mounted,
	// so records kept before can still be read and deleted.
	tool := func(c string, extra ...string) {
		if regular(dropin) && running() {
			r.exitWith(r.halogenRun(r.out, append([]string{"podman", "exec", "halogen", "python3", "/halogen/tools/request_records.py", c, "/records"}, extra...)...))
			return
		}
		image := strings.Map(func(c rune) rune {
			if c == '"' || c == '\'' {
				return -1
			}
			return c
		}, r.releaseValue("HALOGEN_IMAGE"))
		if image == "" {
			r.fail("No Halogen image named in the release file.")
		}
		r.exitWith(r.halogenRun(r.out, append([]string{"podman", "run", "--rm", "--pull=never", "--network=none", "--read-only", "--cap-drop=all",
			"--security-opt", "no-new-privileges", "-v", "/srv/logs/halogen:/records:noexec,nosuid,nodev", "--entrypoint", "python3",
			image, "/halogen/tools/request_records.py", c, "/records"}, extra...)...))
	}
	sub := ""
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "":
		if regular(dropin) {
			out, _ := r.halogenOut("/usr/libexec/halogen/render-config", "--show")
			text := lastIn(out, "HALOGEN_RECORD_TEXT")
			if text == "" {
				text = "none"
			}
			r.say("Request records: on, text kept: %s (counts only when none).", printable(text))
		} else {
			r.say("Request records: off. On: sudo halos records on")
		}
		r.say("Folder: %s, %s used.", logdir, printable(r.duOf(logdir, func(c rune) rune { return c })))
		r.say("Size cap HALOGEN_RECORD_GIB (default 2), days kept HALOGEN_RECORD_DAYS (default 90), in /srv/configs/halogen.env.")
	case "on", "off":
		if len(args) > 1 {
			r.usage(2, "usage: halos records [on|off|stats|prune ...] [--yes]")
		}
		if sub == "on" {
			if regular(dropin) {
				r.say("Request records are already on.")
				return
			}
			r.askYes(fmt.Sprintf("Keep a record of every request Halogen answers (counts and settings, no text unless HALOGEN_RECORD_TEXT says so) in %s? Halogen restarts.", logdir))
			r.writeDropin(dropin, "# Written by sudo halos records on; removed by records off.", "[Container]",
				"Volume=/srv/logs/halogen:/records:noexec,nosuid,nodev")
		} else {
			if !regular(dropin) {
				// Already off, unless an earlier off was cut short before Halogen restarted.
				if running() && recording() {
					r.say("Off, but Halogen still records: restarting it.")
					r.startHalogen("restart")
				}
				r.say("Request records are already off.")
				return
			}
			r.askYes(fmt.Sprintf("Stop keeping request records? What is kept stays in %s (sudo halos records prune --all deletes it). Halogen restarts.", logdir))
			if err := os.Remove(dropin); err != nil && !os.IsNotExist(err) {
				r.die("can't remove %s: %v", dropin, err)
			}
		}
		if !r.managerSays("daemon-reload") {
			r.fail("halogen's service manager didn't reload; see: sudo halos selftest")
		}
		// Quadlet makes halogen.service at the reload: check the mount came or went with it.
		if sub == "on" && !mounted() {
			r.fail("The records folder isn't in Halogen's service after the reload; see: sudo halos selftest")
		} else if sub == "off" && mounted() {
			r.fail("Halogen's service still mounts the records folder after the reload; see: sudo halos selftest")
		}
		if running() {
			r.startHalogen("restart")
			r.say("Done; Halogen restarted.")
		} else {
			r.say("Done; it applies when Halogen next starts (sudo halos start).")
		}
	case "stats":
		if len(args) > 1 {
			r.usage(2, "usage: halos records [on|off|stats|prune ...] [--yes]")
		}
		if !regular(dropin) {
			r.say("(Request records are off; showing what was kept before.)")
		}
		tool("stats")
	case "prune":
		// Only the options Halogen's tool documents, each with a plain value.
		var p []string
		for i := 1; i < len(args); {
			o, v := args[i], ""
			if i+1 < len(args) {
				v = args[i+1]
			}
			switch o {
			case "--all":
				p = append(p, "--all")
				i++
				continue
			case "--days":
				if !pruneDays.MatchString(v) {
					r.usage(2, "--days takes a whole number")
				}
			case "--gib":
				if !pruneGiB.MatchString(v) {
					r.usage(2, "--gib takes a number")
				}
			case "--session", "--unit":
				if !pruneHash.MatchString(v) {
					r.usage(2, o+" takes a hash, as shown in the records")
				}
			default:
				r.usage(2, pruneUsage)
			}
			p = append(p, o, v)
			i += 2
		}
		if len(p) == 0 {
			r.usage(2, pruneUsage)
		}
		r.askYes(fmt.Sprintf("Delete request records (%s)?", strings.Join(p, " ")))
		tool("prune", p...)
	default:
		r.usage(2, "usage: halos records [on|off|stats|prune ...] [--yes]")
	}
}

// --- cache --------------------------------------------------------------------------------------

var cacheMountRe = regexp.MustCompile(`(?m)-v [^ \n]*:/models/\.prompt-cache(:[^ \n]*)?( |$)`)

// cacheCmd: Halogen's prompt cache on disk (its HALOGEN_CACHE_DIR): conversations survive a
// restart of Halogen. On unless "off" is in /srv/configs/prompt-cache or root's read-only drop-in
// exists; render-config reads both.
func (r *osRun) cacheCmd(words []string) {
	args := r.splitYes(words)
	cdir, cchoice, coff := r.eng.models+"/.prompt-cache", r.eng.configs+"/prompt-cache", r.feat.cacheOff
	csize := func() string { return r.duOf(cdir, keepSize) }
	lower := func(s string) string {
		s, _, _ = strings.Cut(s, "\n")
		return strings.Map(func(c rune) rune {
			if c >= 'a' && c <= 'z' {
				return c
			}
			return -1
		}, s)
	}
	readChoice := func() string { out, _ := r.readAsOwner(cchoice, 4096); return lower(out) }
	cstate := "on"
	if readChoice() == "off" {
		cstate = "off"
	}
	if _, err := os.Lstat(coff); err == nil {
		cstate = "off"
	}
	cask := func(q string) {
		r.askYes(q + " This restarts Halogen if it runs, which stops answering for a few minutes. Go ahead?")
	}
	crunning := func() bool {
		return r.managerActive("halogen.service", func(s string) {
			fmt.Fprintf(r.err, "Couldn't ask halogen's service manager whether Halogen runs (%s). Nothing was changed; try again.\n", s)
		})
	}
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
	}
	if len(args) > 1 {
		r.usage(2, "usage: halos cache [status | on | off | clear] [--yes]")
	}
	switch sub {
	case "status":
		r.say("Prompt cache on disk: %s (%s, %s used)", cstate, cdir, csize())
		if cstate == "on" {
			r.say("Conversations survive a restart of Halogen. Limit: HALOGEN_CACHE_DISK_GIB in halogen.env (64 GiB unless set).")
		} else {
			r.say("Conversations are read again in full after a restart. Turn it on: sudo halos cache on")
		}
	case "on", "off":
		want := sub
		cchosen := readChoice()
		cwrite := func(v string) {
			// Expanded by halogen's shell, from its arguments.
			if _, err := r.asOwner(strings.NewReader(v+"\n"), "sh", "-c", `umask 027; cat > "$1.new" && mv -f "$1.new" "$1"`, "sh", cchoice); err != nil {
				r.fail("Couldn't save the choice in %s.", cchoice)
			}
		}
		// The mount as halogen's generated unit has it. Two mounts (a future podman reading both
		// drop-ins, or a copy of the line elsewhere) would stop Halogen starting, so they count as a
		// wrong answer, not as the first of them. Counted by where it lands in the container.
		cmount := func() string {
			all := cacheMountRe.FindAllString(r.generated(), -1)
			if len(all) > 1 {
				return fmt.Sprintf("%d cache mounts", len(all))
			}
			if len(all) == 0 {
				return ""
			}
			return strings.ReplaceAll(all[0], " ", "")
		}
		isRO := func(m string) bool { return strings.HasPrefix(m, "-v") && strings.Contains(m, ":ro,") }
		// Already there only when every half is: the choice, the drop-in and the generated unit's
		// mount. Anything else (a switch cut short, or "off" from before the folder went
		// read-only) is finished below.
		m := cmount()
		_, offErr := os.Lstat(coff)
		if want == "off" && cchosen == "off" && offErr == nil && isRO(m) {
			r.say("The prompt cache on disk is already off. If Halogen didn't restart since: sudo halos restart")
			return
		} else if want == "on" && cstate == "on" && strings.HasPrefix(m, "-v") && !strings.Contains(m, ":ro,") {
			r.say("The prompt cache on disk is already on. If Halogen didn't restart since: sudo halos restart")
			return
		}
		cask(fmt.Sprintf("Turn the prompt cache on disk %s?", want))
		was := crunning()
		// Halogen is told about the folder only while it is writable. Both ways start by saving
		// "off", so a step that fails leaves the cache off; on saves "on" last.
		cwrite("off")
		if want == "off" {
			r.writeDropin(coff, "# Written by sudo halos cache off; removed by cache on.", "[Container]",
				"Volume=/srv/models/.prompt-cache:/models/.prompt-cache:ro,noexec,nosuid,nodev")
		} else if err := os.Remove(coff); err != nil && !os.IsNotExist(err) {
			r.die("can't remove %s: %v", coff, err)
		}
		problem := ""
		if !r.managerSays("daemon-reload") {
			problem = "halogen's service manager didn't reload"
		}
		m = cmount()
		shown := m
		if shown == "" {
			shown = "no cache mount"
		}
		if problem == "" && want == "off" && !isRO(m) {
			problem = "Halogen's service doesn't mount the folder read-only after the reload (" + shown + ")"
		} else if problem == "" && want == "on" && (!strings.HasPrefix(m, "-v") || strings.Contains(m, ":ro,")) {
			problem = "Halogen's service doesn't mount the folder writable after the reload (" + shown + ")"
		}
		if problem != "" {
			// The choice says off, so a restart makes that true for a running Halogen too (it
			// still has the settings it started with).
			extra := ""
			if was {
				r.startQuiet("restart")
				extra = ", and was restarted"
			}
			fmt.Fprintf(r.err, "%s. The cache is off: Halogen isn't told about the folder%s.\n", problem, extra)
			r.fail("Look at: sudo halos selftest, then run this command again.")
		}
		if want == "on" {
			cwrite("on")
		}
		r.say("The prompt cache on disk is %s.", want)
		if want == "off" {
			r.say("What it saved stays in %s, which Halogen can now only read; delete it with: sudo halos cache clear", cdir)
		}
		// Restart only a running Halogen: a stopped one reads the choice at its next start.
		if was {
			r.startHalogen("restart")
			r.say("Halogen is restarting; follow it with: sudo halos logs")
		}
	case "clear":
		cask(fmt.Sprintf("Delete every saved conversation state in %s (%s)?", cdir, csize()))
		if _, err := r.asOwner(nil, "test", "-d", cdir); err != nil {
			r.fail("%s isn't a folder of its own, so nothing was deleted.", cdir)
		}
		if _, err := r.asOwner(nil, "test", "-L", cdir); err == nil {
			r.fail("%s isn't a folder of its own, so nothing was deleted.", cdir)
		}
		was := crunning()
		// Whatever happens after the stop (a failed delete, Ctrl-C, a dropped SSH session), a
		// Halogen that was running is started again. A signal is noted, and acted on between steps.
		sigs := make(chan os.Signal, 1)
		signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
		r.trapping = true
		defer func() {
			signal.Stop(sigs)
			r.trapping = false
			if was {
				r.startQuiet("start")
			}
		}()
		stopped := func() {
			select {
			case <-sigs:
				panic(osExit{130})
			default:
			}
		}
		if was {
			err := r.wait(r.unit("stop", "halogen.service"))
			stopped()
			r.exitWith(err) // as set -e did: nothing is deleted under a Halogen that didn't stop
		}
		stopped()
		// As halogen, and only what is inside the folder: Halogen's container writes there, so a
		// folder it made unreadable is opened up first (chmod -R follows no links it meets), names
		// in error messages are cleaned, and "Deleted" is said only once the folder is empty.
		out, _ := r.asOwnerAll("chmod", "-R", "u+rwX", "--", cdir)
		io.WriteString(r.err, cleanText(out))
		stopped()
		out, _ = r.asOwnerAll("find", cdir, "-mindepth", "1", "-delete")
		io.WriteString(r.err, cleanText(out))
		stopped()
		left, _ := r.asOwner(nil, "find", cdir, "-mindepth", "1", "-print", "-quit")
		if len(left) != 0 {
			r.fail("Couldn't delete everything in %s.", cdir)
		}
		if was {
			r.say("Deleted. Halogen is starting again.")
		} else {
			r.say("Deleted.")
		}
	default:
		r.usage(2, "usage: halos cache [status | on | off | clear] [--yes]")
	}
}

// startQuiet starts or restarts Halogen and goes on whatever happens (bash's "|| true", and the
// clean-up that runs on the way out).
func (r *osRun) startQuiet(verb string) {
	exec.Command("systemctl", "--user", "--machine=halogen@.host", "reset-failed", "halogen.service").Run()
	c := r.unit(verb, "halogen.service")
	c.Run()
}

// asOwnerAll is asOwner with stdout and stderr together, as text.
func (r *osRun) asOwnerAll(args ...string) (string, error) {
	cmd := exec.Command("runuser", append([]string{"-u", "halogen", "--", "env", "-C", "/"}, args...)...)
	var b bytes.Buffer
	cmd.Stdout, cmd.Stderr = &b, &b
	err := cmd.Run()
	return b.String(), err
}

// --- web search ---------------------------------------------------------------------------------

var (
	hostPortRe = regexp.MustCompile(`^([A-Za-z0-9]([A-Za-z0-9-]{0,62}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,62}[A-Za-z0-9])?)*)(:([0-9]{1,5}))?$`)
	urlPathRe  = regexp.MustCompile(`^(/[A-Za-z0-9._~-]+)*$`)
)

const webUsage = "usage: halos web-search [status | bundled | external <url> | off | restart | edit] [--yes]"

// webSearchCmd: Halogen's web_search tool (Halogen 0.21.0, HALOGEN_WEB_SEARCH_URL in its
// FLAGS.md), the server tool of /v1/messages that Claude Code's WebSearch uses. Off by default.
// bundled: SearXNG in a container of its own (halos-search.container); external <url>: your own
// SearXNG, through a relay (halos-search-relay.container), since Halogen's container has no way
// out (#120). Either way Halogen joins only the internal halos-search network, through root's
// drop-in, and finds the search at 10.89.250.2:8080; render-config then sets the URL. Root's
// /etc/halos/web-search.env says which (and the relay's upstream). Off removes the drop-in and
// stops both; SearXNG's settings in /srv/configs/searxng stay.
func (r *osRun) webSearchCmd(words []string) {
	args := r.splitYes(words)
	wdropin, wconf := r.eng.searchDrop, r.feat.searchConf
	wsettings := r.eng.configs + "/searxng/settings.yml"
	wrunning := func(u string) bool {
		return r.managerActive(u, func(s string) {
			fmt.Fprintf(r.err, "Couldn't ask halogen's service manager about %s (%s); try again.\n", u, s)
		})
	}
	wvalue := func(key string) string {
		b, err := os.ReadFile(wconf)
		if err != nil {
			return ""
		}
		return printable(lastIn(string(b), key))
	}
	// The mode: off unless the drop-in is there; then what root's file says.
	wmode := func() string {
		if !regular(wdropin) {
			return "off"
		}
		m := strings.Map(func(c rune) rune {
			if c >= 'a' && c <= 'z' {
				return c
			}
			return -1
		}, wvalue("HALOS_WEB_SEARCH"))
		if m == "bundled" || m == "external" {
			return m
		}
		return "unknown"
	}
	wunit := func(m string) string {
		if m == "bundled" {
			return "halos-search.service"
		}
		return "halos-search-relay.service"
	}
	joinedRe := regexp.MustCompile(`(?m) --network[= ]halos-search:ip=10\.89\.250\.3( |$)`)
	joined := func() bool { return joinedRe.MatchString(r.generated()) }
	// SearXNG's health page, from this machine (the search container publishes it on 127.0.0.1).
	answers := func(path string) bool {
		out := boundedOut(16, "curl", "-q", "-sS", "-m", "5", "http://127.0.0.1:"+r.feat.searchPort+path+"/healthz")
		return strings.Map(func(c rune) rune {
			if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
				return c
			}
			return -1
		}, string(out)) == "OK"
	}
	waitAnswer := func(path string) bool {
		for i := 1; i <= r.feat.searchWait; i++ {
			if answers(path) {
				return true
			}
			if i != r.feat.searchWait {
				time.Sleep(time.Second)
			}
		}
		return false
	}
	// A request to your own server from this machine, as nobody, with no terminal (as tang-unlock
	// reads a tang server): it must answer JSON, as Halogen will ask it.
	wjson := func(base string) bool {
		curl := []string{"curl", "-q", "-fsS", "-G", "-m", "20", "--max-filesize", "4194304", "--proto", "=http,https", "--proto-redir", "=http,https",
			"--data-urlencode", "q=halOS", "--data", "format=json", base + "/search"}
		var cmd *exec.Cmd
		if r.feat.fetchAsRoot {
			cmd = exec.Command("setsid", append([]string{"-w"}, curl...)...)
		} else {
			cmd = exec.Command("setsid", append([]string{"-w", "setpriv", "--reuid=65534", "--regid=65534", "--clear-groups", "--no-new-privs", "--", "env", "-C", "/"}, curl...)...)
		}
		pr, err := cmd.StdoutPipe()
		if err != nil || cmd.Start() != nil {
			return false
		}
		body, _ := io.ReadAll(io.LimitReader(pr, 4194304))
		io.Copy(io.Discard, pr)
		if cmd.Wait() != nil {
			return false
		}
		var v struct {
			Results json.RawMessage `json:"results"`
		}
		dec := json.NewDecoder(bytes.NewReader(body))
		if dec.Decode(&v) != nil || dec.More() {
			return false
		}
		return bytes.HasPrefix(bytes.TrimSpace(v.Results), []byte("["))
	}
	// Halogen's drop-in: on halos-search at its own address, IPv6 off on its second link, and the
	// search unit started with it.
	writeDropin := func(u string) {
		r.writeDropin(wdropin, "# Written by sudo halos web-search; removed by web-search off.", "[Unit]",
			"Wants="+u, "After="+u, "[Container]", "Network=halos-search.network:ip=10.89.250.3",
			"Sysctl=net.ipv6.conf.eth1.disable_ipv6=1")
	}
	writeConf := func(mode, up, path string) {
		lines := []string{"# Written by sudo halos web-search: bundled, or external with your SearXNG's address.", "HALOS_WEB_SEARCH=" + mode}
		if mode == "external" {
			lines = append(lines, "HALOS_SEARCH_UPSTREAM="+up, "HALOS_SEARCH_PATH="+path)
		}
		r.writeDropin(wconf, lines...)
	}
	restartIfRunning := func() {
		if wrunning("halogen.service") {
			r.startHalogen("restart")
			r.say("Halogen is restarting; follow it with: sudo halos logs")
		} else {
			r.say("It applies when Halogen next starts (sudo halos start).")
		}
	}
	cmd := "status"
	if len(args) > 0 {
		cmd = args[0]
	}
	if cmd != "external" && len(args) > 1 {
		r.usage(2, webUsage)
	}
	switch cmd {
	case "status":
		m := wmode()
		switch m {
		case "off":
			r.say("Web search: off. Halogen answers a request that needs it with an error.")
			r.say("On: sudo halos web-search bundled (SearXNG on this machine), or external <url> (your own SearXNG).")
		case "unknown":
			r.say("Web search: Halogen's drop-in is there, but %s names no mode: sudo halos web-search off, then on again.", wconf)
		default:
			u := wunit(m)
			out, _ := r.manager("is-active", u).Output()
			st, _, _ := strings.Cut(string(out), "\n")
			st = strings.Map(func(c rune) rune {
				if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '-' {
					return c
				}
				return -1
			}, st)
			if st == "" {
				st = "unknown"
			}
			wpath := ""
			if m != "bundled" {
				wpath = wvalue("HALOS_SEARCH_PATH")
			}
			if m == "bundled" {
				r.say("Web search: on, with SearXNG on this machine (%s: %s).", u, st)
			} else {
				r.say("Web search: on, with your SearXNG at %s%s, through the relay (%s: %s).", wvalue("HALOS_SEARCH_UPSTREAM"), wpath, u, st)
			}
			if answers(wpath) {
				r.say("SearXNG answers.")
			} else {
				r.say("SearXNG doesn't answer yet. Its log: sudo journalctl _SYSTEMD_USER_UNIT=%s. Try: sudo halos web-search restart", u)
			}
			if joined() {
				r.say("Halogen's service is on the search network.")
			} else {
				dots := ""
				if wpath != "" {
					dots = " ..."
				}
				r.say("Halogen's service isn't on the search network: sudo halos web-search %s%s again.", m, dots)
			}
			if m == "bundled" {
				r.say("Its settings: %s (sudo halos web-search edit). Its page: port 8730 (sudo halos https shows the address).", wsettings)
			}
		}
	case "bundled", "external":
		// The search container reaches Halogen's API on their shared network, past the front
		// door: only with the API key on (security audit of #184).
		if regular(r.eng.keyOff) {
			r.fail("The API key is off, and web search's container would reach Halogen's API directly. Turn the key on first: sudo halos api-key on")
		}
		up, path := "", ""
		if cmd == "external" {
			if len(args) != 2 || args[1] == "" {
				r.usage(2, webUsage)
			}
			up, path = r.checkSearchURL(args[1])
			r.say("Asking %s%s/search for JSON, as Halogen will...", up, path)
			if !wjson(up + path) {
				r.fail("%s%s doesn't answer a search in JSON. In that SearXNG's settings.yml, search: formats: must list json (and its bot limiter must let this machine through); then run this again.", up, path)
			}
			r.say("It answers.")
			r.askYes(fmt.Sprintf("Turn on web search through your SearXNG at %s%s? Halogen's searches go to that server only, and its queries can hold text from your conversations. Halogen restarts if it runs.", up, path))
		} else {
			ver := strings.Map(func(c rune) rune {
				if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '.' || c == '-' {
					return c
				}
				return -1
			}, r.releaseValue("SEARXNG_VERSION"))
			r.askYes(fmt.Sprintf("Turn on web search with SearXNG on this machine? Its first start downloads SearXNG's image (about 100 MB, %s); searches then go from this machine to public search engines, and their queries can hold text from your conversations. Halogen restarts if it runs.", ver))
		}
		other := "halos-search-relay.service"
		if cmd != "bundled" {
			other = "halos-search.service"
		}
		u := wunit(cmd)
		writeConf(cmd, up, path)
		writeDropin(u)
		if !r.managerSays("daemon-reload") {
			r.fail("halogen's service manager didn't reload; see: sudo halos selftest")
		}
		if !joined() {
			r.fail("Halogen's service isn't on the search network after the reload; see: sudo halos selftest")
		}
		r.managerOK("stop", other)
		if cmd == "bundled" {
			r.say("Starting SearXNG (the first start downloads it)...")
		}
		// restart: the relay reads its upstream at start, and a running SearXNG keeps going.
		r.managerOK("reset-failed", u)
		if cmd == "bundled" {
			r.managerSays("start", u)
		} else {
			r.managerSays("restart", u)
		}
		if waitAnswer(path) {
			r.say("SearXNG answers.")
		} else {
			fmt.Fprintf(r.err, "SearXNG doesn't answer yet. Halogen is set to use it anyway; see: sudo halos web-search status, and sudo journalctl _SYSTEMD_USER_UNIT=%s\n", u)
		}
		restartIfRunning()
	case "off":
		if wmode() == "off" {
			// Already off, unless an earlier off was cut short before a search unit stopped.
			r.managerOK("stop", "halos-search.service", "halos-search-relay.service")
			r.say("Web search is already off. If Halogen didn't restart since: sudo halos restart")
			return
		}
		r.askYes(fmt.Sprintf("Turn web search off? Halogen restarts if it runs. SearXNG's settings in %s/searxng stay.", r.eng.configs))
		for _, f := range []string{wdropin, wconf} {
			if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
				r.die("can't remove %s: %v", f, err)
			}
		}
		if !r.managerSays("daemon-reload") {
			r.fail("halogen's service manager didn't reload; see: sudo halos selftest")
		}
		if joined() {
			r.fail("Halogen's service is still on the search network after the reload; see: sudo halos selftest")
		}
		r.managerOK("stop", "halos-search.service", "halos-search-relay.service")
		r.say("Web search is off.")
		restartIfRunning()
	case "restart":
		m := wmode()
		if m != "bundled" && m != "external" {
			r.fail("Web search is off: nothing to restart.")
		}
		u, wpath := wunit(m), ""
		if m != "bundled" {
			wpath = wvalue("HALOS_SEARCH_PATH")
		}
		r.managerOK("reset-failed", u)
		r.managerSays("restart", u)
		if waitAnswer(wpath) {
			r.say("SearXNG answers.")
		} else {
			r.fail("SearXNG doesn't answer yet; see: sudo journalctl _SYSTEMD_USER_UNIT=%s", u)
		}
	case "edit":
		r.editSearchSettings(wsettings, func() bool {
			return wmode() == "bundled" && wrunning("halos-search.service")
		}, func() bool { return waitAnswer("") })
	default:
		r.usage(2, webUsage)
	}
}

// checkSearchURL takes http(s)://host[:port][/path], plain characters only: the parts go into the
// relay's settings and into Halogen's URL. No user name or password, query or fragment. It
// returns scheme://host[:port] and the path without a trailing slash.
func (r *osRun) checkSearchURL(url string) (up, path string) {
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		r.usage(2, "Give the address with http:// or https://, such as https://search.example.com")
	}
	scheme, rest, _ := strings.Cut(url, "://")
	hostport, _, _ := strings.Cut(rest, "/")
	path = strings.TrimSuffix(rest[len(hostport):], "/")
	// The relay's network has no IPv6, so an IPv6 address could never be reached from it.
	if strings.HasPrefix(hostport, "[") {
		r.usage(2, "The relay reaches your server over IPv4 only: give its IPv4 address or a DNS name with an IPv4 address.")
	}
	m := hostPortRe.FindStringSubmatch(hostport)
	if m == nil {
		r.usage(2, "That address's host part isn't a plain name or IP address (no user name, password or odd characters): "+hostport)
	}
	host, port := m[1], m[6]
	if port != "" {
		if n, _ := strconv.Atoi(port); n < 1 || n > 65535 {
			r.usage(2, "No such port: "+port)
		}
	}
	if !urlPathRe.MatchString(path) || strings.Contains(path+"/", "/./") || strings.Contains(path+"/", "/../") {
		r.usage(2, "The path may hold only letters, digits and . _ ~ - between slashes (no . or .. step), with no ? or #: "+path)
	}
	h := strings.ToLower(host)
	switch {
	case strings.HasSuffix(h, ".local"):
		r.usage(2, "A .local name can't be found from the relay's container (no mDNS there): give the server's IP address or a DNS name.")
	case h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasPrefix(h, "127.") || strings.HasPrefix(h, "0."):
		r.usage(2, "A SearXNG on this machine itself can't be reached from the relay: use sudo halos web-search bundled.")
	case strings.HasPrefix(h, "10.89.250."):
		r.usage(2, "That address is web search's own network inside halOS.")
	}
	return scheme + "://" + hostport, path
}

// editSearchSettings edits SearXNG's settings in root's private copy, as the settings screen's
// editor does: nothing of halogen's runs on root's terminal, and root never opens halogen's file
// itself. It goes back as halogen, only if the file didn't change meanwhile.
func (r *osRun) editSearchSettings(wsettings string, bundledRunning func() bool, waitAnswer func() bool) {
	outF, ok := r.out.(*os.File)
	if !r.terminal() || !ok || !isTerminal(outF) {
		r.fail("edit needs a terminal.")
	}
	// Expanded by halogen's shell, from its arguments; a link to /dev/zero or a FIFO can't hold it.
	wread := func() ([]byte, error) {
		return r.asOwner(nil, "sh", "-c", `[ -f "$1" ] && [ ! -L "$1" ] && timeout -k 1 5 head -c 1048577 -- "$1"`, "sh", wsettings)
	}
	before, err := wread()
	if err != nil {
		r.fail("There is no %s yet: it is made at SearXNG's first start (sudo halos web-search bundled).", wsettings)
	}
	if len(before) > 1048576 {
		r.fail("%s is larger than 1 MiB; nothing changed.", wsettings)
	}
	tmp, err := os.MkdirTemp("", "halos-search.")
	if err != nil {
		r.die("%v", err)
	}
	defer os.RemoveAll(tmp)
	file := tmp + "/settings.yml"
	if err := os.WriteFile(file, before, 0o600); err != nil {
		r.die("%v", err)
	}
	name := os.Getenv("EDITOR")
	if name == "" {
		name = "nano"
	}
	editor := ""
	for _, e := range []string{name, "nano", "vi"} {
		if p, err := exec.LookPath(e); err == nil {
			editor = p
			break
		}
	}
	if editor == "" {
		r.fail("No editor found.")
	}
	if r.run(editor, file) != nil {
		r.say("No change.")
		return
	}
	after, _ := os.ReadFile(file)
	if bytes.Equal(after, before) {
		r.say("No change.")
		return
	}
	if now, err := wread(); err != nil || !bytes.Equal(now, before) {
		r.fail("%s changed while you were editing it, so nothing was saved. Run this again.", wsettings)
	}
	if _, err := r.asOwner(bytes.NewReader(after), "sh", "-c", `t="$(mktemp "$1.XXXXXX")" && cat > "$t" && chmod 0644 "$t" && mv -f "$t" "$1" || { rm -f "$t"; exit 1; }`, "sh", wsettings); err != nil {
		r.fail("Couldn't save %s.", wsettings)
	}
	r.say("Saved.")
	if bundledRunning() {
		r.managerSays("restart", "halos-search.service")
		if waitAnswer() {
			r.say("SearXNG restarted and answers.")
		} else {
			r.fail("SearXNG doesn't answer after the restart: a mistake in the file? Edit it again, or see: sudo journalctl _SYSTEMD_USER_UNIT=halos-search.service")
		}
	}
}

// --- bench --------------------------------------------------------------------------------------

// benchCmd: speed is Halogen's own sweep against the running server, the report in
// /srv/configs/bench; tools is tool-eval-bench's scenarios, the report in /srv/configs/bench/tools.
// Both run as halogen.
func (r *osRun) benchCmd(words []string) {
	if len(words) > 0 && words[0] == "tools" {
		if len(words) > 2 || (len(words) == 2 && words[1] != "--quick") {
			r.usage(2, "usage: halos bench tools [--quick]")
		}
		r.exitWith(r.halogenRun(r.out, append([]string{"/usr/libexec/halogen/bench-tools"}, words[1:]...)...))
		return
	}
	if len(words) > 1 || (len(words) == 1 && words[0] != "--quick") {
		r.usage(2, "usage: halos bench [--quick] | bench tools [--quick]")
	}
	r.exitWith(r.halogenRun(r.out, append([]string{"/usr/libexec/halogen/bench"}, words...)...))
}

func isTerminal(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	return err == nil
}
