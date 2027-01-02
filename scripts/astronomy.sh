#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ASTRONOMY_DIR="$ROOT/deploy/astronomy"
UPSTREAM_DIR="$ASTRONOMY_DIR/.upstream"
STATE_DIR="${ASTRONOMY_STATE_DIR:-$ASTRONOMY_DIR/.state}"
PROJECT="${ASTRONOMY_PROJECT:-observebase-astronomy}"
MIN_COMPOSE="2.24.4"
WAIT_TIMEOUT=900
CHECK_WAIT="${ASTRONOMY_CHECK_WAIT:-180}"

export OBSERVEBASE_HOST_PORT="${OBSERVEBASE_HOST_PORT:-8080}"
export OBSERVEBASE_DEX_HOST_PORT="${OBSERVEBASE_DEX_HOST_PORT:-55556}"
export ASTRONOMY_SHOP_HOST_PORT="${ASTRONOMY_SHOP_HOST_PORT:-58081}"
export ASTRONOMY_DIR
export ASTRONOMY_STATE_DIR="$STATE_DIR"
ASTRONOMY_GID="$(id -g)"
export ASTRONOMY_GID
export OBSERVEBASE_COMPOSE_DIR="$ROOT/deploy/compose"
export OTEL_COLLECTOR_CONFIG_EXTRAS="$ASTRONOMY_DIR/otelcol/config.yaml"
export COMPOSE_PROJECT_NAME="$PROJECT"

SERVER="http://localhost:${OBSERVEBASE_HOST_PORT}"
KEY_FILE="$STATE_DIR/keys/astronomy.key"
CODE_MARKER="$STATE_DIR/code-layer"
CODE_SOURCE=shop-code
CODE_TOOLS=(list_dir read_file grep)
FLAGS_FILE="$STATE_DIR/flagd/demo.flagd.json"
FLAGS_FILE_MODE=644
SEARCH_CONFIG_ARG="--config=/etc/otelcol-config-search.yml"
PUBLISHED=0
CODE=0

usage() {
  cat <<EOF
Usage: scripts/astronomy.sh <command>

  up [--search] [--code] [--published]
                      fetch the pinned upstream release if needed, build the server image from
                      this checkout (or pull the published one with --published), then start the
                      shop and the Observebase stack and wait until everything is healthy;
                      --search adds Elasticsearch and OpenSearch and feeds them the shop's logs;
                      --code adds a read-only code server over the shop's source and registers it as
                      the MCP source shop-code, whose read-only tools the server approves at
                      start; it needs the server built from this checkout, so it cannot be combined
                      with --published
  down [--volumes]    stop the stack; --volumes also drops its data and the flag state
  status              list the containers
  check [--search] [--code]
                      check the health of every datasource through the Observebase API and
                      read one row of the shop's data from each; when the stack was started with
                      --code (or with --code here) check that shop-code offers its tools too
  flag [<name> [<variant>]]
                      without a name, list the feature flags and their variants;
                      with one, set it to <variant> (default 'on'); 'off' switches it off
  flag-reset          set every flag back to the variant of the pinned upstream release
  key                 print the path of the file that holds the service-account key
  prepare             fetch the pinned upstream release and create the state directory, which
                      'compose' needs before its first call
  compose <args>      run docker compose with this stack's files and project

Environment:
  ASTRONOMY_PROJECT           the compose project name (default observebase-astronomy)
  ASTRONOMY_STATE_DIR         where the key and the flag file live (default deploy/astronomy/.state)
  ASTRONOMY_COMPOSE_FILES     more compose files to layer on top, separated by colons
  OBSERVEBASE_HOST_PORT      host port of the server (default 8080)
  OBSERVEBASE_DEX_HOST_PORT  host port of Dex (default 55556)
  ASTRONOMY_SHOP_HOST_PORT    host port of the shop, its Jaeger UI and its flag UI (default 58081)
  OBSERVEBASE_IMAGE          the server image: the tag a build gets (default
                              observebase-astronomy-server:local), or the image --published runs,
                              never pulled when you set it, so it can be a local build
                              (default ghcr.io/observebase/observebase:latest)

Model provider: put OBSERVEBASE_LLM_PROVIDER, OBSERVEBASE_LLM_MODEL and
OBSERVEBASE_LLM_API_KEY in deploy/astronomy/.env (git-ignored), then run 'up' again.

Requirements: docker with compose v${MIN_COMPOSE} or newer, git, curl, jq and openssl.
EOF
}

