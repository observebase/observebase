#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PACKAGES=(./internal/queryproxy/proxyhttp ./internal/conversations ./internal/dashboards)
COUNT="${BENCH_COUNT:-5}"
BENCHTIME="${BENCH_TIME:-1s}"

usage() {
  cat <<EOF
usage: scripts/bench.sh [medians]

With no command, runs the statement, byte and time benchmarks of ${PACKAGES[*]}
($COUNT runs of $BENCHTIME each, BENCH_COUNT and BENCH_TIME override), builds the web app,
and prints one JSON object in the shape of bench/baseline.json, every number the median of the runs.
  medians          read \`go test -bench\` output on stdin and print each benchmark's median per unit
EOF
}

medians() {
  awk '
    /^pkg: / { pkg = $2; sub(/^github\.com\/observebase\/observebase\//, "", pkg); next }
    /^Benchmark/ {
      name = $1
      sub(/-[0-9]+$/, "", name)
      for (i = 3; i < NF; i += 2) print pkg " " name "\t" $(i + 1) "\t" $i
    }
  ' | LC_ALL=C sort -t "$(printf '\t')" -k1,1 -k2,2 -k3,3g | awk -F '\t' '
    function flush() {
      if (n == 0) return
      print key "\t" unit "\t" (n % 2 ? v[(n + 1) / 2] : (v[n / 2] + v[n / 2 + 1]) / 2)
      n = 0
    }
    $1 != key || $2 != unit { flush(); key = $1; unit = $2 }
    { v[++n] = $3 }
    END { flush() }
  '
}

machine() {
  local cpu cores load
  if [[ "$(uname -s)" == Darwin ]]; then
    cpu="$(sysctl -n machdep.cpu.brand_string)"
    cores="$(sysctl -n hw.ncpu)"
    load="$(sysctl -n vm.loadavg | awk '{ print $2 }')"
  else
    cpu="$(awk -F ': ' '/^model name/ { print $2; exit }' /proc/cpuinfo)"
    cores="$(nproc)"
    load="$(awk '{ print $1 }' /proc/loadavg)"
  fi
  jq -n --arg cpu "$cpu" --argjson cores "$cores" --arg os "$(go env GOOS)/$(go env GOARCH)" --arg go "$(go env GOVERSION)" --argjson load "$load" \
    '{cpu: $cpu, cores: $cores, os: $os, go: $go, load_1m_at_start: $load}'
}

run() {
  local host
  raw="$(mktemp)"
  trap 'rm -f "$raw"' EXIT
  host="$(machine)"
  (cd "$ROOT" && go test -p 1 -run '^$' -bench . -benchmem -count "$COUNT" -benchtime "$BENCHTIME" -timeout 60m "${PACKAGES[@]}") | tee "$raw" >&2
  (cd "$ROOT" && make web-deps >&2)
  (cd "$ROOT/web" && bun run build >&2)
  medians <"$raw" | jq -R -n \
    --arg commit "$(git -C "$ROOT" rev-parse --short HEAD)" \
    --argjson machine "$host" \
    --argjson count "$COUNT" --arg benchtime "$BENCHTIME" \
    --argjson first_load "$(cd "$ROOT/web" && bun scripts/size-check.mjs --bytes)" '
    {
      commit: $commit,
      machine: $machine,
      settings: {command: "make bench", count: $count, benchtime: $benchtime, statistic: "median of the runs"},
      benchmarks: (reduce (inputs | split("\t")) as [$name, $unit, $value] ({}; .[$name][$unit] = ($value | tonumber))),
      web: {first_load_gzip_bytes: $first_load, measured: "gzip -6 of web/dist/index.html and every script, module preload and stylesheet it names"}
    }'
}

case "${1:-}" in
  "") run ;;
  medians) medians ;;
  help | -h | --help) usage ;;
  *)
    usage >&2
    exit 2
    ;;
esac
