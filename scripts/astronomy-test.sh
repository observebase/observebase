#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

FAKE="$TMP/root"
A="$FAKE/deploy/astronomy"
U="$A/.upstream"
STATE="$A/.state"
BIN="$TMP/bin"
LOG="$TMP/calls.log"
mkdir -p "$FAKE/scripts" "$A" "$BIN" "$TMP/upstream/src/flagd"
cp "$ROOT/scripts/astronomy.sh" "$FAKE/scripts/astronomy.sh"
: >"$A/astronomy.env"

FLAGS='{"flags":{"adFailure":{"defaultVariant":"off","variants":{"off":false,"on":true}},"cartFailure":{"defaultVariant":"off","variants":{"off":false,"on":true,"half":0.5}}}}'
printf '%s\n' "$FLAGS" >"$TMP/upstream/src/flagd/demo.flagd.json"
: >"$TMP/upstream/.env"
git -C "$TMP/upstream" init -q
git -C "$TMP/upstream" add -A
git -C "$TMP/upstream" -c user.name=test -c user.email=test@example.com -c commit.gpgsign=false commit -q -m upstream
COMMIT="$(git -C "$TMP/upstream" rev-parse HEAD)"
printf 'UPSTREAM_REPO=file://%s\nUPSTREAM_TAG=9.9.9\nUPSTREAM_COMMIT=%s\n' "$TMP/upstream" "$COMMIT" >"$A/upstream.env"

cat >"$BIN/docker" <<'EOF'
#!/usr/bin/env bash
printf 'docker %s\n' "$*" >>"$CALLS_LOG"
case " $* " in
  *" compose version --short "*) printf '%s\n' "${FAKE_COMPOSE_VERSION-2.29.1}" ;;
  *" config --format json "*)
    if [[ " $* " == *compose.search.yaml* ]]; then
      printf '{"services":{"otel-collector":{"command":%s}}}\n' "${FAKE_SEARCH_COMMAND:-[\"--config=/a.yml\",\"--config=/etc/otelcol-config-search.yml\",\"--feature-gates=x\"]}"
    else
      printf '{"services":{"otel-collector":{"command":["--config=/a.yml","--feature-gates=x"]}}}\n'
    fi
    ;;
esac
exit "${FAKE_DOCKER_EXIT:-0}"
EOF

cat >"$BIN/curl" <<'EOF'
#!/usr/bin/env bash
url="" body="" auth=""
while (($#)); do
  case "$1" in
    -d) body="$2"; shift ;;
    -H) [[ "$2" == Authorization:* ]] && auth="$2"; shift ;;
    -X | --max-time) shift ;;
    http*) url="$1" ;;
  esac
  shift
done
printf 'curl %s %s\n' "$url" "$auth" >>"$CALLS_LOG"
uid="$(sed -E 's#.*/datasources/([^/]+)/.*#\1#' <<<"$url")"
case "$url" in
  */api/v1/datasources)
    [[ -z "${FAKE_NO_LIST:-}" ]] || exit 7
    listed='{"uid":"tempo"},{"uid":"prom"},{"uid":"ch"},{"uid":"loki"},{"uid":"jaeger"}'
    printf '{"datasources":[%s]}\n' "${FAKE_LISTED:-$listed}" ;;
  */recheck)
    if [[ " ${FAKE_UNHEALTHY:-} " == *" $uid "* ]]; then echo '{"healthy":false}'; else echo '{"healthy":true}'; fi ;;
  */query)
    if [[ " ${FAKE_EMPTY:-} " == *" $uid "* ]]; then echo '{"frames":[]}'; else echo '{"frames":[{"fields":[{"values":[1,2]}]},{"fields":[{"values":[3]}]}]}'; fi ;;
  */mcp)
    tools='[{"name":"read_file"},{"name":"grep"},{"name":"list_dir"}]'
    jq -nc --argjson tools "${FAKE_CODE_TOOLS:-$tools}" \
      '{result: {content: [{type: "text", text: ({sources: [{source: "other", tools: []}, {source: "shop-code", tools: $tools}]} | tojson)}]}}' ;;
  *) exit 22 ;;
esac
EOF

