package main

// Host settings (the owner's end state: everything from the console, no shell): the machine's
// name, its time zone and its wired network (IPv4: DHCP or a fixed address). systemd's hostnamed
// and timedated and NetworkManager do the work; this checks what is asked, says what changes,
// and for the network puts the old settings back when the gateway stops answering.

import (
	"bufio"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

var (
	// A host name: labels of a-z, 0-9 and dashes, not starting or ending with a dash, joined by
	// dots; at most 63 characters (systemd allows 64; DHCP and mDNS cut at 63).
	hostLabelRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	// A time zone: Area/City, Area/Region/City, or a plain name such as UTC.
	tzRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+-]{0,31}(/[A-Za-z0-9_+-]{1,32}){0,2}$`)
)

// validHostName: a name hostnamed takes as it is and that every other machine can look up.
func validHostName(n string) bool {
	if n == "" || len(n) > 63 || n == "localhost" || strings.HasPrefix(n, "localhost.") {
		return false
	}
	digitsOnly := true
	for _, l := range strings.Split(n, ".") {
		if !hostLabelRe.MatchString(l) {
			return false
		}
		digitsOnly = digitsOnly && strings.Trim(l, "0123456789") == ""
	}
	return !digitsOnly // 10.0.0.5 is an address, not a name
}

func validTimeZone(z string) bool {
	return tzRe.MatchString(z) && !strings.Contains(z, "..")
}

// --- host name --------------------------------------------------------------------------------

func (r *osRun) hostnameCmd(words []string) {
	now := r.hostName()
	if len(words) == 0 {
		r.say("Host name: %s", or(now, "not set"))
		r.say("Change it with: sudo halos hostname <name> (a-z, 0-9 and dashes; dots for a full name such as ai.example.lan)")
		return
	}
	if len(words) != 1 {
		r.die("one name, such as ai or ai.example.lan")
	}
	want := strings.ToLower(words[0])
	if !validHostName(want) {
		r.die("%q isn't a host name: a-z, 0-9 and dashes (not first or last), dots between parts, at most 63 characters, not only digits", cut(clean(words[0]), 70))
	}
	if why := r.hostNameTaken(want); why != "" {
		r.die("%s", why)
	}
	if want == now {
		r.say("Already %s.", want)
		return
	}
	r.relabel(r.hostFile) // a wrong SELinux label here makes hostnamed refuse (see setHostName)
	if err := r.setHostName(want); err != nil {
		r.die("%v", err)
	}
	r.record("hostname", or(now, "-"), want)
	r.say("Host name: %s.", want)
	r.say("The login screen, the address shown for Halogen and HTTPS's self-signed names follow within a minute.")
	r.say("Apps that reach this machine by its old name need the new one (or its address).")
}

// hostNameTaken says why a name must not be this machine's, or "". This machine answers its own
// name itself (systemd's nss-myhostname and resolved), before DNS is asked: named after a server
// halOS talks to (the UPS's NUT server, a tang server, your SearXNG), it would talk to itself
// instead, and the unlock, the UPS's shutdown or web search would stop working. wpad and isatap
// are names other machines look up by themselves (a browser's proxy settings, an IPv6 tunnel),
// so a machine with that name would be asked by every one of them on the network.
func (r *osRun) hostNameTaken(want string) string {
	first := func(n string) string { f, _, _ := strings.Cut(n, "."); return f }
	switch first(want) {
	case "wpad", "isatap":
		return fmt.Sprintf("%q is a name other machines look up on their own (wpad: a browser's proxy settings; isatap: an IPv6 tunnel): pick another", want)
	}
	for _, s := range r.serverNames() {
		if s.name == want || first(s.name) == first(want) {
			return fmt.Sprintf("%q is the name of %s (%s): this machine would then answer for it and talk to itself. Pick another name", want, s.what, s.name)
		}
	}
	return ""
}

type namedServer struct{ what, name string }

// serverNames: the host names (not addresses) of the servers halOS's settings name: the UPS's
// NUT server, the tang servers, and your own SearXNG.
func (r *osRun) serverNames() []namedServer {
	var out []namedServer
	add := func(what, h string) {
		h = strings.TrimSuffix(strings.ToLower(strings.Trim(h, "[]")), ".")
		if h != "" && net.ParseIP(h) == nil {
			out = append(out, namedServer{what, cut(clean(h), 70)})
		}
	}
	urlHost := func(u string) string {
		if x, err := url.Parse(strings.TrimSpace(u)); err == nil {
			return x.Hostname()
		}
		return ""
	}
	if t := upsTarget(r.upsConf); t != "" { // <ups>@<host>[:port]
		if _, h, ok := strings.Cut(t, "@"); ok {
			if hh, _, err := net.SplitHostPort(h); err == nil {
				h = hh
			}
			add("the UPS's NUT server", h)
		}
	}
	if st, err := os.Lstat(r.tangRecord); err == nil && st.Mode().IsRegular() && st.Size() <= 64<<10 {
		b, _ := os.ReadFile(r.tangRecord)
		for _, l := range strings.Split(string(b), "\n") {
			if u, _, ok := strings.Cut(l, " "); ok {
				add("a tang server", urlHost(u))
			}
		}
	}
	if u := envFile(r.feat.searchConf)["HALOS_SEARCH_UPSTREAM"]; u != "" {
		add("your SearXNG", urlHost(u))
	}
	return out
}

func (r *osRun) hostName() string {
	b, _ := os.ReadFile(r.hostFile) // the static name, as hostnamed keeps it
	if n := strings.TrimSpace(firstLine(string(b))); n != "" {
		return cut(clean(n), 70)
	}
	n, _ := os.Hostname()
	return cut(clean(n), 70)
}

// quietOut runs a command, keeps its output and gives it back in the error, cleaned.
func quietOut(r *osRun, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if m := strings.TrimSpace(cut(clean(string(out)), 300)); m != "" {
			return fmt.Errorf("%s", m)
		}
	}
	return err
}

// setHostName asks hostnamed first, as every other tool does. On the first real machine with
// first-boot setup (December 2026, Fedora 45, installed by Anaconda's bootc install) hostnamed
// refused with "Not allowed to update /etc/hostname" (Red Hat knows of such an install leaving
// files there that SELinux keeps hostnamed from replacing). halos runs as root, so it then writes
// /etc/hostname itself, as hostnamed would (a new file renamed over the old, labelled again), and
// sets the running name through hostnamed's transient name, which needs no file.
func (r *osRun) setHostName(want string) error {
	err := quietOut(r, r.hostnamectl, "hostname", want)
	if err == nil {
		return nil
	}
	if !refusedByRights(err) { // any other refusal is hostnamed's own check: it stands
		return fmt.Errorf("hostnamectl refused it, so nothing changed: %v", err)
	}
	if werr := writeReplace(r.hostFile, []byte(want+"\n")); werr != nil {
		return fmt.Errorf("hostnamectl refused it (%v), and writing %s failed too (%v), so nothing changed", err, r.hostFile, werr)
	}
	r.relabel(r.hostFile)
	r.say("Note: hostnamectl refused it (%v), so halos wrote %s itself.", err, r.hostFile)
	if terr := quietOut(r, r.hostnamectl, "--transient", "hostname", want); terr != nil {
		r.say("The running name changes at the next restart (hostnamectl refused that too: %v).", terr)
	}
	return nil
}

// setTimeZone asks timedated first; when it refuses (the same machine said "Access denied"),
// halos points /etc/localtime at the zone itself, as timedated does: a new link renamed over the
// old one, labelled again. Programs see the new zone at their next time lookup; the clock doesn't
// move.
func (r *osRun) setTimeZone(want string) error {
	err := quietOut(r, r.timedatectl, "set-timezone", want)
	if err == nil {
		return nil
	}
	if !refusedByRights(err) {
		return fmt.Errorf("timedatectl refused it, so nothing changed: %v", err)
	}
	if lerr := r.linkZone(want); lerr != nil {
		return fmt.Errorf("timedatectl refused it (%v), and pointing %s at the zone failed too (%v), so nothing changed", err, r.localtime, lerr)
	}
	r.relabel(r.localtime)
	r.say("Note: timedatectl refused it (%v), so halos pointed %s at the zone itself.", err, r.localtime)
	return nil
}

// refusedByRights: the daemon was refused (D-Bus, polkit, SELinux or the file system), not the
// value. Only then does halos do the change itself, so the daemons' own checks still stand.
func refusedByRights(err error) bool {
	m := strings.ToLower(err.Error())
	for _, s := range []string{"access denied", "not allowed", "permission denied", "read-only file system"} {
		if strings.Contains(m, s) {
			return true
		}
	}
	return false
}

func (r *osRun) linkZone(want string) error {
	dir := filepath.Dir(r.localtime)
	target, err := filepath.Rel(dir, filepath.Join(r.zoneinfo, want)) // ../usr/share/zoneinfo/<zone>
	if err != nil {
		return err
	}
	var tmp string
	for try := 0; ; try++ { // a name of its own: two changes at once never take each other's
		tmp = filepath.Join(dir, fmt.Sprintf(".#%s.halos%d-%d", filepath.Base(r.localtime), os.Getpid(), time.Now().UnixNano()))
		err := os.Symlink(target, tmp)
		if err == nil {
			break
		}
		if !os.IsExist(err) || try > 5 {
			return err
		}
	}
	if err := os.Rename(tmp, r.localtime); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// relabel gives a file in /etc its SELinux label back (restorecon; it doesn't follow a link).
// Quietly nothing when restorecon or the file isn't there: the step that follows says what failed.
func (r *osRun) relabel(path string) {
	if _, err := os.Lstat(path); err != nil {
		return
	}
	if _, err := exec.LookPath(r.restorecon); err != nil {
		return
	}
	_ = exec.Command(r.restorecon, path).Run()
}

// isZoneFile: a compiled time zone (it starts with TZif). zoneinfo also holds text files
// (leapseconds, zone.tab) that a name check alone would take.
func isZoneFile(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, 4)
	n, _ := f.Read(b)
	return n == 4 && string(b) == "TZif"
}

// zoneNow: the zone /etc/localtime points at (what timedated reads too; timedated itself may
// still hold the old one for a while after halos changed the link), else timedated's answer.
func (r *osRun) zoneNow(show func(string) string) string {
	if t, err := os.Readlink(r.localtime); err == nil {
		if _, z, ok := strings.Cut(t, "zoneinfo/"); ok && validTimeZone(z) {
			return z
		}
	}
	return show("Timezone")
}

// --- time zone --------------------------------------------------------------------------------

func (r *osRun) timezoneCmd(words []string) {
	show := func(p string) string {
		out, _ := exec.Command(r.timedatectl, "show", "-p", p, "--value").Output()
		return cut(clean(strings.TrimSpace(string(out))), 60)
	}
	now := r.zoneNow(show)
	if len(words) == 0 {
		r.say("Time zone: %s", or(now, "UTC"))
		sync := show("NTPSynchronized")
		switch sync {
		case "yes":
			r.say("Clock:     synchronised over the network")
		case "no":
			r.say("Clock:     not synchronised yet (the time servers haven't answered)")
		}
		r.say("Change it with: sudo halos timezone <Area/City> (sudo halos timezone list shows them)")
		return
	}
	if words[0] == "list" {
		if len(words) > 2 {
			r.die("list takes one start at most, such as Europe")
		}
		out, err := exec.Command(r.timedatectl, "list-timezones", "--no-pager").Output()
		if err != nil {
			r.die("couldn't list the time zones: %v", err)
		}
		for _, z := range strings.Split(string(out), "\n") {
			if validTimeZone(z) && (len(words) == 1 || strings.HasPrefix(strings.ToLower(z), strings.ToLower(words[1]))) {
				r.say("%s", z)
			}
		}
		return
	}
	if len(words) != 1 {
		r.die("one time zone, such as Europe/Berlin or UTC")
	}
	want := words[0]
	if !validTimeZone(want) {
		r.die("%q isn't a time zone name: such as Europe/Berlin, America/New_York or UTC", cut(clean(want), 70))
	}
	if fi, err := os.Stat(filepath.Join(r.zoneinfo, want)); err != nil || !fi.Mode().IsRegular() || !isZoneFile(filepath.Join(r.zoneinfo, want)) {
		r.die("there is no time zone %s (sudo halos timezone list shows them)", want)
	}
	if want == now {
		r.say("Already %s.", want)
		return
	}
	r.relabel(r.localtime)
	if err := r.setTimeZone(want); err != nil {
		r.die("%v", err)
	}
	r.record("timezone", or(now, "-"), want)
	r.say("Time zone: %s. The clock itself doesn't move; times on the screen and in logs now show in it.", want)
}

// --- network ----------------------------------------------------------------------------------

// netConf is a connection's IPv4 settings as NetworkManager keeps them.
type netConf struct {
	method, addresses, gateway, dns, ignoreAutoDNS, dadTimeout string
}

func (n netConf) args() []string {
	return []string{"ipv4.method", n.method, "ipv4.addresses", n.addresses, "ipv4.gateway", n.gateway,
		"ipv4.dns", n.dns, "ipv4.ignore-auto-dns", n.ignoreAutoDNS, "ipv4.dad-timeout", n.dadTimeout}
}

// dadTimeout: how long NetworkManager listens for another device answering for a fixed address
// before it uses it (ms). Its default (-1, which means 0 unless NetworkManager.conf sets one) asks
// nobody, so a fixed address another machine already has would come up and both would lose
// traffic; with a timeout the connection fails to come up and the old settings come back.
const dadTimeout = "3000"

// staticPlan is a checked fixed address: the address with its prefix, the gateway and the
// name servers (empty: keep what the link has now).
type staticPlan struct {
	addr    netip
	gateway net.IP
	dns     []net.IP
}

type netip struct {
	ip  net.IP
	net *net.IPNet
}

func (a netip) String() string { ones, _ := a.net.Mask.Size(); return fmt.Sprintf("%s/%d", a.ip, ones) }

// parseStatic checks <address>/<prefix> <gateway> [<dns>[,<dns>]...] (all IPv4: NetworkManager's
// ipv4.dns takes no IPv6 address). The gateway must lie in the address's network, and neither may be its network or
// broadcast address.
func parseStatic(words []string) (staticPlan, error) {
	var p staticPlan
	if len(words) < 2 || len(words) > 3 {
		return p, fmt.Errorf("static takes <address>/<prefix> <gateway> [<dns>,...], such as 192.168.1.20/24 192.168.1.1 192.168.1.1,9.9.9.9")
	}
	ip, n, err := net.ParseCIDR(words[0])
	if err != nil || ip.To4() == nil || !ipv4Re.MatchString(strings.SplitN(words[0], "/", 2)[0]) {
		return p, fmt.Errorf("%q isn't an IPv4 address with its prefix, such as 192.168.1.20/24", cut(clean(words[0]), 40))
	}
	ones, _ := n.Mask.Size()
	if ones < 8 || ones > 30 {
		return p, fmt.Errorf("the prefix /%d leaves no room: use 8 to 30 (most home and office networks are /24)", ones)
	}
	ip = ip.To4()
	edge := func(x net.IP) bool {
		x = x.To4()
		bcast := make(net.IP, 4)
		for i := range bcast {
			bcast[i] = n.IP[i] | ^n.Mask[i]
		}
		return x.Equal(n.IP) || x.Equal(bcast)
	}
	if edge(ip) || ip.IsLoopback() || ip.IsMulticast() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() {
		return p, fmt.Errorf("%s can't be this machine's address in %s", ip, n)
	}
	gw := net.ParseIP(words[1])
	if gw == nil || gw.To4() == nil || !ipv4Re.MatchString(words[1]) {
		return p, fmt.Errorf("%q isn't an IPv4 gateway address", cut(clean(words[1]), 40))
	}
	gw = gw.To4()
	if !n.Contains(gw) || edge(gw) || gw.Equal(ip) {
		return p, fmt.Errorf("the gateway %s must be another address in %s", gw, n)
	}
	p.addr, p.gateway = netip{ip, n}, gw
	if len(words) == 3 {
		for _, d := range strings.Split(words[2], ",") {
			x := net.ParseIP(d)
			if x == nil || x.To4() == nil || !ipv4Re.MatchString(d) || x.IsUnspecified() || x.IsMulticast() || len(p.dns) == 3 {
				return p, fmt.Errorf("%q isn't a list of up to 3 IPv4 name server addresses, such as 192.168.1.1,9.9.9.9", cut(clean(words[2]), 60))
			}
			p.dns = append(p.dns, x)
		}
	}
	return p, nil
}

// nm runs nmcli in terse mode with a time limit and gives its output; a failure carries
// nmcli's own reason, cleaned.
func (r *osRun) nm(args ...string) (string, error) {
	cmd := exec.Command(r.nmcli, append([]string{"--terse", "--wait", "30"}, args...)...)
	var errb strings.Builder
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		if m := strings.TrimSpace(cut(clean(strings.ReplaceAll(errb.String(), "\n", " ")), 300)); m != "" {
			err = fmt.Errorf("%s", m)
		}
	}
	return string(out), err
}

// unescapeNM undoes nmcli's terse escapes and joins several values with a comma (NetworkManager's
// own list form for ipv4.addresses and ipv4.dns).
func unescapeNM(v string) string {
	v = strings.ReplaceAll(v, `\:`, ":")
	v = strings.ReplaceAll(v, " | ", ",")
	v = strings.ReplaceAll(v, "|", ",")
	return strings.ReplaceAll(v, ", ", ",")
}

// nmField: one field of nmcli -g, with nmcli's \: escapes undone; several values are joined by
// a comma (NetworkManager's own list form for ipv4.addresses and ipv4.dns).
func (r *osRun) nmField(field string, args ...string) string {
	out, err := r.nm(append([]string{"-g", field}, args...)...)
	if err != nil {
		return ""
	}
	return unescapeNM(strings.TrimRight(out, "\n"))
}

// netDevice is the wired device to set: --device, else the default route's, else the only
// ethernet device NetworkManager manages.
func (r *osRun) netDevice() string {
	if r.device != "" {
		return r.device
	}
	if d, _ := defaultRoute(filepath.Join(r.procNet, "route"), ""); d != "" {
		return d
	}
	out, err := r.nm("-f", "DEVICE,TYPE", "device")
	if err != nil {
		r.die("couldn't ask NetworkManager for the devices: %v", err)
	}
	var eth []string
	for _, l := range strings.Split(out, "\n") {
		if d, t, ok := strings.Cut(l, ":"); ok && t == "ethernet" {
			eth = append(eth, d)
		}
	}
	switch len(eth) {
	case 0:
		r.die("no wired network device found")
	case 1:
		return eth[0]
	}
	r.die("no default route and %d wired devices (%s): name one with --device", len(eth), cut(clean(strings.Join(eth, ", ")), 200))
	return ""
}

// defaultRoute reads /proc/net/route: the device and gateway of the IPv4 default route with the
// lowest metric, on device only when it is given.
func defaultRoute(path, only string) (dev string, gw net.IP) {
	f, err := os.Open(path)
	if err != nil {
		return "", nil
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	best := -1
	for sc.Scan() {
		fl := strings.Fields(sc.Text())
		if len(fl) < 8 || fl[1] != "00000000" || fl[7] != "00000000" {
			continue
		}
		flags, _ := strconv.ParseUint(fl[3], 16, 32)
		if flags&1 == 0 || only != "" && fl[0] != only { // RTF_UP
			continue
		}
		metric, _ := strconv.Atoi(fl[6])
		g, err := strconv.ParseUint(fl[2], 16, 32)
		if err != nil || (best >= 0 && metric >= best) {
			continue
		}
		best, dev = metric, fl[0]
		gw = net.IPv4(byte(g), byte(g>>8), byte(g>>16), byte(g>>24)).To4() // little-endian
	}
	if !nameRe.MatchString(dev) {
		return "", nil
	}
	return dev, gw
}

// gatewayAnswers: the gateway's link address is known (ARP complete) within the wait. A packet
// to the discard port makes the kernel ask; no program (ping) is needed.
func (r *osRun) gatewayAnswers(dev string, gw net.IP, wait time.Duration) bool {
	end := time.Now().Add(wait)
	for {
		if c, err := net.DialTimeout("udp4", net.JoinHostPort(gw.String(), "9"), time.Second); err == nil {
			c.Write([]byte{0})
			c.Close()
		}
		if arpComplete(filepath.Join(r.procNet, "arp"), dev, gw) {
			return true
		}
		if time.Now().After(end) {
			return false
		}
		time.Sleep(r.netNap)
		r.netStopped()
	}
}

// arpComplete: /proc/net/arp has a complete entry (flags 0x2) for ip on dev.
func arpComplete(path, dev string, ip net.IP) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	for _, l := range strings.Split(string(b), "\n") {
		fl := strings.Fields(l)
		if len(fl) < 6 || fl[5] != dev || !net.ParseIP(fl[0]).Equal(ip) {
			continue
		}
		flags, _ := strconv.ParseUint(strings.TrimPrefix(fl[2], "0x"), 16, 32)
		if flags&2 != 0 && fl[3] != "00:00:00:00:00:00" {
			return true
		}
	}
	return false
}

// netStopped is set while a change runs: a signal puts the old settings back (netSwitch).
func (r *osRun) netStopped() {
	if r.netStop != nil {
		r.netStop()
	}
}

// networkLock: one network change at a time (the display, SSH and halosd's don't share
// halosd's own lock), held until halos ends.
func (r *osRun) networkLock() {
	r.lockFolder()
	f, err := os.OpenFile(r.lockDir+"/network.lock", os.O_WRONLY|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		r.die("can't open the network lock: %v", err)
	}
	if unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		r.die("another network change is running; wait for it to end, then try again")
	}
	r.locks = append(r.locks, f)
}

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// readConn reads the connection's type and its six IPv4 settings in one call; ok is false when
// nmcli fails or gives fewer lines (then nothing may change: the revert needs all six).
func (r *osRun) readConn(uuid string) (typ string, n netConf, ok bool) {
	out, err := r.nm("-g", "connection.type,ipv4.method,ipv4.addresses,ipv4.gateway,ipv4.dns,ipv4.ignore-auto-dns,ipv4.dad-timeout", "connection", "show", uuid)
	if err != nil {
		return "", n, false
	}
	l := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(l) != 7 {
		return "", n, false
	}
	for i := range l {
		l[i] = unescapeNM(l[i])
	}
	n = netConf{method: l[1], addresses: l[2], gateway: l[3], dns: l[4], ignoreAutoDNS: l[5], dadTimeout: l[6]}
	return l[0], n, l[1] != "" && l[5] != "" && l[6] != ""
}

func (r *osRun) networkCmd(words []string) {
	if len(words) > 0 {
		r.networkLock() // before anything is read, so "old" is never another run's half-made change
	}
	dev := r.netDevice()
	if !nameRe.MatchString(dev) || len(dev) > 15 {
		r.die("%q isn't a network device name", cut(clean(dev), 30))
	}
	uuid := ""
	if out, err := r.nm("-f", "DEVICE,UUID", "connection", "show", "--active"); err == nil {
		for _, l := range strings.Split(out, "\n") {
			if d, u, ok := strings.Cut(l, ":"); ok && d == dev && uuidRe.MatchString(u) {
				uuid = u
			}
		}
	}
	addrNow := r.nmField("IP4.ADDRESS", "device", "show", dev)
	gwNow := r.nmField("IP4.GATEWAY", "device", "show", dev)
	dnsNow := r.nmField("IP4.DNS", "device", "show", dev)
	if len(words) == 0 {
		r.say("Device:      %s", dev)
		if uuid == "" {
			r.say("Connection:  none active (is the cable in?)")
			return
		}
		_, old, _ := r.readConn(uuid)
		switch old.method {
		case "auto":
			r.say("IPv4:        DHCP (the router gives the address)")
		case "manual":
			r.say("IPv4:        fixed address")
		default:
			r.say("IPv4:        %s", or(cut(clean(old.method), 20), "unknown"))
		}
		r.say("Address:     %s", or(cut(clean(addrNow), 120), "none"))
		r.say("Gateway:     %s", or(cut(clean(gwNow), 60), "none"))
		r.say("DNS:         %s", or(cut(clean(dnsNow), 120), "none"))
		r.say("Change it with: sudo halos network dhcp | static <address>/<prefix> <gateway> [<dns>,...]")
		r.say("IPv6 stays automatic (router advertisements).")
		return
	}
	if uuid == "" {
		r.die("%s has no active connection to change (is the cable in?)", dev)
	}
	typ, old, ok := r.readConn(uuid)
	if !ok {
		r.die("couldn't read the connection's settings from NetworkManager, so nothing changed")
	}
	if typ != "802-3-ethernet" {
		r.die("the connection on %s is %q, not a wired one; halos changes only wired ports (name one with --device)", dev, cut(clean(typ), 30))
	}
	if old.method != "auto" && old.method != "manual" {
		r.die("this connection's IPv4 method is %q; halos changes only DHCP or fixed-address connections", cut(clean(old.method), 20))
	}
	var want netConf
	var gw net.IP
	var addr string
	switch words[0] {
	case "dhcp":
		if len(words) != 1 {
			r.die("dhcp takes nothing more")
		}
		if old.method == "auto" && old.addresses == "" {
			r.say("Already DHCP.")
			return
		}
		want = netConf{method: "auto", ignoreAutoDNS: "no", dadTimeout: old.dadTimeout}
	case "static":
		p, err := parseStatic(words[1:])
		if err != nil {
			r.die("%v", err)
		}
		var dns []string
		for _, d := range p.dns {
			dns = append(dns, d.String())
		}
		if len(dns) == 0 { // keep the IPv4 name servers the link uses now
			for _, d := range strings.Split(dnsNow, ",") {
				if x := net.ParseIP(strings.TrimSpace(d)); x != nil && x.To4() != nil && len(dns) < 3 {
					dns = append(dns, x.String())
				}
			}
			if len(dns) == 0 {
				r.die("the link has no IPv4 name servers now: give them, such as %s %s %s", p.addr, p.gateway, p.gateway)
			}
		}
		addr, gw = p.addr.String(), p.gateway
		want = netConf{method: "manual", addresses: addr, gateway: gw.String(), dns: strings.Join(dns, ","), ignoreAutoDNS: "yes", dadTimeout: dadTimeout}
		same := old
		same.dadTimeout = want.dadTimeout // the address check alone is no reason to drop the link
		if same == want {
			r.say("Already %s.", addr)
			return
		}
	default:
		r.die("network dhcp | static <address>/<prefix> <gateway> [<dns>,...]")
	}
	r.confirm(fmt.Sprintf("Change %s to %s? Connections over the network (SSH, laptops, apps) may drop for a moment; if the gateway doesn't answer within %d seconds, the old settings come back.",
		dev, r.netWhat(want), int(r.netWait/time.Second)))
	r.netSwitch(dev, uuid, old, want, gw)
	from := "dhcp"
	if old.method == "manual" {
		from = or(cut(clean(old.addresses), 60), "manual")
	}
	r.record("network", from, r.netWhat(want))
	if want.method == "auto" {
		r.say("%s: DHCP. Address now: %s", dev, or(cut(clean(r.nmField("IP4.ADDRESS", "device", "show", dev)), 120), "none yet"))
	} else {
		r.say("%s: %s, gateway %s, DNS %s.", dev, addr, gw, want.dns)
	}
	r.say("Apps that used the old address need the new one. HTTPS's self-signed names follow within a minute.")
}

func (r *osRun) netWhat(n netConf) string {
	if n.method == "auto" {
		return "DHCP"
	}
	return n.addresses + " via " + n.gateway
}

// netSwitch applies want and checks the gateway answers; on a failure, or INT/TERM/HUP (a
// dropped SSH session, halosd's time limit), the old settings come back. Signals are only noted

// netSwitch applies want in memory only (nmcli --temporary), checks the gateway answers, and
// only then saves it; on a failure, or INT/TERM/HUP (a dropped SSH session, halosd's time
// limit), the old settings come back. If halos is killed outright, the saved settings are still
// the old ones, so the next restart of the connection or the machine brings them back. Signals
// are only noted while a step runs and acted on between steps, on this goroutine.
func (r *osRun) netSwitch(dev, uuid string, old, want netConf, gw net.IP) {
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	r.trapping = true
	defer func() { r.trapping = false; r.netStop = nil }()
	select { // stopped before anything changed: nothing to put back
	case s := <-sigs:
		fmt.Fprintln(r.err, "halos: stopped; nothing changed")
		panic(osExit{128 + int(s.(syscall.Signal))})
	default:
	}
	modify := func(temp bool, n netConf) error {
		a := []string{"connection", "modify"}
		if temp {
			a = append(a, "--temporary")
		}
		_, err := r.nm(append(append(a, uuid), n.args()...)...)
		return err
	}
	putBack := func() bool {
		signal.Ignore(syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
		err := modify(true, old)
		if err == nil {
			_, err = r.nm("connection", "up", uuid)
		}
		return err == nil
	}
	fail := func(format string, a ...any) {
		if !putBack() {
			r.die("%s; and the settings from before couldn't be put back: at the machine, sudo halos network dhcp (or restart it: the saved settings are the old ones)", strings.TrimSuffix(fmt.Sprintf(format, a...), "."))
		}
		r.die(format, a...)
	}
	r.netStop = func() {
		select {
		case <-sigs:
			fmt.Fprintln(r.err)
			r.netStop = nil
			fail("stopped: the settings from before are back")
		default:
		}
	}
	if err := modify(true, want); err != nil {
		fail("NetworkManager refused the settings (%v), so the settings from before are back", err)
	}
	r.netStopped()
	if _, err := r.nm("connection", "up", uuid); err != nil {
		if want.method == "manual" {
			fail("the connection didn't come up with the new settings (%v; another device may already use %s), so the settings from before are back", err, want.addresses)
		}
		fail("the connection didn't come up with the new settings (%v), so the settings from before are back", err)
	}
	r.netStopped()
	if gw == nil { // DHCP: the gateway the router gave, on this device
		end := time.Now().Add(r.netWait)
		for {
			if _, g := defaultRoute(filepath.Join(r.procNet, "route"), dev); g != nil {
				gw = g
				break
			}
			if time.Now().After(end) {
				fail("DHCP gave no gateway within %d seconds, so the settings from before are back", int(r.netWait/time.Second))
			}
			time.Sleep(r.netNap)
			r.netStopped()
		}
	}
	// The gateway's neighbour entry may be left from before the change (STALE still reads as
	// complete in /proc/net/arp): drop it, so only an answer to the new settings counts.
	if err := quietOut(r, r.ipCmd, "-4", "neigh", "flush", "to", gw.String(), "dev", dev); err != nil {
		fail("couldn't clear the gateway's old neighbour entry (%v), so the settings from before are back", err)
	}
	r.netStopped()
	if !r.gatewayAnswers(dev, gw, r.netWait) {
		if want.method == "manual" { // a conflict found by NetworkManager often shows only here (IPv4 may fail)
			fail("the gateway %s didn't answer within %d seconds (or another device already uses %s), so the settings from before are back", gw, int(r.netWait/time.Second), want.addresses)
		}
		fail("the gateway %s didn't answer within %d seconds, so the settings from before are back", gw, int(r.netWait/time.Second))
	}
	r.netStopped()
	if err := modify(false, want); err != nil { // now save them
		fail("the new settings worked but couldn't be saved (%v), so the settings from before are back", err)
	}
}
