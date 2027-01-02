---
id: BUG-8dmp5y
title: 'Auth/session hardening: redirect secret leak, proxy SSRF bypass, login throttle, revalidation'
status: done
priority: high
labels:
    - security
    - auth
    - full-review
    - wf-c415e773
parent: EPIC-cfe7ny
created: "2026-09-19T12:06:09Z"
updated: "2026-09-20T03:17:19Z"
---

Source: KilasFlow full-review workflow `wf_c415e773-4e1` (Find 14/14 + Verify 14/14 + Critique 1/1). Evidence: live repros against stub/n8n/private instances in `scratchpad/work/<dim>/` (FINDINGS.md, PROGRESS.md) plus journal `wf_c415e773-4e1/journal.jsonl`. Excluded from this epic: 10 verifier-refuted/tracked items (documented bounds, already-open FEAT-1axhdn/FEAT-8mymac halves).

Consolidates 4 finding(s) from dims: find:api-security-tenancy.

---
### Credential allowedDomains bypassed by HTTP redirect: custom-header/query secrets forwarded to any host [find:api-security-tenancy] (high/security) · area: credentials / safehttp / HTTP Request node · confidence: high

engine.Request.Authenticate checks the credential's AllowsHost only against the initial URL; safehttp's CheckRedirect re-checks scheme/AllowedHosts/IP but never the credential's AllowedDomains, and Go strips only Authorization/Cookie (not custom headers/query) on cross-host redirects, so a scoped httpHeaderAuth secret follows a 30x to an out-of-scope host.

Evidence: Private :8107. Credential httpHeaderAuth {name:X-Api-Key,value:SCOPED-SECRET-5521} allowedDomains ['127.0.0.1']. Control: HTTP node GET http://localhost:8097/direct -> failed 'credential ... is not allowed for host localhost'. Attack: GET http://127.0.0.1:8097/redirect?to=http://localhost:8097/leaked -> succeeded; stub log shows the follow-up 'GET /leaked Host: localhost:8097 X-Api-Key: SCOPED-SECRET-5521'. Same shape in the load-options HTTP loader and the credential-test probe (AllowsHost checked on the initial target only, then safehttp.NewClient(policy).Do).

n8n behavior: n8n's per-credential 'Allowed HTTP Request Domains' is meant to bound where a credential is sent; parity plus defence-in-depth argue the scope must survive redirects.

Impact: A tenant workflow (or a malicious redirect from a legitimate but compromised endpoint) exfiltrates a scoped API key/header secret to an attacker host, defeating the credential's host-scoping control.

Suggested fix: Make CheckRedirect credential-aware: on a redirect whose host fails the credential AllowsHost, stop following (http.ErrUseLastResponse) or strip every header/query the credential added; add tests for header and query credentials across a redirect.

Files: internal/engine/authenticate.go, internal/safehttp/safehttp.go, internal/loadoptions/loadoptions.go, internal/credentials/registry.go

---
### SSRF guard fully bypassed when HTTP(S)_PROXY is set (ProxyFromEnvironment) [find:api-security-tenancy] (high/security) · area: safehttp · confidence: high

safehttp's transport uses Proxy: http.ProxyFromEnvironment. When a proxy env var is present the dialer only validates the proxy's address; the real target host (metadata IP, RFC1918, loopback) is never resolved or checked, so the private-address guard is void for every outbound workflow request.

Evidence: Restarted private instance with HTTP_PROXY=http://127.0.0.1:8097 (proxy in allowed_private_endpoints). HTTP node GET http://169.254.169.254/latest/meta-data/iam/ -> succeeded; the stub received the absolute-form proxy request 'GET http://169.254.169.254/latest/meta-data/iam/'. Without the proxy the identical URL is refused as a link-local address.

