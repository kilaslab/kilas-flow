---
title: Capacity compared with n8n
description: Speed, memory and start-up of KilasFlow and n8n on one machine, and where n8n is ahead.
---

Both products ran the same workflows on the same machine, each as one process:

- **Speed.** KilasFlow was faster in all 14 workflows, 8 everyday ones and 6 with a lot of data: from
  1.2 times as fast for heavy arithmetic to 38 times for the smallest webhook.
- **Memory.** KilasFlow used less at rest. Its peak was higher with 500 KB payloads, 1,095 MiB
  against 811, and in 7 of the 12 runs with a lot of data.
- **Small servers.** KilasFlow ran in 256 MiB. n8n did not start with less than 512.
- **Saving.** Small runs gain most from the way KilasFlow [saves them](#small-and-everyday-workflows),
  just after the answer.
- **Where Node.js is ahead.** Scripts made of many small functions or objects run 5 to 15 times
  faster on Node.js, which n8n uses, than on KilasFlow's built-in engine.

| | |
| --- | --- |
| Date | 28 December 2026, one product at a time |
| KilasFlow | 0.2.0, built from commit `a7786679` |
| n8n | 3.7.6, the `stable` image that day, as a single process. [Queue mode](#queue-mode) has its own table. |
| Machine | A cloud virtual machine with four Intel Xeon cores at 2.3 GHz |
| Shares | Two cores and 4 GiB of memory for each product, one core for PostgreSQL 17, one for the load generator |

## Start-up and idle cost

| | KilasFlow | n8n |
| --- | ---: | ---: |
| First start to ready, s | 0.51 | 12.1 |
| Restart to the first answer, s | 0.35 | 6.2 |
| Idle memory, MiB | 29 | 363 |
| Idle CPU, % of a core | 0.41 | 0.50 |
| PostgreSQL CPU while idle, % of a core | 0.16 | 0.47 |

One round.

## Small and everyday workflows

**The two save runs differently, and that is part of these speeds.** KilasFlow answers a run that
only computes first, and saves it just after, together with others. If the server is killed
before that, usually within 0.2 seconds of the answer, [the history of that run is
lost](/concepts/execution-model/#when-a-run-is-saved). n8n writes a row for each run before it starts.
In the call to a service, both have a row before the call.

One caller:

| Workflow | KilasFlow, runs/s | n8n, runs/s | KilasFlow p50, ms | n8n p50, ms | KilasFlow CPU per run, ms | n8n CPU per run, ms | KilasFlow peak, MiB | n8n peak, MiB |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Webhook, one Set node, answer | 1,875 | 98.5 | 0.48 | 9.3 | 0.49 | 8.2 | 170 | 1,175 |
| The same with an If branch | 1,610 | 99.1 | 0.54 | 9.7 | 0.60 | 8.4 | 179 | 1,266 |
| Call to a service that takes 50 ms | 18.9 | 15.5 | 52.6 | 64.0 | 2.4 | 13.6 | 149 | 890 |
| Code node over 200 items | 181 | 65.2 | 4.5 | 14.3 | 7.2 | 13.9 | 223 | 1,340 |
| Split, compute, filter and total 1,000 items | 61.0 | 15.4 | 14.3 | 64.6 | 24.7 | 60.2 | 835 | 747 |
| Loop over 100 items in batches of 10 | 379 | 59.7 | 1.9 | 15.7 | 3.4 | 16.1 | 452 | 1,041 |
| 500 KB in and out | 53.0 | 30.7 | 17.4 | 31.6 | 29.8 | 27.1 | 968 | 824 |
| Code node, heavy arithmetic | 97.3 | 75.6 | 10.1 | 12.5 | 10.9 | 12.7 | 142 | 965 |

32 callers at once:

| Workflow | KilasFlow, runs/s | n8n, runs/s | KilasFlow p50, ms | n8n p50, ms | KilasFlow CPU per run, ms | n8n CPU per run, ms | KilasFlow peak, MiB | n8n peak, MiB |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Webhook, one Set node, answer | 6,324 | 165 | 3.8 | 185 | 0.29 | 7.1 | 374 | 1,340 |
| The same with an If branch | 4,951 | 152 | 4.9 | 201 | 0.38 | 7.5 | 464 | 828 |
| Call to a service that takes 50 ms | 454 | 133 | 63.2 | 233 | 0.90 | 8.3 | 168 | 816 |
| Code node over 200 items | 255 | 115 | 124 | 268 | 7.5 | 12.1 | 277 | 1,130 |
| Split, compute, filter and total 1,000 items | 68.0 | 17.9 | 461 | 1,710 | 24.2 | 59.6 | 871 | 1,081 |
| Loop over 100 items in batches of 10 | 377 | 87.1 | 85.8 | 356 | 3.0 | 13.8 | 515 | 1,075 |
| 500 KB in and out | 53.1 | 40.7 | 595 | 758 | 37.4 | 29.7 | 1,095 | 811 |
| Code node, heavy arithmetic | 177 | 148 | 178 | 202 | 11.0 | 11.6 | 158 | 985 |

Both tables are medians of three rounds, on PostgreSQL. The peak is the highest memory use
during the measurement. All workflows of a round share one process, so it includes what
earlier ones left behind.

## Runs with a lot of data

One caller:

| Workflow | KilasFlow, runs/s | n8n, runs/s | KilasFlow p50, ms | n8n p50, ms | KilasFlow CPU per run, ms | n8n CPU per run, ms | KilasFlow peak, MiB | n8n peak, MiB |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 10,000 items through five nodes | 5.5 | 1.5 | 184 | 643 | 282 | 708 | 1,373 | 1,457 |
| 30 expressions for each of 1,000 items | 23.8 | 4.3 | 40.2 | 229 | 52.8 | 237 | 1,124 | 1,016 |
| Loop of 1,000 passes | 19.8 | 4.2 | 50.0 | 229 | 57.1 | 327 | 1,210 | 1,128 |
| A sub-workflow for each of 100 items | 3.7 | 1.2 | 268 | 800 | 167 | 511 | 537 | 1,035 |
| 5,000 rows to CSV and back | 18.1 | 1.3 | 50.8 | 772 | 82.3 | 890 | 1,112 | 1,022 |
| Ten Code nodes in a row, 200 items | 26.6 | 16.6 | 36.3 | 58.8 | 49.6 | 70.4 | 515 | 1,224 |

Four callers:

| Workflow | KilasFlow, runs/s | n8n, runs/s | KilasFlow p50, ms | n8n p50, ms | KilasFlow CPU per run, ms | n8n CPU per run, ms | KilasFlow peak, MiB | n8n peak, MiB |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 10,000 items through five nodes | 5.1 | 1.7 | 776 | 2,267 | 396 | 640 | 1,462 | 1,437 |
| 30 expressions for each of 1,000 items | 29.7 | 4.4 | 126 | 896 | 64.1 | 229 | 1,141 | 1,063 |
| Loop of 1,000 passes | 19.6 | 4.2 | 209 | 914 | 58.8 | 341 | 1,165 | 1,117 |
| A sub-workflow for each of 100 items | 6.6 | 2.0 | 603 | 1,970 | 127 | 447 | 168 | 1,112 |
| 5,000 rows to CSV and back | 20.1 | 1.3 | 199 | 3,068 | 97.5 | 941 | 1,210 | 923 |
| Ten Code nodes in a row, 200 items | 34.6 | 22.1 | 114 | 175 | 54.7 | 67.0 | 535 | 1,499 |

Both tables are medians of two rounds.

## Small servers

One core and 256 or 512 MiB of memory. Runs per second, one round:

| Workflow, 8 callers, one core | KilasFlow, 256 MiB | KilasFlow, 512 MiB | n8n, 512 MiB | KilasFlow, 512 MiB, SQLite | n8n, 512 MiB, SQLite |
| --- | ---: | ---: | ---: | ---: | ---: |
| Webhook, one Set node, answer | 2,862 | 2,910 | 76.6 | 1,580 | 67.9 |
| The same with an If branch | 2,120 | 2,141 | 72.3 | 1,225 | 63.6 |
| Call to a service that takes 50 ms | 152 | 151 | 51.3 | 152 | 40.1 |
| Code node over 200 items | 123 | 119 | 40.5 | 109 | 36.4 |
| Split, compute, filter and total 1,000 items | 25.1 | 31.7 | 10.1 | 28.6 | 7.0 |
| Loop over 100 items in batches of 10 | 268 | 275 | 39.6 | 180 | 33.5 |
| 500 KB in and out | 18.3 | 27.6 | 15.7 | 20.3 | 15.6 |
| Code node, heavy arithmetic | 90.1 | 91.7 | 54.5 | 91.1 | 45.9 |

With 256, 320 and 384 MiB n8n did not start. At 512 MiB it needed a smaller Node.js heap, set by
hand (`--max-old-space-size=320`). KilasFlow ran with its defaults. On SQLite n8n waits for the disk
after every write (`synchronous` FULL), and KilasFlow does not (NORMAL).

With 100 different workflows called in turn, on one core and 512 MiB with 8 callers, KilasFlow
answered 1,976 small webhooks a second and n8n 68.5, on PostgreSQL. Whether all these runs were
saved was not checked.

## Queue mode

n8n can spread runs over several processes. In the comparison of 22 December 2026, with n8n 3.6.8, one main
process and two workers of 16 runs each shared the same two cores. This was not measured again.

| Workflow, 32 callers, runs/s | n8n, one process | n8n, main and two workers |
| --- | ---: | ---: |
| Webhook, one Set node, answer | 129 | 132 |
| The same with an If branch | 120 | 153 |
| Call to a service that takes 50 ms | 104 | 133 |
| Code node over 200 items | 79.0 | 101 |
| Split, compute, filter and total 1,000 items | 13.3 | 24.4 |
| Loop over 100 items in batches of 10 | 66.0 | 74.3 |
| 500 KB in and out | 30.7 | 27.9 |
| Code node, heavy arithmetic | 111 | 120 |

## How it was measured

The program is in the repository, at `e2e/compare`. Its
[README](https://github.com/kilaslab/kilas-flow/blob/main/e2e/compare/README.md) has the
commands for the other tables.

```bash
make compare COMPARE_ARGS='-out load.jsonl'
python3 e2e/compare/summarise.py load.jsonl
```

- Each workflow is one document in n8n's export format. n8n loads it, and KilasFlow imports
  the same document.
- Every answer is compared with the expected one. On PostgreSQL, each product's database must hold
  as many succeeded runs as requests were answered.
- Each round starts both products on an empty database, KilasFlow first. Every workflow is warmed up before it is
  timed.
- Both save the full data of every run.
- On the large server both may hold 40 PostgreSQL connections, and KilasFlow ran 32 executions at once
  (its default is 10). n8n sets no limit. KilasFlow's webhook allowance was raised out of the way,
  because n8n has none. The small servers used each product's own pool, 15 connections for KilasFlow and
  2 for n8n.

## What to keep in mind

- This is one machine on one day. Expect other figures on other hardware, and compare the
  ratios.
- Callers wait for their answer before they ask again, so the latency at 32 callers is that of
  a full queue.
- An API Endpoint set to [Durable](/concepts/api-endpoints/#durable-or-fast) saves each run before it
  starts, and is slower than the webhooks measured here.
- KilasFlow's built-in engine does not compile JavaScript to machine code, as n8n's V8 does. Plain
  arithmetic comes close. Most other scripts take longer, above all those made of many small
  functions or objects. For these you can run Code nodes
  [on Node.js](/guides/code-javascript/#the-nodejs-engine) in KilasFlow too.
- From 1 GiB up, KilasFlow uses [spare memory](/operate/deployment/#memory) to work faster, so its peak
  under load is higher than it has to be.
- KilasFlow was improved before this measurement, partly on what earlier rounds of this
  comparison showed. n8n got no such work, only the larger connection pool.
- Not measured: the number of integrations, the editor, and days of continuous use.

[Engine benchmark](/operate/benchmark/) is an older measurement of one request at a time,
against n8n 2.33.7 on a laptop.
