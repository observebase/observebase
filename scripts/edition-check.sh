#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat >&2 <<'USAGE'
Usage: scripts/edition-check.sh open|enterprise <server binary>

Fails when an open server holds code from ee/, or when an Enterprise server lacks it.
Both must embed the web app.
USAGE
  exit 2
}

[[ $# -eq 2 ]] || usage
edition="$1" binary="$2"
[[ "$edition" == open || "$edition" == enterprise ]] || usage

WEB_APP='<div id="root">'
ENTERPRISE=(
  'github.com/observebase/observebase/ee'
  'Only Superusers manage workspaces'
)

holds() {
  LC_ALL=C grep -aqF -- "$1" "$binary"
}

die() {
  printf 'edition-check: %s %s\n' "$binary" "$1" >&2
  exit 1
}

[[ -f "$binary" ]] || die "is not a file"
holds "$WEB_APP" || die "has no web app in it; build the web app first"
for text in "${ENTERPRISE[@]}"; do
  if [[ "$edition" == open ]]; then
    ! holds "$text" || die "is an open build that holds Enterprise code: $text"
  else
    holds "$text" || die "is an Enterprise build without: $text"
  fi
done
