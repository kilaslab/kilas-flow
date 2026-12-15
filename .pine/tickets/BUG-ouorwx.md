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
updated: "2026-12-15T12:09:14Z"
---

# Description

A webhook whose response mode holds the caller until the workflow answers (`lastNode`, `responseNode`, and the API endpoints and form submissions that go through the same wait) was answered with an empty `200` when the server shut down.

Cause: `api.Server.Run` derived every request context from one context it cancelled at the signal, before `http.Server.Shutdown`, so event streams would not hold the shutdown open. `webhook.awaitResponse` treated any done request context as the client being gone and returned without writing, and net/http then sent `200` with no body. The sender recorded the delivery as answered with nothing. A parallel change (#205) lets in-flight runs keep going through most of the shutdown window, so the run such a request waits on often finishes in time and the caller could have had the real answer.

Fix:

- `internal/shutdown` (new): `Release` wraps the server's handler. It cancels each request context at the signal with a cause matching `ErrStopping`, and keeps the client's own net/http context on the request. `Hold` turns a request released that way back into one that waits. The held context keeps the request's values and ends when the client's connection goes (the client's cause), when the shutdown window less `Margin` runs out (`ErrWindowClosed`), or on release. `Margin(window)` is a quarter of the window, at most one second: `http.Server.Shutdown` polls connections at intervals up to 500 ms, so a request answered at the very deadline would be reported as a shutdown that did not finish.
- `api.Server`: the base context is no longer cancelled (a request context must keep tracking its connection after the signal). `NewServer` wraps the router in `shutdown.Release`, and `Run` is now listen + `Serve(ctx, listener)`. `Serve` stops with `shutdown.Cause(now, server.shutdown_timeout)` before calling `Shutdown`. Every handler still sees its context end at the signal, so event streams are released as before.
- `webhook.awaitResponse`: a done context is held when `shutdown.Hold` accepts it, and the store reads use the held context. When the window closes first the caller gets `503` with a problem body. The response timeout still answers `504`. A client that left, before or during the hold, is never written to. A Respond node's answer that arrives in the same instant the context ends is kept until it is known whether anyone is there. A status read that was cut short by the wait ending is not answered as a store failure or a timeout.
- The `503` has no `Retry-After`: the delivery was accepted and its run may still finish, so an invitation to retry would run the workflow twice for any sender that sets no delivery ID. The problem detail says to check the outcome before sending again.

Other request-holding paths checked: `internal/endpoints` and hosted forms reach the same `awaitResponse` through `ServeEndpoint`/`serveBinding`, so they are covered. The manual run API queues and returns. `/resume` re-queues and returns. The CLI polls on the client side. The execution event stream is the one long-held request that must be released, and still is.

# Acceptance Criteria
- [x] A server stop keeps a held sync webhook waiting, and it gets its run's real answer when the run finishes inside the window: `TestAHeldWebhookAnswersWithTheRunsResultWhenTheServerStopsWhileItWaits` (lastNode through the record, responseNode through the live event), and through a real `api.Server.Serve` with a listener in `TestShutdownReleasesStreamsAndAnswersAHeldWebhookFromItsRun`. Both fail on the old `awaitResponse` with the empty 200.
- [x] A client that leaves gets nothing written, before a shutdown and during the hold: `TestAHeldWebhookWritesNothingWhenItsClientLeaves` asserts at the server-side writer, then drains the run and asserts nothing is written later.
- [x] A server stop whose run never answers gets `503` problem+json with no `Retry-After`, inside the window and not at the response timeout. The execution stays queued: `TestAHeldWebhookAnswers503NotAnEmpty200WhenTheWindowClosesFirst`, and through `Serve` (with a clean shutdown) in `TestShutdownAnswersAHeldWebhook503WhenItsRunOutlastsTheWindow`.
- [x] The response timeout still answers `504` while held: `TestAHeldWebhookStillAnswers504AtItsResponseTimeout`.
- [x] An event stream is still released at the signal while a held webhook keeps the shutdown open (`TestShutdownReleasesStreamsAndAnswersAHeldWebhookFromItsRun`).
- [x] `internal/shutdown` unit tests: the margin table, the release cause, a request served after the signal, Hold declining a client-gone, plain-cancel or client-less context, the exact held deadline and `ErrWindowClosed`, a client leaving during the hold, a client already gone (never reported as owed an answer), and release.
- [x] Docs (webhooks concept, API endpoints, trigger-workflows guide, SaaS playbook, deployment, generated configuration reference, two skills) and CHANGELOG say what the caller gets at shutdown.
