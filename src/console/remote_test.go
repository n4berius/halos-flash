package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func csrFor(t *testing.T) []byte {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	b, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, k)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPKI(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "api")
	now := time.Now()
	if err := ensurePKI(dir, now); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(dir)
	if st.Mode().Perm() != 0o700 {
		t.Errorf("folder mode %v", st.Mode())
	}
	for _, f := range []string{"ca.key", "ca.crt", "server.key", "server.crt"} {
		st, err := os.Stat(filepath.Join(dir, f))
		if err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", f, err, st)
		}
	}
	ca1, _, _ := loadCA(dir)
	srv1, _ := os.ReadFile(filepath.Join(dir, "server.crt"))
	if err := ensurePKI(dir, now); err != nil {
		t.Fatal(err)
	}
	srv2, _ := os.ReadFile(filepath.Join(dir, "server.crt"))
	if string(srv1) != string(srv2) {
		t.Error("a valid server certificate was replaced")
	}
	// Within 30 days of its end it is renewed; the authority never changes.
	if err := ensurePKI(dir, now.AddDate(2, 0, -10)); err != nil {
		t.Fatal(err)
	}
	srv3, _ := os.ReadFile(filepath.Join(dir, "server.crt"))
	ca2, _, _ := loadCA(dir)
	if string(srv3) == string(srv2) || !bytes.Equal(ca1.Raw, ca2.Raw) {
		t.Error("renewal: the server certificate stayed, or the authority changed")
	}
	c, _ := parseCertPEM(srv3)
	if c.CheckSignatureFrom(ca2) != nil || len(c.DNSNames) != 1 || c.DNSNames[0] != serverName {
		t.Errorf("server certificate: %v", c.DNSNames)
	}
	// A link in place of the authority is refused.
	os.Rename(filepath.Join(dir, "ca.crt"), filepath.Join(dir, "real.crt"))
	os.Symlink("real.crt", filepath.Join(dir, "ca.crt"))
	if err := ensurePKI(dir, now); err == nil {
		t.Error("a linked authority was used")
	}
}

func TestInviteEnroll(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "api")
	now := time.Now()
	for _, bad := range []string{"", "Laptop", "a b", "../x", strings.Repeat("a", 33)} {
		if _, err := newInvite(dir, bad, "admin", "", now); err == nil {
			t.Errorf("name %q accepted", bad)
		}
	}
	if _, err := newInvite(dir, "laptop", "root", "", now); err == nil {
		t.Error("role root accepted")
	}
	code, err := newInvite(dir, "laptop", "read", "", now)
	if err != nil || len(code) != 29 {
		t.Fatalf("invite: %q %v", code, err)
	}
	n := normCode(code)
	id, secret := n[:4], n[4:]
	csr := csrFor(t)

	// Wrong codes: three end the invitation.
	for i := 0; i < 2; i++ {
		if _, err := enroll(dir, id, csr, enrollMAC("WRONG", enrollReqTag, csr), now); err == nil {
			t.Fatal("a wrong MAC enrolled")
		}
	}
	if _, err := enroll(dir, id, csr, enrollMAC(secret, enrollReqTag, csr), now.Add(inviteTTL+time.Second)); err == nil {
		t.Error("an expired invitation enrolled")
	}
	if _, err := enroll(dir, id, csr, enrollMAC(secret, enrollReqTag, csr[:len(csr)-1]), now); err == nil {
		t.Error("a changed CSR enrolled")
	}
	if _, err := enroll(dir, id, csr, enrollMAC(secret, enrollReqTag, csr), now); err == nil {
		t.Error("the invitation lasted past three wrong tries")
	}

	code, _ = newInvite(dir, "laptop", "read", "", now)
	n = normCode(code)
	ans, err := enroll(dir, strings.ToLower(n[:4]), csr, enrollMAC(n[4:], enrollReqTag, csr), now)
	if err != nil || ans.Name != "laptop" || ans.Role != "read" {
		t.Fatalf("enroll: %+v %v", ans, err)
	}
	if _, err := enroll(dir, n[:4], csr, enrollMAC(n[4:], enrollReqTag, csr), now); err == nil {
		t.Error("a code worked twice")
	}
	cert, _ := parseCertPEM([]byte(ans.Cert))
	ca, _ := parseCertPEM([]byte(ans.CA))
	mac, _ := hex.DecodeString(ans.MAC)
	if string(mac) != string(answerMAC(n[4:], ca.Raw, cert.Raw, "laptop", "read")) ||
		string(mac) == string(answerMAC(n[4:], ca.Raw, cert.Raw, "laptop", "admin")) {
		t.Error("answer MAC")
	}
	if normCode("abc0-1x8 ") != "ABCOIXB" {
		t.Errorf("normCode: %q", normCode("abc0-1x8 "))
	}
	serial := cert.SerialNumber.Text(16)
	if roleOf(dir, serial, "laptop", now) != "read" || roleOf(dir, serial, "other", now) != "" ||
		roleOf(dir, "1", "laptop", now) != "" || roleOf(dir, serial, "laptop", now.AddDate(0, 0, clientDays+1)) != "" {
		t.Error("clientFor")
	}
	if _, err := newInvite(dir, "laptop", "admin", "", now); err == nil {
		t.Error("a second invitation for an enrolled name")
	}
	if err := removeClient(dir, "laptop"); err != nil || roleOf(dir, serial, "laptop", now) != "" {
		t.Errorf("remove: %v", err)
	}
	if err := removeClient(dir, "laptop"); err == nil {
		t.Error("removed twice")
	}
}

