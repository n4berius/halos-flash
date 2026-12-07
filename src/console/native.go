package main

// The console reads the machine itself (bootc, systemd, the files halOS keeps), not through
// halosctl and halogenctl, which the owner means to retire. Only the selftest still runs
// through halogenctl (a long hardware checklist written in bash).
//
// Root never opens files in Halogen's folders (/srv/configs, /srv/models): the halogen user
// can put a link or a FIFO there. The console reads those by running itself as halogen
// (`halos _read <file>`, a hidden step with a time limit and a size limit), as halogenctl's
// runuser did.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// releaseEnv reads /usr/share/halogen/release.env (KEY=VALUE, maybe quoted): the image's own record.
func releaseEnv(path string) map[string]string {
	out := map[string]string{}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, l := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if !ok || strings.HasPrefix(k, "#") {
			continue
		}
		out[k] = cut(clean(strings.Trim(v, `"'`)), 200)
	}
	return out
}

// bootc status --format=json, the part the console shows.
type bootcStatus struct {
	Spec struct {
		Image *struct {
			Signature any `json:"signature"`
		} `json:"image"`
	} `json:"spec"`
	Status struct {
		RollbackQueued bool         `json:"rollbackQueued"`
		Booted         *bootcDeploy `json:"booted"`
		Staged         *bootcDeploy `json:"staged"`
		Rollback       *bootcDeploy `json:"rollback"`
	} `json:"status"`
}

type bootcDeploy struct {
	Image *struct {
		Image struct {
			Image string `json:"image"`
		} `json:"image"`
		Version     string `json:"version"`
		ImageDigest string `json:"imageDigest"`
		Timestamp   string `json:"timestamp"`
	} `json:"image"`
}

func (d *bootcDeploy) dep() *Deployment {
	if d == nil || d.Image == nil {
		return nil
	}
	i := d.Image
	return &Deployment{Ref: cut(clean(i.Image.Image), 200), Version: cut(clean(i.Version), 80),
		Digest: cut(clean(i.ImageDigest), 80), Built: cut(clean(i.Timestamp), 40)}
}

// channelOf names the channel a ref follows (ghcr.io/…/halos-flash:rc-no-npu is rc), or "".
func channelOf(ref string) string {
	t := ref[strings.LastIndex(ref, "/")+1:]
	i := strings.LastIndex(t, ":")
	if i < 0 || strings.Contains(t, "@") {
		return ""
	}
	t = strings.TrimSuffix(t[i+1:], "-no-npu")
	switch t {
	case "alpha", "beta", "rc", "stable", "edge", "kernel-next":
		return t
	case "latest":
		return "stable"
	}
	return ""
}

func readOS(ctx context.Context, c Config) (OSInfo, error) {
	var o OSInfo
	rel := releaseEnv(c.Release)
	o.Release, o.Edition, o.Kernel = rel["HALOS_RELEASE"], rel["HALOGEN_VARIANT"], rel["HALOS_KERNEL"]
	o.Halogen.Version, o.Halogen.Image = rel["HALOGEN_VERSION"], rel["HALOGEN_IMAGE"]
	if o.Kernel == "" {
		o.Kernel = "fedora"
	}
	var st bootcStatus
	if err := runJSON(ctx, 60*time.Second, &st, c.Bootc, "status", "--format=json", "--format-version=1"); err != nil {
		if o.Release == "" {
			return o, err
		}
		return o, nil // the image's own record is enough for the panel; deployments stay empty
	}
	o.Booted, o.Staged, o.Rollback = st.Status.Booted.dep(), st.Status.Staged.dep(), st.Status.Rollback.dep()
	o.RollbackQueued = st.Status.RollbackQueued
	if st.Spec.Image != nil {
		s, _ := st.Spec.Image.Signature.(string)
		o.SignaturesChecked = s == "containerPolicy"
	}
	if o.Booted != nil {
		if ch := channelOf(o.Booted.Ref); ch != "" {
			o.Channel = &ch
		}
		if o.Release == "" {
			o.Release = o.Booted.Version
		}
	}
	return o, nil
}

// --- reading as halogen ---------------------------------------------------------------------

const readLimit = 1 << 20

