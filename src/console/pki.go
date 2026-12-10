package main

// halOS's own API certificates (phase 4: the laptop client over mTLS, owner's choice). halosd
// keeps, in /var/lib/halos/api (root, 0700): an authority (ca.key, ca.crt) made on this machine,
// the gateway's server certificate (server.key, server.crt, for the fixed name halos-api: clients
// pin the authority, not a host name), the enrolled clients (clients.json) and open invitations
// (invites.json). A laptop enrols with a one-time code shown on the console: it sends a CSR with
// an HMAC of it under the code, and checks the answer's HMAC, so a machine in the middle, which
// doesn't know the code, can neither swap the CSR nor pass off its own authority.

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	serverName   = "halos-api" // the server certificate's only name; clients ask for it
	clientDays   = 397
	inviteTTL    = 15 * time.Minute
	inviteTries  = 3
	enrollReqTag = "halos-enroll-request\x00"
	enrollResTag = "halos-enroll-answer\x00"
)

var (
	clientNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)
	b32          = base32.StdEncoding.WithPadding(base32.NoPadding)
	pkiMu        sync.Mutex // one change to the files at a time (halosd serves connections in parallel)
)

type Client struct {
	Name     string    `json:"name"`
	Role     string    `json:"role"` // admin: reads and changes; read: reads only
	Serial   string    `json:"serial"`
	Added    time.Time `json:"added"`
	NotAfter time.Time `json:"not_after"`
	By       string    `json:"by,omitempty"`
	// Account: the person's or service's account (accounts.go) the device belongs to. Its role
	// then follows the account's at every request, and removing the account removes it. Empty
	// for a device enrolled before accounts (its own role stands).
	Account string `json:"account,omitempty"`
}

type invite struct {
	ID      string    `json:"id"`
	Secret  string    `json:"secret"`
	Name    string    `json:"name"`
	Role    string    `json:"role"`
	Expires time.Time `json:"expires"`
	Tries   int       `json:"tries"`
	By      string    `json:"by,omitempty"`
	Account string    `json:"account,omitempty"`
}

func writePrivate(path string, data []byte) error {
	t, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".")
	if err != nil {
		return err
	}
	defer os.Remove(t.Name())
	if _, err := t.Write(data); err != nil || t.Chmod(0o600) != nil || t.Sync() != nil || t.Close() != nil {
		return errors.New("couldn't write " + path)
	}
	return os.Rename(t.Name(), path)
}

// readPrivate reads a plain file (no link) of at most 1 MiB.
func readPrivate(path string) ([]byte, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return nil, fmt.Errorf("%s isn't a plain file", path)
	}
	return os.ReadFile(path)
}

func pemBlock(kind string, der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der})
}

func parseCertPEM(b []byte) (*x509.Certificate, error) {
	p, _ := pem.Decode(b)
	if p == nil || p.Type != "CERTIFICATE" {
		return nil, errors.New("not a certificate")
	}
	return x509.ParseCertificate(p.Bytes)
}

func parseKeyPEM(b []byte) (*ecdsa.PrivateKey, error) {
	p, _ := pem.Decode(b)
	if p == nil {
		return nil, errors.New("not a key")
	}
	k, err := x509.ParsePKCS8PrivateKey(p.Bytes)
	if err != nil {
		return nil, err
	}
	ek, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("not an ECDSA key")
	}
	return ek, nil
}

func newSerial() *big.Int {
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	return n.Add(n, big.NewInt(1))
}

func newKey() (*ecdsa.PrivateKey, []byte, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	return k, pemBlock("PRIVATE KEY", der), err
}

