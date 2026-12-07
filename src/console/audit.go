package main

// Audit records for halosd: halosd runs from systemd with no login uid, so the audit rules on
// halosctl and halogenctl (auid set) can't name who asked. halosd writes one AUDIT_USER_CMD
// record per change, naming the admin or the laptop, and runs each command with the admin's
// login uid (halos _as-login), so the existing rules record it under the admin's name.

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const auditUserCmd = 1123 // AUDIT_USER_CMD, as sudo writes

// auditText is the record's text: fields auditd and ausearch read. Strings the caller chose
// are hex-encoded, as the kernel and sudo do for untrusted text.
func auditText(who peer, shown string) string {
	acct := who.user
	if acct == "" {
		acct = "unknown"
	}
	via := "local"
	if who.remote {
		via = "laptop"
	}
	return fmt.Sprintf("op=halosd-action acct=%s via=%s cmd=%s res=requested",
		hex.EncodeToString([]byte(acct)), via, hex.EncodeToString([]byte(shown)))
}

// auditUser sends one user record to the kernel's audit netlink socket (needs
// CAP_AUDIT_WRITE, which halosd has as root). The kernel adds pid, uid, auid and the
// SELinux context.
func auditUser(msg string) error {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_AUDIT)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	body := append([]byte(msg), 0)
	buf := make([]byte, unix.NLMSG_HDRLEN+len(body))
	binary.NativeEndian.PutUint32(buf[0:], uint32(len(buf)))
	binary.NativeEndian.PutUint16(buf[4:], auditUserCmd)
	binary.NativeEndian.PutUint16(buf[6:], unix.NLM_F_REQUEST|unix.NLM_F_ACK)
	binary.NativeEndian.PutUint32(buf[8:], 1)
	copy(buf[unix.NLMSG_HDRLEN:], body)
	if err := unix.Sendto(fd, buf, 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return err
	}
	// The kernel answers with an ack (error 0) or an error.
	unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &unix.Timeval{Sec: 2})
	ack := make([]byte, 512)
	n, _, err := unix.Recvfrom(fd, ack, 0)
	if err != nil {
		return err
	}
	if n >= unix.NLMSG_HDRLEN+4 && binary.NativeEndian.Uint16(ack[4:]) == unix.NLMSG_ERROR {
		if e := int32(binary.NativeEndian.Uint32(ack[unix.NLMSG_HDRLEN:])); e != 0 {
			return syscall.Errno(-e)
		}
	}
	return nil
}

// inUnit says whether a process runs in a system unit, from its cgroup ("0::/system.slice/<unit>").
// systemd places it there; a process can't move itself into another unit's cgroup without
// write access to cgroupfs, which only root has, and root could forge anything anyway: the
// check keeps a root service with no login from passing as the display.
func inUnit(pid int32, unit string) bool {
	if pid <= 0 {
		return false
	}
	f, err := os.Open(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if l := sc.Text(); strings.HasPrefix(l, "0::") {
			return strings.TrimPrefix(l, "0::") == "/system.slice/"+unit
		}
	}
	return false
}

// The login uid is written through /proc/self, whose write the kernel takes only from the
// thread-group leader: keep main on the main thread for _as-login (and the recovery shell).
func init() {
	if len(os.Args) > 1 && (os.Args[1] == "_as-login" || os.Args[1] == "recovery") {
		runtime.LockOSThread()
	}
}

// asLoginMain is halos _as-login <uid> <program> [args...]: set this process's login uid
// (allowed while it has none, as halosd's children), then run the program.
func asLoginMain(args []string) int {
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: halos _as-login <uid> <program> [args...]")
		return 2
	}
	if _, err := strconv.ParseUint(args[0], 10, 32); err != nil || args[0] == "4294967295" {
		fmt.Fprintln(os.Stderr, "halos _as-login: not a uid")
		return 2
	}
	if !strings.HasPrefix(args[1], "/") {
		fmt.Fprintln(os.Stderr, "halos _as-login: the program needs its full path")
		return 2
	}
	if err := os.WriteFile("/proc/self/loginuid", []byte(args[0]), 0); err != nil {
		// Never run the command unrecorded: the caller asked for the record.
		fmt.Fprintln(os.Stderr, "halos _as-login: couldn't set the login uid:", err)
		return 126
	}
	err := syscall.Exec(args[1], args[1:], os.Environ())
	fmt.Fprintln(os.Stderr, "halos _as-login:", err)
	return 126
}