n8n behavior: N/A (SSRF hardening is KilasFlow's own control).

Impact: On any deployment that sets HTTP(S)_PROXY (common in enterprise/k8s egress setups), a tenant-authored URL can reach cloud metadata and the internal network — the exact class the guard exists to stop.

Suggested fix: Set Proxy: nil for tenant-authored egress, or when a proxy is configured pre-resolve and policy-check the target host before dialing and document that the proxy must enforce egress; make outbound proxying an explicit config knob rather than implicit env.

Files: internal/safehttp/safehttp.go

---
### Login has no throttling/lockout and is an unauthenticated PBKDF2 CPU-exhaustion vector [find:api-security-tenancy] (high/security) · area: auth / login · confidence: high

/auth/login applies no per-IP or per-account rate limit, no lockout, and no cap on concurrent PBKDF2 work (600k iterations per attempt, plus a full decoy hash for unknown emails), so it enables both password brute force and an unauthenticated DoS.

Evidence: Private :8107. One failed login ~58 ms. 40 parallel guesses for a@sec.test -> 40x401 in 0.57 s (~70/s, no 429/delay/lockout). Under 400 parallel unauthenticated logins, an authenticated GET /api/v1/workflows took 9.24 s instead of ~2 ms. Unknown emails also burn a decoy PBKDF2, so no valid email is even needed for the DoS.

n8n behavior: n8n rate-limits its login route (express-rate-limit, ~5/min -> 429) and offers MFA.

Impact: Online password guessing is unimpeded, and a burst of login requests starves CPU for the whole process (API + workers), degrading every tenant on a shared host.

Suggested fix: Per-IP and per-account token-bucket rate limiting with 429+Retry-After on /auth/login, progressive delay/temporary lockout per account, and a semaphore capping concurrent password-hash work so login cannot starve the API; log failed logins.

Files: internal/api/handlers/auth.go, internal/api/middleware/auth.go, internal/auth/keys.go

Existing tickets: FEAT-ddzk2k

---
### Stateless sessions are never revalidated: disabled/password-changed users keep full access and can mint non-expiring API keys [find:api-security-tenancy] (medium/security) · area: auth sessions / API keys · confidence: high

The auth middleware validates a session cookie only by HMAC+expiry and never re-checks the user row, so a disabled account or one whose password was changed keeps working for the session TTL — and can convert that window into permanent access by minting an API key (no expiry).

Evidence: Logged in as b@sec.test (cookie), then set users.disabled_at=now and replaced password_hash in the DB. With the old cookie: GET /auth/me 200, GET /workflows 200, POST /api-keys 201 returning a full new token (prefix da5fad7b7cd1). DisabledAt is only checked in Login, not in middleware resolve().

n8n behavior: n8n invalidates sessions on password change/user disable and supports API-key expiry.

Impact: Offboarding a user or forcing a password reset does not cut existing sessions, and a stolen/retained cookie becomes a permanent API key; up to 12h session TTL with no server-side revocation.

Suggested fix: Bind sessions to a per-user version (hash of password_hash + disabled flag) verified against a cached user lookup; reject disabled users per request; require fresh re-auth to mint API keys and offer key expiry; revoke a user's keys on disable.

Files: internal/api/middleware/auth.go, internal/auth/session.go, internal/api/handlers/auth.go

Existing tickets: FEAT-ddzk2k

## Acceptance criteria

- [ ] Credential allowedDomains bypassed by HTTP redirect: custom-header/query secrets forwarded to any host
- [ ] SSRF guard fully bypassed when HTTP(S)_PROXY is set (ProxyFromEnvironment)
- [ ] Login has no throttling/lockout and is an unauthenticated PBKDF2 CPU-exhaustion vector
- [ ] Stateless sessions are never revalidated: disabled/password-changed users keep full access and can mint non-ex
- [ ] Adversarial re-verify against live stub/n8n like the Verify phase (no code-only close)
## Progress 2026-09-19 (SecurityDx)
- Status: doing. Research + partial implementation done this session.

## Progress 2026-09-19 (SecurityDx, partial)
- safehttp (committed in ad23336): Proxy:nil for tenant egress + CredentialScope ctx carrier (WithCredentialScope/CredentialScopeFrom) consulted in CheckRedirect (host:port passed, ErrUseLastResponse stops chain) + tests TestCredentialScopeStopsARedirectOutsideItsDomains, TestClientIgnoresProxyEnvironment. Scoped: go test ./internal/safehttp/ PASS.
- Remaining: engine Authenticate() 1-line scope attach (spec sent to EngineExpression, agreed); login throttle (429+Retry-After, per-IP/account buckets, PBKDF2 semaphore); session revalidation (user-version bind, disabled check per request, API-key mint re-auth/expiry); credential-test probe scope attach.

## Work (Main review 2026-09-19)
- safehttp partial (SecurityDx, in ad23336): Proxy:nil (tenant egress never via ProxyFromEnvironment), CredentialScope ctx + CheckRedirect hop check with ErrUseLastResponse, 2 regression tests green (`go test ./internal/safehttp/` ok).
- Remaining per agent: engine Authenticate() attach (EngineExpression agreed), login throttle + PBKDF2 guard, session revalidation, probe/loader scope attach. Redirect secret leak + proxy SSRF bypass done; login throttle + revalidation open.
- Note: safehttp.go + safehttp_test.go content landed inside ad23336 (chore commit also carrying them); 136ca57 records review note only. Future moves: keep security hunks in dedicated commits.

## Progress 2026-09-19 (SecurityFront2) — delegated, still doing
Status: doing. Two of four findings were already closed (redirect secret leak, proxy
SSRF bypass — safehttp, ad23336). The remaining two plus the two scope-attach sites are
being landed this wave by agent AuthHardening (files: internal/api/handlers/auth.go,
internal/api/middleware/auth.go, internal/auth/*, internal/credentials/registry.go,
internal/loadoptions/loadoptions.go):
- login throttle (per-IP + per-account token bucket -> 429 + Retry-After, PBKDF2
  concurrency semaphore, failed logins logged);
- session revalidation (user-version fingerprint bound into the session token,
  per-request cached user lookup, disabled users refused, API-key revocation already
  covered by AuthenticateAPIKey per request);
- credential scope attached at the probe (internal/credentials RunTest) and the HTTP
  option loader, so CheckRedirect stops a hop outside the credential's AllowedDomains.
Wiring I landed for it in internal/api/server.go: `Users: deps.AuthStore` in
middleware.AuthOptions (nil on an auth-disabled install — fail closed, no panic).
Delegated to ExpressionParity (owner of internal/engine/authenticate.go): the same
one-line `safehttp.WithCredentialScope` attach inside `Request.Authenticate`, so the
HTTP node and the routing interpreter are covered too. Verified only that the safehttp
carrier it needs exists; not re-verified from my side.
Evidence so far (scoped, passed): `go test ./internal/safehttp/ -count=1` ok (from
ad23336, re-confirmed this wave by AuthHardening).
Remaining: AuthHardening's report (per-finding status + commit SHA) has not arrived at
the time of writing; the ticket stays `doing` until it does.

## Progress 2026-09-19 (SecurityFront2) — landed, testing
Status: testing. Agent AuthHardening landed the remainder in 47544b7
("BUG-8dmp5y: throttle login, revalidate sessions, bound credential scope through
redirects — auth/security"): internal/api/handlers/auth.go (+197),
internal/api/middleware/{auth.go,clientip.go,loginlimit.go,sessioncache.go} (new
per-IP/per-account token bucket with 429+Retry-After, PBKDF2 concurrency semaphore,
user-version session revalidation with a cached lookup, disabled users refused),
internal/auth/session.go (+94, UserVersion bound into the signed session),
internal/credentials/registry.go (credential scope attached to the probe so
CheckRedirect stops an out-of-scope hop), plus their own test files.
Wiring landed by me in e0187b3 (BUG-y57cz4): `Users: deps.AuthStore` in
middleware.AuthOptions (internal/api/server.go).
Delegated to ExpressionParity (owner of internal/engine/authenticate.go): the same
one-line safehttp.WithCredentialScope attach inside Request.Authenticate, so the HTTP
node and the routing interpreter are covered too. NOT verified from my side.
Evidence (scoped, passed this session):
- go test ./internal/auth/ -count=1 ok
- go test ./internal/api/middleware/ -count=1 ok
- go test ./internal/credentials/ -count=1 ok
- go test ./internal/loadoptions/ -count=1 ok
- go test ./internal/safehttp/ -count=1 ok (ad23336, re-confirmed by AuthHardening)
Unverified: the end-to-end login/session behaviour through the HTTP surface
(internal/api tests) — that package could not be run to completion because sibling
packages were mid-edit (final state: internal/engine/runner.go:531 undefined
`delivered`). Re-run `go test ./internal/api/ -run 'Login|Session|APIKey'`.
Attribution: 47544b7 also carries unrelated files swept in by a shared index
(internal/interop/n8n/gowa.go, several .pine ticket files) — those are not this ticket's.

## Progress 2026-09-20 (ExpressionParity) — engine Authenticate now scopes the redirect

Last open piece of the redirect-leak finding: `engine.Request.Authenticate`
checked `AllowsHost` against the initial URL and then dropped the bound, so a
30x from an in-scope host carried a custom header/query secret to any host
(safehttp's `CheckRedirect` reads the scope off the request context, and only
the probe and the load-options loader were attaching it).

Change: `internal/engine/authenticate.go` attaches
`safehttp.WithCredentialScope(httpRequest.Context(), CredentialScope{AllowsHost:
resolved.AllowsHost})` after the `AllowsHost` check passes and before
`credentials.Apply`. The request is mutated in place because its context is what
the HTTP client carries into the redirect chain; returning a new request would
change a signature two callers already use.

Tests (`internal/engine/authenticate_test.go`, new):
- `TestAuthenticateScopesTheCredentialToItsAllowedDomains` — the scope is on the
  request context, allows the checked host (with `host:port`), refuses another,
  and an out-of-scope first URL is still refused before the secret is applied.
- `TestARedirectOutsideTheScopeStopsTheChainWithoutTheSecret` — end to end with
  two real servers: `127.0.0.1` (allowed) redirects to `localhost` (not named),
  the chain stops at the redirect and the destination receives no
  `X-Api-Key`. This is the finding's own repro shape.

TDD: with the hunk reverted, both tests fail — the redirect is followed and the
destination logs `X-Api-Key: s3cret`; with the hunk in place, both pass.

Scoped run: `go test ./internal/engine/ -run
'TestAuthenticate|TestARedirectOutsideTheScope' -count=1` → ok.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-20.

- Base: `bf802ab8` (last commit at or before ticket created 2026-09-19)
- Commits (15):
  - `aabb522d` — chore(pine): commit the outstanding ticket notes
  - `9364cb0c` — chore(pine): record the security-review remediation evidence on 9853ay, 8dmp5y, y57cz4, fv5fer
  - `aac0777f` — BUG-8dmp5y: a missing embed key answers 503, not a nil dereference — api/embed
  - `9acdd7ae` — chore(pine): reopen 9853ay, 8dmp5y, y57cz4, fv5fer with the security review's findings
  - `d0f26a19` — chore(pine): close the 53 EPIC-cfe7ny remediation tickets with work evidence
  - `ee5f5d6a` — BUG-8dmp5y: scope the credential to its allowed domains across redirects — engine/auth
  - `598002e3` — BUG-8dmp5y: prove the decoy hash still runs under the login slot cap — auth/tests
  - `048de9da` — BUG-8dmp5y: page /api-keys with a limit and cursor, next cursor in X-Next-Cursor — auth/pagination
  - `3787b29f` — BUG-9853ay BUG-8dmp5y: prove the embed confinement at the API surface and record the auth landing — tests
  - `5693d985` — BUG-cq4yk3: webhook path labels are not identities — one path may bind several methods and be reused — repository
  - `47544b77` — BUG-8dmp5y: throttle login, revalidate sessions, bound credential scope through redirects — auth/security
  - `fd896415` — BUG-8dmp5y: record safehttp landing note — security
  - `136ca574` — BUG-8dmp5y: safehttp proxy bypass close + credential redirect scope — security
  - `2930a34c` — SecurityDx: progress notes — xf1wqm+s0wy50 landed, safehttp partial, rest doing
  - `b4f21475` — chore(pine): track EPIC-cfe7ny full-review remediation backlog (50 tickets)
