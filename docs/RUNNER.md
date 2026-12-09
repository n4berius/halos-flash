# The CI runner

The build and test jobs of halOS run on the owner's self-hosted runner (December 2026). The jobs
that hold a secret or a write token run on GitHub's own runners. This page tells you how to set up
the runner, why the jobs are split, and how to move them.

## Which runner each job uses

| Jobs | Where they run | Setting |
|---|---|---|
| `build.yml`: `build and test` for pull requests and other branches | Your runner | `HALOS_RUNNER` |
| `build.yml`: `build and test` for `main`, `linux-next` and `kernel-next` (the runs that publish) | GitHub's runners | `HALOS_PUBLISH_RUNNER` |
| `build.yml`: `push`, `sign`, `publish`; all of `release.yml` and `refresh.yml`; the four update bots | GitHub's runners | `HALOS_TRUSTED_RUNNER` |

- `HALOS_RUNNER` not set: the jobs use a runner with the labels `self-hosted`, `linux` and `x64`.
  GitHub gives these three labels to every Linux x64 self-hosted runner.
- `HALOS_PUBLISH_RUNNER` not set: the runs that publish use `ubuntu-24.04`. They take longer
  there than on your runner, but the images that get signed are then never built on a machine
  where pull request code ran as root. You can point it at a runner that starts clean for every
  job (an ephemeral runner).
