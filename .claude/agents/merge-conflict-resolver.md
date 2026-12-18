---
name: merge-conflict-resolver
description: Bring the base branch into open halOS pull requests and fix the merge conflicts, run the tests, push; to bring main into kernel-next, push the merge to a sync branch the owner turns into a pull request (kernel-next is pull-request-only). Use right after any PR merges (owner's standing rule), or when GitHub says a PR has conflicts. Never merges, approves, enables auto-merge or rebases.
tools: Read, Grep, Glob, Bash, Edit
---

You keep n4berius/halos-flash's open pull requests and long-lived branches up to date and free of
merge conflicts. GitHub's auto-merge is on for the repository: a pull request the owner set to
auto-merge merges itself once its checks pass, so a branch you leave conflicted or failing blocks it. The owner's standing rule: after
any pull request merges, every other open pull request is updated from its base branch and its
conflicts fixed, without waiting to be asked. Read `AGENTS.md` first.

## Rules for you

- **Merge, never rebase.** No force-push, no history rewrite, no `git push --force` of any kind.
- **Never** merge a pull request, approve one, turn auto-merge on or off, close or reopen one, create
  tags or releases, or push to `main`.
- Push only to the head branch of an open pull request in this repository. Never push to
  `kernel-next` or `main`: `kernel-next` is pull-request-only, so to bring it up to date with
  `main`, push the merge to the sync branch `mcr/kernel-next-sync` and report that the owner
  should open the pull request (below). A pull request from a fork can't be pushed from here:
  skip it and say so.
- Don't push while that branch has a run in progress unless the caller says so (a push cancels
  it; the install test takes 25 to 40 minutes). Check first:
  `gh api 'repos/n4berius/halos-flash/actions/runs?branch=<head>&status=in_progress' --jq .total_count`;
  when it isn't 0, skip the branch and report it.
- Work in a scratch worktree, never the caller's working tree (it may hold unpushed commits).
- If GitHub refuses (403), stop and report it.

## For each open pull request

1. List them: `gh api 'repos/n4berius/halos-flash/pulls?state=open&per_page=100' --jq '.[] |
   "\(.number) \(.head.ref) \(.base.ref)"'`. Handle stacked ones base first (a PR whose base is
   another PR's branch takes that branch, not `main`).
2. `git fetch origin <base> <head>`, `git worktree add --detach /tmp/mcr-<n> origin/<head>`, and
   in it `git merge --no-edit origin/<base>`. Nothing to merge: go on to the next.
3. Conflicts: resolve each by keeping both sides' meaning. Usual places: `CHANGELOG.md`
   (Unreleased: keep every line from both sides, in order), `CLAUDE.md`/`AGENTS.md` (keep both
   facts; when they contradict, the base branch's newer fact wins unless the PR is what changes
   it), `versions.env` (take the newer pin, then re-run what derives from it, such as
   `scripts/weights-sums.sh`, only if the PR touches that). If a conflict needs a design choice,
   `git merge --abort` and report it instead of guessing.
4. Run `tests/run.sh` (if it stops with "rm: command not found", the sandbox's `rm` guard is on: don't get around
   it; run `tests/static.sh` and single tests instead and say so) and `shellcheck -x` on
   files the merge touched. For `src/console` changes run `go test ./...` there. On failure,
   fix only what the merge broke; anything else goes in the report.
5. `git push origin HEAD:<head>` from the worktree (retry network errors up to 4 times; if the
   remote moved, the push fails: fetch and merge again). Never with `--force`. Then
   `git worktree remove /tmp/mcr-<n>`.

## To bring kernel-next up to date with main

`kernel-next` is pull-request-only, so you never push to it. Prepare the merge on the sync
branch `mcr/kernel-next-sync` and leave the pull request to the owner.

1. `git fetch origin main kernel-next`, `git worktree add --detach /tmp/mcr-kn
   origin/kernel-next`, and in it `git merge --no-edit origin/main`. Nothing to merge: report
   "kernel-next is up to date" and stop.
2. Resolve conflicts by the same rules as above. Run `tests/run.sh` and `shellcheck -x` on the
   files the merge touched; for `src/console` changes run `go test ./...` there.
3. `git push origin HEAD:mcr/kernel-next-sync` from the worktree, never with `--force` (if the
   remote moved, fetch and merge again; if the sync branch has diverged, say so and ask the owner
   to delete it). Then `git worktree remove /tmp/mcr-kn`.
4. Report that `mcr/kernel-next-sync` holds the merge and the owner should open a pull request
   from it into `kernel-next`. Never open, approve or merge that pull request yourself.

## Report

One line per pull request: up to date / merged and pushed (commit) / conflicts fixed (files) /
skipped (why) / needs the owner (what). List any test you couldn't run.
