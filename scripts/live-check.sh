#!/usr/bin/env bash
# Looks at the site from outside, as a visitor's browser would. It signs nobody
# in and calls neither Lichess nor Chess.com. One line per check; exit 1 if any
# fails.
#
#   make live-check URL=https://<address>
#   scripts/live-check.sh [--no-certificate] <address>
#
# --no-certificate is for a site on this machine over plain http
# (scripts/live-rebuild-check.sh): the certificate, the redirect from http and
# the HSTS header are left out.
set -euo pipefail

tls=1
if [ "${1:-}" = --no-certificate ]; then
  tls=
  shift
fi
url=${1:-}
url=${url%/}
pattern='^https://[A-Za-z0-9.:-]+$'
[ -n "$tls" ] || pattern='^https?://[A-Za-z0-9.:-]+$'
if [ "$#" -ne 1 ] || ! [[ $url =~ $pattern ]]; then
  echo "usage: scripts/live-check.sh <https://address>" >&2
  exit 2
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
failed=0

pass() { echo "PASS  $*"; }
fail() {
  echo "FAIL  $*"
  failed=1
}
skip() { echo "SKIP  $*"; }

# fetch <url>: the status in $code (000 if nothing answered), the body and the
# headers in files. Redirects are not followed.
fetch() {
  : >"$work/body"
  : >"$work/headers"
  code=$(curl --silent --max-time 15 -o "$work/body" -D "$work/headers" -w '%{http_code}' "$1" 2>/dev/null) || true
  code=${code:-000}
}
# header <name>: its value, or nothing.
header() { tr -d '\r' <"$work/headers" | sed -n "s/^$1: *//Ip" | head -n 1; }

if [ -z "$tls" ]; then
  skip "certificate"
  skip "http redirects to https"
else
  if curl --silent --show-error --max-time 15 -o /dev/null "$url/healthz" 2>"$work/err"; then
    pass "certificate is accepted"
  else
    fail "certificate or connection: $(head -n 1 "$work/err")"
  fi
  plain="http://${url#https://}"
  fetch "$plain/"
  to=$(header location)
  if [[ $code =~ ^30[1278]$ && $to == https://${url#https://}/* ]]; then
    pass "http redirects to https ($code)"
  else
    fail "http redirects to https: status $code, to '${to}'"
  fi
fi

fetch "$url/healthz"
if [ "$code" = 200 ] && [ "$(cat "$work/body")" = ok ]; then
  pass "/healthz says ok"
else
  fail "/healthz: status $code"
fi

for page in / /about; do
  fetch "$url$page"
  if [ "$code" = 200 ] && grep -q 'Zugzwang' "$work/body" && grep -qi 'not affiliated' "$work/body"; then
    pass "page $page loads and says it is not affiliated"
  else
    fail "page $page: status $code, or the text is missing"
  fi
done

fetch "$url/"
want_header() {
  local got
  got=$(header "$1")
  if [[ $got == *"$2"* ]]; then
    pass "header $1"
  else
    fail "header $1: got '${got}', want '$2'"
  fi
}
want_header content-security-policy "default-src 'none'"
want_header x-content-type-options nosniff
want_header referrer-policy same-origin
if [ -z "$tls" ]; then
  skip "header strict-transport-security"
else
  want_header strict-transport-security max-age=
fi

fetch "$url/auth/login"
to=$(header location)
callback=$(printf '%s' "$url/auth/callback" | sed 's/:/%3A/g; s,/,%2F,g')
if [[ $code =~ ^30[237]$ && $to == https://lichess.org/oauth?* && "&${to#*\?}&" == *"&redirect_uri=$callback&"* ]]; then
  pass "/auth/login leads to lichess.org and back to $url/auth/callback"
else
  fail "/auth/login: status $code, or not to lichess.org with redirect_uri=$url/auth/callback"
fi

fetch "$url/metrics"
if [ "$code" = 404 ]; then
  pass "/metrics is not public"
else
  fail "/metrics: status $code, want 404"
fi

ok=0
: >"$work/times"
for _ in $(seq 20); do
  out=$(curl --silent --max-time 15 -o /dev/null -w '%{http_code} %{time_total}' "$url/" 2>/dev/null) || true
  if [ "${out%% *}" = 200 ]; then
    ok=$((ok + 1))
    echo "${out##* }" >>"$work/times"
  fi
done
times=$(sort -n "$work/times" | awk '{ t[NR] = $1 } END { if (NR) printf "median %.0f ms, slowest %.0f ms", 1000 * t[int((NR + 1) / 2)], 1000 * t[NR] }')
if [ "$ok" = 20 ]; then
  pass "20 requests for /: $times"
else
  fail "20 requests for /: only $ok answered 200"
fi

exit "$failed"
