#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
repo="$(mktemp -d)"

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null

passed=0
failed=0

git init -q "$repo"
cd "$repo"
echo ignored.txt >.gitignore
echo source >source.txt
echo generated >generated.txt
git add .
git -c user.name=Ada -c user.email=ada@example.com commit -q -m "Start"

expect() {
  local name="$1" want_code="$2" want="$3" code=0 got
  got="$(bash "$ROOT/scripts/unchanged-by.sh" bash -c "$4" 2>&1)" || code=$?
  if [[ "$code" == "$want_code" && "$got" == *"$want"* ]]; then
    passed=$((passed + 1))
  else
    failed=$((failed + 1))
    printf 'FAIL %s\n  want (%s): %s\n  got  (%s): %s\n' "$name" "$want_code" "$want" "$code" "$got"
  fi
}

expect "a command that changes nothing passes" 0 "" "true"
expect "a rewrite with the same content passes" 0 "" "echo generated >generated.txt"
expect "an ignored file does not count" 0 "" "echo x >ignored.txt"
expect "a changed file fails and is named" 1 "generated.txt" "echo drift >generated.txt"
expect "an uncommitted change from before the run does not count" 0 "" "true"
expect "a further change to an uncommitted file fails" 1 "generated.txt" "echo more >>generated.txt"
expect "a new file fails and is named" 1 "new.txt" "echo x >new.txt"
expect "a removed file fails and is named" 1 "source.txt" "rm source.txt"
expect "a failing command fails the check" 3 "" "exit 3"

if git diff --cached --quiet; then
  passed=$((passed + 1))
else
  failed=$((failed + 1))
  echo "FAIL the check staged something"
fi

printf 'unchanged-by-test.sh: %d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
