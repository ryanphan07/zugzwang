#!/usr/bin/env bash
# Looks at the live site from outside (.github/workflows/uptime.yml). A try
# passes when /healthz answers exactly "ok" and / answers 200 with the word
# Zugzwang. It makes at most two tries, prints one line and exits 1 only if both
# fail. It requests nothing else: opening /auth/login would count as a sign-in
# started, which is why this is not scripts/live-check.sh.
#
#   scripts/live-uptime.sh <url> [seconds between tries]
set -euo pipefail

url=${1:?usage: live-uptime.sh <url> [seconds between tries]}
url=${url%/}
pause=${2:-30}

# try prints why the site failed, or nothing and succeeds.
try() {
  local health page
  health=$(curl --silent --max-time 15 "$url/healthz") || {
    echo "/healthz did not answer"
    return 1
  }
  [ "$health" = ok ] || {
    echo "/healthz did not say ok"
    return 1
  }
  # The status follows the page on a line of its own.
  page=$(curl --silent --max-time 15 --write-out '\n%{http_code}' "$url/") || {
    echo "/ did not answer"
    return 1
  }
  [ "${page##*$'\n'}" = 200 ] || {
    echo "/ answered ${page##*$'\n'}"
    return 1
  }
  [[ ${page%$'\n'*} == *Zugzwang* ]] || {
    echo "/ does not say Zugzwang"
    return 1
  }
}

if first=$(try); then
  echo "UP: $url answered"
  exit 0
fi
sleep "$pause"
if second=$(try); then
  echo "UP: $url answered on the second try (first: $first)"
  exit 0
fi
echo "DOWN: $url failed twice (first: $first; second: $second)"
exit 1
