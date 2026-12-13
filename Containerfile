ARG FEDORA_BOOTC_IMAGE

FROM ${FEDORA_BOOTC_IMAGE} AS os
ARG HALOGEN_VARIANT
ARG HALOGEN_IMAGE
ARG HALOGEN_INKLING_IMAGE
ARG HALOGEN_FLINT_IMAGE
ARG HALOGEN_VERSION
ARG HALOGEN_SOURCE_COMMIT
ARG HALOGEN_CLOCK_SHA256
ARG HALOGEN_LICENSE_SHA256
ARG HALOGEN_NOTICES_SHA256
ARG HALOGEN_WEIGHTS_REPO
ARG HALOGEN_WEIGHTS_REVISION
ARG HALOGEN_27B_REPO
ARG HALOGEN_27B_REVISION
ARG HALOGEN_27B_SHA256
ARG HALOGEN_35B_REPO
ARG HALOGEN_35B_REVISION
ARG HALOGEN_35B_SHA256

# A headless AMD server: AMD GPU, NPU and CPU firmware, the wired network firmware (Realtek's
# rtl_nic, in linux-firmware) and a few admin tools. No Wi-Fi or Bluetooth: user space has no stack
# for them (no NetworkManager Wi-Fi plugin, wpa_supplicant or bluez), and since level 3 of the
# image-slimming report the kernel has no Wi-Fi or Bluetooth drivers either (scripts/trim-modules.sh),
# so no card asks for firmware at boot: all Wi-Fi/Bluetooth firmware goes, with wireless-regdb and iw. Packages nothing in halOS uses go too (image-slimming report,
# Dec 2026): libicu (nothing links to it), rpm-ostree and dnf's Python bindings (bootc does updates),
# cloud, NFS, crash-dump, RAID-check and desktop extras, and passim (fwupd's cache that announces
# itself on the LAN). console-login-helper-messages stays (SSH host keys on the login screen, failed
# units at login). nvme-cli stays for disk health. fwupd stays for firmware updates,
# with udisks2: fwupd finds the EFI partition only through it (EspLocation only picks among what it
# lists), so without it the Secure Boot revocation list (dbx) can't be updated. It starts on demand.
# auditd (#107): Fedora's default rules file turns syscall auditing, and file watches with it, off,
# so it goes and halOS's rules (files/etc/audit/rules.d) take its place. The audit log rotates at
# 50 MB, 20 files (1 GB, so it fits the 2 GiB a custom install may give /var/log/audit), and a full disk never stops the machine: logging pauses (SUSPEND), after
# a note in the journal.
# fail2ban (#92): shuts out addresses that keep failing SSH logins or API keys, through its own
# nftables table (nft comes with firewalld; named here so it stays); its settings are in files/etc/fail2ban.
# clevis (#44): unlocks the disk from a tang server on the network; its dracut and systemd parts put
# the password agent into the initramfs, which halOS's own module starts only where it's set up.
# nut-client: upsmon and NUT's small client tools (no UPS hardware drivers, no NUT server), off until
# halos ups on: it watches a UPS that a NUT server on the network shares, and powers this
# machine off when the server says so.
# httpx, PyYAML, rich and python-dotenv: the libraries tool-eval-bench needs (halos bench tools).
# No btop, nvtop, htop, amd-smi, rocm-smi, tmux or vim (owner's choice, image-slimming report): the
# console (halos console) shows CPU, memory, GPU, disks and network, reading the GPU from sysfs, and
# Halogen brings its own ROCm. nano stays as the one editor, pciutils and usbutils for lspci/lsusb.
# irqbalance stays (owner, December 2026). Its burst of "Cannot change IRQ N affinity: Permission
# denied" / "now unmanaged" at start on freyja (32 IRQs, one per CPU thread) came from kernel-managed
# interrupts (per-CPU device queues): the kernel makes their smp_affinity read-only (0444,
# irq_can_set_affinity_usr) and Fedora's unit gives irqbalance no DAC override, so the open fails.
# It could never move those; upstream lowered the message to debug (2804ba1, after 1.9.5). halOS's
# drop-in bans the read-only IRQs at start (irqbalance-bans), so it skips them quietly.
RUN dnf -y --setopt=install_weak_deps=False install \
      amd-gpu-firmware firewalld linux-firmware tpm2-tss tpm2-tools clevis clevis-luks clevis-dracut clevis-systemd \
      pciutils usbutils nano bash-completion audit audit-rules fail2ban-server nftables nut-client \
      python3-httpx python3-pyyaml python3-rich python3-dotenv && \
    dnf -y remove \
      nvidia-gpu-firmware intel-gpu-firmware intel-npu-firmware intel-audio-firmware \
      cirrus-audio-firmware brcmfmac-firmware tiwilink-firmware nxpwireless-firmware \
      qcom-wwan-firmware microcode_ctl \
      'qemu-user-static*' toolbox sos python3-boto3 python3-botocore python3-s3transfer \
      'sssd*' adcli libsmbclient 'samba-*' nfs-utils \
      btrfs-progs nilfs-utils f2fs-tools ntfsprogs ntfs-3g exfatprogs udftools \
      fwupd-plugin-modem-manager ModemManager-glib libqmi libmbim \
      atheros-firmware realtek-firmware mt7xxx-firmware iw wireless-regdb \
      libicu icu-tzdata glibc-gconv-extra fwupd-plugin-uefi-capsule-data \
      rpm-ostree python3-libdnf5 chunkah 7zip criu socat net-tools bind-utils lsof sg3_utils \
      kexec-tools kdump-utils makedumpfile stalld WALinuxAgent-udev NetworkManager-cloud-setup \
      passim flatpak-session-helper iptables-services zram-generator \
      'nfs*-utils' nfs-common-utils rpcbind gssproxy quota quota-nls squashfs-tools \
      ntfs-3g-libs ntfs-3g-system-compression unzip whois-nls mkpasswd pinentry \
      libibverbs rdma-core-common vim-minimal vim-data man-db groff-base && \
    dnf clean all && \
    rm -rf /var/log/dnf5.log /var/lib/dnf /var/cache/libdnf5 /run/dnf && \
    rpm -q bash-completion fwupd udisks2 skopeo jq clevis-dracut clevis-systemd amd-ucode-firmware linux-firmware nvme-cli console-login-helper-messages-profile && \
    ls /usr/lib/firmware/rtl_nic > /dev/null && \
    for p in atheros-firmware realtek-firmware mt7xxx-firmware wireless-regdb libicu rpm-ostree passim btop nvtop htop amdsmi rocm-smi tmux vim-minimal; do if rpm -q "$p" > /dev/null 2>&1; then echo "$p is back (image-slimming)" >&2; exit 1; fi; done && \
    systemctl disable udisks2.service && ls /usr/share/dbus-1/system-services/org.freedesktop.UDisks2.service && \
    ls -d /usr/lib/firmware/amdgpu /usr/lib/firmware/amdnpu && \
    for p in nut nut-server; do if rpm -q "$p" > /dev/null 2>&1; then echo "the NUT server ($p) came in with nut-client" >&2; exit 1; fi; done && \
    [ -x /sbin/shutdown ] && \
    rpm -q irqbalance && systemctl enable irqbalance.service && \
    grep -qx 'ExecStart=/usr/sbin/irqbalance $IRQBALANCE_ARGS' /usr/lib/systemd/system/irqbalance.service && \
    grep -qx 'RuntimeDirectory=irqbalance/' /usr/lib/systemd/system/irqbalance.service && \
    [ "$(systemctl is-enabled nut-monitor.service 2> /dev/null)" = disabled ] && \
    if grep -q '^ExecCondition' /usr/lib/systemd/system/nut-monitor.service; then echo "nut-monitor.service now checks nut.conf's MODE, which halOS keeps at none" >&2; exit 1; fi && \
    [ "$(systemctl is-enabled nut.target 2> /dev/null)" = disabled ] && \
    id nut > /dev/null && \
    for c in runuser setpriv prlimit nano auditctl augenrules ausearch aureport clevis jose curl upsmon upsc resolvectl ip; do command -v "$c" > /dev/null || { echo "missing: $c" >&2; exit 1; }; done && \
    rm -f /etc/audit/rules.d/audit.rules && \
    sed -i -E -e 's/^max_log_file *=.*/max_log_file = 50/' -e 's/^num_logs *=.*/num_logs = 20/' \
      -e 's/^max_log_file_action *=.*/max_log_file_action = ROTATE/' \
      -e 's/^space_left *=.*/space_left = 500/' -e 's/^space_left_action *=.*/space_left_action = SYSLOG/' \
      -e 's/^admin_space_left *=.*/admin_space_left = 200/' -e 's/^admin_space_left_action *=.*/admin_space_left_action = SUSPEND/' \
      -e 's/^disk_full_action *=.*/disk_full_action = SUSPEND/' -e 's/^disk_error_action *=.*/disk_error_action = SUSPEND/' \
      /etc/audit/auditd.conf && \
    for kv in 'max_log_file = 50' 'num_logs = 20' 'max_log_file_action = ROTATE' 'space_left = 500' 'space_left_action = SYSLOG' 'admin_space_left = 200' \
      'admin_space_left_action = SUSPEND' 'disk_full_action = SUSPEND' 'disk_error_action = SUSPEND'; do \
      grep -qx "$kv" /etc/audit/auditd.conf || { echo "auditd.conf lacks: $kv" >&2; exit 1; }; done && \
    if grep -qiE '^[a-z_]*_action *= *(HALT|SINGLE)' /etc/audit/auditd.conf; then echo "auditd.conf could stop the machine" >&2; exit 1; fi

