#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SCRIPT="$ROOT/scripts/ci-changes.sh"

passed=0
failed=0

groups() {
  local go="$1" web="$2" build="$3" stack="$4" image="$5" audit="$6" open="$7"
  printf 'go=%s\nweb=%s\nbuild=%s\nstack=%s\nimage=%s\naudit=%s\nopen=%s' "$go" "$web" "$build" "$stack" "$image" "$audit" "$open"
}

expect() {
  local name="$1" changed="$2" want="$3" got
  got="$(printf '%b' "$changed" | bash "$SCRIPT")"
  if [[ "$got" == "$want" ]]; then
    passed=$((passed + 1))
  else
    failed=$((failed + 1))
    printf 'FAIL %s\n  want: %s\n  got:  %s\n' "$name" "${want//$'\n'/ }" "${got//$'\n'/ }"
  fi
}

expect "no changed file runs nothing" '' "$(groups false false false false false false false)"
expect "blank lines are ignored" '\n\n' "$(groups false false false false false false false)"
expect "a top-level Markdown file is prose" 'README.md\nCHANGELOG.md\n' "$(groups true false false false false false false)"
expect "Markdown the code reads is not prose" 'internal/agent/prompts/spec_guide.md\n' "$(groups true true true true false false false)"
expect "a Go file runs the Go jobs, the build and the stack" 'internal/server/server.go\n' "$(groups true false true true false false false)"
expect "a Go test runs no stack" 'internal/server/server_test.go\n' "$(groups true false true false false false false)"
expect "an end-to-end test runs the stack" 'e2e/runs_test.go\n' "$(groups true false true true false false false)"
expect "a web file runs the web jobs only" 'web/src/App.tsx\n' "$(groups false true true true false false false)"
expect "a web unit test runs no stack" 'web/src/panels/stat/stat.test.tsx\nharness/test/retry.test.ts\n' "$(groups false true true false false false false)"
expect "web files that Go tests read run the Go jobs too" 'web/src/spec/defaults.gen.ts\n' "$(groups true true true true false false false)"
expect "a panel manifest is read by Go tests" 'web/src/panels/stat/manifest.ts\n' "$(groups true true true true false false false)"
expect "the Dockerfile runs the image build" 'Dockerfile\n' "$(groups true true true true true false false)"
expect "Go module files run the audit but not the web jobs" 'go.mod\ntools/sqlc/go.mod\n' "$(groups true false true true false true false)"
expect "a web lockfile runs the audit" 'web/bun.lock\n' "$(groups false true true true false true false)"
expect "a workflow change runs every group" '.github/workflows/ci.yml\n' "$(groups true true true true true true true)"
expect "a generated reference file runs only the Go jobs, which check it" 'reference/tools.json\n' "$(groups true false false false false false false)"
expect "a change to this script runs every group" 'README.md\nscripts/ci-changes.sh\n' "$(groups true true true true true true true)"
expect "an Enterprise dependency runs the audit" 'ee/go.mod\n' "$(groups true true true true false true true)"
expect "an Enterprise file runs the build without ee/" 'ee/license/license.go\n' "$(groups true false true true false false true)"
expect "a spec example runs the Go and web jobs" 'spec/examples/rca.json\n' "$(groups true true true true false false false)"

check_mode() {
  local name="$1" want="$2" code=0 got
  shift 2
  got="$(bash "$SCRIPT" "$@" </dev/null 2>&1)" || code=$?
  if [[ "$got" == "$want" ]]; then
    passed=$((passed + 1))
  else
    failed=$((failed + 1))
    printf 'FAIL %s (exit %s)\n  got: %s\n' "$name" "$code" "$got"
  fi
}

check_mode "all prints every group as true" "$(groups true true true true true true true)" all
check_mode "nightly prints the Go jobs and the audit as true" "$(groups true false false false false true false)" nightly
check_mode "go-reads lists the web files Go tests read" $'web/src/panels/*/manifest.ts\nweb/src/mcp-panel/fixtures/show-panel-result.json\nweb/src/spec/defaults.gen.ts\nweb/src/lib/docs.ts\nharness/src/protocol.ts\nharness/test/fixtures/prompts/guide-prometheus.md' go-reads

code=0
usage="$(bash "$SCRIPT" nonsense 2>&1)" || code=$?
if [[ "$code" == 2 && "$usage" == "Usage: scripts/ci-changes.sh [all|nightly|go-reads]"* ]]; then
  passed=$((passed + 1))
else
  failed=$((failed + 1))
  printf 'FAIL an unknown mode prints the usage and exits 2 (exit %s)\n' "$code"
fi

while IFS= read -r path; do
  if [[ ! -e "$ROOT/$path" ]] && ! compgen -G "$ROOT/$path" >/dev/null; then
    failed=$((failed + 1))
    printf 'FAIL go-reads names %s, which does not exist\n' "$path"
  fi
done < <(bash "$SCRIPT" go-reads)

printf 'ci-changes-test.sh: %d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
