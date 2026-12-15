"""Log in at a VM console through the QEMU monitor and capture a report on serial.

Usage: vm-login.py monitor.sock serial.log out-dir [setup|setup-luks|plain|luks|luks-stale|luks-enroll|ssh-enroll|tpm|tpm-tang|tang|tang-down|recovery|recovery-luks]
With HALOS_TEST_SSH_UNLOCK=1, luks-stale (and setup-luks) also turn on and report unlocking over SSH.
  setup        the first boot of a one-question install: first-boot setup on the display (the admin,
               boot menu password, host name, time zone), then as plain
  setup-luks   as setup on a disk only the TPM unlocks (fail if the passphrase is asked for), with
               setup's recovery passphrase step, then as luks-stale without typing a passphrase
  luks         type the disk passphrase, which must be asked for
  luks-stale   as luks, then enroll the TPM against a changed PCR 7 (as if the Secure Boot
               state later changed) and power off, leaving a binding that won't unlock
  luks-enroll  as luks, then bind the disk to the TPM with halogen-enroll-tpm and power off
  ssh-enroll   as luks-enroll, but the passphrase comes over SSH (tests/iso-install.sh), not typed
  tpm          fail if the passphrase is asked for: the TPM must unlock the disk by itself
  tpm-tang     as tpm, then bind the disk to the TPM and a tang server (#44) and power off
  tang         the passphrase is never typed, so reaching the login proves the TPM and the tang
               server unlocked the disk; report on the unlock, set the next boot to a recovery
               boot, and let upsmon power it off
  tang-down    as luks with the tang server gone: the passphrase must be asked for; stops at the login
  recovery     a recovery boot: tty1 is a root shell; report on recovery and lockdown, power off
  recovery-luks  as recovery, after typing the disk passphrase, which must be asked for (the NPU
               run's fifth boot: the tang server is gone)

The long command lines (the report, the selftest, HTTPS and SSH unlock) aren't typed: typing goes
one key at a time through the monitor, and the report alone took about ten minutes a boot.
vm-login.py --scripts DIR writes them as shell scripts, which tests/iso-install.sh puts on a small
read-only disk labelled HALOS_PROBE beside the system disk; at each boot this mounts it and types
only "bash <script>". Short lines (login, setup --skip, enrolling, poweroff) are still typed.
"""
import os, pathlib, re, socket, subprocess, sys, time

