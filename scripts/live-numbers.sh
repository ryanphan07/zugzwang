#!/usr/bin/env bash
# FOR RYAN'S OWN TERMINAL ONLY. A Claude Code session never runs this: it uses
# admin credentials against the live host.
#
# Prints METRICS.md rows for the time the site has been live and saves them in
# data/live-numbers/<date>.md. It sends one read-only shell script to the host
# (aws ssm send-command): Prometheus queries and one read-only transaction.
# Its output holds counts, times and alarm names, never a player or a secret.
#
#   make live-numbers PROFILE=<aws profile>
#   scripts/live-numbers.sh <aws profile> [days, default 30]
set -euo pipefail

region=us-east-2

die() {
  echo "STOP: $*" >&2
  exit 1
}

usage() {
  echo "usage: make live-numbers PROFILE=<aws profile>  (or scripts/live-numbers.sh <aws profile> [days])" >&2
  exit 2
}

[ "$#" -ge 1 ] && [ "$#" -le 2 ] && [ -n "$1" ] && [ "${1#-}" = "$1" ] || usage
profile=$1
days=${2:-30}
[[ $days =~ ^[1-9][0-9]{0,2}$ ]] || usage

cd "$(dirname "$0")/.."

for tool in git aws gh python3; do
  command -v "$tool" >/dev/null || die "$tool is not installed"
done

# Only the named profile decides who the AWS CLI is.
unset AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_SESSION_TOKEN AWS_SECURITY_TOKEN AWS_DEFAULT_PROFILE
export AWS_PROFILE=$profile AWS_PAGER=
aws sts get-caller-identity >/dev/null || die "the AWS profile $profile does not work"
configured=${AWS_REGION:-${AWS_DEFAULT_REGION:-$(aws configure get region || true)}}
[ -z "$configured" ] || [ "$configured" = "$region" ] || die "the region is $configured, and the project is in $region"
export AWS_REGION=$region AWS_DEFAULT_REGION=$region

instance=$(aws ec2 describe-instances --region "$region" \
  --filters Name=tag:Name,Values=zz-live Name=instance-state-name,Values=running \
  --query 'Reservations[].Instances[].InstanceId' --output text) || die "cannot list the instances"
[ -n "$instance" ] && [ "$instance" != None ] || die "no running instance is tagged zz-live: is the host switched on?"
[[ $instance =~ ^i-[0-9a-f]+$ ]] || die "expected one running instance tagged zz-live, got: $instance"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# ---- The script the host runs, as root, with sh --------------------------------

{
  echo 'set -eu'
  echo "days=$days"
  cat <<'HOST'
now=$(date -u +%s)
q() {
  printf 'q %s ' "$1"
  curl -sS --fail --max-time 20 -G http://127.0.0.1:9090/api/v1/query \
    --data-urlencode "time=$now" --data-urlencode "query=$2"
  echo
}
# A counter's growth in 5-minute steps. Growth around a restart is lost, so the
# result is a lower bound.
grown() {
  q "$1" "sum(sum_over_time(clamp_min($2 - $2 offset 5m, 0)[${days}d:5m]))"
}
took=zugzwang_site_request_duration_seconds
pages='page!~"GET /healthz|GET /auth/callback"'
send=zugzwang_site_game_send_seconds
q first "min(min_over_time(timestamp(up{job=\"site\"})[${days}d:1m]))"
q last "max(max_over_time(timestamp(up{job=\"site\"})[${days}d:1m]))"
q up_ok "sum(sum_over_time(up{job=\"site\"}[${days}d]))"
q up_made "sum(count_over_time(up{job=\"site\"}[${days}d]))"
grown requests 'zugzwang_site_requests_total{page!="GET /healthz"}'
grown errors 'zugzwang_site_requests_total{page!="GET /healthz",status=~"5.."}'
# The growth misses a new series' first count, so one 5xx could show as none.
q errors_peak "sum(max_over_time(zugzwang_site_requests_total{page!=\"GET /healthz\",status=~\"5..\"}[${days}d]))"
grown pages "${took}_count{$pages}"
grown pages_fast "${took}_bucket{le=\"0.25\",$pages}"
grown sent "${send}_count"
grown sent_10 "${send}_bucket{le=\"10\"}"
grown sent_30 "${send}_bucket{le=\"30\"}"
grown caught 'zugzwang_site_games_sent_total{how="catchup"}'
# The tracker's gauge is 0 until it has applied a game.
q delay "max(max_over_time(zugzwang_tracker_lag_max_seconds[${days}d]) > 0)"
q alarms "count by (alertname) (count_over_time(ALERTS{alertstate=\"firing\"}[${days}d]))"

db=$(docker ps -qf label=com.amazonaws.ecs.container-name=postgres)
[ -n "$db" ] || { echo "no running postgres container" >&2; exit 1; }
counts=$(docker exec "$db" psql -U zugzwang -d zugzwang -X -qAt -v ON_ERROR_STOP=1 \
  -c 'BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY' \
  -c 'SELECT (SELECT coalesce(sum(players), 0) FROM signup_days), count(*), count(*) FILTER (WHERE following), (SELECT count(*) FROM game_points), (SELECT count(DISTINCT user_id) FROM game_points) FROM users' \
  -c 'COMMIT')
echo "db $counts"
HOST
} >"$work/host.sh"

