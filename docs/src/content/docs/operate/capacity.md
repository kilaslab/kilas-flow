---
title: Capacity compared with n8n
description: Speed, memory and start-up of KilasFlow and n8n on one machine, and where n8n is faster.
---

Both products ran the same workflows on the same machine, each as one process:

- **Speed.** KilasFlow was as fast as n8n or faster in 12 of 14 workflows.
- **Where n8n was faster.** Code nodes that mostly compute ran several times faster on n8n,
  and ten Code nodes in a row slightly faster.
- **Memory.** KilasFlow used less at rest. Its peak was higher than n8n's with 10,000 items,
  and under load with 1,000 items or payloads of 500 KB.
- **Start-up.** KilasFlow started faster.

| | |
| --- | --- |
| Date | 22 December 2026, one product at a time |
| KilasFlow | `main` at commit `a4d3aa6d` |
| n8n | 3.6.8, the `stable` image that day, as a single process. [Queue mode](#queue-mode) has its own table. |
| Machine | A cloud virtual machine with four Intel Xeon cores at 2.1 GHz |
| Shares | Two cores and 4 GiB of memory for each product, one core for PostgreSQL 17, one for the load generator |

## Start-up and idle cost

| | KilasFlow | n8n |
| --- | ---: | ---: |
| First start to ready, s | 0.63 | 13.30 |
| Restart to the first answer, s | 0.43 | 7.34 |
| Idle memory, MiB | 32 | 411 |
| Idle CPU, % of a core | 4.6 | 7.3 |
| PostgreSQL CPU while idle, % of a core | 2.2 | 0.4 |
| Image to download, MB | 29.4 | 322 |

Medians of five rounds.

## One caller

| Workflow | KilasFlow, runs/s | n8n, runs/s | KilasFlow p50, ms | n8n p50, ms | KilasFlow CPU per run, ms | n8n CPU per run, ms | KilasFlow peak, MiB | n8n peak, MiB |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Webhook, one Set node, answer | 179 | 59.1 | 5.2 | 16.4 | 5.2 | 12.8 | 62 | 1,137 |
| The same with an If branch | 174 | 58.8 | 5.6 | 16.4 | 5.5 | 12.7 | 118 | 1,026 |
| Call to a service that takes 50 ms | 17.0 | 14.0 | 58.8 | 71.3 | 11.6 | 17.5 | 288 | 873 |
| Code node over 200 items | 51.5 | 39.8 | 19.0 | 24.4 | 23.0 | 22.0 | 328 | 1,037 |
| Split, compute, filter and total 1,000 items | 26.9 | 10.8 | 36.2 | 89.2 | 47.7 | 89.3 | 520 | 747 |
| Loop over 100 items in batches of 10 | 77.6 | 41.7 | 12.6 | 23.1 | 12.4 | 21.3 | 319 | 869 |
| 500 KB in and out | 21.9 | 20.9 | 44.4 | 46.3 | 56.6 | 39.6 | 651 | 782 |
| Code node, heavy arithmetic | 10.9 | 43.4 | 90.5 | 22.7 | 98.8 | 19.6 | 338 | 929 |

## 32 callers at once

| Workflow | KilasFlow, runs/s | n8n, runs/s | KilasFlow p50, ms | n8n p50, ms | KilasFlow CPU per run, ms | n8n CPU per run, ms | KilasFlow peak, MiB | n8n peak, MiB |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Webhook, one Set node, answer | 246 | 129 | 123 | 240 | 4.1 | 9.2 | 96 | 1,324 |
| The same with an If branch | 233 | 120 | 133 | 256 | 4.5 | 10.0 | 152 | 826 |
| Call to a service that takes 50 ms | 199 | 104 | 159 | 300 | 4.8 | 10.7 | 308 | 723 |
| Code node over 200 items | 99.1 | 79.0 | 310 | 390 | 18.9 | 17.6 | 359 | 1,010 |
| Split, compute, filter and total 1,000 items | 38.2 | 13.3 | 795 | 2,313 | 49.3 | 82.1 | 878 | 738 |
| Loop over 100 items in batches of 10 | 104 | 66.0 | 302 | 463 | 11.1 | 18.4 | 356 | 923 |
| 500 KB in and out | 34.6 | 30.7 | 885 | 1,004 | 54.5 | 38.0 | 981 | 792 |
| Code node, heavy arithmetic | 19.3 | 111 | 1,607 | 279 | 101 | 15.2 | 315 | 917 |

Both tables are medians of four rounds, on PostgreSQL. The peak is the highest memory use
during the measurement. All workflows of a round share one process, so it includes what
earlier ones left behind.

## Runs with a lot of data

One caller:

| Workflow | KilasFlow, runs/s | n8n, runs/s | KilasFlow p50, ms | n8n p50, ms | KilasFlow CPU per run, ms | n8n CPU per run, ms | KilasFlow peak, MiB | n8n peak, MiB |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 10,000 items through five nodes | 3.8 | 1.2 | 260 | 750 | 408 | 882 | 1,800 | 1,486 |
| 30 expressions for each of 1,000 items | 10.6 | 2.5 | 92.9 | 389 | 113 | 434 | 1,184 | 1,308 |
| Loop of 1,000 passes | 5.1 | 3.5 | 193 | 278 | 169 | 404 | 503 | 1,204 |
| A sub-workflow for each of 100 items | 2.2 | 0.8 | 441 | 1,185 | 282 | 720 | 326 | 1,159 |
| 5,000 rows to CSV and back | 9.2 | 0.9 | 108 | 1,051 | 191 | 1,230 | 935 | 1,057 |
| Ten Code nodes in a row, 200 items | 11.2 | 12.4 | 86.9 | 79.1 | 118 | 94.4 | 474 | 1,289 |

Four callers:

| Workflow | KilasFlow, runs/s | n8n, runs/s | KilasFlow p50, ms | n8n p50, ms | KilasFlow CPU per run, ms | n8n CPU per run, ms | KilasFlow peak, MiB | n8n peak, MiB |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 10,000 items through five nodes | 4.2 | 1.5 | 926 | 2,583 | 467 | 732 | 1,843 | 1,500 |
| 30 expressions for each of 1,000 items | 15.5 | 3.0 | 256 | 1,269 | 125 | 355 | 483 | 1,259 |
| Loop of 1,000 passes | 6.8 | 3.8 | 591 | 1,049 | 170 | 381 | 522 | 1,183 |
| A sub-workflow for each of 100 items | 4.7 | 1.7 | 832 | 2,313 | 203 | 544 | 321 | 1,019 |
| 5,000 rows to CSV and back | 9.7 | 1.0 | 400 | 3,964 | 197 | 1,188 | 1,009 | 1,121 |
| Ten Code nodes in a row, 200 items | 15.2 | 16.5 | 261 | 237 | 123 | 88.1 | 404 | 1,389 |

Both tables are medians of four rounds. With 1 GiB of memory for the engine, medians of two
rounds:

| Workflow, one caller, 1 GiB | KilasFlow, runs/s | n8n, runs/s | KilasFlow peak, MiB | n8n peak, MiB |
| --- | ---: | ---: | ---: | ---: |
| 10,000 items through five nodes | 3.7 | 1.2 | 508 | 657 |
| Loop of 1,000 passes | 6.5 | 3.1 | 270 | 604 |
| 5,000 rows to CSV and back | 10.2 | 0.9 | 492 | 640 |

## JavaScript on Node.js

KilasFlow runs Code nodes on an interpreter in its binary. You can choose [Node.js
instead](/guides/code-javascript/#the-nodejs-engine), which the other tables here do not use.
It has to be installed beside the server, and the container has to run without Docker's
default seccomp profile. Runs per second, medians of four rounds:

| Workflow | Callers | KilasFlow, built-in engine | KilasFlow, Node.js engine | n8n |
| --- | ---: | ---: | ---: | ---: |
| Code node over 200 items | 1 | 64.7 | 84.9 | 45.8 |
| Code node over 200 items | 32 | 121 | 152 | 81.0 |
| Split, compute, filter and total 1,000 items | 1 | 32.4 | 29.9 | 11.4 |
| Split, compute, filter and total 1,000 items | 32 | 42.7 | 39.7 | 14.6 |
| Code node, heavy arithmetic | 1 | 12.3 | 95.5 | 51.7 |
| Code node, heavy arithmetic | 32 | 22.1 | 182 | 115 |

## More callers

The smallest workflow, medians of two rounds. No request failed.

| Callers | 32 | 128 | 512 |
| --- | ---: | ---: | ---: |
| KilasFlow, runs/s | 279 | 274 | 235 |
| n8n, runs/s | 140 | 154 | 170 |

## Queue mode

n8n can spread runs over several processes. Here one main process and two workers of 16 runs
each shared the same two cores. Each had a third of the 4 GiB and of the connections. The
figures are runs per second. The last column is the median of two rounds, measured an hour after
the other two.

| Workflow, 32 callers | KilasFlow, one process | n8n, one process | n8n, main and two workers |
| --- | ---: | ---: | ---: |
| Webhook, one Set node, answer | 246 | 129 | 132 |
| The same with an If branch | 233 | 120 | 153 |
| Call to a service that takes 50 ms | 199 | 104 | 133 |
| Code node over 200 items | 99.1 | 79.0 | 101 |
| Split, compute, filter and total 1,000 items | 38.2 | 13.3 | 24.4 |
| Loop over 100 items in batches of 10 | 104 | 66.0 | 74.3 |
| 500 KB in and out | 34.6 | 30.7 | 27.9 |
| Code node, heavy arithmetic | 19.3 | 111 | 120 |

## SQLite

Runs per second with SQLite instead of PostgreSQL, medians of two rounds.

| Workflow | Callers | KilasFlow | n8n |
| --- | ---: | ---: | ---: |
| Webhook, one Set node, answer | 1 | 212 | 90.6 |
| Webhook, one Set node, answer | 32 | 297 | 103 |
| Split, compute, filter and total 1,000 items | 1 | 24.8 | 14.2 |
| Split, compute, filter and total 1,000 items | 32 | 28.7 | 14.1 |
| Loop over 100 items in batches of 10 | 1 | 100 | 57.3 |
| Loop over 100 items in batches of 10 | 32 | 104 | 60.6 |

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
- Every answer is compared with the expected one. Each product's database must hold as many
  succeeded runs as requests were answered.
- Each round starts both products on an empty database and swaps which goes first. Every
  workflow is warmed up before it is timed.
- Both save the full data of every run.
- Both may hold 40 PostgreSQL connections. KilasFlow ran 32 executions at once (its default is
  10), and n8n sets no limit. KilasFlow's webhook allowance was raised out of the way, because
  n8n has none.

## What to keep in mind

- This is one machine on one day. Expect other figures on other hardware, and compare the
  ratios.
- Callers wait for their answer before they ask again, so the latency at 32 callers is that of
  a full queue.
- The two save a run at different moments. n8n saves it once, when it ends. The KilasFlow measured
  here stored each step as it finished. Since 0.2.0, a webhook that waits for its workflow
  runs at once: if the workflow only computes or reads, KilasFlow saves the run after its answer, usually within 0.2
  seconds. If it calls another service, KilasFlow saves the run before that call.
  See [When a run is saved](/concepts/execution-model/#when-a-run-is-saved).
- KilasFlow's built-in engine interprets JavaScript, while n8n's V8 compiles it. A Code node
  that mostly computes is several times faster on n8n, unless KilasFlow uses Node.js too.
  Since this measurement, the built-in engine has become several times faster at loops, arrays and
  JSON.
- KilasFlow was improved just before this measurement, partly on what earlier rounds of this
  comparison showed. n8n got no such work, only the larger connection pool.
- Not measured: the number of integrations, the editor, AI agents, and days of continuous use.

[Engine benchmark](/operate/benchmark/) is an older measurement of one request at a time,
against n8n 2.33.7 on a laptop.