REPORT = ("{ echo RESULT-START; cat /proc/cmdline; dmesg | grep -i secure; bootctl status | grep -i secure; "
    "bootc status | head -12; udevadm verify /usr/lib/udev/rules.d/70-halogen-devices.rules; "
    "lsblk -f | grep -i crypto; sysctl kernel.dmesg_restrict kernel.kptr_restrict kernel.yama.ptrace_scope; sshd -T | grep -i x11forwarding; "
    "for d in $(lsblk -rno PATH,FSTYPE | awk '$2==\"crypto_LUKS\"{print $1}'); do cryptsetup luksDump $d | grep -i systemd-tpm2; done; vgs --noheadings -o vg_name; findmnt -rn -o TARGET,SOURCE -t xfs; sestatus | head -3; id halogen; loginctl show-user halogen -p Linger; "
    "systemctl status user@970.service --no-pager | head -4; journalctl --no-pager -n 8 -o cat _SYSTEMD_USER_UNIT=halogen-fetch.service; systemctl --failed --no-legend --no-pager; "
    "systemctl is-active firewalld halogen-prepare; halos version; ls /etc/ssh/sshd_config.d; printf 'PermitRootLogin yes\\n' > /etc/ssh/sshd_config.d/01-permitrootlogin.conf; sshd -T | grep -i permitrootlogin; rm -f /etc/ssh/sshd_config.d/01-permitrootlogin.conf; journalctl -b -o cat -u bootc-fstab-edit; echo FSTABMARK $(grep -c Updated.by.bootc-fstab-edit /etc/fstab); echo BOOTSZ $(findmnt -bno SIZE,USED /boot) $(findmnt -bno SIZE /boot/efi); fwupdtool esp-list --json > /tmp/esp 2>&1; echo ESPRC $? $(grep -c /boot/efi /tmp/esp) $(systemctl is-enabled udisks2); echo UDLOOP $(runuser -u admin -- udisksctl loop-setup -r --no-user-interaction -f /etc/os-release 2>&1 | grep -c Error.NotAuthorized:); runuser -u halogen -- busctl call org.freedesktop.UDisks2 /org/freedesktop/UDisks2/Manager org.freedesktop.DBus.Properties GetAll s org.freedesktop.UDisks2.Manager > /tmp/udbus 2>&1; echo UDBUS $(grep -c -i access.denied /tmp/udbus); echo UDBUSOUT $(head -c 200 /tmp/udbus | tr -cd [:print:]); echo UDBUSLOG $(journalctl -b -u dbus-broker --no-pager -o cat | grep -i -e halogen -e udisks | tail -n 3 | tr -cd [:print:]); echo UDBUSADMIN $(runuser -u admin -- busctl call org.freedesktop.UDisks2 /org/freedesktop/UDisks2/Manager org.freedesktop.DBus.Properties GetAll s org.freedesktop.UDisks2.Manager 2>&1 | grep -c -F a{sv}); "
    # Security audit P1: a link planted in /srv/models must not let root hand its target to halogen.
    # Only the NPU edition makes model folders, so on no-NPU this passes without testing much.
    "mkdir -p -m 755 /var/tmp/victim; mv /var/srv/models/custom /var/srv/models/custom.x; ln -s /var/tmp/victim /var/srv/models/custom; "
    "systemctl restart halogen-prepare; ls -ld /var/tmp/victim; rm /var/srv/models/custom; mv /var/srv/models/custom.x /var/srv/models/custom; "
    "systemctl restart halogen-prepare; "
    # Request records (#107): on adds the mount and counts only reach Halogen; off removes it.
    # Halogen doesn't run in the VM, so nothing is recorded: that part is checked on freyja.
    "halos records on --yes 2>&1 | cat > /tmp/rec; "
    "echo RECCONF $(halos config 2>/dev/null | grep -c -x -e HALOGEN_RECORD_DIR=/records -e HALOGEN_RECORD_TEXT=none) "
    "$(setpriv --reuid=halogen --regid=halogen --init-groups env XDG_RUNTIME_DIR=/run/user/970 systemctl --user cat halogen.service 2>/dev/null | grep -c -F srv/logs/halogen:/records); "
    # With recording on, the selftest sees the mount (it warned wrongly on freyja).
    # It runs with a variable its own tests use set: through halos that must change nothing
    # (STENV 0: the path never shows in a message; RECST proves there was output).
    "HALOS_USR_ETC=/none halos selftest > /tmp/stfull 2>&1; grep records: /tmp/stfull > /tmp/recst; echo STENV $(grep -c -e /none /tmp/stfull); echo RECST $(grep -c -e mount /tmp/recst) $(grep -c -e 'INFO records: on' /tmp/recst); cat /tmp/recst >> /tmp/rec; "
    "halos records off --yes 2>&1 | cat >> /tmp/rec; echo RECOFF $(ls /etc/containers/systemd/users/970/halogen.container.d | grep -c records); "
    "stat -c 'RECDIR %U %a' /var/srv/logs/halogen; cat /tmp/rec; "
    # The prompt cache on disk: its private folder, the mount in Halogen's unit, on by default.
    "stat -c 'PCDIR %U %a' /var/srv/models/.prompt-cache; "
    "echo PCACHE $(halos config 2>/dev/null | grep -c -x -e HALOGEN_CACHE_DIR=/models/.prompt-cache -e HALOGEN_CACHE_PRUNE_OLD=1) "
    "$(setpriv --reuid=halogen --regid=halogen --init-groups env -C / XDG_RUNTIME_DIR=/run/user/970 systemctl --user cat halogen.service 2>/dev/null | grep -c -F .prompt-cache:/models/.prompt-cache:noexec); "
    # Off mounts the folder read-only and stops telling Halogen about it; on puts both back and
    # leaves no file behind.
    "halos cache off --yes > /tmp/pc 2>&1; "
    "echo PCOFF $(setpriv --reuid=halogen --regid=halogen --init-groups env -C / XDG_RUNTIME_DIR=/run/user/970 systemctl --user cat halogen.service 2>/dev/null | grep -c -F .prompt-cache:/models/.prompt-cache:ro,noexec) "
    "$(halos config 2>/dev/null | grep -c -e HALOGEN_CACHE_DIR) "
    "$(setpriv --reuid=halogen --regid=halogen --init-groups env -C / XDG_RUNTIME_DIR=/run/user/970 systemctl --user cat halogen.service 2>/dev/null | grep -e ExecStart= | grep -o -F .prompt-cache:/models/.prompt-cache: | grep -c -e prompt); "
    "halos cache on --yes >> /tmp/pc 2>&1; "
    "echo PCON $(setpriv --reuid=halogen --regid=halogen --init-groups env -C / XDG_RUNTIME_DIR=/run/user/970 systemctl --user cat halogen.service 2>/dev/null | grep -c -F .prompt-cache:/models/.prompt-cache:noexec) "
    "$(halos config 2>/dev/null | grep -c -x -e HALOGEN_CACHE_DIR=/models/.prompt-cache) $(ls /etc/containers/systemd/users/halogen.container.d | grep -c prompt); cat /tmp/pc; "
    # Web search: bundled SearXNG joins Halogen's unit and settings, answers JSON on its own address
    # and through the front door on 8730; off undoes both. This boot has no network, so SearXNG's
    # pinned image comes from the probe disk (iso-install.sh copied it there with its index), and
    # its searches find nothing: the answer is JSON with an empty list.
    "setpriv --reuid=halogen --regid=halogen --init-groups env -C / HOME=/var/lib/halogen XDG_RUNTIME_DIR=/run/user/970 "
    "skopeo copy -q dir:/run/halos-probe/searxng containers-storage:docker.io/searxng/searxng:halos-vmtest > /tmp/ws 2>&1; "
    "echo WSIMG $? $(setpriv --reuid=halogen --regid=halogen --init-groups env -C / HOME=/var/lib/halogen XDG_RUNTIME_DIR=/run/user/970 "
    "podman image exists $(sed -n s/^SEARXNG_IMAGE=//p /usr/share/halogen/release.env) 2>> /tmp/ws; echo $?); "
    "halos web-search bundled --yes >> /tmp/ws 2>&1; "
    "echo WSON $(grep -c 'SearXNG answers' /tmp/ws) $(halos config 2>/dev/null | grep -c -x -e HALOGEN_WEB_SEARCH_URL=http://10.89.250.2:8080) "
    "$(setpriv --reuid=halogen --regid=halogen --init-groups env -C / XDG_RUNTIME_DIR=/run/user/970 systemctl --user cat halogen.service 2>/dev/null | grep -c -E -e '^ExecStart=.* --network[= ]halos-search:ip=10[.]89[.]250[.]3( |$)'); "
    "echo WSJSON $(curl -s -m 60 'http://127.0.0.1:18730/search?q=fedora&format=json' | jq -e '.results|type==\"array\"' 2>/dev/null | grep -c true) "
    "$({ curl -s -m 10 http://127.0.0.1:8730/healthz; echo; curl -sk -m 10 https://127.0.0.1:8730/healthz; echo; } | grep -c -x OK); "
    "halos selftest 2>&1 | grep -e web-search: -e network-config: >> /tmp/ws; "
    # What the search container said, and its user ID map (UserNS=auto: no line maps 970).
    "journalctl -q --no-pager -n 25 _SYSTEMD_USER_UNIT=halos-search.service >> /tmp/ws 2>&1; "
    "echo WSUIDMAP $(setpriv --reuid=halogen --regid=halogen --init-groups env -C / HOME=/var/lib/halogen XDG_RUNTIME_DIR=/run/user/970 "
    "podman exec halos-search cat /proc/self/uid_map 2>/dev/null | tr -s ' ' | tr '\\n' ,) >> /tmp/ws; "
    "halos web-search off --yes >> /tmp/ws 2>&1; "
    "echo WSOFF $(ls /etc/containers/systemd/users/970/halogen.container.d | grep -c -e web-search) $(halos config 2>/dev/null | grep -c -e WEB_SEARCH) "
    "$(setpriv --reuid=halogen --regid=halogen --init-groups env -C / XDG_RUNTIME_DIR=/run/user/970 systemctl --user is-active halos-search.service 2>/dev/null); cat /tmp/ws; "
    # Hardening: the logs volume can't hold programs, and Halogen's container is read-only.
    "echo RECMNT $(findmnt -n -o OPTIONS /var/srv/logs | tr , ' ' | xargs -n 1 | grep -c -x -e nodev -e nosuid -e noexec) "
    "$(setpriv --reuid=halogen --regid=halogen --init-groups env XDG_RUNTIME_DIR=/run/user/970 systemctl --user cat halogen.service 2>/dev/null | grep -c -e --read-only); "
    # Logs (#107): auditd runs with halOS's watches, a change in /etc/halos is recorded, and the
    # journal has halOS's cap.
    # The rule leaving Halogen out is loaded (-i would hide it failing), and a run of halos
    # from this login is found too (an exec rule on /usr, which is composefs here).
    "echo AUDIT $(systemctl is-active auditd) $(auditctl -l | grep -c -E -e 'key=|-k ') "
    "$(auditctl -l | grep -c -x -e '-a never,task -F uid=970 -F auid=970') "
    "$(auditctl -s | grep -c -x -e 'enabled 2'); auditctl -l | grep -e never; "
    # Hardening: the exemption is Halogen's login session only. Its service manager has login uid
    # 970; a file made by a unit it starts leaves no record, one made by root acting as halogen
    # (runuser from this login) does. The Quadlet folder is watched. The rules are locked.
    "echo HLOGIN $(cat /proc/$(systemctl show -p MainPID --value user@970.service)/loginuid); "
    # systemd-run --wait talks to the D-Bus user bus, and this login's DBUS_SESSION_BUS_ADDRESS is
    # root's, so halogen's is named. Only the records that create the files are counted (root's
    # rm afterwards is recorded under the same names), and AUDITRAN shows the unit made its file.
    "setpriv --reuid=970 --regid=970 --clear-groups env -C / XDG_RUNTIME_DIR=/run/user/970 "
    "DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/970/bus systemd-run --user --wait -q touch /srv/configs/audit-a; "
    "runuser -u halogen -- env -C / touch /srv/configs/audit-b; echo AUDITRAN $(ls /srv/configs | grep -c -e audit-a -e audit-b); "
    "touch /etc/containers/systemd/audit-q; rm -f /etc/containers/systemd/audit-q; "
    "auditctl -e 0 > /dev/null 2>&1; echo AUDITLOCK $? $(auditctl -s | grep -c -x -e 'enabled 2'); "
    "echo HCONF $(runuser -u halogen -- env -C / find /var/lib/halogen/.config -maxdepth 3 | xargs); "
    "touch /etc/halos/audit-probe; rm -f /etc/halos/audit-probe; halos version > /dev/null 2>&1; sleep 2; "
    "echo AUDITHIT $(ausearch -i -k halos-config 2>/dev/null | grep -c audit-probe) "
    "$(ausearch -i -w -k halos 2>/dev/null | grep -c -e type=SYSCALL); "
    "echo AUDITEX $(ausearch -i -k halogen-config 2>/dev/null | grep -c -e 'audit-a.*nametype=CREATE') "
    "$(ausearch -i -k halogen-config 2>/dev/null | grep -c -e 'audit-b.*nametype=CREATE') "
    "$(ausearch -i -k quadlet 2>/dev/null | grep -c -e audit-q); rm -f /srv/configs/audit-a /srv/configs/audit-b; "
    # Hardening: sshd refuses the halogen service user; on the NPU edition the model mounts are
    # noexec.
    "echo SSHDENY $(sshd -T -C user=halogen,host=x,addr=203.0.113.9 | grep -c -i -e 'denyusers halogen'); "
    "echo NPUMNT $(setpriv --reuid=halogen --regid=halogen --init-groups env -C / XDG_RUNTIME_DIR=/run/user/970 systemctl --user cat halogen.service 2>/dev/null | grep -e ExecStart= | grep -o -F noexec,nosuid,nodev | grep -c -e noexec); "
    # Halogen's network (#120): the generated unit puts it on halogen-internal, and Podman makes
    # that network internal (no route out) and without DNS. Podman's warnings (stderr) aren't part
    # of the answer: without the bus address it warns about a missing user session.
    "echo HNET $(setpriv --reuid=halogen --regid=halogen --init-groups env -C / XDG_RUNTIME_DIR=/run/user/970 systemctl --user cat halogen.service 2>/dev/null | grep -e ExecStart= | grep -c -E -e '--network[= ]halogen-internal( |$)') "
    "$(setpriv --reuid=970 --regid=970 --clear-groups env -C / XDG_RUNTIME_DIR=/run/user/970 DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/970/bus systemctl --user start halogen-internal-network.service > /dev/null 2>&1; echo $?) "
    "$(setpriv --reuid=970 --regid=970 --clear-groups env -C / HOME=/var/lib/halogen XDG_RUNTIME_DIR=/run/user/970 DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/970/bus podman network inspect halogen-internal --format '{{.Internal}}-{{.DNSEnabled}}-{{.IPv6Enabled}}-{{len .Routes}}-{{range .Subnets}}{{.Gateway}}{{end}}' 2>/dev/null); "
    "echo JOURNALCAP $(systemd-analyze cat-config systemd/journald.conf | grep -c -x SystemMaxUse=4G); "
    # fail2ban (#92): running with both jails; a ban becomes an entry in its nftables set and halos lifts
    # it; and the API filter matches the front door's real log line (a 503 here, Halogen being
    # down, with its status set to 401: the line's shape is what the filter depends on).
    "echo F2B $(systemctl is-active fail2ban) $(fail2ban-client status | grep -c -e 'halos-api, sshd'); "
    # It runs in its own SELinux domain: a sandbox option that blocked the switch from systemd's
    # domain (NoNewPrivileges did, for this policy) would leave it unable to write its database.
    "echo F2BDOM $(ps -o label= -C fail2ban-server | grep -c -e fail2ban_t); "
    # A ban is an entry in fail2ban's own nftables set (under its low CPU share, so it is waited
    # for), in a chain asked before firewalld's; it survives a firewalld reload; halos lifts it.
    "fail2ban-client set halos-api banip 203.0.113.9 > /dev/null 2>&1; "
    "for i in 1 2 3 4 5 6 7 8 9 10; do nft list set inet f2b-table addr-set-halos-api 2>/dev/null | grep -c -F 203.0.113.9 > /dev/null && break; sleep 2; done; "
    "echo F2BBAN $(nft list set inet f2b-table addr-set-halos-api 2>&1 | grep -c -F 203.0.113.9) "
    "$(nft list chain inet f2b-table f2b-chain 2>&1 | grep -c -e 'priority filter - 1' -e 'tcp dport 8731 ip saddr @addr-set-halos-api reject with tcp reset'); "
    "firewall-cmd --reload > /dev/null 2>&1; "
    "echo F2BRELOAD $(nft list set inet f2b-table addr-set-halos-api 2>&1 | grep -c -F 203.0.113.9); "
    "halos fail2ban unban 203.0.113.9 > /dev/null 2>&1; "
    "for i in 1 2 3 4 5 6 7 8 9 10; do nft list set inet f2b-table addr-set-halos-api 2>/dev/null | grep -c -F 203.0.113.9 > /dev/null || break; sleep 2; done; "
    "echo F2BUN $(nft list set inet f2b-table addr-set-halos-api 2>&1 | grep -c -F 203.0.113.9); "
    # The same for an IPv6 address on the API and an IPv4 one on SSH (its own set, port 22).
    "fail2ban-client set halos-api banip 2001:db8::9 > /dev/null 2>&1; fail2ban-client set sshd banip 203.0.113.10 > /dev/null 2>&1; "
    "for i in 1 2 3 4 5 6 7 8 9 10; do nft list set inet f2b-table addr-set-sshd 2>/dev/null | grep -c -F 203.0.113.10 > /dev/null && break; sleep 2; done; "
    "for i in 1 2 3 4 5 6 7 8 9 10; do nft list set inet f2b-table addr6-set-halos-api 2>/dev/null | grep -c -F 2001:db8::9 > /dev/null && break; sleep 2; done; "
    "echo F2BV6 $(nft list set inet f2b-table addr6-set-halos-api 2>&1 | grep -c -F 2001:db8::9) "
    "$(nft list chain inet f2b-table f2b-chain 2>&1 | grep -c -F 'tcp dport 8731 ip6 saddr @addr6-set-halos-api reject with tcp reset'); "
    "echo F2BSSH $(nft list set inet f2b-table addr-set-sshd 2>&1 | grep -c -F 203.0.113.10) "
    "$(nft list chain inet f2b-table f2b-chain 2>&1 | grep -c -F 'tcp dport 22 ip saddr @addr-set-sshd reject with tcp reset'); "
    "halos fail2ban unban 2001:db8::9 > /dev/null 2>&1; halos fail2ban unban 203.0.113.10 > /dev/null 2>&1; "
    "for i in 1 2 3 4 5 6 7 8 9 10; do nft list set inet f2b-table addr-set-sshd 2>/dev/null | grep -c -F 203.0.113.10 > /dev/null || break; sleep 2; done; "
    "echo F2BUN2 $(nft list set inet f2b-table addr6-set-halos-api 2>&1 | grep -c -F 2001:db8::9) $(nft list set inet f2b-table addr-set-sshd 2>&1 | grep -c -F 203.0.113.10); "
    # firewalld lets through only the ports it opens itself, not ports others DNAT: its running
    # rules send DNAT'd traffic to a chain that rejects it.
    "echo FWSTRICT $(nft list chain inet firewalld filter_INPUT_dnat 2>/dev/null | grep -c -e reject) $(systemctl is-active firewalld); "
    # irqbalance (#256) runs with the --banirq list of the kernel-managed interrupts (read-only
    # smp_affinity) and failed to move none since boot.
    "IRQPID=$(systemctl show -p MainPID --value irqbalance); "
    "echo IRQB $(systemctl is-active irqbalance) $(tr '\\0' '\\n' < /proc/$IRQPID/cmdline | grep -c -e '^--banirq=') "
    "$(find /proc/irq/[0-9]*/smp_affinity ! -perm -u+w | wc -l) $(journalctl -u irqbalance -b --no-pager -o cat | grep -c 'Cannot change IRQ'); "
    # fail2ban runs under its system-call filter and sees no system bus in its own mount namespace.
    "F2BPID=$(systemctl show -p MainPID --value fail2ban); "
    "echo F2BSEC $(grep -c -x 'Seccomp:.2' /proc/$F2BPID/status) $(nsenter -t $F2BPID -m test -S /run/dbus/system_bus_socket; echo $?); "
    # Why, if a ban didn't land: fail2ban's own last lines and SELinux's refusals for it.
    "journalctl -u fail2ban -n 15 --no-pager -o cat | sed -e 's/.*/F2BLOG &/'; "
    "echo F2BAVC $(ausearch -m avc -ts boot 2>/dev/null | grep -c -e fail2ban -e 'comm=.nft'); "
    "ausearch -m avc -ts boot 2>/dev/null | grep -e fail2ban -e 'comm=.nft' | tail -n 5 | cut -c 1-400 | sed -e 's/.*/F2BAVCL &/'; "
    # The front door takes 32 KB of request line and headers: more is refused (431), so an
    # access-log line always fits one journal entry (LineMax).
    "echo HDRCAP $(curl -s -o /dev/null -w '%{http_code}' -H \"X-Long: $(head -c 40000 /dev/zero | tr '\\0' a)\" http://127.0.0.1:8731/) "
    "$(systemd-analyze cat-config systemd/journald.conf | grep -c -x LineMax=256K); "
    # The filter through fail2ban's real journal reader. Halogen is down here, so the front
    # door's line is a 503, which Caddy logs at level error: the shipped pattern is run with
    # only those two words swapped, and must match that line (1 = some line matched).
    "curl -s -k -o /dev/null http://127.0.0.1:8731/v1/models; sleep 2; "
    "echo F2BRE $(fail2ban-regex -m _SYSTEMD_UNIT=halos-proxy.service systemd-journal "
    "\"$(sed -n 's/failregex = //p' /etc/fail2ban/filter.d/halos-api.conf | sed -e 's/info/error/' -e 's/401/503/')\" | grep -c -e ' [1-9][0-9]* matched'); "
    "echo F2BMEM $(systemctl show -p MemoryCurrent --value fail2ban); "
    # The guided install (#42): volume sizes; setup's hostname and admin; no password left behind.
    "lvs --noheadings --units g --nosuffix -o lv_name,lv_size halos; cat /etc/hostname; id admin; "
    "grep -rIlsE 'halogentest|adminsecret|bootsecret1' /etc /var/roothome /var/log /boot | sed 's/.*/PWLEAK &/'; "
    "echo PWJOURNAL $(journalctl -o cat | grep -cE 'halogentest|adminsecret|bootsecret1'); "
    # The serial getty has halOS's port check and still runs on a port that answers (QEMU's
    # ttyS0). QEMU's other ports don't fail like freyja's dead ttyS0, so the skip is checked there.
    "echo SERIALGETTY $(systemctl is-active serial-getty@ttyS0.service) "
    "$(systemctl show serial-getty@ttyS0.service -p ExecCondition --value | grep -c stty); "
    # The console owns the display's tty1 (halos-kiosk.service); getty@tty1 is masked.
    "echo KIOSK $(systemctl is-active halos-kiosk.service) $(systemctl is-enabled getty@tty1.service 2>&1 | head -1) "
    "$(ps -o args= -C halos | grep -c -- '--kiosk'); "
    # The recovery boot (phase 5): the installer's boot menu password and halOS's entry, boot
    # entries that carry $halos_recovery, and GRUB put nothing of it on this (normal) boot's line.
    "echo RECOV $(grep -c '^GRUB2_PASSWORD=grub\\.pbkdf2\\.sha512\\.100000\\.' /boot/grub2/user.cfg) "
    "$(head -n 1 /boot/grub2/custom.cfg | grep -c '^# halOS recovery boot') "
    "$(grep -l '^options.* \\$halos_recovery' /boot/loader/entries/*.conf | wc -l) "
    "$(grep -c 'halos_recovery\\|halos\\.recovery' /proc/cmdline) $(stat -c %a /boot/grub2/user.cfg); "
    # Unlock over SSH (#13): no early-boot network settings may stay in the running system.
    "for f in /run/NetworkManager/system-connections/*; do [ -e \"$f\" ] && echo NMRUN $f; done; "
    # Written to a file first and printed at once: the report runs for minutes, and a getty
    # reload on the serial port meanwhile can drop lines written straight to it (lost ESPRC
    # and RECCONF lines in the test-kernel job).
    "echo RESULT-END; } > /tmp/report.out 2>&1; cat /tmp/report.out > /dev/ttyS0\n")