// TestRemote runs halosd with a TCP listener for laptops and the laptop side against it.
func TestRemote(t *testing.T) {
	c := daemonConfig(t)
	c.VarLib = t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	enrollPause = 0
	write(t, c.remoteFlag(), "on\n")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	var log strings.Builder
	sock := filepath.Join(t.TempDir(), "api.sock")
	ll, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	d := &daemon{c: c, acts: actions(), allowed: func(uint32) bool { return true },
		logf: func(f string, a ...any) { log.WriteString(strings.TrimSpace(strings.ReplaceAll(f, "%s", "_")) + "\n") }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error)
	go func() { done <- d.serve(ctx, ll, 0, l) }()
	// Both listeners answer, each as itself: the local one runs a local action.
	if r, err := call(ctx, sock, Request{Action: "remote", Args: []string{"on"}}); err != nil || !r.OK {
		t.Fatalf("local socket beside the remote one: %+v %v", r, err)
	}

	dir, _ := hostsDir()
	run := func(args ...string) (string, string, int) {
		var out, errw strings.Builder
		code := remoteMain(args, strings.NewReader("y\n"), &out, &errw)
		return out.String(), errw.String(), code
	}
	// enrol reads the code from stdin, never from an argument.
	enrol := func(code string, args ...string) (string, string, int) {
		var out, errw strings.Builder
		rc := remoteMain(append([]string{"enroll", addr}, args...), strings.NewReader(code+"\n"), &out, &errw)
		return out.String(), errw.String(), rc
	}

	// Without a certificate only enrolment answers.
	conf := &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true}
	r, _, err := remoteCall(ctx, conf, addr, Request{Action: "status"})
	if err != nil || r.OK || !strings.Contains(r.Error, "isn't enrolled") {
		t.Errorf("no certificate: %+v %v", r, err)
	}
	r, _, _ = remoteCall(ctx, conf, addr, Request{Action: "enroll", Args: []string{"AAAA", base64.StdEncoding.EncodeToString(csrFor(t)), "00"}})
	if r.OK {
		t.Error("enrolled with no invitation")
	}

	code, err := newInvite(c.apiDir(), "laptop", "read", "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, rc := enrol("AAAA-AAAA-AAAA-AAAA-AAAA-AAAA"); rc == 0 {
		t.Error("a wrong code enrolled")
	}
	// The old form with the code as an argument is refused before anything is sent.
	if _, errs, rc := run("enroll", addr, strings.ToLower(code)); rc != 2 || !strings.Contains(errs, "not an argument") {
		t.Errorf("code as an argument: %d %q", rc, errs)
	}
	if _, errs, rc := run("enroll", addr, "--replace", strings.ToLower(code)); rc != 2 || !strings.Contains(errs, "not an argument") {
		t.Errorf("code after --replace: %d %q", rc, errs)
	}
	if _, errs, rc := enrol(""); rc != 1 || !strings.Contains(errs, "no code") {
		t.Errorf("empty stdin: %d %q", rc, errs)
	}
	out, errs, rc := enrol(strings.ToLower(code))
	if rc != 0 || !strings.Contains(out, "Enrolled as laptop (read)") {
		t.Fatalf("enroll: %q %q", out, errs)
	}
	if st, err := os.Stat(filepath.Join(dir, "127.0.0.1", "key.pem")); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("key file: %v %v", err, st)
	}
	_, errs, rc = enrol(strings.ToLower(code))
	if rc == 0 || !strings.Contains(errs, "--replace") {
		t.Errorf("enrolled twice without --replace: %q", errs)
	}
	out, _, rc = run("machines")
	if rc != 0 || !strings.HasPrefix(out, "127.0.0.1\t"+addr) {
		t.Errorf("machines: %q", out)
	}

	// The read role: the read actions only, and not the admin-only ones (who has an account,
	// which devices exist).
	out, errs, rc = run("127.0.0.1", "list")
	if rc != 0 || !strings.Contains(out, "status") || strings.Contains(out, "clients") || strings.Contains(out, "accounts") ||
		strings.Contains(out, "power") || strings.Contains(out, "client-invite") {
		t.Errorf("list (read): %q %q", out, errs)
	}
	_, errs, rc = run("127.0.0.1", "clients")
	if rc == 0 || !strings.Contains(errs, "read role") {
		t.Errorf("clients with the read role: %q", errs)
	}
	_, errs, rc = run("127.0.0.1", "power", "balanced")
	if rc == 0 || !strings.Contains(errs, "read role") {
		t.Errorf("power with the read role: %q", errs)
	}

	// Made an admin (as if enrolled so): changes run, the local actions don't.
	cs, _ := loadClients(c.apiDir())
	cs[0].Role = "admin"
	saveJSON(filepath.Join(c.apiDir(), "clients.json"), cs)
	out, errs, rc = run("127.0.0.1", "power", "balanced")
	if rc != 0 || !strings.Contains(out, "halos power balanced") {
		t.Errorf("power as admin: %q %q", out, errs)
	}
	_, errs, rc = run("127.0.0.1", "client-invite", "other", "admin", "--yes")
	if rc == 0 || !strings.Contains(errs, "on the machine only") {
		t.Errorf("invite from a laptop: %q", errs)
	}
	_, errs, rc = run("127.0.0.1", "lockdown", "off", "--yes")
	if rc == 0 || !strings.Contains(errs, "on the machine only") {
		t.Errorf("lockdown from a laptop: %q", errs)
	}
	var nout, nerr strings.Builder
	if remoteMain([]string{"127.0.0.1", "power", "balanced"}, strings.NewReader("n\n"), &nout, &nerr) == 0 ||
		!strings.Contains(nout.String(), "Nothing changed") {
		t.Errorf("a no: %q", nout.String())
	}

	// Remote access off: every connection is closed before TLS.
	os.Remove(c.remoteFlag())
	_, errs, rc = run("127.0.0.1", "clients")
	if rc == 0 {
		t.Errorf("remote access off, still answered: %q", errs)
	}
	write(t, c.remoteFlag(), "on\n")

	// Removed: its next request is refused.
	removeClient(c.apiDir(), "laptop")
	_, errs, rc = run("127.0.0.1", "clients")
	if rc == 0 || !strings.Contains(errs, "isn't enrolled") {
		t.Errorf("after removal: %q", errs)
	}

	// A certificate from another authority doesn't get through the handshake.
	other := filepath.Join(t.TempDir(), "api")
	ensurePKI(other, time.Now())
	oc, _ := newInvite(other, "laptop", "admin", "", time.Now())
	on := normCode(oc)
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ocsr, _ := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, k)
	oa, err := enroll(other, on[:4], ocsr, enrollMAC(on[4:], enrollReqTag, ocsr), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	kder, _ := x509.MarshalPKCS8PrivateKey(k)
	ok, err := tls.X509KeyPair([]byte(oa.Cert), pemBlock("PRIVATE KEY", kder))
	if err != nil {
		t.Fatal(err)
	}
	r, _, err = remoteCall(ctx, &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, Certificates: []tls.Certificate{ok}}, addr, Request{Action: "status"})
	if err == nil && r.OK {
		t.Errorf("a stranger's certificate was accepted: %+v", r)
	}

	if !strings.Contains(log.String(), "enrolled as") || !strings.Contains(log.String(), "enrolment refused") {
		t.Errorf("log: %s", log.String())
	}
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
}

