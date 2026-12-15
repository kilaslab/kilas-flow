---
title: Queue limits (load test)
description: What one machine running KilasFlow on PostgreSQL measured for execution throughput, queue wait, fairness across tenants and the breaking point, how it was measured, and the knobs that move it. Measurements, not SLAs.
---

This page records what the execution queue did under load on one machine, so
an operator can size a deployment from a measurement instead of a guess. Every
number below was measured by `e2e/loadtest` in the run whose raw files are
committed under `e2e/loadtest/results/`. **They are single-machine numbers
from a small VM, not SLAs and not capacity promises.** Measure your own
hardware with the same command.

## How it was measured

```sh
export KILASFLOW_LOADTEST_ADMIN_DSN='postgres://postgres@127.0.0.1:55432/postgres?sslmode=disable'
make load-test                          # full suite, about half an hour
make load-test LOAD_TEST_SUITE=smoke    # harness check
```

Each scenario boots its own `kilasflow` process (role `both`: API, scheduler
and workers in one process) on a fresh PostgreSQL database, provisions tenants
through the operator API (one API key and one active webhook workflow each),
and sends webhook deliveries **open loop** on a seeded Poisson schedule: a
delivery goes out at its scheduled instant whether or not the server has kept
up. Two workflows:

- **light**: Webhook (respond immediately) → Set → IF → Set / No-op. Cheap
  in-process nodes, so the cost is the engine's own: claim, trace writes,
  settle.
- **http50**: Webhook → HTTP Request to a loopback stub that answers after
  50 ms → Set. The stub is reached through
  `outbound.allowed_private_endpoints` naming exactly its host and port;
  `allow_private_networks` stays off.

After the load, every execution is read back from the database. **Queue wait**
is `executions.started_at` (written when the run is queued) to the first node
run's `started_at`; **end to end** is queued to `finished_at`. A run not yet
started or finished at the cut-off counts as infinitely late, and a
percentile that lands on one is reported as *n/a* rather than as a smaller
number. The server's `kilasflow_execution_claim_seconds` histogram is
scraped as a cross-check. The ramps raise the offered rate every 15 s; a
stage **kept up** when completions were within 5% of acceptances and no more
than one second of arrivals was left queued. The method is in
`e2e/loadtest/README.md`.

## Environment

| | |
| --- | --- |
| Machine | VM, 4 vCPU (Intel Xeon @ 2.10 GHz), 15.7 GiB RAM, Linux 6.18; local ext4 with a fast fsync (about 50 µs) |
| Software | Go 1.27.5, KilasFlow at commit `26d929f`, PostgreSQL 16.15 |
| PostgreSQL | `max_connections=200`, `shared_buffers=1GB`, `work_mem=16MB`, `synchronous_commit=on`, `fsync=on`, `pg_stat_statements` loaded |
| KilasFlow | `auth.enabled`, `ratelimit.webhook_per_minute=1000000` (except the rate-limit scenario), `execution.max_concurrent` as stated, `database.max_open_conns` derived (workers + headroom, at most 50) |
| Shared | the load generator, KilasFlow and PostgreSQL ran on the same four cores |

The machine was not quiet. Another job used between 0.2 and 1.8 cores during
the scenarios (each result file records it as `meanOtherProcessCores`; it
also includes kernel network time and PostgreSQL workers that exited between
samples). One ramp repeated on a quieter moment sustained twice the rate of
its first run, so read the throughput rows as a range, not a point.

## Throughput and latency

Completions per second: *sustained* is the best 15 s stage that kept up,
*peak* the best stage of any. Latency is for the stage offered 100/s, where
every configuration kept up.

| Scenario | Tenants | Workers | Sustained /s | Peak /s | Wait p50 / p95 / p99 (ms) at 100/s | End to end p99 (ms) at 100/s | Other load (cores) |
| --- | ---: | ---: | ---: | ---: | --- | ---: | ---: |
| light | 1 | 10 | 97 | 104 | 12 / 62 / 347 | 418 | 1.06 |
| light | 10 | 10 | 100 | 119 | 14 / 52 / 103 | 147 | 1.75 |
| light, repeat | 10 | 10 | 205 | 209 | 6 / 14 / 27 | 64 | 0.21 |
| light | 100 | 10 | 196 | 201 | 6 / 17 / 28 | 63 | 0.71 |
| light | 10 | 4 | 149 | 156 | 7 / 23 / 44 | 67 | 0.58 |
| light | 10 | 32 | 147 | 147 | 11 / 47 / 81 | 209 | 0.88 |
| http50 | 10 | 10 | 100 | 134 | 8 / 42 / 71 | 134 | 0.92 |
| http50, repeat | 10 | 10 | 100 | 123 | 8 / 45 / 78 | 141 | 0.93 |
| http50 | 10 | 32 | 149 | 193 | 7 / 18 / 25 | 102 | 0.92 |

What the rows support:

- **On this machine the light workflow sustained between about 100 and 200
  executions per second**, depending mostly on how much CPU the rest of the
  machine was using. Below that, the median queue wait was 6 to 14 ms.
