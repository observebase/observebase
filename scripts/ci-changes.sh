#!/usr/bin/env bash
set -euo pipefail

GO_READS_FROM_WEB=('web/src/panels/*/manifest.ts' web/src/mcp-panel/fixtures/show-panel-result.json web/src/spec/defaults.gen.ts web/src/lib/docs.ts harness/src/protocol.ts harness/test/fixtures/prompts/guide-prometheus.md)

usage() {
  cat >&2 <<USAGE
Usage: scripts/ci-changes.sh [all|nightly|go-reads]

Reads changed file paths on stdin, one per line, and prints which CI job groups
they need as name=true|false lines: go, web, build, stack, image, audit, open.
  all         print every group as true without reading stdin
  nightly     print go and audit as true without reading stdin
  go-reads    print the web and agent files that Go tests read
USAGE
  exit 2
}

matches_any() {
  local path="$1" pattern
  shift
  for pattern in "$@"; do
    # shellcheck disable=SC2053
    [[ "$path" == $pattern ]] && return 0
  done
  return 1
}

is_prose() {
  matches_any "$1" 'reference/*' && return 0
  [[ "$1" == *.md ]] || return 1
  ! matches_any "$1" 'internal/*' 'pkg/*' 'web/*' 'harness/*' 'e2e/*' 'spec/*'
}

is_unit_test() {
  ! matches_any "$1" 'e2e/*' || return 1
  matches_any "$1" '*_test.go' 'web/src/*.test.ts' 'web/src/*.test.tsx' 'harness/*.test.ts'
}

emit() {
  local name
  for name in go web build stack image audit open; do
    printf '%s=%s\n' "$name" "${!name}"
  done
}

case "${1:-}" in
  "") ;;
  all)
    go=true web=true build=true stack=true image=true audit=true open=true
    emit
    exit 0
    ;;
  nightly)
    go=true web=false build=false stack=false image=false audit=true open=false
    emit
    exit 0
    ;;
  go-reads)
    printf '%s\n' "${GO_READS_FROM_WEB[@]}"
    exit 0
    ;;
  *) usage ;;
esac

go=false web=false build=false stack=false image=false audit=false open=false

while IFS= read -r path; do
  [[ -n "$path" ]] || continue

  if matches_any "$path" '.github/*' Makefile scripts/ci-changes.sh scripts/go-test-shard.sh; then
    go=true web=true build=true stack=true image=true audit=true open=true
    continue
  fi

  if ! matches_any "$path" 'web/*' 'harness/*' || matches_any "$path" "${GO_READS_FROM_WEB[@]}"; then
    go=true
  fi

  if ! { matches_any "$path" '*.go' go.mod go.sum 'tools/*' || is_prose "$path"; }; then
    web=true
  fi

  if ! is_prose "$path"; then
    build=true
    is_unit_test "$path" || stack=true
  fi

  if matches_any "$path" 'ee/*'; then
    open=true
  fi

  if matches_any "$path" Dockerfile .dockerignore; then
    image=true
  fi

  if matches_any "$path" go.mod go.sum ee/go.mod ee/go.sum 'tools/*' web/package.json web/bun.lock \
    harness/package.json harness/bun.lock; then
    audit=true
  fi
done

emit
