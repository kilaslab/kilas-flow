---
id: BUG-ouorwx
title: A webhook held for its run's answer got an empty 200 when the server shut down
status: done
priority: high
labels:
    - webhook
    - shutdown
    - correctness
created: "2026-12-15T12:09:14Z"
updated: "2026-12-15T13:33:00Z"
---

# Description

A webhook whose response mode holds the caller until the workflow answers (`lastNode`, `responseNode`, and the API endpoints and form submissions that go through the same wait) was answered with an empty `200` when the server shut down.

Cause: `api.Server.Run` derived every request context from one context it cancelled at the signal, before `http.Server.Shutdown`, so event streams would not hold the shutdown open. `webhook.awaitResponse` treated any done request context as the client being gone and returned without writing, and net/http then sent `200` with no body. The sender recorded the delivery as answered with nothing. A parallel change (#205) lets in-flight runs keep going through most of the shutdown window, so the run such a request waits on often finishes in time and the caller could have had the real answer.

Fix:

- `internal/shutdown` (new): `Release` wraps the server's handler. It cancels each request context at the signal with a cause matching `ErrStopping`, and keeps the client's own net/http context on the request. `Hold` turns a request released that way back into one that waits. The held context keeps the request's values and ends when the client's connection goes (the client's cause), when the shutdown window less `Margin` runs out (`ErrWindowClosed`), or on release. `Margin(window)` is a quarter of the window, at most one second: `http.Server.Shutdown` polls connections at intervals up to 500 ms, so a request answered at the very deadline would be reported as a shutdown that did not finish.
- `api.Server`: the base context is no longer cancelled (a request context must keep tracking its connection after the signal). `NewServer` wraps the router in `shutdown.Release`, and `Run` is now listen + `Serve(ctx, listener)`. `Serve` stops with `shutdown.Cause(now, server.shutdown_timeout)` before calling `Shutdown`. Every handler still sees its context end at the signal, so event streams are released as before.
- `webhook.awaitResponse`: a done context is held when `shutdown.Hold` accepts it, and the store reads use the held context. When the window closes first the caller gets `503` with a problem body. The response timeout still answers `504`. A client that left, before or during the hold, is never written to. A Respond node's answer that arrives in the same instant the context ends is kept until it is known whether anyone is there. A status read that was cut short by the wait ending is not answered as a store failure or a timeout.
- The `503` has no `Retry-After`: the delivery was accepted and its run may still finish, so an invitation to retry would run the workflow twice for any sender that sets no delivery ID. The problem detail says to check the outcome before sending again.

Follow-up (found in review): the path before a delivery is accepted.

- A delivery that reached the handler after the signal (keep-alive connection), or was still being read and checked when it fired, ran its binding lookup, `ClaimDelivery` and `QueueWebhook` on the ended context. It answered `404` "No active workflow is bound" (which can make a sender disable the webhook) or `500` "could not be queued", with an error logged. A signal between `ClaimDelivery` and `QueueWebhook` left a claim with no execution, so retries were swallowed as duplicates for the five-minute delivery window and the delivery was lost.
- `shutdown.Unstopped(ctx)`: the request's values on a context the signal does not end, only the client leaving. `ServeHTTP`'s routing, the endpoint router's matching, and `serveBinding`'s checks (rate limit, allow-list, credential, endpoint key, body, shaping) run on it, so a stop never turns into a refusal those reads would answer.
- The accept decision is taken once, from the request's own context: at `ServeHTTP` and the endpoint router on arrival, at `serveBinding` on entry, and just before the claim. Stopping → `503` problem+json with `Retry-After: 5` (`shutdown.RetryAfter`, `shutdown.NotAcceptedDetail`), counted `refused`, not logged. Client gone → nothing written.
- Claim, queue and `RecordDeliveryExecution` run together on `context.WithoutCancel` bounded by `acceptTimeout` (5 s). Chosen over releasing the claim when the queue fails: a release is a new repository write on every store, and it would itself have to run detached from the ended context; running the pair detached needs neither, and covers a client hang-up between them as well as the stop.
- `shutdown.Release` ends a request that arrives after the signal before the handler sees it; `AfterFunc` would cancel it on another goroutine, so an entry check could miss it.
- `awaitResponse` read the request context twice per turn — once to decide on the hold, once to decide on returning — so a signal landing between the two returned with no hold and no write, the empty `200` again. Found as a 1-in-300 failure of `TestAHeldWebhookAnswersWithTheRunsResultWhenTheServerStopsWhileItWaits` under `-race` (reproduced on the branch before this follow-up, instrumented: `held=false`, cause `ErrStopping`). The hold is now decided inside one check of a context that, once done, stays done.

Other request-holding paths checked: `internal/endpoints` and hosted forms reach the same `awaitResponse` through `ServeEndpoint`/`serveBinding`, so they are covered. The manual run API queues and returns. `/resume` re-queues and returns. The CLI polls on the client side. The execution event stream is the one long-held request that must be released, and still is.

# Acceptance Criteria
- [x] A server stop keeps a held sync webhook waiting, and it gets its run's real answer when the run finishes inside the window: `TestAHeldWebhookAnswersWithTheRunsResultWhenTheServerStopsWhileItWaits` (lastNode through the record, responseNode through the live event), and through a real `api.Server.Serve` with a listener in `TestShutdownReleasesStreamsAndAnswersAHeldWebhookFromItsRun`. Both fail on the old `awaitResponse` with the empty 200.
- [x] A client that leaves gets nothing written, before a shutdown and during the hold: `TestAHeldWebhookWritesNothingWhenItsClientLeaves` asserts at the server-side writer, then drains the run and asserts nothing is written later.
- [x] A server stop whose run never answers gets `503` problem+json with no `Retry-After`, inside the window and not at the response timeout. The execution stays queued: `TestAHeldWebhookAnswers503NotAnEmpty200WhenTheWindowClosesFirst`, and through `Serve` (with a clean shutdown) in `TestShutdownAnswersAHeldWebhook503WhenItsRunOutlastsTheWindow`.
- [x] The response timeout still answers `504` while held: `TestAHeldWebhookStillAnswers504AtItsResponseTimeout`.
- [x] An event stream is still released at the signal while a held webhook keeps the shutdown open (`TestShutdownReleasesStreamsAndAnswersAHeldWebhookFromItsRun`).
- [x] `internal/shutdown` unit tests: the margin table, the release cause, a request served after the signal, Hold declining a client-gone, plain-cancel or client-less context, the exact held deadline and `ErrWindowClosed`, a client leaving during the hold, a client already gone (never reported as owed an answer), and release.
- [x] Docs (webhooks concept, API endpoints, trigger-workflows guide, SaaS playbook, deployment, generated configuration reference, two skills) and CHANGELOG say what the caller gets at shutdown.
- [x] A delivery arriving after the signal gets `503` problem+json with `Retry-After`, keeps no claim and no execution, logs nothing, and its retry after the restart is accepted as a first delivery: `TestADeliveryArrivingAfterTheSignalIsRefusedForRetryAndKeepsNothing` (immediate and lastNode; both answered `404` before), and `TestAnUnboundRouteAfterTheSignalGetsTheSame503`.
- [x] A signal that lands while the delivery is still being checked (before and after the basic-auth credential read) gets the same `503` with `Retry-After`, nothing kept, and the retry is accepted: `TestADeliveryTheSignalReachesBeforeItIsAcceptedIsRefusedForRetryAndKeepsNothing` (answered `500` before).
- [x] A signal between the claim and the queue leaves no claim without an execution: the claim points at the one execution, the caller is answered as an accepted delivery (immediate, and lastNode held through the stop), and the retry with the same delivery id is answered as a duplicate of that execution with no second run: `TestAStopBetweenTheClaimAndTheQueueLeavesNoClaimWithoutAnExecution` (answered `500` with an orphaned claim before).
- [x] A client that leaves before its delivery is accepted is written nothing, logs nothing, and leaves no claim or execution: `TestAClientThatLeavesBeforeItsDeliveryIsAcceptedIsWrittenNothingAndKeepsNothing`.
- [x] The endpoint router answers a request after the signal `503` with `Retry-After` without looking anything up, finishes matching when the signal lands mid-lookup and hands the pipeline the request with the stop still on it, and writes nothing to a client that left: `internal/endpoints/shutdown_test.go`.
- [x] A signal that lands between the wait's two reads of the request context no longer returns without a hold and without a write: `TestAHeldWebhookAnswersWithTheRunsResultWhenTheServerStopsWhileItWaits` failed 3 times in 350 runs under `-race` before (2 of them instrumented with that cause) and passes 300 of 300 after. There is no seam between the two reads to make this deterministic; the fix removes the second read.
- [x] `shutdown.Unstopped` unit tests (outlives the signal and keeps values, ends with the client's cause, already-gone client, release, context without Release returned as is), and a request arriving after the signal is already ended when the handler first looks.
