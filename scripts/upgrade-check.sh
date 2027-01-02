#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PORT="${UPGRADE_CHECK_PORT:-38090}"
START_SECONDS="${UPGRADE_CHECK_START_SECONDS:-120}"
BASE="http://127.0.0.1:$PORT"
POSTGRES="observebase-upgrade-check-$$"
PRIVATE_MIGRATION='/000(0[2-9]|[1-3][0-9]|4[0-7])_[^/]*$'

# shellcheck source=scripts/redact.sh
. "$ROOT/scripts/redact.sh"

usage() {
  cat <<USAGE
Usage: scripts/upgrade-check.sh [<commit or tag>]
       scripts/upgrade-check.sh previous
       scripts/upgrade-check.sh lost <before.json> <after.json>

Starts the server of an earlier release on an empty Postgres, writes through its API, starts
the server of this checkout on the same database, and fails when an answer lost anything or
a migration did not apply. Without a commit it takes the newest release tag, and passes when
no release has a database that this server upgrades.
  previous    print that release tag, or nothing
  lost        print the path of every value of one JSON document that another does not hold
USAGE
}

fail() {
  printf 'upgrade-check: %s\n' "$1" | redact >&2
  exit 1
}

releases() {
  if [[ "$(git -C "$ROOT" rev-parse --is-shallow-repository)" != false ]]; then
    fail "this is a shallow clone, which can lack the release tags; fetch the whole history first"
  fi
  git -C "$ROOT" tag --list 'v*' --sort=-version:refname | { grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' || true; }
}

is_private() {
  local files
  files="$(git -C "$ROOT" ls-tree --name-only "$1" internal/db/migrations/)"
  grep -qE "$PRIVATE_MIGRATION" <<<"$files"
}

previous() {
  local tags tag
  tags="$(releases)" || return 1
  for tag in $tags; do
    if ! is_private "$tag"; then
      echo "$tag"
      return
    fi
    echo "upgrade-check: $tag is a private version, whose databases this server refuses" >&2
  done
}

lost() {
  jq -rn --slurpfile before "$1" --slurpfile after "$2" '
    def lost($new; $path):
      if type == "object" then
        . as $old | keys[] as $key
        | if ($new | type) == "object" and ($new | has($key)) then $old[$key] | lost($new[$key]; $path + "." + $key)
          else $path + "." + $key end
      elif type == "array" then
        . as $old | range(length) as $i
        | if ($new | type) == "array" and any($new[]; . as $item | [$old[$i] | lost($item; "")] == []) then empty
          else $path + "[\($i)]" end
      elif . == $new then empty
      else $path end;
    $before[0] | lost($after[0]; "")'
}

build() {
  local tree="$1" binary="$2"
  if [[ -f "$tree/ee/go.mod" ]]; then
    (cd "$tree/ee" && go build -buildvcs=false -o "$binary" ./cmd/observebase-ee)
  else
    (cd "$tree" && go build -buildvcs=false -o "$binary" ./cmd/observebase-server)
  fi
}

query() {
  docker exec "$POSTGRES" psql -h 127.0.0.1 -U observebase -d observebase -v ON_ERROR_STOP=1 -qAtX -c "$1"
}

start_postgres() {
  local image tries=0
  image="$(awk '$1 == "image:" && $2 ~ /^postgres:/ { print $2; exit }' "$ROOT/deploy/compose/compose.yaml")"
  docker run --detach --name "$POSTGRES" --tmpfs /var/lib/postgresql --publish 127.0.0.1::5432 \
    --env POSTGRES_USER=observebase --env POSTGRES_PASSWORD=observebase --env POSTGRES_DB=observebase "$image" >/dev/null
  until query 'SELECT 1' >/dev/null 2>&1; do
    tries=$((tries + 1))
    ((tries < 60)) || fail "Postgres did not start"
    sleep 1
  done
  DATABASE_URL="postgres://observebase:observebase@$(docker port "$POSTGRES" 5432/tcp | head -n 1)/observebase?sslmode=disable"
}

start_server() {
  local name="$1" waited=0
  LOG="$TMP/$name.log"
  ! curl -s -o /dev/null "$BASE/readyz" || fail "something already answers on $BASE; set UPGRADE_CHECK_PORT"
  (
    cd "$TMP"
    exec env -i PATH="$PATH" HOME="$TMP" OBSERVEBASE_DATABASE_URL="$DATABASE_URL" OBSERVEBASE_HTTP_ADDR="127.0.0.1:$PORT" \
      OBSERVEBASE_DATA_DIR="$TMP/data" OBSERVEBASE_METRICS=false "$TMP/$name"
  ) >"$LOG" 2>&1 &
  SERVER=$!
  until curl -sf -o /dev/null "$BASE/readyz"; do
    if ! kill -0 "$SERVER" 2>/dev/null || ((waited >= START_SECONDS)); then
      tail -n 20 "$LOG" | redact >&2
      fail "the $name server did not become ready"
    fi
    waited=$((waited + 1))
    sleep 1
  done
}

stop_server() {
  kill -TERM "$SERVER"
  wait "$SERVER" || fail "the server did not stop cleanly"
  SERVER=""
}

api() {
  local method="$1" path="$2" body="${3:-}" answer
  answer="$(curl -sS --fail-with-body -b "$TMP/cookies" -c "$TMP/cookies" -X "$method" -H "Origin: $BASE" \
    ${body:+-H "Content-Type: application/json" --data "$body"} "$BASE/api/v1$path")" || fail "$method $path: $answer"
  printf '%s' "$answer"
}

board() {
  jq -cn --arg text "$1" '{specVersion: "0", title: "Checkout", time: {from: "now-15m", to: "now"},
    panels: [{id: "note", type: "text", title: "Note", gridPos: {x: 0, y: 0, w: 6, h: 4}, content: $text}]}'
}

