---
id: BUG-x2sxzt
title: Respond to Webhook serves tenant-written HTML on the instance's own origin with no CSP sandbox
status: done
priority: high
labels:
    - security
    - webhooks
parent: EPIC-7c3ry9
created: "2026-09-23T07:35:21Z"
updated: "2026-09-25T12:50:04Z"
---

# Description

Found by the 2026-09-23 stabilisation sprint review.

A "Respond to Webhook" node lets a workflow author return any body and headers as the webhook's HTTP response, defaulting to `text/html; charset=utf-8` when the body is not valid JSON (`writeResponse`, internal/webhook/webhook.go ~1115-1131). Webhook responses are served on the same router as the rest of the API (`router.Handle(WebhookPrefix, webhookHandler)`, internal/api/routes.go ~84-85), i.e. on the instance's own origin.

That makes a tenant-controlled HTML page same-origin with every editor iframe and the dashboard. A page returned this way can run script that makes cookie-authenticated same-origin calls against the host SaaS application's own API, with no isolation between "content a webhook returned" and "the application's own pages".

# Steps to Reproduce

1. Build a workflow whose trigger is a webhook, ending in a Respond to Webhook node that returns an HTML body containing a `<script>`.
2. Call the webhook and inspect the response headers.

# Expected

An HTML response from Respond to Webhook cannot execute script with access to the instance's own cookies/origin — either it carries a CSP that sandboxes it without `allow-same-origin`, or it is served from a separate origin entirely.

# Actual

The response is served with no CSP header, `text/html` (or whatever content-type the workflow set), from the same origin as the dashboard and every editor iframe.

# Acceptance Criteria
- [x] Webhook HTML responses carry a CSP that sandboxes them (`sandbox` without `allow-same-origin`), or are served from a separate origin
- [x] A test asserts a webhook HTML response carries the sandboxing header

## Audit 2026-09-25 (code vs ticket, main @ 17b6d38)

Valid, refs accurate (webhook.go:1115-1131, routes.go:84-85; the only CSP is internal/web/embed.go:238-246).
- A second site: webhook.go:923-929 serves the trigger's own `responseData` acknowledgement as `text/html` with no CSP — same fix needed.
- `writeResponse` copies workflow-set headers first (:1116-1118), so a workflow can set its own `Content-Security-Policy`: force the sandbox header after the copy (or strip tenant CSP).

## Fix (2026-09-25)

`internal/webhook/sandbox.go`: `Handler.ServeHTTP` wraps its writer in `sandboxedWriter`, which, when the status line is written (after every tenant header copy, replacing rather than joining), forces `Content-Security-Policy: sandbox allow-downloads allow-forms allow-modals allow-popups allow-popups-to-escape-sandbox allow-scripts` (no allow-same-origin → opaque origin) and `X-Content-Type-Options: nosniff` on every webhook answer — Respond to Webhook (live and durable paths), the responseData acknowledgement (both audit gaps), last-node JSON, filtered/duplicate answers and every problem refusal. KilasFlow's own hosted form pages get a stricter no-script policy (`default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; sandbox allow-forms`). Browser-checked: forms still submit; a tenant page's script runs with origin "null" and cannot read the instance with its cookie. Tests in `internal/webhook/sandbox_test.go` (all failed first). Docs: concepts/webhooks.md, safety-boundaries.md, operate/security.md; CHANGELOG Security. Reviewed: clean.

# Related Files

internal/webhook/webhook.go `writeResponse`, ~1115-1131 (defaults an unrecognized body to `text/html`, sets no CSP)
internal/api/routes.go ~84-85 (webhook prefix routed on the same router as the API)

## Work Evidence

Closed by `pine close --evidence` on 2026-09-25.

- Base: `1c605e06` (last commit at or before ticket created 2026-09-23)
- Commits (5):
  - `a21592a5` — merge: every webhook answer renders in an opaque-origin CSP sandbox a workflow cannot loosen (BUG-x2sxzt)
  - `cfe6e609` — BUG-x2sxzt: every webhook answer renders in an opaque-origin CSP sandbox a workflow cannot loosen
  - `b5ced6d4` — chore(pine): BUG-9296bf, BUG-x2sxzt and BUG-jx2g0k move to doing
  - `bf841006` — chore(pine): EPIC-7c3ry9 records its dependencies and audit notes, and files four infra tickets
  - `988e2488` — chore(pine): the follow-ups the stabilise sprint found
