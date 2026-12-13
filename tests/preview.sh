#!/bin/bash
# Halogen's preview models (sudo halos preview): render-config serves one only with its drop-in,
# its choice, this release's image and weights that passed preview-pull's check, and then passes
# only the API's own settings from halogen.env.
set -euo pipefail
repo="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
export XDG_RUNTIME_DIR="$work/run" HALOGEN_CONFIG_FILE="$work/config"
export HALOGEN_FLASH_FILE="$work/flash-checkpoint" HALOGEN_MODELS_DIR="$work/models"
export HALOGEN_RECORDS_DROPIN="$work/20-records.conf"
printf 'MemTotal:       131072000 kB\n' > "$work/meminfo"; export HALOGEN_MEMINFO="$work/meminfo"
export HALOGEN_ALLOWED_FILE="$repo/variants/npu/usr/share/halogen/options.allowed"
# render-config reads fixed paths; the test runs a copy that reads this folder's files.
sed -e "s|^api_key_off=/etc/halos/api-key-off$|api_key_off=$work/api-key-off|" \
  -e "s|^search_dropin=/etc/containers/systemd/users/970/halogen.container.d/30-web-search.conf$|search_dropin=$work/30-web-search.conf|" \
  -e "s|^preview_choice=/etc/halos/preview$|preview_choice=$work/preview|" \
  -e "s|^preview_dropin=/etc/containers/systemd/users/970/halogen.container.d/40-preview.conf$|preview_dropin=$work/40-preview.conf|" \
  -e "s|^preview_release=/usr/share/halogen/release.env$|preview_release=$work/release.env|" \
  -e "s|^preview_catalog=/usr/share/halogen/preview-catalog$|preview_catalog=$repo/files/usr/share/halogen/preview-catalog|" \
  -e "s|^preview_options=/usr/share/halogen/preview-options$|preview_options=$repo/files/usr/share/halogen/preview-options|" \
  "$repo/files/usr/libexec/halogen/render-config" > "$work/render-config"
for want in "preview_choice=$work/preview" "preview_dropin=$work/40-preview.conf" "preview_release=$work/release.env" \
  "preview_catalog=$repo/files/usr/share/halogen/preview-catalog" "preview_options=$repo/files/usr/share/halogen/preview-options"; do
  grep -qxF "$want" "$work/render-config" || { echo "the test couldn't point render-config at $want" >&2; exit 1; }
done
chmod +x "$work/render-config"
render="$work/render-config"
mkdir -p "$work/models/flash/qwen3.8-flash-next"
ink=ghcr.io/peonist-ai/halogen-flash-server@sha256:89fea1e250f06aea605850f8dec2d8673c15e89fb5dc1c2000a70487246c2ea1
fli=ghcr.io/peonist-ai/halogen-flash-server@sha256:51d0bc7e89870d1053f79f26bac22ffb56fd24296817332be2b791abbe4ae6eb
printf 'HALOGEN_INKLING_IMAGE=%s\nHALOGEN_FLINT_IMAGE=%s\n' "$ink" "$fli" > "$work/release.env"
cat > "$work/config" <<'S'
HALOGEN_TEMPERATURE=0.7
HALOGEN_KV_SLOTS=4
HALOGEN_NPU_MODELS=qwen3.5-2b
S
rev() { awk -F'\t' -v n="$1" '$1 == n { print $5 }' "$repo/files/usr/share/halogen/preview-catalog"; }
pulled() { # name model [verified]
  mkdir -p "$work/models/preview/$1"
  printf 'name=%s\nmodel=%s\ncommit=%s\nverified=%s\n' "$1" "$2" "$(rev "$1")" "${3:-pass}" > "$work/models/preview/$1/halos.info"
}
dropin() { printf '[Container]\nImage=%s\n' "$1" > "$work/40-preview.conf"; }
show() { "$render" --show 2> "$work/log"; }
fail() { echo "$1" >&2; cat "$work/log" >&2 2>/dev/null || true; exit 1; }

# Off: no drop-in, regular settings, a choice file alone only warns.
[ "$("$render" --preview)" = off ] || fail "no drop-in didn't read as off"
show > "$work/out"; grep -qx HALOGEN_KV_SLOTS=4 "$work/out" || fail "off changed the regular settings"
echo inkling-2-mini > "$work/preview"
if ! { [ "$("$render" --preview 2> "$work/log")" = off ] && grep -q "isn't switched to it" "$work/log"; }; then fail "a choice without its drop-in wasn't named"; fi

