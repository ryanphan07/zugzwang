#!/usr/bin/env bash
# Dumps a database of invented players with the backup task's own script,
# restores it into a second database with restore.sh, which compares every
# table. Makes and drops both databases on the compose Postgres (or CI's).
set -euo pipefail
cd "$(dirname "$0")/.."

server=postgres://zugzwang:zugzwang@127.0.0.1:5440
image=postgres:17@sha256:00bac32e99d4924150fa2a55aa5ae7ef0cea493b04f9484af55219ca20152a57
src=zz_test_drill_src_$$
dst=zz_test_drill_dst_$$
work=$(mktemp -d)

pg() { docker run --rm -i --network host "$image" "$@"; }
sql() { pg psql -X -q -v ON_ERROR_STOP=1 -d "$server/$1?sslmode=disable" -c "$2"; }
cleanup() {
  sql zugzwang "DROP DATABASE IF EXISTS $src WITH (FORCE)" || true
  sql zugzwang "DROP DATABASE IF EXISTS $dst WITH (FORCE)" || true
  rm -rf "$work"
}
trap cleanup EXIT

sql zugzwang "CREATE DATABASE $src"
sql zugzwang "CREATE DATABASE $dst"
ZZ_DATABASE_URL="$server/$src?sslmode=disable" go run ./cmd/siteseed -players 500 >/dev/null
sql "$src" "UPDATE users SET following = true WHERE lichess_id < 'load-00100'"

docker run --rm --network host -v "$work":/backup \
  -e ZZ_DATABASE_URL="$server/$src?sslmode=disable" \
  -e ZZ_CHECKSUM_SQL="$(cat internal/backup/checksum.sql)" \
  -e ZZ_BACKUP_DIR=/backup -e ZZ_BACKUP_OWNER="$(id -u):$(id -g)" \
  --entrypoint sh "$image" -c "$(cat internal/backup/dump.sh)"

ZZ_DATABASE_URL="$server/$dst?sslmode=disable" scripts/restore.sh "$work"/*.dump
echo "restore drill passed"