# crun held at the version that starts Halogen (versions.env says why), checked by its sha256.
ARG CRUN_PIN_URL
ARG CRUN_PIN_SHA256
RUN set -eu; \
    curl -fsSL --retry 3 -o /tmp/crun.rpm "$CRUN_PIN_URL"; \
    echo "$CRUN_PIN_SHA256  /tmp/crun.rpm" | sha256sum -c -; \
    rpmkeys --import /usr/share/pki/rpm-gpg/RPM-GPG-KEY-fedora-45-x86_64; \
    rpmkeys -K /tmp/crun.rpm | grep -q 'digests signatures OK'; \
    want="$(rpm -qp --qf '%{NAME}-%{VERSION}-%{RELEASE}' /tmp/crun.rpm)"; \
    echo "crun in Fedora's base today: $(rpm -q crun); held at: $want"; \
    case "$(rpm -q --qf '%{VERSION}' crun)" in 1.30*|1.31) ;; *) echo "WARNING: Fedora now ships $(rpm -q crun): check whether it fixes crun#2480, and remove the hold (versions.env)";; esac; \
    if [ "$(rpm -q --qf '%{NAME}-%{VERSION}-%{RELEASE}' crun)" != "$want" ]; then dnf -y --setopt=install_weak_deps=False downgrade /tmp/crun.rpm || dnf -y --setopt=install_weak_deps=False install /tmp/crun.rpm; fi; \
    [ "$(rpm -q --qf '%{NAME}-%{VERSION}-%{RELEASE}' crun)" = "$want" ]; \
    rpmkeys --delete f577861e; \
    if rpmkeys --list | grep -qi f577861e; then echo "Fedora 45's key is still in the rpm keyring" >&2; exit 1; fi; \
    rm -f /tmp/crun.rpm; dnf clean all; rm -rf /var/log/dnf5.log /var/lib/dnf /var/cache/libdnf5 /run/dnf

