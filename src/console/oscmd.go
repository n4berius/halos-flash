package main

// The OS commands, rewritten from the old bash tools: version, upgrade, switch, rollback, npu,
// power and history (fail2ban and ups in netcmd.go).
//
// bootc does the work. Every switch passes --enforce-container-sigpolicy, an image's
// edition and kernel labels must match the tag, and each change goes into /var/lib/halos/history.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"syscall"
)

const osUsage = `usage: sudo halos version [--json]
       sudo halos upgrade [--check] [--reboot] [--yes]
       sudo halos switch alpha|stable|edge|kernel-next [--reboot] [--yes]
       sudo halos rollback [--to <release>] [--reboot] [--yes]
       sudo halos reboot [--yes]
       sudo halos npu on|off [--reboot] [--yes]
       sudo halos power [low-power|balanced|performance]
       sudo halos history
       sudo halos fail2ban [on | off | unban <address>]
       sudo halos ups [on <ups>@<server>[:<port>] [--user <name>] | off] [--yes]
       sudo halos setup [--skip]
       sudo halos ssh-unlock [on --github|--gitlab|--codeberg <user> | --key '<key>' ... | off | record] [--yes]
       sudo halos tang-unlock [on <url>... [--tpm and|or|off] [--thp <key>]... | renew [--thp <key>]... | off] [--yes]
       sudo halos ssh-passwords [on|off] [--yes]
       sudo halos https [self-signed [<name>...] | custom <certificate> <key> | off | ca] [--yes]
       sudo halos https letsencrypt <cloudflare|duckdns|porkbun|namecheap> <name>... [--email <address>] [--staging] [--yes]
       sudo halos https forget-dns [--yes]
       sudo halos hostname [<name>]
       sudo halos timezone [<Area/City> | list [<start>]]
       sudo halos network [dhcp | static <address>/<prefix> <gateway> [<dns>,...]] [--device <name>] [--yes]

Channels: alpha is test releases; stable is for production (release, the older name, works
too); edge is every change to main. Each channel also gets newer releases of the more stable
ones. rc and beta (no longer released) still work and get the same releases as stable.
kernel-next is edge with Fedora's newer test kernel instead of Fedora 45's; switch edge goes back.
npu off moves to the no-NPU edition (IOMMU off, faster prefill); npu on moves back. Both keep
the channel or release, and /srv: the NPU models stay on disk.
Changes apply at the next reboot, which stops Halogen. --reboot does it at once.
power is the firmware's power profile, and applies at once and at every boot: performance (the
default) lets the chip draw the most power, so Halogen runs fastest; balanced and low-power draw
less, run cooler and quieter, and serve slower. Without a name it shows the profile.
fail2ban shuts out, for 10 minutes, addresses that keep failing SSH logins or API keys (never this
machine or private networks); unban lets one back in; alone it shows both jails.
ups on watches a UPS that a NUT server on your network shares (such as TrueNAS's UPS service,
with Remote Monitor on), and powers this machine off cleanly when the server says the battery is
about to run out. It asks for the server's monitor password (--user: its user name, upsmon if
not given) and checks it before saving; off stops watching; alone it shows the UPS's state.
setup asks the first-boot questions (TPM, tang and SSH unlock, SSH keys only, Hugging Face token,
settings, HTTPS); --skip starts Halogen with the defaults.
ssh-unlock lets these SSH keys type the disk passphrase at boot; tang-unlock lets tang servers on
your network unlock the disk (with the TPM: and; alone: off; either: or); ssh-passwords off allows
SSH logins with keys only.
https turns on HTTPS for the API (8731) and web search (8730): self-signed uses halOS's own
authority (ca prints it for your apps), custom your own certificate, letsencrypt real certificates
for public names you own through your DNS provider's API; off goes back to plain HTTP.
hostname sets this machine's name; timezone the time zone the screen and logs show; network the
wired port's IPv4 (dhcp, or a fixed address with its gateway and name servers): if the gateway
doesn't answer within 30 seconds, the old settings come back. IPv6 stays automatic.
`

// osCommands are the commands osMain takes (main.go hands them over).
var osCommands = map[string]bool{"version": true, "upgrade": true, "switch": true, "rollback": true, "reboot": true,
	"npu": true, "power": true, "history": true, "fail2ban": true, "ups": true,
	"ssh-unlock": true, "tang-unlock": true, "ssh-passwords": true, "setup": true, "https": true,
	"hostname": true, "timezone": true, "network": true}

const (
	repoDefault   = "ghcr.io/n4berius/halos-flash"
	sigFlag       = "--enforce-container-sigpolicy"
	editionLabel  = `{{index .Labels "io.github.n4berius.halos.edition"}}`
	kernelLabel   = `{{index .Labels "io.github.n4berius.halos.kernel"}}`
	webSearchDrop = "/etc/containers/systemd/users/970/halogen.container.d/30-web-search.conf"
)

// Releases are <Halogen>-<halOS number>-<stage> (0.20.7-1-stable); older forms still have images.
var (
	releaseRe = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-(alpha|beta|rc)\.[0-9]+|-[1-9][0-9]{0,3}-(alpha|rc|stable))?$`)
	plainRe   = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	rebuildRe = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+-r[0-9]+$`)
	digestRe  = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	pinnedRe  = regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)
)

// osEnv is where the OS commands look; test hooks can move the paths, except under sudo.
type osEnv struct {
	release, history, policy, key, imageKey, sys, profile, platformProfile string
	upsHelper, upsConf, tangRecord                                         string
	httpsEtc, endpoint, lockDir                                            string        // https.env's folder; the endpoint helper; root's lock folder
	acmeWait, httpsNap                                                     time.Duration // https: Let's Encrypt's wait; one pause between tries
	u                                                                      unlockEnv
	hostnamectl, timedatectl, nmcli, ipCmd, hostFile, zoneinfo, procNet    string        // host settings (hostcmd.go)
	localtime, restorecon                                                  string        // the time zone's link; SELinux relabel (hostcmd.go)
	netWait, netNap                                                        time.Duration // network: how long the gateway may take; one pause
	eng                                                                    engineEnv     // the engine commands (enginecmd.go)
	feat                                                                   featureEnv    // records, cache, web-search (featurecmd.go)
	set                                                                    settingsEnv   // the settings screen (settingscmd.go)
	nap                                                                    time.Duration // ups on's waits: 2 naps for the start, one per login try
	uid                                                                    int
	in                                                                     *bufio.Reader
	inFile                                                                 io.Reader
	out, err                                                               io.Writer
}

// scrubHooks drops every HALOS_*/HALOGEN_* variable under sudo, so helpers never take a test hook
// (this covers a sudoers env_keep).
func scrubHooks() {
	if os.Getenv("SUDO_COMMAND") == "" {
		return
	}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "HALOS_") || strings.HasPrefix(k, "HALOGEN_") {
			os.Unsetenv(k)
		}
	}
}