func TestTermSafe(t *testing.T) {
	if got := termSafe("a\u009b2Jb‮c"); got != `a\u009b2Jb\u202ec` {
		t.Errorf("termSafe: %q", got)
	}
	for ip, want := range map[string]bool{"127.0.0.1": true, "10.1.2.3": true, "100.100.1.1": true, "192.168.1.9": true,
		"fd00::1": true, "fe80::1": true, "::1": true, "8.8.8.8": false, "2001:db8::1": false, "100.128.0.1": false, "::ffff:10.0.0.1": true} {
		if privateAddr(&net.TCPAddr{IP: net.ParseIP(ip)}) != want {
			t.Errorf("privateAddr(%s) != %v", ip, want)
		}
	}
	for in, want := range map[string]string{"host": "host:8733", "host:9": "host:9", "::1": "[::1]:8733", "[::1]:5": "[::1]:5"} {
		if got, err := withPort(in); err != nil || got != want {
			t.Errorf("withPort(%q) = %q %v", in, got, err)
		}
	}
}

// TestInviteScreen: the Settings screen invites a laptop through halosd, shows the code, and
// lists then removes the laptop.
func TestInviteScreen(t *testing.T) {
	c := daemonConfig(t)
	c.Socket = filepath.Join(t.TempDir(), "api.sock")
	l, err := net.Listen("unix", c.Socket)
	if err != nil {
		t.Fatal(err)
	}
	fakeUsers(t, &c, usersGroup, usersPasswd, usersShadow)
	dc := c
	dc.Systemctl = filepath.Join(t.TempDir(), "systemctl")
	write(t, dc.Systemctl, "#!/bin/sh\n[ \"$*\" = 'is-active halosd-remote.socket' ] || exit 2\necho active\n")
	os.Chmod(dc.Systemctl, 0o755)
	var log strings.Builder
	d := &daemon{c: dc, acts: actions(), allowed: func(uint32) bool { return true }, logf: func(f string, a ...any) { log.WriteString(f + "\n") }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go d.serve(ctx, l, 0)

	m := newModel(context.Background(), c)
	run(m, m.readOS())
	run(m, m.readHal())
	run(m, m.readSettings())
	m.screen = screenSettings
	find := func(name string) int {
		for n, i := range m.shownSettings() {
			if m.settings[i].Name == name {
				return n
			}
		}
		t.Fatalf("no %s", name)
		return 0
	}
	m.setSel = find("Remove a device")
	m.key("enter")
	if !strings.Contains(m.notice, "nothing to choose from") {
		t.Errorf("no devices: %q", m.notice)
	}
	// Invite a device: the account first (a pick list), then the device's name.
	m.setSel = find("Invite a device")
	m.key("enter")
	if m.edit == nil || m.edit.typing || len(m.edit.pick) != 1 || m.edit.pick[0].Value != "ann" {
		t.Fatalf("accounts offered: %+v", m.edit)
	}
	m.key("enter")
	if !m.edit.second || !m.edit.typing || m.edit.first != "ann" {
		t.Fatalf("second step: %+v", m.edit)
	}
	for _, k := range []string{"m", "a", "c"} {
		m.key(k)
	}
	m.key("enter")
	if m.edit == nil || m.edit.ask == nil || m.edit.ask.Action != "device-invite" || strings.Join(m.edit.ask.Args, " ") != "ann mac" {
		t.Fatalf("no question: %+v", m.edit)
	}
	run(m, m.key("y"))
	if !strings.Contains(m.notice, "Code for mac (ann's device, admin): ") || !strings.Contains(m.notice, "halos remote enroll freyja.lan\nand type the code") ||
		!strings.Contains(m.notice, "Remote access is now on") {
		t.Fatalf("invite: %q", m.notice)
	}
	codeSeen := strings.Fields(m.notice[strings.Index(m.notice, "Code for mac (ann's device, admin): "):])[6]
	if !remoteOn(c) {
		t.Error("inviting didn't turn remote access on")
	}
	// A screen change keeps the code; it leaves the screen after two minutes.
	back := m.screen
	m.goTo((m.screen + 1) % screens)
	if !strings.Contains(m.notice, "Code for mac") {
		t.Error("a screen change hid the code")
	}
	m.goTo(back)
	m.expire()
	if !strings.Contains(m.notice, "Code for mac") {
		t.Error("the code went at once")
	}
	m.codeUntil = time.Now().Add(-time.Second)
	m.expire()
	if strings.Contains(m.notice, "Code for") || !strings.Contains(m.notice, "hidden") {
		t.Errorf("the code stayed: %q", m.notice)
	}
	// Enrol it, then remove it from the screen.
	code := codeSeen
	n := normCode(code)
	csr := csrFor(t)
	if _, err := enroll(c.apiDir(), n[:4], csr, enrollMAC(n[4:], enrollReqTag, csr), time.Now()); err != nil {
		t.Fatal(err)
	}
	run(m, m.readSettings())
	m.setSel = find("Remove a device")
	if s := m.settings[m.shownSettings()[m.setSel]]; s.Value != "mac (ann)" {
		t.Errorf("listed: %q", s.Value)
	}
	m.key("enter")
	m.key("home")
	m.key("enter")
	run(m, m.key("y"))
	if !strings.Contains(m.notice, "mac is removed") {
		t.Fatalf("remove: %q", m.notice)
	}
	if cs, _ := loadClients(c.apiDir()); len(cs) != 0 {
		t.Errorf("still enrolled: %+v", cs)
	}
}

func TestListeners(t *testing.T) {
	a, _ := net.Listen("tcp", "127.0.0.1:0")
	b, _ := net.Listen("tcp", "127.0.0.1:0")
	fa, _ := a.(*net.TCPListener).File()
	fb, _ := b.(*net.TCPListener).File()
	pa, pb := a.Addr().(*net.TCPAddr).Port, b.Addr().(*net.TCPAddr).Port
	a.Close()
	b.Close()
	files := []*os.File{fa, fb}
	local, remote, err := namedListeners(2, "remote:local", func(i int, _ string) *os.File { return files[i] })
	if err != nil || local.Addr().(*net.TCPAddr).Port != pb || remote.Addr().(*net.TCPAddr).Port != pa {
		t.Fatalf("by name: %v %v %v", local, remote, err)
	}
	local.Close()
	remote.Close()
	c, _ := net.Listen("tcp", "127.0.0.1:0")
	fc, _ := c.(*net.TCPListener).File()
	c.Close()
	local, remote, err = namedListeners(1, "", func(int, string) *os.File { return fc })
	if err != nil || local == nil || remote != nil {
		t.Errorf("unnamed: %v %v %v", local, remote, err)
	} else {
		local.Close()
	}
	t.Setenv("LISTEN_PID", "1")
	if _, _, err := listeners(); err == nil {
		t.Error("another process's sockets were taken")
	}
}

func TestSelftestOneAtATime(t *testing.T) {
	selftestMu.Lock()
	defer selftestMu.Unlock()
	if _, err := actions()["selftest"].data(context.Background(), Config{}, nil); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Errorf("a second selftest: %v", err)
	}
}

