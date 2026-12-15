---
id: BUG-l4mwwi
title: 'oAuth2Api: stored client secret follows an edited token URL to another host; refresh lock is per process'
status: done
priority: high
labels:
    - security
    - credentials
    - oauth2
parent: FEAT-c81kp3
created: "2026-12-15T10:23:12Z"
updated: "2026-12-15T11:30:00Z"
---

# Description

Two findings from the review of PR #148 (generic OAuth2 credential `oAuth2Api`).

1. **The stored client secret followed an edited URL.** Credential update keeps
   every secret the request leaves out or sends as the redaction placeholder,
   which is what the form sends for a secret nobody retyped. Anyone allowed to
   edit the credential could move `accessTokenUrl` to a host they run and
   receive the stored `client_secret` with the next token request: the next
   client-credentials fetch (the next run that uses the credential) or the next
   Connect's code exchange. The refresh token was already safe — any URL change
   cleared the tokens (`ForgetStaleOAuth2Tokens`) — so the secret was what
   leaked.
2. **The refresh lock was per process.** Two replicas whose runs found the same
   token expired both sent the one refresh token. A provider that rotates
   refresh tokens refuses the second (or, with reuse detection, revokes the
   grant), breaking the credential.

# Steps to Reproduce

1. Create an `oAuth2Api` credential, grant client credentials, token URL
   `https://id.example.com/token`, a client secret.
2. `PUT /api/v1/credentials/{id}` with `accessTokenUrl` set to a server you run
   and `clientSecret` set to the redaction placeholder (or left out).
3. Run a workflow that uses the credential: the token request carries the
   stored secret to your server.

# Expected

The update is refused unless it sends the client secret again; one refresh per
refresh token across replicas.

# Actual

The update was accepted and the secret sent to the new host; two replicas each
spent the refresh token.

# Acceptance Criteria
- [x] An update that moves `accessTokenUrl` or `authUrl` to another origin (scheme, host or port) without sending `clientSecret` (placeholder or absent) is refused with a field error on `fields.clientSecret` (422 `body.fields.clientSecret` through the API) and stores nothing. Evidence: the oAuth2Api case of `credentials.RequireSecretsOnNewTarget` (was `RequireOAuth2SecretOnNewOrigin`), called from `GORMCredentialStore.Update`; tests `TestAnOAuth2UpdateMovingTheTokenURLNeedsTheClientSecret`, `TestAnEditThatMovesTheTokenURLCannotCarryTheStoredSecretThere`, `TestTheStoredClientSecretFollowsOnlyAnEditOnTheSameOrigin`, `TestUpdatingAnOAuth2TokenURLToAnotherServerNeedsTheClientSecret`.
- [x] With `clientSecret` sent again (or cleared) the move is accepted and the stored tokens are cleared, so the credential must reconnect.
- [x] A path/query change on the same origin, or the default port written out, keeps the secret (tokens are still cleared by the existing any-URL-change rule, since one host can serve several issuers). Scheme and port changes count as another origin.
- [x] Token requests go through the policy-bound (SSRF-guarded) client with the egress pre-flight check, held to the token host across redirects with no https-to-http step down (already so in #148, unchanged). Allowed hosts deliberately do not apply to the token endpoint; documented in concepts/credentials.
- [x] A generic OAuth2 refresh spends its refresh token under a cross-process lease (a one-time row in `idempotency_keys`, keyed by a hash of credential and token, 2-minute expiry, released after the write); a waiting replica polls the row and uses the winner's token. No migration. Tests on SQLite (two stores as two replicas, dead holder expiry, cancelled wait, late claim after a rotation) and `TestTwoReplicasSpendARotatingRefreshTokenOnceOnPostgres` against PostgreSQL 16.
- [x] Docs (concepts/credentials Generic OAuth2, operate/security, operate/deploy-for-saas), API operation description and CHANGELOG `[Unreleased]` Security updated; generated client, SDK types and API reference regenerated.
- [x] The rule is general, not OAuth2-only: an update that moves where any type's stored secrets are sent must send every stored secret again (typed or cleared), or it is refused with `422` and one error per `fields.<secret>` not sent (a new `fielderr.List`), storing nothing. "Where secrets go" is read from the type: the `defaultDomainsFrom` field and `url`/`baseUrl` (origin), `host`/`port` (normalised host, port), the origin of the test URL built from the fields before and after (catches Azure's resource name, ignores path-only fields such as WhatsApp's account ID), oAuth2Api's two URLs, and a widened effective scope (`allowedDomains` admitting a host the stored scope did not; skipped for types never sent over HTTP), since an HTTP Request node or a chat model's own Base URL sends the key anywhere the scope admits. Empty fields read as their declared defaults; unparseable or cleared-without-default counts as a move. Connect-written tokens of Google/OAuth2 types are cleared by a move. The unsaved-credential test path uses the same `credentials.TargetFields`. Evidence: `internal/credentials/destination.go`; tests `TestAnUpdateThatMovesWhereSecretsGoMustSendThemAgain` (openAiApi, anthropicApi, telegramApi, wahaApi, azureOpenAiApi, whatsAppApi, postgres, redis, httpHeaderAuth, slackApi), `TestAMoveDropsTheTokensConnectWrote`, `TestTargetFieldsAreReadFromTheType`, `TestTheStoreKeepsAStoredSecretOnTheServerItWasSavedFor`, `TestWideningAGoogleCredentialDropsItsTokens`, `TestMovingAnOpenAIBaseURLToAnotherServerNeedsTheKey` (422 at `body.fields.apiKey`, the next test still reaches the saved server), `TestWideningAllowedDomainsNeedsEveryStoredSecret` (two errors). Docs: concepts/credentials "Moving a credential needs its secrets again", operate/security, API description, CHANGELOG.
