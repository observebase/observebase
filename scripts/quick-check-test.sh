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
mkdir -p internal/stars/testdata internal/stars/prompts pkg/spec spec/examples deploy e2e ee/audit ee/web/src \
  web/src/comments web/src/lib web/src/spec harness/src scripts benchmarks
touch ee/go.mod internal/stars/stars.go internal/stars/testdata/one.json pkg/spec/spec.go ee/audit/audit.go \
  web/src/comments/list.tsx web/src/comments/list.test.tsx web/src/lib/time.ts harness/src/main.ts \
  scripts/redact.sh scripts/coverage-floors.tsv internal/stars/prompts/system.md web/src/source-rules.test.ts \
  spec/examples/shop.json deploy/other.yaml e2e/runs_test.go ee/web/src/panel.tsx benchmarks/adapter.py install.sh README.md
echo 'const examples = "../../spec/examples"' >pkg/spec/spec_test.go
echo 'import shop from "../../../spec/examples/shop.json"' >web/src/spec/validate.test.ts
echo 'bash scripts/redact.sh' >scripts/redact-test.sh
echo 'bash install.sh; bash release-notes.sh' >scripts/release-scripts-test.sh
touch scripts/release-notes.sh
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
expect "a prompt belongs to the package that embeds it" internal/stars/prompts/system.md "go-rules go-compile go-lint go-test"
expect "an example runs the tests that read it" spec/examples/shop.json "go-rules go-compile go-lint go-test web-types web-generated web-test agent"
expect_text "an example tests the Go package that reads it" "$(bash "$ROOT/scripts/quick-check.sh" --list)" "go test -timeout 5m ./pkg/spec"
expect "an end-to-end test compiles but does not run" e2e/runs_test.go "go-rules go-compile go-format go-lint"
expect "an Enterprise web file" ee/web/src/panel.tsx "go-rules web-test ee-web"
expect "a benchmark adapter" benchmarks/adapter.py "go-rules benchmarks"
expect "prose runs only the rules" README.md "go-rules"
expect "a script runs its test" scripts/redact.sh "go-rules redact-test.sh"
expect "a script runs a test with another name" scripts/release-notes.sh "go-rules release-scripts-test.sh"
expect "the installer runs its test" install.sh "go-rules release-scripts-test.sh"
expect "a table of floors is not a script" scripts/coverage-floors.tsv "go-rules"
expect "a web file runs the tests beside it" web/src/comments/list.tsx "go-rules web-types web-format web-lint web-unused web-doctor web-test ee-web"
expect "a web file without tests beside it" web/src/lib/time.ts "go-rules web-types web-format web-lint web-unused web-doctor web-test ee-web"
expect_text "every web file runs the source rules" "$(bash "$ROOT/scripts/quick-check.sh" --list)" "vitest run src/source-rules.test.ts"
expect "an agent file" harness/src/main.ts "go-rules agent"
expect "the web half ignores Go" internal/stars/stars.go "quick-check:" web
expect "the Go half runs only the rules for a web file" web/src/lib/time.ts "go-rules" go
expect "a new file counts before it is committed" internal/stars/new.go "go-rules go-compile go-format go-lint go-test ee-compile"

git checkout -q main
expect_text "no change" "$(bash "$ROOT/scripts/quick-check.sh")" "nothing that it checks changed"

printf 'quick-check-test: %d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
