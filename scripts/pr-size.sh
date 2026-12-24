#!/usr/bin/env bash
set -euo pipefail

BUDGET=1000
EXEMPT_LABEL=mechanical

if [[ $# -ne 2 ]]; then
  echo "Usage: scripts/pr-size.sh <base> <head>" >&2
  echo "Reads the pull request's labels on stdin, one per line, and fails when base...head changes more than $BUDGET lines." >&2
  echo "Files that .gitattributes marks linguist-generated or test-data are not counted, and the label $EXEMPT_LABEL lifts the limit." >&2
  exit 2
fi

labels="$(cat)"

is_reviewed_by_hand() {
  ! git check-attr linguist-generated test-data -- "$1" | grep -qE ': (set|true)$'
}

changes="$(mktemp)"
trap 'rm -f "$changes"' EXIT
git diff --numstat -z --find-renames "$1...$2" >"$changes"

total=0
counted=""
while IFS=$'\t' read -r -d '' added deleted path; do
  if [[ -z "$path" ]]; then
    IFS= read -r -d '' _
    IFS= read -r -d '' path
  fi
  [[ "$added" != - ]] || continue
  is_reviewed_by_hand "$path" || continue
  lines=$((added + deleted))
  total=$((total + lines))
  counted+="$lines $path"$'\n'
done <"$changes"

echo "pr-size: $total lines to review, budget $BUDGET"
((total > BUDGET)) || exit 0

if grep -qxF "$EXEMPT_LABEL" <<<"$labels"; then
  echo "pr-size: over the budget, and allowed by the label $EXEMPT_LABEL"
  exit 0
fi

{
  echo "pr-size: the largest files:"
  printf "%s" "$counted" | sort -rn | sed -n '1,10s/^/  /p'
  echo "pr-size: split the pull request, or ask a maintainer for the label $EXEMPT_LABEL if a tool made the change, then re-run this job; see CONTRIBUTING.md"
} >&2
exit 1
