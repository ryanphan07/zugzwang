#!/usr/bin/env bash
# The replayer starts this in place of the tracker (replay -tracker-bin), with
# the tracker's arguments: it runs the tracker in its own container, under its
# limits, passes the replayer's SIGTERM on to it and ends with its exit status.
# (`docker compose run` ends with 130 after a SIGTERM, and `docker start
# --attach` can leave before the tracker has written its report.) The container
# stays, so that run.sh can ask it whether it ran out of memory. The variables
# are run.sh's.
set -euo pipefail
name="${LOAD_PROJECT:?}-tracker"
# No argument of the replayer's has a space in it, unless the repository's path does.
export LOAD_TRACKER_ARGS="$*"
docker compose --env-file /dev/null -p "$LOAD_PROJECT" -f "${LOAD_COMPOSE:?}" \
  --profile tracker create --no-build --force-recreate tracker >&2

trap 'docker kill --signal TERM "$name" >/dev/null || true' TERM INT
docker start "$name" >/dev/null
docker logs --follow "$name" &
logs=$!
# It ends when the tracker does. The trap interrupts wait, so wait again.
while kill -0 "$logs" 2>/dev/null; do wait "$logs" || true; done
exit "$(docker wait "$name")"