# On, but not downloaded: render-config refuses (Halogen doesn't start on Flash settings).
dropin "$ink"
[ "$("$render" --preview)" = "inkling-2-mini inkling missing" ] || fail "missing weights weren't reported"
if show > /dev/null; then fail "a preview without its weights rendered"; fi
pulled inkling-2-mini inkling fail
[ "$("$render" --preview)" = "inkling-2-mini inkling missing" ] || fail "weights that failed the check counted"
pulled inkling-2-mini inkling
[ "$("$render" --preview)" = "inkling-2-mini inkling ready" ] || fail "checked weights weren't ready"

# Served: its checkpoint, only the API's own settings, no Flash model id, the key kept.
show > "$work/out" || fail "a ready preview didn't render"
grep -qx HALOGEN_CHECKPOINT=/models/preview/inkling-2-mini/inkling2-mini.hgn "$work/out" || fail "Inkling's checkpoint wasn't named"
grep -qx HALOGEN_TEMPERATURE=0.7 "$work/out" || fail "a sampling setting was held back"
if grep -q -e '^HALOGEN_KV_SLOTS=' -e '^HALOGEN_NPU_MODELS=' -e '^HALOGEN_MODEL_ID=' -e '^HALOGEN_CACHE_DIR=' "$work/out"; then
  fail "a Flash-only setting or the Flash model id reached the preview"
fi
grep -q 'wait until sudo halos preview off: HALOGEN_KV_SLOTS HALOGEN_NPU_MODELS' "$work/log" || fail "the held settings weren't named"
grep -qx HALOGEN_API_KEY_FILE=/run/secrets/halogen-api-key "$work/out" || fail "the API key was dropped"

# A third party's Inkling answers to its own name, unless halogen.env names one.
echo Inkling-2-Mini-Unbound-HGN > "$work/preview"; pulled Inkling-2-Mini-Unbound-HGN inkling
show > "$work/out" || fail "a third party's Inkling didn't render"
grep -qx HALOGEN_MODEL_ID=Inkling-2-Mini-Unbound-HGN "$work/out" || fail "a third party's Inkling kept another id"
echo HALOGEN_MODEL_ID=mine >> "$work/config"
show > "$work/out"; grep -qx HALOGEN_MODEL_ID=mine "$work/out" || fail "halogen.env's model id lost"
sed -i '/^HALOGEN_MODEL_ID=/d' "$work/config"

# The drop-in must name this release's image for the chosen model.
dropin "$fli"
if "$render" --preview > /dev/null 2>&1 || show > /dev/null; then fail "Inkling's choice ran with Flint's image"; fi
dropin "ghcr.io/peonist-ai/halogen-flash-server:latest"
if "$render" --preview > /dev/null 2>&1; then fail "an image by tag passed"; fi
echo not-listed > "$work/preview"; dropin "$ink"
if "$render" --preview > /dev/null 2>&1; then fail "a name not in the list passed"; fi
echo '../x' > "$work/preview"
if "$render" --preview > /dev/null 2>&1; then fail "a path passed as a name"; fi

# Flint: its own snapshot folder, and its image never downloads.
echo flint-int4 > "$work/preview"; dropin "$fli"; pulled flint-int4 flint
show > "$work/out" || fail "Flint didn't render"
for want in HALOGEN_SERVE_MODEL=flint HALOGEN_FLINT_CHECKPOINT=/models/preview/flint-int4 HALOGEN_FLINT_DOWNLOAD=0; do
  grep -qx "$want" "$work/out" || fail "Flint lacks $want"
done
if grep -q -e '^HALOGEN_CHECKPOINT=' -e '^HALOGEN_MODEL_ID=' "$work/out"; then fail "Flint got a Flash checkpoint or model id"; fi

# Weights a link points at, or at another commit, don't count.
sed -i 's/^commit=.*/commit=0000/' "$work/models/preview/flint-int4/halos.info"
[ "$("$render" --preview)" = "flint-int4 flint missing" ] || fail "weights at another commit counted"
mv "$work/models/preview/flint-int4" "$work/elsewhere"; ln -s "$work/elsewhere" "$work/models/preview/flint-int4"
pulled_rev="$(rev flint-int4)"; sed -i "s/^commit=.*/commit=$pulled_rev/" "$work/elsewhere/halos.info"
[ "$("$render" --preview)" = "flint-int4 flint missing" ] || fail "a linked weights folder counted"
echo "ok: a preview serves only when chosen, switched to this release's image and checked"
