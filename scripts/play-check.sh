#!/usr/bin/env bash
# make play-check: start the site and the tracker, watch real games go through
# (zugzwang play-check), then stop what this script started.
set -euo pipefail
cd "$(dirname "$0")/.."

# A setting as the program reads it: the environment first, then .env.
value() {
	if [ -n "${!1-}" ]; then
		printf '%s' "${!1}"
	elif [ -f .env ]; then
		sed -nE "s/^[[:space:]]*(export )?$1[[:space:]]*=[[:space:]]*//p" .env |
			head -n 1 | sed -E 's/[[:space:]]+$//; s/^"(.*)"$/\1/; s/^'\''(.*)'\''$/\1/'
	fi
}

# Puts KEY=VALUE in .env in place of any line for KEY. Nothing is printed, and
# printf is a builtin, so the value shows in no process list.
set_env() {
	local tmp
	tmp=$(mktemp .env.XXXXXX)
	if [ -f .env ]; then
		grep -vE "^[[:space:]]*(export )?$1[[:space:]]*=" .env >"$tmp" || true
	fi
	printf '%s=%s\n' "$1" "$2" >>"$tmp"
	mv "$tmp" .env
}

check_env() {
	local email missing=() key answer
	email=$(value ZZ_CONTACT_EMAIL)
	if [[ $email != *@* || $email == you@example.com ]]; then
		echo "Add your contact email to .env as ZZ_CONTACT_EMAIL=..., then run make play-check again." >&2
		exit 1
	fi
	[ -n "$(value ZZ_TOKEN_KEY)" ] || missing+=(ZZ_TOKEN_KEY)
	case $(value ZZ_PLAYER_SALT) in "" | change-me) missing+=(ZZ_PLAYER_SALT) ;; esac
	[ ${#missing[@]} -eq 0 ] && return
	echo "Missing in .env: ${missing[*]} (random secrets, kept only in .env)"
	read -r -p "Create them now? [y/N] " answer || answer=
	if [[ $answer != [yY]* ]]; then
		echo "Nothing was written." >&2
		exit 1
	fi
	for key in "${missing[@]}"; do
		set_env "$key" "$(openssl rand -base64 32)"
	done
	echo "Written to .env."
}

check_env
if [ "${1-}" = --env-only ]; then exit 0; fi

url=$(value ZZ_BASE_URL)
url=${url:-http://localhost:8080}
url=${url%/}
if curl -s -o /dev/null -m 2 "$url/healthz"; then
	echo "Something already answers at $url. Stop it first (is make serve running?)." >&2
	exit 1
fi

logs=$(mktemp -d /tmp/zz-play-check.XXXXXX)
pids=()
containers=()

cleanup() {
	trap '' INT TERM
	local pid i
	for pid in "${pids[@]}"; do
		kill "$pid" 2>/dev/null || continue
		for ((i = 0; i < 150; i++)); do
			kill -0 "$pid" 2>/dev/null || break
			sleep 0.1
		done
		kill -9 "$pid" 2>/dev/null || true
	done
	if [ ${#containers[@]} -gt 0 ]; then
		docker compose stop "${containers[@]}" >/dev/null 2>&1 || true
	fi
	echo "Stopped what play-check started. Logs: $logs"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

# Only the containers that are not running now are stopped at the end.
running=$(docker compose ps --services --status running)
for service in postgres kafka; do
	grep -qx "$service" <<<"$running" || containers+=("$service")
done
echo "Starting Postgres and Kafka, and building..."
docker compose up -d --wait postgres kafka
go build -o bin/zugzwang ./cmd/zugzwang

# setsid: Ctrl-C reaches this script and the watcher only; cleanup stops these.
setsid ./bin/zugzwang serve >"$logs/serve.log" 2>&1 &
serve=$!
pids+=("$serve")
for ((i = 0; ; i++)); do
	curl -sf -o /dev/null -m 2 "$url/healthz" && break
	if ((i >= 60)) || ! kill -0 "$serve" 2>/dev/null; then
		echo "FAIL: the site did not start. Last lines of its log:" >&2
		./bin/zugzwang play-check -mask "$logs/serve.log" >&2
		exit 1
	fi
	sleep 1
done
setsid ./bin/zugzwang tracker >"$logs/tracker.log" 2>&1 &
tracker=$!
pids+=("$tracker")

if command -v wslview >/dev/null; then
	wslview "$url" >/dev/null 2>&1 || echo "Open $url"
elif command -v explorer.exe >/dev/null; then
	explorer.exe "$url" >/dev/null 2>&1 || true # it exits 1 even when it works
else
	echo "Open $url"
fi

./bin/zugzwang play-check -serve-log "$logs/serve.log" -tracker-log "$logs/tracker.log" \
	-serve-pid "$serve" -tracker-pid "$tracker" -out "data/play-check/$(date +%Y%m%d-%H%M%S).txt"
