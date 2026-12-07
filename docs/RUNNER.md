# The CI runner

Every GitHub Actions job of halOS runs on the owner's self-hosted runner (December 2026). This
page tells you how to set up that runner and how to send the jobs somewhere else.

## Which runner the jobs use

Each job has `runs-on: ${{ fromJSON(vars.HALOS_RUNNER || '["self-hosted","linux","x64"]') }}`.

- When the repository variable `HALOS_RUNNER` is not set, the jobs use a runner with the labels
  `self-hosted`, `linux` and `x64`. GitHub gives these three labels to every Linux x64
  self-hosted runner by default.
- To use other labels, set `HALOS_RUNNER` to a JSON list, for example
  `["self-hosted","linux","x64","halos"]`. Go to **Settings > Secrets and variables > Actions >
  Variables**.
- To go back to GitHub's own runners, set `HALOS_RUNNER` to `"ubuntu-24.04"` (with the quotes).
  You do not need a pull request for this.

## Set up the runner machine (one time)

1. Use a machine (or a virtual machine) that does nothing else. CI runs code from this repository
   with `sudo`, and after each job it deletes all container images of root and of the runner's
   user.
2. Install Ubuntu 24.04 on it. The tests expect the same system as GitHub's `ubuntu-24.04`
   runners. The machine needs KVM (hardware virtualization on, and nested virtualization if it is
   itself a virtual machine), at least 8 GiB of free memory for the test VM, and about 150 GiB of
   free disk.
3. Install the runner from **Settings > Actions > Runners > New self-hosted runner** and run it
   as a service (`sudo ./svc.sh install <user>`, then `sudo ./svc.sh start`).
4. From a copy of this repository, run the setup script once, with the runner's user:

   ```
   sudo scripts/runner-setup.sh <runner-user>
   ```

   It installs the packages, adds the user to the `kvm` group, gives the user `sudo` without a
   password, gives it sub-IDs for rootless Podman, and turns off Ubuntu's AppArmor profile for
   `swtpm`.
5. Restart the runner service, so that the user's new group applies.

If a package is missing, the install test stops at its first step and names the package.

## What each job does on the runner

- A job on a self-hosted runner installs nothing and deletes nothing on the machine
  (`scripts/ci-runner.sh`). It only checks the setup.
- The last step of every job (**Clean up the runner**) logs out of the registry, deletes the
  images and containers that the job made, and gives files that root made back to the runner's
  user. So no run reuses what an earlier run left (no cross-run caches, #122).
- One runner runs one job at a time. The jobs of a run that GitHub runs side by side wait for each
  other, so a full run with the install tests takes longer than on GitHub's runners. To make runs
  faster, add more runners on other machines.

## Security

The repository is public. A pull request from another person's fork could run code on your
runner. Keep **Settings > Actions > General > Fork pull request workflows from outside
collaborators** at **Require approval for all outside collaborators**, and read the changes before
you approve a run.