die() {
  printf 'astronomy: %s\n' "$1" >&2
  exit 1
}

require_commands() {
  local tool
  for tool in "$@"; do
    command -v "$tool" >/dev/null 2>&1 || die "$tool is required"
  done
}

check_tools() {
  local version
  require_commands docker git curl jq openssl
  version="$(docker compose version --short 2>/dev/null || true)"
  [[ -n "$version" ]] || die "docker compose is required"
  [[ "$(printf '%s\n%s\n' "$MIN_COMPOSE" "${version#v}" | sort -V | head -n 1)" == "$MIN_COMPOSE" ]] ||
    die "docker compose $MIN_COMPOSE or newer is required, found $version"
}

fetch_upstream() {
  # shellcheck source=/dev/null
  . "$ASTRONOMY_DIR/upstream.env"
  if [[ ! -d "$UPSTREAM_DIR/.git" ]]; then
    git init -q "$UPSTREAM_DIR"
    git -C "$UPSTREAM_DIR" remote add origin "$UPSTREAM_REPO"
  fi
  if [[ "$(git -C "$UPSTREAM_DIR" rev-parse -q --verify HEAD 2>/dev/null || true)" != "$UPSTREAM_COMMIT" ]]; then
    printf 'astronomy: fetching opentelemetry-demo %s\n' "$UPSTREAM_TAG"
    git -C "$UPSTREAM_DIR" fetch -q --depth 1 origin "$UPSTREAM_COMMIT"
  fi
  git -C "$UPSTREAM_DIR" reset -q --hard "$UPSTREAM_COMMIT"
  [[ "$(git -C "$UPSTREAM_DIR" rev-parse HEAD)" == "$UPSTREAM_COMMIT" ]] ||
    die "the upstream checkout is not at $UPSTREAM_COMMIT"
}

merge_flags() {
  jq -s '.[0].flags as $set | .[1].flags as $upstream
    | .[0].flags = $set + ($upstream | with_entries(
        $set[.key] as $flag
        | if $flag.variants == .value.variants then .value = $flag
          elif .value.variants | has($flag.defaultVariant // "") then .value.defaultVariant = $flag.defaultVariant
          else . end))
    | .[0]' "$FLAGS_FILE" "$UPSTREAM_DIR/src/flagd/demo.flagd.json"
}

same_json() {
  jq -es '.[0] == .[1]' "$1" "$2" >/dev/null
}

update_flags() {
  local updated
  updated="$(mktemp "$FLAGS_FILE.XXXXXX")"
  if ! merge_flags >"$updated"; then
    rm -f "$updated"
    die "could not update $FLAGS_FILE to the flags of the upstream release; run 'flag-reset' to replace it"
  fi
  if same_json "$FLAGS_FILE" "$updated"; then
    rm -f "$updated"
    return
  fi
  chmod "$FLAGS_FILE_MODE" "$updated"
  mv "$updated" "$FLAGS_FILE"
}

has_valid_key() {
  [[ "$(cat "$KEY_FILE")" =~ ^obk_[A-Za-z0-9_-]{43}$ ]]
}

prepare_state() {
  local gid
  gid="$(id -g)"
  mkdir -p "$STATE_DIR/keys" "$STATE_DIR/flagd"
  chgrp "$gid" "$STATE_DIR/keys"
  chmod 750 "$STATE_DIR/keys"
  chmod 755 "$STATE_DIR/flagd"
  if [[ -f "$KEY_FILE" ]] && ! has_valid_key; then
    printf 'astronomy: %s does not hold a valid key; making a new one\n' "$KEY_FILE" >&2
    rm "$KEY_FILE"
  fi
  if [[ ! -f "$KEY_FILE" ]]; then
    printf 'obk_%s\n' "$(openssl rand -base64 32 | tr '+/' '-_' | tr -d '=\n')" >"$KEY_FILE"
  fi
  chgrp "$gid" "$KEY_FILE"
  chmod 640 "$KEY_FILE"
  if [[ ! -f "$FLAGS_FILE" ]]; then
    cp "$UPSTREAM_DIR/src/flagd/demo.flagd.json" "$FLAGS_FILE"
    chmod "$FLAGS_FILE_MODE" "$FLAGS_FILE"
  fi
}

compose() {
  local files=(-f "$UPSTREAM_DIR/compose.yaml" -f "$UPSTREAM_DIR/compose.full.yaml" -f "$ASTRONOMY_DIR/compose.yaml")
  if [[ "$PUBLISHED" != 1 ]]; then files+=(-f "$ASTRONOMY_DIR/compose.build.yaml"); fi
  local envs=(--env-file "$UPSTREAM_DIR/.env" --env-file "$ASTRONOMY_DIR/astronomy.env")
  local profiles=() extra extras=()
  if [[ "$SEARCH" == 1 ]]; then
    files+=(-f "$ASTRONOMY_DIR/compose.search.yaml")
    profiles+=(--profile search)
  fi
  if [[ "$CODE" == 1 ]]; then files+=(-f "$ASTRONOMY_DIR/compose.code.yaml"); fi
  IFS=: read -r -a extras <<<"${ASTRONOMY_COMPOSE_FILES:-}"
  for extra in ${extras[@]+"${extras[@]}"}; do
    files+=(-f "$extra")
  done
  if [[ -f "$ASTRONOMY_DIR/.env" ]]; then envs+=(--env-file "$ASTRONOMY_DIR/.env"); fi
  docker compose --project-directory "$UPSTREAM_DIR" "${envs[@]}" "${files[@]}" ${profiles[@]+"${profiles[@]}"} "$@"
}

parse_options() {
  SEARCH=0
  CODE=0
  VOLUMES=0
  PUBLISHED=0
  local arg
  for arg in "$@"; do
    case "$arg" in
      --search) SEARCH=1 ;;
      --code) CODE=1 ;;
      --volumes) VOLUMES=1 ;;
      --published) PUBLISHED=1 ;;
      *) die "unknown option $arg" ;;
    esac
  done
  if [[ "$CODE" == 1 && "$PUBLISHED" == 1 ]]; then
    die "--code cannot be combined with --published: a released server does not read allowPrivate or approve in the MCP sources file; build the server from this checkout instead"
  fi
}

