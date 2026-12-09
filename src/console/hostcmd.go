package main

// Host settings (the owner's end state: everything from the console, no shell): the machine's
// name, its time zone and its wired network (IPv4: DHCP or a fixed address). systemd's hostnamed
// and timedated and NetworkManager do the work; this checks what is asked, says what changes,
// and for the network puts the old settings back when the gateway stops answering.

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var (
	// A host name: labels of a-z, 0-9 and dashes, not starting or ending with a dash, joined by
	// dots; at most 63 characters (systemd allows 64; DHCP and mDNS cut at 63).
	hostLabelRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	// A time zone: Area/City, Area/Region/City, or a plain name such as UTC.
	tzRe = regexp.MustCompile(`^[A-Za-z0-9_+-]{1,32}(/[A-Za-z0-9_+-]{1,32}){0,2}$`)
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
	if want == now {
		r.say("Already %s.", want)
		return
	}
	if err := quietOut(r, r.hostnamectl, "hostname", want); err != nil {
		r.die("hostnamectl refused it, so nothing changed: %v", err)
	}
	r.record("hostname", or(now, "-"), want)
	r.say("Host name: %s.", want)
	r.say("The login screen, the address shown for Halogen and HTTPS's self-signed names follow within a minute.")
	r.say("Apps that reach this machine by its old name need the new one (or its address).")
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

// --- time zone --------------------------------------------------------------------------------

func (r *osRun) timezoneCmd(words []string) {
	show := func(p string) string {
		out, _ := exec.Command(r.timedatectl, "show", "-p", p, "--value").Output()
		return cut(clean(strings.TrimSpace(string(out))), 60)
	}
	now := show("Timezone")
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
	if fi, err := os.Stat(filepath.Join(r.zoneinfo, want)); err != nil || !fi.Mode().IsRegular() {
		r.die("there is no time zone %s (sudo halos timezone list shows them)", want)
	}
	if want == now {
		r.say("Already %s.", want)
		return
	}
	if err := quietOut(r, r.timedatectl, "set-timezone", want); err != nil {
		r.die("timedatectl refused it, so nothing changed: %v", err)
	}
	r.record("timezone", or(now, "-"), want)
	r.say("Time zone: %s. The clock itself doesn't move; times on the screen and in logs now show in it.", want)
}

// --- network ----------------------------------------------------------------------------------

// netConf is a connection's IPv4 settings as NetworkManager keeps them.
type netConf struct {
	method, addresses, gateway, dns, ignoreAutoDNS string
}

func (n netConf) args() []string {
	return []string{"ipv4.method", n.method, "ipv4.addresses", n.addresses, "ipv4.gateway", n.gateway,
		"ipv4.dns", n.dns, "ipv4.ignore-auto-dns", n.ignoreAutoDNS}
}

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

// parseStatic checks <address>/<prefix> <gateway> [<dns>[,<dns>]...] (IPv4; name servers may
// be IPv6). The gateway must lie in the address's network, and neither may be its network or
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
			if x == nil || !ipv6ish.MatchString(d) || x.IsUnspecified() || x.IsMulticast() || len(p.dns) == 3 {
				return p, fmt.Errorf("%q isn't a list of up to 3 name server addresses, such as 192.168.1.1,9.9.9.9", cut(clean(words[2]), 60))
			}
			p.dns = append(p.dns, x)
		}
	}
	return p, nil
}

// nm runs nmcli in terse mode with a time limit and gives its output.
func (r *osRun) nm(args ...string) (string, error) {
	cmd := exec.Command(r.nmcli, append([]string{"--terse", "--wait", "30"}, args...)...)
	out, err := cmd.Output()
	return string(out), err
}

// nmField: one field of nmcli -g, with nmcli's \: escapes undone; several values are joined by
// a comma (NetworkManager's own list form for ipv4.addresses and ipv4.dns).
func (r *osRun) nmField(field string, args ...string) string {
	out, err := r.nm(append([]string{"-g", field}, args...)...)
	if err != nil {
		return ""
	}
	v := strings.TrimRight(out, "\n")
	v = strings.ReplaceAll(v, `\:`, ":")
	v = strings.ReplaceAll(v, " | ", ",")
	return strings.ReplaceAll(v, "|", ",")
}

