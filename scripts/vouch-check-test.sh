#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
list="$(mktemp)"
printf 'dependabot[bot]\nada-lovelace\n' >"$list"

passed=0
failed=0

expect() {
  local name="$1" want="$2" got
  shift 2
  got="$(bash "$ROOT/scripts/vouch-check.sh" "$@" 2>/dev/null)" || got="exit $?"
  if [[ "$got" == "$want" ]]; then
    passed=$((passed + 1))
  else
    failed=$((failed + 1))
    printf 'FAIL %s\n  want: %s\n  got:  %s\n' "$name" "$want" "$got"
  fi
}

expect "a listed login is vouched" vouched ada-lovelace "$list"
expect "a login matches in any case" vouched Ada-Lovelace "$list"
expect "a bot's brackets are not a pattern" vouched 'dependabot[bot]' "$list"
expect "a login the brackets would match is unvouched" unvouched dependabotb "$list"
expect "part of a listed login is unvouched" unvouched ada "$list"
expect "a longer login is unvouched" unvouched ada-lovelace-2 "$list"
expect "a login that looks like an option is unvouched" unvouched -v "$list"
expect "an unknown login is unvouched" unvouched grace "$list"
expect "a missing list is an error" "exit 2" ada-lovelace "$list.missing"
expect "a missing argument is an error" "exit 2" ada-lovelace
expect "the project's own list vouches for Dependabot" vouched 'dependabot[bot]' "$ROOT/.github/VOUCHED"

printf 'vouch-check-test.sh: %d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