python3 -I -c '
import json, sys
print(json.dumps({"commands": [open(sys.argv[1]).read()], "executionTimeout": ["90"]}))
' "$work/host.sh" >"$work/params.json"

# ---- Send it and wait ----------------------------------------------------------

other_way='The other way: a port forward to Prometheus (docs/runbook.md, "Look at it").'

id=$(aws ssm send-command --region "$region" --instance-ids "$instance" \
  --document-name AWS-RunShellScript --parameters "file://$work/params.json" \
  --timeout-seconds 60 --comment zz-live-numbers \
  --query Command.CommandId --output text) || die "could not send the command. $other_way"

status='not seen'
deadline=$((SECONDS + 120))
for _ in $(seq 60); do
  [ "$SECONDS" -lt "$deadline" ] || break
  sleep 2
  # Just after sending, AWS may not know the invocation yet.
  aws ssm get-command-invocation --region "$region" --command-id "$id" --instance-id "$instance" \
    --output json >"$work/answer.json" 2>"$work/error" || continue
  status=$(python3 -I -c 'import json, sys; print(json.load(open(sys.argv[1]))["Status"])' "$work/answer.json") ||
    die "cannot read the answer about command $id. $other_way"
  case $status in
  Pending | InProgress | Delayed | Cancelling) ;;
  *) break ;;
  esac
done
case $status in
Success) ;;
Pending | InProgress | Delayed | Cancelling | 'not seen')
  cat "$work/error" >&2 2>/dev/null || true
  die "no answer within 2 minutes: command $id has status $status. $other_way"
  ;;
*)
  python3 -I -c 'import json, sys; print(json.load(open(sys.argv[1])).get("StandardErrorContent", "")[:2000])' "$work/answer.json" >&2
  die "the command did not succeed: command $id has status $status. $other_way"
  ;;
esac

# ---- Format --------------------------------------------------------------------

# The hourly outside check is a GitHub workflow; without it there is nothing to count.
gh run list --workflow uptime.yml --limit 2000 --json conclusion,createdAt >"$work/uptime.json" 2>"$work/gh-error" ||
  echo '[]' >"$work/uptime.json"

commit=$(git rev-parse --short HEAD)
cat >"$work/format.py" <<'PY'
import datetime as dt
import json
import sys

answer_file, uptime_file, days, commit = sys.argv[1:]
utc = dt.timezone.utc
answers, db = {}, None
for line in json.load(open(answer_file))["StandardOutputContent"].splitlines():
    kind, _, rest = line.partition(" ")
    if kind == "q":
        name, _, body = rest.partition(" ")
        body = json.loads(body)
        if body["status"] != "success":
            sys.exit("STOP: Prometheus refused the query " + name)
        answers[name] = body["data"]["result"]
    elif kind == "db":
        db = [int(v) for v in rest.split("|")]

names = "first last up_ok up_made requests errors errors_peak pages pages_fast sent sent_10 sent_30 caught delay alarms".split()
if any(n not in answers for n in names) or db is None or len(db) != 5:
    sys.exit("STOP: the host's answer is incomplete")


def value(name):
    result = answers[name]
    return float(result[0]["value"][1]) if result else None


