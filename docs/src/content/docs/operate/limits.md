---
title: Queue limits
description: How much one machine could run before it fell behind, how much data a run may hold, and which settings move those points.
---

On a virtual machine with four cores, KilasFlow ran about 200 small workflows a second
together with its database. At 100 a second, the median run waited 4 to 5 ms for a worker. Past
200 nothing failed: the queue grew, and it emptied when the load stopped.

These figures come from one small machine and are no promise. [Measure your
own](#measure-your-own).

## Which setting to change

| Setting | What it did here |
| --- | --- |
| `execution.max_concurrent` | Usually best left alone. Unset, 10 runs work at once, and runs with little data that wait for another service do not count. Set, it limits every run under way, also those that wait. For small workflows the processor was the limit: 4 and 32 workers both sustained 205/s. |
| `execution.max_queued_per_tenant` | Limits how many webhook runs one tenant may have waiting. During a flood of 600/s, a limit of 1,000 gave more completed runs than the default of 10,000: 166/s, not 105/s. |
| `ratelimit.webhook_per_minute`, or a tenant's `rateLimit.webhookPerMinute` | Limits how fast one tenant's deliveries come in. Keep it below what the server sustains. |
| A tenant's `limits.maxConcurrentExecutions` | Protects the other tenants. Workers stay idle when that tenant has most of the work. |
| `database.max_open_conns` | Was not the limit: at most 41 of PostgreSQL's 200 connections were in use. The time spent waiting for a connection was not measured. |
| More processor for PostgreSQL | The server and the database together filled four cores near 300 runs/s. A database on its own machine moves that point. |

## Throughput

Two workflows ran, each started by a webhook:

- **light** has small nodes only: Webhook, Set, IF, then Set or No-op.
- **http50** calls a service that takes 50 ms to answer.

*Sustained* is the best 15 seconds in which the server kept up. *Peak* is the best 15 seconds
of all. The waits are for 100 deliveries a second.

| Workflow | Tenants | Workers | Sustained /s | Peak /s | Wait p50 / p95 / p99, ms | Start to end p99, ms |
| --- | ---: | ---: | ---: | ---: | --- | ---: |
| light | 1 | 10 | 207 | 282 | 4 / 9 / 14 | 41 |
| light | 10 | 10 | 149 | 230 | 4 / 7 / 10 | 27 |
| light | 100 | 10 | 204 | 248 | 5 / 9 / 14 | 41 |
| light | 10 | 4 | 205 | 263 | 4 / 13 / 42 | 61 |
| light | 10 | 32 | 205 | 265 | 4 / 8 / 106 | 182 |
| http50 | 10 | 10 | 143 | 150 | 4 / 20 / 38 | 97 |
| http50 | 10 | 32 | 293 | 321 | 4 / 9 / 22 | 90 |

The second row reads 149 because that run missed the step at 200/s by 9%.

The webhook itself always answered. Its median was 2 to 10 ms and its p99 8 to 46 ms, slowest
with 32 workers.

## Too much work

Ten tenants and 10 workers got more deliveries every 15 seconds, and then none:

| Offered /s | Completed /s | Queued at the end | Wait p50 |
| ---: | ---: | ---: | ---: |
| 102 | 102 | 0 | 4 ms |
| 200 | 200 | 1 | 5 ms |
| 403 | 299 | 1,510 | 2.7 s |
| 812 | 218 | 10,114 | 21 s |
| 0 | about 350 | 0 after 29.7 s | |

Every delivery was accepted, up to 812 a second, with no error in the log. All 22,760 runs
succeeded. The processor ran out first, and most of the database's time went into choosing
the next run. That cost grows with the number of tenants that have work waiting, not with the
length of the queue.

Runs past capacity vary: an earlier measurement completed 274/s in the 812/s step.

## One busy tenant

Twenty quiet tenants sent 2 deliveries a second each. Then one more tenant sent 300 a second,
which is more than the server can do:

| | Quiet wait p50 / p95 / p99, ms | Slowest quiet tenant's p95, ms | Busy tenant's wait p50 | Completed /s |
| --- | --- | ---: | ---: | ---: |
| Quiet tenants alone | 4 / 6 / 8 | 7 | | 41 |
| With the busy tenant | 14 / 44 / 61 | 52 | 9.8 s | 275 |
| Busy tenant limited to 2 runs at once | 7 / 17 / 25 | 20 | 40 s | 141 |

Every quiet delivery ran. The limit made the quiet tenants faster but left 8 of 10 workers
mostly idle, so the server did about half the work. The third row is from an earlier
measurement, in which the quiet p99 without the limit was 39 ms.

## When a tenant reaches its limits

**The rate.** With the default `ratelimit.webhook_per_minute: 600`, one tenant sent 40
deliveries a second for 30 seconds. The server accepted 898 of 1,236: 600 at once, then 10 a
second. The others got `429` with `Retry-After: 1` and the code `rate_limited`. A second tenant
at 5 a second lost none.

**The queue.** Past
[`execution.max_queued_per_tenant`](/operate/configuration-reference/#executionmax_queued_per_tenant),
webhook deliveries, MCP Server Trigger calls and tool calls over the API get `429` with
`Retry-After: 30`. An Execute Sub-workflow node that starts a workflow in the background fails.
Schedules, polls and runs started from the editor or the API are never refused. The Schedule
Triggers of one workflow may have 100 intervals together. A [message
queue](/guides/message-queues/) trigger waits, and leaves its messages with the broker.

One tenant sent 600 a second for 20 seconds beside another at 5 a second, with 10 workers:

| | Limit 1,000 | Limit 10,000 (default) |
| --- | ---: | ---: |
| Accepted / refused | 4,226 / 7,918 | 11,990 / 154 |
| Longest queue | 1,004 | 9,881 |
| Completed /s during the flood | 166 | 105 |
| Busy tenant's wait p99 | 8.6 s | 31.3 s |
| Quiet tenant's wait p99 | 43 ms | 128 ms |
| Quiet tenant refused | 0 of 110 | 0 of 110 |
| Queue empty after | 3 s | 31.5 s |

Deliveries that arrive together can pass the limit by a few. Lower the default if many tenants
share few workers.

## Runs with much data

A run keeps what its steps put out until it ends. All large runs of a process share
[`execution.run_memory_mb`](/operate/configuration-reference/#executionrun_memory_mb), by
default 60% of the container's memory. Below 700 MB it is less: 256 MB of 512, 102 of 256, 64 of 192 and 32 of 128.

- A run that needs more than all of it fails at the step that went past it. The message says
  how much memory it takes and names the setting, and the steps before it stay readable.
  With *Continue on error* it goes on without that data, as long as the server has room for the
  items that say what failed. Tens of thousands of small rows that went
  through several steps can also take more than the whole server has when they are saved. Then the
  run fails as well, and the message names the server's memory.
- A run that would fit without the others waits for them, up to two minutes. It fails when
  that is over, or sooner when all the large runs wait for each other: then one that can start
  again goes back to the queue first (see below). Run a failed one again.
  *Continue on error* does not apply to this one: a run never ends well with items missing
  because the server was busy.
  An error workflow that makes much data itself can be turned away too.
- A run from the queue does not fail for that. It goes back and starts again, or goes on from its
  last Wait, once there is memory for it, for up to 30 minutes, counted anew when the server
  restarts. It fails after all if it already ran a step that may do something outside, which would
  then happen twice: an HTTP Request, even a `GET`, a message, a write, a file, any MySQL query.
  A Wait is fine, and so are Code steps and PostgreSQL queries that only read.
- A webhook or endpoint call seldom goes through the queue, so its run can still fail this way,
  also when the caller was answered at once.
- Runs with less than 1 MB of data are not counted and never wait. One with an expression that hands
  on more than that, or makes several times as much, counts while it does: from about 0.6 MB on the
  smallest servers to 8 MB on large ones. Requests to a workflow whose last runs were small are
  answered while large runs wait. Small runs from the queue, such as scheduled ones, go past them
  too, one at a time. The first request to a workflow after the server starts can wait behind them,
  and so can every run of a process that has only the worker role.
- On a busy server, runs of workflows that carry large data can start up to a minute later than small
  ones: a small run that has waited for 2 seconds goes before older large ones of its tenant, unless
  one of these has waited for a minute. When small runs alone nearly fill the server, callers of
  workflows with large data can wait longer than `webhook.response_timeout`. A process that has only
  the worker role runs everything in the order it came.
- A run from the queue begins once there is memory for its input. Until then it keeps its place
  there and others go ahead. When it has waited for 30 seconds, new runs with much data wait for
  it at times, up to 30 seconds each time.

This much data, in MB, went through a single run, by the container's memory:

| Workflow | 512 MB | 1 GB | 2 GB |
| --- | ---: | ---: | ---: |
| One step puts it out at once | 56 | 128 | 256 |
| Two more steps hand it on, SQLite | 32 | 64 | 128 |
| Two more steps hand it on, PostgreSQL | 48 | 96 | 192 |
| Several steps of 14 MB, a Wait after each | 48 | 128 | 256 |
| A loop collects it, batch by batch | 56 | 128 | 256 |

These are runs with a few long texts. Many small rows get much less far, above all with a Wait.

Keep large files out of the items: a [file](/guides/files/) is stored on disk and does not
count. For long lists, work in pages, and start a sub-workflow for each: it gives its memory
back when it ends.

This is an estimate and no guarantee: with little memory, many large runs at once can still end a
server, on SQLite more easily than on PostgreSQL. Once it is back, unfinished runs
carry on. Give it [more memory](/operate/deployment/#small-pods), or lower `execution.max_concurrent`.
The estimate leaves out:

- **Many small runs at once.** `execution.max_concurrent` bounds those that work. Those that wait for
  a service share a quarter of `execution.run_memory_mb`. The rest wait in the queue.
- **What a script makes itself.** The items that a large run hands to a script count, with the room
  they take there: about five times a long text, and more for many small fields. So a Code step may
  wait as well. What the script makes of them counts once it is returned. When a small container is
  nearly full, the script that holds the most is stopped, whichever run it belongs to. Linux may stop
  a small one too. A Code step that has made no request and stored no file yet then runs again once.
  If that was not enough, a run from the queue starts again once, with no other large run beside it,
  as described above. One that begins small can still grow beside it. Otherwise the run fails with a
  message that says so.

Opening such a run takes its turn for the same memory. The editor loads up to 20 MB of a run and
shows the size of the rest, with a button that downloads the whole run. The API answers `507` for data
the server never has the memory for, and `503` when it had none for 30 seconds. Runs come first: while
one waits for memory, opening another gets what is left beside it.

A whole run is put together in a temporary file first. Give the container a temporary folder on a
disk, or set `TMPDIR` to one. In a `tmpfs`, or with nowhere to write, the answer takes memory instead.
The largest run that can be downloaded is smaller then, and a slow download is cut off when a run
needs its memory.

An endpoint's or webhook's answer over 1 MB counts too, until its caller has it. A caller who takes
nothing for 30 seconds is cut off, and so is a slow one after 30 seconds if a run needs the memory.
For more than that, answer with a file, which is sent from storage.

Large request bodies are read in turns, from a part of the same memory. One that gets no turn within
10 seconds is answered `503` with `Retry-After`, and nothing was run. What counts is the size once it
is read: a list of many small objects takes about 40 times its text. A large body that arrives too
slowly is answered `408`, sooner when others wait. Small requests never wait.

## Measure your own

You need the repository and a PostgreSQL server:

```sh
export KILASFLOW_LOADTEST_ADMIN_DSN='postgres://postgres@127.0.0.1:55432/postgres?sslmode=disable'
make load-test                          # full suite, about half an hour
make load-test LOAD_TEST_SUITE=smoke    # harness check
```

Each scenario starts one process with every [role](/operate/deployment/#roles) on an empty database. Deliveries go out at random
moments around the set rate, whether or not the server keeps up. The waits are read from the
database afterwards. A run that never started counts as infinitely late.
[`e2e/loadtest/README.md`](https://github.com/kilaslab/kilas-flow/blob/main/e2e/loadtest/README.md)
has the method, and `e2e/loadtest/results/` the raw files.

| | This measurement |
| --- | --- |
| Machine | 4 vCPU (Intel Xeon, 2.10 GHz), 15.7 GiB memory, Linux 6.18, local ext4 disk (an fsync takes about 50 µs) |
| Shared by | The load generator, KilasFlow and PostgreSQL |
| KilasFlow | `main` at `8854b57`, built with Go 1.27.5, `ratelimit.webhook_per_minute=1000000` except in the rate test |
| PostgreSQL | 16.15, `max_connections=200`, `shared_buffers=1GB`, `work_mem=16MB`, `synchronous_commit=on`, `fsync=on` |