func TestTakeConn(t *testing.T) {
	var rel []func()
	for i := 0; i < perCert; i++ {
		r, ok := takeConn("cert t1", perCert)
		if !ok {
			t.Fatalf("connection %d refused", i+1)
		}
		rel = append(rel, r)
	}
	if _, ok := takeConn("cert t1", perCert); ok {
		t.Error("one connection past the cap per certificate")
	}
	if r, ok := takeConn("cert t2", perCert); !ok {
		t.Error("another certificate refused")
	} else {
		r()
	}
	rel[0]()
	r, ok := takeConn("cert t1", perCert)
	if !ok {
		t.Error("a released slot wasn't given back")
	}
	r()
	for _, r := range rel[1:] {
		r()
	}
	connMu.Lock()
	defer connMu.Unlock()
	if len(connCount) != 0 {
		t.Errorf("counts left: %v", connCount)
	}
}

func TestSelftestCached(t *testing.T) {
	selftestMu.Lock()
	selftestLast, selftestAt = map[string]any{"summary": "kept"}, time.Now().Add(-time.Minute)
	selftestMu.Unlock()
	defer func() { selftestMu.Lock(); selftestLast = nil; selftestMu.Unlock() }()
	v, err := actions()["selftest"].data(context.Background(), Config{}, nil)
	m, _ := v.(map[string]any)
	if err != nil || m["summary"] != "kept" || m["cached_seconds"] != 60 {
		t.Errorf("a selftest within 10 minutes: %v %v", v, err)
	}
	if _, ok := selftestLast["cached_seconds"]; ok {
		t.Error("the kept result was changed")
	}
}

func TestSelftestFailureNotKept(t *testing.T) {
	selftestMu.Lock()
	selftestLast, selftestAt = map[string]any{"error": "it broke"}, time.Now().Add(-11*time.Minute)
	selftestMu.Unlock()
	defer func() { selftestMu.Lock(); selftestLast = nil; selftestMu.Unlock() }()
	// With no selftest program the run fails at once: an error and no summary, never kept.
	v, _ := actions()["selftest"].data(context.Background(), Config{Halos: "/nonexistent/halos"}, nil)
	if m, _ := v.(map[string]any); m["error"] == nil || m["summary"] != nil {
		t.Fatalf("expected a failed run: %v", v)
	}
	selftestMu.Lock()
	defer selftestMu.Unlock()
	if selftestLast["error"] != "it broke" {
		t.Errorf("a cut-short run replaced the kept result: %v", selftestLast)
	}
}

// roleOf is clientFor's role, or "".
func roleOf(dir, serial, name string, now time.Time) string {
	c, _ := clientFor(dir, serial, name, now)
	return c.Role
}
