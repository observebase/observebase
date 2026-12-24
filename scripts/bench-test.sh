#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

passed=0
failed=0

check() {
  local name="$1" got="$2" want="$3"
  if [[ "$got" == "$want" ]]; then
    passed=$((passed + 1))
  else
    failed=$((failed + 1))
    printf 'FAIL %s\n  want: %s\n  got:  %s\n' "$name" "$want" "$got"
  fi
}

T=$'\t'

check "each unit's median is the middle run, and the processor suffix is dropped" \
  "$(bash "$ROOT/scripts/bench.sh" medians <<'EOF'
goos: darwin
pkg: github.com/observebase/observebase/internal/dashboards
BenchmarkGetDashboard-10    	    1900	   2125876 ns/op	      8312 resp-bytes/op	         4.000 stmts/op	  270625 B/op	     555 allocs/op
BenchmarkGetDashboard-10    	    1900	   1000000 ns/op	      8312 resp-bytes/op	         4.000 stmts/op	  270000 B/op	     555 allocs/op
BenchmarkGetDashboard-10    	    1900	   3000000 ns/op	      8312 resp-bytes/op	         4.000 stmts/op	  271000 B/op	     555 allocs/op
PASS
EOF
)" \
  "internal/dashboards BenchmarkGetDashboard${T}B/op${T}270625
internal/dashboards BenchmarkGetDashboard${T}allocs/op${T}555
internal/dashboards BenchmarkGetDashboard${T}ns/op${T}2125876
internal/dashboards BenchmarkGetDashboard${T}resp-bytes/op${T}8312
internal/dashboards BenchmarkGetDashboard${T}stmts/op${T}4.000"

check "an even number of runs takes the mean of the middle two, per sub-benchmark" \
  "$(bash "$ROOT/scripts/bench.sh" medians <<'EOF'
pkg: github.com/observebase/observebase/internal/queryproxy/proxyhttp
BenchmarkWriteCachedPanelData/series=10-10    	   31142	     70 ns/op	 357.86 MB/s
BenchmarkWriteCachedPanelData/series=10-10    	   31142	     90 ns/op	 357.86 MB/s
BenchmarkWriteCachedPanelData/series=50-10    	   8230	     300 ns/op	 372.10 MB/s
EOF
)" \
  "internal/queryproxy/proxyhttp BenchmarkWriteCachedPanelData/series=10${T}MB/s${T}357.86
internal/queryproxy/proxyhttp BenchmarkWriteCachedPanelData/series=10${T}ns/op${T}80
internal/queryproxy/proxyhttp BenchmarkWriteCachedPanelData/series=50${T}MB/s${T}372.10
internal/queryproxy/proxyhttp BenchmarkWriteCachedPanelData/series=50${T}ns/op${T}300"

mkdir -p "$work/bin" "$work/repo/scripts" "$work/repo/web"
cp "$ROOT/scripts/bench.sh" "$work/repo/scripts/bench.sh"
cat >"$work/bin/go" <<'EOF'
#!/usr/bin/env bash
case "$1" in
  env) echo "stub" ;;
  test) printf 'pkg: github.com/observebase/observebase/internal/dashboards\nBenchmarkGetDashboard-10 100 7 ns/op 4.000 stmts/op\n' ;;
esac
EOF
printf '#!/usr/bin/env bash\necho installing the web packages\n' >"$work/bin/make"
cat >"$work/bin/bun" <<'EOS'
#!/usr/bin/env bash
case "$*" in
  "run build") echo "building the web app" ;;
  "scripts/size-check.mjs --bytes") echo 4321 ;;
esac
EOS
printf '#!/usr/bin/env bash\necho abc1234\n' >"$work/bin/git"
chmod +x "$work/bin/go" "$work/bin/make" "$work/bin/bun" "$work/bin/git"
status=0
PATH="$work/bin:$PATH" bash "$work/repo/scripts/bench.sh" >"$work/run.json" 2>/dev/null || status=$?
check "a whole run exits 0 and prints only the JSON" \
  "$status $(jq -c '[.commit, .benchmarks["internal/dashboards BenchmarkGetDashboard"]["ns/op"], .web.first_load_gzip_bytes]' "$work/run.json")" \
  "0 [\"abc1234\",7,4321]"

printf 'bench: %d passed, %d failed\n' "$passed" "$failed"
[[ "$failed" == 0 ]]
