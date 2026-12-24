#!/usr/bin/env bash
# Checks the Prometheus config and alarm rules, and runs the rules' unit tests,
# with promtool from the official image, and Alertmanager's config with amtool:
# read-only, no network. The images are those of infra/main/live_monitoring.tf.
set -euo pipefail

image=prom/prometheus:v3.17.0@sha256:a6f2ddb4d32d78318cb4b13444db5bc15121785be19b74599ae1067a9a20761c
alertmanager=prom/alertmanager:v0.35.1@sha256:4e3d029e69c7f61dd53a2b31a3dc427a2b81736cffca185c0854075e07969e36
repo=$(cd "$(dirname "$0")/.." && pwd)

promtool() {
	docker run --rm --network none -v "$repo:/repo:ro" -w /repo/monitoring \
		--entrypoint promtool "$image" "$@"
}

promtool check config prometheus.yml
promtool check rules rules.yml
promtool test rules rules_test.yml

# A filled copy of the Alertmanager template, with invented values.
filled=$(mktemp -d)
trap 'rm -rf "$filled"' EXIT
sed -e 's|[$]{topic_arn}|arn:aws:sns:us-east-2:123456789012:zz-live-alarms|' \
	-e 's|[$]{region}|us-east-2|' "$repo/monitoring/alertmanager.yml.tftpl" >"$filled/alertmanager.yml"
chmod 755 "$filled"
chmod 644 "$filled/alertmanager.yml"
docker run --rm --network none -v "$filled:/filled:ro" \
	--entrypoint amtool "$alertmanager" check-config /filled/alertmanager.yml
