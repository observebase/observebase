#!/usr/bin/env bash
set -euo pipefail

if [[ $# -lt 1 ]]; then
  echo "Usage: scripts/archive-sbom.sh <archive> [syft arguments...]" >&2
  echo "Checks the license files in a release archive, then writes its SBOM with syft and checks that it names the JavaScript packages." >&2
  exit 2
fi
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
unpacked="$(mktemp -d)"
trap 'rm -rf "$unpacked"' EXIT

case "$1" in
  *.zip) unzip -q "$1" -d "$unpacked" ;;
  *) tar -xzf "$1" -C "$unpacked" ;;
esac
name="$(basename "$1")"
binary="$unpacked/${name%%_*}"
[[ -f "$binary" ]] || binary="$binary.exe"
"$here/license-check.sh" "$unpacked" "$binary"
syft "$@" --select-catalogers +sbom-cataloger
packages="$unpacked/javascript-packages.spdx.json"
if [[ -f "$packages" ]]; then
  for argument in "$@"; do
    [[ "$argument" != spdx-json=* ]] || "$here/sbom-check.sh" "$packages" "${argument#spdx-json=}"
  done
fi
