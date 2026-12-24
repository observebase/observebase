#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 2 ]]; then
  echo "Usage: scripts/dco-check.sh <base> <head>" >&2
  echo "Fails when a commit in base..head that changes a file outside ee/ has no Signed-off-by line." >&2
  exit 2
fi

signed_off() {
  local trailers
  trailers="$(git log -1 --format='%(trailers:key=Signed-off-by,valueonly)' "$1")"
  grep -qE '^[^<>]*[^<> ] <[^<> ]+@[^<> ]+>$' <<<"$trailers"
}

changes_core() {
  [[ -n "$(git diff-tree --root --no-commit-id --name-only -r "$1" -- ':/' ':(top,exclude)ee')" ]]
}

commits="$(git rev-list --no-merges --reverse "$1..$2")"

unsigned=0
for commit in $commits; do
  if changes_core "$commit" && ! signed_off "$commit"; then
    git log -1 --format='dco-check: %h "%s" has no Signed-off-by line' "$commit" >&2
    unsigned=1
  fi
done

if [[ "$unsigned" == 1 ]]; then
  echo "dco-check: sign off with git commit -s, or a whole branch with git rebase --signoff <base>; see CONTRIBUTING.md" >&2
  exit 1
fi
echo "dco-check: every core commit is signed off"