# kernel-next images only (KERNEL_TRACK=next): Fedora 46's 7.4 test kernel in place of Fedora
# 45's, from the exact packages versions.env names, each checked by sha256 and Fedora 46's
# signature. Fails unless the base has exactly the four kernel packages it replaces, the new one
# is the only kernel left, has its debug options off and carries the GPU and NPU drivers, and its
# Secure Boot signature checks out the way shim checks it (src/authenticode-check.py: the signed
# hash, the signature, a code-signing certificate under the CA in the base's own shim, and an SBAT
# generation no lower than Fedora 45's kernel). Fedora 46's key leaves the rpm keyring afterwards.
# The initramfs step below rebuilds for it.
ARG KERNEL_TRACK=fedora
ARG KERNEL_NEXT_NVR
ARG KERNEL_NEXT_URL
ARG KERNEL_NEXT_SHA256
RUN --mount=type=bind,source=src/authenticode-check.py,target=/tmp/authenticode-check.py \
    set -eu; \
    case "$KERNEL_TRACK" in fedora) echo "kernel: Fedora 45's own, $(rpm -q kernel-core)"; exit 0 ;; next) ;; \
      *) echo "unknown KERNEL_TRACK: $KERNEL_TRACK" >&2; exit 1 ;; esac; \
    have="$(rpm -qa --qf '%{NAME}\n' 'kernel*' | grep -vxE 'kernel-tools(-libs)?' | sort | paste -sd' ')"; \
    [ "$have" = "kernel kernel-core kernel-modules kernel-modules-core" ] \
      || { echo "the base has other kernel packages than the four replaced: $have" >&2; exit 1; }; \
    mkdir /tmp/k; \
    for pair in $KERNEL_NEXT_SHA256; do \
      n="${pair%%:*}"; f="/tmp/k/$n-$KERNEL_NEXT_NVR.x86_64.rpm"; \
      curl -fsSL --retry 3 -o "$f" "$KERNEL_NEXT_URL/$n-$KERNEL_NEXT_NVR.x86_64.rpm" \
        || { echo "Koji no longer serves $n-$KERNEL_NEXT_NVR: move KERNEL_NEXT_* in versions.env to a current build" >&2; exit 1; }; \
      echo "${pair#*:}  $f" | sha256sum -c -; \
    done; \
    [ "$(ls /tmp/k | wc -l)" = 4 ]; \
    rpmkeys --import /usr/share/pki/rpm-gpg/RPM-GPG-KEY-fedora-46-x86_64; \
    for f in /tmp/k/*.rpm; do rpmkeys -K "$f" | grep -q 'digests signatures OK' || { echo "bad signature: $f" >&2; exit 1; }; done; \
    old="$(rpm -q --qf '%{VERSION}-%{RELEASE}.%{ARCH}' kernel-core)"; \
    cp "/usr/lib/modules/$old/vmlinuz" /tmp/k/base-vmlinuz; \
    rpm -U /tmp/k/*.rpm; \
    rpmkeys --delete 91211fce; \
    if rpmkeys --list | grep -qi 91211fce; then echo "Fedora 46's key is still in the rpm keyring" >&2; exit 1; fi; \
    kver="${KERNEL_NEXT_NVR#kernel-}.x86_64"; \
    rm -rf "/usr/lib/modules/$old"; \
    [ "$(ls /usr/lib/modules)" = "$kver" ] || { echo "more than one kernel: $(ls /usr/lib/modules)" >&2; exit 1; }; \
    [ "$(rpm -q --qf '%{VERSION}-%{RELEASE}.%{ARCH}' kernel-core)" = "$kver" ]; \
    m="/usr/lib/modules/$kver"; \
    for want in kernel/drivers/accel/amdxdna/amdxdna.ko.xz kernel/drivers/gpu/drm/amd/amdgpu/amdgpu.ko.xz vmlinuz; do \
      [ -s "$m/$want" ] || { echo "the test kernel lacks $want" >&2; exit 1; }; done; \
    for opt in PROVE_LOCKING LOCKDEP KASAN DEBUG_VM DEBUG_OBJECTS DEBUG_KMEMLEAK DEBUG_PAGEALLOC DEBUG_ATOMIC_SLEEP; do \
      if grep -qx "CONFIG_$opt=y" "$m/config"; then echo "the test kernel is a debug build (CONFIG_$opt)" >&2; exit 1; fi; done; \
    set -- /usr/lib/efi/shim/*/EFI/fedora/shimx64.efi; \
    [ "$#" = 1 ] && [ -f "$1" ] || { echo "expected one Fedora shim in the base, found: $*" >&2; exit 1; }; \
    python3 -I /tmp/authenticode-check.py "$m/vmlinuz" "$1" /tmp/k/base-vmlinuz \
      || { echo "the test kernel's Secure Boot signature doesn't check out against the base's shim" >&2; exit 1; }; \
    echo "kernel: test kernel $kver in place of $old"; \
    rm -rf /tmp/k; dnf clean all; rm -rf /var/log/dnf5.log /var/lib/dnf /var/cache/libdnf5 /run/dnf

# Level 3 of the image-slimming report (Dec 2026). No package manager: bootc does updates, and no
# step below installs anything (dnf5 and the libraries only it uses go; rpm stays for the build
# record and the checks). Then the kernel drivers halOS has no use for (Wi-Fi, Bluetooth, sound, TV
# and cameras, other makers' GPUs, InfiniBand, modems, CAN, NFC, staging), every module that needs
# one of them, and the firmware only those drivers asked for (scripts/trim-modules.sh, which also
# checks the GPU, NPU, network, disk, LUKS and TPM drivers still load). After the kernel step, so a
# test kernel is trimmed too; before the initramfs step, which then carries none of them.
RUN --mount=type=bind,source=scripts/trim-modules.sh,target=/tmp/trim-modules.sh \
    set -eu; \
    rpm -e dnf5 libdnf5 libdnf5-cli libdnf5-plugin-expired-pgp-keys libdnf5-plugin-systemd-inhibit librepo libsolv \
      libmodulemd zchunk-libs sdbus-cpp fmt rpm-ostree-libs python3-rpm rpm-build-libs rpm-sign-libs; \
    rm -rf /etc/dnf /var/lib/dnf /var/cache/libdnf5 /usr/lib/sysimage/libdnf5; \
    for c in dnf dnf5 yum microdnf; do if command -v "$c" > /dev/null; then echo "a package manager is left: $c" >&2; exit 1; fi; done; \
    bash /tmp/trim-modules.sh "$(ls /usr/lib/modules)"
