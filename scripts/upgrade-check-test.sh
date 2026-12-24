#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

BIN="$TMP/bin"
REPO="$TMP/repo"
export RUNNING="$TMP/running"
mkdir -p "$BIN" "$REPO/scripts" "$REPO/internal/db/migrations" "$REPO/deploy/compose"
cp "$ROOT/scripts/upgrade-check.sh" "$ROOT/scripts/redact.sh" "$REPO/scripts/"
cp "$ROOT/deploy/compose/compose.yaml" "$REPO/deploy/compose/"
touch "$REPO/internal/db/migrations/00001_baseline.sql"

cat >"$BIN/go" <<'EOF_GO'
#!/usr/bin/env bash
while [[ "$1" != -o ]]; do shift; done
name="$(basename "$2")"
cat >"$2" <<EOF_SERVER
#!/usr/bin/env bash
echo 'open http://127.0.0.1/login#setup=obs_secret'
[[ "$name" != "${FAKE_DEAD:-}" ]] || exit 1
trap 'rm -f "$RUNNING"; exit 0' TERM
echo "$name" >"$RUNNING"
while :; do sleep 0.1; done
EOF_SERVER
chmod +x "$2"
EOF_GO

cat >"$BIN/docker" <<'EOF_DOCKER'
#!/usr/bin/env bash
case "$1 ${!#}" in
  port*) echo 127.0.0.1:5 ;;
  exec*tablename*) echo observebase_migrations ;;
  exec*count*) echo "${FAKE_APPLIED:-1}" ;;
esac
EOF_DOCKER

cat >"$BIN/curl" <<'EOF_CURL'
#!/usr/bin/env bash
path="${!#}"
path="${path#http://127.0.0.1:*/}"
[[ -f "$RUNNING" ]] || exit 7
server="$(cat "$RUNNING")"
if [[ "$server $path" == "new ${FAKE_REFUSED:-}" ]]; then
  echo '{"code":"not_found"}'
  exit 22
fi
[[ "$path" != readyz && "$path" != api/v1/auth/link ]] || exit 0
value=kept
[[ "$server $path" != "new ${FAKE_CHANGED:-}" ]] || value=changed
case " $* " in
  *" -X POST "*)
    printf '{"id":"1","token":"obk_1","dashboard":{"id":"1"},"observation":{"id":"1"},"thread":{"id":"1"},"message":{"run":{"id":"1"}}}'
    ;;
  *) printf '{"name":"shop-bot","value":"%s","last_seen_at":"%s","only_%s":true}' "$value" "$server" "${FAKE_ADDED:+$server}" ;;