SELFTEST = ("halos selftest > /tmp/st 2>&1; rc=$?; cat /tmp/st > /dev/ttyS0; "
    "grep -qF -f /srv/configs/api-key /tmp/st && echo SELFTEST-LEAK > /dev/ttyS0; "
    "cat /tmp/skip > /dev/ttyS0; echo SKIP-END > /dev/ttyS0; "
    "cat /run/issue.d/50-halos.issue > /dev/ttyS0; echo ISSUE-END > /dev/ttyS0; "
    "cat /run/motd.d/50-halos > /dev/ttyS0; "
    "echo SELFTEST-RC=$rc > /dev/ttyS0\n")

# A recovery boot (phase 5): typed into the root shell halos-recovery.service gives tty1. The
# switch in grubenv is already cleared; lockdown goes on (sshd stops, a getty won't start) and off.
RECOVERY = ("{ echo RECOVERY-START; cat /proc/cmdline; "
    "echo RECBOOT $(systemctl is-active halos-recovery.service) $(systemctl is-active halos-kiosk.service) "
    "$(grep -c halos_recovery /boot/grub2/grubenv); "
    "halos recovery status; echo RECLOGIN $(cat /proc/self/loginuid) $TMOUT; "
    "halos do fail2ban on --yes > /dev/null 2>&1; echo ASLOGIN $? "
    "$(ausearch -m USER_CMD 2> /dev/null | grep -c halosd-action) "
    "$(ausearch -i -w -k halos --loginuid 0 2> /dev/null | grep -c -e 'a1=fail2ban'); "
    "halos do lockdown on --yes; echo LOCKON-RC=$?; systemctl start getty@tty3.service autovt@tty4.service kmsconvt@tty5.service; "
    "echo LOCKDOWN $(systemctl is-active sshd.service) $(systemctl is-active getty@tty3.service) "
    "$(systemctl is-active autovt@tty4.service) $(systemctl is-active kmsconvt@tty5.service) $(cat /etc/halos/lockdown); "
    "halos selftest > /tmp/rst 2>&1; grep -E '^(PASS|WARN|FAIL|INFO) (recovery|recovery-switch|lockdown|kiosk|debug-shell):' /tmp/rst; "
    "halos do lockdown off --yes; echo LOCKOFF-RC=$?; "
    "echo UNLOCK $(systemctl is-active sshd.service) $(test -e /etc/halos/lockdown && echo flag || echo noflag); "
    "echo RECOVERY-END; } > /tmp/rec.out 2>&1; cat /tmp/rec.out > /dev/ttyS0\n")