func osHooks() osEnv {
	hook := func(name, def string) string {
		if os.Getenv("SUDO_COMMAND") == "" {
			if v := os.Getenv(name); v != "" {
				return v
			}
		}
		return def
	}
	e := osEnv{
		release: hook("HALOGEN_RELEASE_FILE", "/usr/share/halogen/release.env"),
		history: hook("HALOS_HISTORY", "/var/lib/halos/history"),
		policy:  hook("HALOS_POLICY", "/etc/containers/policy.json"),
		key:     hook("HALOS_KEY", "/etc/pki/containers/halos-flash.pub"), imageKey: hook("HALOS_IMAGE_KEY", "/usr/etc/pki/containers/halos-flash.pub"),
		sys:             hook("HALOGEN_SYS", "/sys"),
		profile:         hook("HALOS_PROFILE_FILE", "/etc/halos/platform-profile"),
		platformProfile: hook("HALOS_PLATFORM_PROFILE", "/usr/libexec/halogen/platform-profile"),
		upsHelper:       hook("HALOS_UPS_HELPER", "/usr/libexec/halogen/ups"),
		upsConf:         hook("HALOS_UPS_CONF", "/etc/ups/upsmon.conf"),
		tangRecord:      hook("HALOS_TANG_RECORD", "/var/lib/halos/tang-unlock.keys"),
		uid:             os.Geteuid(),
	}
	e.u = unlockEnv{
		sshUnlock: hook("HALOS_SSH_UNLOCK", "/usr/libexec/halogen/ssh-unlock"),
		tang:      hook("HALOS_TANG_UNLOCK", "/usr/libexec/halogen/tang-unlock"),
		dev:       hook("HALOGEN_DEV", "/dev"),
		keysOnly:  hook("HALOS_SSHD_DROPIN", "/etc/ssh/sshd_config.d/20-halos-keys-only.conf"),
		state:     hook("HALOGEN_STATE_DIR", "/var/lib/halogen"),
		configs:   hook("HALOGEN_CONFIGS_DIR", "/srv/configs"),
		https:     hook("HALOS_HTTPS_HELPER", "/usr/libexec/halogen/https"),
		ctl:       hook("HALOS_CTL", "/usr/bin/halos"),
		diskPass:  hook("HALOS_DISKPASS_STATE", ""),
	}
	e.nap = time.Second
	if v := hook("HALOS_UPS_NAP_MS", ""); v != "" { // the tests don't wait
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			e.nap = time.Duration(n) * time.Millisecond
		}
	}
	e.hostnamectl = hook("HALOS_HOSTNAMECTL", "hostnamectl")
	e.timedatectl = hook("HALOS_TIMEDATECTL", "timedatectl")
	e.nmcli = hook("HALOS_NMCLI", "nmcli")
	e.ipCmd = hook("HALOS_IP", "ip")
	e.hostFile = hook("HALOS_HOSTNAME_FILE", "/etc/hostname")
	e.zoneinfo = hook("HALOS_ZONEINFO", "/usr/share/zoneinfo")
	e.localtime = hook("HALOS_LOCALTIME", "/etc/localtime")
	e.restorecon = hook("HALOS_RESTORECON", "restorecon")
	e.procNet = hook("HALOS_PROC_NET", "/proc/net")
	e.netWait, e.netNap = 30*time.Second, 500*time.Millisecond
	if n, err := strconv.Atoi(hook("HALOS_NET_WAIT_MS", "")); err == nil && n >= 0 { // the tests don't wait
		e.netWait, e.netNap = time.Duration(n)*time.Millisecond, time.Duration(n/10)*time.Millisecond
	}
	e.httpsEtc = hook("HALOS_HTTPS_ETC", "/etc/halos")
	e.endpoint = hook("HALOS_ENDPOINT_HELPER", "/usr/libexec/halogen/endpoint")
	e.lockDir = hook("HALOS_LOCK_DIR", "/run/halos-locks") // the GPU lock's folder
	e.eng = engineHooks(hook)
	e.feat = featureHooks(hook)
	e.set = settingsHooks(hook)
	e.acmeWait, e.httpsNap = 300*time.Second, time.Second
	if n, err := strconv.Atoi(hook("HALOS_ACME_WAIT", "")); err == nil && n >= 0 {
		e.acmeWait = time.Duration(n) * time.Second
	}
	if n, err := strconv.Atoi(hook("HALOS_HTTPS_NAP_MS", "")); err == nil && n >= 0 { // the tests don't wait
		e.httpsNap = time.Duration(n) * time.Millisecond
	}
	if v := hook("HALOS_FAKE_UID", ""); v != "" { // the tests run as anyone
		if n, err := strconv.Atoi(v); err == nil {
			e.uid = n
		}
	}
	return e
}

// osRun is one run of an OS command: the parsed options and bootc's status, read once per state.
type osRun struct {
	osEnv
	rel                            map[string]string
	yes, reboot, check, skip, json bool
	to, question, upsUser, email   string
	staging                        bool
	locks                          []*os.File  // held open until halos ends (flock)
	src                            []keySource // ssh-unlock on's --github/--gitlab/--codeberg/--key
	thps                           []string    // tang-unlock's --thp, in the servers' order
	trapping                       bool        // a command's own signal handling is on (see wait)
	env                            *envRead    // halogen.env, read once a run (enginecmd.go)
	tpmMode                        string      // tang-unlock's --tpm
	st                             map[string]any
	suffix                         string         // the running edition's tag suffix
	sigs                           chan os.Signal // INT/TERM/HUP noted for a whole command (settings: checkSig)
	device                         string         // network's --device
	netStop                        func()         // network: puts the old settings back on a signal (netSwitch)
}

type osExit struct{ code int }

func (r *osRun) die(format string, a ...any) {
	fmt.Fprintf(r.err, "halos: "+format+"\n", a...)
	panic(osExit{1})
}
func (r *osRun) say(format string, a ...any) { fmt.Fprintf(r.out, format+"\n", a...) }

