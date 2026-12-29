#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat >&2 <<USAGE
Usage: scripts/quick-check.sh [--list] [go|web]

Checks what changed since the merge base with the main branch, committed or not:
compiles all the code, and lints and tests only what changed,
without the few tests that tctest.LeaveToTheFullRun marks as slow.
  go, web     run only that half
  --list      print the checks and what they cover, and run none
QUICK_BASE names another commit or branch to compare with.
USAGE
  exit 2
}

list=false half=all
for arg in "$@"; do
  case "$arg" in
    --list) list=true ;;
    go | web) half="$arg" ;;
    *) usage ;;
  esac
done

cd "$(git rev-parse --show-toplevel)"

base_ref="${QUICK_BASE:-}"
if [[ -z "$base_ref" ]]; then
  base_ref=main
  ! git rev-parse --verify --quiet origin/main >/dev/null || base_ref=origin/main
fi
base="$(git merge-base "$base_ref" HEAD)"

changed="$({
  git diff --name-only --no-renames "$base"
  git ls-files --others --exclude-standard
} | sort -u)"

touches() { grep -qE "$1" <<<"$changed"; }

existing() {
  local path
  while IFS= read -r path; do
    [[ ! -f "$path" ]] || printf '%s\n' "$path"
  done
}

tests_that_read() {
  local folder folders="$1"
  shift
  for folder in $folders; do
    ! touches "^$folder/" || git grep -lE "[\"'](\.\./)+$folder/" -- "$@" || true
  done
}

go_packages() {
  local module="$1" path dir
  [[ "$module" == ee ]] || tests_that_read 'spec deploy reference' 'internal/*_test.go' 'pkg/*_test.go' | sed -E 's|^|./|; s|/[^/]*$||'
  while IFS= read -r path; do
    case "$path" in
      ee/web/*) continue ;;
      ee/*) [[ "$module" == ee ]] || continue ;;
      web/* | harness/* | tools/*/go.*) continue ;;
      *) [[ "$module" == . ]] || continue ;;
    esac
    dir="$(dirname "$path")"
    while [[ "$dir" != . && "$dir" != ee ]]; do
      if compgen -G "$dir/*.go" >/dev/null; then
        [[ "$module" == . ]] && printf './%s\n' "$dir" || printf './%s\n' "${dir#ee/}"
        break
      fi
      dir="$(dirname "$dir")"
    done
  done <<<"$changed"
}