# First-boot setup's results (src/console/setup.go), then the same changes from the command line.
# SETUPAVC counts SELinux refusals about the host name or time zone; SETUPNOTE counts halos's
# fallback (hostcmd.go: it writes the file itself when the daemon is refused).
NAMES = "hostname|localtime|hostnamed|timedated|systemd-hostnam|systemd-timedat"
SETUPCHK = ("{ echo SETUPCHK-START; "
    "echo SETUPHOST $(hostnamectl --static hostname) $(cat /etc/hostname) $(uname -n); "
    "echo SETUPZONE $(timedatectl show -p Timezone --value) $(readlink /etc/localtime); "
    "echo SETUPMARK $(test -e /var/lib/halos/first-admin; echo $?) $(id -nG admin | tr ' ' ,); "
    "if [ -s /etc/crypttab ]; then d=$(/usr/libexec/halogen/tang-unlock device); "
    "echo SETUPDISK $(halos disk-passphrase status) "
    "$(printf %s halogentest | cryptsetup open --test-passphrase --key-file=- $d > /dev/null 2>&1; echo $?) "
    # The TPM's keys and their PCRs: one, bound to PCR 7 (save-tpm's had none).
    "$(cryptsetup luksDump --dump-json-metadata $d | jq -c '[.tokens[] | select(.type == \"systemd-tpm2\") | .[\"tpm2-pcrs\"]]'); fi; "
    "halos timezone America/New_York > /tmp/tz 2>&1; echo CLIZONE-RC=$? $(timedatectl show -p Timezone --value); "
    "halos hostname halostest-cli > /tmp/hn 2>&1; echo CLIHOST-RC=$? $(hostnamectl --static hostname); "
    "halos hostname halostest >> /tmp/hn 2>&1; echo CLIBACK-RC=$? $(hostnamectl --static hostname) $(uname -n); cat /tmp/tz /tmp/hn; "
    "echo SETUPNOTE $(grep -c 'refused it' /tmp/tz /tmp/hn | awk -F: '{n += $2} END {print n}') "
    "$(journalctl -b --no-pager -o cat | grep -c -e 'hostnamectl refused it' -e 'timedatectl refused it'); "
    # A typed disk passphrase (the no-TPM path's --passphrase=) must not stay in Anaconda's saved
    # kickstart or logs: SETUPKS <files with a passphrase= value> <saved kickstarts found>. SETUPKSKEY
    # counts bare 64-hex lines (save-tpm's key, wiped from the disk after install), for the record.
    "ks=$(ls -d /root/anaconda-ks.cfg /root/original-ks.cfg /sysroot/root/anaconda-ks.cfg 2>/dev/null); "
    "echo SETUPKS $(grep -rlE -- 'passphrase=[^ ]' $ks /var/log/anaconda 2>/dev/null | wc -l) $(echo $ks | wc -w) "
    "$(grep -rlE -- 'passphrase=[^ ]' $ks /var/log/anaconda 2>/dev/null | head -n 3 | tr '\\n' ' '); "
    "echo SETUPKSKEY $(grep -rhcE '^[0-9a-f]{64}$' $ks /var/log/anaconda 2>/dev/null | awk '{n += $1} END {print n + 0}'); "
    f"echo SETUPAVC $(ausearch -m AVC,USER_AVC -ts boot 2>/dev/null | grep -c -E '{NAMES}'); "
    f"ausearch -m AVC,USER_AVC -ts boot 2>/dev/null | grep -E '{NAMES}' | tail -n 5 | cut -c 1-400 | sed -e 's/^/SETUPAVCL /'; "
    "echo SETUPCHK-END; } > /tmp/setupchk 2>&1; cat /tmp/setupchk > /dev/ttyS0\n")

