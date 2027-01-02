---
id: FEAT-9555xz
title: Run executions across worker processes
status: done
priority: low
labels:
    - platform
    - longtail
deps:
    - FEAT-gjzgkd
parent: EPIC-m42s3g
phase: p8
created: "2026-09-05T05:17:54Z"
updated: "2026-09-06T07:14:02Z"
---

## Scope

KilasFlow scales to one process. `cmd/kilasflow/main.go` calls `runtime.Start(ctx, cfg.Execution.MaxConcurrent)`, and `Service.Start` in `internal/engine/service.go` describes exactly what it does: "a bounded process-local worker pool". API, workers, scheduler and webhook handler all live in one binary, so a workload that needs more execution capacity has to be given a bigger machine. PRD §4 put "distributed workflow execution" and "Kubernetes-native worker scaling" outside V1, and §64 left open "whether distributed workers use NATS, Redis Streams, or PostgreSQL".

That question is already answered, and the answer is that no broker is needed. `GORMExecutionStore.ClaimNext` is a correct lease-based durable queue: it selects a queued record or one whose lease has expired, claims it with a conditional `UPDATE` inside a transaction, and stamps a `lease_owner` of `workerID + "/" + leaseID` with a freshly generated lease id. Every subsequent write is fenced on that owner — `UpdateRuntime` and `CreateNodeRun` both carry `AND lease_owner = ?` — so a worker whose lease was reclaimed cannot write over its successor. The durable queue is the source of truth, and p6-4 sharpens it with `FOR UPDATE SKIP LOCKED` and `LISTEN/NOTIFY`. This ticket does not replace any of that; it makes a second process able to participate.

Three things are process-local and each one breaks in a way that looks like the feature works. `Service.Wake()` sends on an in-process `chan struct{}`, so a webhook received by the API process cannot wake a worker in another process — that worker finds the job on its next 100 ms poll in `Service.worker`. `internal/events.Broker` is in-process, so an execution running on worker B publishes its live events only into B's broker and a browser connected to API process A sees an empty stream. And `Service.Cancel` looks up `service.active[executionID]` in the local map: for a run on another process it finds nothing, and nothing else stops the work — `runOnce` inspects `StatusCancelling` only at claim time, and `UpdateRuntime`'s `CASE WHEN status = 'cancelling'` expression relabels the record as cancelled only once the run has finished on its own. Cancelling a remote execution today does not cancel anything; it renames the outcome.

One thing already works and must not be broken while fixing the rest: `Handler.await` in `internal/webhook/webhook.go` polls the durable execution record rather than waiting on an in-process signal, so a synchronous webhook response survives the run happening in a different process.

## Acceptance criteria

- [ ] One binary, selectable role: a process runs the API only, workers only, or both, and the default behaviour of an existing deployment is unchanged.
- [ ] Two worker processes against one PostgreSQL database claim disjoint executions under sustained load. No execution runs twice and none is left stranded.
- [ ] The scheduler is active in exactly one process at a time; starting a second process does not double-fire a cron schedule.
- [ ] A newly queued execution is picked up by a worker in another process without waiting out the poll interval.
- [ ] An execution running in a worker process streams its live node events to a browser connected to a different API process.
- [ ] Cancelling an execution that is running in another process stops the work in flight, rather than relabelling the record after it finishes.
- [ ] A worker process killed mid-run has its execution reclaimed and completed by another worker, with no duplicate node runs and no write accepted from the dead worker's lease.
- [ ] A multi-process configuration on a driver that cannot support it is refused at startup with an explanation, not left to fail under load.

## Implementation Plan

Add the role first, because it is the cheapest thing to get wrong later. Put it inside the existing `Execution` config section rather than inventing a new top-level one, and default it to today's behaviour so an upgrade is a no-op. `cmd/kilasflow/main.go` then decides whether to call `runtime.Start`, whether to start `cronService`, and whether to mount the HTTP listener at all.

