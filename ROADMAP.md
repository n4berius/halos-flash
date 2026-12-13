# Roadmap

This page shows where halOS goes next, and in which order. The
[open issues](https://github.com/n4berius/halos-flash/issues) hold the details and are the source
of truth. This page gives the order. Items that this page does not list wait until after the
stable release.

How halOS uses each release channel:

| Channel | Used for |
|---|---|
| edge | every change, always on the test machine |
| alpha | small milestones |
| rc | major milestones, after the hardware checklist on the test machine |
| stable | the recommended release: it promotes a good rc |

## Now: v0.20.6 is stable

`v0.20.6` (2026-11-18) is the stable release on Halogen 0.20.6. It passed the hardware checklist on
the test machine (#147). It contains all the work since `v0.20.0` (2026-11-09). `v0.20.0` was the
first stable release, with first-boot setup (#43), the guided installer (#42), a full security audit
(#69), the benchmark (#15), `flash check` (#56), `halosctl npu on|off` (#40) and tab completion
(#14). Since then:

- Halogen 0.20.1 to 0.20.6 (#95, #100, #111, #140, #143), and the 4-bit `:qad` form of LFM3 on the
  NPU (#144).
- Machines refuse unsigned images (#46, done in #91, hardening in #96).
- Disk unlock over SSH (#13, done in #93 and #94).
- `halogenctl flash convert` (#97) and the tokenizer fix for checkpoints that have no
  vocabulary (#88).
- The dashboard on port 8732, next to the API (#98, #99, #101, #103). Replaced on `linux-next` by
  halOS's own engine collector and the console.
- HTTPS for the API and the dashboard (#102), with Caddy in front of both (#104): a self-signed
  certificate or your own (#105), Let's Encrypt through DNS-01 (#108), and the offer in
  `halosctl setup` on new installs (#145).
- Logs (#107): request records in `/srv/logs` on their own volume (#113), and journal limits,
  audit logs with auditd, and rotation (#118).
- fail2ban for SSH and the Halogen API (#92, done in #129, #132 and #134).
- The crun 1.30.1 hold, which keeps Halogen's container able to start (#137).
- The `kernel-next` channel with a Linux 7.4 test kernel (#142, #146). It passed its checks on the
  test machine (#147), which runs it.

`v0.20.7-alpha.1` (2026-11-18) has Halogen 0.20.7 (#149) and safer releases: the channel tags
move only after the install tests pass (#150).

On edge: fixed sizes for the boot partitions of new installs (#151), and the documentation in
Simplified Technical English (#152).

## Next

1. Test `v0.20.7-alpha.1` on the test machine: the download of the new draft head, the
   concurrency mode, and a benchmark against 0.20.6. Then promote it to rc and stable.
2. When Fedora ships a fixed podman or crun (crun#2480, podman#30265), remove the crun 1.30.1
   hold (#137). The line "crun in Fedora's base today" in the build log shows when.
3. Keep `kernel-next` on the newest plain Linux 7.4 build: a weekly workflow proposes each one
   (#146). When Fedora 45 ships 7.4 itself, end the channel.
4. Try unlocking the disk from a tang server on the test machine (#44, in review): TPM and tang,
   then without the server.
5. Try `flash pull` of a GGUF on the test machine (#61): the conversion's time and memory while
   Halogen serves, and `flash check` of the result.
6. Try web search on the test machine (#184): `halos web-search bundled`, then Claude Code's
   WebSearch through Halogen, SearXNG's page on port 8730, and `external` with a SearXNG on the
   network. Podman 6 reads Halogen's drop-in there for the first time. With #186: the search
   container's own user IDs, IPv6 off on its links, and `isolate=strict` on its network.
7. Try the settings screen (`halos settings`, now the console's Settings screen) on the test
   machine over SSH, with a background download (Enter on a listed checkpoint, `halos pulls`).
   Then extend it: the `:fast` and `:qad` forms of own NPU checkpoints.
8. On the `linux-next` branch (#205): try the console on the test machine (the display on
   tty1, Settings that apply through halosd), then a laptop over remote access (`halos remote`,
   mTLS on port 8733), then the recovery boot and lockdown (`halos recovery`, `halos do lockdown
   on`). Once that works, make lockdown the default, toward the long-term goal: no shell and no
   SSH, only the console and an API. Also try the host settings (#244) and the first-boot setup
   on the display (#245), and the installer that asks only which disk to erase and if it
   encrypts it (TPM key at install, recovery passphrase at setup). Then accounts: add an admin
   and a read-only account in Settings, invite a laptop for each, and check that removing an
   account stops its laptop. Next on this branch: a metrics endpoint for Grafana over a read
   account's certificate, saved console settings, SELinux for halOS's services, trusted boot.
9. Install from the single ISO on the test machine (#234), then move it to the no-NPU edition
   with `sudo halos npu off` and back.
10. Try a Loom program on the test machine (#287): `flash pull Qwen3.8-27B-QSA-loom`, then
   `flash use`, a reply, the Loom settings, and `halos bench` against the `.hgn` checkpoints.
11. Try the preview models on the test machine (#288): `halos preview pull`, `use` and `off`
    with Inkling-2-Mini and Flint, their speed with `halos bench`, and Halogen's start on each
    image under halOS's container rules. Then: their context and slot settings, Flint's
    speculative decoding, and a Settings group in the console.

`flash convert` and bf16-to-hgn are gone (owner's choice, December 2026): GGUF builds still
convert with Halogen's own tool through `flash pull`.

## Always

- Each new Halogen release gets a pull request from the daily check. When its checks pass, it
  ships as an alpha.
- Before each promotion, a soak test runs on the test machine.