# Each step says when it starts on the serial console, so a slow step shows; what Caddy was
# given, what listens, its status and log come at the end.
step = lambda n: "echo HTTPS-STEP-" + n + " $(date +%s) > /dev/ttyS0; "
# No --retry: curl retries a 503 and obeys its Retry-After (30 s), and a 503 is the answer
# expected here; halos has already waited for Caddy to answer.
c = "curl -sS -m 10 -o /dev/null "
HTTPS = (step("on") + "halos https self-signed --yes > /tmp/https 2>&1; echo HTTPS-RC=$? >> /tmp/https; "
    + step("ca") + "/usr/libexec/halogen/https ca > /tmp/ca.pem; "
    # What Caddy was given and what listens, before any request.
    + "{ cat /run/halos-https/proxy.env; ss -tlnp; systemctl show halos-proxy -p ActiveState -p SubState -p NRestarts; } > /tmp/https-diag 2>&1; "
    + step("curl") + c + "-w 'CURL %{http_code}' --cacert /tmp/ca.pem https://127.0.0.1:8731/health >> /tmp/https 2>&1; echo >> /tmp/https; "
    + c + "-w 'REDIRECT %{http_code}' http://127.0.0.1:8731/health >> /tmp/https 2>&1; echo >> /tmp/https; "
    + step("selftest") + "halos selftest 2>&1 | grep -E 'https|proxy:|engine:|api-ipv6' >> /tmp/https; "
    + "systemctl status halos-proxy --no-pager -n 0 >> /tmp/https-diag 2>&1; journalctl -b -u halos-proxy --no-pager -o cat -n 25 >> /tmp/https-diag 2>&1; "
    + step("off") + "halos https off --yes >> /tmp/https 2>&1; echo OFF-RC=$? >> /tmp/https; "
    + step("back") + c + "-w 'BACK %{http_code}' http://127.0.0.1:8731/health >> /tmp/https 2>&1; echo >> /tmp/https; "
    # DNS credentials reach Caddy as systemd credentials (LoadCredential=), readable by its user,
    # and gone after forget-dns. (The runtime-folder count is only a smoke check: the copy
    # happened in letsencrypt mode, which tests/https.sh covers.) A made-up DuckDNS token:
    # the mode stays off, so nothing is asked of DuckDNS.
    + step("cred") + "printf 'api_token=0123abcd-0123-abcd-0123-0123456789ab' | /usr/libexec/halogen/https dns-stage duckdns >> /tmp/https 2>&1; "
    + "/usr/libexec/halogen/https dns-commit; systemctl restart halos-proxy; sleep 3; "
    + "echo CRED $(stat -c '%a %U' /run/credentials/halos-proxy.service/dns_api_token) $(ls -A /run/halos-proxy | grep -c dns) >> /tmp/https 2>&1; "
    + "u=$(ps -o uid= -p $(systemctl show -P MainPID halos-proxy)); "
    + "echo CREDREAD $(setpriv --reuid=$u --regid=$u --clear-groups head -c 4 /run/credentials/halos-proxy.service/dns_api_token | wc -c) >> /tmp/https 2>&1; "
    # forget-dns restarts Caddy itself, so the token it had loaded goes too.
    + "halos https forget-dns --yes >> /tmp/https 2>&1; sleep 3; "
    + "echo CREDGONE $(ls -A /run/credentials/halos-proxy.service | grep -c api_token) $(systemctl is-active halos-proxy) >> /tmp/https 2>&1; "
    # Each switch changes the login screen's line, and agetty's reload on the serial console
    # can swallow what is written meanwhile (login-status runs every 30 s): wait it out.
    + step("print") + "sleep 35; cat /tmp/https /tmp/https-diag > /dev/ttyS0; echo HTTPS-END > /dev/ttyS0\n")

# The one-question install sets up no SSH unlock: turned on as people do, with the test's key.
SSHU = ("halos ssh-unlock on --key \"$(cat /run/halos-probe/unlock-key.pub)\" --yes > /tmp/sshu 2>&1; echo SSHUON-RC=$? >> /tmp/sshu; "
    "halos ssh-unlock >> /tmp/sshu 2>&1; echo SSHU-RC=$? >> /tmp/sshu; "
    "echo CHOICE $(/usr/libexec/halogen/ssh-unlock choice) >> /tmp/sshu; "
    "halos selftest 2>&1 | grep ssh-unlock >> /tmp/sshu; "
    # What the installer's save-unlock said (/var/log/anaconda keeps the %post output).
    "grep -h halOS /var/log/anaconda/ks-script-*.log >> /tmp/sshu; "
    "cat /tmp/sshu > /dev/ttyS0; echo SSHU-END > /dev/ttyS0\n")

# Unlock from a tang server (#44). The test's tang server answers at 10.0.2.100 (QEMU's guestfwd,
# tests/iso-install.sh); its signing key's thumbprint comes in HALOS_TEST_TANG_THP. Bound with TPM
# and tang (the default with a TPM), then bound again (renew), which must leave one binding; the
# TPM-only unlock is gone and halogen-enroll-tpm refuses to add it back.
THP = os.environ.get("HALOS_TEST_TANG_THP", "none")
TANGBIND = (f"PASSWORD=halogentest halos tang-unlock on http://10.0.2.100 --thp {THP} --yes > /tmp/tb 2>&1; echo TANGBIND-RC=$? >> /tmp/tb; "
    f"PASSWORD=halogentest halos tang-unlock renew --thp {THP} --yes >> /tmp/tb 2>&1; echo RENEW-RC=$? >> /tmp/tb; "
    "halos tang-unlock >> /tmp/tb 2>&1; d=$(/usr/libexec/halogen/tang-unlock device); clevis luks list -d $d >> /tmp/tb 2>&1; "
    "echo TANGSLOTS $(clevis luks list -d $d | grep -c -w tang) $(clevis luks list -d $d | grep -c -w tpm2) "
    "$(cryptsetup luksDump $d | grep -c -E '^[[:space:]]*[0-9]+: systemd-tpm2') >> /tmp/tb; "
    "PASSWORD=halogentest halogen-enroll-tpm >> /tmp/tb 2>&1; echo ENROLLGUARD $? >> /tmp/tb; "
    "cat /tmp/tb > /dev/ttyS0; echo TANGBIND-END > /dev/ttyS0\n")
