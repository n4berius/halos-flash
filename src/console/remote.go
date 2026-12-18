package main

// The laptop client over mTLS. halosd ends the TLS itself (halosd-remote.socket, TCP 8733,
// private networks), so nothing stands between a laptop's certificate and what halosd allows.
// The socket always listens (systemd can't start it from inside an action), but halosd closes
// each connection unless root's /etc/halos/remote-access exists. Without a client certificate a
// connection can only enrol; with one, each request is checked against clients.json by role.
// Inviting, removing and turning remote access on or off stay on the machine.
//
// The laptop side: `halos remote enroll <address>` reads the code (never an argument), makes a
// key and keeps the signed certificate and the machine's authority in
// ~/.config/halos/hosts/<name>; then `halos remote <name> <action> [<arg>...]` talks to halosd.

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	remotePort   = "8733"
	remoteSocket = "halosd-remote.socket"
)

func (c Config) apiDir() string { return filepath.Join(c.VarLib, "api") }

// --- the server side (halosd) ---------------------------------------------------------------

// tlsConfig reads the server certificate and the authority at each handshake, so a renewed
// certificate is used without a restart.
func (d *daemon) tlsConfig() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13, GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
		dir := d.c.apiDir()
		if err := ensurePKI(dir, time.Now()); err != nil {
			return nil, err
		}
		pkiMu.Lock() // not while ensurePKI writes a renewed key and certificate
		cert, err := tls.LoadX509KeyPair(filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key"))
		ca, _, cerr := loadCA(dir)
		pkiMu.Unlock()
		if err != nil {
			return nil, err
		}
		if cerr != nil {
			return nil, cerr
		}
		pool := x509.NewCertPool()
		pool.AddCert(ca)
		return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert},
			ClientAuth: tls.VerifyClientCertIfGiven, ClientCAs: pool, SessionTicketsDisabled: true}, nil
	}}
}

// serveRemote ends the TLS and serves the connection as a laptop's.
func (d *daemon) serveRemote(ctx context.Context, conn net.Conn) {
	defer d.conns.Done()
	defer conn.Close()
	if !remoteOn(d.c) || !privateAddr(conn.RemoteAddr()) { // off, or outside the socket's IPAddressAllow
		return
	}
	select { // handshakes in progress are capped too
	case handshakes <- struct{}{}:
	default:
		return
	}
	tc := tls.Server(conn, d.tlsConfig())
	hctx, cancel := context.WithTimeout(ctx, handshakeTime)
	err := tc.HandshakeContext(hctx)
	cancel()
	<-handshakes
	if err != nil {
		return
	}
	who := peer{remote: true, text: "laptop at " + cut(clean(conn.RemoteAddr().String()), 60)}
	pc := tc.ConnectionState().PeerCertificates
	if len(pc) == 0 { // only enrolment: a few at a time, so the LAN can't tie halosd up
		// Per address too, for these only: enrolled devices behind the same address (NAT, an
		// SSH tunnel) are held only to their own certificate's cap.
		ip := ""
		if ta, ok := conn.RemoteAddr().(*net.TCPAddr); ok {
			ip = ta.IP.String()
		}
		release, ok := takeConn("addr "+ip, perAddr)
		if !ok {
			refuseOnce(tc, "too many connections without a certificate from this address; try again in a minute")
			return
		}
		defer release()
		select {
		case anonSlots <- struct{}{}:
			defer func() { <-anonSlots }()
		default:
			return
		}
		// One request, within 10 seconds: an enrolment (anything else gets "not enrolled").
		tc.SetDeadline(time.Now().Add(10 * time.Second))
		sc := bufio.NewScanner(tc)
		sc.Buffer(make([]byte, 16<<10), 16<<10)
		if !sc.Scan() {
			return
		}
		var req Request
		r := Response{Error: "not a request"}
		if json.Unmarshal(sc.Bytes(), &req) == nil {
			r = d.handle(ctx, who, req)
		}
		json.NewEncoder(tc).Encode(r)
		return
	}
	if len(pc) > 0 {
		who.client, who.serial = pc[0].Subject.CommonName, pc[0].SerialNumber.Text(16)
		if !clientNameRe.MatchString(who.client) {
			return
		}
		who.text = "laptop " + who.client + " at " + cut(clean(conn.RemoteAddr().String()), 60)
		who.user = "remote-" + who.client // halos history
		// A removed or lapsed certificate goes at once, not after its first request, and one
		// certificate (stolen, say) holds only a few connections.
		if d.remoteRole(ctx, who).role == "" {
			refuseOnce(tc, notEnrolled)
			return
		}
		release, ok := takeConn("cert "+who.serial, perCert)
		if !ok {
			refuseOnce(tc, fmt.Sprintf("this device has %d connections open already; close one and try again", perCert))
			return
		}
		defer release()
	}
	d.loop(ctx, tc, who)
}

