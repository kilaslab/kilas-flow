---
id: BUG-k9syc8
title: 'Shutdown cancelled in-flight runs at the signal instead of draining them inside server.shutdown_timeout'
status: done
priority: high
labels:
    - engine
    - ops
created: "2026-12-15T11:23:44Z"
updated: "2026-12-15T11:23:44Z"
---

# Description

Found while fixing a flaky e2e test. On SIGINT/SIGTERM the signal context was the workers' context and every run's context derived from it, so a run in flight saw `context.Canceled` at the first instant of the shutdown window and was settled `cancelled`. `Drain` only waited for that cancellation to be written. In a multi-replica deployment every rolling restart cancelled whatever runs the replica held — a 200 ms HTTP call included — though `server.shutdown_timeout` (15 s) had room for it. A worker-only process (`--role worker`) did not drain at all, and the HTTP server and the workers drained one after the other, two windows back to back.

Fix: `engine.Service` derives two contexts from `Start`'s ctx — a claim context and a run context. `Drain` ends the claim context at once (no new claims, idle workers return, the wait sweep stops) and cancels the run context only when its window closes: ctx's deadline less min(2 s, a quarter of the time left), so the cancelled settlement and lease release land before the deadline. A passed deadline (`shutdown_timeout: 0`) cancels at once. `Start`'s ctx stays the hard stop. `cmd/kilasflow` starts the drain at the signal for every role that runs workers, beside the HTTP shutdown. A pool's claim runs under the claim context, so a drain that begins between a worker's check and its claim fails that claim instead of starting a run. The reads between a claim and the run are detached, so a cancellation landing there settles the claim as cancelled instead of leaving it `running` under its lease.

# Acceptance Criteria
- [x] A run that finishes inside the window ends `succeeded` with its lease released after the signal (TestDrainLetsARunInsideTheWindowSucceed).
- [x] A run that outlives the window is cancelled at the window's end, not at the signal, and is `cancelled` with its lease released before Drain returns (TestGracefulShutdownHandsNothingHalfDone).
- [x] No run is claimed after the signal; a queued run stays queued with no lease and another replica runs it (TestDrainClaimsNothingAfterTheSignal); an idle pool drains at once (TestDrainReturnsAtOnceWhenNoRunIsInFlight).
- [x] A deadline already passed (shutdown_timeout 0) cancels at once, synchronously with Drain (TestDrainWithNoWindowCancelsAtOnce, TestDrainGraceKeepsASettleMarginBeforeTheDeadline).
- [x] A node ignoring cancellation still lets Drain return at its deadline, and the run later settles `cancelled`, not `succeeded` (TestDrainReturnsAtItsDeadlineWhenANodeIgnoresCancellation).
- [x] A stop between claim and run settles the claim as cancelled (TestStopBetweenClaimAndRunSettlesTheClaim).
- [x] An error workflow started inline by a run that fails inside the window is cancelled when the window closes and settles `cancelled` with its lease released before Drain returns (TestDrainCancelsAnErrorWorkflowStartedInTheWindow).
- [x] The process drains workers from the signal with the whole window, for worker-only processes too (TestDrainWorkersOnSignalStartsAtTheSignalWithTheWholeWindow).
- [x] server.shutdown_timeout's description, the generated configuration reference, config.example.yaml and the deployment guide describe the drain; CHANGELOG [Unreleased] Fixed entry.

# Review notes

- The error workflow a failed run starts inline ran under the detached terminal-write context, so Drain could not cancel it; it now runs under the pool's run context (notes on the failed execution stay detached).
- The cross-process cancel listener (WatchCancellations) now lives on the workers' context rather than the signal's, so a cancel from another process reaches a draining run at once instead of on the status poll.
- `server.shutdown_timeout: 0` cancels without waiting for settlement; the description now says so.
- The PostgreSQL drain test's window is 4 s (1 s settle margin) rather than 1 s (250 ms).
