---
title: Queue limits
description: How much one machine could run before it fell behind, and which settings move that point.
---

This page records what the execution queue did under load on one machine, so
an operator can size a deployment from a measurement instead of a guess. Every
number below was measured by `e2e/loadtest` in the run whose raw files are
committed under `e2e/loadtest/results/`; the runs marked *before #187* are in
`e2e/loadtest/results/before-187/`, and the first run of the two scenarios measured twice is in `e2e/loadtest/results/first-run/`. **They are single-machine numbers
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
| Software | Go 1.27.5, PostgreSQL 16.15. KilasFlow after the claim fix (#187) for every table below; the *before* columns ran commit `62715ed`, the last one without it, on the same machine and settings, the same day. The *after* runs used `main` at `8854b57` (#187 and #171 in); the remeasured breaking-point and fair-noisy files record the tested binary's commit as `binaryCommit`, a pre-rebase build of the load-test branch whose server code is that commit |
| PostgreSQL | `max_connections=200`, `shared_buffers=1GB`, `work_mem=16MB`, `synchronous_commit=on`, `fsync=on`, `pg_stat_statements` loaded |
| KilasFlow | `auth.enabled`, `ratelimit.webhook_per_minute=1000000` (except the rate-limit scenario), `execution.max_concurrent` as stated, `database.max_open_conns` derived (workers + headroom, at most 50) |
| Shared | the load generator, KilasFlow and PostgreSQL ran on the same four cores and nothing else was running. The per-process CPU figures in the result files are approximate (summed from `/proc` for the processes alive at each sample, steal time counted as busy) |

## Throughput and latency

Completions per second: *sustained* is the best 15 s stage that kept up,
*peak* the best stage of any. Latency is for the stage offered 100/s, where
every configuration kept up.

| Scenario | Tenants | Workers | Sustained /s | Peak /s | Wait p50 / p95 / p99 (ms) at 100/s | End to end p99 (ms) at 100/s |
| --- | ---: | ---: | ---: | ---: | --- | ---: |
| light | 1 | 10 | 207 | 282 | 4 / 9 / 14 | 41 |
| light | 10 | 10 | 149 | 230 | 4 / 7 / 10 | 27 |
| light | 100 | 10 | 204 | 248 | 5 / 9 / 14 | 41 |
| light | 10 | 4 | 205 | 263 | 4 / 13 / 42 | 61 |
| light | 10 | 32 | 205 | 265 | 4 / 8 / 106 | 182 |
| http50 | 10 | 10 | 143 | 150 | 4 / 20 / 38 | 97 |
| http50 | 10 | 32 | 293 | 321 | 4 / 9 / 22 | 90 |

What the rows support:

- **On this machine the light workflow sustained about 200 executions per
  second and peaked between 230 and 282**, whatever the tenant count. At
  100/s the median queue wait was 4 to 5 ms. The 10-tenant, 10-worker ramp
  missed the 200/s stage by 9% (187 of 205) and so reads 149 sustained; its
  peak, and the same ramp with 4 or 32 workers, say the same ceiling.
- **Worker count is not the limit for cheap workflows.** With 10 tenants, 4
  and 32 workers both sustained 205/s, as 1 and 100 tenants did with 10
  workers (207 and 204/s); CPU shared by the server and PostgreSQL is the
  limit.
- **For a workflow that waits on I/O, workers are the limit.** With a 50 ms
  call, 10 workers peaked at 150/s and 32 workers sustained 293/s and peaked
  at 321/s.
- The webhook's own answer (the enqueue) never failed. Over a whole ramp its
  median was 2 to 10 ms and its p99 8 to 46 ms; it was slowest with 32
  workers, whose claims compete with the inserts for the same database.

## Fairness: a noisy tenant

Twenty quiet tenants sent 2 deliveries/s each (41/s in all) for 40 s, with 10
workers. In the second run one more tenant flooded 300/s, 150 times a quiet
tenant's rate and more than the capacity. In the third the noisy tenant was
also capped with `limits.maxConcurrentExecutions: 2`.

| Run | Quiet wait p50 / p95 / p99 (ms) | Slowest quiet tenant's p95 (ms) | Noisy wait p50 | Quiet share of starts | Completed /s |
| --- | --- | ---: | --- | ---: | ---: |
| quiet tenants alone | 4 / 6 / 8 | 7 | — | 100% | 41 |
| + noisy tenant | 14 / 44 / 61 | 52 | 9.8 s | 15% | 275 |
| + noisy tenant, quota 2 | 7 / 17 / 25 | 20 | 40 s | 29% | 141 |
| + noisy tenant, *before #187* | 196 / 825 / 1,187 | 1,284 | 60 s (backlog not drained) | 45% | 90 |

Fair claiming does what it says: every quiet delivery started, the quiet
tenants got their whole offered rate, and the slowest quiet tenant fared about
as well as the median one. With a noisy neighbour flooding past capacity, a
quiet tenant's p99 wait rose from 8 ms to 61 ms, and the noisy tenant's
backlog of 3,400 runs drained once its flood stopped. Before #187 the quiet
p99 rose to 1.2 s, because each claim got slower as the noisy tenant's
backlog grew; the whole server completed 90 runs a second instead of 275,
and about 1,900 runs were still unfinished when the measurement was cut off. (An
earlier run of the same scenario after #187, in `results/first-run/`,
measured a quiet p99 of 39 ms and 292 completions a second; runs past capacity vary by about that much
on this VM.)

Capping the noisy tenant's concurrency cut the quiet p99 further, to 25 ms
(measured alongside that earlier run, `fair-noisy-quota.json`),
but it also cut the server's completions to 141/s: with two of ten workers
allowed to the tenant that has almost all the work, the rest sit idle. The cap
protects other tenants; it does not shrink the capped tenant's backlog.

## Per-tenant webhook allowance

With the default `ratelimit.webhook_per_minute: 600`, one tenant offered 40/s
for 30 s and another 5/s. The flooding tenant had 898 of 1,236 deliveries
accepted, which is the documented bucket: 600 at once, then 10 per second
(600 + 30 × 10 = 900). The other 338 answered `429` with `Retry-After: 1` and
the problem code `rate_limited`, before any execution existed. The second
tenant had all 141 accepted. The allowance is per tenant and behaves as
[documented](/operate/configuration-reference/#ratelimitwebhook_per_minute).

## Per-tenant queue bound

`execution.max_queued_per_tenant` stops one tenant's webhook deliveries from
growing the shared queue without bound: once that tenant has that many runs
waiting, its next delivery answers `429` with `Retry-After: 30` and nothing
is queued. An MCP Server Trigger answers its tool list and tool calls the
same way, as does a tool call over the API (`POST /api/v1/tools/{name}/call`),
and an Execute Sub-workflow node that starts a workflow in the background fails. Schedules, polls (Telegram's included) and other runs started from the
editor or the API are never refused by it, since nothing would retry them. A
trigger that reads a [message queue](/guides/message-queues/) waits for room and
leaves its messages with the broker. One tenant offered 600/s for 20 s beside another at
5/s, with 10 workers (`results/queue-bound*.json`):

| | Bound 1,000 | Default bound 10,000 |
| --- | ---: | ---: |
| Flood deliveries accepted / refused | 4,226 / 7,918 | 11,990 / 154 |
| Deepest queue | 1,004 | 9,881 |
| Completed /s during the flood | 166 | 105 |
| Flood wait p99 | 8.6 s | 31.3 s |
| Calm tenant wait p99 | 43 ms | 128 ms |
| Calm tenant refused | 0 of 110 | 0 of 110 |
| Backlog finished after the flood stopped | 3 s | 31.5 s |

A refusal took about 3 ms. The queue stopped at 1,004 rather than 1,000
because the count and the insert are separate statements, so concurrent
deliveries can pass the bound by a few. A shallower queue was also a faster
one: the workers completed more runs per second with 1,000 waiting than with
10,000, and the quiet tenant's wait fell with it. The default is deep enough
not to refuse an ordinary burst; a deployment with many tenants sharing few
workers can lower it.

## Breaking point

Ten tenants, 10 workers, offered 100, 200, 400 and 800 deliveries/s for 15 s
each, then nothing while the server drains, for up to 60 s:

| Stage | Offered /s | Completed /s | Queued at stage end | Wait p50 | Completed /s *before #187* | Queued (drain: unfinished) *before* | Wait p50 *before* |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | 102 | 102 | 0 | 4 ms | 102 | 0 | 4 ms |
| 2 | 200 | 200 | 1 | 5 ms | 200 | 1 | 6 ms |
| 3 | 403 | 299 | 1,510 | 2.7 s | 221 | 2,628 | 6.0 s |
| 4 | 812 | 218 | 10,114 | 21 s | 102 | 12,980 | 46 s |
| Drain (no arrivals) | 0 | about 350 | 0 after 29.7 s | — | about 200 | 1,120 after 60 s | — |

What fails first is the machine's CPU, and the queue now fails by waiting, not
by collapsing:

- Ingress never pushed back. Every delivery was accepted (`2xx`) at up to
  812/s, no 5xx, no transport error, no warning or error in the server log,
  and the server process stayed up. Spread over ten tenants, no tenant's
  queue reached the per-tenant bound (measured before it existed, and its
  default of 10,000 would not have been reached), so past capacity the
  queue grows for as long as the overload lasts.
- **After #187 the server keeps working through a backlog and recovers on
  its own.** Stage 4 completions averaged 218/s (single seconds as low as
176) with 10,000 runs queued, and
  once arrivals stopped it finished the whole backlog in 30 s; all 22,760
  runs succeeded. Before #187 completions fell to 102/s at stage 4, and
  1,120 runs were still unfinished 60 s after the last arrival. Stage 4 is
  the noisiest number here: the first run after #187 (`results/first-run/`)
  completed 274/s there.
- In `pg_stat_statements`, the fair-claim tenant pick was 58% of the
  database's execution time before #187 (mean 4.3 ms a call, a grouped scan
  of every queued run) and the claim candidate select another 23% (mean
  1.9 ms). After it, the pick averaged 0.8 ms. Under this overload it was
  still the largest single statement (43% of database time, writing node
  runs next at 15%), so it is the next thing to make cheaper.
- Measured separately with `EXPLAIN ANALYZE` on an idle database (not in
  the result files), the pick's
  cost follows the number of **tenants with queued work**, not the depth of
  the queue: it reads one index entry per such tenant, about 1.5 ms with
  100 tenants holding 60 queued runs each. PostgreSQL connections stayed
  at 19 of 200 in this scenario; the pool was not the limit.

## Knobs that move it

| Knob | What it changed here |
| --- | --- |
| `execution.max_concurrent` | Raises the ceiling of I/O-bound workflows (50 ms call: 150/s peak at 10 workers, 293/s sustained at 32). For cheap workflows CPU was the limit: 4 and 32 workers sustained the same 205/s. |
| `database.max_open_conns` | Derived as workers plus headroom (at most 50). Connections to the database peaked at 13 to 41 of PostgreSQL's 200. The test did not measure time spent waiting for a pooled connection. |
| `limits.maxConcurrentExecutions` | Bounds one tenant's share of the workers. It protected quiet tenants' p99 (39 → 25 ms, first run) but leaves workers idle when that tenant has most of the work, and does not bound its queue. |
| `ratelimit.webhook_per_minute` (and the tenant's `rateLimit.webhookPerMinute`) | Bounds a tenant's delivery rate. Size it under the queue's sustained rate: it is what keeps a flood from becoming a backlog. |
| `execution.max_queued_per_tenant` | Bounds how deep one tenant's backlog may get from webhooks. At 1,000 against a 600/s flood it kept the queue at about 1,000, raised completions from 105/s to 166/s and cut the backlog's recovery from 31.5 s to 3 s. |
| CPU for PostgreSQL | With the claim fixed, the server and the database together saturate four cores near 300 runs a second. A database on its own cores, rather than beside the server and the generator, would move it. |

These are one machine's numbers: a different disk, a separate database
server, more cores or less background load will each move them. Re-measure
before relying on any of them.
