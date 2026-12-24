#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 2 ]]; then
  echo "Usage: scripts/license-check.sh <directory> <Go binary>" >&2
  echo "Fails when the directory lacks a license file the binary needs, or the text of a module linked into it." >&2
  exit 2
fi
dir="$1"
binary="$(cd "$(dirname "$2")" && pwd)/$(basename "$2")"

die() {
  printf 'license-check: %s\n' "$1" >&2
  exit 1
}

# Outside the repository and with its own toolchain, because go.mod would make an older go download the version it names.
info="$(cd / && GOTOOLCHAIN=local go version -m "$binary")"
[[ "$info" == *$'\tpath\tgithub.com/observebase/observebase/'* ]] || die "$2 is not an Observebase binary"

files=(LICENSE NOTICE THIRD_PARTY_LICENSES.txt)
[[ "$info" != *$'\tpath\tgithub.com/observebase/observebase/ee/'* ]] || files+=(ee/LICENSE)
[[ "$info" == *$'\tpath\tgithub.com/observebase/observebase/cmd/observebase\n'* ]] || files+=(javascript-packages.spdx.json)
for file in "${files[@]}"; do
  [[ -s "$dir/$file" ]] || die "$2 ships without $file"
done

while IFS= read -r package; do
  grep -qxF -- "$package" "$dir/THIRD_PARTY_LICENSES.txt" || die "THIRD_PARTY_LICENSES.txt has no text for $package, which $2 links"
done < <(awk -F '\t' '
  NR == 1 { sub(/^.*: go/, ""); print "Go standard library " $0 }
  $2 == "dep" && $3 !~ /^github\.com\/observebase\/observebase(\/|$)/ { print $3 " " $4 }
' <<<"$info")