COPY files/ /
COPY variants/${HALOGEN_VARIANT}/ /
COPY LICENSE THIRD-PARTY-NOTICES.md /usr/share/licenses/halos-flash/
# Caddy, tool-eval-bench and the console, built by Containerfile.helpers on this same base:
# "helpers" is the build context scripts/build.sh passes (--build-context helpers=<tree>).
COPY --from=helpers caddy/caddy /usr/libexec/halogen/caddy
COPY --from=helpers caddy/licenses/ /usr/share/licenses/halos-caddy/
COPY --from=helpers tool-eval-bench/tool_eval_bench/ /usr/lib/halos/tool-eval-bench/tool_eval_bench/
COPY --from=helpers tool-eval-bench/licenses/ /usr/share/licenses/tool-eval-bench/
COPY --from=helpers console/halos /usr/bin/halos
COPY --from=helpers console/halos-auth /usr/libexec/halos/halos-auth
COPY --from=helpers console/licenses/ /usr/share/licenses/halos-console/
# The compilers each helper stage used, for the build record (scripts/build-info.sh, #121).
COPY --from=helpers caddy/toolchain.txt /tmp/toolchain-1.txt
COPY --from=helpers tool-eval-bench/toolchain.txt /tmp/toolchain-2.txt
COPY --from=helpers console/toolchain.txt /tmp/toolchain-3.txt

# Upstream's clock script and terms, unmodified and checked by hash.
RUN set -eu; \
    base="https://raw.githubusercontent.com/peonist-ai/halogen-flash-server/${HALOGEN_SOURCE_COMMIT}"; \
    mkdir -p /usr/share/licenses/halogen; \
    curl -fsSL "$base/deploy/host/halogen-fabric-clock" -o /usr/libexec/halogen/halogen-fabric-clock; \
    curl -fsSL "$base/LICENSE.md" -o /usr/share/licenses/halogen/LICENSE.md; \
    curl -fsSL "$base/THIRD-PARTY-NOTICES.md" -o /usr/share/licenses/halogen/THIRD-PARTY-NOTICES.md; \
    { echo "$HALOGEN_CLOCK_SHA256  /usr/libexec/halogen/halogen-fabric-clock"; \
      echo "$HALOGEN_LICENSE_SHA256  /usr/share/licenses/halogen/LICENSE.md"; \
      echo "$HALOGEN_NOTICES_SHA256  /usr/share/licenses/halogen/THIRD-PARTY-NOTICES.md"; } | sha256sum -c -

