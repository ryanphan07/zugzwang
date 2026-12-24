#!/usr/bin/env bash
# Checks the Prometheus config and alarm rules, and runs the rules' unit tests,
# with promtool from the official image: the repo read-only, no network.
set -euo pipefail

image=prom/prometheus:v3.17.0@sha256:a6f2ddb4d32d78318cb4b13444db5bc15121785be19b74599ae1067a9a20761c
repo=$(cd "$(dirname "$0")/.." && pwd)

promtool() {
	docker run --rm --network none -v "$repo:/repo:ro" -w /repo/monitoring \
		--entrypoint promtool "$image" "$@"
}

promtool check config prometheus.yml
promtool check rules rules.yml
promtool test rules rules_test.yml