- **Worker count is not the limit for cheap workflows.** 4, 10 and 32 workers
  landed within the run-to-run spread; PostgreSQL CPU and the claim path are
  the limit (see [Breaking point](#breaking-point)).
- **For a workflow that waits on I/O, workers are the limit.** With a 50 ms
  call, 10 workers sustained exactly 100/s in both runs (10 workers ÷ about
  100 ms per run); 32 workers sustained 149/s and peaked at 193/s.
- The webhook's own answer (the enqueue) never failed. Over a whole ramp its
  median was 4 to 33 ms and its p99 23 to 760 ms; it was slowest with 32
  workers, whose claims compete with the inserts for the same database.

## Fairness: a noisy tenant

Twenty quiet tenants sent 2 deliveries/s each (41/s in all, a third of the
capacity) for 40 s, with 10 workers. In the second run one more tenant
flooded 300/s, 150 times a quiet tenant's rate and more than twice the
capacity. In the third the noisy tenant was also capped with
`limits.maxConcurrentExecutions: 2`.

| Run | Quiet wait p50 / p95 / p99 (ms) | Slowest quiet tenant's p95 (ms) | Noisy wait p50 | Quiet share of starts | Completed /s |
| --- | --- | ---: | --- | ---: | ---: |
| quiet tenants alone | 6 / 14 / 33 | 18 | — | 100% | 41 |
| + noisy tenant | 235 / 689 / 831 | 828 | 74 s | 48% | 85 |
| + noisy tenant, quota 2 | 53 / 223 / 277 | 283 | n/a (most never started) | 67% | 60 |

Fair claiming does what it says: while the noisy tenant's backlog grew to
10,000 runs and its median run waited 74 s, every quiet delivery started, the
quiet tenants got their whole offered rate, and no quiet tenant fared much
worse than the others. It does **not** keep a quiet tenant's wait where it
was: p99 rose from 33 ms to 831 ms, because each claim gets slower as the
noisy tenant's backlog grows (next section). Capping the noisy tenant's
concurrency cut the quiet p99 to 277 ms but did not shrink its backlog, and
with the cap the per-tenant quota lock (`pg_advisory_xact_lock`) became a
quarter of the database's time.

## Per-tenant webhook allowance

With the default `ratelimit.webhook_per_minute: 600`, one tenant offered 40/s
for 30 s and another 5/s. The flooding tenant had 898 of 1,236 deliveries
accepted, which is the documented bucket: 600 at once, then 10 per second
(600 + 30 × 10 = 900). The other 338 answered `429` with `Retry-After: 1` and
the problem code `rate_limited`, before any execution existed. The second
tenant had all 141 accepted. The allowance is per tenant and behaves as
[documented](/operate/configuration-reference/#ratelimitwebhook_per_minute).

## Breaking point

Ten tenants, 10 workers, offered 100, 200, 400 and 800 deliveries/s for 15 s
each, then nothing for 45 s:

| Stage | Offered /s | Completed /s | Queued at stage end | Wait p50 | Fair-pick query (sampled) |
| --- | ---: | ---: | ---: | ---: | ---: |
| 1 | 102 | 102 | 0 | 9 ms | 0.6 ms |
| 2 | 200 | 188 | 171 | 0.8 s | 0.7 ms |
| 3 | 403 | 123 | 4,241 | 27 s | 8 ms |
| 4 | 812 | 54 | 15,356 | n/a | 34 ms |
| 5 (no arrivals) | 0 | 84 | 12,127 | n/a | 17 ms |

What fails first is **the claim path in PostgreSQL**, and it fails by slowing
down, not by erroring:

- Ingress never pushed back. Every delivery was accepted (`2xx`) at up to
  812/s, no 5xx, no transport error, no warning or error in the server log,
  and the server process stayed up. There is no bound on queue depth, so
  past capacity the queue grows for as long as the overload lasts.
- **Throughput falls as the backlog grows**, so the queue does not recover
  on its own. Completions dropped from 188/s to 54/s while the backlog grew,
  and with no new arrivals at all the drain ran at 84/s against 12,000
  queued runs, under half the rate the same server managed with an empty
  queue.
- In `pg_stat_statements` for this run, the fair-claim tenant pick took 60%
  of the database's execution time (13,654 calls, mean 6.7 ms) and the claim
  candidate select another 20% (mean 2.4 ms). Both scan work proportional to
  the queue: the tenant pick aggregates every queued row on every claim
  (a sequential scan of the executions table in the plan), and the candidate
  select reads every execution of the chosen tenant, history included, then
  sorts. PostgreSQL connections stayed at 20 of 200; the pool was not the
  limit.

The tenant count may matter too: the 100-tenant ramp sustained 196/s and
drained its backlog, the one-tenant ramp 97/s, and the candidate select's cost
follows one tenant's executions. But background load also differed between
those two runs, so this suite does not separate the causes.

## Knobs that move it

| Knob | What it changed here |
| --- | --- |
| `execution.max_concurrent` | Raises the ceiling of I/O-bound workflows (50 ms call: 100/s at 10 workers, 149/s sustained at 32). For cheap workflows the database was the limit and 4, 10 and 32 workers measured within the noise. |
| `database.max_open_conns` | Derived as workers plus headroom (at most 50). Connections to the database peaked at 14 to 42 of PostgreSQL's 200. The test did not measure time spent waiting for a pooled connection. |
| `limits.maxConcurrentExecutions` | Bounds one tenant's share of the workers. It protected quiet tenants' p99 (831 → 277 ms) but does not bound that tenant's queue. |
| `ratelimit.webhook_per_minute` (and the tenant's `rateLimit.webhookPerMinute`) | The only ingress bound. Sized under the queue's sustained rate, it is what keeps a flood from becoming a backlog. |
| PostgreSQL CPU | The limit for cheap workflows on this machine. A database on its own cores, rather than beside the server and the generator, would move it. |

These are one machine's numbers: a different disk, a separate database
server, more cores or less background load will each move them, which the
two repeated ramps above already show. Re-measure before relying on any of
them.
