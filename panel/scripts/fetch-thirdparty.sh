#!/bin/sh
# Downloads the pinned third-party programs of deploy/thirdparty.lock into a
# directory, verifying each archive's SHA-256 (fails on any mismatch):
#
#   scripts/fetch-thirdparty.sh <lock file> <output dir> [cache dir] [arch: amd64 | arm64]
#
# panel/scripts/check-package.sh (and through it scripts/release.sh) calls it.
set -eu
LOCK="$1" OUT="$2" CACHE="${3:-}" ARCH="${4:-amd64}"
mkdir -p "$OUT"
[ -n "$CACHE" ] && mkdir -p "$CACHE"
grep -v '^[[:space:]]*\(#\|$\)' "$LOCK" | while read -r name arch ver sum member url; do
  [ "$arch" = "$ARCH" ] || continue
  arc="${CACHE:-$OUT}/$(basename "$url")"
  if [ ! -f "$arc" ] || [ "$(sha256sum "$arc" | cut -c1-64)" != "$sum" ]; then
    echo "fetch $name $ver"
    # a part file of its own: two runs may fill the same cache at once
    part="$(mktemp "$arc.part.XXXXXX")"
    curl -fsSL --retry 3 -o "$part" "$url" || { rm -f "$part"; exit 1; }
    mv "$part" "$arc"
  fi
  got="$(sha256sum "$arc" | cut -c1-64)"
  [ "$got" = "$sum" ] || { echo "checksum mismatch for $name: $got != $sum" >&2; exit 1; }
  tmp="$(mktemp -d)"
  tar -C "$tmp" -xzf "$arc" "$member" 2>/dev/null
  install -m 0755 "$tmp/$member" "$OUT/$name"
  rm -rf "$tmp"
  [ -n "$CACHE" ] || rm -f "$arc"
done
