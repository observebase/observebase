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

commit() {
  local path="$1"
  shift
  mkdir -p "$(dirname "$path")"
  echo change >>"$path"
  git add "$path"
  git commit -q "$@"
}

on_branch() {
  git checkout -q -B "$1" main
}

expect() {
  local name="$1" want_code="$2" want="$3" code=0 got
  got="$(bash "$ROOT/scripts/dco-check.sh" main HEAD 2>&1)" || code=$?
  if [[ "$code" == "$want_code" && "$got" == *"$want"* ]]; then
    passed=$((passed + 1))
  else
    failed=$((failed + 1))
    printf 'FAIL %s\n  want (%s): %s\n  got  (%s): %s\n' "$name" "$want_code" "$want" "$code" "$got"
  fi
}

commit pkg/core.go -m "Start"

on_branch signed
commit pkg/core.go -s -m "Change the core"
expect "a signed core commit passes" 0 "every core commit is signed off"

on_branch unsigned
commit pkg/core.go -s -m "Change the core"
commit pkg/core.go -m "Change it again"
expect "an unsigned core commit fails and is named" 1 '"Change it again" has no Signed-off-by line'

on_branch no-address
commit pkg/core.go -m "Change the core" -m "Signed-off-by: nobody"
expect "a sign-off without an email address fails" 1 '"Change the core" has no Signed-off-by line'

on_branch enterprise
commit ee/license.go -m "Change Enterprise code"
expect "an unsigned commit that changes only ee/ passes" 0 "every core commit is signed off"

on_branch both
echo change >>pkg/core.go
git add pkg/core.go
commit ee/license.go -m "Change both"
expect "an unsigned commit that changes ee/ and the core fails" 1 '"Change both" has no Signed-off-by line'

on_branch relayed
commit pkg/core.go -m "Pass on a patch" -m "Signed-off-by: Grace Hopper <grace@example.com>"
expect "a sign-off by someone other than the author passes" 0 "every core commit is signed off"

on_branch side
commit pkg/side.go -s -m "Change the side"
on_branch merged
commit pkg/core.go -s -m "Change the core"
git merge -q --no-ff -m "Merge side" side
expect "a merge commit needs no sign-off" 0 "every core commit is signed off"

on_branch empty
expect "a branch without commits passes" 0 "every core commit is signed off"

code=0
bash "$ROOT/scripts/dco-check.sh" main nowhere >/dev/null 2>&1 || code=$?
if [[ "$code" != 0 ]]; then
  passed=$((passed + 1))
else
  failed=$((failed + 1))
  echo "FAIL a missing ref fails"
fi

printf 'dco-check-test.sh: %d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
