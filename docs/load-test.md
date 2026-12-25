# Load test

The site and the session tracker, loaded at the same time, under the limits of
the live server. This file was committed before the first run. The targets do
not change after it.

All data is invented (D10). Nothing calls Lichess or Chess.com.

## Targets

Both at the same time:

| what | load | target |
|---|---|---|
| Profile pages | 50 `GET /profile` a second | 95 of 100 under 300 ms |
| Game messages | 500 messages a second into Kafka (a game is two messages) | 99 of 100 scored within 5 seconds |

## What counts as a miss

Pages:

- A page is good if it answers 200 with that player's table in less than 300 ms.
- Asked pages are those sent plus those k6 could not send because every virtual
  user was still waiting for an answer (dropped iterations).
- **Miss:** fewer than 95% of asked pages are good. A fast error page is not good.

Games:

- A message is scored when the transaction that applied it has committed in
  Postgres. Its lag runs from the send to that commit (D93). The histogram
  reads high by at most 2%, never low.
- **Miss:** any of these.
  - The 99th percentile lag of the messages sent after the warm-up is over 5 s.
  - The load generator sent less than 99% of the asked rate, or ran out of games.
  - The tracker did not apply every message sent: it died or stopped moving.

## Length and runs

- 1 minute of warm-up at the target rates, not counted, then 5 minutes counted.
- 3 runs, each with new containers and empty databases.
- Reported: the median of the 3 runs, with the worst beside it. The verdict is
  the median's.

A missed target is a result. The run fails only if it cannot measure.

## Past the target

After the 3 runs, both rates are multiplied by the same factor, one run a step:
20 s of warm-up and 60 s counted, with the same miss rules. The factors are
2, 4, 8, 12, 16, 20, 24, 32, 48 and 64 if the target held, and 0.2, 0.4, 0.6
and 0.8 if it did not. It stops at the first miss, after the last factor, or
when a step could end more than 38 minutes after the start. The result is the
last factor that held. A step is a fifth as long as a target run, so it shows
less.

k6 and the replayer have CPUs of their own but not endless ones. Each run shows
how busy both sets of CPUs were: when the generators' were full, a miss may be
theirs and not the system's.

The longer list was added on 2026-12-24, after the first run (code a9837a3). Its
factors ended at 16 (2, 3, 4, 6, 8, 12 and 16) and nothing had missed by then,
so where the system gives way was still unknown. 20, 24, 32, 48 and 64 were
added, and 3 and 6 left out. The targets, the miss rules, the
limits and the three target runs did not change.

A miss is the load generators' own, and no limit of the site, when everything
missed is one of these: k6 dropped requests while at least 95% of the pages it
did send were good, or the replayer sent less than 99% of its rate (or ran out
of games) while the lag stayed within 5 s. The summary then says so. A slow
Kafka can also hold the replayer back; the CPU figures show which side was busy.

Every run, each step too, takes a 30-second CPU profile of the site and of the
tracker and the CPU use of the four containers. The summary shows them, with up
to ten of the costliest statements of each database, for the first target run
and for the last step that ran. The steps of earlier runs had no
profiler running, so their conditions were not quite the same.

## The machine

GitHub's standard Linux runner for a public repository: 4 CPUs, 16 GB of memory,
14 GB of SSD
([GitHub's documentation](https://docs.github.com/en/actions/reference/runners/github-hosted-runners),
read 2026-12-24). It is free and starts clean for each job. Each run's summary
prints the processor it got and which CPUs share a core.

**These are numbers from GitHub's runner, not from AWS.**

## The limits

The system under test shares CPUs 0 and 1. The load generators (k6 and the
replayer) get the other CPUs. Docker's `cpuset` and `taskset` keep them apart.

| service | memory limit, MiB | also |
|---|---|---|
| Postgres 17 | 512 | |
| Kafka 4.3.2, one broker | 768 | heap 256 to 384 MiB |
| Site (`zugzwang serve`) | 384 | `GOMEMLIMIT=300MiB` |
| Tracker (`zugzwang tracker`) | 256 | `GOMEMLIMIT=200MiB` |

None may swap. The limits are those of `infra/main/live_services.tf`, read from
the branch `z3-s03f-live-services` (not yet on main on 2026-12-24).

## Where this differs from the live server

- The live host is a `t3.small` (`infra/main/host.tf`): 2 burstable vCPUs and
  2 GiB. In `standard` credit mode it falls to its baseline, 20% of each vCPU,
  once its credits are spent. The runner is not throttled like that.
- Another processor, disk and network. The containers talk over a Docker
  bridge, not the host's network, and the replayer reaches Kafka through
  Docker's port proxy, which runs outside the CPU limits.
- The site and the tracker use two databases on the one Postgres, because the
  replayer refuses a database holding any user but its own.
- The site's 500 players are not the stream's 1000. Each has one site's profile
  and there are no cohort curves. Nobody signs in, imports or is followed, so
  the site's follower and import worker are idle.
- No Prometheus scrapes anything. `pg_stat_statements` is loaded, and each run
  takes a 30-second CPU profile of the site and of the tracker.

## Running it again, after a fix

Locally, with Docker, Go and at least 3 CPUs (the target runs alone take 18
minutes):

```
bash loadtest/both/run.sh
```

On GitHub: **Actions → load → Run workflow**, and pick the branch with the fix
(the button exists once `load.yml` is on main). Or
`gh workflow run load.yml --ref <branch>`.

Compare two runs only from the same kind of machine: a laptop's numbers and the
runner's are not comparable. To see that the tool works, without results:

```
RUNS=1 WARMUP_SECONDS=5 MEASURE_SECONDS=20 STEPS=none bash loadtest/both/run.sh
```
