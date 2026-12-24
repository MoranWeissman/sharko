#!/usr/bin/env bash
# Smoke test for the one-command Docker demo.
#
#   scripts/demo-smoke.sh <image>
#
# Runs the image exactly like the README tells a visitor to (`--demo`, port
# published on 127.0.0.1 only), waits for the login page, logs in as
# admin/admin through the API, and stops the container. Any failed step exits
# non-zero and prints the container logs. Needs docker, curl and jq.
set -euo pipefail

IMAGE="${1:?usage: $0 <image>}"
PORT="${DEMO_SMOKE_PORT:-18080}"
WAIT_SECONDS="${DEMO_SMOKE_WAIT:-60}"
NAME="sharko-demo-smoke-$$"
BASE="http://127.0.0.1:${PORT}"

cleanup() { docker rm -f "$NAME" >/dev/null 2>&1 || true; }
trap cleanup EXIT

fail() {
  echo "::error::demo smoke test failed: $*" >&2
  echo "---- container logs ----" >&2
  docker logs "$NAME" >&2 2>&1 || true
  exit 1
}

echo "starting ${IMAGE} with --demo on ${BASE}"
docker run -d --name "$NAME" -p "127.0.0.1:${PORT}:8080" "$IMAGE" --demo >/dev/null \
  || fail "docker run did not start"

# 1. The login page: GET / answers 200 and returns the UI's HTML.
ok=""
for _ in $(seq 1 "$WAIT_SECONDS"); do
  if [ "$(docker inspect -f '{{.State.Running}}' "$NAME" 2>/dev/null)" != "true" ]; then
    fail "the container stopped before the login page came up"
  fi
  if body=$(curl -fsS --max-time 3 "${BASE}/" 2>/dev/null) && grep -qi '<html' <<<"$body"; then
    ok=1
    break
  fi
  sleep 1
done
[ -n "$ok" ] || fail "no login page (HTTP 200 with HTML) on ${BASE}/ within ${WAIT_SECONDS}s"
echo "login page is up"

# 2. Log in as admin/admin through the API; expect HTTP 200 and a token.
resp=$(mktemp)
code=$(curl -sS --max-time 10 -o "$resp" -w '%{http_code}' \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"admin"}' \
  "${BASE}/api/v1/auth/login") || fail "the login request did not complete"
[ "$code" = "200" ] || fail "login returned HTTP ${code}, expected 200: $(cat "$resp")"
jq -e '.token | type == "string" and length > 0' "$resp" >/dev/null \
  || fail "login answered 200 but with no token: $(cat "$resp")"
echo "admin/admin login works"

# 3. The container is still up after the login (it did not crash on it).
[ "$(docker inspect -f '{{.State.Running}}' "$NAME")" = "true" ] \
  || fail "the container stopped after the login"

# 4. The container shows the demo ready message. Set DEMO_SMOKE_EXPECT_MESSAGE=0
# to skip this when testing an older image that does not print it yet.
if [ "${DEMO_SMOKE_EXPECT_MESSAGE:-1}" = "1" ]; then
  # The message prints a moment after the listener opens, so poll briefly.
  seen=""
  for _ in 1 2 3 4 5 6 7 8 9 10; do
    if docker logs "$NAME" 2>&1 | grep -q "Sharko demo is ready"; then seen=1; break; fi
    sleep 0.5
  done
  [ -n "$seen" ] || fail "the container did not print the demo ready message"
fi

echo "demo smoke test passed"
