#!/bin/sh
# Smoke test a running server. The user must exist, for example:
#   docker compose exec gopodsync /gopodsync create-user --password-stdin smoke
set -eu

BASE=${BASE:-http://127.0.0.1:8080}
USER=${SMOKE_USER:-smoke}
PASS=${SMOKE_PASS:?set SMOKE_PASS}
DEV=smoke-$$
JAR=$(mktemp)
OUT=$(mktemp)
trap 'rm -f "$JAR" "$OUT"' EXIT

fail() { echo "FAIL $*" >&2; exit 1; }

req() {
	method=$1 path=$2 want=$3 body=${4:-}
	code=$(curl -s -o "$OUT" -w '%{http_code}' -u "$USER:$PASS" -b "$JAR" -c "$JAR" \
		-X "$method" -H 'Content-Type: application/json' ${body:+--data "$body"} "$BASE/$path")
	[ "$code" = "$want" ] || fail "$method $path returned $code, want $want: $(cat "$OUT")"
	cat "$OUT"
}

req GET healthz 200 >/dev/null
req POST "api/2/auth/$USER/login.json" 200 >/dev/null
req POST "api/2/devices/$USER/$DEV.json" 200 '{"caption":"smoke","type":"other"}' >/dev/null
req POST "api/2/subscriptions/$USER/$DEV.json" 200 '{"add":["https://example.com/smoke.xml"],"remove":[]}' >/dev/null
out=$(req GET "api/2/subscriptions/$USER/$DEV.json?since=0" 200)
echo "$out" | grep -q smoke.xml || fail "subscription missing: $out"
req POST "api/2/episodes/$USER.json" 200 '[{"podcast":"https://example.com/smoke.xml","episode":"https://example.com/1.mp3","action":"play","position":1}]' >/dev/null
out=$(req GET "api/2/episodes/$USER.json?since=0" 200)
echo "$out" | grep -q 1.mp3 || fail "episode action missing: $out"
out=$(req GET "subscriptions/$USER.opml" 200)
echo "$out" | grep -q smoke.xml || fail "opml missing: $out"
req POST "api/2/subscriptions/$USER/$DEV.json" 200 '{"add":[],"remove":["https://example.com/smoke.xml"]}' >/dev/null
req POST "api/2/auth/$USER/logout.json" 200 >/dev/null
echo "smoke ok"
