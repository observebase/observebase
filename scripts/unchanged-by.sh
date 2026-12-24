#!/usr/bin/env bash
set -euo pipefail

if [[ $# -eq 0 ]]; then
  echo "Usage: scripts/unchanged-by.sh <command> [args...]" >&2
  echo "Runs the command, then fails when it changed, added or removed a file that git does not ignore." >&2
  exit 2
fi

cd "$(git rev-parse --show-toplevel)"
index="$(mktemp -d)/index"

snapshot() {
  cp "$(git rev-parse --git-path index)" "$index"
  GIT_INDEX_FILE="$index" git add --all
  GIT_INDEX_FILE="$index" git write-tree
}

before="$(snapshot)"
"$@"
after="$(snapshot)"

if [[ "$before" != "$after" ]]; then
  echo "unchanged-by: '$*' changed these files; commit its output with the sources:" >&2
  git --no-pager diff --stat "$before" "$after" >&2
  exit 1
fi