// netDevice is the wired device to set: --device, else the default route's, else the only
// ethernet device NetworkManager manages.
func (r *osRun) netDevice() string {
	if r.device != "" {
		return r.device
	}
	if d, _ := defaultRoute(filepath.Join(r.procNet, "route")); d != "" {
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
	r.die("no default route and %d wired devices (%s): name one with --device", len(eth), strings.Join(eth, ", "))
	return ""
}

// defaultRoute reads /proc/net/route: the device and gateway of the IPv4 default route.
func defaultRoute(path string) (dev string, gw net.IP) {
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
		if flags&1 == 0 { // RTF_UP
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

func (r *osRun) networkCmd(words []string) {
	dev := r.netDevice()
	if !nameRe.MatchString(dev) || len(dev) > 15 {
		r.die("%q isn't a network device name", cut(clean(dev), 30))
	}
	uuid := ""
	if out, err := r.nm("-f", "DEVICE,UUID", "connection", "show", "--active"); err == nil {
		for _, l := range strings.Split(out, "\n") {
			if d, u, ok := strings.Cut(l, ":"); ok && d == dev {
				uuid = u
			}
		}
	}
	uuidRe := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	old := netConf{
		method:        r.nmField("ipv4.method", "connection", "show", uuid),
		addresses:     r.nmField("ipv4.addresses", "connection", "show", uuid),
		gateway:       r.nmField("ipv4.gateway", "connection", "show", uuid),
		dns:           r.nmField("ipv4.dns", "connection", "show", uuid),
		ignoreAutoDNS: r.nmField("ipv4.ignore-auto-dns", "connection", "show", uuid),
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
	if !uuidRe.MatchString(uuid) {
		r.die("%s has no active connection to change (is the cable in?)", dev)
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
		want = netConf{method: "auto", ignoreAutoDNS: "no"}
	case "static":
		p, err := parseStatic(words[1:])
		if err != nil {
			r.die("%v", err)
		}
		var dns []string
		for _, d := range p.dns {
			dns = append(dns, d.String())
		}
		if len(dns) == 0 { // keep the name servers the link uses now
			for _, d := range strings.Split(dnsNow, ",") {
				if x := net.ParseIP(strings.TrimSpace(d)); x != nil && len(dns) < 3 {
					dns = append(dns, x.String())
				}
			}
			if len(dns) == 0 {
				r.die("the link has no name servers now: give them, such as %s %s %s", p.addr, p.gateway, p.gateway)
			}
		}
		addr, gw = p.addr.String(), p.gateway
		want = netConf{method: "manual", addresses: addr, gateway: gw.String(), dns: strings.Join(dns, ","), ignoreAutoDNS: "yes"}
		if old == want {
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
		from = or(old.addresses, "manual")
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
// while a step runs and acted on between steps, on this goroutine.
func (r *osRun) netSwitch(dev, uuid string, old, want netConf, gw net.IP) {
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	r.trapping = true
	defer func() { r.trapping = false; r.netStop = nil }()
	putBack := func() bool {
		signal.Ignore(syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
		_, err := r.nm(append([]string{"connection", "modify", uuid}, old.args()...)...)
		if err == nil {
			_, err = r.nm("connection", "up", uuid)
		}
		return err == nil
	}
	fail := func(format string, a ...any) {
		if !putBack() {
			r.die("%s; and the settings from before couldn't be put back: at the machine, sudo halos network dhcp", strings.TrimSuffix(fmt.Sprintf(format, a...), "."))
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
	r.netStopped()
	if _, err := r.nm(append([]string{"connection", "modify", uuid}, want.args()...)...); err != nil {
		fail("NetworkManager refused the settings, so the settings from before are back")
	}
	r.netStopped()
	if _, err := r.nm("connection", "up", uuid); err != nil {
		fail("the connection didn't come up with the new settings, so the settings from before are back")
	}
	r.netStopped()
	if gw == nil { // DHCP: the gateway the router gave
		end := time.Now().Add(r.netWait)
		for gw == nil && time.Now().Before(end) {
			if d, g := defaultRoute(filepath.Join(r.procNet, "route")); d == dev {
				gw = g
				break
			}
			time.Sleep(r.netNap)
			r.netStopped()
		}
		if gw == nil {
			fail("DHCP gave no gateway within %d seconds, so the settings from before are back", int(r.netWait/time.Second))
		}
	}
	if !r.gatewayAnswers(dev, gw, r.netWait) {
		fail("the gateway %s didn't answer within %d seconds, so the settings from before are back", gw, int(r.netWait/time.Second))
	}
	r.netStopped()
}