web_test_folders() {
  local path dir
  while IFS= read -r path; do
    [[ "$path" == web/src/* ]] || continue
    dir="$(dirname "${path#web/}")"
    if compgen -G "web/$dir/*.test.ts*" >/dev/null; then printf '%s\n' "$dir"; fi
  done <<<"$changed" | sort -u
}

web_tests() {
  local dir
  ! touches '^(ee/)?web/src/' || echo src/source-rules.test.ts
  tests_that_read spec 'web/src/*.test.ts' 'web/src/*.test.tsx' | sed 's|^web/||'
  while IFS= read -r dir; do
    [[ -z "$dir" ]] || (cd web && compgen -G "$dir/*.test.ts*")
  done < <(web_test_folders)
}

script_tests() {
  local path
  while IFS= read -r path; do
    case "$path" in
      scripts/*-test.sh) printf '%s\n' "$path" | existing ;;
      scripts/*.sh | install.sh) grep -lE "(^|[^a-z-])${path##*/}" scripts/*-test.sh || true ;;
    esac
  done <<<"$changed"
}

names=() commands=()
check() {
  names+=("$1")
  shift
  commands+=("$(printf '%q ' "$@")")
}
in_dir() { (cd "$1" && shift && "$@"); }
golangci() { go tool -modfile="$PWD/tools/golangci-lint/go.mod" golangci-lint "$@"; }
ee_web() {
  ln -sfn ../../web/node_modules ee/web/node_modules
  (cd ee/web && bun run typecheck && bun run lint && bun run format:check && bun run test)
}
in_ee_golangci() {
  local mod="$PWD/tools/golangci-lint/go.mod"
  (cd ee && go tool -modfile="$mod" golangci-lint "$@")
}

if [[ "$half" != web && -n "$changed" ]]; then
  check go-rules go test ./internal/surface
  all_packages="$({ go_packages . && go_packages ee; } | sort -u)"
  if [[ -n "$all_packages" ]] || touches '(^|/)go\.(mod|sum)$'; then
    check go-compile go vet -tags e2e ./...
    go_files=()
    while IFS= read -r line; do go_files+=("$line"); done < <(grep -E '\.go$' <<<"$changed" | grep -v '^ee/' | existing)
    if ((${#go_files[@]})); then check go-format golangci fmt --diff "${go_files[@]}"; fi
    packages=()
    while IFS= read -r line; do packages+=("$line"); done < <(go_packages . | sort -u)
    if ((${#packages[@]})); then
      check go-lint golangci run --allow-parallel-runners "${packages[@]}"
      tested=()
      for line in "${packages[@]}"; do [[ "$line" == ./e2e ]] || tested+=("$line"); done
      if ((${#tested[@]})); then check go-test env OBSERVEBASE_TEST_QUICK=1 go test -timeout 5m "${tested[@]}"; fi
    fi
  fi
  if [[ -f ee/go.mod ]] && touches '^(ee|pkg|internal|api)/.*\.(go|sql|yaml|mod|sum)$'; then
    check ee-compile in_dir ee go vet ./...
    packages=()
    while IFS= read -r line; do packages+=("$line"); done < <(go_packages ee | sort -u)
    if ((${#packages[@]})); then
      check ee-lint in_ee_golangci run --allow-parallel-runners "${packages[@]}"
      check ee-format in_ee_golangci fmt --diff
      check ee-test in_dir ee env OBSERVEBASE_TEST_QUICK=1 go test -timeout 5m "${packages[@]}"
    fi
  fi
  while IFS= read -r test; do
    check "${test##*/}" bash "$test"
  done < <(script_tests | sort -u)
  if touches '^deploy/(helm|mcp)/'; then check helm scripts/helm-check.sh; fi
fi

if [[ "$half" != go ]] && touches '^(web|spec|api)/'; then
  check web-types in_dir web bun run typecheck
  if touches '^(spec|api|web/scripts)/|^web/.*\.gen\.ts$'; then
    check web-generated in_dir web bash -c 'bun run spec:check && bun run api:check'
  fi
  files=()
  while IFS= read -r line; do files+=("$line"); done < <(grep -E '^web/' <<<"$changed" | existing | sed 's|^web/||')
  if ((${#files[@]})); then
    check web-format in_dir web bunx prettier --check --ignore-unknown "${files[@]}"
    code=()
    while IFS= read -r line; do code+=("$line"); done < <(printf '%s\n' "${files[@]}" | grep -E '\.(ts|tsx|js|mjs)$' || true)
    if ((${#code[@]})); then
      check web-lint in_dir web bunx eslint --max-warnings 0 --no-warn-ignored "${code[@]}"
      check web-unused in_dir web bun run knip
      check web-doctor in_dir web bun run doctor
    fi
  fi
fi

if [[ "$half" != go ]]; then
  tests=()
  while IFS= read -r line; do tests+=("$line"); done < <(web_tests | sort -u)
  if ((${#tests[@]})); then check web-test in_dir web bunx vitest run "${tests[@]}"; fi
  if [[ -d ee/web ]] && touches '^(ee/)?web/'; then check ee-web ee_web; fi
  if touches '^benchmarks/.*\.(py|toml|lock|json)$'; then check benchmarks make test-benchmarks; fi
fi

if [[ "$half" != go ]] && touches '^(harness|spec)/|^web/eslint-comments\.js$'; then
  check agent in_dir harness bash -c 'bun run typecheck && bun run lint && bun run format:check && bun run test'
fi

if ((${#names[@]} == 0)); then
  echo "quick-check: nothing that it checks changed since ${base:0:9}"
  exit 0
fi

if $list; then
  for i in "${!names[@]}"; do printf '%-14s %s\n' "${names[$i]}" "${commands[$i]}"; done
  exit 0
fi

logs="$(mktemp -d)"
started=$SECONDS
pids=()
for i in "${!names[@]}"; do
  (
    begin=$SECONDS code=0
    (eval "${commands[$i]}") >"$logs/$i" 2>&1 || code=$?
    [[ $code == 0 ]] && word=ok || word=FAILED
    printf '%-7s %-24s %ds\n' "$word" "${names[$i]}" $((SECONDS - begin))
    exit $code
  ) &
  pids+=($!)
done

failed=()
for i in "${!pids[@]}"; do wait "${pids[$i]}" || failed+=("$i"); done

for i in ${failed[@]+"${failed[@]}"}; do
  printf '\n== %s\n' "${names[$i]}"
  cat "$logs/$i"
done
printf '\nquick-check: %d checks, %d failed, %ds\n' "${#names[@]}" "${#failed[@]}" $((SECONDS - started))
((${#failed[@]} == 0))
