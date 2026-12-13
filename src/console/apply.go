package main

// Applying a setting through halosd. The Settings screen previews a value, then, for settings
// halosd can change, asks once, says what follows (a restart, a reboot) and sends one request
// on Enter. The rest (SSH, unlock, UPS, HTTPS with a certificate) show their halos command.

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// request is what halosd is asked to do for value v of this setting, if it can do it.
func (s Setting) request(v string) (Request, bool) {
	r := func(action string, args ...string) (Request, bool) { return Request{Action: action, Args: args}, true }
	if s.option() {
		if v == "" {
			return r("unset", s.Name)
		}
		return r("set", s.Name, v)
	}
	onoff := v == "on" || v == "off"
	switch s.Name {
	case "Update channel":
		return r("switch", v)
	case "Update":
		if v == "download" {
			return r("upgrade")
		}
	case "Restart the machine":
		if v == "restart" {
			return r("reboot")
		}
	case "Undo the last update":
		if v == "undo" {
			return r("rollback")
		}
	case "Edition":
		switch v {
		case "npu":
			return r("npu", "on")
		case "no-npu":
			return r("npu", "off")
		}
	case "Power profile":
		return r("power", v)
	case "fail2ban":
		if onoff {
			return r("fail2ban", v)
		}
	case "HTTPS":
		if v == "off" || v == "self-signed" {
			return r("https", v)
		}
	case "API key":
		if onoff {
			return r("api-key", v)
		}
	case "Request records":
		if onoff {
			return r("records", v)
		}
	case "Prompt cache on disk":
		if onoff {
			return r("cache", v)
		}
	case "Web search":
		if v == "off" || v == "bundled" {
			return r("web-search", v)
		}
	case "Remote access":
		if onoff {
			return r("remote", v)
		}
	case "Invite a device":
		if a, d, ok := strings.Cut(v, "\x00"); ok {
			return r("device-invite", a, d)
		}
	case "Remove a device":
		return r("client-remove", v)
	case "Add an admin":
		return r("account-add", v, "admin")
	case "Add a read-only account":
		return r("account-add", v, "read")
	case "Set a password":
		if a, p, ok := strings.Cut(v, "\x00"); ok {
			return r("account-password", a, p)
		}
	case "Make an admin read-only":
		return r("account-role", v, "read")
	case "Remove an account":
		return r("account-remove", v)
	case "Lockdown":
		if onoff {
			return r("lockdown", v)
		}
	case "Host name":
		return r("hostname", v)
	case "Time zone":
		return r("timezone", v)
	case "Network (IPv4)":
		f := strings.Fields(v)
		switch {
		case len(f) == 1 && f[0] == "dhcp":
			return r("network-dhcp")
		case len(f) == 3 && f[0] == "static":
			return r("network-static", f[1], f[2], "-")
		case len(f) == 4 && f[0] == "static":
			return r("network-static", f[1], f[2], f[3])
		}
	}
	return Request{}, false
}