// asHalogen runs the console itself as the halogen user, in a session of its own (so nothing
// it starts can reach root's terminal), from /, with an empty environment and a time limit.
func asHalogen(ctx context.Context, c Config, env []string, name string, args ...string) *exec.Cmd {
	cmd := command(ctx, name, args...)
	cmd.Dir = "/"
	cmd.Env = append([]string{"PATH=/usr/sbin:/usr/bin", "LANG=C.UTF-8"}, env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if c.HalogenUID >= 0 {
		cmd.SysProcAttr.Credential = &syscall.Credential{Uid: uint32(c.HalogenUID), Gid: uint32(c.HalogenUID), Groups: []uint32{}}
	}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	return cmd
}

// readHalogenFile gives a file in Halogen's folders, read by the halogen user: at most 1 MiB,
// "" and an error when it isn't there or isn't a plain file.
func readHalogenFile(ctx context.Context, c Config, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := asHalogen(ctx, c, nil, c.Self, "_read", path)
	var out strings.Builder
	cmd.Stdout = &limited{w: &out, n: readLimit}
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return out.String(), nil
}

var hgnName = regexp.MustCompile(`^[A-Za-z0-9._-]+\.hgn$`)

// readHalogenHead is the first 4 bytes of a file in Halogen's folders, read as halogen: proof
// that a plain file (not a link) is there, without reading a checkpoint of many GiB.
func readHalogenHead(ctx context.Context, c Config, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := asHalogen(ctx, c, nil, c.Self, "_read", path, "4")
	var out strings.Builder
	cmd.Stdout = &limited{w: &out, n: 4}
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return out.String(), nil
}

// readStep is `halos _read <file>`, run as halogen: a plain file, opened without following a
// link at its own name and without waiting on a FIFO, at most 1 MiB to standard output. It
// reads only what its caller could read anyway.
func readStep(path string, limit int64, w io.Writer) int {
	// Every folder on the way must be itself (no link anywhere), as render-config refuses a
	// checkpoint folder that is a link.
	if d := filepath.Dir(path); !filepath.IsAbs(path) {
		return 2
	} else if real, err := filepath.EvalSymlinks(d); err != nil || real != d {
		return 1
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return 1
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return 1
	}
	io.Copy(w, io.LimitReader(f, min(limit, readLimit+1)))
	return 0
}

// halogenUnit asks halogen's own service manager (over its private socket, as the halogen
// user) whether one of its units runs: one word, or "unknown".
func halogenUnit(ctx context.Context, c Config, unit string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := asHalogen(ctx, c, []string{fmt.Sprintf("XDG_RUNTIME_DIR=/run/user/%d", max(c.HalogenUID, 0))},
		c.Systemctl, "--user", "is-active", unit)
	out, _ := cmd.Output()
	w := strings.TrimSpace(firstLine(string(out)))
	if w == "" || strings.Trim(w, "abcdefghijklmnopqrstuvwxyz-") != "" {
		return "unknown"
	}
	return w
}

// systemUnit asks the system's manager about one of its units: is-enabled or is-active.
func systemUnit(ctx context.Context, c Config, verb, unit string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, _ := command(ctx, c.Systemctl, verb, unit).Output()
	w := strings.TrimSpace(firstLine(string(out)))
	if w == "" || strings.Trim(w, "abcdefghijklmnopqrstuvwxyz-") != "" {
		return "unknown"
	}
	return w
}

func firstLine(s string) string { l, _, _ := strings.Cut(s, "\n"); return l }

func memGiB(proc string) int {
	m, _ := readMem(proc)
	return int(m.Total >> 30)
}

// envLines reads KEY=VALUE lines of a settings file: the last active line of each name, and
// the names that are only commented out.
func envLines(text string) (set map[string]string, commented map[string]bool, dups []string) {
	set, commented = map[string]string{}, map[string]bool{}
	count := map[string]int{}
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 64<<10), 64<<10)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		hash := strings.HasPrefix(l, "#")
		l = strings.TrimSpace(strings.TrimPrefix(l, "#"))
		k, v, ok := strings.Cut(l, "=")
		if !ok || !validName(k) {
			continue
		}
		if hash {
			commented[k] = true
			continue
		}
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1] // as render-config strips one pair of quotes
		}
		set[k] = cut(clean(v), 512)
		count[k]++
	}
	for k, n := range count {
		if n > 1 {
			dups = append(dups, k)
		}
	}
	for k := range set {
		delete(commented, k)
	}
	return
}

// infoGet is a halos.info field: its last line, as render-config's sed | tail reads it.
func infoGet(text, key string) string {
	v := ""
	for _, l := range strings.Split(text, "\n") {
		if k, val, ok := strings.Cut(l, "="); ok && k == key {
			v = val
		}
	}
	return cut(clean(v), 200)
}

