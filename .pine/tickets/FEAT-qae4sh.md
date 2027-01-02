---
id: FEAT-qae4sh
title: Credential audit trail and delete-in-use protection
status: done
priority: low
labels:
    - credentials
    - audit
parent: EPIC-brpz48
created: "2026-09-25T12:48:09Z"
updated: "2026-10-09T12:51:52Z"
---

# Description

Credential create, update, delete and test, and OAuth connect, record no actor, although workflow writes do (internal/api/handlers/workflows.go:958). Deleting a credential in use is not checked; it fails closed, with webhooks answering 500 and runs erroring.

Also latent, not wired today: the external secret bindings. `Binding.TokenEnv` may name any server environment variable, and the tenant chooses `Address` (internal/credentials/external.go:423-431, vault.go:123). Before a binding API is exposed to tenants, allow only a fixed prefix of variable names. `RefreshingCredentialStore` would also write resolved `ext://` plaintext back into the sealed payload (internal/repository/refresh.go:82-85).

# Acceptance Criteria
- [x] Credential writes, tests and connects record an actor. — `credential_events` (migration 000026); api `TestCredentialWritesAreAttributedToTheKey`, `TestCredentialWritesAreAttributedToTheUser`, `TestOAuthConnectIsAttributedToTheBrowserThatStartedIt`; repository `TestCredentialEventsRecordTheActor`; database `TestTheCredentialEventsTableComesAndGoesWithItsMigrationOn{SQLite,Postgres}`.
- [x] Deleting a credential referenced by a workflow warns or refuses. — refuses: DELETE answers 409 with one error per workflow unless `?force=true`, and the dashboard dialog lists the workflows first: `TestDeletingAnInUseCredentialIsRefusedUnlessForced`, `TestCredentialUsersFindsDraftAndActiveReferences`, web `credential-usage.test.ts`; live UI check (see Progress).
- [x] The external-binding guard rails are in place before any tenant-facing binding API. — TokenEnv must be `KILASFLOW_EXTERNAL_SECRET_TOKEN_[A-Z0-9_]+`, checked in `Binding.Validate` and again in `managerToken` (`TestBindingRefusesATokenVariableOutsideThePrefix`, `TestManagerTokenRefusesAStoredVariableOutsideThePrefix`); refresh and Connect write back only Google's token response (`TestRefreshKeepsAnExternalReferenceSealed`, `TestOAuthCallbackKeepsAnExternalClientSecretSealed`).

## Progress (2026-10-09)

What changed (commits abf5073e, 3d79ff89, f8253594, 4076c941 on the Track D branch):