write_data() {
  local setup folder dashboard observation account thread run
  setup="$(sed -nE 's/.*#setup=([A-Za-z0-9_-]+).*/\1/p' "$LOG" | tail -n 1)"
  [[ -n "$setup" ]] || fail "the old server logged no setup link"
  api POST /auth/link "$(jq -cn --arg token "$setup" '{token: $token, email: "ada@example.com", name: "Ada"}')"
  folder="$(api POST /folders '{"title": "Shop"}' | jq -r .id)"
  dashboard="$(api POST /dashboards "$(jq -cn --argjson spec "$(board first)" --arg folder "$folder" '{spec: $spec, folder_id: $folder}')" | jq -r .dashboard.id)"
  api POST "/dashboards/$dashboard/versions" "$(jq -cn --argjson spec "$(board second)" '{spec: $spec, summary: "Say more", parent_version: 1}')" >/dev/null
  observation="$(api POST /observations "$(jq -cn --arg folder "$folder" '{title: "Slow checkout", folder_id: $folder, first_block: {kind: "text", body: {markdown: "It began at noon."}}}')" | jq -r .observation.id)"
  account="$(api POST /service-accounts '{"name": "shop-bot", "role": "editor"}' | jq -r .id)"
  api PATCH "/service-accounts/$account" '{"takes_runs": true}' >/dev/null
  KEY="$(api POST "/service-accounts/$account/keys" '{"name": "shop-key"}' | jq -r .token)"
  thread="$(api POST /threads "$(jq -cn --arg target "dashboard:$dashboard" --arg body "@[shop-bot](service_account:$account) What changed?" '{target: $target, body: $body}')")"
  run="$(jq -r '.message.run.id // empty' <<<"$thread")"
  [[ -n "$run" ]] || fail "the question started no run"
  READS=(/users /folders "/dashboards/$dashboard" "/dashboards/$dashboard/versions" "/dashboards/$dashboard/versions/1"
    "/dashboards/$dashboard/versions/2" "/observations/$observation" "/service-accounts" "/service-accounts/$account/keys"
    "/threads?target=dashboard:$dashboard" "/threads/$(jq -r .thread.id <<<"$thread")/messages" "/runs/$run" "/activity?limit=100")
}

read_data() {
  local into="$1" i
  mkdir -p "$into"
  for i in "${!READS[@]}"; do
    api GET "${READS[i]}" | jq 'del(.. | .last_seen_at?, .last_login_at?, .last_used_at?)' >"$into/$i.json"
  done
}

use_key() {
  curl -sS --fail-with-body -H "Authorization: Bearer $KEY" "$BASE/api/v1/me" | jq -e '.name == "shop-bot"' >/dev/null || fail "the API key made before the upgrade does not work"
}

compare_data() {
  local i path paths gone=0
  for i in "${!READS[@]}"; do
    paths="$(lost "$TMP/before/$i.json" "$TMP/after/$i.json")" || fail "the answers of ${READS[i]} cannot be compared"
    while IFS= read -r path; do
      [[ -n "$path" ]] || continue
      printf 'LOST  %s  %s\n' "${READS[i]}" "$path"
      gone=$((gone + 1))
    done <<<"$paths"
  done
  ((gone == 0)) || fail "$gone values did not survive the upgrade"
}

applied_migrations() {
  local tables table total=0 count
  tables="$(query "SELECT tablename FROM pg_tables WHERE tablename LIKE '%\_migrations'")"
  for table in $tables; do
    count="$(query "SELECT count(*) FROM $table WHERE is_applied AND version_id > 0")"
    total=$((total + count))
  done
  echo "$total"
}

migrations_in_checkout() {
  { find "$ROOT/internal/db/migrations" "$ROOT"/ee/*/migrations -name '*.sql' 2>/dev/null || true; } | wc -l | tr -d ' '
}

cleanup() {
  if [[ -n "${SERVER:-}" ]]; then
    kill -KILL "$SERVER" 2>/dev/null || true
    wait "$SERVER" 2>/dev/null || true
  fi
  docker rm --force --volumes "$POSTGRES" >/dev/null 2>&1 || true
  rm -rf "$TMP"
}

check() {
  local old="${1:-}" written want got
  if [[ -z "$old" ]]; then
    old="$(previous)" || exit 1
    if [[ -z "$old" ]]; then
      echo "upgrade-check: passed without a check: there is nothing to upgrade from, because no public release has a tag"
      return
    fi
  fi
  TMP="$(mktemp -d)"
  trap cleanup EXIT

  mkdir "$TMP/tree"
  git -C "$ROOT" archive "$old" | tar -x -C "$TMP/tree"
  build "$TMP/tree" "$TMP/old"
  build "$ROOT" "$TMP/new"
  start_postgres

  start_server old
  write_data
  use_key
  read_data "$TMP/before"
  stop_server
  written="$(applied_migrations)"
  echo "upgrade-check: the server of $old wrote its data; starting the server of this checkout on it"

  start_server new
  want="$(migrations_in_checkout)"
  got="$(applied_migrations)"
  [[ "$got" == "$want" ]] || fail "$got migrations are applied and this checkout has $want"
  use_key
  read_data "$TMP/after"
  compare_data
  stop_server
  echo "upgrade-check: $old upgrades: ${#READS[@]} answers kept, $((got - written)) migrations applied on top of $written"
}

case "${1:-}" in
  previous) previous ;;
  lost)
    [[ $# -eq 3 ]] || { usage >&2; exit 2; }
    lost "$2" "$3"
    ;;
  help | -h | --help) usage ;;
  -*)
    usage >&2
    exit 2
    ;;
  *) check "$@" ;;
esac