Fix worker identity next. `WorkerID` is `fmt.Sprintf("kilasflow-%d", os.Getpid())`, so two containers on different hosts can present the same worker id. This is not a correctness bug — `ClaimNext` appends a freshly generated lease id to build `leaseOwner`, so a colliding worker id can never cross-fence another's writes — but every log line and every future "which worker ran this" answer is wrong. Make it host-qualified and unique.

Then the three process-local pieces, in order of how badly they hurt.

Cancellation is the correctness one, and it is broken even before multi-process work: nothing checks the record's status between nodes. Add that check to the runner's node loop — it is the floor, because it depends on nothing but the database. Then layer the low-latency path on top of it, using p6-4's `LISTEN/NOTIFY` to interrupt the process actually holding the lease. Notification delivery is best-effort, so the polled check has to stay even once the notification works.

Wake is the same channel with a different payload: a queue write publishes a notification, and every worker process treats it exactly as it treats the local `wake` today. Keep the 100 ms fallback in `Service.worker` — without it a dropped notification stalls a queue indefinitely.

Events are the one with a real design choice. Options: fan out over the notification channel, persist events and have the SSE handler tail the database, or accept that live streaming works only when the API process also runs workers. Take the fan-out, and carry identifiers only. NOTIFY payloads cap at roughly 8000 bytes, and `events.Event` carries the node's whole output in `Data`, which will exceed that on any real workflow — publish `{tenant, execution, node, sequence, type, status}` and let the receiving API process read the durable node run it names.

Two traps beyond those. SQLite cannot host this: one writer, no `LISTEN/NOTIFY`, and a shared file across containers is a corruption story rather than a scaling one. A `worker` or split-role configuration on the SQLite driver must be refused at startup. And `database.max_open_conns` defaults to **1** — `internal/config/config.go` sets it for every driver — while `execution.max_concurrent` defaults to 10, so a worker process would serialise ten concurrent executions through a single connection. p6-3 owns that default; if it has not landed, this ticket cannot claim a throughput result without fixing it.

## References

- Roadmap plan, p8 section, entry V2-p8-7: `.pine/roadmap.md`.
- `.pine/roadmap.md` — p6 entries V2-p6-3 and V2-p6-4 (connection pool default, `FOR UPDATE SKIP LOCKED`, `LISTEN/NOTIFY`, the ~8000-byte NOTIFY payload cap, prefix-keyed advisory locks).
- PRD: `gflow-prd-v1.md` §4 ("distributed workflow execution", "Kubernetes-native worker scaling" out of scope for V1), §35 Workflow Execution Model, §64 ("whether distributed workers use NATS, Redis Streams, or PostgreSQL").
- Code: `internal/engine/service.go` (`Start`, `worker`, `Wake`, `runOnce`, `Cancel`, `active`), `cmd/kilasflow/main.go` (`WorkerID`, `runtime.Start`, `cronService.Start`), `internal/repository/executions.go` (`ClaimNext`, the `lease_owner` fencing in `UpdateRuntime` and `CreateNodeRun`), `internal/events/events.go` (in-process `Broker`), `internal/scheduler/scheduler.go` (the "runs due schedules in a single process" note and the transactional `ClaimDue`), `internal/webhook/webhook.go` (`await`), `internal/config/config.go` (`Database.MaxOpenConns` default 1, `Execution.MaxConcurrent` default 10).

## Work evidence — MultiProc (Batch-7 wave 1, 2026-09-06)