# The boot the server unlocked: what the initramfs's units said, the selftest's lines, and no
# early-boot network settings left in the running system.
TANG = ("halos tang-unlock > /tmp/tg 2>&1; halos selftest 2>&1 | grep -e luks >> /tmp/tg; "
    "journalctl -b -o cat -u halos-tang-unlock -u clevis-luks-askpass -u halos-initrd-net-teardown >> /tmp/tg 2>&1; "
    "echo TANGJ $(journalctl -b -o cat -u halos-tang-unlock | grep -c -e 'asking the tang server') "
    "$(journalctl -b -o cat -u clevis-luks-askpass | grep -c -e 'Unlocked .* successfully') "
    "$(journalctl -b -o cat -u halos-initrd-net-teardown | grep -c -i -e finished -e deactivated) >> /tmp/tg; "
    "for f in /run/NetworkManager/system-connections/*; do [ -e \"$f\" ] && echo NMRUN $f; done >> /tmp/tg; "
    "cat /tmp/tg > /dev/ttyS0; echo TANG-END > /dev/ttyS0\n")

# UPS (halos ups): a stand-in NUT server on 127.0.0.1 (the first boot has no network) knows one UPS,
# "ups", and logs each command word (never the password). Its status comes from /tmp/upsd.status.
# upsmon must start in its own SELinux domain under the unit's sandbox, log in, and pass the
# selftest; then it is turned off again. At the fourth boot (tang unlock) it is turned on again and
# the UPS goes "on battery, low battery": upsmon must power the VM off (a real forced shutdown,
# upsfsdtang). The plain-disk path's upsfsd is kept for local runs; CI installs only the NPU edition.
UPSD = r"""
import socket, threading
def status():
    try: return open("/tmp/upsd.status").read().split("\n")[0].strip() or "OL"
    except OSError: return "OL"
import collections
logins = collections.Counter(); lock = threading.Lock()
def log(w):
    with lock: open("/tmp/upsd.log", "a").write(w + "\n")
def serve(c, peer):
    f = c.makefile("rb"); me = None
    try:
        for raw in f:
            a = raw.decode("ascii", "replace").split()
            if not a: continue
            log(a[0] if a[0] != "PASSWORD" else "PASSWORD")
            if a[:3] == ["GET", "VAR", "ups"] and len(a) == 4:
                r = 'VAR ups ups.status "%s"' % status() if a[3] == "ups.status" else "ERR VAR-NOT-SUPPORTED"
            elif a[:2] == ["GET", "VAR"]: r = "ERR UNKNOWN-UPS"
            elif a[:3] == ["LIST", "VAR", "ups"]:
                r = "\n".join(["BEGIN LIST VAR ups", 'VAR ups battery.charge "100"', 'VAR ups battery.runtime "1800"',
                               'VAR ups ups.status "%s"' % status(), "END LIST VAR ups"])
            elif a[:3] == ["LIST", "CLIENT", "ups"]:
                with lock: r = "\n".join(["BEGIN LIST CLIENT ups"] + ["CLIENT ups " + x for x in sorted(a for a, n in logins.items() if n > 0)] + ["END LIST CLIENT ups"])
            elif a[0] in ("USERNAME", "PASSWORD"): r = "OK"
            elif a[:2] == ["LOGIN", "ups"]:
                if not me:
                    me = peer
                    with lock: logins[peer] += 1
                r = "OK"
            elif a[0] == "LOGOUT": c.sendall(b"OK Goodbye\n"); break
            elif a[0] == "STARTTLS": r = "ERR FEATURE-NOT-CONFIGURED"
            else: r = "ERR UNKNOWN-COMMAND"
            c.sendall((r + "\n").encode())
    except OSError: pass
    finally:
        if me:
            with lock: logins[me] -= 1
        c.close()
s = socket.socket(); s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(("127.0.0.1", 3493)); s.listen(8)
while True:
    c, addr = s.accept(); threading.Thread(target=serve, args=(c, addr[0]), daemon=True).start()
"""
UPS = ("setsid python3 -I /run/halos-probe/upsd.py > /tmp/upsd.err 2>&1 < /dev/null & sleep 2; "
    "printf 'vmtest.Pw1\\n' | halos ups on ups@127.0.0.1 --yes > /tmp/ups 2>&1; echo UPSON-RC=$? >> /tmp/ups; sleep 15; "
    "p=$(systemctl show -P MainPID nut-monitor.service); "
    "echo UPSACT $(systemctl is-active nut-monitor.service) $(systemctl is-enabled nut-monitor.service nut.target | tr '\\n' ' ') >> /tmp/ups; "
    "echo UPSDOM $(ps -o label= -C upsmon | cut -d: -f3 | sort -u | tr '\\n' ' ') >> /tmp/ups; "
    "echo UPSSEC $(awk '/^Seccomp:/ {print $2}' /proc/$p/status) >> /tmp/ups; "
    # ups on's probe logs in once too (and waits for upsmon's own login): count upsmon's only.
    "echo UPSLOGIN $(( $(grep -c '^LOGIN' /tmp/upsd.log) - 1 )) >> /tmp/ups; "
    "echo UPSDENY $(systemctl show -P IPAddressDeny nut-monitor.service) >> /tmp/ups; "
    "echo UPSKILLED $(ausearch -m SECCOMP -ts boot 2>/dev/null | grep -c -e upsmon -e nut_upsmon_t) "
    "$(systemctl show -P NRestarts nut-monitor.service) $(systemctl show -P Restart nut-monitor.service) >> /tmp/ups; "
    "echo UPSAVC $(ausearch -m AVC,USER_AVC -ts boot 2>/dev/null | grep -c nut_upsmon_t) >> /tmp/ups; "
    "halos selftest 2>&1 | grep -E '^[A-Z]+ ups' >> /tmp/ups; "
    "{ ausearch -m AVC,SECCOMP -ts boot 2>/dev/null | grep -e upsmon -e nut_upsmon_t | tail -n 5; "
    "journalctl -b -u nut-monitor --no-pager -o cat -n 30; cat /tmp/upsd.err; } >> /tmp/ups-diag 2>&1; "
    # Each switch can change the login screen's line, and agetty's reload on the serial console
    # can swallow what is written meanwhile (as in HTTPS): wait it out.
    "sleep 35; cat /tmp/ups /tmp/ups-diag > /dev/ttyS0; echo UPS-END > /dev/ttyS0\n")
UPSOFF = ("halos ups off > /tmp/upsoff 2>&1; echo UPSOFF-RC=$? >> /tmp/upsoff; "
    "echo UPSOFFST $(systemctl is-active nut-monitor.service) $(systemctl is-enabled nut-monitor.service nut.target | tr '\\n' ' ') "
    "$(grep -c vmtest /etc/ups/upsmon.conf) >> /tmp/upsoff; sleep 35; cat /tmp/upsoff > /dev/ttyS0; echo UPSOFF-END > /dev/ttyS0\n")
# upsmon's log to the serial console, then the UPS runs low on battery: upsmon powers the VM off.
UPSFSD = ("setsid journalctl -f -n 0 -o cat -u nut-monitor > /dev/ttyS0 2>&1 < /dev/null & sleep 2; "
    "echo 'OB LB' > /tmp/upsd.status; echo UPS-FSD-SENT > /dev/ttyS0\n")

# On the NPU run (one install test since December 2026) the forced shutdown ends the fourth boot,
# after the tang checks: the stand-in again, upsmon turned on, then "on battery, low battery".
UPSFSD_TANG = ("setsid python3 -I /run/halos-probe/upsd.py > /tmp/upsd.err 2>&1 < /dev/null & sleep 2; "
    "printf 'vmtest.Pw1\\n' | halos ups on ups@127.0.0.1 --yes > /tmp/ups 2>&1; rc=$?; echo UPSON-RC=$rc > /dev/ttyS0; "
    "[ $rc = 0 ] || sed 's/^/UPSON: /' /tmp/ups > /dev/ttyS0; sleep 15; "
    + UPSFSD)