var cgnat = net.IPNet{IP: net.IP{100, 64, 0, 0}, Mask: net.CIDRMask(10, 32)}

// privateAddr: localhost, link-local, the private ranges and 100.64.0.0/10.
func privateAddr(a net.Addr) bool {
	ta, ok := a.(*net.TCPAddr)
	if !ok {
		return false
	}
	ip := ta.IP
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || cgnat.Contains(ip)
}

// may says whether this caller may run the action: on the machine (root) everything; a laptop
// never the local ones, and with the read role only the read actions that aren't admin-only
// (who has an account, which devices exist).
func (d *daemon) may(who peer, a action) bool {
	if !who.remote {
		return true
	}
	if a.local || who.role == "" {
		return false
	}
	if a.admin && who.role != "admin" {
		return false
	}
	return who.role == "admin" || a.data != nil
}

var (
	enrollMu    sync.Mutex // enrolment attempts one at a time, and a pause after a wrong one
	enrollPause = time.Second
	anonSlots   = make(chan struct{}, 8)  // connections without a certificate at once
	handshakes  = make(chan struct{}, 16) // TLS handshakes at once

	handshakeTime = 3 * time.Second // a LAN handshake takes milliseconds
	connMu        sync.Mutex
	connCount     = map[string]int{} // open connections per address and per certificate
)

// refuseOnce reads the client's one request (5 s at most), answers it with the error and
// closes: an answer before the request was read could reach the client as a reset.
func refuseOnce(conn net.Conn, msg string) {
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 64<<10), 64<<10)
	r := Response{Error: msg}
	if sc.Scan() {
		var req Request
		if json.Unmarshal(sc.Bytes(), &req) == nil {
			r.ID = req.ID
		}
	}
	json.NewEncoder(conn).Encode(r)
}

// At most this many open connections without a certificate per address, and per certificate.
const perAddr, perCert = 4, 4

// takeConn counts one connection under key, refused at max; release gives it back.
func takeConn(key string, max int) (release func(), ok bool) {
	connMu.Lock()
	defer connMu.Unlock()
	if connCount[key] >= max {
		return nil, false
	}
	connCount[key]++
	return func() {
		connMu.Lock()
		defer connMu.Unlock()
		if connCount[key]--; connCount[key] <= 0 {
			delete(connCount, key)
		}
	}, true
}

// enrollReq is the enrol action: Args = invitation id, the CSR (base64 DER), the HMAC (hex).
func (d *daemon) enrollReq(who peer, req Request) Response {
	r := Response{ID: req.ID}
	if !who.remote || who.client != "" || len(req.Args) != 3 {
		r.Error = "enrol only from a laptop, with an invitation code"
		return r
	}
	csr, err1 := base64.StdEncoding.DecodeString(req.Args[1])
	mac, err2 := hex.DecodeString(req.Args[2])
	if err1 != nil || err2 != nil || len(csr) > 4096 {
		r.Error = "not an enrolment request"
		return r
	}
	enrollMu.Lock()
	ans, err := enroll(d.c.apiDir(), req.Args[0], csr, mac, time.Now())
	enrollMu.Unlock()
	if err != nil {
		d.logf("%s: enrolment refused: %s", who.text, err)
		time.Sleep(enrollPause) // this connection waits; the cap on connections bounds the guesses
		r.Error = err.Error()
		return r
	}
	d.logf("%s: enrolled as %s (%s)", who.text, ans.Name, ans.Role)
	r.OK, r.Data = true, mustJSON(ans)
	return r
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`null`)
	}
	return b
}

