#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ASTRONOMY="$ROOT/scripts/astronomy.sh"
PROJECT="${OBSERVEBASE_E2E_PROJECT:-observebase-e2e}"
LOCK_FILE="/tmp/$PROJECT-run.lock"
LOCK_WAIT=600
DATA_WAIT=300

export OBSERVEBASE_E2E_PORT="${OBSERVEBASE_E2E_PORT:-18080}"
export OBSERVEBASE_HOST_PORT="$OBSERVEBASE_E2E_PORT"
export OBSERVEBASE_DEX_HOST_PORT="${OBSERVEBASE_E2E_DEX_PORT:-15556}"
export OBSERVEBASE_PROMETHEUS_HOST_PORT="${OBSERVEBASE_E2E_PROMETHEUS_PORT:-19090}"
export ASTRONOMY_SHOP_HOST_PORT="${OBSERVEBASE_E2E_SHOP_PORT:-18081}"
export ASTRONOMY_PROJECT="$PROJECT"
export ASTRONOMY_STATE_DIR="$ROOT/deploy/astronomy/.state/$PROJECT"
export ASTRONOMY_COMPOSE_FILES="$ROOT/deploy/astronomy/compose.e2e.yaml"
export OBSERVEBASE_API_CONTRACT_CHECK=true
export OBSERVEBASE_LLM_PROVIDER=replay
export OBSERVEBASE_SERVICE_ACCOUNTS_FILE=

PREBUILT="${OBSERVEBASE_IMAGE:+--published}"
export OBSERVEBASE_IMAGE="${OBSERVEBASE_IMAGE:-$PROJECT:local}"

BASE_URL="http://localhost:$OBSERVEBASE_HOST_PORT"
PROMETHEUS_URL="http://localhost:$OBSERVEBASE_PROMETHEUS_HOST_PORT"
SHOP_URL="http://localhost:$ASTRONOMY_SHOP_HOST_PORT"

usage() {
  cat <<USAGE
Usage: scripts/e2e.sh [run [<go test flags>]|warm|up|browser|down|logs]

  run      boot a fresh $PROJECT stack and run the Go tests of e2e/ against it (default)
  warm     reset the stack and start every service but the server, so that the shop's
           telemetry builds up while the server image is built; the next command adopts it
  up       reuse the running stack or boot one, until Prometheus holds the shop's metrics;
           a reused stack keeps its old server, so use 'run' after a change to the code
  browser  'up', then run the Playwright tests of web/e2e
  down     remove the stack and its volumes
  logs     print the logs of its containers

One test against the stack of 'up': go test -tags e2e ./e2e -run <name>

Environment:
  OBSERVEBASE_E2E_PROJECT          compose project (default observebase-e2e)
  OBSERVEBASE_E2E_PORT             host port of the server (default 18080)
  OBSERVEBASE_E2E_DEX_PORT         host port of Dex (default 15556)
  OBSERVEBASE_E2E_PROMETHEUS_PORT  host port of Prometheus (default 19090)
  OBSERVEBASE_E2E_SHOP_PORT        host port of the shop (default 18081)
  OBSERVEBASE_IMAGE                run this server image instead of building the checkout
USAGE
}

die() {
  printf 'e2e: %s\n' "$1" >&2
  exit 1
}

take_lock() {
  local wait="${1:-$LOCK_WAIT}"
  exec 9>>"$LOCK_FILE"
  perl -MFcntl=:flock -e 'open my $lock, ">&=", 9 or exit 1; alarm shift; flock $lock, LOCK_EX or exit 1' "$wait" ||
    die "another run still holds $LOCK_FILE"
}

services_but_the_server() {
  "$ASTRONOMY" compose config --services | grep -vx server
}

warm() {
  local services
  "$ASTRONOMY" down --volumes
  "$ASTRONOMY" prepare
  services="$(services_but_the_server)"
  # shellcheck disable=SC2086
  "$ASTRONOMY" compose up -d --no-build $services
}

is_warm() {
  [[ -d "$ROOT/deploy/astronomy/.upstream/.git" ]] || return 1
  "$ASTRONOMY" prepare
  [[ -n "$("$ASTRONOMY" compose ps --status running -q prometheus)" && -z "$("$ASTRONOMY" compose ps --all -q server)" ]]
}

post_to_shop() {
  curl -s --max-time 10 -o /dev/null -H 'content-type: application/json' -d "$2" "$SHOP_URL$1" || true
}

place_order() {
  post_to_shop /api/cart '{"userId":"e2e","item":{"productId":"OLJCESPC7Z","quantity":1}}'
  post_to_shop /api/checkout '{"userId":"e2e","email":"e2e@example.com","userCurrency":"USD","address":{"streetAddress":"1600 Amphitheatre Parkway","zipCode":"94043","city":"Mountain View","state":"CA","country":"United States"},"creditCard":{"creditCardNumber":"4432-8015-6152-0454","creditCardExpirationMonth":1,"creditCardExpirationYear":2039,"creditCardCvv":672}}'
}

services_with_a_rate() {
  curl -fsS --max-time 5 "$PROMETHEUS_URL/api/v1/query" --data-urlencode \
    'query=max by (service_name) (count_over_time(traces_span_metrics_calls_total{service_name=~"frontend|checkout|payment",span_kind="SPAN_KIND_SERVER"}[5m])) > 2' |
    jq -r '[.data.result[].metric.service_name] | sort | join(" ")'
}

wait_for_data() {
  local seen="" deadline=$((SECONDS + DATA_WAIT))
  until seen="$(services_with_a_rate)" && [[ "$seen" == "checkout frontend payment" ]]; do
    ((SECONDS < deadline)) || die "after ${DATA_WAIT}s Prometheus holds the metrics of: ${seen:-no service}"
    place_order
    sleep 5
  done
}

boot() {
  is_warm || "$ASTRONOMY" down --volumes
  # shellcheck disable=SC2086
  "$ASTRONOMY" up $PREBUILT
}

up() {
  curl -fsS --max-time 5 -o /dev/null "$BASE_URL/readyz" 2>/dev/null || boot
  wait_for_data
}

case "${1:-run}" in
  run)
    take_lock
    boot
    wait_for_data
    cd "$ROOT"
    go test -tags e2e -count=1 -timeout 15m ./e2e "${@:2}"
    ;;
  warm)
    take_lock 1
    warm
    ;;
  up)
    take_lock
    up
    ;;
  browser)
    take_lock
    up
    cd "$ROOT/web"
    bun run e2e:install
    OBSERVEBASE_E2E_BASE_URL="$BASE_URL" bun run e2e
    ;;
  down)
    take_lock 1
    "$ASTRONOMY" down --volumes
    ;;
  logs)
    # shellcheck source=scripts/redact.sh
    . "$ROOT/scripts/redact.sh"
    "$ASTRONOMY" compose logs --no-color --timestamps 2>&1 | redact
    ;;
  -h | --help | help) usage ;;
  *)
    usage >&2
    exit 2
    ;;
esac
