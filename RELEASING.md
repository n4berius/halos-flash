# Releasing

## Channels

A Git tag starts a release. The tag must be on `main`. It must also match `HALOGEN_VERSION` in
`versions.env`.

| Channel | Git tag | Image tag | Meaning | GitHub release |
|---|---|---|---|---|
| Edge | None, every push to `main` | `edge` | Newest build, for tests | None |
| Kernel next | None, every push to the `kernel-next` branch | `kernel-next` | `main` with a test kernel (a Linux 7.4 release candidate from Fedora 46) in place of the Fedora 45 kernel | None |
| Linux next | None, every push to the `linux-next` branch | `linux-next` | Larger work (such as the console) before it goes into `main`. It can break | None |
| Alpha | `v0.20.7-2-alpha` | `0.20.7-2-alpha`, `alpha` | Builds and installs in a VM. Not proven on hardware | Pre-release |
| Stable | `v0.20.7-2-stable` | `0.20.7-2-stable`, `0.20.7`, `stable`, `latest` | Recommended | Release |

For the other edition, add `-no-npu` to an image tag, for example `0.20.7-2-alpha-no-npu`.

### Release names

A release name has three parts: `<Halogen version>-<halOS number>-<stage>`. For example,
`v0.20.7-2-alpha` is the second halOS release on Halogen 0.20.7, at the alpha stage.

- The Halogen version comes from `HALOGEN_VERSION` in `versions.env`.
- The halOS number counts halOS's own releases on that Halogen version. Each release takes the
  next number, alpha or stable. The number starts again at 1 with each new Halogen version.
- The stage is `alpha` or `stable`.

The order of releases is: Halogen version, then halOS number, then stage. So `v0.20.7-2-alpha` is
newer than `v0.20.7-1-stable`, and `v0.20.7-3-stable` is newer than both.

