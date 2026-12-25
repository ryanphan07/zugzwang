#!/usr/bin/env bash
# Restores a backup into the database ZZ_DATABASE_URL names, which must have no
# users, and checks every table against the values saved beside the dump.
# Stop the site and the tracker first.
#
#   scripts/restore.sh <file.dump | s3://bucket/db/name.dump>
#
# The .tables file of the same name must be next to the dump. PGPASSWORD is used
# if the URL has no password. Needs Docker, Go and, for s3://, the AWS CLI.
set -euo pipefail

if [ "$#" -ne 1 ] || [ "${1%.dump}" = "$1" ]; then
  echo "usage: scripts/restore.sh <file.dump | s3://bucket/db/name.dump>" >&2
  exit 2
fi
: "${ZZ_DATABASE_URL:?set ZZ_DATABASE_URL to the empty database to restore into}"
src=$1
root=$(cd "$(dirname "$0")/.." && pwd)
image=postgres:17@sha256:00bac32e99d4924150fa2a55aa5ae7ef0cea493b04f9484af55219ca20152a57

umask 077
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
case $src in
s3://*)
  aws s3 cp --only-show-errors "$src" "$work/restore.dump"
  aws s3 cp --only-show-errors "${src%.dump}.tables" "$work/restore.tables"
  ;;
*)
  cp "$src" "$work/restore.dump"
  cp "${src%.dump}.tables" "$work/restore.tables"
  ;;
esac

# The server's own major version of the tools, whatever this machine has.
pg() {
  docker run --rm -i --network host --user "$(id -u):$(id -g)" \
    -e PGPASSWORD -v "$work":/work "$image" "$@"
}

# The whole script is written first, so a damaged dump fails before anything
# touches the database.
pg pg_restore --no-owner --no-privileges --file=/work/restore.sql /work/restore.dump

# In the same transaction as the restore: the check for users, under a lock that
# makes a sign-in wait, then an empty schema to restore into.
cat >"$work/guard.sql" <<'SQL'
DO $$
BEGIN
  IF to_regclass('public.users') IS NOT NULL THEN
    LOCK TABLE public.users;
    IF EXISTS (SELECT 1 FROM public.users) THEN
      RAISE EXCEPTION 'refusing to restore: the target database has users';
    END IF;
  END IF;
END
$$;
SET client_min_messages = warning;
DROP SCHEMA public CASCADE;
CREATE SCHEMA public;
SQL
pg psql -X -q -v ON_ERROR_STOP=1 --single-transaction -d "$ZZ_DATABASE_URL" \
  -f /work/guard.sql -f /work/restore.sql >/dev/null

(cd "$root" && go run ./cmd/zugzwang restore-check -saved "$work/restore.tables")

# The offsets belong to the Kafka topic of the machine that was backed up. On a
# new, empty topic the tracker would stop for good at the first of them. Without
# them it reads whatever the topic holds, and skips games already scored (D88).
pg psql -X -q -v ON_ERROR_STOP=1 -d "$ZZ_DATABASE_URL" -c 'TRUNCATE stream_offsets, stream_rejects'
echo "restored and checked; the site and the tracker can start"
