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
pulled: n8n runs with its telemetry, version check, templates and community
packages off, and its owner account is a throwaway on a local instance.

```sh
docker pull n8nio/n8n:stable && docker pull postgres:17-alpine && docker pull redis:8-alpine
make compare COMPARE_ARGS='-out load.jsonl'        # builds both programs, runs the load suite

C='taskset -c 3 bin/kilasflow-compare'
$C -suite startup -rounds 5 -out startup.jsonl
$C -only webhook -callers 8,32,128,256,512 -out ramp.jsonl
$C -engines kilasflow,n8n-queue -out queue.jsonl
$C -database sqlite -out sqlite.jsonl
$C -large -callers 1,4 -out large.jsonl

# KilasFlow with its Code nodes on Node.js (code.javascript_engine: node)
docker build -t kilasflow:local-node -f e2e/compare/node.Dockerfile e2e/compare
$C -engines kilasflow-node,n8n -only code,transform,cpu -out node.jsonl

# Runs that wait, at the defaults of both products, in a container like a small pod
$C -suite slow -memory 512 -out slow.jsonl
$C -suite agents -out agents.jsonl
$C -suite many -out many.jsonl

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
  The runs of a called workflow are not counted, only its answer.
- **Fresh state.** Every round starts each engine on an empty database, and the
  order swaps between rounds. Each workload is warmed up first.
- **Fresh statistics.** After each warm-up both databases are analyzed, as
  autovacuum would have done within a minute.
- **The tail is charged.** Processor time is read after the engine has stored
  every run, so work it puts off until after the answer still counts.
- **No partial figures.** A measurement without a correct answer, with a run
  missing from the database after a minute or one it cannot account for, or cut
  short is marked failed and
  left out of the tables.
- **Everything saved.** Both keep the full data of every run.

## Differences it cannot remove

- The two save a run at different moments. n8n writes a row when it starts and
  its data when it ends, or after each step with `-progress`. KilasFlow runs
  these webhooks at once, in the process that took the request. A run that only
  computes is answered first and written just after, usually within 0.2 seconds,
  so a server that is killed in that moment loses its record. A run that calls
  another service is written before the call, and once more when it ends.
  Processor time is read after everything is written, so none of this work is
  left out. Until December 23, 2026 KilasFlow wrote each step as it finished.
- `-kilasflow-workers` is raised from its default of 10 to 32, because n8n runs
  any number of executions at once. With 10, a workload that waits on another
  service is limited to ten runs at a time.
- `-pool` gives each engine the same 40 PostgreSQL connections. n8n's default
  is 2, and KilasFlow's follows its workers.
- `n8n-queue` is one main process and two workers of 16 runs each. The three
  share the two cores, and each has a third of the memory and connections.
- KilasFlow's webhook allowance per tenant is raised out of the way; n8n has
  none.
- Checking for stored runs asks PostgreSQL four times a second, and that small
  cost is counted in both engines' database time.
- Memory is what the processes allocated themselves, without the file cache.
  A round's workloads run in one process, so a peak includes what the ones
  before it left behind.
- On SQLite only the answers are checked, not the stored runs.
- n8n does more than KilasFlow in ways no number here shows, starting with the
  number of integrations.
- The callers are a closed loop: each waits for its answer before it asks
  again, so latency under load is that of a full queue and not of a fixed
  arrival rate. `e2e/loadtest` drives KilasFlow with fixed arrivals.

- `kilasflow-node` is a configuration to choose, not the default, and its
  figures are not to be shown as if it were: it needs Node.js beside the server
  and a container without Docker's default seccomp profile, which refuses the
  namespaces its workers are confined in.

## The large workloads

`-large` measures what the usual eight leave out, because runs with a lot of
data are where people report trouble: 10,000 items through five nodes, thirty
expressions for each of 1,000 items, a loop of 1,000 passes, a sub-workflow for
each of 100 items, 5,000 rows to CSV and back, and ten Code nodes in a row. Try
them with less memory too (`-memory 1024`): an engine that runs out of it is
reported as failed, not left out, and started afresh for the next workload.

## Many workflows

`-suite many` makes `-workflows` (100) small workflows active and calls them in
turns. In the other measurements one workflow gets every request, so what an
engine keeps from one run to the next is always at hand.

## Runs that wait

`-suite slow` and `-suite agents` ask what many waiting runs do to the rest.
They leave the number of runs at once, and of PostgreSQL connections, at each
product's default, unless `-kilasflow-workers` or `-pool` is given.

- **slow** starts `-slow-runs` (60) runs at once whose HTTP Request node calls a
  service that takes `-slow-delay` (15 s) and up to a third more, beside
  `-small-rate` (20) small webhooks a second. The small ones start three seconds
  earlier, last until the last slow run has finished, and are sent whether or
  not the ones before were answered. Every slow run reports its result to the
  stub at its end, so `finished` also counts those whose caller had been
  answered with an error by then.
- **agents** starts `-chats` (25) runs at once of an AI Agent with a calculator.
  A local stub that speaks the OpenAI chat-completions API takes `-model-delay`
  (1 s) for each of the two calls. The answer is right only if the tool's result
  got back to the model.

Each request has an answer of its own, so an answer given to the wrong caller
counts as a failure. Latencies are those of the right answers; read them beside
the number that failed. A request that fails does not make the measurement
fail: an engine that stops does.

`-memory`, `-cpus` (docker's `--cpus`) and `-n8n-heap` (Node.js's
`--max-old-space-size`) make the container small. All three work with every
suite.

## Results

One JSON object per line: an `environment` line per invocation, then one line
per measurement. Keep them out of the repository; they describe one machine on
one day.
