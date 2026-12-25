#!/bin/sh
# Writes <time>-<schema version>.dump (pg_dump, custom format) and the .tables
# file of checksum.sql's rows into ZZ_BACKUP_DIR. Both come from one snapshot,
# so they agree while the site keeps writing. Runs in the postgres image: in the
# backup task (infra/main/live_backup.tf) and in the restore drill.
#
# Needs ZZ_DATABASE_URL, ZZ_CHECKSUM_SQL (the text of checksum.sql) and
# ZZ_BACKUP_DIR; PGPASSWORD if the URL has no password. ZZ_BACKUP_OWNER
# (uid:gid) hands the files to the program that uploads and removes them.
set -eu
: "${ZZ_DATABASE_URL:?}" "${ZZ_CHECKSUM_SQL:?}" "${ZZ_BACKUP_DIR:?}"
umask 077
cd "$ZZ_BACKUP_DIR"
printf '%s\n' "$ZZ_CHECKSUM_SQL" >checksum.sql
ZZ_TAKEN=$(date -u +%Y%m%dT%H%M%SZ)

# The transaction stays open until pg_dump has read its snapshot. psql ignores
# a failed \! command, hence the division by zero.
psql -X -q -v ON_ERROR_STOP=1 -At -F "$(printf '\t')" -d "$ZZ_DATABASE_URL" <<'SQL'
BEGIN ISOLATION LEVEL REPEATABLE READ;
SELECT pg_export_snapshot() AS snapshot \gset
\setenv ZZ_SNAPSHOT :snapshot
\! pg_dump --format=custom --snapshot="$ZZ_SNAPSHOT" --file=dump.partial --dbname="$ZZ_DATABASE_URL"
\if :SHELL_ERROR
SELECT 1/0 AS pg_dump_failed;
\endif
\o schema.partial
SELECT regexp_replace(max(name), '^migrations/|\.sql$', '', 'g') FROM schema_migrations;
\o tables.partial
\i checksum.sql
\o
COMMIT;
SQL

name="$ZZ_TAKEN-$(cat schema.partial)"
mv dump.partial "$name.dump"
mv tables.partial "$name.tables"
rm schema.partial checksum.sql
if [ -n "${ZZ_BACKUP_OWNER:-}" ]; then
  chown "$ZZ_BACKUP_OWNER" . "$name.dump" "$name.tables"
fi
echo "dumped $name"