- **Binding guard rails**: `credentials.BindingTokenEnvPrefix`; config exempts the prefix from the unknown-variable warning (`externalSecretTokenPrefix`, kept equal by `TestExternalSecretTokenVariablesAreNotReportedAsUnknown`). Test fixtures that named arbitrary variables now use the prefix.
- **ext:// write-back**: `RefreshingCredentialStore.Resolve` and the OAuth callback pass `Fields: token` to `Update`, which merges it over the stored payload, so a stored reference stays a reference; the caller still receives the merged, resolved map.
- **Audit trail**: table `credential_events` (tenant, credential id/name/type, action, actor kind/label/key id, detail, created_at; index on tenant, credential, created_at), in `Models()` so the drift test checks it, covered by the tenant purge (`definitions` step) and tenant-deletion.md. `RecordCredentialEvent` and `CredentialEvents` on `CredentialRepository`. Handlers record `created`, `updated`, `deleted` (detail `forced; used by N workflow(s)` when forced), `tested` (from both test endpoints when a stored credential is named; detail ok/failed/untestable), `connect-started` (detail = the state's nonce hash) and `connected` (actor copied from the connect-started row with the same nonce hash, so no identity travels in the state URL). `requestActor(ctx)` (handlers/actor.go) is shared with `audited()`. A failed audit insert is logged and the request still succeeds; the write and its audit row are not atomic. Token refresh records nothing.
- **Delete in use**: `CredentialUsers` (one join over each workflow's latest revision and active version, `bytes.Contains` prefilter, then decode), `usedBy` on GET for unscoped callers only, 409 on DELETE unless `force=true`, a small change to the credentials page's existing dialog (credential-usage.ts helper; messages in en and id).
- Docs: concepts/credentials.md (audit trail, "A credential in use"), operate/security.md, operate/configuration.md (the prefix exemption), skills/kilasflow-credentials/SKILL.md (the delete answer), sdk/CHANGELOG.md (breaking: 409 from `deleteCredential`, signature unchanged; additive: `usedBy`).

PostgreSQL gate (2026-10-09): a private container `docker run -d --name trackd-pg-gate -e POSTGRES_USER=kf -e POSTGRES_PASSWORD=kfpass -e POSTGRES_DB=kftest -p 127.0.0.1:55439:5432 pgvector/pgvector:pg17`, then `KILASFLOW_TEST_POSTGRES_DSN='postgres://kf:kfpass@127.0.0.1:55439/kftest?sslmode=disable' go test -p 1 ./internal/database/... ./internal/repository/... ./internal/tenantpurge/...` — all ok after `credential_events` was added to `postBaselineTables` (commit 4076c941). The PostgreSQL halves ran, not skipped (`go test -v` showed `--- PASS: …/postgres` for TestResealUpgradesLegacyAndRotatedRows, TestResealSkipsARowChangedMeanwhile — the compare-and-swap `UPDATE … WHERE payload = $n` on a bytea parameter — TestAPayloadSwappedIntoAnotherRowDoesNotOpen, TestLifecycleStateIsBoundToItsRoute, TestCredentialEventsRecordTheActor, TestCredentialUsersFindsDraftAndActiveReferences, TestActivationRefusesAnUnknownCredential, plus TestBaselineLeavesAutoMigrateNothingToDoOnPostgres and TestTheCredentialEventsTableComesAndGoesWithItsMigrationOnPostgres). Re-run after the review fixes and the merge of main (workflow_tags) on a fresh container (port 55440): the same three packages ok, and TestFindCredentialEventMatchesActionAndDetailUnderTheTenant/postgres passed too.

Review fixes (2026-10-09): CredentialUsers streams definitions (`Rows` + `ScanRows`); `FindCredentialEvent` (one indexed lookup) replaces reading the whole trail in the OAuth callback (`TestFindCredentialEventMatchesActionAndDetailUnderTheTenant`, `TestAConnectIsAttributedToItsOwnStartWhenTwoAreOpen`); `kilasflow credential delete --force` (`TestCredentialDeleteForceSendsForceAndARefusalIsAConflict`) with runnable cli.md examples (`# exit 5`, then `--force`), which `make smoke-cli-examples` ran green (89 executed, 0 failed); the examples runner seeds `$IN_USE_CREDENTIAL_ID`.

Live check (2026-10-09, SQLite, new binary on a copy of a pre-change database): the credentials page's delete dialog for a credential attached by workflow "Partner sync" listed it with its node ("Nodes: Call partner") and offered "Delete anyway"; confirming deleted it (GET 404) and `credential_events` held `deleted … forced; used by 1 workflow` after `updated` and `tested` rows.

Deviations from the plan:
- The migration is `000026_credential_events` (Track E owns 000025), per the orchestrator.
- `CredentialEvents` (a read, newest first) joined `RecordCredentialEvent` on the interface: the callback needs it to find who started the Connect, and tests read the trail through it. There is still no HTTP read endpoint (no new contract row).
- The PostgreSQL migration tests' reset list (`postBaselineTables` in internal/database/migrate_test.go) had to name the new table, or every PostgreSQL migration test fails with "relation already exists" on a reused server.

Left / follow-ups:
- A read endpoint for the trail (adds an api-contract row and `contractRowCount`).
- An SDK `force` option on `deleteCredential` (today: send `?force=true` through the transport).
- Residual binding risk, before any tenant-facing binding API: one tenant can name a prefixed variable meant for another tenant, and the tenant chooses `Address`. Give each tenant its own token namespace or have the operator own the binding-to-variable mapping.

## Work Evidence

Closed by `pine close --evidence` on 2026-10-09.

- Base: `0cfddd40` (last commit at or before ticket created 2026-09-25)
- Commits (11):
  - `3e6445e2` — merge: credential seals carry their tenant, id and type and a key id, the OAuth key is derived, keys rotate with a reseal pass, credential writes are audited, and an in-use credential is not deleted unless forced (FEAT-r87gtj, FEAT-qae4sh)
  - `83b45dda` — chore(pine): FEAT-r87gtj and FEAT-qae4sh record the PostgreSQL gate runs, the review fixes, and the corrected legacy-seal residual risk
  - `bdfe7a8c` — FEAT-qae4sh: kilasflow credential delete takes --force, and the CLI reference shows the in-use refusal with a runnable example
  - `3f7e4d19` — FEAT-qae4sh: the usage scan streams definitions, and the OAuth callback finds its own connect-started row with one indexed lookup
  - `efdf77a3` — chore(pine): FEAT-r87gtj, FEAT-qae4sh and three FEAT-8752vx criteria record their evidence and the live checks
  - `4076c941` — FEAT-qae4sh: the PostgreSQL migration tests drop credential_events between runs, so the gate passes on a reused server
  - `f8253594` — FEAT-qae4sh: deleting a credential a workflow uses is refused with the workflows named unless forced, activation refuses unknown credential ids, and a run names the missing credential
  - `3d79ff89` — FEAT-qae4sh: credential creates, updates, deletes, tests and Google connects are recorded with the actor that made them
  - `abf5073e` — FEAT-qae4sh: a secret binding may only name a KILASFLOW_EXTERNAL_SECRET_TOKEN_ variable, and token refresh and Connect keep ext:// references sealed
  - `ce0645fb` — chore(pine): the 2026-10-09 parallel wave moves its tickets to doing
  - `506d1d87` — chore(pine): EPIC-brpz48 files the credential audit and live-test findings