# The halOS release (0.19.0-alpha.2, or 0.19.0-dev.<commit> for builds of main), for halos.
ARG HALOS_RELEASE
ARG TOOL_EVAL_BENCH_COMMIT
ARG TOOL_EVAL_BENCH_VERSION
ARG SEARXNG_IMAGE
ARG SEARXNG_VERSION
# What this build was made from (#121): the Fedora base as build.sh resolved it (repository@digest,
# used by every stage), the base's own version label and the halOS source commit.
ARG FEDORA_BOOTC_IMAGE
ARG HALOS_BASE_VERSION=unknown
ARG HALOS_SOURCE_COMMIT=unknown
RUN set -eu; \
    HOME=/tmp XDG_DATA_HOME=/tmp XDG_CONFIG_HOME=/tmp /usr/libexec/halogen/caddy validate --config /usr/share/halos/proxy/Caddyfile --adapter caddyfile; \
    for tls in internal custom; do \
      HOME=/tmp XDG_DATA_HOME=/tmp XDG_CONFIG_HOME=/tmp HALOS_TLS=$tls RUNTIME_DIRECTORY=/tmp/halos-tls \
        HALOS_API_SITES="https://localhost:8731, https://127.0.0.1:8731" \
        HALOS_SEARCH_SITES="https://localhost:8730" \
        /usr/libexec/halogen/caddy adapt --config /usr/share/halos/proxy/Caddyfile.https --adapter caddyfile > /dev/null; \
    done; \
    for dns in cloudflare duckdns porkbun namecheap; do for mail in yes no; do \
      HOME=/tmp XDG_DATA_HOME=/tmp XDG_CONFIG_HOME=/tmp CREDENTIALS_DIRECTORY=/tmp/halos-creds HALOS_ACME_DNS=$dns \
        HALOS_ACME_EMAIL_SET=$mail HALOS_ACME_EMAIL=admin@example.com HALOS_ACME_CA=https://acme-staging-v02.api.letsencrypt.org/directory \
        HALOS_ACME_API_SITES="https://halos.example.com:8731" \
        HALOS_ACME_SEARCH_SITES="https://halos.example.com:8730" \
        HALOS_API_SITES="https://localhost:8731, https://127.0.0.1:8731" \
        HALOS_SEARCH_SITES="https://localhost:8730" \
        /usr/libexec/halogen/caddy adapt --config /usr/share/halos/proxy/Caddyfile.letsencrypt --adapter caddyfile > /dev/null; \
    done; done; \
    # The relay to your own SearXNG (halos web-search external): its Caddyfile, with an upstream.
    HOME=/tmp XDG_DATA_HOME=/tmp XDG_CONFIG_HOME=/tmp HALOS_SEARCH_UPSTREAM=https://search.example.com HALOS_SEARCH_PATH=/searx \
      /usr/libexec/halogen/caddy adapt --config /usr/share/halos/search/relay.caddy --adapter caddyfile > /dev/null; \
    grep -q '@SECRET@' /usr/share/halos/search/settings.yml; \
    chmod 0755 /usr/bin/halogen-enroll-tpm /usr/libexec/halogen/*; \
    # The console (built and tested in Containerfile.helpers) runs here too, and wants root.
    /usr/bin/halos --help | grep -q 'sudo halos console'; \
    if setpriv --reuid=65534 --regid=65534 --clear-groups /usr/bin/halos console < /dev/null > /dev/null 2>&1; then echo "halos console ran without root" >&2; exit 1; fi; \
    # Its history service (halos collect) refuses to start outside its unit and as root.
    if STATE_DIRECTORY=/tmp /usr/bin/halos collect < /dev/null > /dev/null 2>&1; then echo "halos collect ran as root" >&2; exit 1; fi; \
    # The display's sign-in check (halos console --kiosk): root's alone, linked to PAM, with its
    # PAM service; it refuses a name without a password before asking PAM.
    chmod 0700 /usr/libexec/halos/halos-auth; \
    ldd /usr/libexec/halos/halos-auth | grep -q 'libpam\.so'; \
    grep -q '^auth .*include .*system-auth' /etc/pam.d/halos-console; \
    grep -qx 'TMOUT=900' /usr/share/halos/recovery.bashrc; \
    if printf 'x\0' | /usr/libexec/halos/halos-auth; then echo "halos-auth took a name without a password" >&2; exit 1; fi; \
    # tool-eval-bench must import with Fedora's libraries and list its scenarios (no server needed);
    # compiled once here, since /usr is read-only on the machine (unchecked-hash: ostree sets every
    # file's time to 0, which would make time-checked caches look stale at every run).
    python3 -I -m compileall -q --invalidation-mode unchecked-hash /usr/lib/halos/tool-eval-bench; \
    (cd /tmp; HOME=/tmp /usr/libexec/halogen/tool-eval-bench --dry-run --short > /tmp/teb.txt); \
    grep -q 'TC-15' /tmp/teb.txt; \
    rm -f /tmp/teb.txt; \
    [ "$(cd /tmp && /usr/libexec/halogen/tool-eval-bench --version)" = "tool-eval-bench ${TOOL_EVAL_BENCH_VERSION}" ] \
      || { echo "tool-eval-bench reports another version than ${TOOL_EVAL_BENCH_VERSION}" >&2; exit 1; }; \
    find /etc/containers/systemd/users/970 -type f -exec sed -i \
      -e "s|@HALOGEN_IMAGE@|${HALOGEN_IMAGE}|g" -e "s|@HALOGEN_VERSION@|${HALOGEN_VERSION}|g" \
      -e "s|@SEARXNG_IMAGE@|${SEARXNG_IMAGE}|g" {} +; \
    if grep -rqE '@(HALOGEN|SEARXNG)_' /etc/containers/systemd/users/970; then exit 1; fi; \
    case "$SEARXNG_IMAGE" in docker.io/searxng/searxng@sha256:*) ;; *) echo "SearXNG must come by digest" >&2; exit 1 ;; esac; \
    # Halogen's container is on its own network with no route out and no DNS (#120): netavark makes it,
    # and Quadlet must still turn the files into exactly that.
    rpm -q netavark; \
    QUADLET_UNIT_DIRS=/etc/containers/systemd/users/970 /usr/libexec/podman/quadlet -dryrun -user > /tmp/quadlet.txt 2>&1 || { cat /tmp/quadlet.txt; exit 1; }; \
    netline="$(grep -E '^ExecStart=/usr/bin/podman network create .* halogen-internal$' /tmp/quadlet.txt)"; \
    case "$netline" in *' --internal '*) ;; *) echo "Halogen's network isn't internal: $netline" >&2; exit 1 ;; esac; \
    case "$netline" in *' --disable-dns '*) ;; *) echo "Halogen's network has DNS: $netline" >&2; exit 1 ;; esac; \
    case "$netline" in *' halogen-internal') ;; *) echo "Halogen's network has another name: $netline" >&2; exit 1 ;; esac; \
    grep -E '^ExecStart=/usr/bin/podman run ' /tmp/quadlet.txt | grep -qE ' --network[= ]halogen-internal( |$)' \
      || { echo "Halogen's container isn't on halogen-internal" >&2; exit 1; }; \
    grep -E '^ExecStart=/usr/bin/podman run ' /tmp/quadlet.txt | grep -qF -- ' --sysctl net.ipv6.conf.eth0.disable_ipv6=1' \
      || { echo "Halogen's container keeps IPv6 on its network link" >&2; exit 1; }; \
    # Web search (halos web-search): its link to Halogen is internal, without DNS, at the
    # addresses render-config names; only the search container is on the network with a way out,
    # and Halogen isn't on either until the drop-in halos writes (Podman 5's Quadlet reads it).
    netline="$(grep -E '^ExecStart=/usr/bin/podman network create .* halos-search$' /tmp/quadlet.txt)"; \
    for want in ' --internal ' ' --disable-dns ' ' --subnet[= ]10\.89\.250\.0/29 '; do \
      printf '%s \n' "$netline" | grep -qE -- "$want" \
        || { echo "web search's network isn't internal on 10.89.250.0/29 without DNS: $netline" >&2; exit 1; }; \
    done; \
    grep -E '^ExecStart=/usr/bin/podman network create .* halos-search-out$' /tmp/quadlet.txt | grep -qE -- ' --opt[= ]isolate=strict ' \
      || { echo "web search's way out isn't isolate=strict" >&2; grep 'network create' /tmp/quadlet.txt >&2; exit 1; }; \
    for c in halos-search halos-search-relay; do \
      sed -n "/^---$c.service---/,/^---/p" /tmp/quadlet.txt | grep -E '^ExecStart=/usr/bin/podman run ' > /tmp/q-run.txt; \
      for want in ' --network[= ]halos-search:ip=10\.89\.250\.2( |$)' ' --network[= ]halos-search-out( |$)' \
          ' --publish[= ]127\.0\.0\.1:18730:8080( |$)' ' --cap-drop[= ]all( |$)' ' --read-only( |$)' \
          ' --userns[= ]auto:size=[0-9]+( |$)' ' --sysctl[= ]net\.ipv6\.conf\.default\.disable_ipv6=1( |$)'; do \
        grep -qE -- "$want" /tmp/q-run.txt || { echo "$c isn't set up as halOS expects ($want):" >&2; cat /tmp/q-run.txt >&2; exit 1; }; \
      done; \
    done; \
    sed -n '/^---halogen.service---/,/^---/p' /tmp/quadlet.txt | grep -E '^ExecStart=/usr/bin/podman run ' > /tmp/q-run.txt; \
    if grep -qF 'halos-search' /tmp/q-run.txt; then echo "Halogen joins web search's network without the drop-in" >&2; exit 1; fi; \
    # With the drop-in halos writes (the same lines as write_dropin), Halogen joins at its address
    # with IPv6 off on that link too; the drop-in is removed again, as web search starts off.
    dd=/etc/containers/systemd/users/970/halogen.container.d; install -d -m 0755 "$dd"; \
    printf '%s\n' '[Unit]' 'Wants=halos-search.service' 'After=halos-search.service' '[Container]' \
      'Network=halos-search.network:ip=10.89.250.3' 'Sysctl=net.ipv6.conf.eth1.disable_ipv6=1' > "$dd/30-web-search.conf"; \
    QUADLET_UNIT_DIRS=/etc/containers/systemd/users/970 /usr/libexec/podman/quadlet -dryrun -user > /tmp/quadlet.txt 2>&1 || { cat /tmp/quadlet.txt; exit 1; }; \
    rm -f "$dd/30-web-search.conf"; \
    sed -n '/^---halogen.service---/,/^---/p' /tmp/quadlet.txt | grep -E '^ExecStart=/usr/bin/podman run ' > /tmp/q-run.txt; \
    for want in ' --network[= ]halogen-internal( |$)' ' --network[= ]halos-search:ip=10\.89\.250\.3( |$)' \
        ' --sysctl[= ]net\.ipv6\.conf\.eth0\.disable_ipv6=1( |$)' ' --sysctl[= ]net\.ipv6\.conf\.eth1\.disable_ipv6=1( |$)'; do \
      grep -qE -- "$want" /tmp/q-run.txt || { echo "with web search's drop-in, Halogen's container isn't as expected ($want):" >&2; cat /tmp/q-run.txt >&2; exit 1; }; \
    done; \
    # A preview (halos preview): root's drop-in names the preview image, and Quadlet must run that
    # one instead of the regular image, with everything else as before.
    for img in "$HALOGEN_INKLING_IMAGE" "$HALOGEN_FLINT_IMAGE"; do \
      case "$img" in ghcr.io/peonist-ai/halogen-flash-server@sha256:*) ;; *) echo "a preview image must come by digest: $img" >&2; exit 1 ;; esac; \
    done; \
    for img in "$HALOGEN_INKLING_IMAGE" "$HALOGEN_FLINT_IMAGE"; do \
    printf '%s\n' '[Container]' "Image=${img}" > "$dd/40-preview.conf"; \
    QUADLET_UNIT_DIRS=/etc/containers/systemd/users/970 /usr/libexec/podman/quadlet -dryrun -user > /tmp/quadlet.txt 2>&1 || { cat /tmp/quadlet.txt; exit 1; }; \
    rm -f "$dd/40-preview.conf"; \
    sed -n '/^---halogen.service---/,/^---/p' /tmp/quadlet.txt | grep -E '^ExecStart=/usr/bin/podman run ' > /tmp/q-run.txt; \
    grep -qF -- " ${img}" /tmp/q-run.txt || { echo "the preview drop-in doesn't change Halogen's image:" >&2; cat /tmp/q-run.txt >&2; exit 1; }; \
    if grep -qF -- " ${HALOGEN_IMAGE}" /tmp/q-run.txt; then echo "with the preview drop-in, Halogen's container still names the regular image" >&2; exit 1; fi; \
    for want in ' --network[= ]halogen-internal( |$)' ' --read-only( |$)' ' --cap-drop[= ]all( |$)' ' -v /srv/models:/models:ro( |$)' \
      ' --security-opt[= ]no-new-privileges( |$)' '127\.0\.0\.1:18731:8731( |$)' ' --sysctl[= ]net\.ipv6\.conf\.eth0\.disable_ipv6=1( |$)'; do \
      grep -qE -- "$want" /tmp/q-run.txt || { echo "with the preview drop-in, Halogen's container isn't as expected ($want):" >&2; cat /tmp/q-run.txt >&2; exit 1; }; \
    done; \
    done; \
    rm -f /tmp/quadlet.txt /tmp/q-run.txt; \
    { echo "HALOGEN_IMAGE=${HALOGEN_IMAGE}"; \
      echo "HALOGEN_INKLING_IMAGE=${HALOGEN_INKLING_IMAGE}"; \
      echo "HALOGEN_FLINT_IMAGE=${HALOGEN_FLINT_IMAGE}"; \
      echo "HALOGEN_VERSION=${HALOGEN_VERSION}"; \
      echo "HALOGEN_VARIANT=${HALOGEN_VARIANT}"; \
      echo "HALOS_RELEASE=${HALOS_RELEASE}"; \
      echo "HALOGEN_WEIGHTS_REPO=${HALOGEN_WEIGHTS_REPO}"; \
      echo "HALOGEN_WEIGHTS_REVISION=${HALOGEN_WEIGHTS_REVISION}"; \
      echo "HALOGEN_27B_REPO=${HALOGEN_27B_REPO}"; \
      echo "HALOGEN_27B_REVISION=${HALOGEN_27B_REVISION}"; \
      echo "HALOGEN_27B_SHA256=\"${HALOGEN_27B_SHA256}\""; \
      echo "HALOGEN_35B_REPO=${HALOGEN_35B_REPO}"; \
      echo "HALOGEN_35B_REVISION=${HALOGEN_35B_REVISION}"; \
      echo "HALOGEN_35B_SHA256=\"${HALOGEN_35B_SHA256}\""; \
      echo "TOOL_EVAL_BENCH_COMMIT=${TOOL_EVAL_BENCH_COMMIT}"; \
      echo "TOOL_EVAL_BENCH_VERSION=${TOOL_EVAL_BENCH_VERSION}"; \
      echo "SEARXNG_IMAGE=${SEARXNG_IMAGE}"; \
      echo "SEARXNG_VERSION=${SEARXNG_VERSION}"; \
      echo "HALOS_KERNEL=${KERNEL_TRACK}"; \
      echo "HALOS_KERNEL_BUILT=$(rpm -q --qf '%{BUILDTIME}' kernel-core)"; \
      echo "HALOS_BASE_IMAGE=${FEDORA_BOOTC_IMAGE}"; \
      echo "HALOS_BASE_VERSION=${HALOS_BASE_VERSION}"; \
      echo "HALOS_SOURCE_COMMIT=${HALOS_SOURCE_COMMIT}"; } > /usr/share/halogen/release.env; \
    case "$FEDORA_BOOTC_IMAGE" in *@sha256:*) ;; *) echo "the base must come by digest (scripts/build.sh resolves it)" >&2; exit 1 ;; esac; \
    printf '%s\n' "$HALOGEN_27B_REVISION" | grep -qxE '[0-9a-f]{40}' && [ -n "$HALOGEN_27B_REPO" ] && [ -n "$HALOGEN_27B_SHA256" ] \
      || { echo "versions.env must pin the 27B download to a commit with its hashes (scripts/pin-model.sh 27B)" >&2; exit 1; }; \
    printf '%s\n' "$HALOGEN_35B_REVISION" | grep -qxE '[0-9a-f]{40}' && [ -n "$HALOGEN_35B_REPO" ] && [ -n "$HALOGEN_35B_SHA256" ] \
      || { echo "versions.env must pin the 35B-A3B download to a commit with its hashes (scripts/pin-model.sh 35B)" >&2; exit 1; }; \
    cat /tmp/toolchain-1.txt /tmp/toolchain-2.txt /tmp/toolchain-3.txt > /usr/share/halogen/toolchains.txt; \
    rm -f /tmp/toolchain-*.txt; \
    rpm -qa --qf '%{NAME}-%{EPOCHNUM}:%{VERSION}-%{RELEASE}.%{ARCH}\n' | sort > /usr/share/halogen/packages.txt; \
    grep -q '^kernel-core-' /usr/share/halogen/packages.txt; \
    echo 'halogen:524288:65536' >> /etc/subuid; \
    echo 'halogen:524288:65536' >> /etc/subgid; \
    firewall-offline-cmd --add-service=halogen; \
    # Web search's page (8730): open; Caddy answers it only from private networks,
    # and says "off" until sudo halos web-search bundled.
    firewall-offline-cmd --add-service=halos-search; \
    # Remote access for laptops (8733, phase 4): open; halosd closes every
    # connection until the first laptop is invited, then answers only private networks and
    # enrolled certificates.
    firewall-offline-cmd --add-service=halos-api; \
    # Only ports firewalld itself opens are reachable: by default it also lets through any port a
    # rootful container publishes (traffic DNAT'd by others), which something with CAP_NET_ADMIN
    # could use to open one with a NAT rule of its own. halOS publishes none that way (Halogen is
    # rootless, on 127.0.0.1); the security audit of #132.
    grep -qx 'StrictForwardPorts=no' /etc/firewalld/firewalld.conf; \
    sed -i 's/^StrictForwardPorts=no$/StrictForwardPorts=yes/' /etc/firewalld/firewalld.conf; \
    grep -qx 'StrictForwardPorts=yes' /etc/firewalld/firewalld.conf; \
    systemctl enable firewalld.service halogen-prepare.service halos-status.timer halos-platform-profile.service; \
    systemctl enable halos-engine.service; \
    systemctl enable halos-history.service halosd.socket halosd-remote.socket halos-kiosk.service; \
    # tty1 is the console's (halos-kiosk.service); the other ttys keep their login prompts
    # unless lockdown is on. A recovery boot gives tty1 to halos-recovery.service (a root shell).
    # Fedora's kmscon draws the ttys' login prompts: its preset enables kmsconvt@tty1 (wanted by
    # getty.target, which conflicts only with getty@tty1) and aliases it as autovt@, so it took
    # tty1 from the recovery shell (VM test). Masked like getty@tty1; lockdown covers it too.
    test -f /usr/lib/systemd/system/kmsconvt@.service; \
    systemctl mask getty@tty1.service autovt@tty1.service kmsconvt@tty1.service; \
    systemctl enable halos-recovery.service; \
    # Lockdown: systemd-ssh-generator's sockets start the packaged sshd@.service (which carries
    # halOS's lockdown condition) only while there is one; else it writes its own template.
    test -f /usr/lib/systemd/system/sshd@.service; \
    # The recovery boot (phase 5) relies on bootupd's static GRUB config reading user.cfg (the
    # boot menu password) and custom.cfg (halOS's entry), and on Fedora's blscfg putting GRUB
    # variables in an entry's options ($halos_recovery, kargs.d/20-halos-recovery.toml).
    grep -q 'user.cfg' /usr/lib/bootupd/grub2-static/configs.d/01_users.cfg; \
    grep -q 'password_pbkdf2 root' /usr/lib/bootupd/grub2-static/configs.d/01_users.cfg; \
    grep -q 'custom.cfg' /usr/lib/bootupd/grub2-static/configs.d/41_custom.cfg; \
    grep -qx 'blscfg' /usr/lib/bootupd/grub2-static/configs.d/10_blscfg.cfg; \
    grep -q 'load_env' /usr/lib/bootupd/grub2-static/grub-static-pre.cfg; \
    head -1 /usr/share/halos/grub/custom.cfg | grep -qx '# halOS recovery boot.*'; \
    test -x /usr/bin/unshare; \
    systemctl enable halos-proxy.service; \
    systemctl enable halos-https-refresh.timer; \
    systemctl enable auditd.service audit-rules.service; \
    systemctl enable fail2ban.service; \
    fail2ban-client -t; \
    fail2ban-client -d > /tmp/f2b.conf; \
    grep -q "'add', 'sshd', 'systemd'" /tmp/f2b.conf; grep -q "'add', 'halos-api', 'systemd'" /tmp/f2b.conf; \
    grep -q "'halos-api', 'addaction', 'nftables'" /tmp/f2b.conf; grep -q "'sshd', 'addaction', 'nftables'" /tmp/f2b.conf; \
    grep -q "'blocktype', 'reject with tcp reset'" /tmp/f2b.conf; command -v nft > /dev/null; \
    grep -q "'halos-api', 'addjournalmatch', '_SYSTEMD_UNIT=halos-proxy.service'" /tmp/f2b.conf; \
    grep -q "'halos-api', 'usedns', 'no'" /tmp/f2b.conf; grep -q "'set', 'loglevel', 'NOTICE'" /tmp/f2b.conf; \
    grep -q "'set', 'logtarget', 'SYSTEMD-JOURNAL'" /tmp/f2b.conf; rm -f /tmp/f2b.conf; \
    printf '%s\n' 'host caddy[1]: {"level":"info","ts":1.5,"logger":"http.log.access.log0","msg":"handled request","request":{"remote_ip":"203.0.113.7","remote_port":"1","uri":"/v1/models"},"status":401,"resp_headers":{}}' \
      'host caddy[1]: {"level":"info","ts":1.5,"logger":"http.log.access.log0","msg":"handled request","request":{"remote_ip":"203.0.113.8","remote_port":"1","uri":"/x\"remote_ip\":\"198.51.100.1\",\"status\":401,"},"status":404,"resp_headers":{}}' \
      '{"level":"info","ts":1.5,"logger":"http.log.access.log0","msg":"handled request","request":{"remote_ip":"203.0.113.9","remote_port":"1","uri":"/v1/models"},"status":401,"resp_headers":{}}' \
      'host caddy[1]: {"level":"info","ts":1.5,"logger":"http.log.access.log0","msg":"handled request","request":{"remote_ip":"203.0.113.6","remote_port":"1","uri":"/v1/models"},"duration":0.1,"size":9,"status":401}' > /tmp/f2b.log; \
    fail2ban-regex /tmp/f2b.log /etc/fail2ban/filter.d/halos-api.conf > /tmp/f2b.out; grep -q '^Lines: 4 lines, 0 ignored, 2 matched, 2 missed' /tmp/f2b.out; rm -f /tmp/f2b.log /tmp/f2b.out; \
    augenrules; \
    grep -q -- '-w /etc/halos -p wa -k halos-config' /etc/audit/audit.rules; \
    grep -q -- '-w /etc/NetworkManager -p wa -k host-settings' /etc/audit/audit.rules; \
    # No LLMNR: the endpoint helper trusts DNS answers only, and no device on the link may answer
    # for a server's name (resolved.conf.d/60-halos.conf).
    [ "$(systemd-analyze cat-config systemd/resolved.conf | grep '^LLMNR=' | tail -n 1)" = 'LLMNR=no' ]; \
    [ "$(systemd-analyze cat-config systemd/resolved.conf | grep '^MulticastDNS=' | tail -n 1)" = 'MulticastDNS=no' ]; \
    grep -qx -- '-a task,never -F uid=970 -F auid=970' /etc/audit/audit.rules; \
    [ "$(grep -c -- '^-a task,never' /etc/audit/audit.rules)" = 1 ]; \
    [ "$(grep -v -e '^#' -e '^$' /etc/audit/audit.rules | tail -n 1)" = '-e 2' ]; \
    if grep -qx -- '-a task,never' /etc/audit/audit.rules; then echo "Fedora's audit rule that turns auditing off is back" >&2; exit 1; fi; \
    if [ "$HALOGEN_VARIANT" = npu ]; then \
      systemctl enable halogen-fabric-clock.service; \
    else \
      rm -rf /usr/lib/systemd/system/halogen-fabric-clock.service /usr/libexec/halogen/halogen-fabric-clock; \
    fi; \
    systemctl mask bootc-fetch-apply-updates.timer; \
    systemctl disable systemd-homed.service systemd-homed-activate.service; \
    # No RAID to watch, and systemd-oomd has no unit or slice with a ManagedOOM policy to act on
    # (image-slimming report): three services that would only run idle.
    systemctl disable mdmonitor.service raid-check.timer systemd-oomd.service systemd-oomd.socket

# Rebuild the initramfs with LUKS, TPM2 and LVM support, SSH and tang unlock, and fail the build
# without them.
RUN set -eu; \
    mkdir -p "$(realpath /root)"; \
    kver="$(ls /usr/lib/modules)"; \
    img="/usr/lib/modules/${kver}/initramfs.img"; \
    env DRACUT_NO_XATTR=1 dracut --no-hostonly -f "$img" "$kver"; \
    contents="$(lsinitrd "$img")"; \
    echo "$contents" | grep -E 'cryptsetup|bin/lvm|tpm2' | awk '{print $NF}' | sort -u; \
    for want in '/systemd-cryptsetup$' '/systemd-cryptsetup-generator$' 'libcryptsetup' 'bin/lvm$' \
                '/halos-ssh-unlock$' 'bin/sshd$' '/sshd-session$' '/sshd-auth$' '/nm-initrd-generator$' 'fs/fat/vfat' \
                '/halos-initrd-net$' '/halos-tang-unlock$' '/halos-tang-unlock.service$' '/clevis-luks-askpass$' \
                '/clevis-luks-askpass.path$' '/clevis-decrypt-tang$' '/clevis-decrypt-sss$' '/clevis-decrypt-tpm2$' \
                '/clevis-luks-list$' 'bin/jose$' 'bin/curl$' 'libtss2-tcti-device'; do \
      echo "$contents" | awk '{print $NF}' | grep -qE "$want" || { echo "initramfs is missing $want" >&2; exit 1; }; \
    done; \
    echo "$contents" | awk '{print $NF}' | grep -qE '/(tpm2_unseal|clevis-pin-tpm2)$' \
      || { echo "the initramfs has no TPM tool for clevis's tpm2 pin (TPM and tang)" >&2; exit 1; }; \
    if echo "$contents" | grep -q 'cryptsetup.target.wants/clevis-luks-askpass.path'; then \
      echo "clevis's password agent starts on every machine; halos-tang-unlock should start it" >&2; exit 1; fi; \
    case "$contents" in *'nm-wait-online-initrd.service -> /dev/null'*) ;; \
      *) echo "the initramfs could wait for the network at boot (halos-ssh-unlock)" >&2; exit 1 ;; esac; \
    lsinitrd -f etc/shadow "$img" | grep -q '^root:' \
      || { echo "the initramfs has no shadow line for root, so its sshd would refuse root" >&2; exit 1; }

# The base image's own OSTree copy of its files, which still holds everything removed above.
# A flattened image does not use it; Fedora's rechunker drops it the same way.
# Then man pages, package documentation and translations: nobody reads them on a server with no
# shell, and halOS and its console speak English (about 180 MB, image-slimming report). Licences stay
# in /usr/share/licenses; English and locale.alias stay in /usr/share/locale.
RUN rm -rf /sysroot/ostree && \
    rm -rf /usr/share/doc/* /usr/share/man/* /usr/share/info/* && \
    find /usr/share/locale -mindepth 1 -maxdepth 1 -type d ! -name 'en' ! -name 'en_*' ! -name 'en@*' -exec rm -rf {} + && \
    [ -s /usr/share/licenses/halos-flash/LICENSE ] && [ -s /usr/share/licenses/halogen/LICENSE.md ] && \
    bootc container lint

# One layer, so the files removed above are not shipped in the base image's layers
# underneath. This keeps the installer ISO small. Labels and start-up as in the base image.
FROM scratch
COPY --from=os / /
LABEL containers.bootc=1 ostree.bootable=true
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
RUN bootc container lint