SCRIPTS = {"setupcheck": SETUPCHK, "report": REPORT, "selftest": SELFTEST, "https": HTTPS, "sshu": SSHU, "tangbind": TANGBIND, "tang": TANG,
           "ups": UPS, "upsoff": UPSOFF, "upsfsd": UPSFSD, "upsfsdtang": UPSFSD_TANG, "recovery": RECOVERY}
PROBE = "/run/halos-probe"

if len(sys.argv) == 3 and sys.argv[1] == "--scripts":
    d = pathlib.Path(sys.argv[2])
    d.mkdir(parents=True, exist_ok=True)
    for name, text in SCRIPTS.items():
        (d / f"{name}.sh").write_text(text)
    (d / "upsd.py").write_text(UPSD)
    sys.exit(0)

sock_path, serial, out = sys.argv[1:4]
mode = sys.argv[4] if len(sys.argv) > 4 and sys.argv[4] else "plain"
# First-boot setup comes first; after it the boot goes on as the older plain or luks-stale one.
setup = {"setup": "plain", "setup-luks": "luks-stale"}.get(mode)
encrypted = mode == "setup-luks"
if setup:
    mode = setup
luks = mode in ("luks", "luks-stale", "luks-enroll", "tang-down", "recovery-luks") and not setup
asked = False
serial, out = pathlib.Path(serial), pathlib.Path(out)
KEYS = {" ": "spc", "-": "minus", "=": "equal", ".": "dot", "/": "slash", ";": "semicolon",
        ",": "comma", "'": "apostrophe", "\n": "ret",
        "[": "bracket_left", "]": "bracket_right", "\\": "backslash"}
SHIFT = {"_": "minus", "|": "backslash", ">": "dot", "{": "bracket_left", "}": "bracket_right",
         "&": "7", "*": "8", "(": "9", ")": "0", "$": "4", "?": "slash", '"': "apostrophe", "!": "1",
         "@": "2", "#": "3", ":": "semicolon", "+": "equal", "<": "comma", "%": "5"}

time.sleep(5)
mon = socket.socket(socket.AF_UNIX)
mon.connect(sock_path)

def cmd(text):
    mon.send((text + "\n").encode())
    time.sleep(0.05)

def run(name):
    """Run one of SCRIPTS from the HALOS_PROBE disk, mounted after login."""
    typed(f"bash {PROBE}/{name}.sh\n")

def typed(text):
    for ch in text:
        if ch in SHIFT: key = "shift-" + SHIFT[ch]
        elif ch in KEYS: key = KEYS[ch]
        elif ch.isupper(): key = "shift-" + ch.lower()
        else: key = ch
        cmd("sendkey " + key)

def screen():
    shot = out / "console.png"
    cmd(f"screendump {shot} -f png")
    time.sleep(2)
    return subprocess.run(["tesseract", shot, "-"], capture_output=True, text=True).stdout

def squash(t):
    """Letters and digits only: OCR reads the kernel's console font in pieces."""
    return re.sub(r"[^a-z0-9]", "", t.lower())

# First-boot setup on the display (src/console/setup.go): each step's words on screen (any one
# will do), then what is typed. Entries only go on: a step waits for the one before to finish.
CLEAR = "\x15"   # Ctrl-U empties a field (host name and time zone start filled in)
SETUP = [("admin account", ["welcome", "adminaccount", "makeonenow"], "admin\nadminsecret\nadminsecret\n"),
         ("recovery passphrase", ["recoverypass", "awayfrom", "tpmunlocks"], "halogentest\nhalogentest\n"),
         ("boot menu password", ["bootmenu", "guardsthe", "usernameisroot"], "bootsecret1\nbootsecret1\n"),
         ("host name", ["hostname", "othermachinessee"], CLEAR + "halostest\n"),
         ("time zone", ["timezone", "forthelogs"], CLEAR + "Europe/Berlin\n"),
         ("network", ["network", "typedhcp", "staysasitis"], "\n"),   # Enter keeps it (no NIC here)
         ("model", ["chosenbymemory", "upanddownchoose", "themodelhalogen"], "\n"),   # Enter keeps auto: nothing sent
         ("done", ["setupisdone", "openthe", "laterasanadmin"], "\n")]

def setup_step(i, name, words, seconds, or_next=()):
    """Waits for a step's words; True, or False when the next step's words (or_next) came first."""
    deadline, text = time.time() + seconds, ""
    while time.time() < deadline:
        text = screen()
        flat = squash(text)
        if any(w in flat for w in words):
            (out / "console.png").replace(out / f"setup-{i}.png")
            return True
        if any(w in flat for w in or_next):
            return False
        # The TPM-only disk must unlock by itself; a refused step says "Not done".
        if i == 0 and "passphrase" in text.lower():
            print(text)
            sys.exit("the disk asked for its passphrase: the TPM did not unlock the new install")
        if "notdone" in flat or "differ" in flat:
            print(text)
            sys.exit(f"first-boot setup refused a step before {name}")
        time.sleep(5)
    print(text)
    sys.exit(f"first-boot setup: the {name} step never showed")

if setup:
    for i, (name, words, keys) in enumerate(SETUP):
        if name == "recovery passphrase" and not encrypted:
            continue
        # A plain disk may have no boot menu password step (offered on encrypted disks only).
        nxt = SETUP[i + 1][1] if name == "boot menu password" and not encrypted else ()
        if not setup_step(i, name, words, 900 if i == 0 else 180, nxt):
            continue
        time.sleep(1)
        if keys.startswith(CLEAR):
            cmd("sendkey ctrl-u")
        typed(keys.removeprefix(CLEAR))
    time.sleep(3)
    cmd("sendkey ctrl-alt-f2")

deadline = time.time() + 600
while time.time() < deadline:
    time.sleep(15)
    text = screen()
    # In tang mode the prompt is up until clevis answers it (no TPM-only unlock): never typed.
    if mode in ("tpm", "tpm-tang") and "passphrase" in text.lower():
        print(text)
        sys.exit("the disk asked for its passphrase: the TPM did not unlock it")
    if luks and "passphrase" in text.lower():
        typed("halogentest\n")
        luks = False
        asked = True
        continue
    low = text.lower()
    # A recovery boot: tty1 is a root shell already (halos-recovery.service), nothing to log in.
    if mode in ("recovery", "recovery-luks"):
        if "sudo is not needed here" in low:
            break
        if "sign in" in low or "overview" in low:
            print(text)
            sys.exit("the recovery boot showed the console, not the recovery shell")
        continue
    # tty1 shows the console (halos-kiosk.service), with no login prompt: log in on tty2.
    # Without kmscon on tty1 the console is drawn by the kernel's own small font, which OCR reads
    # in pieces: its title bar names the host (halostest), which a login prompt shows only with
    # "login:" beside it.
    if ("sign in" in low or "screens" in low or "halostest" in low or "halos" in low and "overview" in low) \
            and "login:" not in text and "passphrase" not in low:
        cmd("sendkey ctrl-alt-f2")
        continue
    if "login:" in text:
        break
else:
    print(text)
    sys.exit("no login prompt appeared")
if mode in ("luks", "luks-stale", "luks-enroll", "tang-down", "recovery-luks") and not asked and not setup:
    sys.exit("the disk was expected to ask for its passphrase, but it did not")
if mode == "tang-down":
    sys.exit(0)

# Root is locked: the admin made in first-boot setup signs in and becomes root, as people do.
if mode not in ("recovery", "recovery-luks"):
    typed("admin\n"); time.sleep(3)
    typed("adminsecret\n"); time.sleep(5)
    typed("sudo -i\n"); time.sleep(5)
    typed("adminsecret\n"); time.sleep(5)
