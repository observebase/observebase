#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
repo="$(mktemp -d)"

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=Ada GIT_AUTHOR_EMAIL=ada@example.com
export GIT_COMMITTER_NAME=Ada GIT_COMMITTER_EMAIL=ada@example.com

passed=0
failed=0

git init -q -b main "$repo"
cd "$repo"
cp "$ROOT/.gitattributes" .

write() {
  mkdir -p "$(dirname "$1")"
  seq "$2" >"$1"
}

commit() {
  git add -A
  git commit -q -m "Change"
}

on_branch() {
  git checkout -q -B "$1" main
}

expect() {
  local name="$1" labels="$2" want_code="$3" want="$4" code=0 got
  got="$(printf "$labels" | bash "$ROOT/scripts/pr-size.sh" main HEAD 2>&1)" || code=$?
  if [[ "$code" == "$want_code" && "$got" == *"$want"* ]]; then
    passed=$((passed + 1))
  else
    failed=$((failed + 1))
    printf 'FAIL %s\n  want (%s): %s\n  got  (%s): %s\n' "$name" "$want_code" "$want" "$code" "$got"
  fi
}

write internal/old.go 1200
commit

on_branch at-budget
write internal/a.go 1000
commit
expect "a change at the budget passes" "" 0 "1000 lines to review"

on_branch over-budget
write "internal/a file.go" 600
write internal/b.go 401
commit
expect "a change over the budget fails" "" 1 "1001 lines to review"
expect "the largest file is named" "" 1 "600 internal/a file.go"
expect "the label lifts the limit" 'go\nmechanical\n' 0 "allowed by the label mechanical"
expect "a label that only contains the name does not" 'not mechanical\nmechanical-ish\n' 1 "1001 lines to review"

on_branch deleted
git rm -q internal/old.go
commit
expect "deleted lines count" "" 1 "1200 lines to review"

on_branch moved
git mv internal/old.go internal/new.go
echo more >>internal/new.go
commit
expect "a moved file counts only its changed lines" "" 0 "pr-size: 1 lines"

on_branch uncounted
for path in internal/db/dbsqlc/a.go web/src/api/schema.gen.ts web/src/routeTree.gen.ts web/bun.lock harness/bun.lock \
  benchmarks/uv.lock tools/sqlc/go.sum go.sum pkg/grafana/optionmap.json reference/tools.json \
  pkg/grafana/testdata/golden/a.json e2e/fixtures/llm/a.json harness/test/fixtures/a.json; do
  write "$path" 2000
done
printf 'a\0b' >logo.png
commit
expect "generated files, lockfiles, goldens, fixtures and binaries do not count" "" 0 "pr-size: 0 lines"

on_branch look-alikes
write internal/transcript/golden_test.go 600
write web/src/test/api-fixtures.ts 600
commit
expect "code named after goldens or fixtures counts" "" 1 "1200 lines to review"

on_branch behind
git checkout -q main
write internal/later.go 2000
commit
git checkout -q behind
expect "commits only on the base do not count" "" 0 "pr-size: 0 lines"

code=0
bash "$ROOT/scripts/pr-size.sh" main nowhere </dev/null >/dev/null 2>&1 || code=$?
if [[ "$code" != 0 ]]; then
  passed=$((passed + 1))
else
  failed=$((failed + 1))
  echo "FAIL a missing ref fails"
fi

printf 'pr-size-test.sh: %d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