// ensurePKI makes the folder, the authority and the server certificate when missing, and a new
// server certificate within 30 days of its end. It never replaces the authority: enrolled
// laptops pin it.
func ensurePKI(dir string, now time.Time) error {
	pkiMu.Lock()
	defer pkiMu.Unlock()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() || st.Mode().Perm() != 0o700 {
		if err == nil && st.IsDir() {
			if err := os.Chmod(dir, 0o700); err != nil {
				return err
			}
		} else {
			return fmt.Errorf("%s isn't a folder", dir)
		}
	}
	caKeyPath, caPath := filepath.Join(dir, "ca.key"), filepath.Join(dir, "ca.crt")
	if _, err := os.Lstat(caPath); errors.Is(err, os.ErrNotExist) {
		k, kp, err := newKey()
		if err != nil {
			return err
		}
		h, _ := os.Hostname()
		tpl := &x509.Certificate{SerialNumber: newSerial(), Subject: pkix.Name{CommonName: "halOS API authority " + cut(clean(h), 40)},
			NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(20, 0, 0), IsCA: true, BasicConstraintsValid: true,
			MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
		der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
		if err != nil {
			return err
		}
		if err := writePrivate(caKeyPath, kp); err != nil {
			return err
		}
		if err := writePrivate(caPath, pemBlock("CERTIFICATE", der)); err != nil {
			return err
		}
	}
	ca, caKey, err := loadCA(dir)
	if err != nil {
		return err
	}
	srvPath := filepath.Join(dir, "server.crt")
	if b, err := readPrivate(srvPath); err == nil {
		if c, err := parseCertPEM(b); err == nil && c.NotAfter.Sub(now) > 30*24*time.Hour && c.CheckSignatureFrom(ca) == nil {
			if _, err := readPrivate(filepath.Join(dir, "server.key")); err == nil {
				return nil
			}
		}
	}
	k, kp, err := newKey()
	if err != nil {
		return err
	}
	tpl := &x509.Certificate{SerialNumber: newSerial(), Subject: pkix.Name{CommonName: serverName}, DNSNames: []string{serverName},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(2, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, ca, &k.PublicKey, caKey)
	if err != nil {
		return err
	}
	if err := writePrivate(filepath.Join(dir, "server.key"), kp); err != nil {
		return err
	}
	return writePrivate(srvPath, pemBlock("CERTIFICATE", der))
}

func loadCA(dir string) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	cb, err := readPrivate(filepath.Join(dir, "ca.crt"))
	if err != nil {
		return nil, nil, err
	}
	kb, err := readPrivate(filepath.Join(dir, "ca.key"))
	if err != nil {
		return nil, nil, err
	}
	c, err := parseCertPEM(cb)
	if err != nil {
		return nil, nil, err
	}
	k, err := parseKeyPEM(kb)
	return c, k, err
}

func fingerprint(c *x509.Certificate) string {
	h := sha256.Sum256(c.Raw)
	return strings.ToUpper(hex.EncodeToString(h[:]))
}

func loadJSON(path string, v any) error {
	b, err := readPrivate(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func saveJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return writePrivate(path, append(b, '\n'))
}

func loadClients(dir string) ([]Client, error) {
	var cs []Client
	err := loadJSON(filepath.Join(dir, "clients.json"), &cs)
	return cs, err
}

// clientRole is the role of an enrolled, unexpired client with this serial and name, or "".
func clientRole(dir, serial, name string, now time.Time) string {
	if c, ok := clientFor(dir, serial, name, now); ok {
		return c.Role
	}
	return ""
}

// clientFor is the enrolled, unexpired client with this serial and name.
func clientFor(dir, serial, name string, now time.Time) (Client, bool) {
	cs, err := loadClients(dir)
	if err != nil {
		return Client{}, false
	}
	for _, c := range cs {
		if c.Serial == serial && c.Name == name && now.Before(c.NotAfter) {
			return c, true
		}
	}
	return Client{}, false
}

// newInvite makes a one-time code for a laptop called name; it replaces an open one of the
// same name. The code is 24 characters of base32 in groups of four: the first group names the
// invitation, the rest (100 bits) is the secret.
func newInvite(dir, name, role, by string, now time.Time) (string, error) {
	return newInviteFor(dir, name, role, by, "", now)
}

// newInviteFor is newInvite for a device of an account: the enrolled device keeps the
// account's name, and its role follows the account's.
func newInviteFor(dir, name, role, by, account string, now time.Time) (string, error) {
	if !clientNameRe.MatchString(name) {
		return "", errors.New("a client's name is 1 to 32 characters: a-z, 0-9, dot, dash, underscore")
	}
	if role != "admin" && role != "read" {
		return "", errors.New("the role is admin or read")
	}
	if err := ensurePKI(dir, now); err != nil {
		return "", err
	}
	pkiMu.Lock()
	defer pkiMu.Unlock()
	cs, err := loadClients(dir)
	if err != nil {
		return "", err
	}
	for _, c := range cs {
		if c.Name == name {
			return "", fmt.Errorf("%s is already enrolled; remove it first", name)
		}
	}
	var inv []invite
	if err := loadJSON(filepath.Join(dir, "invites.json"), &inv); err != nil {
		return "", err
	}
	raw := make([]byte, 15)
	rand.Read(raw)
	code := b32.EncodeToString(raw) // 24 characters
	keep := inv[:0]
	for _, i := range inv {
		if i.Name != name && now.Before(i.Expires) && i.ID != code[:4] {
			keep = append(keep, i)
		}
	}
	keep = append(keep, invite{ID: code[:4], Secret: code[4:], Name: name, Role: role, Expires: now.Add(inviteTTL), By: by, Account: account})
	if err := saveJSON(filepath.Join(dir, "invites.json"), keep); err != nil {
		return "", err
	}
	var g []string
	for i := 0; i < len(code); i += 4 {
		g = append(g, code[i:i+4])
	}
	return strings.Join(g, "-"), nil
}

// normCode drops dashes and spaces and takes the characters people type for base32's
// letters (it has no 0, 1 or 8), so a typo doesn't use up one of the three tries.
func normCode(code string) string {
	return strings.NewReplacer("-", "", " ", "", "0", "O", "1", "I", "8", "B").Replace(strings.ToUpper(code))
}

func enrollMAC(secret, tag string, parts ...[]byte) []byte {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(tag))
	for _, p := range parts {
		m.Write(p)
	}
	return m.Sum(nil)
}

// answerMAC covers everything the laptop keeps or shows from the answer.
func answerMAC(secret string, ca, cert []byte, name, role string) []byte {
	return enrollMAC(secret, enrollResTag, ca, cert, []byte(name), []byte{0}, []byte(role))
}

type enrollAnswer struct {
	Cert string `json:"cert"` // PEM
	CA   string `json:"ca"`   // PEM
	MAC  string `json:"mac"`  // hex HMAC(secret, tag || ca DER || cert DER || name || 0 || role)
	Name string `json:"name"`
	Role string `json:"role"`
}

// enroll signs a laptop's CSR when its HMAC under an open invitation's secret is right. A wrong
// HMAC counts as a try; the third ends the invitation.
func enroll(dir, id string, csrDER, mac []byte, now time.Time) (enrollAnswer, error) {
	var ans enrollAnswer
	pkiMu.Lock()
	defer pkiMu.Unlock()
	var inv []invite
	if err := loadJSON(filepath.Join(dir, "invites.json"), &inv); err != nil {
		return ans, err
	}
	id = normCode(id)
	live := inv[:0] // expired ones go, so old secrets don't stay on disk
	for _, i := range inv {
		if now.Before(i.Expires) {
			live = append(live, i)
		}
	}
	inv = live
	idx := -1
	for n, i := range inv {
		if i.ID == id {
			idx = n
		}
	}
	if idx < 0 {
		saveJSON(filepath.Join(dir, "invites.json"), inv)
		return ans, errors.New("the code doesn't match an open invitation (they last 15 minutes)")
	}
	in := inv[idx]
	if !hmac.Equal(mac, enrollMAC(in.Secret, enrollReqTag, csrDER)) {
		inv[idx].Tries++
		if inv[idx].Tries >= inviteTries {
			inv = append(inv[:idx], inv[idx+1:]...)
		}
		saveJSON(filepath.Join(dir, "invites.json"), inv)
		return ans, errors.New("the code doesn't match an open invitation (they last 15 minutes)")
	}
	inv = append(inv[:idx], inv[idx+1:]...) // one time
	if err := saveJSON(filepath.Join(dir, "invites.json"), inv); err != nil {
		return ans, err
	}
	csr, err := x509.ParseCertificateRequest(csrDER)
	if err != nil || csr.CheckSignature() != nil {
		return ans, errors.New("not a signed certificate request")
	}
	if _, ok := csr.PublicKey.(*ecdsa.PublicKey); !ok {
		return ans, errors.New("the key must be ECDSA")
	}
	ca, caKey, err := loadCA(dir)
	if err != nil {
		return ans, err
	}
	serial := newSerial()
	tpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: in.Name, OrganizationalUnit: []string{in.Role}},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(0, 0, clientDays), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, ca, csr.PublicKey, caKey)
	if err != nil {
		return ans, err
	}
	cs, err := loadClients(dir)
	if err != nil {
		return ans, err
	}
	cs = append(cs, Client{Name: in.Name, Role: in.Role, Serial: serial.Text(16), Added: now.UTC(), NotAfter: tpl.NotAfter.UTC(), By: in.By, Account: in.Account})
	if err := saveJSON(filepath.Join(dir, "clients.json"), cs); err != nil {
		return ans, err
	}
	ans = enrollAnswer{Cert: string(pemBlock("CERTIFICATE", der)), CA: string(pemBlock("CERTIFICATE", ca.Raw)),
		MAC: hex.EncodeToString(answerMAC(in.Secret, ca.Raw, der, in.Name, in.Role)), Name: in.Name, Role: in.Role}
	return ans, nil
}