cat >"$BIN/column" <<'EOF'
#!/usr/bin/env bash
cat
EOF
chmod +x "$BIN/docker" "$BIN/curl" "$BIN/column"

passed=0
failed=0

pass() {
  passed=$((passed + 1))
}

fail() {
  failed=$((failed + 1))
  printf 'FAIL %s\n' "$1"
  shift
  printf '  %s\n' "$@"
}

astronomy() {
  local vars=()
  while [[ "$1" != -- ]]; do
    vars+=("$1")
    shift
  done
  shift
  env -u OBSERVEBASE_IMAGE -u ASTRONOMY_COMPOSE_FILES -u ASTRONOMY_STATE_DIR -u ASTRONOMY_PROJECT \
    -u OBSERVEBASE_HOST_PORT -u OBSERVEBASE_DEX_HOST_PORT -u ASTRONOMY_SHOP_HOST_PORT \
    PATH="$BIN:$PATH" CALLS_LOG="$LOG" ASTRONOMY_CHECK_WAIT=0 ${vars[@]+"${vars[@]}"} bash "$FAKE/scripts/astronomy.sh" "$@"
}

run() {
  code=0
  : >"$LOG"
  out="$("$@" 2>&1)" || code=$?
  calls="$(sed "s#$FAKE#R#g; s#$TMP#T#g" "$LOG")"
}

expect() {
  local name="$1" want_code="$2" want="$3"
  shift 3
  run "$@"
  if [[ "$code" == "$want_code" && "$out" == "$want" ]]; then
    pass
  else
    fail "$name" "want ($want_code): $want" "got  ($code): $out"
  fi
}

expect_calls() {
  local name="$1" want="$2"
  if [[ "$calls" == "$want" ]]; then
    pass
  else
    fail "$name" "want: ${want//$'\n'/ | }" "got:  ${calls//$'\n'/ | }"
  fi
}

reset() {
  rm -rf "$U" "$STATE" "$A/.env" "$TMP/state"
}

mode() {
  stat -c %a "$1" 2>/dev/null || stat -f %Lp "$1"
}

COMPOSE="compose --project-directory R/deploy/astronomy/.upstream --env-file R/deploy/astronomy/.upstream/.env --env-file R/deploy/astronomy/astronomy.env -f R/deploy/astronomy/.upstream/compose.yaml -f R/deploy/astronomy/.upstream/compose.full.yaml -f R/deploy/astronomy/compose.yaml"
BUILD="-f R/deploy/astronomy/compose.build.yaml"
SEARCH="-f R/deploy/astronomy/compose.search.yaml"
CODE="-f R/deploy/astronomy/compose.code.yaml"

usage_first_line='Usage: scripts/astronomy.sh <command>'
for args in "" help -h --help; do
  run astronomy -- $args
  if [[ "$code" == 0 && "$out" == "$usage_first_line"* && "$out" == *"compose v2.24.4 or newer"* ]]; then pass; else fail "'$args' prints the usage" "$code: ${out%%$'\n'*}"; fi
done
run astronomy -- nonsense
if [[ "$code" == 2 && "$out" == "$usage_first_line"* ]]; then pass; else fail "an unknown command prints the usage and exits 2" "$code: ${out%%$'\n'*}"; fi

expect "an unknown option is refused" 1 'astronomy: unknown option --fast' astronomy -- up --fast
expect "--code cannot be combined with --published" 1 \
  'astronomy: --code cannot be combined with --published: a released server does not read allowPrivate or approve in the MCP sources file; build the server from this checkout instead' \
  astronomy -- up --published --code

expect "a missing docker compose is reported" 1 'astronomy: docker compose is required' astronomy FAKE_COMPOSE_VERSION= -- prepare
expect "an old docker compose is refused" 1 'astronomy: docker compose 2.24.4 or newer is required, found v2.24.3' astronomy FAKE_COMPOSE_VERSION=v2.24.3 -- prepare
expect "a missing command is named" 1 'astronomy: definitely-not-a-tool is required' \
  bash -c '. "$1"; require_commands bash definitely-not-a-tool' _ "$FAKE/scripts/astronomy.sh"

