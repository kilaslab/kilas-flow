---
id: BUG-0bzsa1
title: Header-placed secrets follow a cross-host redirect, and lifecycle calls skip the host, redirect-scope and type checks
status: done
priority: medium
labels:
    - security
    - credentials
    - redirects
parent: EPIC-brpz48
created: "2026-09-25T12:48:09Z"
updated: "2026-09-25T13:45:28Z"
---

# Description

**Cross-host redirects.** `CheckRedirect` stops a hop only when `scope.AllowsHost` is false (internal/safehttp/safehttp.go:391-395), and an empty domain list allows every host. Go drops only `Authorization` and `Cookie` when the host changes, so `X-Api-Key` (wahaApi, httpHeaderAuth) and custom headers reach any redirect target, including after an https→http downgrade.

Live evidence from 2026-09-25: an httpHeaderAuth request to a redirecting stub sent `X-Api-Key` on the first hop. The cross-host hop was refused only because the target was loopback.

**Lifecycle calls.** `call` in internal/webhook/request_lifecycle.go:473-497 applies the credential with no `AllowsHost` check and no `WithCredentialScope`. `lifecycleFields` (:442-461) and `telegramCredentialFor` (nodes/telegram_lifecycle.go:125-143) never check the credential's type.

# Acceptance Criteria
- [x] With a credential scope present and an empty domain list, a redirect may only follow to the same host as the first request.
- [x] A scheme downgrade is refused while a credential is attached.
- [x] Lifecycle calls apply credentials through the same path the engine uses: host check, redirect scope, type check.
- [x] Tests cover a cross-host redirect for header, custom and WAHA credentials, and a lifecycle call to a disallowed host.

## Fix (2026-09-25)

Merged in 28e1da6 (branch commits de20fea, 0e7b9b1). A credential with no domains follows a redirect only to the first request's host; no https→http step while a credential is attached; `Record.RedirectScope()` builds every scope. Lifecycle calls, Telegram lifecycle/polling/download apply credentials through the engine's path (`ScopeRequest` host check + scope, `CheckType`). Review round 1 found the AI chat model and embeddings never attached a scope (same-host downgrade would resend the Bearer key); round 2 fix scopes the chat model (every attempt, Complete and Stream), embeddings/vector store, Vault `X-Vault-Token` and the Google token exchange/refresh POST body, with real TLS→plain same-host redirect tests. Review round 2: clean.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-25.

- Base: `0cfddd40` (last commit at or before ticket created 2026-09-25)
- Commits (4):
  - `28e1da63` — merge: a secret placed in a URL stays out of error text, credentialed redirects keep to their host and scheme, and lifecycle calls apply credentials as runs do (BUG-g9zf51, BUG-asdh5q, BUG-0bzsa1, BUG-cmnsfz)
  - `0e7b9b15` — BUG-0bzsa1: the AI chat model, embeddings, Vault and OAuth token calls carry a redirect scope
  - `de20feaf` — BUG-0bzsa1: a credential's header stays on its first host across redirects, and lifecycle calls apply the engine's checks
  - `506d1d87` — chore(pine): EPIC-brpz48 files the credential audit and live-test findings