func removeClient(dir, name string) error {
	pkiMu.Lock()
	defer pkiMu.Unlock()
	cs, err := loadClients(dir)
	if err != nil {
		return err
	}
	keep := cs[:0]
	for _, c := range cs {
		if c.Name != name {
			keep = append(keep, c)
		}
	}
	if len(keep) == len(cs) {
		return fmt.Errorf("no client called %s", name)
	}
	return saveJSON(filepath.Join(dir, "clients.json"), keep)
}

// removeAccountDevices removes every enrolled device and open invitation of an account, and
// says which devices went.
func removeAccountDevices(dir, account string) ([]string, error) {
	pkiMu.Lock()
	defer pkiMu.Unlock()
	cs, err := loadClients(dir)
	if err != nil {
		return nil, err
	}
	var gone []string
	keep := cs[:0]
	for _, c := range cs {
		if c.Account == account {
			gone = append(gone, c.Name)
			continue
		}
		keep = append(keep, c)
	}
	if len(gone) > 0 {
		if err := saveJSON(filepath.Join(dir, "clients.json"), keep); err != nil {
			return nil, err
		}
	}
	var inv []invite
	if err := loadJSON(filepath.Join(dir, "invites.json"), &inv); err != nil {
		return gone, err
	}
	ki := inv[:0]
	for _, i := range inv {
		if i.Account != account {
			ki = append(ki, i)
		}
	}
	if len(ki) != len(inv) {
		return gone, saveJSON(filepath.Join(dir, "invites.json"), ki)
	}
	return gone, nil
}