search_command_matches() {
  jq -ne --argjson plain "$1" --argjson searched "$2" --arg extra "$SEARCH_CONFIG_ARG" \
    '($searched | index($extra)) != null and ($searched | map(select(. != $extra))) == $plain' >/dev/null
}

collector_command() {
  compose config --format json 2>/dev/null | jq -c '.services["otel-collector"].command'
}

verify_search_command() {
  local plain searched
  plain="$(SEARCH=0 collector_command)"
  searched="$(SEARCH=1 collector_command)"
  search_command_matches "$plain" "$searched" ||
    die "compose.search.yaml copies the collector command of the pinned upstream release and it no longer matches; update it from $UPSTREAM_DIR/compose.full.yaml"
}

remove_search_stores() {
  local SEARCH=1
  compose rm --stop --force elasticsearch opensearch
}

pull_published() {
  if [[ -z "${OBSERVEBASE_IMAGE:-}" ]]; then compose pull server; fi
}

cmd_up() {
  parse_options "$@"
  check_tools
  fetch_upstream
  prepare_state
  update_flags
  if [[ "$SEARCH" == 1 ]]; then verify_search_command; fi
  if [[ "$PUBLISHED" == 1 ]]; then
    pull_published
  else
    export OBSERVEBASE_IMAGE="${OBSERVEBASE_IMAGE:-observebase-astronomy-server:local}"
    compose build server
  fi
  if [[ "$CODE" == 1 ]]; then compose build codeserver; fi
  compose up -d --no-build --remove-orphans --wait --wait-timeout "$WAIT_TIMEOUT"
  if [[ "$SEARCH" == 0 ]]; then remove_search_stores; fi
  mark_code_layer
  cat <<EOF
The Astronomy Shop is running at http://localhost:${ASTRONOMY_SHOP_HOST_PORT}
Its Jaeger UI is at http://localhost:${ASTRONOMY_SHOP_HOST_PORT}/jaeger/ui and its feature flags at http://localhost:${ASTRONOMY_SHOP_HOST_PORT}/feature/
Observebase is running at ${SERVER}
Sign in as admin@example.com / password (Dex, development only)
The service-account key is in ${KEY_FILE}
EOF
  if [[ "$CODE" == 1 ]]; then printf 'The shop source is the MCP source %s; the server approves its %s read-only tools at start, and make demo-check confirms it\n' "$CODE_SOURCE" "${#CODE_TOOLS[@]}"; fi
}