func (c Config) remoteFlag() string { return filepath.Join(c.Etc, "halos", "remote-access") }

// remoteOn: root's flag file is there, a plain file.
func remoteOn(c Config) bool {
	st, err := os.Lstat(c.remoteFlag())
	return err == nil && st.Mode().IsRegular()
}

// remoteState is what the Settings screen shows.
func remoteState(ctx context.Context, c Config) string {
	if !remoteOn(c) {
		return "off"
	}
	if st := systemUnit(ctx, c, "is-active", remoteSocket); st != "active" {
		return "on, but " + remoteSocket + " is " + orDash(st) + ": sudo systemctl enable --now " + remoteSocket
	}
	return "on"
}

func remoteOnOff(ctx context.Context, c Config, a []string) (string, error) {
	if a[0] == "off" {
		if err := os.Remove(c.remoteFlag()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		return "Remote access is off: halosd closes every laptop's connection at once. Enrolled laptops are kept.", nil
	}
	if err := os.MkdirAll(filepath.Dir(c.remoteFlag()), 0o755); err != nil {
		return "", err
	}
	if err := writePrivate(c.remoteFlag(), []byte("on\n")); err != nil {
		return "", err
	}
	return "Remote access is on: port " + remotePort + ", private networks only, enrolled laptops only.", nil
}

// clientInvite makes a one-time code, and turns remote access on. A device invited this way
// belongs to no account (as before accounts); device-invite ties one to an account.
func clientInvite(ctx context.Context, c Config, a []string) (string, error) {
	code, err := newInvite(c.apiDir(), a[0], a[1], "", time.Now())
	if err != nil {
		return "", err
	}
	return inviteText(ctx, c, a[0], a[1], code)
}

// inviteText turns remote access on if it is off, and says how to use the code.
func inviteText(ctx context.Context, c Config, device, what, code string) (string, error) {
	on := ""
	if !remoteOn(c) {
		if _, err := remoteOnOff(ctx, c, []string{"on"}); err != nil {
			return "", err
		}
		on = "\nRemote access is now on (port " + remotePort + ", private networks only)."
	}
	addr := "<this machine's address>"
	if out, code := runAction(ctx, 10*time.Second, []string{c.Endpoint}, ""); code == 0 && firstLine(out) != "" {
		addr = cut(clean(firstLine(out)), 80)
	}
	return fmt.Sprintf("Code for %s (%s): %s\nIt works once, within 15 minutes. On the laptop run:\n  halos remote enroll %s\nand type the code when it asks.%s",
		device, what, code, addr, on), nil
}

func clientRemove(ctx context.Context, c Config, a []string) (string, error) {
	if err := removeClient(c.apiDir(), a[0]); err != nil {
		return "", err
	}
	return a[0] + " is removed: its certificate no longer opens anything.", nil
}

func clientList(ctx context.Context, c Config, a []string) (any, error) {
	cs, err := loadClients(c.apiDir())
	if cs == nil {
		cs = []Client{}
	}
	return cs, err
}

// --- the laptop side ------------------------------------------------------------------------

var hostRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,62}$`)

func hostsDir() (string, error) {
	d, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "halos", "hosts"), nil
}

// withPort adds halosd's port to an address that has none.
func withPort(addr string) (string, error) {
	if h, p, err := net.SplitHostPort(addr); err == nil {
		if h == "" || p == "" {
			return "", errors.New("no host in " + addr)
		}
		return addr, nil
	}
	if strings.Count(addr, ":") > 1 { // a bare IPv6 address
		return net.JoinHostPort(strings.Trim(addr, "[]"), remotePort), nil
	}
	if addr == "" {
		return "", errors.New("no address")
	}
	return net.JoinHostPort(addr, remotePort), nil
}

func remoteCall(ctx context.Context, conf *tls.Config, addr string, req Request) (Response, *tls.ConnectionState, error) {
	var r Response
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: 10 * time.Second}, Config: conf}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return r, nil, fmt.Errorf("%s doesn't answer (%s)", addr, cut(clean(err.Error()), 160))
	}
	defer conn.Close()
	go func() { <-ctx.Done(); conn.Close() }()
	st := conn.(*tls.Conn).ConnectionState()
	werr := json.NewEncoder(conn).Encode(req)
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	if !sc.Scan() {
		if werr != nil {
			return r, &st, werr
		}
		return r, &st, errors.New("halosd closed the connection")
	}
	if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
		return r, &st, err
	}
	r.Output, r.Error = cut(cleanLines(r.Output), 256<<10), cut(clean(r.Error), 400)
	return r, &st, nil
}

// enrollRemote makes the key and the request, sends them, checks the answer and keeps it.
func enrollRemote(ctx context.Context, dir, addr, code string, replace bool) (string, error) {
	code = normCode(code)
	if len(code) != 24 {
		return "", errors.New("the code has 24 letters and digits (dashes don't matter)")
	}
	id, secret := code[:4], code[4:]
	addr, err := withPort(addr)
	if err != nil {
		return "", err
	}
	h, _, _ := net.SplitHostPort(addr)
	alias := strings.Trim(h, "[]")
	if !hostRe.MatchString(alias) {
		alias = strings.NewReplacer(":", "-", "%", "-").Replace(alias)
		if !hostRe.MatchString(alias) {
			alias = "machine"
		}
	}
	hd := filepath.Join(dir, alias)
	if _, err := os.Lstat(hd); err == nil && !replace { // checked before the code is used up
		return "", fmt.Errorf("%s is enrolled here already (%s). To enrol it again: halos remote enroll %s --replace", alias, hd, addr)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", err
	}
	host, _ := os.Hostname()
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: cut(clean(host), 60)}}, key)
	if err != nil {
		return "", err
	}
	// No authority to check yet: the answer's HMAC proves its origin, and the server's
	// certificate must then chain to the authority it names.
	conf := &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true}
	req := Request{ID: 1, Action: "enroll", Args: []string{id, base64.StdEncoding.EncodeToString(csr),
		hex.EncodeToString(enrollMAC(secret, enrollReqTag, csr))}}
	r, st, err := remoteCall(ctx, conf, addr, req)
	if err != nil {
		return "", err
	}
	if !r.OK {
		return "", errors.New(r.Error)
	}
	var ans enrollAnswer
	if err := json.Unmarshal(r.Data, &ans); err != nil {
		return "", errors.New("the answer isn't an enrolment answer")
	}
	ca, err1 := parseCertPEM([]byte(ans.CA))
	cert, err2 := parseCertPEM([]byte(ans.Cert))
	if err1 != nil || err2 != nil {
		return "", errors.New("the answer holds no certificates")
	}
	mac, _ := hex.DecodeString(ans.MAC)
	if !hmac.Equal(mac, answerMAC(secret, ca.Raw, cert.Raw, ans.Name, ans.Role)) {
		return "", errors.New("the answer doesn't match the code: something between you and the machine changed it. Nothing was kept")
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	if _, err := cert.Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return "", errors.New("the certificate isn't the machine's authority's")
	}
	if len(st.PeerCertificates) == 0 {
		return "", errors.New("the machine showed no certificate")
	}
	if _, err := st.PeerCertificates[0].Verify(x509.VerifyOptions{Roots: pool, DNSName: serverName}); err != nil {
		return "", errors.New("the machine's own certificate isn't from its authority")
	}
	if pk, ok := cert.PublicKey.(*ecdsa.PublicKey); !ok || !pk.Equal(&key.PublicKey) {
		return "", errors.New("the certificate isn't for this laptop's key")
	}
	name := ans.Name
	if !clientNameRe.MatchString(name) || (ans.Role != "admin" && ans.Role != "read") {
		return "", errors.New("the machine named this laptop or its role oddly")
	}
	// Write into a new folder, then rename it, so a key never sits with another certificate.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(dir, "."+alias+".")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	kder, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", err
	}
	for _, f := range []struct {
		name string
		data []byte
	}{{"key.pem", pemBlock("PRIVATE KEY", kder)}, {"cert.pem", []byte(ans.Cert)}, {"ca.pem", []byte(ans.CA)}, {"address", []byte(addr + "\n")}} {
		if err := writePrivate(filepath.Join(tmp, f.name), f.data); err != nil {
			return "", err
		}
	}
	swapped := false
	if replace {
		old := tmp + ".old"
		if os.Rename(hd, old) == nil {
			defer func() {
				if swapped {
					os.RemoveAll(old)
				} else {
					os.Rename(old, hd)
				}
			}()
		}
	}
	if err := os.Rename(tmp, hd); err != nil {
		return "", err
	}
	swapped = true
	return fmt.Sprintf("Enrolled as %s (%s). Saved as %q in %s.\nTry: halos remote %s status", name, ans.Role, alias, hd, alias), nil
}

// hostConfig is the TLS setup for an enrolled machine: its authority pinned, the fixed name.
func hostConfig(dir, alias string) (*tls.Config, string, error) {
	if !hostRe.MatchString(alias) {
		return nil, "", errors.New("not a machine name: " + cut(clean(alias), 40))
	}
	hd := filepath.Join(dir, alias)
	cert, err := tls.LoadX509KeyPair(filepath.Join(hd, "cert.pem"), filepath.Join(hd, "key.pem"))
	if err != nil {
		return nil, "", fmt.Errorf("%s isn't enrolled here (halos remote enroll <address>)", alias)
	}
	cab, err := readPrivate(filepath.Join(hd, "ca.pem"))
	if err != nil {
		return nil, "", err
	}
	ca, err := parseCertPEM(cab)
	if err != nil {
		return nil, "", err
	}
	ab, err := readPrivate(filepath.Join(hd, "address"))
	if err != nil {
		return nil, "", err
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	return &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool, ServerName: serverName, Certificates: []tls.Certificate{cert}},
		strings.TrimSpace(string(ab)), nil
}

const remoteUsage = `usage: halos remote enroll <address> [--replace] enrol this computer (asks for the machine's code)
       halos remote <machine> list               what the machine lets this computer do
       halos remote <machine> <action> [<arg>...] [--yes]
       halos remote machines                     the machines enrolled here
`

// readCode reads the invitation code from a prompt or the first line of stdin, at most 200
// bytes. Echo stays on: the code is on the machine's screen anyway.
func readCode(in io.Reader, errw io.Writer) (string, error) {
	if f, ok := in.(*os.File); ok && isTerminal(f) {
		fmt.Fprint(errw, "Code from the machine: ")
	}
	// The bufio reader may take more than the first line: nothing reads stdin after this.
	line, err := bufio.NewReader(io.LimitReader(in, 200)).ReadString('\n')
	line = strings.TrimSpace(line)
	if err != nil && err != io.EOF || line == "" {
		return "", errors.New("no code given (type the code the machine shows, or pass it on stdin)")
	}
	return line, nil
}

// remoteMain is `halos remote ...`, run as yourself on the laptop.
func remoteMain(args []string, in io.Reader, out, errw io.Writer) int {
	dir, err := hostsDir()
	if err != nil {
		fmt.Fprintln(errw, "halos remote:", err)
		return 1
	}
	ctx := context.Background()
	switch {
	case len(args) >= 1 && args[0] == "enroll":
		if !(len(args) == 2 || len(args) == 3 && args[2] == "--replace") {
			if len(args) > 2 && (args[2] != "--replace" || len(args) > 3) {
				fmt.Fprintln(errw, "halos remote: the code is not an argument any more (ps and the shell's history would keep it): run halos remote enroll <address> and type it when asked")
			} else {
				fmt.Fprint(errw, remoteUsage)
			}
			return 2
		}
		code, err := readCode(in, errw)
		if err != nil {
			fmt.Fprintln(errw, "halos remote:", err)
			return 1
		}
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		msg, err := enrollRemote(ctx, dir, args[1], code, len(args) == 3)
		if err != nil {
			fmt.Fprintln(errw, "halos remote:", err)
			return 1
		}
		fmt.Fprintln(out, msg)
		return 0
	case len(args) == 1 && args[0] == "machines":
		es, _ := os.ReadDir(dir)
		for _, e := range es {
			if b, err := readPrivate(filepath.Join(dir, e.Name(), "address")); err == nil && hostRe.MatchString(e.Name()) {
				fmt.Fprintf(out, "%s\t%s\n", e.Name(), cut(clean(strings.TrimSpace(string(b))), 80))
			}
		}
		return 0
	case len(args) < 2:
		fmt.Fprint(errw, remoteUsage)
		return 2
	}
	conf, addr, err := hostConfig(dir, args[0])
	if err != nil {
		fmt.Fprintln(errw, "halos remote:", err)
		return 1
	}
	return runRequest(args[1:], in, out, errw, args[0], func(ctx context.Context, req Request) (Response, error) {
		r, _, err := remoteCall(ctx, conf, addr, req)
		return r, err
	})
}

// runRequest asks (for a change), sends one request and prints the answer.
func runRequest(args []string, in io.Reader, out, errw io.Writer, where string, send func(context.Context, Request) (Response, error)) int {
	yes := false
	var rest []string
	for _, a := range args {
		if a == "--yes" {
			yes = true
		} else {
			rest = append(rest, a)
		}
	}
	if len(rest) == 0 {
		fmt.Fprint(errw, remoteUsage)
		return 2
	}
	if secretAction(rest[0]) {
		// A password in argv would reach ps, logs, shell history and audit records.
		fmt.Fprintf(errw, "halos: %s takes a password, which must not go on a command line: use the machine's display, or sudo halos recovery password on the machine\n", rest[0])
		return 2
	}
	req := Request{ID: 1, Action: rest[0], Args: rest[1:]}
	if req.Args == nil {
		req.Args = []string{}
	}
	// Check the words before asking, so no question is asked about a change that can't happen.
	// An action this build doesn't know goes to halosd as it is.
	if a, ok := actions()[req.Action]; ok {
		if err := checkArgs(req.Action, a, req.Args); err != nil {
			fmt.Fprintln(errw, "halos:", err)
			if len(a.args) > 0 && a.data == nil {
				fmt.Fprintf(errw, "Its value now: halos %s settings (or status).\n", map[bool]string{true: "do", false: "remote " + where}[where == "this machine"])
			}
			return 2
		}
	}
	if !readAction(req.Action) && req.Action != "list" && !yes {
		fmt.Fprintf(out, "On %s: %s\n", where, describe(req))
		if e := effect(req); e != "" {
			fmt.Fprintln(out, e)
		}
		fmt.Fprint(out, "Go ahead? [y/N] ")
		line, _ := bufio.NewReader(in).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Fprintln(out, "Nothing changed.")
			return 1
		}
	}
	limit := 50 * time.Minute // halosd's own limit is 45 minutes (switch and upgrade)
	if readAction(req.Action) || req.Action == "list" {
		limit = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	r, err := send(ctx, req)
	if err != nil {
		fmt.Fprintln(errw, "halos:", err)
		return 1
	}
	switch {
	case len(r.Actions) > 0:
		for _, a := range r.Actions {
			var as []string
			for _, ch := range a.Args {
				as = append(as, strings.Join(ch, "|"))
			}
			fmt.Fprintf(out, "%-16s %-40s %s\n", cut(clean(a.Name), 30), cut(clean(strings.Join(as, " ")), 40), cut(clean(a.About), 300))
		}
	case len(r.Data) > 0:
		var v any
		json.Unmarshal(r.Data, &v)
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Fprintln(out, termSafe(string(b)))
	case r.Output != "":
		fmt.Fprintln(out, r.Output)
	}
	if !r.OK {
		if r.Error != "" {
			fmt.Fprintln(errw, "halos:", r.Error)
		}
		if r.Exit > 0 {
			return r.Exit
		}
		return 1
	}
	return 0
}

// doMain is `sudo halos do ...`: one action through halosd's local socket, asked first like
// the console asks (unless --yes or a read action).
func doMain(c Config, args []string, in io.Reader, out, errw io.Writer) int {
	return runRequest(args, in, out, errw, "this machine", func(ctx context.Context, req Request) (Response, error) {
		return call(ctx, c.Socket, req)
	})
}

// readAction: the actions that only read (asked without a question).
func readAction(name string) bool {
	a, ok := actions()[name]
	return ok && a.data != nil
}

// termSafe escapes what JSON leaves but a terminal could act on (C1 controls, bidi overrides).
func termSafe(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 0x7f && r <= 0x9f) || unicode.Is(unicode.Cf, r) {
			fmt.Fprintf(&b, "\\u%04x", r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
