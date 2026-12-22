# Capacity comparison: KilasFlow and n8n

A Go program that runs both products on one machine, one at a time, under the
same processor and memory limits, and gives them the same workflows and the
same requests. It measures runs per second, latency, processor time per run,
memory, start-up and idle cost.

On demand only and never in CI: a shared runner's timings are not a gate.
`e2e/benchmark` is the older sibling: it times one request at a time and never
measured load, memory limits or start-up.

## Run it

It needs Docker and four cores. Nothing leaves the machine once the images are
pulled: n8n runs with its telemetry, version check and templates off, and its
owner account is a throwaway on a local instance.

```sh
docker pull n8nio/n8n:stable && docker pull postgres:17-alpine && docker pull redis:8-alpine
make compare COMPARE_ARGS='-out load.jsonl'        # builds both programs, runs the load suite

C='taskset -c 3 bin/kilasflow-compare'
$C -suite startup -rounds 5 -out startup.jsonl
$C -only webhook -callers 8,32,128,256,512 -out ramp.jsonl
$C -engines kilasflow,n8n-queue -out queue.jsonl
$C -database sqlite -out sqlite.jsonl

python3 e2e/compare/summarise.py load.jsonl        # Markdown tables
```

`-h` lists every flag. Containers and databases it makes are named
`kf-compare-*` and `compare_*`, and it removes them when it ends.

## Layout

| Core | Runs |
| --- | --- |
| 0, 1 | the engine, all of its processes, with 4 GiB of memory |
| 2 | PostgreSQL, and Redis in queue mode |
| 3 | the load generator and the HTTP stub (`taskset -c 3`) |

## What keeps it fair

- **One document.** Each workflow is written once, in the export format n8n
  loads. KilasFlow imports that same object, so the graphs cannot differ.
- **Every answer is checked** against the expected body, and after each
  measurement the engine's own database must hold as many succeeded runs as
  requests were answered (`saved` and `sent` in the result; PostgreSQL only).
- **Fresh state.** Every round starts each engine on an empty database, and the
  order swaps between rounds. Each workload is warmed up first.
- **Fresh statistics.** After each warm-up both databases are analyzed, as
  autovacuum would have done within a minute.
- **The tail is charged.** Processor time is read after the engine has stored
  every run, so work it puts off until after the answer still counts.
- **Everything saved.** Both keep the full data of every run.

## Differences it cannot remove

- On PostgreSQL, KilasFlow always writes each step as it finishes. n8n writes
  the run once, at the end, unless `-progress` is given. That is less work and
  a weaker record: a crash in the middle of a run leaves no trace of its steps.
- `-kilasflow-workers` is raised from its default of 10 to 32, because n8n runs
  any number of executions at once. With 10, a workload that waits on another
  service is limited to ten runs at a time.
- `-n8n-pool` is raised from its default of 2 to 10 connections.
- KilasFlow's webhook allowance per tenant is raised out of the way; n8n has
  none.
- n8n does more than KilasFlow in ways no number here shows, starting with the
  number of integrations.
- The callers are a closed loop: each waits for its answer before it asks
  again, so latency under load is that of a full queue and not of a fixed
  arrival rate. `e2e/loadtest` drives KilasFlow with fixed arrivals.

## Results

One JSON object per line: an `environment` line per invocation, then one line
per measurement. Keep them out of the repository; they describe one machine on
one day.