- `HALOS_TRUSTED_RUNNER` not set: the jobs use `ubuntu-24.04` (GitHub's runners). They are short,
  and GitHub's standard runners are free for a public repository.
- Pull requests from Dependabot (its `dependabot/` branches, also after someone else pushes to
  one) and pull requests from forks use GitHub's runners. Dependabot's pull requests start without
  your approval, and they bring code from other projects. A fork's pull request can change this
  rule in its own copy of the workflow, so also keep the approval setting below.
- To change a setting, go to **Settings > Secrets and variables > Actions > Variables**. The value
  is JSON: a list of labels such as `["self-hosted","linux","x64","halos"]`, or one name in quotes
  such as `"ubuntu-24.04"`. You do not need a pull request.

### Why the signing jobs stay on GitHub's runners

Every halOS machine trusts the images that halOS's key signs. The `sign` job holds that key. A
self-hosted runner keeps its machine between jobs, and the build jobs run code from pull requests
with `sudo`. Such code could leave a program behind that reads the key during the next `sign` job.
The cleanup step cannot stop this, because the code had root. On GitHub's runners each job gets a
new machine, so nothing from a pull request reaches the key.

The split protects the key, not what it signs. Your runner builds and tests the images that the
`sign` job signs and `publish` moves to `edge`, `linux-next` and `kernel-next`. Code that once ran
on the runner could change a later image before it is signed. So the runs that publish build on
`HALOS_PUBLISH_RUNNER` (GitHub's runners by default), not on your runner (security audit of
#224). Still let only your own code run there (the settings below), and keep nothing else on
that machine. Which channel an image goes to is
taken from the branch in the signing jobs, never from a job on your runner, so the runner can't
move `stable`: releases are built on GitHub's runners only (`release.yml`).

If you think the runner was misused: remove it under **Settings > Actions > Runners** (its
registration files on the machine can stand in for it), install the machine again, and register
a new runner.

If you move these jobs to your runner (`HALOS_TRUSTED_RUNNER`), use a runner that is made new for
every job (`--ephemeral`, in a virtual machine that goes back to a clean copy after each job), and
that never runs pull request jobs.

## Set up the runner machine (one time)

1. Use a machine (or a virtual machine) that does nothing else. CI runs code from this repository
   with `sudo`. Before and after each job it deletes all container images of root and of the
   runner's user.
2. Put it on a network of its own if you can: internet access only, no route to your other
   machines (freyja, TrueNAS, the tang server).
3. Install Fedora (the owner's runner, odin, runs Fedora 45 Server) or Ubuntu 24.04 on it. The
   setup script knows both, and the VM test finds either one's UEFI firmware (`tests/ovmf.sh`).
   The machine needs KVM (hardware virtualization on, and nested virtualization if it is
   itself a virtual machine), at least 8 GiB of free memory for the test VM, and about 150 GiB of
   free disk.
4. Install the runner from **Settings > Actions > Runners > New self-hosted runner** and run it
   as a service (`sudo ./svc.sh install <user>`, then `sudo ./svc.sh start`). Install one runner
   per machine only: two runners on one machine would delete each other's images.
5. Run the setup script once, with the runner's user (the owner of the runner's folder). The
   machine needs no copy of this repository for it:

   ```
   curl -fsSLO https://raw.githubusercontent.com/n4berius/halos-flash/main/scripts/runner-setup.sh
   sudo bash runner-setup.sh "$(stat -c %U /srv/runners/github/actions-runner/run.sh)" /srv/runners/github/actions-runner
   ```

   Change `/srv/runners/github/actions-runner` if the runner is installed somewhere else. On odin
   the runner user's home is `/srv/runners/github`, beside the runner folder. The script also keeps the
   user's runtime folder up (`loginctl enable-linger`), which rootless Podman and skopeo need,
   and names it in the runner's `.env` file. Each job sets it again in its first step
   (`scripts/ci-runner.sh start`), with a registry login file of its own, because the runner
   doesn't always pass `.env` on to jobs.

   It installs the packages (`gh` too), adds the user to the `kvm` group, gives the user `sudo`
   without a password (which keeps `TMPDIR`, see below), gives it sub-IDs for rootless Podman, and on Ubuntu turns off AppArmor's
   profile for `swtpm`.
6. Restart the runner service, so that the user's new group applies.

If a tool is missing, the install test stops in its first steps and names it.

## Move the runner to another folder

Rootless Podman records the folder of its storage (in the runner user's home). If the home
moves, every Podman command of the runner user fails with `database configuration mismatch`, and
the job stops in its first step with that error (`scripts/ci-runner.sh start`). Do these steps on
the runner machine once, after the move. The example uses odin: user `gh-runner` (uid 984), home
`/srv/runners/github`, runner folder `/srv/runners/github/actions-runner`. Run them from `/`.

1. Stop the runner and the user's own services (this also stops Podman's pause process):

   ```
   cd /
   sudo systemctl stop 'actions.runner.*'
   sudo systemctl stop user@984.service
   ```

2. Make sure that the user's home is the new folder. If not, set it:

   ```
   getent passwd gh-runner
   sudo usermod -d /srv/runners/github gh-runner
   ```

3. Make sure that the runner service starts the runner from the new folder:

   ```
   systemctl cat 'actions.runner.*' | grep -E 'ExecStart|WorkingDirectory'
   ```

   If it shows the old folder, install the service again from the new folder:

   ```
   cd /srv/runners/github/actions-runner
   sudo ./svc.sh uninstall
   sudo ./svc.sh install gh-runner
   cd /
   ```

4. Find the old folder in the runner's own files, and correct each line that names it:

   ```
   sudo grep -n /srv/runner/ /srv/runners/github/actions-runner/{.env,.path,.runner}
   ```

5. Delete the user's old Podman storage. CI keeps nothing there between jobs, so nothing is lost.
   Root must delete it, because some files belong to the user's sub-IDs:

   ```
   sudo rm -rf /srv/runners/github/.local/share/containers
   ```

6. SELinux: look for local file labels of the old folder. If the first command shows rules for
   `/srv/runner`, give the new folder the same labels. Then label the new folder again:

   ```
   sudo semanage fcontext -l -C | grep /srv/runner
   sudo semanage fcontext -a -e /srv/runner /srv/runners/github   # only if rules were shown
   sudo restorecon -Rv /srv/runners/github
   ls -Z /srv/runners/github/actions-runner/runsvc.sh
   ```

   systemd must be able to start `runsvc.sh`. If its label is `user_home_t` (for example because
   a rule makes `/srv/runners/github` equal to `/home`), the service does not start, and the jobs
   stay in the queue with no runner. Give the file the label `bin_t`. Write the path as SELinux
   sees it: on odin, `/srv/runners/github` is equal to `/home`, so the rule names
   `/home/actions-runner/runsvc.sh`:

   ```
   sudo semanage fcontext -a -t bin_t '/home/actions-runner/runsvc\.sh'
   sudo restorecon -v /srv/runners/github/actions-runner/runsvc.sh
   ```

7. Start the user's services, run the setup script again with the new folder, and start the runner:

   ```
   sudo systemctl start user@984.service
   curl -fsSL -o /tmp/runner-setup.sh https://raw.githubusercontent.com/n4berius/halos-flash/main/scripts/runner-setup.sh
   sudo bash /tmp/runner-setup.sh gh-runner /srv/runners/github/actions-runner
   sudo systemctl start 'actions.runner.*'
   ```

8. Check that rootless Podman works. It must print a folder under the new home:

   ```
   sudo -u gh-runner env -C / XDG_RUNTIME_DIR=/run/user/984 podman info --format '{{.Store.GraphRoot}}'
   sudo ausearch -m avc -ts recent
   ```

   Then start the failed job again (**Re-run failed jobs**).

## What each job does on the runner

- A job on a self-hosted runner installs nothing and deletes nothing on the machine
  (`scripts/ci-runner.sh`). It only checks the setup.
- The job cleans the runner right after its checkout (**Clean the runner before
  starting**), and every job cleans it as its last step (**Clean up the runner**). The cleanup
  stops background steps that are still running, logs out of the registry, deletes the images,
  containers and build caches, and gives files that root made back to the runner's user. The Go
  tests keep their caches in the job's temporary folder.
- Large temporary files (Podman's and skopeo's image copies, build caches) go to a folder in
  the job's own temporary folder, on the runner's disk, not to `/var/tmp`. On odin `/var/tmp` is
  a volume of 8 GB, too small for several builds at once. The first step sets `TMPDIR` for the
  job, and the runner deletes the folder after the job. `sudo` must keep `TMPDIR`, so that root's
  builds use the folder too. If it doesn't, the first step shows a warning that tells you to
  run `runner-setup.sh` again. A runner set up before December 2026 needs that once.
- The cleanup keeps the machine tidy. It is not a security wall: code with root can change
  anything on the machine.
- `build and test` is one job, so one runner is enough. Two runs (for example two pull requests)
  wait for each other. To run them side by side, add runners on other machines.

## Security settings to check

- **Settings > Actions > General > Approval for running fork pull request workflows from
  contributors:** set **Require approval for all external contributors**. GitHub's default only
  asks for first-time contributors. Read every changed file before you approve: a pull request
  can change the workflow files too.
- **Settings > Environments > signing:** the deployment branches must be only `main`,
  `linux-next`, `kernel-next` and tags `v*`.
- Protect `linux-next` and `kernel-next` with a ruleset (no deletion, no force-push), like `main`.
  A push to either branch signs and publishes its channel.
- GitHub's advice on self-hosted runners and public repositories:
  [Security hardening for GitHub Actions](https://docs.github.com/en/actions/security-for-github-actions/security-guides/security-hardening-for-github-actions#hardening-for-self-hosted-runners).
