package main

// sudo halos accounts: the accounts (accountmgmt.go) from a shell on the machine. Every change
// goes through halosd's local socket like `halos do`, so it is checked, logged and audited the
// same way as from the console. The password is asked without echo (or read from standard
// input's first line), never taken from the command line.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const accountsUsage = `Usage: sudo halos accounts [list]
       sudo halos accounts add <name> admin|read
       sudo halos accounts password <name>
       sudo halos accounts read-only <name>
       sudo halos accounts remove <name>
       sudo halos accounts invite <account> <device>
       sudo halos accounts devices

An admin signs in with a password (on the display, and over SSH while SSH is on);
its devices may read and change. A read-only account has no password and never
signs in: its devices (a laptop, a dashboard such as Grafana) only read.
Removing an account, or making an admin read-only, applies to all its devices at once.
`

func accountsMain(c Config, args []string, in io.Reader, out, errw io.Writer) int {
	send := func(ctx context.Context, req Request) (Response, error) { return call(ctx, c.Socket, req) }
	op := "list"
	if len(args) > 0 {
		op, args = args[0], args[1:]
	}
	yes := false
	var rest []string
	for _, a := range args {
		if a == "--yes" {
			yes = true
		} else {
			rest = append(rest, a)
		}
	}
	with := func(action string, n int, extra ...string) int {
		if len(rest) != n {
			fmt.Fprint(errw, accountsUsage)
			return 2
		}
		argv := append(append([]string{action}, rest...), extra...)
		if yes {
			argv = append(argv, "--yes")
		}
		return runRequest(argv, in, out, errw, "this machine", send)
	}
	switch op {
	case "-h", "--help", "help":
		fmt.Fprint(out, accountsUsage)
		return 0
	case "list":
		if len(rest) != 0 {
			fmt.Fprint(errw, accountsUsage)
			return 2
		}
		return showAccounts(c, out, errw, send)
	case "devices":
		return with("clients", 0)
	case "add":
		return with("account-add", 2)
	case "remove":
		return with("account-remove", 1)
	case "read-only":
		return with("account-role", 1, "read")
	case "invite":
		return with("device-invite", 2)
	case "password":
		if len(rest) != 1 {
			fmt.Fprint(errw, accountsUsage)
			return 2
		}
		name := rest[0]
		if !loginName.MatchString(name) {
			fmt.Fprintln(errw, "halos: that isn't an account name")
			return 2
		}
		p, err := askAccountPassword(in, out, name)
		if err != nil {
			fmt.Fprintln(errw, "halos:", err)
			return 1
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		r, err := send(ctx, Request{ID: 1, Action: "account-password", Args: []string{name, p}})
		if err != nil {
			fmt.Fprintln(errw, "halos:", err)
			return 1
		}
		if !r.OK {
			fmt.Fprintln(errw, "halos:", r.Error)
			return 1
		}
		fmt.Fprintln(out, r.Output)
		return 0
	}
	fmt.Fprint(errw, accountsUsage)
	return 2
}

func showAccounts(c Config, out, errw io.Writer, send func(context.Context, Request) (Response, error)) int {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r, err := send(ctx, Request{ID: 1, Action: "accounts", Args: []string{}})
	if err == nil && !r.OK {
		err = errors.New(r.Error)
	}
	var as []Account
	if err == nil {
		err = json.Unmarshal(r.Data, &as)
	}
	if err != nil {
		fmt.Fprintln(errw, "halos:", err)
		return 1
	}
	fmt.Fprintf(out, "%-32s %-6s %-12s %s\n", "ACCOUNT", "ROLE", "SIGNS IN", "DEVICES")
	for _, a := range as {
		signs := "no (devices)"
		if a.Role == "admin" {
			signs = "yes"
			if !a.Password {
				signs = "no password"
			}
		}
		dev := strings.Join(a.Devices, ", ")
		if dev == "" {
			dev = "-"
		}
		fmt.Fprintf(out, "%-32s %-6s %-12s %s\n", termSafe(clean(a.Name)), termSafe(clean(a.Role)), signs, termSafe(clean(cut(dev, 200))))
	}
	return 0
}

// askAccountPassword asks twice without echo on a terminal, else takes standard input's first line.
func askAccountPassword(in io.Reader, out io.Writer, name string) (string, error) {
	if f, ok := in.(*os.File); ok {
		if t, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS); err == nil {
			rd := bufio.NewReaderSize(f, 512)
			read := func(prompt string) (string, error) {
				fmt.Fprint(out, prompt)
				quiet := *t
				quiet.Lflag &^= unix.ECHO
				quiet.Lflag |= unix.ICANON
				if err := unix.IoctlSetTermios(int(f.Fd()), unix.TCSETS, &quiet); err != nil {
					return "", err
				}
				defer func() { unix.IoctlSetTermios(int(f.Fd()), unix.TCSETS, t); fmt.Fprintln(out) }()
				l, err := rd.ReadString('\n')
				return strings.TrimRight(l, "\r\n"), err
			}
			fmt.Fprintln(out, "The password for "+name+": 8 to 256 characters, no colon.")
			for {
				p, err := read("Password: ")
				if err != nil {
					return "", err
				}
				if err := adminPasswordOK(name, p); err != nil {
					fmt.Fprintln(out, err)
					continue
				}
				q, err := read("The same again: ")
				if err != nil {
					return "", err
				}
				if p != q {
					fmt.Fprintln(out, "They differ. Again:")
					continue
				}
				return p, nil
			}
		}
	}
	l, err := bufio.NewReaderSize(io.LimitReader(in, 512), 512).ReadString('\n')
	if err != nil && l == "" {
		return "", errors.New("no password on standard input")
	}
	p := strings.TrimRight(l, "\r\n")
	return p, adminPasswordOK(name, p)
}