reset
expect "prepare fetches the pinned upstream commit" 0 'astronomy: fetching opentelemetry-demo 9.9.9' astronomy FAKE_COMPOSE_VERSION=2.24.4 -- prepare
if [[ "$(git -C "$U" rev-parse HEAD)" == "$COMMIT" ]]; then pass; else fail "the upstream checkout is at the pinned commit"; fi
key="$(cat "$STATE/keys/astronomy.key")"
if [[ "$key" =~ ^obk_[A-Za-z0-9_-]{43}$ ]]; then pass; else fail "the key is a URL-safe obk_ key" "$key"; fi
if [[ "$(mode "$STATE/keys")/$(mode "$STATE/keys/astronomy.key")/$(mode "$STATE/flagd")/$(mode "$STATE/flagd/demo.flagd.json")" == 750/640/755/644 ]]; then
  pass
else
  fail "the key is readable by the group only and the flag file by everyone" "$(for f in "$STATE/keys" "$STATE/keys/astronomy.key" "$STATE/flagd" "$STATE/flagd/demo.flagd.json"; do echo "$f $(mode "$f")"; done)"
fi
if cmp -s "$STATE/flagd/demo.flagd.json" "$TMP/upstream/src/flagd/demo.flagd.json"; then pass; else fail "the flag file starts as the upstream one"; fi

chmod 600 "$STATE/keys/astronomy.key"
expect "a second prepare fetches nothing" 0 '' astronomy -- prepare
if [[ "$(cat "$STATE/keys/astronomy.key")" == "$key" && "$(mode "$STATE/keys/astronomy.key")" == 640 ]]; then pass; else fail "a second prepare keeps the key and restores its mode"; fi

printf 'an-old-key\n' >"$STATE/keys/astronomy.key"
expect "prepare replaces a key that the server would refuse" 0 "astronomy: $STATE/keys/astronomy.key does not hold a valid key; making a new one" astronomy -- prepare
key="$(cat "$STATE/keys/astronomy.key")"
if [[ "$key" =~ ^obk_[A-Za-z0-9_-]{43}$ && "$(mode "$STATE/keys/astronomy.key")" == 640 ]]; then pass; else fail "the new key is valid and readable by the group" "$key"; fi

git -C "$U" reset -q --hard HEAD
git -C "$U" -c user.name=test -c user.email=test@example.com -c commit.gpgsign=false commit -q --allow-empty -m local
expect "a checkout moved off the pin is reset to it" 0 'astronomy: fetching opentelemetry-demo 9.9.9' astronomy -- prepare
if [[ "$(git -C "$U" rev-parse HEAD)" == "$COMMIT" ]]; then pass; else fail "the checkout is back at the pin"; fi

expect "key prints the key file" 0 "$STATE/keys/astronomy.key" astronomy -- key
expect "ASTRONOMY_STATE_DIR moves the key" 1 "astronomy: no key yet; run 'up' first" astronomy ASTRONOMY_STATE_DIR="$TMP/state" -- key

expect "compose layers the stack's files and passes the arguments on" 0 '' astronomy -- compose ps --all
expect_calls "compose layers the stack's files and passes the arguments on" "docker $COMPOSE $BUILD ps --all"

printf 'OBSERVEBASE_LLM_PROVIDER=x\n' >"$A/.env"
expect "a local .env and extra compose files are layered last" 0 '' astronomy ASTRONOMY_COMPOSE_FILES=/x/one.yaml:/x/two.yaml -- compose ps
expect_calls "a local .env and extra compose files are layered last" \
  "docker ${COMPOSE/astronomy.env/astronomy.env --env-file R/deploy/astronomy/.env} $BUILD -f /x/one.yaml -f /x/two.yaml ps"
rm -f "$A/.env"

cat >"$BIN/env-docker" <<'EOF'
#!/usr/bin/env bash
printf '%s %s %s %s %s\n' "$COMPOSE_PROJECT_NAME" "$OBSERVEBASE_HOST_PORT" "$ASTRONOMY_SHOP_HOST_PORT" "$ASTRONOMY_STATE_DIR" "$ASTRONOMY_GID"
EOF
chmod +x "$BIN/env-docker"
expect "compose runs with the project, ports and state of the stack" 0 "observebase-astronomy 8080 58081 $STATE $(id -g)" \
  bash -c 'docker() { env-docker; }; PATH="$2:$PATH"; . "$1"; SEARCH=0; compose ps' _ "$FAKE/scripts/astronomy.sh" "$BIN"