def number(v):
    return str(int(v)) if v.is_integer() else str(v)


def minute(stamp):
    return dt.datetime.fromtimestamp(stamp, utc).strftime("%Y-%m-%d %H:%M")


first, last = value("first"), value("last")
if first is None or last is None:
    period = "no Prometheus samples in the last " + days + " days"
else:
    period = minute(first) + " to " + minute(last) + " UTC"
today = dt.datetime.now(utc).date().isoformat()

rows, missing = [], []


def row(metric, text):
    if text is None:
        missing.append(metric)
    else:
        rows.append(f"| Live: {metric} | {text} | {today} | `make live-numbers`, live host, {period} | {commit} |")


def at_least(name):
    v = value(name)
    return None if v is None else "at least " + number(v)


def of(part, whole, suffix="", bound="at least "):
    x, y = value(part), value(whole)
    if x is None or not y:
        return None
    return f"{bound}{number(x)} of {bound}{number(y)}{suffix}"


row("site scrapes answered, of those made", of("up_ok", "up_made", bound=""))
row("requests, without GET /healthz", at_least("requests"))
# Both are lower bounds: a series never exceeds its true total. Neither has a
# value when no 5xx was ever counted, which only a scraped site can say.
found = [v for v in (value("errors"), value("errors_peak")) if v is not None]
row("requests answered with a 5xx, without GET /healthz",
    "at least " + number(max(found)) if found else None if first is None else "none recorded")
row("pages answered within 0.25 s (without /healthz and the sign-in callback)", of("pages_fast", "pages", " within 0.25 seconds"))
row("games sent after a finished-game event", at_least("sent"))
row("games in Kafka within 10 s of their event", of("sent_10", "sent", " within 10 seconds"))
row("games in Kafka within 30 s of their event", of("sent_30", "sent", " within 30 seconds"))
row("games found by catching up", at_least("caught"))
delay = value("delay")
row("tracker's largest delay, Kafka to Postgres", None if delay is None else number(delay) + " seconds")
fired = sorted(r["metric"]["alertname"] for r in answers["alarms"])
# No ALERTS series means nothing fired only if Prometheus was there to say so.
row("alarms that fired", ", ".join(fired) if fired else None if first is None else "none recorded")
for metric, count in zip(
    ("first sign-ins in total", "accounts at the time of the run", "players followed at the time of the run",
     "games scored (one per player and game)", "players with at least one scored game"), db):
    row(metric, str(count))

checks = []
if first is not None and last is not None:
    for run in json.load(open(uptime_file)):
        made = dt.datetime.fromisoformat(run["createdAt"].replace("Z", "+00:00")).timestamp()
        if run["conclusion"] not in ("", None, "skipped") and first <= made <= last:
            checks.append(run["conclusion"])
if checks:
    row("hourly outside checks that succeeded, of those completed", f"{checks.count('success')} of {len(checks)}")

print("Limits of these numbers:")
print("- The counts include Ryan's own account.")
print("- Requests include robots.")
print("- Players who deleted their data are missing from accounts and games.")
print("- Prometheus keeps 30 days or up to 850 MB (D133): the rows from it cover only the retained period they name, not the whole time live.")
print("- \"at least\": growth around a restart, and the first count of a new series, is lost.")
print('- "games found by catching up" can be too high for any period from before the fix to its count was deployed: '
      "take that row from scripts/live-numbers.sh <profile> <days since the deploy>.")
print("- The 5xx row can include errors from just before a short period.")
print("- Sign-ins, accounts and games are all there is at the time of the run, not only the period's.")
print("- The commit is this clone's HEAD, which may not be what the host runs.")
print()
print("| metric | value | date | how measured | commit |")
print("|---|---|---|---|---|")
print("\n".join(rows))
print()
for metric in missing:
    print("no data: " + metric)
if not checks:
    print("no outside checks found")
PY
python3 -I "$work/format.py" "$work/answer.json" "$work/uptime.json" "$days" "$commit" >"$work/out.md" ||
  die "cannot format the host's answer (command $id). $other_way"

mkdir -p data/live-numbers
out=data/live-numbers/$(date -u +%F).md
cp "$work/out.md" "$out"
cat "$out"
echo
echo "saved: $out"