// effect says, before asking, what applying does besides the change itself.
func effect(req Request) string {
	first := ""
	if len(req.Args) > 0 { // checkArgs ran before, but a missing word must never crash the question
		first = req.Args[0]
	}
	switch req.Action {
	case "set", "unset":
		return "It is saved in halogen.env and takes effect when Halogen restarts: R on this screen restarts it (it asks first)."
	case "npu":
		if first == "off" {
			return "It downloads the no-NPU edition now (a few minutes) and boots it at the next restart. " +
				"It turns the IOMMU off: Halogen measured 13-16% faster prefill, and no NPU models run. Without the IOMMU, " +
				"a device plugged into a USB4/Thunderbolt port or PCIe slot can read all memory, including the disk " +
				"encryption key while the machine runs. Use it only where nobody untrusted can touch the machine."
		}
		return "It downloads the NPU edition now (a few minutes) and boots it at the next restart; nothing stops before that."
	case "switch", "upgrade":
		return "It downloads the image now (a few minutes) and boots it at the next restart; nothing stops before that."
	case "reboot":
		return "The machine restarts now: Halogen stops, and requests and background downloads in progress end. It is back in a few minutes. Not while Halogen downloads its models."
	case "rollback":
		return "The previous image boots at the next restart, and a staged update is dropped. Nothing stops before that: restart the machine to use it."
	case "api-key":
		if first == "off" {
			return "Anyone who can reach port 8731 can then use Halogen: send prompts, read the replies and fill its memory. " +
				"The firewall lets every address reach 8731, also over IPv6, Tailscale or a port forward, and fail2ban " +
				"has no wrong keys to count. Do this only on a network you control. Halogen restarts if it runs."
		}
		return "It restarts Halogen if it is running: requests in progress stop."
	case "web-search":
		if first == "bundled" {
			return "Its first start downloads SearXNG's image (about 100 MB); searches then go from this machine to public " +
				"search engines, and their queries can hold text from your conversations. Halogen restarts if it runs."
		}
		return "It restarts Halogen if it is running: requests in progress stop."
	case "https":
		return "It restarts the front door (Caddy); apps must then use the new address scheme (http or https)."
	case "hostname":
		return "The login screen, the address shown for Halogen and HTTPS's self-signed names follow within a minute. " +
			"Apps that reach this machine by its old name need the new one."
	case "timezone":
		return "Only how times are shown changes; the clock itself and Halogen keep running."
	case "network-dhcp", "network-static":
		return "Connections over the network (SSH, laptops, apps) may drop for a moment. If the gateway doesn't answer " +
			"within 30 seconds, the old settings come back. Apps that used the old address need the new one."
	case "account-add":
		if len(req.Args) > 1 && req.Args[1] == "read" {
			return "A user with no password and no shell: it never signs in. Invite a device for it next (a laptop, or a dashboard such as Grafana); its devices only read."
		}
		return "A user in the wheel group with a home folder. It can't sign in until it has a password: Set a password, next."
	case "account-remove":
		return "Its devices stop working at once, and the account goes (an admin's home folder too). This can't be undone."
	case "account-role":
		return "It no longer signs in (its password is locked and its shell taken), and its devices only read, at once."
	case "account-password":
		return "The new password works at once, on this display and over SSH while SSH is on."
	case "device-invite":
		return "It shows a one-time code here, good for 15 minutes; type it on the device. The device belongs to the account: " +
			"it reads (and changes, for an admin) as that account, and stops when the account goes. It turns remote access on " +
			"(port " + remotePort + ", private networks only) if it is off."
	case "client-invite":
		return "It shows a one-time code here, good for 15 minutes; type it on the laptop. It turns remote access on " +
			"(port " + remotePort + ", private networks only) if it is off."
	case "client-remove":
		return "That device's certificate stops working at once; to come back it needs a new invitation."
	case "remote":
		if first == "off" {
			return "Enrolled laptops can't reach this machine until it is on again; they stay enrolled."
		}
		return "halosd listens on port " + remotePort + " for enrolled laptops, from private networks only."
	case "lockdown":
		if first == "off" {
			return "SSH (if it is enabled) and the login prompts on the other screens come back, now and at every boot."
		}
		return "New SSH logins stop at once and the other screens lose their login prompts (sessions already open, " +
			"over SSH or at a screen, stay until they end). The ways in are then this console (sign in with L), enrolled laptops and the recovery boot " +
			"(the boot menu's halOS recovery entry, behind its password). It refuses without the recovery boot."
	case "settings-save":
		var ch setupChanges
		if json.Unmarshal([]byte(first), &ch) == nil && ch.Restart {
			return "Halogen restarts once (or starts, if it is stopped): requests in progress stop."
		}
		return "Halogen isn't restarted; the changes take effect at its next start."
	case "records", "cache", "flash-use", "preview-use", "preview-off":
		return "It restarts Halogen if it is running: requests in progress stop."
	case "pull":
		return "It downloads in the background while Halogen keeps serving; Settings shows its progress. " +
			"Every file is checked before the checkpoint can be chosen, and nothing switches by itself."
	case "pull-stop":
		return "What it downloaded so far is kept: the next try of the same download goes on from there."
	}
	return ""
}

