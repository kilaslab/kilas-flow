# Execution-queue load test

A Go program that measures kilasflow's execution queue on PostgreSQL:
completed executions per second, how long a run waits for a worker, whether
fair claiming protects quiet tenants from a noisy one, what the per-tenant
webhook allowance does, and where the queue stops keeping up. The published
numbers and what they mean are on the docs page
[Queue limits](../../docs/src/content/docs/operate/limits.md).

On demand only. It is not wired into CI: single-machine timings are a poor
merge gate and a good investigation tool.

## Run it

It needs a **throwaway** PostgreSQL server and a role with `CREATEDB`. Every
scenario creates a fresh UTF8 database named `kf_loadtest_<scenario>`, boots
its own kilasflow process on it, and drops the database afterwards. Nothing
outside that prefix is touched. The admin URL must point at this machine
(loopback or a Unix socket); `-allow-remote-db` lifts that for a throwaway
server elsewhere.

```sh
export KILASFLOW_LOADTEST_ADMIN_DSN='postgres://postgres@127.0.0.1:55432/postgres?sslmode=disable'
make load-test                           # the full suite, about half an hour
make load-test LOAD_TEST_SUITE=smoke     # harness check, about two minutes
make load-test LOAD_TEST_ARGS='-only fair -pg-stat-statements'
make load-test-unit                      # the schedule and percentile tests
```

`go run ./e2e/loadtest -h` lists the flags; `-suite full -list` lists the
scenarios. Suites: `smoke`, `throughput`, `fairness`, `ratelimit`,
`breaking-point`, `queue-bound`, `full`. `-pg-stat-statements` records the ten statements
that took the most database time (the extension must be in
`shared_preload_libraries`; its counters are reset cluster-wide).

A disposable server for it, as the repository's other PostgreSQL tests make
one (`initdb` refuses root, hence `runuser`):

```sh
PG=/usr/lib/postgresql/16/bin
runuser -u postgres -- $PG/initdb -D /tmp/ltpg -A trust -U postgres -E UTF8 --locale=C.UTF-8
runuser -u postgres -- $PG/pg_ctl -D /tmp/ltpg -o "-p 55432 -c max_connections=200" -l /tmp/ltpg.log start
```

## What it does

1. Builds a configuration for the scenario (worker count, pool, webhook
   allowance) and starts the binary with freshly generated signing,
   encryption and operator keys. The keys go to the child's environment
   only; they are never written to disk or printed, and the parent's own
   `KILASFLOW_*` variables are dropped so the recorded configuration is the
   one that ran.
2. Provisions the tenants over the operator API: one API key and one active
   webhook workflow each. `light` is Webhook → Set → IF → Set / No-op, all
   in process; `http50` is Webhook → HTTP Request → Set, where the request
   goes to a stub on loopback that answers after 50 ms. That stub is the one
   endpoint the server may reach: `outbound.allowed_private_endpoints` names
   exactly its host and port, and `allow_private_networks` stays off.
3. Draws a seeded Poisson arrival schedule per tenant and delivers it **open
   loop**: each webhook is sent at its scheduled instant whatever the server
   is doing, so a slow server meets more load rather than less. A send that
   starts late is recorded as generator lag.
4. Samples once a second: queued and running counts, PostgreSQL connections,
   the CPU of the server, of PostgreSQL and of the generator, and the time the
   fair-claim tenant pick takes (the query `repository.fairClaimTenant`
   builds, issued once, read-only).
5. Stops sending, waits for the queue to drain up to a limit, then reads
   every execution back from the database and computes the result.

## How the numbers are defined

- **Enqueue → start**: `executions.started_at` (written when the run is
  queued) to the earliest `execution_node_runs.started_at` of that run. The
  first node starts a few milliseconds after the claim, so this slightly
  overstates the claim wait. The server's own
  `kilasflow_execution_claim_seconds` histogram is scraped as a cross-check.
- **Enqueue → finish**: `started_at` to `finished_at`.
- **Censored values**: a run that had not started or finished when the run
  was cut off counts as +∞. A percentile that lands on one is `null`, never
  the largest finite value, so an overloaded scenario cannot look faster by
  failing to finish its work.
- **Percentiles** are nearest-rank.
- **Steady window**: arrivals after the warm-up. Ramps report each 15 s stage
  separately; a stage **kept up** when completions are within 5% of
  acceptances and at most one second of arrivals is queued at its end.
  *Sustained* is the best stage that kept up, *peak* the best of any.

## Output

`results/<scenario>.json` holds the scenario, the environment (CPU, cores,
memory, kernel, Go, kilasflow version, PostgreSQL version and settings,
the harness's commit and, as `binaryCommit`, the commit the tested binary
was built from), the server configuration with the DSN removed, and every number
above, plus the per-second samples. `results/summary-<suite>.csv` is one row
per scenario. The committed files are from the runs the docs page quotes;
`results/before-187/` holds the same scenarios against the last commit
before the claim fix, and `results/first-run/` the first run of the two
scenarios that were measured twice. Each sample's `fairPickMs` is the
harness timing the fair-claim tenant pick, CPU queueing included. Only in
the after-#187 `breaking-point.json` and `fair-noisy.json` does it time the
recursive pick the server sends. In `before-187/` it times a query that
binary never sent, on a schema without the index it relies on, and the
other files were measured while the harness still timed the older grouped
query; ignore it there. `pg_stat_statements` (`topStatements`) is the
server-side figure. Before runs are censored at the cut-off, but
`executionStatus` in the committed files was read after it, so a few runs
there show as finished that `unfinishedAtCutoff` counts as not.

## Caveats

The generator, kilasflow and PostgreSQL share one machine, so they compete
for its cores; the result records each one's CPU and what the rest of the
machine used. Numbers from a laptop or a CI runner are not capacity
figures for a deployment and are not SLAs.