# The user services start after the fabric clock, which waits about a minute for a GPU
# that a VM does not have. Give them time before reporting.
typed("timeout 180 sh -c 'until journalctl -o cat _SYSTEMD_USER_UNIT=halogen-fetch.service | grep -q halogen-fetch; do sleep 5; done'\n")
time.sleep(5)
# The scripts' disk (see the top). Without it nothing below can run: say so at once.
typed(f"mkdir -p {PROBE}; mount -o ro LABEL=HALOS_PROBE {PROBE} || echo PROBE-MOUNT-FAILED > /dev/ttyS0\n")
time.sleep(3)

def wait_serial(marker, seconds):
    deadline = time.time() + seconds
    while time.time() < deadline:
        time.sleep(5)
        log = serial.read_text(errors="replace")
        if "PROBE-MOUNT-FAILED" in log:
            sys.exit("the HALOS_PROBE disk with the test scripts could not be mounted")
        if marker in log:
            return log
    sys.exit(f"{marker} never reached the serial log")

if setup:
    run("setupcheck")
    log = wait_serial("SETUPCHK-END", 300)
    (out / "setup-check.txt").write_text(re.sub(r"\x1b\[[0-9;]*[A-Za-z]", "", log.split("SETUPCHK-START")[-1].split("SETUPCHK-END")[0]))

if mode in ("recovery", "recovery-luks"):
    # Sourced, not run with bash: TMOUT is the shell's own variable (not exported), and the
    # report reads it from the root shell itself.
    typed(f". {PROBE}/recovery.sh\n")
    log = wait_serial("RECOVERY-END", 600)
    (out / "recovery.txt").write_text(re.sub(r"\x1b\[[0-9;]*[A-Za-z]", "", log.split("RECOVERY-START")[-1].split("RECOVERY-END")[0]))
    typed("systemctl poweroff\n")
    sys.exit(0)

if mode == "tang":
    run("tang")
    log = wait_serial("TANG-END", 300)
    (out / "tang.txt").write_text(re.sub(r"\x1b\[[0-9;]*[A-Za-z]", "", log.split("TANG-END")[0][-20000:]))
    # The next (fifth) boot is a recovery boot (phase 5), as the boot menu's entry would make it.
    typed("halos recovery next-boot > /dev/ttyS0 2>&1; echo NEXTBOOT-RC=$? > /dev/ttyS0\n")
    log = wait_serial("NEXTBOOT-RC=", 60)
    if "NEXTBOOT-RC=0" not in log:
        print(log.split("TANG-END")[-1])
        sys.exit("halos recovery next-boot failed")
    # The last step of this boot: upsmon powers the VM off (tests/iso-install.sh waits for it).
    run("upsfsdtang")
    wait_serial("UPS-FSD-SENT", 120)
    sys.exit(0)

run("report")
log = wait_serial("RESULT-END", 300)
report = log.split("RESULT-START")[-1].split("RESULT-END")[0]
(out / "report.txt").write_text(re.sub(r"\x1b\[[0-9;]*[A-Za-z]", "", report))
# The same self-check people run on hardware. A VM has no GPU, so some checks fail here;
# iso-install.sh checks the ones a VM can pass.
# The real API key is compared inside the VM (grep -f never prints it); only a marker leaves.
# The display's setup released the download already: the login line no longer waits, and --skip says so.
typed("cat /run/issue.d/50-halos.issue > /dev/ttyS0; echo SETUP-WAIT-END > /dev/ttyS0; "
      "halos setup --skip > /tmp/skip 2>&1; sleep 45; echo SETUP-SKIPPED > /dev/ttyS0\n")
log = wait_serial("SETUP-SKIPPED", 180)
(out / "setup.txt").write_text(log.split("RESULT-END")[-1].split("SETUP-SKIPPED")[0])
run("selftest")
log = wait_serial("SELFTEST-RC=", 300)
selftest = log.split("RESULT-END")[-1].split("SELFTEST-RC=")[0]
(out / "selftest.txt").write_text(re.sub(r"\x1b\[[0-9;]*[A-Za-z]", "", selftest))

# HTTPS (#102): self-signed, then back to plain HTTP. Halogen isn't up in the VM, so Caddy's own
# 503 note answers /health: CURL 503 means the TLS handshake passed with halOS's authority.
if mode in ("plain", "luks-stale"):   # the first boot only
    run("https")
    log = wait_serial("HTTPS-END", 600)
    (out / "https.txt").write_text(re.sub(r"\x1b\[[0-9;]*[A-Za-z]", "", log.split("SELFTEST-RC=")[-1].split("HTTPS-END")[0]))

if mode in ("plain", "luks-stale"):   # the first boot only
    run("ups")
    log = wait_serial("UPS-END", 600)
    (out / "ups.txt").write_text(re.sub(r"\x1b\[[0-9;]*[A-Za-z]", "", log.split("HTTPS-END")[-1].split("UPS-END")[0]))
    if mode == "plain":
        # The next boot is a recovery boot (phase 5), as the boot menu's entry would make it.
        typed("halos recovery next-boot > /dev/ttyS0 2>&1; echo NEXTBOOT-RC=$? > /dev/ttyS0\n")
        log = wait_serial("NEXTBOOT-RC=", 60)
        if "NEXTBOOT-RC=0" not in log:
            print(log.split("UPS-END")[-1])
            sys.exit("halos recovery next-boot failed")
        # The last step of this run: upsmon powers the VM off (tests/iso-install.sh waits for it).
        run("upsfsd")
        wait_serial("UPS-FSD-SENT", 60)
        sys.exit(0)
    run("upsoff")
    log = wait_serial("UPSOFF-END", 120)
    (out / "ups-off.txt").write_text(log.split("UPS-END")[-1].split("UPSOFF-END")[0])

if mode == "luks-stale" and os.environ.get("HALOS_TEST_SSH_UNLOCK"):
    # Unlock over SSH (#13), set up by the installer (TPM and SSH): the next boot asks over SSH too.
    run("sshu")
    log = wait_serial("SSHU-END", 120)
    (out / "ssh-unlock.txt").write_text(log.split("SELFTEST-RC=")[-1].split("SSHU-END")[0])

if mode == "tpm-tang":
    run("tangbind")
    log = wait_serial("TANGBIND-END", 300)
    (out / "tang-bind.txt").write_text(log.split("SELFTEST-RC=")[-1].split("TANGBIND-END")[0])
    typed("systemctl poweroff\n")

if mode in ("luks-stale", "luks-enroll", "ssh-enroll"):
    # Exactly what INSTALL.md tells people to run; PASSWORD answers the passphrase prompt.
    # For a stale binding, PCR 7 is first extended so the TPM records a value the next boot
    # won't reproduce, like a BIOS or Secure Boot change after enrolling.
    # pcrextend skips non-UKI boots unless told to measure; then check PCR 7 really moved.
    stale = ("before=$(cat /sys/class/tpm/tpm0/pcr-sha256/7) && "
             "SYSTEMD_FORCE_MEASURE=1 /usr/lib/systemd/systemd-pcrextend --pcr=7 halogen-test-stale && "
             "[ \"$(cat /sys/class/tpm/tpm0/pcr-sha256/7)\" != \"$before\" ] && echo PCR7-CHANGED && "
             if mode == "luks-stale" else "")
    typed("{ " + stale + "PASSWORD=halogentest halogen-enroll-tpm; } "
          "> /dev/ttyS0 2>&1; echo ENROLL-RC=$? > /dev/ttyS0\n")
    log = wait_serial("ENROLL-RC=", 120)
    tail = log.split("RESULT-END")[-1]
    print(tail)
    if mode == "luks-stale" and "PCR7-CHANGED" not in tail:
        sys.exit("PCR 7 could not be changed, so the stale-binding test would prove nothing")
    if "ENROLL-RC=0" not in tail:
        sys.exit("halogen-enroll-tpm failed")
    typed("systemctl poweroff\n")
sys.exit(0)