cmd_down() {
  parse_options "$@"
  check_tools
  local args=(--remove-orphans)
  if [[ "$VOLUMES" == 1 ]]; then args+=(--volumes); fi
  if [[ -d "$UPSTREAM_DIR/.git" ]]; then
    SEARCH=1
    CODE=1
    prepare_state
    compose down "${args[@]}"
  else
    docker compose --project-name "$PROJECT" down "${args[@]}"
  fi
  rm -f "$CODE_MARKER"
  if [[ "$VOLUMES" == 1 ]]; then rm -f "$FLAGS_FILE"; fi
}

cmd_status() {
  parse_options
  SEARCH=1
  CODE=1
  check_tools
  [[ -d "$UPSTREAM_DIR/.git" ]] || die "nothing is running: no upstream checkout"
  prepare_state
  compose ps
}

api() {
  curl -fsS --max-time 30 -H "Authorization: Bearer $(cat "$KEY_FILE")" "$@"
}

mark_code_layer() {
  if [[ "$CODE" == 1 ]]; then : >"$CODE_MARKER"; else rm -f "$CODE_MARKER"; fi
}

code_offers() {
  api -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
    -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_mcp_sources","arguments":{}}}' \
    "$SERVER/mcp" | jq -r --arg source "$CODE_SOURCE" \
    '(.result.structuredContent // (.result.content[0].text | fromjson? // empty)) | .sources[]? | select(.source == $source) | [.tools[].name] | sort | join(" ")'
}

offers_code_tools() {
  [[ "$1" == "$(printf '%s\n' "${CODE_TOOLS[@]}" | sort | tr '\n' ' ' | sed 's/ $//')" ]]
}

check_code() {
  local offers deadline=$((SECONDS + CHECK_WAIT))
  until offers="$(code_offers 2>/dev/null)" && offers_code_tools "$offers"; do
    if ((SECONDS >= deadline)); then
      printf 'FAIL %-8s does not offer %s\n' "$CODE_SOURCE" "${CODE_TOOLS[*]}"
      return 1
    fi
    sleep 3
  done
  printf 'ok   %-8s offers %s\n' "$CODE_SOURCE" "${CODE_TOOLS[*]}"
}

datasource_healthy() {
  [[ "$(api -X POST "$SERVER/api/v1/datasources/$1/recheck" | jq -r '.healthy')" == true ]]
}

datasource_rows() {
  local body
  body="$(jq -n --arg q "$2" '{query: $q, kind: "instant", from: "now-15m", to: "now", limit: 5}')"
  api -H 'Content-Type: application/json' -d "$body" "$SERVER/api/v1/datasources/$1/query" |
    jq '[.frames[].fields[0].values | length] | add // 0'
}

check_datasource() {
  local uid="$1" what="$2" query="$3" deadline=$((SECONDS + CHECK_WAIT)) rows=0
  if [[ " $LISTED " != *" $uid "* ]]; then
    printf 'FAIL %-8s not in the datasource list\n' "$uid"
    return 1
  fi
  until datasource_healthy "$uid" 2>/dev/null; do
    if ((SECONDS >= deadline)); then
      printf 'FAIL %-8s unhealthy\n' "$uid"
      return 1
    fi
    sleep 3
  done
  until rows="$(datasource_rows "$uid" "$query" 2>/dev/null)" && ((rows > 0)); do
    if ((SECONDS >= deadline)); then
      printf 'FAIL %-8s healthy, but no %s\n' "$uid" "$what"
      return 1
    fi
    sleep 3
  done
  printf 'ok   %-8s healthy, %s: %s rows\n' "$uid" "$what" "$rows"
}

list_datasources() {
  api "$SERVER/api/v1/datasources" | jq -r '[.datasources[].uid] | sort | join(" ")'
}