func osMain(e osEnv, args []string, stdin io.Reader, stdout, stderr io.Writer) (code int) {
	r := &osRun{osEnv: e}
	r.in, r.inFile, r.out, r.err = bufio.NewReader(oneByte{stdin}), stdin, stdout, stderr
	defer func() {
		if p := recover(); p != nil {
			x, ok := p.(osExit)
			if !ok {
				panic(p)
			}
			code = x.code
		}
	}()
	cmd := args[0]
	var words []string
	skip := false
	for i := 1; i < len(args); i++ {
		switch a := args[i]; a {
		case "--yes", "-y":
			r.yes = true
		case "--reboot":
			r.reboot = true
		case "--check":
			r.check = true
		case "--skip": // setup's; the old bash tool took it with any command
			skip = true
		case "--json":
			r.json = true
		case "--to":
			if i+1 >= len(args) {
				r.die("--to needs a release, such as 0.20.7-1-stable")
			}
			r.to = args[i+1]
			i++
		case "--github", "--gitlab", "--codeberg", "--key":
			if i+1 >= len(args) {
				r.die("%s needs a value", a)
			}
			r.src = append(r.src, keySource{strings.TrimPrefix(a, "--"), args[i+1]})
			i++
		case "--thp":
			if i+1 >= len(args) {
				r.die("--thp needs a key thumbprint")
			}
			r.thps = append(r.thps, args[i+1])
			i++
		case "--tpm":
			if i+1 >= len(args) {
				r.die("--tpm needs and, or or off")
			}
			r.tpmMode = args[i+1]
			i++
		case "--user":
			if i+1 >= len(args) {
				r.die("--user needs the NUT server's monitor user name")
			}
			r.upsUser = args[i+1]
			i++
		case "--email":
			if i+1 >= len(args) {
				r.die("--email needs an address")
			}
			r.email = args[i+1]
			i++
		case "--staging":
			r.staging = true
		case "--device":
			if i+1 >= len(args) {
				r.die("--device needs a network device, such as enp5s0")
			}
			r.device = args[i+1]
			i++
		case "-h", "--help":
			fmt.Fprint(stdout, osUsage)
			return 0
		default:
			if strings.HasPrefix(a, "-") {
				fmt.Fprint(stderr, osUsage)
				return 2
			}
			words = append(words, a)
		}
	}
	if r.uid != 0 {
		r.die("run it with sudo")
	}
	if r.json && cmd != "version" {
		r.die("--json goes with version")
	}
	if len(r.src) > 0 && cmd != "ssh-unlock" {
		r.die("--github, --gitlab, --codeberg and --key go with ssh-unlock on")
	}
	if len(r.thps) > 0 || r.tpmMode != "" {
		switch {
		case cmd == "tang-unlock" && len(words) > 0 && words[0] == "on":
		case cmd == "tang-unlock" && len(words) > 0 && words[0] == "renew":
			if r.tpmMode != "" {
				r.die("renew keeps the mode set up; to change it: tang-unlock on <server>... --tpm %s", r.tpmMode)
			}
		default:
			r.die("--thp and --tpm go with tang-unlock on")
		}
	}
	if (r.email != "" || r.staging) && (cmd != "https" || len(words) == 0 || words[0] != "letsencrypt") {
		r.die("--email and --staging go with https letsencrypt")
	}
	if r.upsUser != "" && (cmd != "ups" || len(words) == 0 || words[0] != "on") {
		r.die("--user goes with ups on")
	}
	if r.device != "" && cmd != "network" {
		r.die("--device goes with network")
	}
	switch cmd {
	case "switch", "npu", "power", "fail2ban", "ups", "ssh-unlock", "tang-unlock", "ssh-passwords", "https",
		"hostname", "timezone", "network":
	default:
		if len(words) > 0 {
			r.die("unexpected %s (for an older release: halos rollback --to <version>)", words[0])
		}
	}
	r.skip = skip
	r.rel = releaseEnv(r.release)
	if r.rel["HALOGEN_VARIANT"] != "" && r.rel["HALOGEN_VARIANT"] != "npu" {
		r.suffix = "-no-npu"
	}
	switch cmd {
	case "history":
		r.historyCmd()
		return 0
	case "power":
		r.powerCmd(words)
		return 0
	case "fail2ban":
		r.fail2banCmd(words)
		return 0
	case "ups":
		r.upsCmd(words)
		return 0
	case "ssh-unlock":
		r.sshUnlockCmd(words)
		return 0
	case "tang-unlock":
		r.tangUnlockCmd(words)
		return 0
	case "ssh-passwords":
		r.sshPasswordsCmd(words)
		return 0
	case "setup":
		r.setupCmd()
		return 0
	case "https":
		r.httpsCmd(words)
		return 0
	case "hostname":
		r.hostnameCmd(words)
		return 0
	case "timezone":
		r.timezoneCmd(words)
		return 0
	case "network":
		r.networkCmd(words)
		return 0
	}
	r.load()
	switch cmd {
	case "version":
		r.versionCmd()
	case "upgrade":
		r.upgradeCmd()
	case "switch":
		r.switchCmd(words)
	case "rollback":
		r.rollbackCmd()
	case "reboot":
		r.rebootCmd()
	case "npu":
		r.npuCmd(words)
	}
	return 0
}

// --- bootc's status ---------------------------------------------------------------------------

func (r *osRun) load() {
	var out, errb bytes.Buffer
	cmd := exec.Command("bootc", "status", "--format=json", "--format-version=1")
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		r.err.Write(errb.Bytes())
		r.die("bootc status failed: %v", err)
	}
	r.st = map[string]any{}
	if err := json.Unmarshal(out.Bytes(), &r.st); err != nil {
		r.die("bootc status gave no JSON: %v", err)
	}
}