Each release builds `main` as it is at that time. The workflows do not promote a release (build an
older release again under a more stable name) since December 2026 (#207). To make a stable
release of what you tested as an alpha, release stable while `main` is still at that commit.

Releases from before November 2026 have the old names (`v0.20.7-alpha.3`, `v0.20.7-rc.1`,
`v0.20.7`, `v0.20.7-r2`). They stay as they are. Each new name is newer than all old names of the
same Halogen version. So the first new release (`v0.20.7-1-alpha`) moves the `alpha` channel past
`v0.20.7`. Machines follow channel tags, so no machine must do anything. An old stable release
has no own exact image tag: its image tag is the plain version (`0.20.7`).

There is no beta step since November 2026 and no RC step since December 2026 (#207). Old beta and
RC releases stay as they were. The `beta` and `rc` channel tags move with every stable release. So
a machine that still follows `beta` or `rc` gets the stable releases.

`0.20.7` and the channel tags move. The workflows never rebuild `0.20.7-2-alpha`, `0.20.7-2-stable`
and other exact tags. Each Monday, a workflow rebuilds the newest *published* stable release with Fedora
updates. A stable tag whose release run failed has no release, so the workflow never rebuilds it.

Each channel points to the newest release that is at least that stable. A stable release also
moves `rc`, `beta` and `alpha`. A channel does not move when
it already has a newer release. So a machine on `alpha` gets a stable release when that release
is newer than the newest alpha. A channel never moves backwards: if you run an old release
again, it moves no channel. `scripts/channels.sh` calculates this from the git tags, for the
release and for the Monday rebuild.

To pick a channel on a machine, run `sudo halosctl switch alpha|release|edge|kernel-next|linux-next`.
Then `sudo halosctl upgrade` gets the newest release of that channel.

`edge`, `kernel-next` and `linux-next` each come from their own branch: `main`, `kernel-next` and
`linux-next`. The two long-lived branches take the changes of `main` regularly (a merge). An image
moves its channel only after its install test in a VM passes and its signatures are checked.

The `kernel-next` branch builds `main`'s code with the kernel that `versions.env` pins (`KERNEL_NEXT_*`) in place of the Fedora 45 kernel. These are
exact Fedora packages. The build checks their sha256 and Fedora's signature. It also checks the
kernel's Secure Boot signature against the image's own shim. Releases never use `kernel-next`. It
is for tests of a newer kernel on the test machine. To go back, run `sudo halosctl
switch edge`. `rollback` also goes back, before any upgrade on `kernel-next`.

The kernel-next update workflow runs every Tuesday. When Fedora has a newer plain build, the
workflow opens a pull request into the `kernel-next` branch. A plain build is the build of a
release candidate or a final release, never a debug snapshot. When you merge the pull request, the
channel moves.

## Cut a release

On GitHub, open **Actions > Release > Run workflow**. Keep the branch as `main`. Pick what to
release. Then choose **Run workflow**. You never type a tag: the workflow takes the next number.

| Pick | What it does | Example |
|---|---|---|
| `alpha` | Builds `main` with the next halOS number, as a test release | `v0.20.7-3-alpha` after `v0.20.7-2-stable` |
| `stable` | Builds `main` with the next halOS number, as the recommended release | `v0.20.7-4-stable` after `v0.20.7-3-alpha` |

A new release is always newer than all releases before it. If a release would move no channel,
the workflow stops at once and tells you why.

A tag whose run failed has no release. The next run never uses its number again: it takes the
next number. Do not use **Draft a new release**, because the workflow makes the release itself.

You can also push a tag manually from your own computer:

```bash
git checkout main && git pull
git tag v0.20.7-3-alpha
git push origin v0.20.7-3-alpha
```

In the two cases, the workflow does these steps:

- It runs checks and builds the two images.
- It pushes the exact image tags (for example `0.20.7-3-alpha`) before the ISO tests, because the
  tests install them.
- It builds one ISO, which installs the NPU edition, and runs a full VM install of it. The
  edition without NPU is a setting after the installation (`sudo halosctl npu off`), so it has no
  ISO of its own.
- It moves the channel tags (`alpha`, `beta`, `rc`, `stable`, `latest`) of the two editions only
  after the install passes.
  So no machine upgrades to a release that failed it.
- It makes the GitHub release last.

A stable release also moves the plain version tag (`0.20.7`) with the channel tags, after the
install passes. The Monday rebuild and machines pinned to that version follow this tag.

If a release fails, fix the problem on `main` and run the workflow again. It takes the next number.

If you push a tag manually, the workflow builds the commit of that tag. That commit must be on
`main`. If its run fails before the release is made, you can run the workflow again on the same
tag (**Re-run all jobs**): it uses the image that it pushed before, if there is one.

## Signatures

The workflows push edge, the releases and the Monday rebuild. They sign every image twice with
[cosign](https://docs.sigstore.dev/cosign/) (`scripts/sign-image.sh`). The job then checks the two
signatures. If a signature is missing, the job fails.

- **Keyless:** GitHub confirms that this repository's `build.yml`, `release.yml` or `refresh.yml`
  made the image. Sigstore's public transparency log records the repository, the workflow and the
  image digest, and nothing else.
- **With halOS's own key:** machines check this signature. Fedora's image checks can't identify
  GitHub's keyless identity, so a key pair does that job. The private key is only in the secrets
  `COSIGN_PRIVATE_KEY` and `COSIGN_PASSWORD` of the `signing` environment, and in the owner's
  password manager. Only `main` and `v*` tags can use that environment. The public key is
  [`files/etc/pki/containers/halos-flash.pub`](files/etc/pki/containers/halos-flash.pub). Every
  image has it at `/etc/pki/containers/halos-flash.pub`.

**Warning:** Keep a backup of the private key and its password. Machines enforce signatures (#46):
they accept only images signed with the key that they already have.

To change the key, you need a bridge release. Sign it with **both** the old and the new key, and
put the two public keys in it. Machines upgrade to it with the old key. After that, they trust the
new key. If you lose the old key, you cannot make a bridge release. Then you must change the
policy on each machine manually, or reinstall it, to move to a new key.

If the key **leaked**, do not make a bridge release: an attacker can forge a release signed with
that key. Make a new key pair. Replace the two secrets at the same time. Put the new public key
in the image. Before the next upgrade, put the new public key in place on each machine manually:
`sudo cp halos-flash.pub /etc/pki/containers/halos-flash.pub`. Then run `sudo halosctl upgrade`.

To check an image yourself with the key, install cosign, then run:

```bash
cosign verify --key files/etc/pki/containers/halos-flash.pub ghcr.io/n4berius/halos-flash:stable
```

Or keyless:

```bash
cosign verify ghcr.io/n4berius/halos-flash:stable \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity-regexp '^https://github\.com/n4berius/halos-flash/\.github/workflows/(build|release|refresh)\.yml@refs/(heads/main|tags/v.+)$'
```

Machines check the key's signature at every update. [Signed images](docs/GUIDE.md#signed-images)
explains this for owners.

## Move to a new Halogen version

Every morning, the **Halogen update** workflow looks for a newer
[halogen-flash-server](https://github.com/peonist-ai/halogen-flash-server/releases) release.
When it finds one, it opens a pull request with the name "Move to Halogen x.y.z". The pull
request does these things:

- It updates `HALOGEN_VERSION`, `HALOGEN_DIGEST`, `HALOGEN_SOURCE_COMMIT` and the three hashes
  in `versions.env`.
- It makes the option lists again from the new `docs/FLAGS.md`, and names each added or removed
  setting.
- It copies in upstream's release notes.
- It starts the image build and the VM install test on its branch.

It also moves `HALOGEN_27B_REVISION` (the Qwen3.8-27B that `flash pull 27b` downloads) to the
newest commit of `HALOGEN_27B_REPO`, and writes `HALOGEN_27B_SHA256` again with
`scripts/pin-model.sh 27B`. It does the same for `HALOGEN_35B_REVISION` and `HALOGEN_35B_SHA256`
(the Qwen4-35B-A3B that `flash pull 35b-a3b` downloads) with `scripts/pin-model.sh 35B`. Its
description says whether each pin moved. To move one by hand, run `scripts/pin-model.sh 27B` (or
`scripts/pin-model.sh 27B <commit>`; `35B` for the other).

It does not change `HALOGEN_WEIGHTS_REVISION`. If the notes say that the Flash checkpoints
changed, change it manually. To ask for a version now, open **Actions > Halogen update > Run
workflow**. You can give a version, for example `0.20.7`. If you close its pull request without a
merge, delete its `halogen-update/x.y.z` branch. Then the workflow can open the pull request again.

Then:

1. Read the notes for host, NPU and setting changes that need work here. Push that work to the
   same branch.
2. When the builds and install tests pass, merge the pull request. Then start again at alpha.

The workflow needs the setting **Settings > Actions > General > Workflow permissions > Allow
GitHub Actions to create and approve pull requests**. Turn it on. The workflow never approves or
merges anything.

To do this manually, clone halogen-flash-server. Then run
`scripts/halogen-update.sh path/to/clone pr-body.md [version]`.

## Branch protection

The rules are in `.github/rulesets/`. To apply them, go to **Settings > Rules > Rulesets**.
Choose **New ruleset > Import a ruleset**. Pick a file. Then choose **Create**. Do this once for
each file.

| File | What it does |
|---|---|
| `protect-main.json` | Changes go through a pull request with passing builds of the two editions. No force-pushes, and nobody can delete `main` |
| `protect-release-tags.json` | Only an admin can move or delete release tags |

In an emergency, the repository owner can still bypass the two rules. The rules require no
approval, because GitHub does not let you approve your own pull request. The ISO install test is
not a required check, because it runs only when some files change. Before you merge a change to
the image or the installer, look at the result of that test.