cmd_check() {
  parse_options "$@"
  require_commands curl jq
  [[ -f "$KEY_FILE" ]] || die "no key yet; run 'up' first"
  local failed=0 deadline=$((SECONDS + CHECK_WAIT))
  until LISTED="$(list_datasources 2>/dev/null)"; do
    if ((SECONDS >= deadline)); then
      printf 'FAIL %-8s the datasource list is not available at %s\n' "list" "$SERVER"
      return 1
    fi
    sleep 3
  done
  printf 'datasources: %s\n' "$LISTED"
  check_datasource prom "shop span metrics" 'sum(traces_span_metrics_calls_total{service_name="frontend"})' || failed=1
  check_datasource ch "frontend log lines" "SELECT Timestamp, Body FROM otel_logs WHERE ServiceName = 'frontend' AND \$__timeFilter(Timestamp) LIMIT 5" || failed=1
  check_datasource ch "frontend spans" "SELECT TraceId, SpanName FROM otel_traces WHERE ServiceName = 'frontend' AND \$__timeFilter(Timestamp) LIMIT 5" || failed=1
  check_datasource loki "frontend log lines" '{service_name="frontend"}' || failed=1
  check_datasource tempo "frontend traces" '{ resource.service.name = "frontend" }' || failed=1
  check_datasource jaeger "frontend traces" 'service=frontend minDuration=0s' || failed=1
  if [[ "$SEARCH" == 1 ]]; then
    check_datasource es "frontend log lines" 'service.name: "frontend"' || failed=1
    check_datasource os "frontend log lines" 'resource.service.name: "frontend"' || failed=1
  fi
  if [[ "$CODE" == 1 || -f "$CODE_MARKER" ]]; then check_code || failed=1; fi
  return "$failed"
}

cmd_flag() {
  [[ -f "$FLAGS_FILE" ]] || die "no flag file; run 'up' first"
  local name="${1:-}" variant="${2:-on}" updated
  if [[ -z "$name" ]]; then
    jq -r '.flags | to_entries[] | [.key, .value.defaultVariant, (.value.variants | keys | join(","))] | @tsv' "$FLAGS_FILE" |
      column -t -s "$(printf '\t')"
    return
  fi
  jq -e --arg f "$name" '.flags | has($f)' "$FLAGS_FILE" >/dev/null || die "no flag named $name; run 'flag' to list them"
  jq -e --arg f "$name" --arg v "$variant" '.flags[$f].variants | has($v)' "$FLAGS_FILE" >/dev/null ||
    die "$name has no variant $variant; it has $(jq -r --arg f "$name" '.flags[$f].variants | keys | join(", ")' "$FLAGS_FILE")"
  updated="$(mktemp "$FLAGS_FILE.XXXXXX")"
  if ! jq --arg f "$name" --arg v "$variant" '.flags[$f].defaultVariant = $v' "$FLAGS_FILE" >"$updated"; then
    rm -f "$updated"
    die "could not write the new flag file"
  fi
  chmod "$FLAGS_FILE_MODE" "$updated"
  mv "$updated" "$FLAGS_FILE"
  printf '%s is now %s; flagd reloads the file within a few seconds\n' "$name" "$variant"
}

cmd_flag_reset() {
  [[ -f "$FLAGS_FILE" ]] || die "no flag file; run 'up' first"
  [[ -f "$UPSTREAM_DIR/src/flagd/demo.flagd.json" ]] || die "no upstream checkout; run 'up' first"
  local restored
  restored="$(mktemp "$FLAGS_FILE.XXXXXX")"
  cp "$UPSTREAM_DIR/src/flagd/demo.flagd.json" "$restored"
  chmod "$FLAGS_FILE_MODE" "$restored"
  mv "$restored" "$FLAGS_FILE"
  printf 'every flag is back to the upstream release; flagd reloads the file within a few seconds\n'
}

cmd_prepare() {
  check_tools
  fetch_upstream
  prepare_state
  update_flags
}

cmd_compose() {
  SEARCH=0
  compose "$@"
}

cmd_key() {
  [[ -f "$KEY_FILE" ]] || die "no key yet; run 'up' first"
  printf '%s\n' "$KEY_FILE"
}

main() {
  local command="${1:-}"
  if [[ $# -gt 0 ]]; then shift; fi
  case "$command" in
    up) cmd_up "$@" ;;
    down) cmd_down "$@" ;;
    status) cmd_status ;;
    check) cmd_check "$@" ;;
    flag) cmd_flag "$@" ;;
    flag-reset) cmd_flag_reset ;;
    key) cmd_key ;;
    prepare) cmd_prepare ;;
    compose) cmd_compose "$@" ;;
    -h | --help | help | "") usage ;;
    *)
      usage >&2
      exit 2
      ;;
  esac
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then main "$@"; fi