// describe is how a request is shown; a secret action's last argument (a password) never is.
func describe(req Request) string {
	if req.Action == "settings-save" { // its argument is the whole change set: only names shown
		var ch setupChanges
		if len(req.Args) == 1 && json.Unmarshal([]byte(req.Args[0]), &ch) == nil {
			return cut(clean("settings-save ("+ch.summary()+")"), 200)
		}
		return "settings-save (the changes reviewed)"
	}
	args := req.Args
	if secretAction(req.Action) && len(args) > 0 {
		args = append(append([]string{}, args[:len(args)-1]...), "(password)")
	}
	return strings.TrimSpace(req.Action + " " + strings.Join(args, " "))
}

func secretAction(name string) bool {
	a, ok := actions()[name]
	return ok && a.secret
}

type applyMsg struct {
	name string
	req  Request
	r    Response
	err  error
}

func (m *model) apply(name string, req Request) tea.Cmd {
	if m.applying != "" {
		m.notice = "Still applying " + m.applying + "; wait for it to end."
		return nil
	}
	if !m.unlocked() {
		m.openLogin(&req, name)
		return nil
	}
	req.For = m.signedIn
	m.applying = describe(req)
	m.notice = "Applying " + m.applying + "… (switch and npu take a few minutes)"
	ctx, sock := m.ctx, m.cfg.Socket
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, 50*time.Minute)
		defer cancel()
		r, err := call(ctx, sock, req)
		return applyMsg{name, req, r, err}
	}
}

// applied shows how it went, with the output's last lines, and reads the settings again.
func (m *model) applied(msg applyMsg) tea.Cmd {
	m.applying = ""
	what := describe(msg.req)
	if msg.req.Action == "set" {
		what = "set " + msg.req.Args[0] // the value is in the list once it is read again
	}
	var tail []string
	for _, l := range strings.Split(strings.TrimSpace(msg.r.Output), "\n") {
		if strings.TrimSpace(l) != "" {
			tail = append(tail, l)
		}
	}
	if len(tail) > 6 {
		tail = tail[len(tail)-6:]
	}
	// The restart stops halosd too, often before it answers: that is how a restart looks.
	going := msg.req.Action == "reboot" && (msg.err != nil || !msg.r.OK && strings.Contains(msg.r.Output, "Restarting now."))
	switch {
	case going:
		m.notice = "Restarting: the machine is going down. It is back in a few minutes."
		return nil
	case msg.err != nil:
		m.notice = "Not applied: " + cut(clean(msg.err.Error()), 200) + ". Is halosd.socket on? (sudo systemctl status halosd.socket)"
	case !msg.r.OK:
		why := msg.r.Error
		if why == "" {
			why = "it ended with an error"
		}
		m.notice = "Not applied (" + what + "): " + why
		if msg.req.Action == "settings-save" && strings.Contains(msg.r.Output, "Partly saved:") {
			// Some were saved: drop the edits; the list is read again below.
			m.clearChanges()
			m.notice = "Partly saved, Halogen not restarted (" + what + "): " + why
		}
		if len(tail) > 0 {
			m.notice += "\n" + strings.Join(tail, "\n")
		}
	default:
		delete(m.preview, msg.name)
		m.notice = "Done: " + what
		if msg.req.Action == "settings-save" {
			m.clearChanges()
			m.notice = "Saved."
		}
		if msg.req.Action == "client-invite" || msg.req.Action == "device-invite" {
			m.codeUntil = m.now().Add(2 * time.Minute)
		}
		if len(tail) > 0 {
			m.notice += "\n" + strings.Join(tail, "\n")
		}
	}
	switch msg.req.Action {
	case "upgrade", "rollback", "switch", "npu":
		// What boots next changed: read bootc's status again for the Updates rows and the Overview.
		return tea.Batch(m.readAll(), m.readOS())
	}
	return m.readAll()
}
