#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

if [[ $# -lt 1 || $# -gt 2 ]]; then
  echo "usage: $0 <coverprofile> [floors]" >&2
  exit 2
fi
profile="$1"
floors="${2:-$ROOT/scripts/coverage-floors.tsv}"
module="$(awk '$1 == "module" { print $2; exit }' "$ROOT/go.mod")"

linux_only=""
if [[ "$(uname -s)" != Linux ]]; then
  linux_only="$(cd "$ROOT" && git ls-files --cached --others --exclude-standard -- '*_linux_test.go' | sed 's|/[^/]*$||' | sort -u | tr '\n' ' ')"
fi

awk -v module="$module/" -v linux_only="$linux_only" '
  BEGIN {
    n = split(linux_only, names, " ")
    for (i = 1; i <= n; i++) skipped[names[i]] = 1
  }
  FNR == NR {
    if ($0 ~ /^#/ || NF == 0) next
    floor[$1] = $2
    next
  }
  FNR == 1 && /^mode:/ { next }
  {
    block = $1
    split(block, at, ":")
    file = at[1]
    if (file ~ /\.gen\.go$/) next
    if (block in seen) {
      if ($3 > 0) hit[block] = 1
      next
    }
    seen[block] = 1
    pkg = file
    sub(/\/[^\/]*$/, "", pkg)
    if (index(pkg, module) == 1) pkg = substr(pkg, length(module) + 1)
    else if (pkg == substr(module, 1, length(module) - 1)) pkg = "."
    owner[block] = pkg
    stmts[block] = $2
    if ($3 > 0) hit[block] = 1
  }
  END {
    for (block in seen) {
      total[owner[block]] += stmts[block]
      if (block in hit) covered[owner[block]] += stmts[block]
    }
    failed = 0
    checked = 0
    for (pkg in total) {
      if (!(pkg in floor) || total[pkg] == 0) continue
      if (pkg in skipped) {
        printf "coverage of %s is not checked here: its *_linux_test.go files run only on Linux\n", pkg
        continue
      }
      checked++
      pct = 100 * covered[pkg] / total[pkg]
      if (pct + 1e-9 < floor[pkg]) {
        printf "coverage of %s is %.1f%%, below its floor of %s%%\n", pkg, pct, floor[pkg]
        failed = 1
      }
    }
    printf "coverage floors: %d packages checked\n", checked
    exit failed
  }
' "$floors" "$profile"