// validCheckpoint: a plain folder name, as flash-checkpoint's valid_name allows.
func validCheckpoint(n string) bool {
	if n == "" || len(n) > 255 || !(n[0] >= 'a' && n[0] <= 'z' || n[0] >= 'A' && n[0] <= 'Z' || n[0] >= '0' && n[0] <= '9') {
		return false
	}
	for _, r := range n {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func validName(k string) bool {
	if !strings.HasPrefix(k, "HALOGEN_") && !strings.HasPrefix(k, "HALOS_") {
		return false
	}
	for _, r := range k {
		if !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

func readHalogen(ctx context.Context, c Config) (HalogenStatus, error) {
	var h HalogenStatus
	h.Halogen.State = halogenUnit(ctx, c, "halogen.service")
	h.Halogen.Fetch = halogenUnit(ctx, c, "halogen-fetch.service")
	raw, err := readHalogenFile(ctx, c, filepath.Join(c.Configs, "flash-checkpoint"))
	saved := strings.Trim(clean(firstLine(raw)), " ")
	if err != nil || saved == "" {
		saved = "auto"
	}
	h.Flash.Saved = cut(saved, 80)
	h.Flash.Chosen = h.Flash.Saved
	if saved == "auto" {
		h.Flash.ByMemory = true
		h.Flash.Chosen = "official"
		if g := memGiB(c.Proc); g > 0 && g < 100 {
			if _, err := readHalogenFile(ctx, c, filepath.Join(c.Models, "flash/qwen3.8-27b/halos.info")); err == nil {
				h.Flash.Chosen = "qwen3.8-27b"
			}
		}
	}
	// render-config serves the official checkpoint instead of an own one that isn't verified
	// (or has gone): the same test, read from the folder's halos.info.
	h.Flash.Served = h.Flash.Chosen
	if h.Flash.Chosen != "official" && validCheckpoint(h.Flash.Chosen) {
		dir := filepath.Join(c.Models, "flash", h.Flash.Chosen)
		info, err := readHalogenFile(ctx, c, filepath.Join(dir, "halos.info"))
		why := ""
		switch file := infoGet(info, "checkpoint"); {
		case err != nil:
			why = "not downloaded, so Halogen serves the official checkpoint"
		case infoGet(info, "verified") != "pass":
			why = "not verified (sudo halogenctl flash verify " + h.Flash.Chosen + "), so Halogen serves the official checkpoint"
		case !hgnName.MatchString(file):
			why = "its halos.info names no checkpoint file, so Halogen serves the official checkpoint"
		default:
			if _, err := readHalogenHead(ctx, c, filepath.Join(dir, file)); err != nil {
				why = "its checkpoint file is missing, so Halogen serves the official checkpoint"
			}
		}
		if why != "" {
			h.Flash.FallbackReason, h.Flash.Served = &why, "official"
		}
	} else if h.Flash.Chosen != "official" {
		why := "not a checkpoint name, so Halogen serves the official checkpoint"
		h.Flash.FallbackReason, h.Flash.Served = &why, "official"
	}
	if g := memGiB(c.Proc); g > 0 {
		h.MemoryGiB = &g
	}
	env, _ := readHalogenFile(ctx, c, filepath.Join(c.Configs, "halogen.env"))
	set, _, dups := envLines(env)
	if id, ok := set["HALOGEN_MODEL_ID"]; ok && id != "" {
		h.ModelID, h.ModelIDSet = id, true
	} else if h.Flash.Served != "official" {
		// render-config's default for an own checkpoint: Halogen's family name for Peonist's
		// own downloads, else the folder's name (the dashboard's /health answer wins when it runs).
		h.ModelID = map[string]string{"qwen3.8-27b": "halogen-qwen3.8-27b", "qwen4-35b-a3b": "halogen-qwen4-35b-a3b"}[h.Flash.Served]
		if h.ModelID == "" {
			h.ModelID = h.Flash.Served
		}
	}
	allowed := map[string]bool{}
	if b, err := os.ReadFile(filepath.Join(c.Usr, "options.allowed")); err == nil {
		for _, n := range strings.Fields(string(b)) {
			allowed[n] = true
		}
	}
	for _, d := range dups {
		if allowed[d] {
			h.Duplicates = append(h.Duplicates, d)
		}
	}
	// As render-config: the off file (followed, like its -f), unless web search is on, which
	// keeps the key (its container reaches Halogen past the front door).
	h.APIKey = "on"
	if st, err := os.Stat(filepath.Join(c.Etc, "halos/api-key-off")); err == nil && st.Mode().IsRegular() {
		h.APIKey = "off"
		if exists(filepath.Join(c.Etc, "containers/systemd/users/970/halogen.container.d/30-web-search.conf")) {
			h.APIKey = "on (web search keeps it)"
		}
	}
	if h.Halogen.State == "unknown" && env == "" {
		return h, errors.New("couldn't ask halogen's service manager or read its settings")
	}
	return h, nil
}
