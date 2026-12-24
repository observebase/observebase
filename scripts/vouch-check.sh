#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 2 ]]; then
  echo "Usage: scripts/vouch-check.sh <login> <file>" >&2
  echo "Prints vouched when the file has the GitHub login on a line of its own, in any case, and unvouched when it does not." >&2
  exit 2
fi

code=0
grep -qixF -e "$1" -- "$2" || code=$?
case "$code" in
  0) echo vouched ;;
  1) echo unvouched ;;
  *) exit "$code" ;;
esac