func jget(v any, keys ...string) any {
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func (r *osRun) queued() bool { b, _ := jget(r.st, "status", "rollbackQueued").(bool); return b }

// field of a deployment (booted, staged or rollback): ref, version, digest or timestamp.
func (r *osRun) field(dep, f string) string {
	img := jget(r.st, "status", dep, "image")
	var v any
	switch f {
	case "ref":
		v = jget(img, "image", "image")
	case "version":
		v = jget(img, "version")
	case "digest":
		v = jget(img, "imageDigest")
	case "timestamp":
		v = jget(img, "timestamp")
	}
	s, _ := v.(string)
	return clean(s)
}

// describe gives "<ref> (<version>)", or "" when there is no such deployment.
func (r *osRun) describe(dep string) string {
	ref := r.field(dep, "ref")
	if ref == "" {
		return ""
	}
	if v := r.field(dep, "version"); v != "" {
		return ref + " (" + v + ")"
	}
	return ref
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// verified: bootc checks signatures only when the image spec asks it to. Installs from before #46
// don't until one switch with the flag, which upgrade does once.
func (r *osRun) verified() bool {
	s, _ := jget(r.st, "spec", "image", "signature").(string)
	return s == "containerPolicy"
}

// needPolicy: the shipped policy rejects by default and needs halOS's key for halOS's images.
// bootc refuses --enforce-container-sigpolicy when the default accepts anything; say why first.
func (r *osRun) needPolicy() {
	restore := fmt.Sprintf("%s doesn't require halOS's signature, so bootc would refuse to check it. Restore halOS's copy: sudo cp /usr/etc/containers/policy.json /etc/containers/policy.json", r.policy)
	b, err := os.ReadFile(r.policy)
	var p struct {
		Default    []map[string]any                       `json:"default"`
		Transports map[string]map[string][]map[string]any `json:"transports"`
	}
	if err != nil || json.Unmarshal(b, &p) != nil || len(p.Default) != 1 || len(p.Default[0]) != 1 || p.Default[0]["type"] != "reject" {
		r.die("%s", restore)
	}
	ok := false
	for _, rule := range p.Transports["docker"]["ghcr.io/n4berius/halos-flash"] {
		if rule["type"] == "sigstoreSigned" && rule["keyPath"] == "/etc/pki/containers/halos-flash.pub" {
			ok = true
		}
	}
	if !ok {
		r.die("%s", restore)
	}
	if img, err := os.ReadFile(r.imageKey); err == nil {
		if have, err := os.ReadFile(r.key); err != nil || !bytes.Equal(have, img) {
			r.die("%s isn't halOS's key. Restore it: sudo cp %s %s", r.key, r.imageKey, r.key)
		}
	}
}

func (r *osRun) repo() string {
	ref := r.field("booted", "ref")
	if i := strings.LastIndex(ref, "@"); i >= 0 {
		ref = ref[:i]
	}
	if i := strings.LastIndex(ref, ":"); i >= 0 {
		ref = ref[:i]
	}
	if strings.HasSuffix(ref, "/halos-flash") {
		return ref
	}
	return repoDefault
}

// channelName names the channel a ref follows (…:rc-no-npu is rc), or "" when pinned.
func channelName(ref string) string {
	t := ref[strings.LastIndex(ref, "/")+1:]
	i := strings.LastIndex(t, ":")
	if i < 0 {
		return ""
	}
	t = strings.TrimSuffix(t[i+1:], "-no-npu")
	switch t {
	case "alpha", "beta", "rc", "stable", "edge", "kernel-next", "linux-next":
		return t
	case "latest":
		return "stable"
	}
	return ""
}

// nextDep is what boots next: the staged image if there is one, else the running one.
func (r *osRun) nextDep() string {
	if r.field("staged", "ref") != "" {
		return "staged"
	}
	return "booted"
}

// nextSuffix is the edition of what boots next, as a tag suffix, so switch and rollback --to keep
// a staged npu on|off. A digest's edition comes from the registry: "?" when it has no label, "!"
// when unreachable, since a guess could set the IOMMU against what was asked.
func (r *osRun) nextSuffix() string {
	if r.nextDep() != "staged" {
		return r.suffix
	}
	t := r.field("staged", "ref")
	t = t[strings.LastIndex(t, "/")+1:]
	switch {
	case strings.Contains(t, "@"):
		switch r.stagedEdition() {
		case "npu":
			return ""
		case "no-npu":
			return "-no-npu"
		case "error":
			return "!"
		}
		return "?"
	case strings.Contains(t, ":") && strings.HasSuffix(t, "-no-npu"):
		return "-no-npu"
	case strings.Contains(t, ":"):
		return ""
	}
	return "?"
}

func authArgs() []string {
	if unix.Access("/etc/ostree/auth.json", unix.R_OK) == nil {
		return []string{"--authfile", "/etc/ostree/auth.json"}
	}
	return nil
}

func keepOnly(s, allowed string) string {
	return strings.Map(func(c rune) rune {
		if strings.ContainsRune(allowed, c) {
			return c
		}
		return -1
	}, s)
}

const (
	lowerLetters = "abcdefghijklmnopqrstuvwxyz"
	lowerDigits  = lowerLetters + "0123456789"
	letterDigits = lowerDigits + "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
)

// stagedEdition is the staged image's edition label, "" when none, "error" when unreachable.
func (r *osRun) stagedEdition() string {
	ref := r.field("staged", "ref")
	if !pinnedRe.MatchString(ref) {
		return ""
	}
	args := append(append([]string{"inspect"}, authArgs()...), "--no-tags", "--format", editionLabel, "docker://"+ref)
	out, err := exec.Command("skopeo", args...).Output()
	if err != nil {
		return "error"
	}
	return keepOnly(string(out), "abcdefghijklmnopqrstuvwxyz-")
}

// needSuffix is nextSuffix, or stop when it can't be told.
func (r *osRun) needSuffix() string {
	s := r.nextSuffix()
	switch s {
	case "!":
		r.die("a change pinned to one exact build is staged for the next boot: %s.\nIts edition couldn't be read from the registry: check the network, or reboot to it first, then run this again.", r.describe("staged"))
	case "?":
		r.die("a change pinned to one exact build is staged for the next boot: %s.\nIts edition can't be told (it was built before images carried an edition label), so reboot to it first, then run this again.", r.describe("staged"))
	}
	return s
}

// hasNPU: is there an AMD NPU (XDNA) in this machine? Read from PCI, which works on either edition.
func (r *osRun) hasNPU() bool {
	ds, _ := filepath.Glob(filepath.Join(r.sys, "bus/pci/devices/*"))
	for _, d := range ds {
		v, _ := os.ReadFile(filepath.Join(d, "vendor"))
		if strings.TrimRight(string(v), "\n") != "0x1022" {
			continue
		}
		dev, _ := os.ReadFile(filepath.Join(d, "device"))
		// The PCI ids the kernel's amdxdna driver takes (Strix Halo is 17f0).
		switch strings.TrimRight(string(dev), "\n") {
		case "0x1502", "0x17f0", "0x17f2", "0x17f3", "0x1b0b", "0x1b0c":
			return true
		}
	}
	return false
}

// record adds a line to the history (sudo halos history), naming the admin.
func (r *osRun) record(what, from, to string) {
	by := clean(os.Getenv("SUDO_USER"))
	if by == "" {
		by = "root"
	}
	os.MkdirAll(filepath.Dir(r.history), 0o755)
	f, err := os.OpenFile(r.history, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		fmt.Fprintf(r.err, "halos: couldn't record it in %s: %v\n", r.history, err)
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s  %-8s  %s -> %s  (by %s)\n", time.Now().UTC().Format("2006-01-02 15:04 UTC"), what, from, to, by)
}

func (r *osRun) terminal() bool {
	f, ok := r.inFile.(*os.File)
	if !ok {
		return false
	}
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	return err == nil
}

// oneByte reads a byte at a time, so nothing past the answer's line is taken from stdin: the
// commands run next read the rest.
type oneByte struct{ r io.Reader }

func (o oneByte) Read(p []byte) (int, error) {
	if len(p) > 1 {
		p = p[:1]
	}
	return o.r.Read(p)
}

func (r *osRun) readLine() (string, bool) {
	l, err := r.in.ReadString('\n')
	if err != nil && l == "" {
		return "", false
	}
	return strings.TrimRight(l, "\r\n"), true
}

// confirm asks unless --yes; without a terminal it needs --yes.
func (r *osRun) confirm(q string) {
	if r.yes {
		return
	}
	if !r.terminal() {
		r.die("nothing changed: add --yes to confirm without a terminal")
	}
	fmt.Fprintf(r.err, "%s [y/N] ", q)
	a, _ := r.readLine()
	switch a {
	case "y", "Y", "yes", "YES":
		return
	}
	r.say("Nothing changed.")
	panic(osExit{1})
}

// readGuard covers a wait for an answer: INT, TERM or HUP run cleanup and end halos with 128+n.
// end() claims the guard under the same lock, so a signal arriving just then can't exit behind
// the main goroutine's back; it is raised again with the default action.
type readGuard struct {
	mu   sync.Mutex
	sigs chan os.Signal
	done bool
}

func guardRead(cleanup func()) *readGuard {
	g := &readGuard{sigs: make(chan os.Signal, 1)}
	signal.Notify(g.sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		s, ok := <-g.sigs
		if !ok {
			return
		}
		g.mu.Lock()
		if g.done {
			g.mu.Unlock()
			syscall.Kill(os.Getpid(), s.(syscall.Signal))
			return
		}
		cleanup() // the main goroutine is still in the read; the lock is never given back
		os.Exit(128 + int(s.(syscall.Signal)))
	}()
	return g
}

func (g *readGuard) end() {
	g.mu.Lock()
	g.done = true
	signal.Stop(g.sigs)
	close(g.sigs)
	g.mu.Unlock()
}

// run runs a command with this terminal, so bootc's progress shows.
func (r *osRun) run(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = r.inFile, r.out, r.err
	return r.wait(cmd)
}

// wait runs a child to its end as bash waits for a foreground command: signals reach the child,
// so its own traps (undo, revert) run, and halos waits instead of leaving it running unseen.
// Then TERM or HUP end halos; Ctrl-C does only if the child died of it. With r.trapping set,
// wait only waits.
func (r *osRun) wait(cmd *exec.Cmd) error {
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	var err error
	if _, alone := aloneCmds.LoadAndDelete(cmd); alone && !r.trapping {
		// In a session of its own, the child gets no signal from the terminal: pass them on, and
		// keep them for the answer below.
		if cmd.Process == nil {
			if err = cmd.Start(); err != nil {
				signal.Stop(sigs)
				return err
			}
		}
		fwd := make(chan os.Signal, 4)
		done := make(chan struct{})
		go func() {
			defer close(fwd)
			for {
				select {
				case s := <-sigs:
					cmd.Process.Signal(s)
					select {
					case fwd <- s:
					default:
					}
				case <-done:
					return
				}
			}
		}()
		err = cmd.Wait()
		close(done)
		for s := range fwd {
			sigs <- s
		}
	} else if cmd.Process != nil { // already started (halogenRun reads its output first)
		err = cmd.Wait()
	} else {
		err = cmd.Run()
	}
	signal.Stop(sigs)
	if f, ok := cmd.Stdout.(*lineCleaner); ok {
		f.flush()
	}
	if f, ok := cmd.Stderr.(*lineCleaner); ok {
		f.flush()
	}
	r.drainSigs() // wait answers what came while the child ran
	if r.trapping {
		return err
	}
	for {
		select {
		case s := <-sigs:
			n := s.(syscall.Signal)
			if n != syscall.SIGINT || diedOf(err, syscall.SIGINT) {
				panic(osExit{128 + int(n)})
			}
		default:
			return err
		}
	}
}

// noteSigs defers INT/TERM/HUP for the rest of a command: checkSig, between steps, ends halos
// there so its defers run.
func (r *osRun) noteSigs() {
	r.sigs = make(chan os.Signal, 4)
	signal.Notify(r.sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
}

func (r *osRun) checkSig() {
	if r.sigs == nil {
		return
	}
	select {
	case s := <-r.sigs:
		panic(osExit{128 + int(s.(syscall.Signal))})
	default:
	}
}

func (r *osRun) drainSigs() {
	for r.sigs != nil {
		select {
		case <-r.sigs:
		default:
			return
		}
	}
}

// diedOf: the child was killed by that signal.
func diedOf(err error, sig syscall.Signal) bool {
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		return false
	}
	ws, ok := ee.Sys().(syscall.WaitStatus)
	return ok && ws.Signaled() && ws.Signal() == sig
}

// rebootLocks takes root's locks for changes a reboot must not cut short (held until halos ends);
// it names the change that holds one, or "".
func (r *osRun) rebootLocks() string {
	for _, l := range [][2]string{{"gpu", "a flash check or a Halogen restart"}, {"https", "an HTTPS change"}, {"network", "a network change"}} {
		if !r.takeLock(l[0]) {
			return l[1]
		}
	}
	return ""
}

func (r *osRun) finish() {
	if !r.reboot {
		r.say("It applies at the next reboot, which stops Halogen for a few minutes: sudo halos reboot")
		return
	}
	out, _ := asUserManager("systemctl", "is-active", "halogen-fetch.service").Output()
	if strings.TrimSpace(string(out)) == "activating" {
		r.say("Not rebooting: Halogen is downloading models (sudo halos fetch-logs). Reboot when it is done.")
		return
	}
	if l := r.rebootLocks(); l != "" {
		r.say("Not rebooting: %s is running. Reboot when it is done: sudo halos reboot", l)
		return
	}
	r.say("Rebooting now.")
	if err := r.run("systemctl", "reboot"); err != nil {
		r.die("systemctl reboot failed: %v", err)
	}
}

// remote reads an image's digest, edition, kernel and release from the registry, with bootc's
// login if any. A missing label is "".
func (r *osRun) remote(ref string) (digest, edition, kernel, release string) {
	args := append(append([]string{"inspect"}, authArgs()...), "--no-tags", "--format",
		"{{.Digest}} "+editionLabel+" "+kernelLabel+` {{index .Labels "org.opencontainers.image.version"}}`, "docker://"+ref)
	out, err := exec.Command("skopeo", args...).CombinedOutput()
	if err != nil {
		lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
		if len(lines) > 3 {
			lines = lines[len(lines)-3:]
		}
		for _, l := range lines {
			fmt.Fprintln(r.err, clean(l))
		}
		r.die("could not read %s from the registry. Is there a release for it yet, and is the network up?", ref)
	}
	f := strings.SplitN(clean(strings.TrimRight(string(out), "\n")), " ", 4)
	for len(f) < 4 {
		f = append(f, "")
	}
	return f[0], f[1], f[2], f[3]
}

// switchTo switches to another image after asking. With pin it uses the exact digest, so the
// machine stays on that build even if the tag moves.
func (r *osRun) switchTo(what, target string, pin bool) {
	digest, edition, kernel, release := r.remote(target)
	if !digestRe.MatchString(digest) {
		r.die("the registry gave no usable digest for %s", target)
	}
	// The image's edition label must match the tag's. A digest keeps its edition.
	want := "npu"
	switch {
	case strings.Contains(target, "@sha256:"):
		want = edition
	case strings.HasSuffix(target, "-no-npu"):
		want = "no-npu"
	}
	switch edition {
	case "": // built before images carried the label
	case "npu", "no-npu":
		if edition != want {
			r.die("%s is the %s edition in the registry, not %s; nothing changed", target, edition, want)
		}
	default:
		r.die("%s has an edition label halos doesn't know (%s); nothing changed", target, keepOnly(edition, lowerDigits+".-"))
	}
	// The same for the kernel: one key signs both, so a channel tag moved onto a kernel-next
	// build would otherwise pass.
	wantKernel := "fedora"
	switch {
	case strings.Contains(target, "@sha256:"):
		wantKernel = kernel
	case strings.HasSuffix(target, ":kernel-next"), strings.HasSuffix(target, ":kernel-next-no-npu"):
		wantKernel = "next"
	}
	switch kernel {
	case "":
	case "fedora", "next":
		if kernel != wantKernel {
			r.die("%s has the %s kernel in the registry, not %s; nothing changed", target, kernel, wantKernel)
		}
	default:
		r.die("%s has a kernel label halos doesn't know (%s); nothing changed", target, keepOnly(kernel, lowerDigits+".-"))
	}
	from := r.describe("booted")
	r.say("Now:   %s", from)
	if s := r.describe("staged"); s != "" {
		r.say("Staged for the next boot, and replaced by this: %s", s)
	}
	r.say("After: %s (%s)", target, release)
	r.needPolicy()
	r.confirm(or(r.question, "Switch to it?"))
	if pin {
		target = r.repo() + "@" + digest
	}
	if err := r.run("bootc", "switch", sigFlag, target); err != nil {
		r.die("bootc did not switch; nothing changed. If it says the image was rejected, that image isn't signed with halOS's key: this machine takes only signed images, and releases before 0.19.1-alpha.3 aren't signed.")
	}
	r.load()
	staged := or(r.describe("staged"), target+" ("+release+")")
	if d := r.field("staged", "digest"); d != "" && d != digest {
		r.say("Note: the image changed in the registry just now; staged instead: %s", staged)
	}
	// Warn when a tag points back at an older build (a registry rollback). Only on upgrade, since
	// other channels and editions are built at other times.
	if what == "upgrade" && r.olderStaged() {
		r.warnOlder()
		r.say("Its channel may have moved back. Check with sudo halos version before rebooting; sudo bootc rollback undoes the staging.")
		r.reboot = false
	}
	r.record(what, from, staged)
	r.finish()
}

// olderStaged: ISO times sort as text.
func (r *osRun) olderStaged() bool {
	s := r.field("staged", "timestamp")
	return s != "" && s < r.field("booted", "timestamp")
}
func (r *osRun) warnOlder() {
	r.say("Warning: the staged image was built before the one running (%s vs %s).", r.field("staged", "timestamp"), r.field("booted", "timestamp"))
}

// --- the commands -----------------------------------------------------------------------------

// osDep is one deployment in version --json; a field bootc doesn't give is null, as before.
type osDep struct {
	Ref     *string `json:"ref"`
	Version *string `json:"version"`
	Digest  *string `json:"digest"`
	Built   *string `json:"built"`
}

func (r *osRun) dep(d string) *osDep {
	if jget(r.st, "status", d, "image") == nil {
		return nil
	}
	f := func(name string) *string {
		key := map[string][]string{"ref": {"image", "image"}, "version": {"version"}, "digest": {"imageDigest"}, "timestamp": {"timestamp"}}[name]
		if _, ok := jget(jget(r.st, "status", d, "image"), key...).(string); !ok {
			return nil
		}
		v := r.field(d, name)
		return &v
	}
	return &osDep{f("ref"), f("version"), f("digest"), f("timestamp")}
}

func (r *osRun) versionCmd() {
	ch := channelName(r.field("booted", "ref"))
	rel := or(r.rel["HALOS_RELEASE"], r.field("booted", "version"))
	if r.json {
		// The same facts for scripts and the console. Text from the images' labels is cleaned.
		v := struct {
			Release string  `json:"release"`
			Edition string  `json:"edition"`
			Kernel  string  `json:"kernel"`
			Channel *string `json:"channel"`
			Halogen struct {
				Version string `json:"version"`
				Image   string `json:"image"`
			} `json:"halogen"`
			SignaturesChecked bool   `json:"signatures_checked"`
			RollbackQueued    bool   `json:"rollback_queued"`
			Booted            *osDep `json:"booted"`
			Staged            *osDep `json:"staged"`
			Rollback          *osDep `json:"rollback"`
		}{Release: rel, Edition: or(r.rel["HALOGEN_VARIANT"], "unknown"), Kernel: or(r.rel["HALOS_KERNEL"], "fedora"),
			SignaturesChecked: r.verified(), RollbackQueued: r.queued(),
			Booted: r.dep("booted"), Staged: r.dep("staged"), Rollback: r.dep("rollback")}
		if ch != "" {
			v.Channel = &ch
		}
		v.Halogen.Version, v.Halogen.Image = or(r.rel["HALOGEN_VERSION"], "unknown"), or(r.rel["HALOGEN_IMAGE"], "unknown")
		enc := json.NewEncoder(r.out)
		enc.SetIndent("", "  ")
		enc.Encode(v)
		return
	}
	r.say("halOS %s, %s edition", rel, or(r.rel["HALOGEN_VARIANT"], "unknown"))
	if ch != "" {
		r.say("Channel:   %s", ch)
	} else {
		r.say("Channel:   none, pinned to this release (follow one with: sudo halos switch stable)")
	}
	r.say("Halogen:   %s (%s)", or(r.rel["HALOGEN_VERSION"], "unknown"), or(r.rel["HALOGEN_IMAGE"], "unknown"))
	r.say("Image:     %s", r.field("booted", "ref"))
	r.say("Digest:    %s", r.field("booted", "digest"))
	r.say("Built:     %s", r.field("booted", "timestamp"))
	if channelName(r.field(r.nextDep(), "ref")) == "linux-next" {
		r.say("Channel ended: linux-next has merged into main and gets no more updates; sudo halos switch edge")
	}
	if t, err := time.Parse(time.RFC3339, r.field("booted", "timestamp")); err == nil && r.field("staged", "ref") == "" {
		if d := int(time.Since(t).Hours() / 24); d > oldImageDays {
			if ch == "" {
				r.say("Old image: built %d days ago; pinned releases get no fixes: follow a channel (sudo halos switch stable)", d)
			} else {
				r.say("Old image: built %d days ago; security fixes arrive only with an update (sudo halos upgrade)", d)
			}
		}
	}
	if r.queued() {
		r.say("Next boot: %s (rollback queued)", r.describe("rollback"))
	} else {
		r.say("Next boot: %s", or(r.describe("staged"), "no change staged"))
	}
	r.say("Rollback:  %s", or(r.describe("rollback"), "none"))
	if r.verified() {
		r.say("Signatures: checked on every update (halOS's key)")
	} else {
		r.say("Signatures: not checked yet; sudo halos upgrade turns it on")
	}
}

var noChangesRe = regexp.MustCompile(`(?im)^no changes in`)

func (r *osRun) upgradeCmd() {
	if r.queued() && !r.check {
		r.die("a rollback is queued for the next boot, and a staged image would boot instead of it. Restart first (sudo halos reboot), then run this again.")
	}
	if !r.verified() {
		// Once per machine: turn the signature check on with a switch to the same name, which
		// also fetches the newest image.
		ref := r.field(r.nextDep(), "ref")
		name := ref
		if i := strings.LastIndex(name, "@"); i >= 0 {
			name = name[:i]
		}
		if i := strings.LastIndex(name, ":"); i >= 0 {
			name = name[:i]
		}
		r.say("This machine doesn't check halOS's signature on its updates yet. This upgrade turns it on:")
		r.say("from then on it takes only images signed with halOS's key.")
		if r.check {
			r.say("Check skipped; turn it on with: sudo halos upgrade")
			return
		}
		r.question = "Download the newest image of this name and check its signature from now on?"
		r.switchTo("upgrade", r.repo()+strings.TrimPrefix(ref, name), false)
		return
	}
	r.needPolicy()
	if channelName(r.field(r.nextDep(), "ref")) == "" {
		r.say("Note: this machine is pinned to one release, so an upgrade finds nothing newer. To follow new releases: sudo halos switch <channel>")
	}
	found, err := exec.Command("bootc", "upgrade", "--check").CombinedOutput()
	if err != nil {
		r.err.Write(found)
		r.die("bootc could not check for updates")
	}
	r.out.Write(found)
	// "No changes in: <image>" means nothing to stage, so don't ask. Any other answer goes on.
	if noChangesRe.Match(found) {
		if d := r.field("staged", "digest"); d != "" && d != r.field("booted", "digest") {
			r.say("An update is already staged: %s. Reboot to use it: sudo halos reboot", r.describe("staged"))
		} else {
			r.say("Already up to date.")
		}
		return
	}
	if r.check {
		return
	}
	from, before := r.describe("booted"), r.field("staged", "digest")
	r.say("Now:   %s", from)
	r.confirm("Download and stage the newest release on this channel?")
	if err := r.run("bootc", "upgrade"); err != nil {
		r.die("bootc upgrade failed")
	}
	r.load()
	after := r.field("staged", "digest")
	if after == "" || after == before {
		r.say("No new update was staged.")
		return
	}
	r.record("upgrade", from, r.describe("staged"))
	if r.olderStaged() {
		r.warnOlder()
		r.say("Its channel may have moved back. Check with sudo halos version before rebooting.")
	}
	r.finish()
}

func (r *osRun) switchCmd(words []string) {
	if len(words) != 1 {
		r.die("which channel? alpha, stable, edge or kernel-next")
	}
	if r.queued() && !r.check {
		r.die("a rollback is queued for the next boot, and a staged image would boot instead of it. Restart first (sudo halos reboot), then run this again.")
	}
	var ch string
	switch words[0] {
	case "alpha", "beta", "rc", "edge", "kernel-next":
		ch = words[0]
	case "release", "stable", "latest":
		ch = "stable"
	case "linux-next":
		r.die("linux-next has merged into main and gets no more updates: use edge")
	default:
		r.die("unknown channel %s: use alpha, stable, edge or kernel-next", clean(words[0]))
	}
	// Machines that followed beta or rc keep working: stable releases move both tags too.
	if ch == "beta" || ch == "rc" {
		r.say("Note: %s releases are no longer made; %s gets the same releases as stable.", ch, ch)
	}
	if ch == "kernel-next" {
		r.say("Note: kernel-next is edge with Fedora's newer test kernel instead of Fedora 45's. To go back: sudo halos switch edge (or rollback, before any upgrade on kernel-next).")
	}
	// Compared with what boots next: a staged switch to another channel can be undone this way.
	if ch == channelName(r.field(r.nextDep(), "ref")) {
		r.say("Already on %s. For its newest release: sudo halos upgrade", ch)
		return
	}
	sfx := r.needSuffix()
	r.switchTo("switch", r.repo()+":"+ch+sfx, false)
}

func (r *osRun) rollbackCmd() {
	// Web search's drop-in names a network file older images lack, and Quadlet then makes no
	// halogen.service at all.
	if _, err := os.Lstat(webSearchDrop); err == nil {
		r.say("Note: web search is on. An image from before web search can't start Halogen with it on. Turn it off first (sudo halos web-search off), or after the rollback remove %s.", webSearchDrop)
	}
	// A preview's drop-in names the preview image, which an image from before previews would
	// start with Flash settings, and a release with other preview pins refuses until use again.
	if _, err := os.Lstat(r.feat.previewDrop); err == nil {
		r.say("Note: a preview model is on. An older image may not start Halogen with it on. Turn it off first (sudo halos preview off), or after the rollback remove %s.", r.feat.previewDrop)
	}
	if r.to != "" {
		if !releaseRe.MatchString(r.to) {
			r.die("not a release: %s (such as 0.20.7-1-stable or 0.20.7-2-alpha)", clean(r.to))
		}
		// A plain version (0.20.7) is followed, not pinned: it gets stable releases and weekly
		// rebuilds. Every other release is pinned.
		pin := true
		if plainRe.MatchString(r.to) {
			pin = false
			r.say("This follows %s: the newest stable release on Halogen %s and its weekly rebuild. Follow a channel again later with: sudo halos switch <channel>", r.to, r.to)
		} else {
			r.say("This pins the machine to %s; follow a channel again later with: sudo halos switch <channel>", r.to)
			// An exact release never gets the weekly rebuild with Fedora's fixes; the plain version does.
			if strings.HasSuffix(r.to, "-stable") {
				v, _, _ := strings.Cut(r.to, "-")
				r.say("An exact release gets no weekly Fedora fixes. To stay on this Halogen version with them: sudo halos rollback --to %s", v)
			}
		}
		sfx := r.needSuffix()
		r.switchTo("rollback", r.repo()+":"+r.to+sfx, pin)
		return
	}
	if r.queued() {
		r.die("a rollback is already queued. Reboot to apply it (sudo halos reboot), or undo it with: sudo bootc rollback")
	}
	target := r.describe("rollback")
	if target == "" {
		r.die("there is no previous image to go back to. Older releases: sudo halos history, then halos rollback --to <version>")
	}
	from := r.describe("booted")
	r.say("Now:   %s", from)
	r.say("After: %s", target)
	if s := r.describe("staged"); s != "" {
		r.say("This drops the update staged for the next boot: %s", s)
	}
	r.confirm("Go back to it?")
	if err := r.run("bootc", "rollback"); err != nil {
		r.die("bootc rollback failed")
	}
	r.record("rollback", from, target)
	r.finish()
}

// rebootCmd restarts the machine into what boots next (a staged update or a queued rollback),
// recorded in the history; the console's Updates group runs it through halosd.
func (r *osRun) rebootCmd() {
	if r.check || r.to != "" || r.reboot {
		r.die("reboot takes only --yes")
	}
	next := ""
	if r.nextDep() == "staged" {
		next = r.describe("staged") + " (update staged)"
	}
	if r.queued() {
		next = r.describe("rollback") + " (rollback queued)"
	}
	r.say("Now:       %s", r.describe("booted"))
	r.say("Next boot: %s", or(next, "the same image"))
	r.say("Halogen stops until the machine is back, a few minutes. Background downloads (sudo halos pulls) end too.")
	r.confirm("Restart the machine now?")
	// A refusal is an error here (finish only notes it): the console shows it as one.
	out, _ := asUserManager("systemctl", "is-active", "halogen-fetch.service").Output()
	if strings.TrimSpace(string(out)) == "activating" {
		r.die("not restarting: Halogen is downloading models (sudo halos fetch-logs). Restart when it is done.")
	}
	if l := r.rebootLocks(); l != "" {
		fmt.Fprintf(r.err, "halos: not restarting: %s is running; wait for it to end, then try again.\n", l)
		panic(osExit{75})
	}
	// Recorded first: once systemctl has asked, this process may be stopped at any moment.
	r.record("reboot", r.describe("booted"), or(next, "same image"))
	r.say("Restarting now.")
	if err := r.run("systemctl", "reboot"); err != nil {
		r.record("reboot", "failed", fmt.Sprint(err))
		r.die("systemctl reboot failed: %v", err)
	}
}

func (r *osRun) npuCmd(words []string) {
	if len(words) != 1 {
		r.die("npu on or npu off?")
	}
	var want, add string
	switch words[0] {
	case "on":
		want = "npu"
	case "off":
		want, add = "no-npu", "-no-npu"
	default:
		r.die("npu on or npu off, not %s", clean(words[0]))
	}
	if r.queued() {
		r.die("a rollback is queued for the next boot. Reboot first, then run this again.")
	}
	next := r.nextDep()
	now := "npu"
	if r.needSuffix() != "" {
		now = "no-npu"
	}
	if want == now {
		if next == "staged" {
			r.say("Already the %s edition at the next boot.", want)
		} else {
			r.say("Already the %s edition.", want)
		}
		return
	}
	// Keep the channel, or the exact release the machine is pinned to.
	var target string
	pin := false
	if ch := channelName(r.field(next, "ref")); ch != "" {
		if ch == "linux-next" {
			ch = "edge" // linux-next merged into main; its tags no longer move.
		}
		target = r.repo() + ":" + ch + add
	} else {
		tag := r.field(next, "ref")
		tag = tag[strings.LastIndex(tag, "/")+1:]
		switch {
		case strings.Contains(tag, "@"):
			// Pinned by digest: the release is the next boot's version label.
			tag = r.field(next, "version")
		case strings.Contains(tag, ":"):
			tag = strings.TrimSuffix(tag[strings.LastIndex(tag, ":")+1:], "-no-npu")
		default:
			tag = ""
		}
		tag = or(tag, r.rel["HALOS_RELEASE"])
		// A stable rebuild (0.20.6-r2) is published under its plain version.
		if rebuildRe.MatchString(tag) {
			tag = tag[:strings.LastIndex(tag, "-r")]
		}
		// Every new-style release (0.20.7-1-stable) has an exact tag for both editions.
		if !releaseRe.MatchString(tag) {
			r.die("this machine follows no channel and its release (%s) has no tag for the other edition. Follow a channel first: sudo halos switch <channel>", tag)
		}
		target = r.repo() + ":" + tag + add
		// A plain version tag (0.19.0) moves with stable releases and weekly rebuilds: keep following it.
		pin = !plainRe.MatchString(tag)
	}
	if want == "no-npu" {
		r.say("The no-NPU edition turns the IOMMU off: Halogen measured 13-16%% faster prefill, and no")
		r.say("NPU models run. The IOMMU stops plugged-in devices from reading memory. Without it, a device")
		r.say("plugged into a USB4/Thunderbolt port or PCIe slot can read all of it, including the disk")
		r.say("encryption key while the machine runs. Use it only where nobody untrusted can touch the machine.")
		r.say("Your NPU models and checkpoints stay in /srv/models, so npu on needs no new download.")
		r.say("HALOGEN_NPU_* settings in halogen.env are ignored on this edition.")
	} else {
		if !r.hasNPU() {
			r.say("Warning: this machine shows no AMD NPU, so the NPU edition's NPU models can't run here.")
		}
		r.say("The NPU edition keeps the IOMMU on, which the NPU needs. Its first start downloads any")
		r.say("NPU models not already in /srv/models/npu.")
	}
	r.switchTo("npu-"+words[0], target, pin)
}

func (r *osRun) powerCmd(words []string) {
	acpi := filepath.Join(r.sys, "firmware/acpi")
	if _, err := os.Stat(filepath.Join(acpi, "platform_profile")); err != nil {
		r.die("this machine's firmware offers no power profile (no %s/platform_profile), so there is nothing to set", acpi)
	}
	nowB, _ := os.ReadFile(filepath.Join(acpi, "platform_profile"))
	now := keepOnly(string(nowB), "abcdefghijklmnopqrstuvwxyz-")
	offersB, _ := os.ReadFile(filepath.Join(acpi, "platform_profile_choices"))
	offers := keepOnly(string(offersB), "abcdefghijklmnopqrstuvwxyz -")
	chosenB, _ := os.ReadFile(r.profile)
	chosen := keepOnly(string(chosenB), "abcdefghijklmnopqrstuvwxyz-")
	if len(words) == 0 {
		r.say("Power profile: %s", now)
		r.say("Chosen:        %s", or(chosen, "performance (the default)"))
		if now != or(chosen, "performance") {
			r.say("They differ: something changed it since boot. Set it again with: sudo halos power %s", or(chosen, "performance"))
		}
		r.say("Offered:       %s", offers)
		r.say("Change it with: sudo halos power low-power|balanced|performance (applies at once, no restart)")
		return
	}
	if len(words) != 1 {
		r.die("one profile: low-power, balanced or performance")
	}
	if r.reboot || r.yes || r.check || r.skip || r.to != "" {
		r.die("power applies at once and takes no options")
	}
	want := words[0]
	switch want {
	case "low-power", "balanced", "performance":
	default:
		r.die("unknown profile: use low-power, balanced or performance")
	}
	check := exec.Command(r.platformProfile, "check", want)
	check.Stdout, check.Stderr = r.out, r.err
	if check.Run() != nil {
		r.die("this firmware does not offer %s (it offers: %s); nothing changed", want, offers)
	}
	if want == now && want == or(chosen, "performance") {
		r.say("Already %s.", want)
		return
	}
	if err := writeReplace(r.profile, []byte(want+"\n")); err != nil {
		r.die("couldn't save the choice: %v", err)
	}
	r.record("power", now, want)
	apply := exec.Command(r.platformProfile, "apply")
	apply.Stdout, apply.Stderr = r.out, r.err
	if apply.Run() != nil {
		r.die("saved %s, but the firmware did not take it; it is tried again at the next boot", want)
	}
	r.say("Power profile: %s, now and at every boot. Halogen keeps running; no restart needed.", want)
	if want != "performance" {
		r.say("Halogen serves slower at %s than at performance (sudo halos bench measures it).", want)
	}
}

// writeReplace writes a root file whole through a new name in the same folder, then renames it.
func writeReplace(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Chmod(0o644)
	}
	if err == nil {
		err = f.Sync() // a power cut right after must not leave an empty file
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
		return err
	}
	if d, derr := os.Open(filepath.Dir(path)); derr == nil { // the rename itself, on disk
		d.Sync()
		d.Close()
	}
	return nil
}

func (r *osRun) historyCmd() {
	b, err := os.ReadFile(r.history)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		r.die("couldn't read %s: %v", r.history, err)
	}
	if len(b) == 0 {
		r.say("No changes recorded yet. Changes made with halos are listed here.")
		return
	}
	r.out.Write(b)
}