esac
EOF_CURL
chmod +x "$BIN"/*

passed=0
failed=0

expect() {
  local name="$1" want_code="$2" want="$3" code=0 got
  shift 3
  rm -f "$RUNNING"
  got="$("$@" 2>&1)" || code=$?
  if [[ "$code" == "$want_code" && "$got" == "$want" ]]; then
    passed=$((passed + 1))
  else
    failed=$((failed + 1))
    printf 'FAIL %s\n  want (%s): %s\n  got  (%s): %s\n' "$name" "$want_code" "$want" "$code" "$got"
  fi
}

upgrade() {
  env PATH="$BIN:$PATH" bash "$REPO/scripts/upgrade-check.sh" "$@"
}

commit() {
  git -C "$REPO" add -A
  git -C "$REPO" -c user.name=test -c user.email=test@example.com -c commit.gpgsign=false commit -q -m "$1"
}

nothing='upgrade-check: passed without a check: there is nothing to upgrade from, because no public release has a tag'
wrote='upgrade-check: the server of v0.1.0 wrote its data; starting the server of this checkout on it'

git -C "$REPO" init -q
commit baseline
expect "a repository without a release tag passes and says so" 0 "$nothing" upgrade

touch "$REPO/internal/db/migrations/00002_private.sql"
commit private
git -C "$REPO" tag v0.1.7
rm "$REPO/internal/db/migrations/00002_private.sql"
commit public
expect "a private version is named and passed over" 0 $'upgrade-check: v0.1.7 is a private version, whose databases this server refuses\n'"$nothing" upgrade

git -C "$REPO" tag v0.2.0-rc.1
git -C "$REPO" tag v0.1.0
git -C "$REPO" tag chain-1
expect "the newest release that is neither private nor a prerelease is taken" 0 $'upgrade-check: v0.1.7 is a private version, whose databases this server refuses\nv0.1.0' upgrade previous
git -C "$REPO" tag -d v0.1.7 >/dev/null

git clone -q --depth 1 "file://$REPO" "$TMP/shallow"
expect "a shallow clone fails, because its tags can be missing" 1 'upgrade-check: this is a shallow clone, which can lack the release tags; fetch the whole history first' bash "$TMP/shallow/scripts/upgrade-check.sh"

expect "an upgrade that keeps every answer passes" 0 "$wrote"$'\nupgrade-check: v0.1.0 upgrades: 13 answers kept, 0 migrations applied on top of 1' upgrade
expect "a field that changed its name is lost" 1 "$wrote"$'\n'"$(for path in /users /folders /dashboards/1 /dashboards/1/versions /dashboards/1/versions/1 /dashboards/1/versions/2 /observations/1 /service-accounts /service-accounts/1/keys '/threads?target=dashboard:1' /threads/1/messages /runs/1 '/activity?limit=100'; do echo "LOST  $path  .only_old"; done)"$'\nupgrade-check: 13 values did not survive the upgrade' env FAKE_ADDED=1 PATH="$BIN:$PATH" bash "$REPO/scripts/upgrade-check.sh"
expect "a changed value is lost" 1 "$wrote"$'\nLOST  /runs/1  .value\nupgrade-check: 1 values did not survive the upgrade' env FAKE_CHANGED=api/v1/runs/1 PATH="$BIN:$PATH" bash "$REPO/scripts/upgrade-check.sh"
expect "an answer that is gone fails" 1 "$wrote"$'\nupgrade-check: GET /observations/1: {"code":"not_found"}' env FAKE_REFUSED=api/v1/observations/1 PATH="$BIN:$PATH" bash "$REPO/scripts/upgrade-check.sh"
expect "a refused key fails" 1 "$wrote"$'\nupgrade-check: the API key made before the upgrade does not work' env FAKE_REFUSED=api/v1/me PATH="$BIN:$PATH" bash "$REPO/scripts/upgrade-check.sh"
expect "a new server that stops at start fails with its log, without the sign-in link" 1 "$wrote"$'\nopen http://127.0.0.1/login#setup=obs_[redacted]\nupgrade-check: the new server did not become ready' env FAKE_DEAD=new PATH="$BIN:$PATH" bash "$REPO/scripts/upgrade-check.sh"

touch "$REPO/internal/db/migrations/00017_more.sql"
expect "a migration that did not apply fails" 1 "$wrote"$'\nupgrade-check: 1 migrations are applied and this checkout has 2' upgrade

echo '{"a":[{"id":1,"x":null},{"id":2,"x":[1,2]}],"b":{"c":"text"}}' >"$TMP/before.json"
echo '{"b":{"c":"text","d":1},"a":[{"id":3},{"id":2,"x":[2,1,0]},{"id":1,"x":null,"y":1}],"e":2}' >"$TMP/more.json"
echo '{"a":[{"id":2,"x":[1]}],"b":"text"}' >"$TMP/less.json"
expect "added fields, added items and another order lose nothing" 0 '' upgrade lost "$TMP/before.json" "$TMP/more.json"
expect "a missing item and a value of another type are named" 0 $'.a[0]\n.a[1]\n.b.c' upgrade lost "$TMP/before.json" "$TMP/less.json"
expect "an answer that cannot be read is not taken as kept" 2 '' bash -c '"$1" lost "$2" "$3" 2>/dev/null' _ "$REPO/scripts/upgrade-check.sh" "$TMP/before.json" "$TMP/none.json"

if ((failed > 0)); then
  echo "upgrade-check: $failed failed, $passed passed"
  exit 1
fi
echo "upgrade-check: $passed passed"