expect "the project and ports can be overridden" 0 "demo 9080 9081 $STATE $(id -g)" \
  env ASTRONOMY_PROJECT=demo OBSERVEBASE_HOST_PORT=9080 ASTRONOMY_SHOP_HOST_PORT=9081 \
  bash -c 'docker() { env-docker; }; PATH="$2:$PATH"; . "$1"; SEARCH=0; compose ps' _ "$FAKE/scripts/astronomy.sh" "$BIN"

up_summary='The Astronomy Shop is running at http://localhost:58081
Its Jaeger UI is at http://localhost:58081/jaeger/ui and its feature flags at http://localhost:58081/feature/
Observebase is running at http://localhost:8080
Sign in as admin@example.com / password (Dex, development only)'
UP="up -d --no-build --remove-orphans --wait --wait-timeout 900"

reset
run astronomy -- up
if [[ "$code" == 0 && "$out" == "astronomy: fetching opentelemetry-demo 9.9.9
$up_summary
The service-account key is in $STATE/keys/astronomy.key" ]]; then pass; else fail "up starts the stack and says where it runs" "$code: $out"; fi
expect_calls "up builds the server, starts everything and removes the search stores" "docker compose version --short
docker $COMPOSE $BUILD build server
docker $COMPOSE $BUILD $UP
docker $COMPOSE $BUILD $SEARCH --profile search rm --stop --force elasticsearch opensearch"

run astronomy -- up --search --code
if [[ "$code" == 0 && "$out" == "$up_summary"*"The shop source is the MCP source shop-code; the server approves its 3 read-only tools at start, and make demo-check confirms it" ]]; then pass; else fail "up --code names the code source" "$code: $out"; fi
expect_calls "up --search checks the collector command and keeps the search stores" "docker compose version --short
docker $COMPOSE $BUILD $CODE config --format json
docker $COMPOSE $BUILD $SEARCH $CODE --profile search config --format json
docker $COMPOSE $BUILD $SEARCH $CODE --profile search build server
docker $COMPOSE $BUILD $SEARCH $CODE --profile search build codeserver
docker $COMPOSE $BUILD $SEARCH $CODE --profile search $UP"
if [[ -f "$STATE/code-layer" ]]; then pass; else fail "up --code marks the code layer"; fi

run astronomy FAKE_SEARCH_COMMAND='["--config=/etc/otelcol-config-search.yml"]' -- up --search
if [[ "$code" == 1 && "$out" == "astronomy: compose.search.yaml copies the collector command of the pinned upstream release and it no longer matches; update it from $U/compose.full.yaml" ]]; then
  pass
else
  fail "up --search stops when the upstream collector command changed" "$code: $out"
fi

run astronomy -- up --published
if [[ "$code" == 0 && ! -f "$STATE/code-layer" ]]; then pass; else fail "an up without --code clears the code layer" "$code"; fi
expect_calls "up --published pulls the server instead of building it" "docker compose version --short
docker $COMPOSE pull server
docker $COMPOSE $UP
docker $COMPOSE $SEARCH --profile search rm --stop --force elasticsearch opensearch"

run astronomy OBSERVEBASE_IMAGE=mine:local -- up --published
expect_calls "up --published runs a set image without pulling it" "docker compose version --short
docker $COMPOSE $UP
docker $COMPOSE $SEARCH --profile search rm --stop --force elasticsearch opensearch"

run astronomy FAKE_DOCKER_EXIT=1 -- up
if [[ "$code" != 0 && "$out" != *"is running"* ]]; then pass; else fail "a failing docker stops up" "$code: $out"; fi

expect "status lists every container of the stack" 0 '' astronomy -- status
expect_calls "status lists every container of the stack" "docker compose version --short
docker $COMPOSE $BUILD $SEARCH $CODE --profile search ps"

astronomy -- up --code >/dev/null
expect "down stops every layer and keeps the flag state" 0 '' astronomy -- down
expect_calls "down stops every layer and keeps the flag state" "docker compose version --short
docker $COMPOSE $BUILD $SEARCH $CODE --profile search down --remove-orphans"
if [[ -f "$STATE/flagd/demo.flagd.json" && ! -f "$STATE/code-layer" ]]; then pass; else fail "down keeps the flags and clears the code layer"; fi

expect "down --volumes drops the data and the flag state" 0 '' astronomy -- down --volumes
expect_calls "down --volumes drops the data and the flag state" "docker compose version --short
docker $COMPOSE $BUILD $SEARCH $CODE --profile search down --remove-orphans --volumes"
if [[ ! -f "$STATE/flagd/demo.flagd.json" ]]; then pass; else fail "down --volumes removes the flag file"; fi

reset
expect "down without an upstream checkout stops the project by name" 0 '' astronomy -- down
expect_calls "down without an upstream checkout stops the project by name" "docker compose version --short
docker compose --project-name observebase-astronomy down --remove-orphans"
expect "status without an upstream checkout says nothing runs" 1 'astronomy: nothing is running: no upstream checkout' astronomy -- status

expect "flag needs a flag file" 1 "astronomy: no flag file; run 'up' first" astronomy -- flag
expect "flag-reset needs a flag file" 1 "astronomy: no flag file; run 'up' first" astronomy -- flag-reset
expect "check needs a key" 1 "astronomy: no key yet; run 'up' first" astronomy -- check

astronomy -- prepare >/dev/null
expect "flag lists every flag with its variant and choices" 0 $'adFailure\toff\toff,on\ncartFailure\toff\thalf,off,on' astronomy -- flag
expect "flag sets a flag on by default" 0 'adFailure is now on; flagd reloads the file within a few seconds' astronomy -- flag adFailure
expect "flag sets a named variant" 0 'cartFailure is now half; flagd reloads the file within a few seconds' astronomy -- flag cartFailure half
expect "the flag file holds the new variants" 0 'on half' jq -r '[.flags[].defaultVariant] | join(" ")' "$STATE/flagd/demo.flagd.json"
if [[ "$(mode "$STATE/flagd/demo.flagd.json")" == 644 && -z "$(find "$STATE/flagd" -name 'demo.flagd.json.*')" ]]; then pass; else fail "the flag file stays world-readable and no temporary file is left"; fi
flag_variants() {
  jq -r '[.flags | to_entries[] | "\(.key)=\(.value.defaultVariant) of \(.value.variants | keys | join(","))"] | sort | join("; ")' "$STATE/flagd/demo.flagd.json"
}
printf '%s\n' '{"flags":{"adFailure":{"defaultVariant":"on","variants":{"off":false,"on":true}}}}' >"$STATE/flagd/demo.flagd.json"
astronomy -- prepare >/dev/null
expect "prepare adds the new flags of a release and keeps the ones that were set" 0 'adFailure=on of off,on; cartFailure=off of half,off,on' flag_variants
if [[ "$(mode "$STATE/flagd/demo.flagd.json")" == 644 && -z "$(find "$STATE/flagd" -name 'demo.flagd.json.*')" ]]; then pass; else fail "the updated flag file stays world-readable and no temporary file is left"; fi
printf '%s\n' '{"flags":{"adFailure":{"defaultVariant":"slow","variants":{"off":false,"slow":1}},"cartFailure":{"defaultVariant":"on","variants":{"off":false,"on":true}}}}' >"$STATE/flagd/demo.flagd.json"
astronomy -- prepare >/dev/null
expect "prepare takes the changed variants of a release and keeps a set variant that still exists" 0 'adFailure=off of off,on; cartFailure=on of half,off,on' flag_variants
printf '{"flags":{},}\n' >"$STATE/flagd/demo.flagd.json"
run astronomy -- prepare
if [[ "$code" == 1 && "$out" == *"run 'flag-reset' to replace it" && -z "$(find "$STATE/flagd" -name 'demo.flagd.json.*')" ]]; then pass; else fail "a damaged flag file stops prepare and names flag-reset" "$code: $out"; fi
expect "a damaged flag file does not stop status" 0 '' astronomy -- status
expect "a damaged flag file does not stop down" 0 '' astronomy -- down
astronomy -- flag-reset >/dev/null
expect "an unknown flag is refused" 1 "astronomy: no flag named nope; run 'flag' to list them" astronomy -- flag nope
expect "an unknown variant names the variants" 1 'astronomy: cartFailure has no variant full; it has half, off, on' astronomy -- flag cartFailure full
expect "flag-reset restores the upstream flags" 0 'every flag is back to the upstream release; flagd reloads the file within a few seconds' astronomy -- flag-reset
if cmp -s "$STATE/flagd/demo.flagd.json" "$TMP/upstream/src/flagd/demo.flagd.json" && [[ "$(mode "$STATE/flagd/demo.flagd.json")" == 644 ]]; then pass; else fail "flag-reset writes the upstream file world-readable"; fi
rm -rf "$U"
expect "flag-reset needs the upstream checkout" 1 "astronomy: no upstream checkout; run 'up' first" astronomy -- flag-reset

key="$(cat "$STATE/keys/astronomy.key")"
check_ok='datasources: ch jaeger loki prom tempo
ok   prom     healthy, shop span metrics: 3 rows
ok   ch       healthy, frontend log lines: 3 rows
ok   ch       healthy, frontend spans: 3 rows
ok   loki     healthy, frontend log lines: 3 rows
ok   tempo    healthy, frontend traces: 3 rows
ok   jaeger   healthy, frontend traces: 3 rows'
expect "check reads every datasource through the API" 0 "$check_ok" astronomy -- check
if [[ "$(grep -c "Authorization: Bearer $key\$" "$LOG")" == "$(grep -c '' "$LOG")" ]]; then pass; else fail "every check call sends the service-account key" "$calls"; fi
if grep -q 'curl http://localhost:8080/api/v1/datasources/prom/query' "$LOG"; then pass; else fail "check queries the server on its host port"; fi

expect "check reports an unhealthy datasource and a datasource without data" 1 \
  'datasources: ch jaeger loki prom tempo
ok   prom     healthy, shop span metrics: 3 rows
ok   ch       healthy, frontend log lines: 3 rows
ok   ch       healthy, frontend spans: 3 rows
FAIL loki     unhealthy
FAIL tempo    healthy, but no frontend traces
ok   jaeger   healthy, frontend traces: 3 rows' astronomy FAKE_UNHEALTHY=loki FAKE_EMPTY=tempo -- check
expect "check --search needs the search datasources in the list" 1 "$check_ok
FAIL es       not in the datasource list
FAIL os       not in the datasource list" astronomy -- check --search
expect "check --search reads the search datasources" 0 "datasources: ch es jaeger loki os prom tempo
${check_ok#*$'\n'}
ok   es       healthy, frontend log lines: 3 rows
ok   os       healthy, frontend log lines: 3 rows" \
  astronomy FAKE_LISTED='{"uid":"prom"},{"uid":"ch"},{"uid":"loki"},{"uid":"tempo"},{"uid":"jaeger"},{"uid":"es"},{"uid":"os"}' -- check --search
expect "check fails when the datasource list is unavailable" 1 'FAIL list     the datasource list is not available at http://localhost:8080' astronomy FAKE_NO_LIST=1 -- check
expect "check --code confirms the code source offers its tools" 0 "$check_ok
ok   shop-code offers list_dir read_file grep" astronomy -- check --code
: >"$STATE/code-layer"
expect "check reads the code source when the stack runs with it" 1 "$check_ok
FAIL shop-code does not offer list_dir read_file grep" astronomy FAKE_CODE_TOOLS='[{"name":"read_file"}]' -- check

expect "the search command matches when only the search config is added" 0 '' \
  bash -c '. "$1"; search_command_matches "[\"a\",\"b\"]" "[\"a\",\"--config=/etc/otelcol-config-search.yml\",\"b\"]"' _ "$FAKE/scripts/astronomy.sh"
expect "the search command does not match when anything else changed" 1 '' \
  bash -c '. "$1"; search_command_matches "[\"a\",\"b\"]" "[\"b\",\"a\",\"--config=/etc/otelcol-config-search.yml\"]"' _ "$FAKE/scripts/astronomy.sh"
expect "the search command does not match without the search config" 1 '' \
  bash -c '. "$1"; search_command_matches "[\"a\"]" "[\"a\"]"' _ "$FAKE/scripts/astronomy.sh"

printf 'astronomy-test.sh: %d passed, %d failed\n' "$passed" "$failed"
((failed == 0))
