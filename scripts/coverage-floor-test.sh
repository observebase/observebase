#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

passed=0
failed=0

M=github.com/observebase/observebase

check() {
  local name="$1" floors="$2" profile="$3" want_status="$4" want_out="$5" got status
  printf '%s\n' "$floors" >"$work/floors.tsv"
  printf 'mode: atomic\n%s\n' "$profile" >"$work/cover.out"
  status=0
  got="$(bash "$ROOT/scripts/coverage-floor.sh" "$work/cover.out" "$work/floors.tsv")" || status=$?
  if [[ "$status" == "$want_status" && "$got" == "$want_out" ]]; then
    passed=$((passed + 1))
  else
    failed=$((failed + 1))
    printf 'FAIL %s\n  want: %s %s\n  got:  %s %s\n' "$name" "$want_status" "$want_out" "$status" "$got"
  fi
}

mkdir "$work/bin"
on() {
  printf '#!/bin/sh\necho %s\n' "$1" >"$work/bin/uname"
  chmod +x "$work/bin/uname"
}
PATH="$work/bin:$PATH"

on Darwin
check "off Linux, a package with Linux-only tests is not held to its floor" \
  "internal/cli	100
internal/kql	100" \
  "$M/internal/cli/a.go:1.1,2.2 3 0
$M/internal/kql/a.go:1.1,2.2 3 1" \
  0 "coverage of internal/cli is not checked here: its *_linux_test.go files run only on Linux
coverage floors: 1 packages checked"

on Linux
check "on Linux, a package with Linux-only tests is held to its floor" \
  "internal/cli	100" \
  "$M/internal/cli/a.go:1.1,2.2 3 0" \
  1 "coverage of internal/cli is 0.0%, below its floor of 100%
coverage floors: 1 packages checked"

check "a package at its floor passes" \
  "internal/kql	75" \
  "$M/internal/kql/a.go:1.1,2.2 3 1
$M/internal/kql/a.go:3.1,4.2 1 0" \
  0 "coverage floors: 1 packages checked"

check "a package below its floor fails and names the package" \
  "# package	floor
internal/kql	80" \
  "$M/internal/kql/a.go:1.1,2.2 3 1
$M/internal/kql/a.go:3.1,4.2 1 0" \
  1 "coverage of internal/kql is 75.0%, below its floor of 80%
coverage floors: 1 packages checked"

check "generated files do not count" \
  "internal/db	100" \
  "$M/internal/db/a.go:1.1,2.2 2 1
$M/internal/db/dbsqlc/q.gen.go:1.1,2.2 9 0
$M/internal/db/b.gen.go:1.1,2.2 5 0" \
  0 "coverage floors: 1 packages checked"

check "a block counts as covered when any run of it was hit" \
  "pkg/spec	100" \
  "$M/pkg/spec/a.go:1.1,2.2 4 0
$M/pkg/spec/a.go:1.1,2.2 4 2" \
  0 "coverage floors: 1 packages checked"

check "a package with no floor and a floor with no package are ignored" \
  "internal/absent	100" \
  "$M/internal/other/a.go:1.1,2.2 4 0" \
  0 "coverage floors: 0 packages checked"

check "nested packages are measured apart" \
  "internal/audit	100
internal/audit/filter	50" \
  "$M/internal/audit/a.go:1.1,2.2 2 1
$M/internal/audit/filter/f.go:1.1,2.2 2 1
$M/internal/audit/filter/f.go:3.1,4.2 2 0" \
  0 "coverage floors: 2 packages checked"

check "the module root package is named ." \
  ".	100" \
  "$M/main.go:1.1,2.2 2 0" \
  1 "coverage of . is 0.0%, below its floor of 100%
coverage floors: 1 packages checked"

status=0
bash "$ROOT/scripts/coverage-floor.sh" >/dev/null 2>&1 || status=$?
if [[ "$status" == 2 ]]; then passed=$((passed + 1)); else
  failed=$((failed + 1))
  printf 'FAIL no arguments exit 2, got %s\n' "$status"
fi

printf 'coverage-floor: %d passed, %d failed\n' "$passed" "$failed"
[[ "$failed" == 0 ]]