Ownership kept to the service loop, cmd worker flags, and the operate note;
no repository claim-path edits (ClaimTier's paths read-only).

Done:
- Worker identity is host-qualified and unique
  (`kilasflow-<host>-<pid>-<random>`, `unknown` when the hostname is
  unavailable, `/`/space sanitised, host capped at 48 chars so the fencing
  token stays inside `lease_owner`'s 128). `--worker-id` overrides it for
  operators who want stable names. Proof:
  `TestDefaultWorkerIDIsHostQualifiedAndUnique`,
  `TestResolveWorkerIDHonoursAnExplicitOverride`
  (`go test ./cmd/kilasflow/`, green).
- Graceful shutdown settles instead of stranding: post-run persistence in
  `runOnce` (suspend, node-run writes, both terminal writes) and the
  sub-workflow `persistChild` now use `context.WithoutCancel`, so SIGTERM
  mid-run still writes the terminal cancelled state and releases the lease.
  Before this, the terminal write rode the cancelled context and failed,
  leaving the execution running with its lease held until expiry (proven by
  the new test failing pre-fix, passing post-fix). `Start`'s doc comment
  now describes the shared durable queue rather than a process-local pool.
- Docs: `operate/deployment.md` gains "Multiple workers against one
  PostgreSQL database" (topology, distinct IDs, push-wake + 100 ms
  fallback, shutdown-settles/kill-reclaimed, clock-skew warning with the
  `default_timeout`-as-lease hazard, SQLite single-process refusal stated
  as docs) and the stale "tier work remains" paragraph now records
  wakeups + SKIP LOCKED as built in.

Proof (`go test ./internal/engine/ ./cmd/kilasflow/`, green; PG halves
green against kf-pg-vector:55434 with `KILASFLOW_TEST_POSTGRES_DSN` set,
skip cleanly without it; combined PG runs need `-p 1`):
- `TestTwoServicesClaimDisjointExecutionsOnPostgres`: 8 queued, two
  services x 2 workers, distinct IDs, all 8 succeed, echo calls == 8.
- `TestCrossProcessWakeReachesTheOtherWorkerOnPostgres`: both services on
  a 10 s tick, only B listens; queued via the store (the "other process"),
  success in ~0.1 s, far inside the tick; echo calls == 1.
- `TestGracefulShutdownHandsNothingHalfDone` (sqlite, always runs):
  context-aware executor held running, service context cancelled mid-run,
  execution settles cancelled with the lease released, and a second
  service's `RunOnce` finds nothing left to claim.

Not in this slice (left for the ticket's remaining boxes): selectable
API/worker role, single-scheduler election, cross-process event fan-out,
cross-process cancel interruption, kill-9 reclaim e2e, SQLite split-role
refusal at startup.

## Work evidence — MultiProc2 (Batch-8, 2026-09-06)

Ownership kept to the service loop + relay (`internal/engine`), worker flags
and role gating (`cmd/kilasflow`), and the operate note; no repository
claim-path edits (ClaimNext/UpdateRuntime/CreateNodeRun/ClaimDue untouched).
No new dependencies (pgx was already used by `repository/wake.go`).

Done, per acceptance box:
- Selectable role: `--role api|worker|both`, default `both` (today's
  behaviour: API + workers + scheduler in one process). `api` runs API +
  scheduler without workers; `worker`/`workers` runs workers with no API
  and no scheduler, waiting on SIGINT/SIGTERM instead of exiting. Proof:
  `TestParseProcessRoleDefaultsAndAcceptsThePlural`,
  `TestProcessRoleMatrixMatchesTheSingleBinaryContract`,
  (`go test ./cmd/kilasflow/`, green, incl. `-race`).
- Disjoint claims under load: prior slice's
  `TestTwoServicesClaimDisjointExecutionsOnPostgres`, re-run green with
  this slice (8 queued, 2 services x 2 workers, echo calls == 8).
- Single scheduler: no advisory-lock election added — `ClaimDue` already
  advances `next_run_at` inside the same transaction that reads it, so a
  due time fires exactly once with any number of schedulers (FEAT-gjzgkd
  reached the same conclusion). Role gating keeps a split deployment to
  one scheduler (workers never run it). Proof:
  `TestTwoSchedulersDoNotDoubleFireOnPostgres` (two services, concurrent
  `Tick`, exactly 1 queued run).
- Cross-process wake: prior slice's
  `TestCrossProcessWakeReachesTheOtherWorkerOnPostgres`, re-run green.
- Event fan-out: `Service.publish` relays identifiers-only notices
  (tenant/execution/node/sequence/type/status, never `Data`, tens of bytes
  vs the ~8000-byte NOTIFY cap; channels carry the table prefix) via an
  injected `RelaySend` (pooled `pg_notify` in `main.go`); API processes
  run `WatchRemoteEvents` and republish into their own broker, skipping
  their own origin. Proof:
  `TestWorkerEventsReachAnAPIProcessBrokerOnPostgres` (worker runs, API
  broker subscribed by execution ID sees node.completed then
  execution.completed).
- Cross-process cancel: floor is a status poll in `runOnce` plus a new
  `ctx.Err()` check at the top of the runner's node loop (current node may
  finish when its executor ignores context; the next node never starts);
  low-latency path is `notifyCancel` + `WatchCancellations` interrupting
  the lease holder. Proof:
  `TestRemoteCancelStopsTheHolderBetweenNodesOnSQLite` (sqlite, cancel
  straight at the store so only the poll can stop it: terminal cancelled,
  gate saw the interrupt, post-gate node never ran) and
  `TestCancelNoticeInterruptsTheHolderWithoutThePollIntervalOnPostgres`
  (holder on a 10 s tick, terminal cancelled in ~1 s, well inside the
  tick, lease released).
- Kill-9 reclaim e2e:
  `TestAbandonedLeaseIsReclaimedWithoutDuplicateNodeRunsOnPostgres`
  (dead claim with a 2 s lease + one partial trace row, abandoned 3 s, a
  second service's `RunOnce` reclaims and succeeds; echo calls == 1, one
  echo row with unique sequences, `UpdateRuntime`/`CreateNodeRun` under
  the dead lease both rejected).
- Split-role refusal: any non-`both` role on the sqlite driver is refused
  at startup naming both drivers and the reason (one writer, no
  LISTEN/NOTIFY). Proof: `TestSplitRoleOnSQLiteIsRefusedAtStartup`.
- Docs: `operate/deployment.md` "Multiple workers" gains Roles, fan-out,
  cancel-interrupts-the-holder, and kill-9-reclaimed entries.

Proof (`go test ./internal/engine/ ./cmd/kilasflow/ -count=1`, green both
without a DSN — PG halves skip cleanly — and green with
`KILASFLOW_TEST_POSTGRES_DSN` against kf-pg-vector:55434 using `-p 1`;
`-race` green on all eight multiprocess tests plus the role tests):
- engine 8.7 s / cmd 0.6 s with PG; engine 1.0 s / cmd 0.7 s without.
- One transient mid-flight failure noted: `go test -p 1` once failed to
  build `cmd/kilasflow` because a concurrent web build was rewriting
  `internal/web/dist` hashed names; retry after it settled was green.
  `M internal/web/dist/index.html` in the tree is that peer build's
  artifact, not this slice's.

Reasoned deferral: the ticket's plan puts the role inside the `Execution`
config section (file + `KILASFLOW_EXECUTION_*` env). This slice implements
it as the `--role` flag only, to hold the Batch-8 ownership boundary
(service/cmd/docs, no config edits). File/env support is a mechanical
follow-up (one `Role` key on `Execution` + `parseProcessRole` at load);
nothing in the role gating depends on where the value comes from.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-06.

- Base: `8d531d39` (last commit at or before ticket created 2026-09-05)
- Commits (3):
  - `90b22950` — merge: worker identity plus webhook lifecycle integrity (FEAT-9555xz, FEAT-ykyfbd)
  - `f2699725` — chore(pine): point every roadmap citation at the in-repo roadmap
  - `71f15dab` — chore(pine): open the V2 n8n-first epic
