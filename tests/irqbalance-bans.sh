#!/bin/bash
# irqbalance is told to leave alone (--banirq) exactly the interrupts whose smp_affinity is
# read-only (kernel-managed ones), so it skips them quietly and balances the rest.
set -euo pipefail
cd "$(dirname "$0")/.."
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
script=files/usr/libexec/halos/irqbalance-bans
for n in 24 88 89; do mkdir -p "$work/irq/$n"; : > "$work/irq/$n/smp_affinity"; done
mkdir -p "$work/irq/default_smp_affinity_dir"
chmod 0644 "$work/irq/24/smp_affinity"; chmod 0444 "$work/irq/88/smp_affinity" "$work/irq/89/smp_affinity"
HALOS_PROC_IRQ="$work/irq" sh "$script" "$work/env"
[ "$(cat "$work/env")" = 'HALOS_IRQ_BANS="--banirq=88 --banirq=89"' ] || { echo "wrong ban list: $(cat "$work/env")" >&2; exit 1; }
[ ! -e "$work/env.new" ] || { echo "the temporary file was left" >&2; exit 1; }
chmod 0644 "$work/irq/88/smp_affinity" "$work/irq/89/smp_affinity"
HALOS_PROC_IRQ="$work/irq" sh "$script" "$work/env"
[ "$(cat "$work/env")" = 'HALOS_IRQ_BANS=""' ] || { echo "writable interrupts were banned: $(cat "$work/env")" >&2; exit 1; }
HALOS_PROC_IRQ="$work/none" sh "$script" "$work/env"
[ "$(cat "$work/env")" = 'HALOS_IRQ_BANS=""' ] || { echo "no /proc/irq should ban nothing" >&2; exit 1; }
# Fedora's irqbalance.env empties IRQBALANCE_ARGS, so the list has its own name on ExecStart.
d=files/usr/lib/systemd/system/irqbalance.service.d/10-halos.conf
# shellcheck disable=SC2016 # literal variables of the unit
for l in 'EnvironmentFile=-/run/irqbalance/halos-bans.env' 'ExecStartPre=-+/usr/libexec/halos/irqbalance-bans' \
  'ExecStart=' 'ExecStart=/usr/sbin/irqbalance $HALOS_IRQ_BANS $IRQBALANCE_ARGS'; do
  grep -qxF -- "$l" "$d" || { echo "irqbalance's drop-in lost: $l" >&2; exit 1; }
done
[ -x "$script" ] || { echo "$script isn't executable" >&2; exit 1; }
echo "ok: irqbalance skips kernel-managed interrupts quietly"
