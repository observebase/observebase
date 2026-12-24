#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
repo="$(mktemp -d)"

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=Ada GIT_AUTHOR_EMAIL=ada@example.com
export GIT_COMMITTER_NAME=Ada GIT_COMMITTER_EMAIL=ada@example.com
unset QUICK_BASE

passed=0
failed=0

git init -q -b main "$repo"
cd "$repo"
mkdir -p internal/stars internal/stars/testdata pkg/spec ee/audit web/src/comments web/src/lib harness/src scripts
touch ee/go.mod internal/stars/stars.go internal/stars/testdata/one.json pkg/spec/spec.go ee/audit/audit.go \
  web/src/comments/list.tsx web/src/comments/list.test.tsx web/src/lib/time.ts harness/src/main.ts \
  scripts/redact.sh scripts/redact-test.sh README.md
git add -A
git commit -q -m "Start"

expect() {
  local name="$1" file="$2" want="$3" half="${4:-}" got
  git checkout -q -B change main
  echo changed >>"$file"
  got="$(bash "$ROOT/scripts/quick-check.sh" --list ${half:+"$half"})"
  git add -A
  git commit -q -m "Change"
  if [[ "$got" == "$(bash "$ROOT/scripts/quick-check.sh" --list ${half:+"$half"})" && "$(awk '{print $1}' <<<"$got" | xargs)" == "$want" ]]; then
    passed=$((passed + 1))
  else
    failed=$((failed + 1))
    printf 'FAIL %s\n  want: %s\n  got:\n%s\n' "$name" "$want" "$got"
  fi
}

expect_text() {
  if [[ "$2" == *"$3"* ]]; then
    passed=$((passed + 1))
  else
    failed=$((failed + 1))
    printf 'FAIL %s\n  want: %s\n  got:  %s\n' "$1" "$3" "$2"
  fi
}

expect "a Go file" internal/stars/stars.go "go-rules go-compile go-format go-lint go-test ee-compile"
expect_text "a Go file tests its package" "$(bash "$ROOT/scripts/quick-check.sh" --list)" "go test -timeout 5m ./internal/stars"
expect "test data belongs to the package above it" internal/stars/testdata/one.json "go-rules go-compile go-lint go-test"
expect "an Enterprise file" ee/audit/audit.go "go-rules go-compile ee-compile ee-lint ee-format ee-test"
expect "prose runs only the rules" README.md "go-rules"
expect "a script runs its test" scripts/redact.sh "go-rules redact-test.sh"
expect "a web file runs the tests beside it" web/src/comments/list.tsx "web-types web-format web-lint web-unused web-test"
expect "a web file without tests beside it" web/src/lib/time.ts "web-types web-format web-lint web-unused"
expect "an agent file" harness/src/main.ts "agent"
expect "the web half ignores Go" internal/stars/stars.go "quick-check:" web
expect "the Go half ignores the web" web/src/lib/time.ts "quick-check:" go
expect "a new file counts before it is committed" internal/stars/new.go "go-rules go-compile go-format go-lint go-test ee-compile"

git checkout -q main
expect_text "no change" "$(bash "$ROOT/scripts/quick-check.sh")" "nothing that it checks changed"

printf 'quick-check-test: %d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
