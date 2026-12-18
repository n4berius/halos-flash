#!/bin/bash
set -euo pipefail
scripts=(scripts/*.sh tests/*.sh files/usr/bin/* installer/guided/plan-install)
# halOS's helpers are shell scripts, but for the tool-eval-bench launcher and loom-plan (a Loom
# package's pull plan), which are Python, compiled instead of read as shell.
for f in files/usr/libexec/halogen/*; do
  if [ "$f" = files/usr/libexec/halogen/tool-eval-bench ] || [ "$f" = files/usr/libexec/halogen/loom-plan ]; then
    [ "$(head -n 1 "$f")" = '#!/usr/bin/python3 -I' ] || { echo "$f must start #!/usr/bin/python3 -I" >&2; exit 1; }
    python3 -I -c 'import ast, sys; ast.parse(open(sys.argv[1]).read(), sys.argv[1])' "$f"
    [ -x "$f" ] || { echo "$f is not executable" >&2; exit 1; }
  else scripts+=("$f"); fi
done
# bench runs this one inside Halogen's image with python3 -I -c, so it is read, not executed.
python3 -I -c 'import ast, sys; ast.parse(open(sys.argv[1]).read(), sys.argv[1])' files/usr/share/halogen/bench-cold.py
for f in "${scripts[@]}"; do
  bash -n "$f"
  [ -x "$f" ] || { echo "$f is not executable" >&2; exit 1; }
done
# The initramfs's own scripts (dracut modules) too; they are run, not sourced, but module-setup.sh.
scripts+=(files/usr/lib/dracut/modules.d/*/*.sh)
if command -v shellcheck >/dev/null; then shellcheck -x "${scripts[@]}"; else echo "shellcheck not installed, skipped"; fi
# Tab completion files are sourced, not run, so they have no #! line and aren't executable.
completions=(files/usr/share/bash-completion/completions/*)
for f in "${completions[@]}"; do bash -n "$f"; done
if command -v shellcheck >/dev/null; then shellcheck -s bash "${completions[@]}"; fi
# The VM test's long checks are written out by vm-login.py and run with bash in the VM: a quoting
# slip should fail here, not 30 minutes into the ISO install test.
probe="$(mktemp -d)"
python3 tests/vm-login.py --scripts "$probe"
for f in report selftest https sshu; do bash -n "$probe/$f.sh"; done
rm -r "$probe"

python3 - <<'P'
import configparser, glob, json, os, re, subprocess, tomllib, xml.dom.minidom, yaml

kargs = tomllib.load(open("variants/npu/usr/lib/bootc/kargs.d/10-halogen.toml", "rb"))["kargs"]
no_npu = tomllib.load(open("variants/no-npu/usr/lib/bootc/kargs.d/10-halogen.toml", "rb"))["kargs"]
assert "amd_iommu=off" in no_npu and [k for k in kargs if "=" in k and "iommu" not in k] == [k for k in no_npu if "iommu" not in k]
assert "iommu=pt" in kargs and not any(k.startswith("amd_iommu") for k in kargs)
gtt = next(int(k.split("=")[1]) for k in kargs if k.startswith("amdgpu.gttsize="))
pages = next(int(k.split("=")[1]) for k in kargs if k.startswith("ttm.pages_limit="))
assert gtt * 1024 == pages * 4, "GTT and TTM limits disagree"

class Multi(dict):
    def __setitem__(self, k, v):
        if isinstance(v, list) and k in self: self[k].extend(v)
        else: super().__setitem__(k, v)
units = glob.glob("variants/npu/usr/lib/systemd/system/*.d/*.conf") + glob.glob("variants/npu/etc/containers/systemd/users/970/*.d/*") + glob.glob("files/usr/lib/systemd/system/*.service") + glob.glob("files/usr/lib/systemd/user/*.service") \
      + glob.glob("files/usr/lib/systemd/system/*.d/*.conf") + glob.glob("files/etc/containers/systemd/users/970/*.container") + glob.glob("files/etc/containers/systemd/users/970/*.network") + glob.glob("files/etc/containers/systemd/users/970/*.d/*.conf")
for path in units:
    c = configparser.RawConfigParser(dict_type=Multi, strict=False, interpolation=None)
    c.optionxform = str
    c.read(path)
    assert c.sections(), path

q = open("files/etc/containers/systemd/users/970/halogen.container").read()
n = open("variants/npu/etc/containers/systemd/users/970/halogen.container.d/10-npu.conf").read()
assert "accel" not in q
locked = {l.split("=")[0] for l in open("files/usr/share/halogen/locked.env") if l.startswith("HALOGEN_")}
for edition in ("npu", "no-npu"):
    allowed = set(open(f"variants/{edition}/usr/share/halogen/options.allowed").read().split())
    assert allowed and not allowed & locked, allowed & locked
    assert "HALOGEN_DOWNLOAD" not in allowed
    # The key settings left locked.env (render-config sets them, api-key on|off): still never allowed.
    assert not allowed & {"HALOGEN_API_KEY", "HALOGEN_API_KEY_FILE"}, edition
    assert (edition == "npu") == ("HALOGEN_NPU_MODELS" in allowed)
assert "HALOGEN_DOWNLOAD" not in q.replace("# No download settings here", "")
assert "@sha256" not in q and "Image=@HALOGEN_IMAGE@" in q
# Halogen carries XRT from 0.19.1. A partial host XRT is refused, so mount none at all.
for unit in (q, n):
    assert not re.search(r"^Volume=.*(xilinx|libxrt)", unit, re.M | re.I), "no XRT mounts: Halogen's image has its own"
xml.dom.minidom.parse("files/usr/lib/firewalld/services/halogen.xml")
pins = dict(l.strip().split("=", 1) for l in open("versions.env") if "=" in l and not l.startswith("#"))
assert re.fullmatch(r"[0-9a-f]{40}", pins["HALOGEN_WEIGHTS_REVISION"]), "HALOGEN_WEIGHTS_REVISION must be a commit, not a branch"
# The hashes fetch-models checks the official files against belong to that same revision.
sums = open("files/usr/share/halogen/weights.sha256").read()
assert f"from {pins['HALOGEN_WEIGHTS_REPO']}\n" in sums, "weights.sha256 is for another weights repository: run scripts/weights-sums.sh"
assert f"\n# revision {pins['HALOGEN_WEIGHTS_REVISION']}\n" in sums, "weights.sha256 is for another weights revision: run scripts/weights-sums.sh"
for f in ("qwen38-flash-next-v2.hgn", "qwen38-flash-next-ngram.hgn", "qwen38-flash-next-drafter-r2-ht4.hgn", "qwen38-flash-next-drafter-r2.hgn", "qwen38-flash-next-vision.hgn", "tokenizer/tokenizer.json"):
    assert re.search(r"^[0-9a-f]{64}  " + re.escape(f) + "$", sums, re.M), f"weights.sha256 has no hash for {f}"
# flash pull 27b and 35b-a3b are pinned to one commit with every file's sha256
# (scripts/pin-model.sh), and the image carries the pins.
for m in ("27B", "35B"):
    assert re.fullmatch(r"[0-9a-f]{40}", pins[f"HALOGEN_{m}_REVISION"]), f"HALOGEN_{m}_REVISION must be a commit: run scripts/pin-model.sh {m}"
    msums = dict(e.split(":", 1) for e in pins[f"HALOGEN_{m}_SHA256"].strip('"').split())
    assert all(re.fullmatch(r"[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)?", f) and re.fullmatch(r"[0-9a-f]{64}", h) for f, h in msums.items()), f"HALOGEN_{m}_SHA256 holds an odd entry"
    assert "tokenizer/tokenizer.json" in msums and any(f.endswith(".hgn") and not re.search("vision|ngram|drafter", f) for f in msums), f"HALOGEN_{m}_SHA256 lacks the checkpoint or the tokenizer"
    assert f'--build-arg "HALOGEN_{m}_SHA256=$HALOGEN_{m}_SHA256"' in open("scripts/build.sh").read(), f"build.sh doesn't pass the {m} pin"
    assert f'echo "HALOGEN_{m}_SHA256=\\"${{HALOGEN_{m}_SHA256}}\\""' in open("Containerfile").read(), f"release.env doesn't carry the {m} pin"
    assert f"pin_row {m} " in open("scripts/halogen-update.sh").read(), f"the Halogen update doesn't move the {m} pin"
# Older Halogen images have no XRT of their own and need the host's.
assert tuple(map(int, re.match(r"(\d+)\.(\d+)\.(\d+)", pins["HALOGEN_VERSION"]).groups())) >= (0, 19, 1), "Halogen before 0.19.1 needs the host's XRT"
assert "DEBIAN_IMAGE" not in pins and "XRT_MIN_VERSION" not in pins
# bf16-to-hgn (the old flash convert) is gone, owner's choice: GGUF pulls convert with Halogen's own tool.
assert "BF16_TO_HGN_COMMIT" not in pins, "versions.env still pins bf16-to-hgn"
cf = open("Containerfile").read()
# The helper programs are built in Containerfile.helpers, once per CI run, and reach the OS image
# through the "helpers" build context on the same base by digest (#122).
hf = open("Containerfile.helpers").read()
bs = open("scripts/build.sh").read()
assert '--build-context "helpers=$HALOS_HELPERS/tree"' in bs and 'scripts/build-helpers.sh --check "$HALOS_HELPERS"' in bs \
  and '--build-arg "FEDORA_BOOTC_IMAGE=$BASE_IMAGE"' in bs, "build.sh doesn't build on the helpers' base, or doesn't check them"
for stage in ("caddy", "console"):
    assert f"FROM ${{FEDORA_BOOTC_IMAGE}} AS {stage}\n" in hf, f"Containerfile.helpers has no {stage} stage"
    assert f" AS {stage}\n" not in cf and f"--from={stage} " not in cf, f"the Containerfile builds {stage} itself again"
assert "bf16-to-hgn" not in hf and "bf16-to-hgn" not in cf, "bf16-to-hgn is still built or copied"
# halogen-dashboard and its web page are gone (December 2026, linux-next): halOS's own collector
# (halos collect-engine) is Halogen's only /metrics reader now (one reader: its rates reset per read).
assert "HALOGEN_DASHBOARD_COMMIT" not in pins and "Quat3rnion/halogen-dashboard" not in hf and "AS dashboard" not in hf and "dashboard" not in cf.lower().replace("halos-dashboard.xml", ""), \
  "halogen-dashboard is still pinned, built or shipped"
assert not os.path.exists("files/usr/lib/systemd/system/halos-dashboard.service"), "the dashboard's unit is still shipped"
eng = open("files/usr/lib/systemd/system/halos-engine.service").read()
for line in ("DynamicUser=yes", "IPAddressDeny=any", "IPAddressAllow=localhost", "SocketBindDeny=any", "LimitCORE=0",
             "ExecStart=/usr/bin/halos collect-engine", "ExecStartPre=+/usr/libexec/halogen/engine-key"):
    assert line + "\n" in eng, f"halos-engine.service lacks {line}"
assert "systemctl enable halos-engine.service" in cf, "the engine collector isn't enabled"
# The firewalld service file stays, so a zone changed by hand that still names it keeps loading.
assert os.path.exists("files/usr/lib/firewalld/services/halos-dashboard.xml"), "a zone naming halos-dashboard would fail to load"
# It opens nothing: on an upgraded machine whose zone was changed by hand it still names this
# service, and anything that bound 8732 would otherwise be open to the whole network.
assert "<port" not in open("files/usr/lib/firewalld/services/halos-dashboard.xml").read(), "the retired dashboard service still opens a port"
notices = open("THIRD-PARTY-NOTICES.md").read()
# halOS's own sources hold no compiled program (a local go build once left one beside the console).
import subprocess
for f in subprocess.run(["git", "ls-files", "-z", "src"], capture_output=True, check=True).stdout.decode().split("\0"):
    if f and os.path.isfile(f):
        with open(f, "rb") as fh:
            assert fh.read(4) != b"\x7fELF", f"{f} is a compiled program: only sources belong in src/"
# Caddy (halos-proxy) is built from src/caddy's pinned modules, with its four DNS providers, and its
# licences ship.
gomod = open("src/caddy/go.mod").read()
gosrc = open("src/caddy/main.go").read() + "".join(open(f).read() for f in glob.glob("src/caddy/dnsproviders/*.go"))
for m in ("github.com/caddyserver/caddy/v2", "github.com/caddy-dns/cloudflare", "github.com/caddy-dns/porkbun",
          "github.com/libdns/duckdns", "github.com/libdns/namecheap"):
    assert re.search(r"^\t" + re.escape(m) + r" v\d+\.\d+\.\d+$", gomod, re.M), f"{m} isn't pinned in src/caddy/go.mod"
    assert f'"{m}' in gosrc, f"src/caddy doesn't link {m}"
    assert m + " " in open("src/caddy/go.sum").read(), f"src/caddy/go.sum has no hash for {m}"
# caddy-dns/duckdns and caddy-dns/namecheap carry no licence, so halOS uses its own modules instead.
assert "caddy-dns/duckdns" not in gomod and "caddy-dns/namecheap" not in gomod, "an unlicensed caddy-dns plugin is back"
for mod in ("duckdns", "namecheap"):
    assert f'ID:  "dns.providers.{mod}"' in gosrc, f"halOS's {mod} module is missing"
assert "export GOPROXY=off GOCACHE=/go-build" in hf and "go test -c -o" in hf and "COPY src/caddy/go.mod src/caddy/go.sum /src/caddy/" in hf, "the caddy stage must build offline from the checked modules and always run its tests (#122)"
assert "GOFLAGS=-mod=readonly" in hf and "COPY --from=helpers caddy/caddy /usr/libexec/halogen/caddy" in cf \
  and "COPY --from=helpers caddy/licenses/ /usr/share/licenses/halos-caddy/" in cf and "-iname 'notice*'" in hf \
  and 'cp "$goli" "$lic/go-LICENSE"' in hf, "Caddy isn't built from src/caddy or its licences don't ship"
# Halogen's container runs read-only, with only /tmp, /var/tmp and /root writable, on disk.
quadlet = open("files/etc/containers/systemd/users/970/halogen.container").read()
# podman's own read-only tmpfs would race the volumes on /tmp and /var/tmp, so it is off.
for line in ("ReadOnly=true", "ReadOnlyTmpfs=false", "Tmpfs=/run", "Volume=/dev/shm:/dev/shm", "Volume=/tmp",
             "Volume=/var/tmp", "Volume=/root", "ExecStartPre=-/usr/bin/podman rm -v -f -i halogen"):
    assert "\n" + line + "\n" in quadlet, f"halogen.container lacks {line}"
assert not re.search(r"^Tmpfs=/(var/)?tmp", quadlet, re.M), "Halogen's scratch folders must stay on disk, not in memory"
# Halogen's network has no route out and no DNS (#120); the download containers don't use it.
assert "\nNetwork=halogen-internal.network\n" in quadlet and len(re.findall(r"^Network=", quadlet, re.M)) == 1, "Halogen's container isn't on halogen-internal alone"
hnet = open("files/etc/containers/systemd/users/970/halogen-internal.network").read()
for line in ("[Network]", "NetworkName=halogen-internal", "Internal=true", "DisableDNS=true"):
    assert "\n" + line + "\n" in "\n" + hnet, f"halogen-internal.network lacks {line}"
assert not re.search(r"^(IPv6|Gateway|Options|Subnet|IPRange)=", hnet, re.M), "halogen-internal.network sets more than it needs"
for f in glob.glob("variants/*/etc/containers/systemd/users/970/halogen.container.d/*.conf") + glob.glob("files/etc/containers/systemd/users/970/halogen.container.d/*.conf"):
    assert not re.search(r"^Network=|^PodmanArgs=.*--net", open(f).read(), re.M), f"{f} changes Halogen's network"
assert not re.search(r"^PodmanArgs=.*--net", quadlet, re.M), "halogen.container's PodmanArgs change its network"
# The https helper lets through exactly the Cloudflare token shapes the plugin accepts (it prints a
# token it refuses), and the build checks the plugin still uses those two (H1).
helper = open("files/usr/libexec/halogen/https").read()
for rx in ("^[A-Za-z0-9_-]{35,50}$", "^cf(ut|at)_[A-Za-z0-9_-]{32,256}$"):
    assert f"grep -qF 'regexp.MustCompile(`{rx}`)'" in hf, f"the build doesn't check caddy-dns/cloudflare still uses {rx}"
    assert f'"$3" =~ {rx}' in helper, f"dns_value_ok doesn't use the Cloudflare shape {rx}"
# DNS credentials reach Caddy through systemd's credentials, read from root's folder (H5), never
# copied into Caddy's own runtime folder.
proxy = open("files/usr/lib/systemd/system/halos-proxy.service").read()
assert "\nLoadCredential=dns:/etc/halos/https/dns\n" in proxy, "halos-proxy doesn't load the DNS credentials as credentials"
for f in glob.glob("files/usr/share/halos/proxy/acme/dns-*.caddy"):
    body = open(f).read()
    assert "{file.{$CREDENTIALS_DIRECTORY}/dns_" in body and "RUNTIME_DIRECTORY" not in body, f"{f} doesn't read the credentials from CREDENTIALS_DIRECTORY"
assert ".dns_$f." not in helper, "the https helper still copies DNS credentials into Caddy's runtime folder"
assert re.search(r"^d /etc/halos/https/dns 0700 root root", open("files/usr/lib/tmpfiles.d/halos.conf").read(), re.M), "/etc/halos/https/dns isn't made at boot"
# Logs (#107): halOS's audit rules replace Fedora's (which turn file watches off), Halogen's own
# processes stay out of syscall auditing, and nothing in auditd.conf can stop the machine.
rules = open("files/etc/audit/rules.d/50-halos.rules").read()
assert "\n-a task,never -F uid=970 -F auid=970\n" in rules and len(re.findall(r"^-a task,never", rules, re.M)) == 1 and rules.rstrip().endswith("\n-e 2") and not re.search(r"^-a task,never$", rules, re.M), "the audit rules don't leave out only Halogen"
assert "rm -f /etc/audit/rules.d/audit.rules" in cf and "systemctl enable auditd.service audit-rules.service" in cf, "Fedora's audit rules stay, or auditd isn't enabled"
assert "(HALT|SINGLE)" in cf and "disk_full_action = SUSPEND" in cf, "auditd.conf isn't checked against stopping the machine"
# 20 files of 50 MB fit the 2 GiB a custom install may give /var/log/audit, above admin_space_left.
assert "'max_log_file = 50' 'num_logs = 20'" in cf, "the audit log may outgrow a 2 GiB volume, where auditd then stops recording"
# set -e ignores failures inside "a && b" and "! cmd": the build's rule checks are plain statements.
assert "augenrules &&" not in cf and "&& ! grep" not in cf, "the build's audit rule check can't fail"
assert len(re.findall(r"^-a always,exit -F path=\S+ -F perm=x -F auid!=unset (-F euid=0 )?-k \S+$", rules, re.M)) == 5 and "-F path=/usr/bin/halos -F perm=x -F auid!=unset -F euid=0 -k halos\n" in rules and not re.search(r"^-w .* -p x ", rules, re.M), "program rules must leave out the system's own runs (the status timer)"
# Hardening: the paths that decide how Halogen and the machine start are watched, the specific
# signature-policy rules come before the wider /etc/containers one, and the rules are locked.
for w in ("/etc/environment", "/etc/fstab", "/etc/nsswitch.conf", "/etc/authselect", "/etc/ld.so.conf", "/etc/ld.so.conf.d", "/etc/ld.so.cache", "/etc/sysctl.conf", "/etc/containers/systemd", "/etc/audit", "/etc/systemd", "/etc/ssh", "/etc/pam.d", "/etc/crypttab", "/etc/ld.so.preload"):
    assert re.search(rf"^-w {re.escape(w)} -p wa -k ", rules, re.M), f"no audit watch on {w}"
assert rules.index("-w /etc/containers/policy.json") < rules.index("-w /etc/containers/systemd") < rules.index("-w /etc/containers -p"), "the wider /etc/containers watch must come last"
assert "\n-a always,exit -F path=/usr/bin/kmod -F perm=x -k modules\n" in rules, "runs of modprobe/insmod aren't recorded"
for tool in ("files/usr/bin/halogen-enroll-tpm",):
    assert open(tool).read().startswith("#!/bin/bash -p\n"), f"{tool} reads BASH_ENV or imported functions (needs #!/bin/bash -p)"
eng = open("src/console/enginecmd.go").read()
assert not glob.glob("files/usr/bin/halo*ctl"), "the old bash tools are halos now (src/console)"
assert '"/usr/bin/env", "-i", "PATH=/usr/sbin:/usr/bin", "LANG=C.UTF-8", r.eng.selftest}' in eng and 'selftest:   "/usr/libexec/halogen/selftest", // never a hook' in eng, "the selftest's test variables work for root in production"
# Cache hardening: the cache mount lives in a drop-in (so cache off can replace it), and every
# container that mounts all of /srv/models hides the cache folder behind an empty tmpfs.
assert ".prompt-cache" not in "\n".join(l for l in open("files/etc/containers/systemd/users/970/halogen.container").read().splitlines() if not l.startswith("#")), "the cache mount is back in halogen.container: cache off can't make it read-only"
assert "\nVolume=/srv/models/.prompt-cache:/models/.prompt-cache:noexec,nosuid,nodev\n" in open("files/etc/containers/systemd/users/970/halogen.container.d/15-prompt-cache.conf").read()
for path in glob.glob("files/usr/libexec/halogen/*"):
    body = open(path).read()
    for line in body.splitlines():
        # Any spelling of a mount whose destination is all of /models (-v, --volume, ${models}, :rw, dst=).
        # GGUF's convert mounts only its own work folder at /models (flash-checkpoint's gguf_convert).
        if not line.lstrip().startswith("#") and re.search(r'[:=]/models(:[a-z,]+)?["\s)]|dst=/models\b', line) and not (path.endswith("/flash-checkpoint") and '-v "$work:/models:ro,noexec,nosuid,nodev"' in line):
            assert '"${hide_cache[@]}"' in line, f"{path} mounts all of /srv/models without hiding the prompt cache: {line.strip()}"
    if "hide_cache" in body:
        assert 'hide_cache=(--tmpfs "/models/.prompt-cache:ro,size=4k,notmpcopyup")' in body, f"{path}: the tmpfs must not copy the folder's files up"
# Whatever root runs as halogen through setpriv reaching halogen-controlled programs goes in a
# session of its own: halogen's podman and systemd settings decide what those run, and code that
# shares root's terminal could read keystrokes or fake a prompt (security audit of #137). In the
# selftest through run_alone (setsid before timeout, so the time limit reaches what it starts).
for path, ok in (("files/usr/libexec/halogen/selftest", r"\brun_alone\s+(\S+\s+)*setpriv\b"),):
    text = open(path).read().replace("\\\n", " ")
    for line in text.splitlines():
        code = line.split(" #", 1)[0]
        if re.search(r"\bsetpriv\b", code) and re.search(r"\b(podman|systemctl|container-check)\b", code) and not code.lstrip().startswith("#"):
            assert re.search(ok, code), f"{path} runs something as halogen outside a session of its own: {code.strip()[:120]}"
# The console reaches halogen's service manager only through asUserManager (setpriv, a clean
# environment, setsid), and nothing goes through --machine=halogen@.host, which failed every
# console save under halosd on freyja (#267).
um = re.search(r"func asUserManager\(.*?\n}\n", open("src/console/enginecmd.go").read(), re.S).group(0)
assert all(w in um for w in ('"--clear-groups"', '"env", "-i"', '"setsid", "-w"')), "asUserManager must drop root's environment and terminal"
for path in [*glob.glob("src/console/*.go"), "files/usr/libexec/halogen/selftest"]:
    for line in open(path).read().splitlines():
        code = line.split("//", 1)[0] if path.endswith(".go") else line.split("#", 1)[0]
        assert "--machine=halogen@.host" not in code and "machine=halogen@" not in code, f"{path} reaches halogen's manager through --machine: {line.strip()[:120]}"
# A container set up like Halogen's is started by the selftest (and so by the VM test), since the
# VM never starts Halogen: crun 1.31 broke every start of it unseen by CI.
assert re.fullmatch(r"[0-9a-f]{64}", pins["CRUN_PIN_SHA256"]) and pins["CRUN_PIN_URL"].startswith("https://kojipkgs.fedoraproject.org/packages/crun/") and "/data/signed/" in pins["CRUN_PIN_URL"] and "rpmkeys -K /tmp/crun.rpm" in cf, "crun's hold needs an exact package and its sha256"
assert 'curl -fsSL --retry 3 -o /tmp/crun.rpm "$CRUN_PIN_URL"' in cf and 'echo "$CRUN_PIN_SHA256  /tmp/crun.rpm" | sha256sum -c -' in cf and "downgrade /tmp/crun.rpm" in cf, "crun's hold is gone from the Containerfile"
assert cf.index("RUN dnf -y --setopt=install_weak_deps=False install") < cf.index("downgrade /tmp/crun.rpm") < cf.index("COPY files/ /"), "crun's hold must come after the main dnf install (which would bring 1.31 back) and before the files"
assert '"CRUN_PIN_SHA256=$CRUN_PIN_SHA256"' in open("scripts/build.sh").read(), "crun's hold isn't passed to the build"
assert '[[ "$tag" =~ ^v[0-9]+\\.[0-9]+\\.[0-9]+-[1-9][0-9]{0,3}-(alpha|stable)$ ]] ||' in open(".github/workflows/release.yml").read(), "release.yml must refuse an rc, beta or old-style tag pushed by hand (#141, #207)"
assert "rpmkeys --delete f577861e" in cf, "Fedora 45's key must leave the image's rpm keyring after crun's check"
assert "RUN --mount=type=bind,source=src/authenticode-check.py,target=/tmp/authenticode-check.py" in cf, "the kernel-next step must check the kernel's Secure Boot signature"
assert "HALOS_KERNEL_BUILT=" in cf, "release.env must record when the kernel was built (the selftest's kernel-next age check)"
# The Fedora base is a tag, resolved once per build to the digest every stage and the installer
# use, and recorded with the packages and toolchains (#121).
b = open("scripts/build.sh").read()
bh = open("scripts/build-helpers.sh").read()
assert "--format '{{.Digest}} " in bh and 'FEDORA_BOOTC_IMAGE=$base"' in bh, "build-helpers.sh must resolve the base to a digest and build on it"
assert '--build-arg "FEDORA_BOOTC_IMAGE=$BASE_IMAGE"' in b and '--label "io.github.n4berius.halos.base=$BASE_IMAGE"' in b, "build.sh must resolve the base to a digest, build on it and label it"
assert "scripts/build-info.sh" in b, "build.sh must write the build record"
froms = re.findall(r"^FROM\s+(\S+)", cf + hf, re.M)
assert all(f in ("${FEDORA_BOOTC_IMAGE}", "scratch") for f in froms) and froms.count("${FEDORA_BOOTC_IMAGE}") >= 4, f"every stage must start from the resolved base: {froms}"
for want in ('echo "HALOS_BASE_IMAGE=${FEDORA_BOOTC_IMAGE}"', "/usr/share/halogen/packages.txt", "/usr/share/halogen/toolchains.txt", "*@sha256:*) ;;"):
    assert want in cf, f"the image's build record is gone from the Containerfile: {want}"
assert 'io.github.n4berius.halos.base' in open("scripts/build-iso.sh").read(), "the installer must use the OS image's base"
rel = open(".github/workflows/release.yml").read()
assert "git show origin/main:scripts/build-info.sh" in rel and "pattern: info-*" in rel, "releases must attach each edition's build record"
# The laptop client (halos for Linux, as a plain user): every build and test run keeps it as an
# artifact, and a release builds it with no write token and attaches it before any channel moves.
bw_client = yaml.safe_load(open(".github/workflows/build.yml").read())["jobs"]["build-and-test"]["steps"]
assert any(st.get("name") == "Build the laptop client" and "scripts/build-client.sh" in st.get("run", "") for st in bw_client), "build and test doesn't build the laptop client"
# It is the client-only build: no machine command can be reached in it.
bc = open("scripts/build-client.sh").read()
assert "go build -tags halosclient" in bc and "go list -tags halosclient" in bc, "build-client.sh must build (and list licences of) the client-only build"
cm = open("src/console/client_main.go").read()
assert cm.startswith("//go:build halosclient\n") and open("src/console/main.go").read().startswith("//go:build !halosclient\n"), "main.go and client_main.go must exclude each other"
for f in ("osMain", "engineMain", "doMain", "apiMain", "mcpServe", "daemonMain", "recoveryMain", "readStep", "writeStep", "asLoginMain", "bootMain", "newModel"):
    assert f + "(" not in cm, f"the laptop client must not reach {f}"
rj = yaml.safe_load(rel)["jobs"]
cj = rj["client"]
assert cj["permissions"] == {"contents": "read"} and "environment" not in cj and "secrets." not in str(cj) and "client" in rj["channels"]["needs"] and "client" in rj["publish"]["needs"], "releases must build the laptop client without write rights or secrets, before any channel moves"
assert cj["steps"][0]["if"] == "runner.environment == 'self-hosted'" and "exit 1" in cj["steps"][0]["run"], "the release's laptop client must refuse a self-hosted runner"
assert any(st.get("with", {}).get("persist-credentials") is False for st in cj["steps"] if "checkout" in st.get("uses", "")), "the client job's checkout keeps no token"
assert any(st.get("with", {}).get("name") == "client" for st in cj["steps"]) and any(st.get("with", {}).get("name") == "client" and st.get("if") == "needs.client.outputs.built == 'true'" for st in rj["publish"]["steps"]), "releases must attach the laptop client"
# Its provenance: a job of its own holds id-token (never the build), runs no checkout, attests
# only the built archives after checking their sums, and gates the channels.
ca = rj["client-attest"]
assert ca["permissions"] == {"contents": "read", "id-token": "write", "attestations": "write"} and "id-token" not in str(cj.get("permissions")), "only client-attest may hold id-token for the laptop client"
assert ca["needs"] == ["client"] and "client-attest" in rj["channels"]["needs"] and "client-attest" in rj["publish"]["needs"], "no channel moves before the laptop client's provenance"
assert ca["steps"][0]["if"] == "runner.environment == 'self-hosted'" and not any("checkout" in st.get("uses", "") for st in ca["steps"]), "client-attest must refuse a self-hosted runner and check out nothing"
att = [st for st in ca["steps"] if st.get("uses", "").startswith("actions/attest@")]
assert len(att) == 1 and att[0]["with"]["subject-path"].endswith("/halos-client-*.tar.gz") and att[0].get("if") == "needs.client.outputs.built == 'true'", "client-attest must attest the client archives"
chk = [st for st in ca["steps"][:ca["steps"].index(att[0])] if "sha256sum -c --strict" in st.get("run", "")]
assert chk and chk[0].get("env", {}).get("SUMS") == "${{ needs.client.outputs.sums }}", "client-attest must check the archives against the client job's sums output before attesting"
assert "sums<<" in str(cj["steps"]) and "steps.build.outputs.sums" in str(cj.get("outputs")), "the client job must hand its sums on as a job output"
assert any(st.get("env", {}).get("SUMS") == "${{ needs.client.outputs.sums }}" and "sha256sum -c --strict" in st.get("run", "") for st in rj["publish"]["steps"]), "publish must check the laptop client against the client job's sums"
# kernel-next: exact Fedora packages, each with a sha256, from Koji's signed copies, checked in the
# build (sha256, signature, one kernel left, not a debug build, signed for Secure Boot); only
# builds asked for with KERNEL_TRACK=next get it, and only main pushes them, as kernel-next.
nvr = pins["KERNEL_NEXT_NVR"]
sums = dict(p.split(":", 1) for p in pins["KERNEL_NEXT_SHA256"].strip('"').split())
assert sorted(sums) == ["kernel", "kernel-core", "kernel-modules", "kernel-modules-core"] and all(re.fullmatch(r"[0-9a-f]{64}", v) for v in sums.values()), "kernel-next needs the four packages, each with a sha256"
assert pins["KERNEL_NEXT_URL"].startswith("https://kojipkgs.fedoraproject.org/packages/kernel/") and "/data/signed/" in pins["KERNEL_NEXT_URL"] and nvr.replace("-", "/", 1) in pins["KERNEL_NEXT_URL"], "kernel-next must come from Koji's signed copies of that exact build"
for want in ('echo "${pair#*:}  $f" | sha256sum -c -', "rpmkeys -K", 'python3 -I /tmp/authenticode-check.py "$m/vmlinuz" "$1" /tmp/k/base-vmlinuz', "rpmkeys --delete 91211fce", 'grep -qx "CONFIG_$opt=y"', 'case "$KERNEL_TRACK" in fedora)'):
    assert want in cf, f"kernel-next's checks are gone from the Containerfile: {want}"
assert cf.index('downgrade /tmp/crun.rpm') < cf.index('rpm -U /tmp/k/*.rpm') < cf.index('dracut --no-hostonly'), "the test kernel must go in before the initramfs is built"
b = open("scripts/build.sh").read()
assert '"KERNEL_TRACK=$KERNEL_TRACK"' in b and '"KERNEL_NEXT_SHA256=$KERNEL_NEXT_SHA256"' in b, "build.sh doesn't pass kernel-next's pins"
assert "kernel-next" in open(".github/workflows/build.yml").read() and "HALOS_EXPECT_KERNEL" in open(".github/workflows/build.yml").read(), "kernel-next isn't built or install-tested"
# main takes direct commits (owner's decision): its ruleset has no pull-request rule and no
# required status check, because a required check blocks the direct push (it only runs as part
# of one). The build-and-test job still runs on every push and gates what gets published (the
# push/sign/publish jobs require its success), and keeps the name kernel-next's ruleset requires.
ruleset = json.load(open(".github/rulesets/protect-main.json"))
bw0 = yaml.safe_load(open(".github/workflows/build.yml").read())["jobs"]
assert not any(r["type"] in ("required_status_checks", "pull_request") for r in ruleset["rules"]), "main's ruleset must not require a pull request or a status check — both block the direct commits the owner wants"
assert bw0["build-and-test"]["name"] == "build and test", "the build-and-test job's name differs"
# kernel-next's ruleset requires a pull request and "build and test" (owner's decision): no
# direct pushes; only the update bot's and main-sync pull requests change it.
kn = json.load(open(".github/rulesets/protect-kernel-next.json"))
assert {c["context"] for r in kn["rules"] if r["type"] == "required_status_checks" for c in r["parameters"]["required_status_checks"]} == {"build and test"} and any(r["type"] == "pull_request" for r in kn["rules"]), "kernel-next's ruleset must require a pull request and 'build and test'"
# The test-kernel image is tagged kernel-next: the tag that is pushed.
assert 'if [ "$kernel" = next ]; then tag=kernel-next; else tag=; fi' in str(bw0["build-and-test"]["steps"]), "build.yml tags the images differently from what the registry jobs push"
# Self-hosted runner (owner's choice, December 2026, docs/RUNNER.md): the jobs that only read and
# build run where vars.HALOS_RUNNER says (Dependabot's on GitHub's runners), clean the runner first
# and last; every job that holds a secret or a write token runs where vars.HALOS_TRUSTED_RUNNER
# says, GitHub's runners by default, so pull request code never shares a machine with the key.
untrusted_runs = "${{ fromJSON(github.event_name != 'pull_request' && (github.ref == 'refs/heads/main' || github.ref == 'refs/heads/kernel-next') && (vars.HALOS_PUBLISH_RUNNER || '\"ubuntu-24.04\"') || (github.actor == 'dependabot[bot]' || startsWith(github.head_ref, 'dependabot/') || github.event.pull_request.head.repo.full_name != github.repository && github.event_name == 'pull_request') && '\"ubuntu-24.04\"' || vars.HALOS_RUNNER || '[\"self-hosted\",\"linux\",\"x64\"]') }}"
trusted_runs = "${{ fromJSON(vars.HALOS_TRUSTED_RUNNER || '\"ubuntu-24.04\"') }}"
for wf in glob.glob(".github/workflows/*.yml"):
    for name, job in yaml.safe_load(open(wf))["jobs"].items():
        steps = job.get("steps", [])
        assert steps and steps[-1].get("name") == "Clean up the runner" and steps[-1].get("if") == "always() && runner.environment == 'self-hosted'", f"{wf} {name}: the last step must clean up a self-hosted runner"
        secret = "environment" in job or any(v == "write" for v in (job.get("permissions") or {}).values()) or "secrets." in str(job)
        if wf.endswith("build.yml") and name == "build-and-test":
            assert not secret, f"{wf} {name}: a job on the shared runner must hold no secret or write token"
            assert job["runs-on"] == untrusted_runs, f"{wf} {name}: runs-on must follow vars.HALOS_RUNNER (vars.HALOS_PUBLISH_RUNNER for a run that publishes)"
            assert any(s.get("name") == "Clean the runner before starting" for s in steps), f"{wf} {name}: clean the runner before starting"
        else:
            assert job["runs-on"] == trusted_runs, f"{wf} {name}: a job with secrets or write tokens must follow vars.HALOS_TRUSTED_RUNNER"
# The registry jobs take the channel, the kernel and the branch from the event, never from a job on
# the shared runner (security audit of #216: prepare's outputs could name stable); they trust
# only the digest it built.
bw = yaml.safe_load(open(".github/workflows/build.yml").read())["jobs"]
for job in ("push", "sign", "publish"):
    j = bw[job]
    assert all(k in ("publish",) or k.startswith(("digest-", "tested-")) for k in bw["build-and-test"]["outputs"]), "the build and test job hands on more than the digests and whether to publish"
    assert "needs.build-and-test.outputs" not in str(j["env"]["CHANNEL"]) + str(j["env"]["PENDING"]) + str(j["env"]["IMAGE_TAG"]) + str(j["strategy"]["matrix"]), f"build.yml's {job} job: channel or kernel from the shared runner"
    assert "github.event_name != 'pull_request' && (github.ref == 'refs/heads/main' || github.ref == 'refs/heads/kernel-next')" in j["if"], f"build.yml's {job} job: runs on a pull request or another branch"
    assert job != "publish" or '[ "$TESTED" = "$DIGEST" ]' in str(j["steps"]), "build.yml's publish job: the NPU image must be the tested digest"
    assert j["env"]["IMAGE_TAG"] == "${{ matrix.kernel == 'next' && 'kernel-next' || '' }}", f"build.yml's {job} job: IMAGE_TAG"
for wf in glob.glob(".github/workflows/*.yml"):
    assert "apt-get" not in open(wf).read() and "/usr/share/dotnet" not in open(wf).read(), f"{wf}: install or delete through scripts/ci-runner.sh, which skips it on a self-hosted runner"
assert "container-check" in open("files/usr/libexec/halogen/selftest").read() and "'PASS container-start:'" in open("tests/iso-install.sh").read(), "the selftest or the VM test no longer starts a container set up like Halogen's"
fc = open("files/usr/libexec/halogen/flash-checkpoint").read()
# Download path: the shared lookup table is a reflink copy first (a hard link lets the next pull's
# container write the official file), and no folder is mounted through a link.
assert 'cp --reflink=auto -- "$official_dir/$table" "$dir/$table"' in fc and 'ln "$official_dir/$table"' not in fc and 'ln "$models/$table"' not in fc, "the shared lookup table is hard-linked, not copied"
for script in ("flash-checkpoint", "model-pull"):
    assert "plain_dir() {" in open(f"files/usr/libexec/halogen/{script}").read(), f"{script} mounts folders without checking for links in their path"
fm = open("files/usr/libexec/halogen/fetch-models").read()
assert '"${pin[@]}"' in fm and "--name halogen-fetch-download --replace" in fm and "for f in npu decider LFM custom flash; do\n  if [ -L" in fm
# The folders Halogen's container can write and find again hold no programs; halogen never logs in.
npuconf = open("variants/npu/etc/containers/systemd/users/970/halogen.container.d/10-npu.conf").read()
for f in ("decider", "LFM", "custom"):
    assert f"\nVolume=/srv/models/{f}:/models/{f}:noexec,nosuid,nodev\n" in npuconf, f"{f} is mounted without noexec,nosuid,nodev"
assert "\nVolume=/srv/models/npu:/models/npu:ro,noexec,nosuid,nodev\n" in npuconf
assert re.search(r"^DenyUsers halogen$", open("files/etc/ssh/sshd_config.d/00-halos.conf").read(), re.M), "the halogen service user could log in over SSH"
# fail2ban (#92): installed with its nftables action, both jails on and reading the journal, this
# machine and private networks never shut out, checked at build, sandboxed, and its folder watched.
jail = open("files/etc/fail2ban/jail.d/50-halos.conf").read()
assert "fail2ban-server nftables" in cf and "fail2ban-firewalld" not in cf and 'banaction = nftables[type=multiport, blocktype="reject with tcp reset"]' in jail and "systemctl enable fail2ban.service" in cf and "fail2ban-client -t" in cf and "fail2ban-regex" in cf
assert "\nbackend = systemd\n" in jail and re.search(r"\[sshd\]\nenabled = true", jail) and re.search(r"\[halos-api\]\nenabled = true\nfilter = halos-api\nport = 8731\nmaxretry = 10\nfindtime = 10m\nbantime = 10m", jail)
for net in ("127.0.0.0/8", "::1", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "fc00::/7"):
    assert net in re.search(r"^ignoreip = (.*)$", jail, re.M).group(1).split(), f"fail2ban could shut out {net}"
flt = open("files/etc/fail2ban/filter.d/halos-api.conf").read()
assert '\nfailregex = ^\\S+ caddy\\[\\d+\\]: \\{"level"' in flt and '"remote_ip":"<ADDR>"' in flt and "journalmatch = _SYSTEMD_UNIT=halos-proxy.service" in flt, "the API filter must start at the journal line's beginning (host, program, then Caddy's JSON) and read only the front door's log"
assert "\nusedns = no\n" in jail and "loglevel = NOTICE" in open("files/etc/fail2ban/fail2ban.d/50-halos.conf").read()
sb = open("files/usr/lib/systemd/system/fail2ban.service.d/10-halos.conf").read()
for opt in ("CPUQuota=", "TasksMax=", "StateDirectory=fail2ban", "ProtectSystem=strict", "ProtectHome=yes", "MemoryMax=", "CapabilityBoundingSet=CAP_DAC_READ_SEARCH CAP_NET_ADMIN\n",
            "IPAddressDeny=any", "SystemCallFilter=@system-service", "ProtectProc=invisible", "PrivateIPC=yes", "UMask=0077",
            "ExecStartPre=-/usr/sbin/nft delete table inet f2b-table", "SystemCallFilter=~@privileged @resources\n",
            "InaccessiblePaths=/run/dbus\n"):
    assert opt in sb, f"fail2ban's sandbox lacks {opt}"
# Access-log lines stay whole for fail2ban: the header cap in every Caddyfile, and journald's LineMax above 6 x (cap + 4 KB).
for c in ("Caddyfile", "Caddyfile.https", "Caddyfile.letsencrypt"):
    assert "\t\tmax_header_size 32KB\n" in open(f"files/usr/share/halos/proxy/{c}").read(), f"{c} has no header size limit"
assert "\t\t\tresp_headers delete\n" in open("files/usr/share/halos/proxy/sites.caddy").read(), "Halogen's reply headers reach the access log"
assert "s/^StrictForwardPorts=no$/StrictForwardPorts=yes/" in cf, "firewalld lets through ports others DNAT"
assert "request>tls>server_name delete" in open("files/usr/share/halos/proxy/sites.caddy").read(), "the TLS name can make an access-log line too long for the journal"
for c in ("Caddyfile.https", "Caddyfile.letsencrypt"):
    assert "log default {\n\t\texclude http.log.access\n\t}" in open(f"files/usr/share/halos/proxy/{c}").read(), f"{c}: Caddy's default logger would write API keys of requests no site matches"
assert "\nLineMax=256K\n" in open("files/usr/lib/systemd/journald.conf.d/60-halos.conf").read()
assert not re.search(r"^NoNewPrivileges=", sb, re.M), "NoNewPrivileges keeps fail2ban out of its own SELinux domain (fail2ban_t)"
assert "/run/systemd/private" not in re.sub(r"^#.*$", "", sb, flags=re.M), "masking systemd's private socket stopped fail2ban from starting (VM test)"
assert "SystemCallErrorNumber" not in sb, "a refused call must kill fail2ban (audited, restarted), not fail quietly"
assert re.search(r"^-w /etc/fail2ban -p wa -k fail2ban$", rules, re.M), "fail2ban's settings aren't watched"
assert "= '-e 2' ]" in cf, "the build doesn't check the audit rules end locked"
assert "SystemMaxUse=4G" in open("files/usr/lib/systemd/journald.conf.d/60-halos.conf").read(), "the journal has no cap"
assert "systemctl enable halos-https-refresh.timer" in cf, "the HTTPS address refresh isn't enabled"
assert "caddy adapt --config /usr/share/halos/proxy/Caddyfile.https" in cf and "for tls in internal custom" in cf, "the HTTPS Caddyfile isn't checked at build"
assert "caddy adapt --config /usr/share/halos/proxy/Caddyfile.letsencrypt" in cf and "for dns in cloudflare duckdns porkbun namecheap" in cf, "the Let's Encrypt Caddyfile isn't checked at build for every DNS provider"
assert "caddy validate --config /usr/share/halos/proxy/Caddyfile" in cf and "systemctl enable halos-proxy.service" in cf, "the proxy isn't checked or enabled"
assert "caddyserver/caddy" in notices and "halos-caddy/modules.txt" in notices, "THIRD-PARTY-NOTICES doesn't credit Caddy"
assert "Quat3rnion/halogen-dashboard" in notices, "THIRD-PARTY-NOTICES doesn't credit the collector code ported from halogen-dashboard"
# tool-eval-bench (MIT) comes from an exact commit, with its licence, and build.sh passes the pin.
assert re.fullmatch(r"[0-9a-f]{40}", pins["TOOL_EVAL_BENCH_COMMIT"]), "TOOL_EVAL_BENCH_COMMIT must be a full commit"
assert re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", pins["TOOL_EVAL_BENCH_VERSION"]), "TOOL_EVAL_BENCH_VERSION must be a release number"
assert 'git checkout -q "$TOOL_EVAL_BENCH_COMMIT"' in hf and "grep -qx 'license = \"MIT\"' pyproject.toml" in hf, "tool-eval-bench isn't taken from its pin"
assert "COPY --from=helpers tool-eval-bench/licenses/ /usr/share/licenses/tool-eval-bench/" in cf, "tool-eval-bench's licence isn't shipped"
assert "SeraphimSerapis/tool-eval-bench" in notices, "THIRD-PARTY-NOTICES doesn't credit tool-eval-bench"
assert '--build-arg "TOOL_EVAL_BENCH_COMMIT=$TOOL_EVAL_BENCH_COMMIT"' in open("scripts/build.sh").read(), "build.sh doesn't pass the tool-eval-bench pin"
# The public key machines get is the one the signing script checks with (#46).
sign = open("scripts/sign-image.sh").read()
embedded = re.search(r"PUBLIC_KEY='(-----BEGIN PUBLIC KEY-----.*?-----END PUBLIC KEY-----)'", sign, re.S).group(1)
assert embedded + "\n" == open("files/etc/pki/containers/halos-flash.pub").read(), "the image's public key differs from sign-image.sh's"
# Machines take halOS's images only with that key's signature (#46 phase 2b). bootc refuses to
# check against a policy whose default accepts anything, so the default rejects; other registries
# and local storage are accepted, as before (the Halogen image is pinned by digest).
pol = json.load(open("files/etc/containers/policy.json"))
assert pol["default"] == [{"type": "reject"}], "the policy's default must reject: bootc refuses an insecure default"
ours = pol["transports"]["docker"]["ghcr.io/n4berius/halos-flash"]
assert ours == [{"type": "sigstoreSigned", "keyPath": "/etc/pki/containers/halos-flash.pub",
                 "signedIdentity": {"type": "matchRepository"}}], ours
assert all(e == [{"type": "insecureAcceptAnything"}] for t, scopes in pol["transports"].items()
           for scope, e in scopes.items() if scope == ""), "only whole transports are accepted unsigned"
assert set(pol["transports"]["docker"]) == {"ghcr.io/n4berius/halos-flash", ""}, "a new docker scope needs a look"
reg = yaml.safe_load(open("files/etc/containers/registries.d/halos-flash.yaml"))
assert reg["docker"]["ghcr.io/n4berius/halos-flash"]["use-sigstore-attachments"] is True, "machines wouldn't find the signatures"
for ks in ("installer/guided/halos-guided.ks", "installer/anaconda/interactive-defaults.ks"):
    k = open(ks).read()
    assert "%post --nochroot --interpreter=/usr/bin/bash\n" in k and 'mount --bind "$physical" "$root/sysroot"' in k \
        and 'chroot "$root" bootc switch --mutate-in-place --enforce-container-sigpolicy @TARGET_IMAGE@ ' in k, f"{ks} doesn't turn the signature check on"
# The guided install hands plan-install's unlock choice and keys to the new system (#13).
ci = open("Containerfile.installer").read()
assert "COPY files/usr/libexec/halogen/ssh-unlock /usr/libexec/halos/ssh-unlock" in ci, "the installer lacks the key helper"
assert "COPY installer/guided/save-unlock /usr/libexec/halos/save-unlock" in ci, "the installer lacks save-unlock"
assert "/usr/libexec/halos/save-unlock $unlock $disk <<'HALOS_KEYS'" in open("installer/guided/plan-install").read(), "plan-install doesn't hand on the unlock choice"
for wf in ("build", "release", "refresh"):
    w = open(f".github/workflows/{wf}.yml").read()
    assert "COSIGN_PRIVATE_KEY: ${{ secrets.COSIGN_PRIVATE_KEY }}" in w, f"{wf}.yml doesn't pass the signing key"
    # Every job that signs runs in the protected "signing" environment.
    for job in yaml.safe_load(w)["jobs"].values():
        if any(any(k.startswith("COSIGN_") for k in (st.get("env") or {})) for st in job.get("steps", [])):
            assert "signing" in str(job.get("environment", "")), f"{wf}.yml signs outside the signing environment"
    # Only a step named Sign gets the key, and it runs nothing but the signing script.
    for job in yaml.safe_load(w)["jobs"].values():
        for step in job.get("steps", []):
            if any(k.startswith("COSIGN_") for k in (step.get("env") or {})):
                assert step.get("name") == "Sign" and "sign-image.sh" in step["run"] and "\n" not in step["run"].strip(), (wf, step.get("name"))
# build.yml: one job builds and tests (owner's choice, December 2026), then on main push, sign and
# publish. Only the registry jobs hold write rights; only sign has the signing environment;
# nothing that builds can push or sign.
bw = yaml.safe_load(open(".github/workflows/build.yml").read())
bj = bw["jobs"]
bt = bj["build-and-test"]
assert bw.get("permissions") == {"contents": "read"}, "build.yml's default rights aren't read-only"
assert set(bj) == {"build-and-test", "push", "sign", "publish"}, "build.yml has other jobs than build and test and the registry jobs"
assert bt["permissions"] == {"contents": "read"} and "environment" not in bt, "build and test holds write rights"
assert not any(w in st.get("run", "") for st in bt["steps"] for w in ("docker://", "sign-image", " login ", "secrets.")) and "secrets." not in str(bt), "build and test pushes, signs or holds a secret"
# The order the owner chose: checks, helpers, images, image checks, installer, install test.
order = [st.get("name", st.get("uses", "")) for st in bt["steps"]]
idx = lambda n: order.index(n)
assert idx("See what changed") < idx("Run checks") < idx("Build the helpers") < idx("Build the images") < idx("Check the images") < idx("Build the USB installer") < idx("Install and boot with Secure Boot on") < idx("Record the pass"), "build and test's steps are out of order"
assert 'HALOS_HELPERS="$RUNNER_TEMP/helpers" scripts/build.sh' in str(bt["steps"]), "the images don't use the helpers built in the job"
assert bj["push"]["permissions"] == {"contents": "read", "packages": "write"} and "environment" not in bj["push"], "push needs packages only"
assert bj["publish"]["permissions"] == {"contents": "read", "packages": "write"} and "environment" not in bj["publish"], "publish needs packages only"
assert bj["sign"]["environment"] == "signing" and bj["sign"]["permissions"].get("id-token") == "write", "sign must run in the signing environment"
for name, job in bj.items():
    assert name == "sign" or "environment" not in job, f"build.yml's {name} job uses an environment"
for name in ("push", "sign", "publish"):
    assert "needs.build-and-test.result == 'success' && needs.build-and-test.outputs.publish == 'true'" in bj[name]["if"], f"build.yml's {name} job runs outside main or after a failed build and test"
    assert bj[name]["env"]["DIGEST"] == "${{ needs.build-and-test.outputs[format('digest-{0}-{1}', matrix.variant, matrix.kernel)] }}", f"build.yml's {name} job doesn't take the job's digest"
trig = bw.get("on", bw.get(True))
assert trig["push"]["branches"] == ["main", "kernel-next"] and trig["pull_request"]["branches"] == ["main", "kernel-next"], "build.yml must run only for the protected branches and pull requests into them"
assert 'publish=true; iso=true; fi' in str(bt["steps"]) and '"$EVENT" != pull_request' in str(bt["steps"]), "only main's runs may publish"
assert "push" in bj["sign"]["needs"] and '[ "$TESTED" = "$DIGEST" ]' in str(bj["sign"]["steps"]) and "sign" in bj["publish"]["needs"] and "--verify" in str(bj["publish"]["steps"]), "edge must move only to a signed, install-tested digest"
assert 'git ls-remote "https://github.com/$GITHUB_REPOSITORY" "$GITHUB_REF"' in str(bj["publish"]["steps"]) and '"$GITHUB_SHA"' in str(bj["publish"]["steps"]), "publish must refuse a run that isn't its branch's newest commit"
# Only main and the long-lived branches publish, and only from a push, the weekly run or a manual run.
prep = str(bt["steps"])
assert 'case "$GITHUB_REF" in refs/heads/main|refs/heads/kernel-next) ours=true ;; *) ours=false ;; esac' in prep and "branches: [main, kernel-next]" in open(".github/workflows/build.yml").read(), "build.yml publishes from another branch"
assert re.search(r"refs/\(heads/main\|heads/kernel-next\|tags/v\.\+\)", open("scripts/sign-image.sh").read()), "sign-image.sh's keyless identity must name exactly the publishing refs"
# udisks2 (kept for fwupd, #106) is root's alone: a polkit rule refuses everyone else, and halogen
# can't reach it on the bus.
rules = open("files/usr/share/polkit-1/rules.d/10-halos-udisks2.rules").read()
assert 'org.freedesktop.udisks2.' in rules and 'subject.user != "root"' in rules and "polkit.Result.NO" in rules, "the udisks2 polkit rule is missing"
bus = open("files/usr/share/dbus-1/system.d/halos-udisks2.conf").read()
assert '<policy user="halogen">' in bus and '<deny send_destination="org.freedesktop.UDisks2"/>' in bus, "the udisks2 D-Bus policy for halogen is missing"
# An initramfs one-shot that the switch to the real system stops (Conflicts=initrd-switch-root.target)
# must count SIGTERM as success, or every login lists it under "Failed Units".
for unit in glob.glob("files/usr/lib/dracut/modules.d/*/*.service"):
    text = open(unit).read()
    if re.search(r"^Type=oneshot$", text, re.M) and re.search(r"^Conflicts=.*\binitrd-switch-root\.target\b", text, re.M):
        assert re.search(r"^SuccessExitStatus=.*\bSIGTERM\b", text, re.M), f"{unit}: a stop at switch-root would read as failed"

print("static checks ok")
P
python3 -c "import glob, yaml; [yaml.safe_load(open(f)) for f in glob.glob('.github/**/*.yml', recursive=True)]"

# Root never logs in over SSH. The 00- name keeps it before the installer's 01-permitrootlogin.conf.
f=files/etc/ssh/sshd_config.d/00-halos.conf
grep -qx 'PermitRootLogin no' "$f" || { echo "$f must say PermitRootLogin no" >&2; exit 1; }
echo "ok: root can't log in over SSH"

# Every workflow that publishes an image also signs it (#46), and gets cosign before its first
# push, so a failed download leaves nothing unsigned (#90). Fetching alone doesn't count as signing.
# build.yml pushes with skopeo under a pending tag no machine follows, and moves edge only to a
# digest both signatures cover (checked above), so it needs no fetch before its push.
for f in .github/workflows/*.yml; do
  code="$(grep -v -e '^[[:space:]]*#' -e 'oci-archive:' "$f")"   # commands only, not comments; a push into a file (oci-archive) is no registry push
  if [ "$f" = .github/workflows/build.yml ]; then continue; fi
  grep -q 'podman push\|push-image.sh\|skopeo copy.*docker://' <<< "$code" || continue
  signs="$(grep -v -- '--fetch' <<< "$code")"
  grep -q 'sign-image.sh' <<< "$signs" || { echo "$f pushes images but doesn't sign them (scripts/sign-image.sh)" >&2; exit 1; }
  fetch_at="$(grep -n 'sign-image.sh.* --fetch' <<< "$code" | head -n 1 | cut -d: -f1)"
  push_at="$(grep -n 'podman push\|push-image.sh\|skopeo copy.*docker://' <<< "$code" | head -n 1 | cut -d: -f1)"
  if [ -z "$fetch_at" ] || [ "$fetch_at" -gt "$push_at" ]; then
    echo "$f pushes before it gets cosign (sign-image.sh --fetch)" >&2; exit 1
  fi
done
echo "ok: every workflow that pushes an image gets cosign first and signs it"

# Halogen's container runs with no capabilities (security audit R2).
q=files/etc/containers/systemd/users/970/halogen.container
if ! grep -qx 'DropCapability=all' "$q" || ! grep -qx 'NoNewPrivileges=true' "$q"; then
  echo "$q must drop all capabilities and set NoNewPrivileges" >&2; exit 1
fi
echo "ok: Halogen's container has no capabilities"

# A serial getty only on a port that answers (freyja's dead ttyS0 respawned agetty every 10 s),
# and only the VM test's boot entry puts a serial console on the installed system.
grep -qxF "ExecCondition=/usr/bin/sh -c 'exec /usr/bin/stty -F \"/dev/\$\$1\" >/dev/null 2>&1' sh %I" \
  files/usr/lib/systemd/system/serial-getty@.service.d/10-halos.conf \
  || { echo "serial-getty has no port check" >&2; exit 1; }
if [ "$(grep -c 'console=ttyS0' installer/iso.yaml)" != 1 ] || ! grep 'console=ttyS0' installer/iso.yaml | grep -q 'halos.unattended=1'; then
  echo "a user-facing boot entry gives installs a serial console" >&2; exit 1
fi
echo "ok: serial consoles"


# Actions run in jobs that can push images or reach the signing key, so each is pinned to a full
# commit (a version tag can be moved). Dependabot keeps the pins current.
if grep -rhE '^\s*-?\s*uses:' .github/workflows | grep -vE 'uses: [^@ ]+@[0-9a-f]{40}( #.*)?$'; then
  echo "an action above is not pinned to a full commit" >&2; exit 1
fi
echo "ok: actions are pinned to commits"
grep -qx 'dev.tty.legacy_tiocsti = 0' files/usr/lib/sysctl.d/60-halos.conf || { echo "60-halos.conf lost dev.tty.legacy_tiocsti = 0" >&2; exit 1; }
# The display is the console's: kernel notices and systemd's status lines stay off it (#256).
grep -qx 'kernel.printk = 3 4 1 3' files/usr/lib/sysctl.d/60-halos.conf || { echo "60-halos.conf lost kernel.printk = 3 4 1 3" >&2; exit 1; }
grep -qx 'ShowStatus=error' files/usr/lib/systemd/system.conf.d/60-halos.conf || { echo "system.conf.d/60-halos.conf lost ShowStatus=error" >&2; exit 1; }
grep -q '^ACTION=="add|bind", SUBSYSTEM=="pci", ATTR{vendor}=="0x1022", ATTR{class}=="0x0c0330", ATTR{power/control}="on"$' files/usr/lib/udev/rules.d/70-halos-usb-power.rules \
  || { echo "70-halos-usb-power.rules changed: it must run at add and bind (the xhci driver turns power management on when it binds)" >&2; exit 1; }
echo "ok: the display stays the console's"
# shellcheck disable=SC2016 # the literal text in build.sh
grep -q -- '--label "io.github.n4berius.halos.edition=$VARIANT"' scripts/build.sh || { echo "build.sh lost the edition label halos reads" >&2; exit 1; }
# Every system unit halOS installs to start on its own is enabled in the image.
for unit in files/usr/lib/systemd/system/*.service; do
  grep -q '^\[Install\]' "$unit" || continue
  grep -qE "systemctl enable .*\b$(basename "$unit" .service)\.service" Containerfile \
    || { echo "$unit has an [Install] section but the Containerfile doesn't enable it" >&2; exit 1; }
done
# Every root unit halOS ships keeps its sandbox: a read-only system and no new privileges.
# Except halosd: it runs halos's commands for the console (bootc writes /sysroot and /etc,
# power writes /sys, the engine commands /etc/containers/systemd), and NoNewPrivileges would stop
# SELinux's domain changes for the programs they run. Its socket is root's alone (0600).
u=files/usr/lib/systemd/system/halosd.service
if ! grep -qx 'UMask=0077' "$u" || ! grep -qx 'LimitCORE=0' "$u" \
  || ! grep -qx 'SocketMode=0600' files/usr/lib/systemd/system/halosd.socket \
  || grep -qE '^(SocketMode|SocketUser|SocketGroup)=' <(grep -v -e '^SocketMode=0600$' -e '^SocketUser=root$' -e '^SocketGroup=root$' files/usr/lib/systemd/system/halosd.socket); then
  echo "halosd lost its UMask, LimitCORE or its root-only socket" >&2; exit 1
fi
for l in ProtectKernelLogs=yes RestrictRealtime=yes SystemCallArchitectures=native \
  'RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK'; do
  grep -qxF "$l" "$u" || { echo "halosd lost $l" >&2; exit 1; }
done
# And the console on the display (halos-kiosk): it runs the selftest, whose podman as halogen
# needs newuidmap (setuid), and bootc; changes still need a sign-in and halosd.
k=files/usr/lib/systemd/system/halos-kiosk.service
if ! grep -qx 'UMask=0077' "$k" || ! grep -qx 'LimitCORE=0' "$k" || ! grep -qx 'ExecStart=/usr/bin/halos console --kiosk' "$k" \
  || ! grep -q 'systemctl mask getty@tty1.service autovt@tty1.service kmsconvt@tty1.service' Containerfile; then
  echo "halos-kiosk lost its UMask, LimitCORE, its command or tty1's masked getty" >&2; exit 1
fi
for line in ProtectKernelLogs=yes RestrictRealtime=yes SystemCallArchitectures=native 'RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK' RuntimeDirectory=halos-kiosk RuntimeDirectoryPreserve=yes; do
  grep -qxF "$line" "$k" || { echo "halos-kiosk lost $line" >&2; exit 1; }
done
# And the recovery boot's root shell (phase 5): only on a boot whose kernel line says
# halos.recovery, which only the password-protected boot menu entry puts there.
r=files/usr/lib/systemd/system/halos-recovery.service
# shellcheck disable=SC2016 # GRUB's and the toml's own $ text
if ! grep -qx 'ConditionKernelCommandLine=halos.recovery' "$r" || grep -q '^Conflicts=.*halos-kiosk' "$r" || ! grep -qx 'TTYPath=/dev/tty1' "$r" \
  || ! grep -qx 'ConditionKernelCommandLine=!halos.recovery' "$k" || grep -q -- '--unrestricted' files/usr/share/halos/grub/custom.cfg \
  || ! grep -q 'if \[ -n "${superusers}" \]; then' files/usr/share/halos/grub/custom.cfg; then
  echo "the recovery shell lost its kernel-line condition, or its GRUB entry its password" >&2; exit 1
fi
# The recovery shell sets its audit login id itself (no PAM to break) and ends when idle.
if grep -q '^PAMName=' files/usr/lib/systemd/system/halos-recovery.service \
  || ! grep -qx 'TMOUT=900' files/usr/share/halos/recovery.bashrc \
  || ! grep -q '"/proc/self/loginuid", \[\]byte("0")' src/console/recovery.go; then
  echo "the recovery shell lost its login id or idle end, or depends on PAM" >&2; exit 1
fi
# Lockdown: sshd and every login prompt skip their start while /etc/halos/lockdown exists.
for d in sshd.service sshd.socket sshd@.service getty@.service kmsconvt@.service serial-getty@.service \
  sshd-unix-local.socket sshd-vsock.socket sshd-unix-export.socket; do
  grep -qx 'ConditionPathExists=!/etc/halos/lockdown' "files/usr/lib/systemd/system/$d.d/50-halos-lockdown.conf" \
    || { echo "$d lost its lockdown condition" >&2; exit 1; }
done
# shellcheck disable=SC2016 # the toml's own $ text
grep -qx 'kargs = \["\$halos_recovery"\]' files/usr/lib/bootc/kargs.d/20-halos-recovery.toml || { echo "the boot entries lost \$halos_recovery" >&2; exit 1; }
for unit in files/usr/lib/systemd/system/*.service; do
  if [ "$unit" = "$u" ] || [ "$unit" = "$k" ] || [ "$unit" = "$r" ]; then continue; fi
  # systemd takes the last line of a setting, so each appears exactly once.
  if ! grep -qx 'ProtectSystem=strict' "$unit" || ! grep -qx 'NoNewPrivileges=yes' "$unit" \
    || [ "$(grep -cE '^(ProtectSystem|NoNewPrivileges)=' "$unit")" != 2 ]; then
    echo "$unit lost ProtectSystem=strict or NoNewPrivileges=yes" >&2; exit 1
  fi
done
# The power profile's unit may write only its one file in /sys, with no capabilities.
u=files/usr/lib/systemd/system/halos-platform-profile.service
# A later line would widen an earlier one (capabilities add up), so each setting appears once,
# and nothing grants capabilities or binds paths in another way.
if ! grep -qx 'ProtectKernelTunables=yes' "$u" || ! grep -qx 'CapabilityBoundingSet=' "$u" \
  || [ "$(grep -cE '^(ProtectKernelTunables|CapabilityBoundingSet|ReadWritePaths)=' "$u")" != 3 ] \
  || ! grep -qx 'ReadWritePaths=-/sys/firmware/acpi/platform_profile' "$u" \
  || grep -qE '^(AmbientCapabilities|BindPaths|ReadWriteDirectories|PrivilegedExecStart)=' "$u"; then
  echo "$u may write more than the platform profile" >&2; exit 1
fi
# Every bootc switch halOS runs asks bootc to check the signature (#46): halos's release commands
# (src/console/oscmd.go) do the switching.
switches="$(grep -hE '"bootc", "switch"' src/console/*.go | grep -v '^\s*//' || true)"
unflagged="$(grep -cvF '"bootc", "switch", sigFlag,' <<< "$switches" || true)"
if [ -z "$switches" ] || [ "$unflagged" != 0 ] \
  || ! grep -qE '^\s*sigFlag\s+= "--enforce-container-sigpolicy"$' src/console/oscmd.go; then
  echo "halos has a bootc switch without --enforce-container-sigpolicy" >&2; exit 1
fi
# halOS's list of Flash checkpoints: ten tab-separated fields, plain unique names that aren't
# flash use's own words, known families, an exact commit for every third party's repository, and
# Peonist's own only from peonist-ai (or versions.env's pins).
awk -F '\t' '
  /^#/ || /^$/ { next }
  { bad = "" }
  NF != 10 { bad = "has " NF " fields, not 10" }
  !bad && $0 ~ /[^\t -~]/ { bad = "has a character that is not printable ASCII" }
  !bad && ($3 !~ /^[A-Za-z0-9][A-Za-z0-9._-]*$/ || $7 !~ /^[a-z0-9][a-z0-9.-]*$/) { bad = "has an odd author or licence" }
  !bad && $1 !~ /^[A-Za-z0-9][A-Za-z0-9._-]*$/ { bad = "has an odd name" }
  !bad && $1 ~ /^(off|official-r2|auto|flash-next|27b|35b-a3b)$/ { bad = "uses a word flash use or flash drafter keeps" }
  !bad && seen[$1]++ { bad = "is listed twice" }
  !bad && $2 !~ /^(flash-next|35b-a3b|27b|loom)$/ { bad = "has an unknown family" }
  !bad && $2 == "loom" && ($6 != "model.json" || $3 == "Peonist") { bad = "is a Loom program, whose file must be model.json (a third party\047s package)" }
  !bad && $3 == "Peonist" && $4 !~ /^(peonist-ai\/|-$|27b$|35b-a3b$)/ { bad = "says Peonist for another repository" }
  !bad && $3 != "Peonist" && ($4 !~ /^[A-Za-z0-9][A-Za-z0-9._-]*\/[A-Za-z0-9][A-Za-z0-9._-]*$/ || $5 !~ /^[0-9a-f]{40}$/) { bad = "needs a repository and an exact commit" }
  !bad && $4 ~ /\// && $5 !~ /^([0-9a-f]{40}|weights)$/ { bad = "needs an exact commit" }
  !bad && $4 ~ /\// && $2 != "loom" && $6 !~ /^([A-Za-z0-9][A-Za-z0-9._-]*\/)?[A-Za-z0-9._-]+\.hgn$/ { bad = "names no .hgn checkpoint file (at the top or one folder down)" }
  !bad && $6 ~ /^(tokenizer|tokenizer-compat|adapters|[^\/]*\.hgn)\// { bad = "keeps its checkpoint in a folder the pull refuses (tokenizer, tokenizer-compat, adapters, *.hgn)" }
  !bad && $1 == "official" && $4 != "-" { bad = "official must be the fetch own one (-)" }
  !bad && $8 !~ /^(open|gated)$/ { bad = "has an unknown access" }
  !bad && $9 !~ /^[0-9]+(\.[0-9])?$/ { bad = "has an odd size" }
  !bad && ($7 == "" || $10 == "" || $10 ~ /[\x00-\x1f]/) { bad = "lacks a licence or a description" }
  bad { print "flash-catalog line " NR " (" $1 ") " bad; err = 1 }
  END { exit err }' files/usr/share/halogen/flash-catalog || { echo "files/usr/share/halogen/flash-catalog is malformed" >&2; exit 1; }
# Its file hashes (flash-catalog.sums, scripts/flash-catalog-sums.sh): four fields, a sha256 or a
# git blob id, only listed names, and every name a pull takes by commit has its checkpoint there
# and the commit they were taken at.
# Each name's hashes were taken at the list's commit (weights: versions.env's weights revision).
# shellcheck source=/dev/null
wrev="$(. ./versions.env && echo "$HALOGEN_WEIGHTS_REVISION")"
awk -F '\t' -v wrev="$wrev" '
  FILENAME == ARGV[1] { if (!/^#/ && NF == 10 && $4 ~ /\//) { pulled[$1] = $6; rev[$1] = ($5 == "weights" ? wrev : $5) } next }
  /^#/ || /^$/ { next }
  { bad = "" }
  NF != 4 { bad = "has " NF " fields, not 4" }
  !bad && !($1 in pulled) { bad = "names a checkpoint the list doesn\047t pull by commit" }
  !bad && $2 == "@commit" { if ($3 != rev[$1] || $4 != "-") bad = "was hashed at " $3 ", not the list\047s commit " rev[$1]; else if (at[$1]++) bad = "has two commits"; if (!bad) next }
  !bad && ($2 !~ /^[A-Za-z0-9._-]+(\/[A-Za-z0-9._-]+)*$/ || ("/" $2 "/") ~ /\/\.\.\//) { bad = "has an odd path" }
  !bad && !(($3 ~ /^[0-9a-f]{64}$/ && $4 == "-") || ($3 == "-" && $4 ~ /^[0-9a-f]{40}$/)) { bad = "has an odd hash" }
  !bad && seen[$1 "\t" $2]++ { bad = "is there twice" }
  bad { print "flash-catalog.sums line " FNR " (" $1 " " $2 ") " bad; err = 1; next }
  $2 == pulled[$1] { has[$1] = 1 }
  END { for (n in pulled) { if (!(n in has)) { print "flash-catalog.sums has no hash for " n "\047s checkpoint"; err = 1 }
          if (!(n in at)) { print "flash-catalog.sums has no @commit line for " n; err = 1 } } exit err }' \
  files/usr/share/halogen/flash-catalog files/usr/share/halogen/flash-catalog.sums \
  || { echo "files/usr/share/halogen/flash-catalog.sums doesn't match the list" >&2; exit 1; }
# Halogen's preview models (preview-catalog): nine fields, plain unique names, inkling or flint,
# a repository and an exact commit each; preview-catalog.sums: five fields, every listed name with
# its @commit line at the list's commit, a hash and a size for every file, and the main weights
# (Inkling's checkpoint, Flint's shards) listed.
awk -F '\t' '
  /^#/ || /^$/ { next }
  { bad = "" }
  NF != 9 { bad = "has " NF " fields, not 9" }
  !bad && $0 ~ /[^\t -~]/ { bad = "has a character that is not printable ASCII" }
  !bad && $1 !~ /^[A-Za-z0-9][A-Za-z0-9._-]*$/ { bad = "has an odd name" }
  !bad && seen[$1]++ { bad = "is listed twice" }
  !bad && $2 !~ /^(inkling|flint)$/ { bad = "has an unknown model" }
  !bad && ($4 !~ /^[A-Za-z0-9][A-Za-z0-9._-]*\/[A-Za-z0-9][A-Za-z0-9._-]*$/ || $5 !~ /^[0-9a-f]{40}$/) { bad = "needs a repository and an exact commit" }
  !bad && $7 !~ /^(open|gated)$/ { bad = "has an unknown access" }
  !bad && $8 !~ /^[0-9]+(\.[0-9])?$/ { bad = "has an odd size" }
  !bad && ($3 == "" || $6 !~ /^[a-z0-9][a-z0-9.-]*$/ || $9 == "") { bad = "lacks an author, a licence or a description" }
  bad { print "preview-catalog line " NR " (" $1 ") " bad; err = 1 }
  END { exit err }' files/usr/share/halogen/preview-catalog || { echo "files/usr/share/halogen/preview-catalog is malformed" >&2; exit 1; }
awk -F '\t' '
  FILENAME == ARGV[1] { if (!/^#/ && NF == 9) { rev[$1] = $5; model[$1] = $2 } next }
  /^#/ || /^$/ { next }
  { bad = "" }
  NF != 5 { bad = "has " NF " fields, not 5" }
  !bad && !($1 in rev) { bad = "names a preview the list doesn\047t have" }
  !bad && $2 == "@commit" { if ($3 != rev[$1] || $4 != "-" || $5 != "-") bad = "was hashed at " $3 ", not the list\047s commit " rev[$1]; else if (at[$1]++) bad = "has two commits"; if (!bad) next }
  !bad && $2 !~ /^[A-Za-z0-9._-]+(\/[A-Za-z0-9._-]+)?$/ { bad = "has an odd path" }
  !bad && !($3 ~ /^[0-9a-f]{64}$/ && $4 ~ /^([0-9a-f]{40}|-)$/ || $3 == "-" && $4 ~ /^[0-9a-f]{40}$/) { bad = "has an odd hash" }
  !bad && $5 !~ /^[0-9]+$/ { bad = "has an odd size" }
  !bad && seen[$1 "\t" $2]++ { bad = "is there twice" }
  bad { print "preview-catalog.sums line " FNR " (" $1 " " $2 ") " bad; err = 1; next }
  model[$1] == "inkling" && $2 == "inkling2-mini.hgn" && $3 != "-" { has[$1] = 1 }
  model[$1] == "flint" && $2 ~ /^model-[0-9]+\.safetensors$/ && $3 != "-" { has[$1] = 1 }
  END { for (n in rev) { if (!(n in has)) { print "preview-catalog.sums has no weights for " n; err = 1 }
          if (!(n in at)) { print "preview-catalog.sums has no @commit line for " n; err = 1 } } exit err }' \
  files/usr/share/halogen/preview-catalog files/usr/share/halogen/preview-catalog.sums \
  || { echo "files/usr/share/halogen/preview-catalog.sums doesn't match the list" >&2; exit 1; }
