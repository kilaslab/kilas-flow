---
title: Backups and upgrades
description: Back up, upgrade and go back, on SQLite and on PostgreSQL.
sidebar:
  order: 5
---

To upgrade KilasFlow you start a newer version, and it changes its database
itself when it starts. Take a backup first: going back to the older version means
restoring it.

## What the migration machinery does

Schema changes are versioned SQL migration files under `migrations/`, one
directory per dialect (`migrations/sqlite`, `migrations/postgres`), each with
an up and a down, applied at boot by a runner that records what it has
applied in a `schema_migrations` table it creates itself. A rollback can be
written down, but only through the down migrations, and no command runs those.
There is also no compatibility policy between releases yet: a release's database
is not promised to work with an older binary. So the backup is the way back.

KilasFlow exits if it cannot reach the database at boot, so a failed
migration is a container that does not start rather than a server running
against the wrong schema. The Compose overlay orders on the database
healthcheck for exactly this reason.

## Datastore schema versions

The SQL migrations above version the installation's own tables. A second,
per-datastore version covers the tables KilasFlow creates *for a tenant*: each
datastore's row in the `datastores` catalogue carries a `schema_version`, and
`internal/datastore` ships the steps that move a datastore from one version to
the next.

- After the SQL migrations, boot runs a pass over the whole fleet and each
  **step** runs in its own transaction together with the version stamp. That is
  one transaction per step per datastore, not per datastore. A run that is
  killed therefore leaves every datastore fully at the old version or fully at
  the new one, and the next boot resumes from there.
- Every process role runs the pass, and two processes booting together apply
  each step once: the runner re-reads the catalogue row inside the step's
  transaction under `SELECT ... FOR UPDATE` on PostgreSQL. SQLite takes no row
  lock, because the driver discards it. But a SQLite install is single-process
  by construction (role validation refuses a split role) on a one-connection
  pool, so the same re-read is safe there.
- The listener does not open until the first pass ends. A step failure, a
  datastore behind the build with no step to reach it, or a datastore **ahead**
  of the build (a newer binary migrated it) refuses the boot and names the
  datastore and both versions, exactly the way a failed SQL migration does.
  Run a build at or above that datastore's version, or restore the backup.
- After boot the pass repeats every 30 seconds. That is what clears a
  datastore an older peer process created behind during a rolling deploy,
  without a restart.
- `GET /api/v1/ready` reports the spread and answers `503` while a datastore is
  **behind** (a migration is outstanding), and also when the database is
  unreachable or the fleet status cannot be read. The spread is in the
  migration-outstanding `503`'s problem document as well as in the `200` body,
  so what is outstanding stays machine-readable in the state that reports it;
  the other two `503`s carry no block, because neither can read the catalogue. A
  datastore **ahead** is reported in the block but does not fail readiness, so
  the old replicas keep answering ready during a rolling upgrade while they
  refuse exactly the datastores the newer build migrated.

The version this build serves is **1**, and no shipped step has been needed
yet, so today the pass migrates nothing: it exists so that the first bump
migrates rather than takes every datastore offline.

## Backup and restore: SQLite

The database is one file (default `./data/kilasflow.db`, `/app/data/` in the
image) plus its WAL sidecars. Back up the whole directory:

1. Stop the container, or checkpoint first. Copying a live WAL without a
   checkpoint can hand you a backup that needs recovery on open.
2. Copy the data directory, file and `-wal`/`-shm` siblings together.
3. Confirm the copy is readable by the non-root UID before trusting it: the
   image runs as `nonroot`, and a backup restored with root-only permissions
   is a database the server cannot open.

Restore is the reverse: stop the container, put the files back, fix
ownership, start. With the repository's `compose.yaml` the directory is a
named volume, which a throwaway container can read and write with its
ownership kept:

```sh
docker compose stop kilasflow
# back up
docker run --rm -v kilasflow_kilasflow-data:/data -v "$PWD":/backup alpine \
  tar czf /backup/kilasflow-data.tgz -C /data .
# restore
docker run --rm -v kilasflow_kilasflow-data:/data -v "$PWD":/backup alpine \
  sh -c 'find /data -mindepth 1 -delete && tar xzf /backup/kilasflow-data.tgz -C /data'
docker compose start kilasflow
```

Keep the [keys](#keep-the-keys-with-the-backup) too.

## Backup and restore: PostgreSQL

With PostgreSQL an installation is in two places: the database, and the data
directory (`/app/data` in the image), which holds what runs and data tables
stored as files (`binary.root`) and the SQLite files workflows use
(`sql.sqlite_root`). Back up both, with the server stopped, so that every file
the database names is in the copy. Use the database's own tools against the
Compose service (the port is not published to the host, so run through the
stack):

```sh
stack() { docker compose -f compose.yaml -f compose.postgres.yaml "$@"; }
stack stop kilasflow
stack exec -T postgres pg_dump -U kilasflow kilasflow > kilasflow.sql
docker run --rm -v kilasflow_kilasflow-data:/data -v "$PWD":/backup alpine \
  tar czf /backup/kilasflow-data.tgz -C /data .
stack start kilasflow
```

A `pg_dump` on a schedule while the server runs is still a sound copy of the
database. A file written or deleted between the dump and the copy of the data
directory is the one thing that can be missing from the pair.

To restore, give the dump an empty database, and put the files back:

```sh
stack stop kilasflow
stack exec -T postgres dropdb -U kilasflow --force kilasflow
stack exec -T postgres createdb -U kilasflow kilasflow
stack exec -T postgres psql -U kilasflow -d kilasflow -q -v ON_ERROR_STOP=1 < kilasflow.sql
docker run --rm -v kilasflow_kilasflow-data:/data -v "$PWD":/backup alpine \
  sh -c 'find /data -mindepth 1 -delete && tar xzf /backup/kilasflow-data.tgz -C /data'
stack start kilasflow
```

On a new machine, start the database alone first (`stack up -d postgres`), and
the server with `stack up -d` at the end.

Restore into a server that can provide the same extensions, on the same major
version. PostgreSQL does not read a data directory written by a newer major,
which is why the Compose service pins a major at all; it pins
`pgvector/pgvector:pg17` rather than stock PostgreSQL because migration
`000006_vector_store` creates the `vector` extension, and a dump taken from it
contains that `CREATE EXTENSION`. Restoring such a dump into a
`postgres:17-alpine` container fails on the first statement, because that image
ships no pgvector to install. See [PostgreSQL
requirements](/start/install/#postgresql-requirements) for the two ways to
satisfy it. The named volume `kilasflow-postgres` can also be backed up at the
volume level, but a dump is the form that survives a move between machines and
majors.

## Keep the keys with the backup

A backup does not hold the keys the server reads from its environment.
Without the same `KILASFLOW_ENCRYPTION_KEY`, a restored installation starts
and no saved credential opens. Without the same `KILASFLOW_AUTH_SIGNING_KEY`,
`KILASFLOW_EMBED_SIGNING_KEY` and `KILASFLOW_NOTIFICATIONS_SIGNING_KEY`, users
sign in again, embed tokens already handed out are refused and receivers
refuse the notifications' signatures. The first of them is optional; with one of
the other two missing, that feature is off. Keep them where you keep secrets, not
beside the dump: the two together are every credential in the clear.

A backup also brings back whether the server asks for a sign-in. One made before the
[owner account](/operate/security/#who-can-use-the-server) existed has no owner: create it
again right after the restore.

## Upgrading

1. Back up first, per the driver above. There is no release-to-release
   compatibility promise yet; the backup is the rollback plan.
2. If the data lives on a bind mount, confirm the mount is writable by the
   container user before pulling a newer image. An upgrade that cannot write its
   data directory fails exactly like a fresh install that cannot.
3. Pull or build the new image and start it. Boot applies any pending
   migrations, SQL first and then the per-datastore pass, and the listener
   opens only when both succeed; watch the first start, because a migration
   failure stops the container rather than degrading it. A datastore the new
   build cannot reach (no step for its version, or a version ahead of the
   build) refuses the boot and names it.
4. Check `/api/v1/ready` before sending traffic: it answers `503` while the
   database is unreachable or while a datastore migration is outstanding, and
   its `datastores` block shows the schema-version spread the instance sees.

Switching drivers (SQLite to PostgreSQL or back) is not an upgrade path:
there is no migration between backends, the new side comes up empty, and
anything worth keeping must be exported first.

A database populated by a build that predates webhook routes can hold webhook
bindings with no route, which used to answer on their path label. The
`webhook_route_backfill` migration gives each of them a minted route on the first
boot (the log line is `applied migration` with that name), and a webhook is only
ever matched by its route, never by its path label. Such a binding's address
therefore changes from `/webhook/<label>` to `/webhook/<route>`: read the new
one with `GET /workflows/{id}/webhooks`, and activate again any workflow whose
trigger registers its own address with the sender (Telegram, WAHA), so that the
sender learns it. Bindings that already have a route are not touched.

The rest of this section is only for a build from before 0.1.0. A database that
0.1.0 created already has the sealed format and needs no reseal.

0.1.0 seals credentials and captured trigger values in a versioned format, bound
to the row they belong to. Two things follow when you upgrade to it or past it:

- **An older build cannot open the new format.** Upgrade every replica together
  rather than leaving an old one serving beside a new one, and do not downgrade
  without restoring the backup taken in step 1: anything the new build saved is
  unreadable to the old one.
- **Existing payloads still open, but are not yet bound to their rows.** Run
  `kilasflow -reseal-credentials` once with the server's configuration after
  every replica is upgraded. It reseals the stored rows in place and exits.
  A copy of an old payload taken before that (a dump, a backup) still opens in
  any row until you set `security.legacy_seals: refuse` or rotate the key; see
  [Key rotation](/operate/key-rotation/#after-upgrading-from-before-010).

A Google Connect popup that is open during the upgrade fails when it returns,
because its state is now signed with a derived key. Press Connect again.

## Upgrading from 0.1.0 to 0.2.0

0.2.0 is the image `ghcr.io/kilaslab/kilasflow:v0.2.0` with
`@kilaslab/flow-sdk` 0.2.0, and the first versions of
`@kilaslab/flow-react`, `@kilaslab/flow-vue` and `@kilaslab/flow-svelte`. You can
pull them once the `v0.2.0` tag is on the
[tags page](https://github.com/kilaslab/kilas-flow/tags). The section applies
the same way to a build of `main`, which holds all of these changes. Every
change is in the
[changelog](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md);
this section is the part of it that asks something of you.

### Before you upgrade

1. Read [Breaking changes and what to do](#breaking-changes-and-what-to-do)
   below and decide what applies to your deployment and your hosts.
2. Back up, per [SQLite](#backup-and-restore-sqlite) or
   [PostgreSQL](#backup-and-restore-postgresql). The backup is the only way
   back to 0.1.0 (see [Migrations](#migrations)).
3. Let the runs in progress finish, then stop every 0.1.0 replica before
   starting a 0.2.0 one ([what happens to runs](#runs-during-the-upgrade)).
   There is no
   promise that the two versions can serve one database side by side, and a
   0.1.0 process started against a database 0.2.0 has migrated exits with
   `database is at schema version 63 but this build of kilasflow knows
   migrations only up to 38`.
4. Go through "Running the server" in the checklist below before you start
   0.2.0, above all if you set `server.public_url` or
   `outbound.allowed_hosts`, or run KilasFlow with anything else than the new
   `compose.yaml` (the one of 0.1.0 included).

Then pull the new image and start it, and check `/api/v1/ready`, as in
[Upgrading](#upgrading).

### Migrations

0.1.0 ended at migration `000038`. 0.2.0 adds twenty-four, `000039` to
`000061` and `000063`, with the same numbers on SQLite and PostgreSQL:

| Migration | What it does |
| --- | --- |
| `000039_usage_ledger` | Adds `usage_days` and `usage_model_days`, the per-tenant usage ledger behind `GET /usage`. |
| `000040_workflow_metadata` | Adds `workflow_metadata`, the host's key/value labels on a workflow. |
| `000041_execution_test_runs` | Adds `test` to `execution_plans`, the mark on a test run. |
| `000042_datastore_unique_columns` | Adds `is_unique` to `datastore_columns`. |
| `000043_execution_discard_after` | Adds `discard_after` to `executions`, with an index, for runs a workflow's saving settings say not to keep. |
| `000044_api_endpoints` | Adds the API endpoint columns to `webhook_bindings`, a unique index over them, and `endpoint_handles`. |
| `000045_endpoint_keys` | Adds `endpoint_keys`, the workspace keys API endpoints accept (only a hash of each is stored). |
| `000046_chat_memory_messages` | Adds `chat_memory_messages`, where Simple Memory now keeps conversations. |
| `000047_audit_actor_meta` | Adds `actor_meta` to `workflow_publish_events` and `credential_events`. |
| `000048_datastore_column_types` | Adds required, default, allowed values and reference columns to `datastore_columns`, with an index on the reference. |
| `000049_datastore_import_jobs` | Adds `datastore_import_jobs`, for asynchronous data table imports. |
| `000050_datastore_file_columns` | Adds `accept_types` to `datastore_columns`, for file columns. |
| `000051_queued_tenant_index` | Adds a partial index over queued runs in `executions`, used by fair claiming. |
| `000052_endpoint_requests` | Adds `endpoint_requests`, the API endpoint request log. |
| `000053_dedupe_history` | Adds `dedupe_keys` and `dedupe_marks`, what Remove Duplicates has already let through in earlier runs (values as SHA-256 digests). |
| `000054_execution_custom_data` | Adds `execution_custom_data`, the key/value pairs an Execution Data node saves about its run, with an index for filtering runs by them. |
| `000055_payload_compression` | On PostgreSQL, compresses the inputs and outputs of runs with lz4 from now on, and rewrites nothing already stored. A server without lz4 (before version 14, or built without it) keeps its default, also after a later upgrade of PostgreSQL. Does nothing on SQLite. |
| `000056_tool_bindings` | Adds `tool_bindings`, the tools active workflows publish to the host's own AI agent. |
| `000057_usage_day_shares` | Adds `usage_day_shares`, where runs of one tenant that end at the same moment meter themselves without waiting for each other. On SQLite it stays empty. |
| `000058_sweep_indexes` | Adds an index to `execution_waits` and replaces the one on `discard_after` in `executions`, both for the sweeps that delete old runs. |
| `000059_installations` | Adds `installations`, one row that says whether the server asks for a sign-in. Its value comes from what is in the database: one with accounts, or with an API key that has signed a request in, asks for a sign-in; any other that has been used keeps running [without one](#a-server-that-ran-without-a-sign-in) until it has an owner. |
| `000060_run_history_indexes` | Drops three indexes of `executions` and `execution_node_runs` that nothing read, and narrows the one on `lease_expires_at` to runs that hold a lease. |
| `000061_endpoint_answers` | Adds `endpoint_answers`, where an API endpoint keeps what it answered a request with an `Idempotency-Key`. |
| `000063_endpoint_request_gaps` | Adds `endpoint_request_gaps`, how many answered requests could not be written to the API endpoint request log, by workspace and minute. |

What the repository does with them:

- **They run at boot, automatically.** Before the listener opens, the
  runner applies each pending migration in its own transaction together with
  its row in `schema_migrations`; a failure rolls that migration back and
  stops the process. Two processes starting together apply each one once.
  The per-datastore pass that follows has nothing to do: the datastore
  schema version is still 1.
- **They keep your data as it is.** New tables, new columns that are nullable or
  have a default, new indexes, and a few old indexes dropped. No existing row is rewritten and nothing is
  backfilled, so the usage ledger counts runs that end after the upgrade,
  not the history before it.
- **Downtime.** Plan the stop in step 3 above. Most statements are
  instant; the four that scale with your data are `000043`, `000051`, `000058`
  and `000060`, which build indexes on `executions` (`000058` also on
  `execution_waits`; on PostgreSQL with a plain `CREATE INDEX`, which blocks
  writes to the table while it builds). The
  indexes of `000053` and `000054` are on new, empty tables. A large execution
  history makes that first boot slower.
- **Rolling back.** Each migration has a `.down.sql`, but no `kilasflow`
  command runs them. To go back to 0.1.0, stop 0.2.0, restore the backup
  taken before the upgrade and start the 0.1.0 image.

### A server that ran without a sign-in

0.1.0 asked for a sign-in only with `auth.enabled: true`. If you never set that,
nor the first account in the settings, anyone who can reach the port can use and change everything, and 0.2.0 leaves that
as it is, so the upgrade locks nobody out. The dashboard shows an invitation, and
the log prints a link at every start:

```sh
docker compose logs kilasflow | grep 'setup#'
```

Open it, put your server's address in place of `localhost` if you are on another
computer, and create the owner account. It takes effect at once:

- The dashboard and the API ask for a sign-in or an API key. **Scripts and apps
  that call the API without a key stop working**, so make them one first, under
  **Settings**, **API keys**. A key made before the change works after it.
- **API keys that exist already keep full access**, also one that somebody else
  made while the server was open, and it can make more keys. Look through
  **Settings**, **API keys** right after you create the account, and remove those
  you don't know. Do the same with the endpoint keys and the active workflows.
- Webhooks, API endpoints, forms and chats of active workflows answer as before,
  and so do embed tokens.
- Everything you built is in the owner's workspace.

If something in front of KilasFlow already decides who gets in, and you want to
keep it that way, set `KILASFLOW_AUTH_ENABLED=false`. The invitation then goes
away.

The new `compose.yaml` publishes the port as the old one did unless `.env` says
`KILASFLOW_HOST_ADDRESS`. Set it to `127.0.0.1` if only that computer, or a proxy on
it, has to reach KilasFlow.

### A server that asked for a sign-in

It goes on asking, with the same accounts, passwords, sessions and keys, also if
`auth.enabled: true` gets lost in the upgrade. 0.2.0 takes a database of 0.1.0
that has an account, or an API key that has signed a request in, for a server
with a sign-in. Without the setting, the log says one of these at every start:

```text
this server asks for a sign-in, because it has accounts
this server asks for a sign-in and has no accounts
```

That includes a server where sign-in was tried once and switched off again by
removing the setting, and one whose used keys have been revoked since. To keep one of
those open, set `KILASFLOW_AUTH_ENABLED=false`, which always wins. If nobody remembers the
password, `kilasflow -reset-password you@example.com` sets a new one, and on a server
that has keys but no accounts `kilasflow -create-owner you@example.com` makes the
first.

One kind of server has neither: a setup with only an operator key that has never
called the API. Keep `KILASFLOW_AUTH_ENABLED=true` for its first start of 0.2.0.

### Runs during the upgrade

Queued runs, runs waiting in a Wait node and schedules are in the database.
0.2.0 picks them up where they were, each once. Runs that are *executing* when
0.1.0 stops are the ones to plan for:

- **One process** (`--role both`, the default): 0.1.0 cancels its runs as soon
  as it is told to stop and records them as cancelled. They do not run again.
- **Separate API and workers:** a 0.1.0 worker that is stopped in the middle of
  a run can leave it marked as running, as a process that is killed does. Once
  the run's lease has run out (twice `execution.default_timeout`), 0.2.0 takes
  it for a run whose worker died and starts it again from its first node, or
  from the last Wait it had passed. A message or an HTTP call it had already
  made is then made again.

To avoid both, stop what brings in work first and let the runs in progress
finish. In a split deployment, stop the API processes, wait until this returns
no `running` row, and stop the workers then (add your `database.table_prefix`
if you set one):

```sql
SELECT status, count(*) FROM executions
WHERE status IN ('queued', 'running', 'cancelling') GROUP BY status;
```

### Breaking changes and what to do

Each line is one change and the action it asks for. The link goes to the
changelog section that has the full entry.

**Running the server**

- [ ] **Create the owner account if your server runs without a sign-in.** It keeps
  working as it did until you do; [the steps](#a-server-that-ran-without-a-sign-in)
  are above. A server with accounts [asks for a sign-in](#a-server-that-asked-for-a-sign-in),
  even where 0.1.0 had the setting switched off by leaving it out:
  `KILASFLOW_AUTH_ENABLED=false` keeps it open. With `auth.enabled: true` nothing
  changes, except that the session signing key is now optional and
  `auth.cookie_insecure` no longer needed over plain HTTP. A server you install
  **new** asks for the owner on its first visit: scripts that start one and call its API without a key need
  `KILASFLOW_AUTH_ENABLED=false`, or an operator key and
  `KILASFLOW_AUTH_ENABLED=true`.
  ([Changed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#changed))
- [ ] **`server.public_url` must be an absolute `http` or `https` URL** when it
  is set. The server refuses to start on a value such as `flows.example.com`:
  write `https://flows.example.com`.
  ([Changed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#changed))
- [ ] **A SQLite path with a `#` in it is refused at start.** SQLite ends the
  file name there, so 0.1.0 filled another file than the one you named. The
  message says which file to move and what to call it.
  ([Fixed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#fixed))
- [ ] **Shutdown drains runs.** On `SIGTERM` a run in flight keeps going for
  up to `server.shutdown_timeout` (15 s by default, less a short settle
  margin) instead of being cancelled at once, and
  `compose.yaml` now sets `stop_grace_period: 20s`. If you use your own
  Compose file, the `compose.yaml` of 0.1.0, Kubernetes or another
  orchestrator, set its stop or
  termination grace period five seconds above
  [`server.shutdown_timeout`](/operate/configuration-reference/#servershutdown_timeout),
  and raise both together. ([Fixed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#fixed))
- [ ] **`outbound.allowed_hosts` now covers every outbound request**, the
  first one included (a credential's Test, a trigger registering its
  webhook), and the Send Email and Email Trigger (IMAP) hosts. If you set
  [an allowlist](/operate/configuration-reference/#outboundallowed_hosts),
  add every host your integrations call, token endpoints such as
  `oauth2.googleapis.com` and mail servers included. ([Security](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#security))
- [ ] **The private-address guard also refuses `0.0.0.0/8` and the IPv6
  ranges that carry an IPv4 address.** Only if you reached an internal host
  that way: open it with
  [`outbound.allow_private_networks`](/operate/configuration-reference/#outboundallow_private_networks).
  ([Security](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#security))
- [ ] **Simple Memory keeps conversations in the database by default**
  (`chat_memory_messages`), capped at 100,000 messages per tenant, the least
  recently written conversations evicted first. Nothing to do to accept it;
  set [`ai.memory_store: memory`](/operate/configuration-reference/#aimemory_store)
  for the old in-process behaviour, or size
  [`ai.max_memory_messages_per_tenant`](/operate/configuration-reference/#aimax_memory_messages_per_tenant).
  ([Changed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#changed))
- [ ] **A tenant may have at most 10,000 queued runs.** Past
  [`execution.max_queued_per_tenant`](/operate/configuration-reference/#executionmax_queued_per_tenant),
  its webhook deliveries and MCP Server Trigger calls get `429` with
  `Retry-After: 30`; schedules, polls and runs started from the editor or the
  API are not refused. Raise it, or set `0` to turn the bound off, if a
  tenant legitimately queues more. ([Security](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#security))
- [ ] **PostgreSQL and Redis nodes keep connections open between runs**, up to 10
  for each credential in each process, for a minute. If a database has few
  connections to spare, lower
  [`sql.pool_connections`](/operate/configuration-reference/#sqlpool_connections),
  or set `0` to close them after each run. ([Changed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#changed))
- [ ] **Expressions have limits.** 10 million evaluation steps, 16 MiB from
  `repeat`, `padStart` and `padEnd`, 32 levels of nested template literals,
  and a `JSON.stringify` indent clamped to ten. One expression is at most
  128 KiB of text and 1,000 levels deep; the text around it is not limited. A
  workflow past the step or size limits fails its node with a message saying so,
  and one with a longer expression is refused where it is checked; nothing to
  configure.
  ([Security](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#security))

**Credentials**

- [ ] **Moving a credential's secrets needs the secrets again.** An update
  that changes a field the type declares as its address to another origin
  (scheme, host or port), or widens `allowedDomains`, must resend every
  stored secret (or clear it), or it is refused with `422` and one error on
  each `fields.<secret>` not sent. Update any host code or script that edits
  credentials that way; Google and OAuth2 credentials moved this way must be
  connected again. ([Security](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#security))
- [ ] **Credential names are capped at 120 characters.** Creating or
  renaming one past that is refused with `422` on `name`. Names already
  longer keep working, and an update that sends the same name back is
  accepted; shorten names in provisioning scripts.
  ([Changed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#changed))
- [ ] **HTTP Request predefined credential types.** A node set to
  `predefinedCredentialType` admits only the type it names, and only a type
  that can sign a request. An imported n8n HTTP Request that used digest,
  OAuth1 or a predefined type KilasFlow lacks or cannot sign with imports as
  blocking with the type named: switch it to a generic credential.
  ([Added](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#added))
- [ ] **Hugging Face Inference Endpoints of your own.** The `huggingFaceApi`
  credential is held to `huggingface.co` and `router.huggingface.co`; add an
  endpoint's host to the credential's Allowed domains before using it.
  ([Added](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#added))

- [ ] **Deleting a spreadsheet needs a wider Google Sheets sign-in.** The Google
  Sheets OAuth2 credential's default scope adds `drive.file`, which the new
  Delete Document operation needs. A credential connected before the upgrade
  keeps working for everything else; connect it again only to use that
  operation.
  ([Changed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#changed))

**Workflows**

- [ ] **AI chains evaluate expressions in their System Prompt Template.** In the
  Question and Answer Chain, Information Extractor, Text Classifier, Sentiment
  Analysis and Summarization Chain, an expression there used to reach the model unevaluated;
  it now gives its value for each item. In the Question and Answer Chain, a
  template that contains `{context}` gets the reference text in that place, and
  the question is then sent alone as the user turn. Reread the templates that
  use either. ([Fixed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#fixed))
- [ ] **Extract From File keeps XLSX cells in their own columns.** An empty cell
  that the workbook leaves out used to shift the cells after it one column to
  the left. A workflow that corrected for the shift must stop doing so. A
  missing header cell before a later one now names its column `__EMPTY`,
  `__EMPTY_1` and on.
  ([Added](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#added))
- [ ] **A Wait resumed "On webhook call" passes the call as one item**,
  `{headers, params, query, body}`. A caller that posted the
  `[[{"json":…}]]` shape, or an empty body, now finds its payload under
  `body`: read `$json.body` after the Wait.
  ([Fixed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#fixed))
- [ ] **A Data table write with automatic mapping fails when nothing matches.** An
  insert, update or upsert whose item has fields, none of them a column of the
  table, wrote a row of empty cells in 0.1.0 and the run succeeded. The step now
  fails and names the fields. Rename them to match the columns, or map the
  columns yourself; to go on with the other items, turn on Continue on fail. An
  item with no fields at all still inserts an empty row.
  ([Fixed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#fixed))
- [ ] **The Google Drive Trigger's File Created and File Updated no longer fire for
  folders.** A workflow that waits for a folder stops starting: set its event to
  Folder Created or Folder Updated and publish it again.
  ([Added](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#added))
- [ ] **The settings that say which runs to keep now work.** 0.1.0 stored
  `saveDataSuccessExecution`, `saveDataErrorExecution` and
  `saveManualExecutions` in a workflow's settings and ignored them. If your code
  writes them, a run they say not to keep is deleted five minutes after it ends.
  ([Added](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#added))
- [ ] **A streamed AI answer has to end properly.** One from an
  OpenAI-compatible server that stops without `[DONE]` or a `finish_reason` now
  fails its node, where 0.1.0 took it for whole. Check a model gateway of your
  own. ([Fixed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#fixed))
- [ ] **The Gmail Trigger emits the whole message.** With Simplify on, the
  item still carries `id` and `threadId`. With `simple: false` it is
  Gmail's own message resource, not n8n's parsed mail (`text`, `html`,
  `from.value`): rewrite expressions written for the latter.
  ([Changed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#changed))
- [ ] **Gmail's Search and Filters both apply.** 0.1.0 ignored every filter of a
  step that also had a Search, so such a step now finds less mail. Clear the
  filters you do not want.
  ([Upgrading](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#upgrading-from-010))
- [ ] **A Gmail date without an offset is in the workflow's time zone**, no longer
  in UTC. This is Received After and Received Before: `2026-01-02T09:30` in a
  workflow set to Asia/Jakarta is seven hours earlier than it was. Write the
  offset, or a `Z`, where UTC is meant.
  ([Upgrading](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#upgrading-from-010))
- [ ] **An HTTP Request's Raw body wins over Body fields.** A step with Body type
  set to Raw text sent its Body fields as JSON when it had both. It now sends the
  text, also when the text is empty. Set Body type to JSON or a form where the fields
  are what you want to send.
  ([Upgrading](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#upgrading-from-010))
- [ ] **The Data table node's automatic mapping also matches names that differ in
  case, spaces, underscores and hyphens.** A field `Full name` now fills an empty
  `full_name`, where 0.1.0 dropped it, and is refused if its value does not fit
  the column. Exact names work as before and come first, and a field that could
  fill two columns is left out. Set Mapping column mode to manual, or remove the
  field before the step, to keep it out of the table.
  ([Upgrading](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#upgrading-from-010))
- [ ] **Google Drive's Share and Delete Permanently read Folder ID for a folder.**
  0.1.0 read File ID first, also for a folder. A step with Resource set to Folder
  that names its folder in File ID alone now stops and changes nothing: put the
  ID in Folder ID.
  ([Upgrading](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#upgrading-from-010))
- [ ] **Polling triggers follow their Poll Times.** Set to Every Day, Every Week,
  Every Month or Custom, the Gmail, Email (IMAP), Google Drive, Google Sheets and
  RSS triggers polled every minute in 0.1.0. They now [poll at the times they
  say](/concepts/webhooks/#triggers-that-look-for-something-new), in the workflow's
  time zone. To keep the old pace, choose *Every Minute*. *Every X* without a unit
  is hours, as in n8n, where it was minutes. A time that cannot run is refused at
  the next activation; a workflow that is already active with one keeps polling,
  and the log names it.
  ([Fixed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#fixed))
- [ ] **A trigger no longer starts on what you send yourself.** The Gmail Trigger
  leaves out drafts and sent mail, the Slack Trigger what its own app posts, shares
  or reacts to, and the WhatsApp Trigger the sent, delivered and read statuses.
  0.1.0 started on them, so a workflow that answers could answer itself without
  end. If one of yours needs them: put `in:sent` or `in:drafts` in the Gmail
  Trigger's Search, turn on *Include the App's Own Messages* on the Slack Trigger,
  or name the statuses under *Message Status Updates* on the WhatsApp Trigger.
  ([Fixed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#fixed))
- [ ] **The Gmail Trigger's filters hold for every poll.** After its first poll it
  used to let every new message through, whatever its search, sender, label or read
  status said. Such a workflow starts fewer runs now.
  ([Fixed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#fixed))
- [ ] **Dates compare in expressions.** `{{ $now > $today }}` and every other `<`,
  `>`, `<=` or `>=` between two dates was false, so an IF built on one always took
  the same branch. It now takes the one it describes. Reread such conditions, above
  all where you worked around it. ([Fixed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#fixed))
- [ ] **An HTTP Request fails on a response past the size limit.** A response over
  [`outbound.max_response_bytes`](/operate/configuration-reference/#outboundmax_response_bytes)
  (8 MiB) was cut there and passed on with `truncated: true`. Raise the setting
  where larger answers are expected. ([Changed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#changed))
- [ ] **A Wait set to continue on an error pauses once for all its items.** It
  paused for each item in turn. To wait for each one, put it in a Loop Over Items
  with a batch size of 1. ([Changed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#changed))
- [ ] **A Send Email node with an operation it does not have is refused at
  activation.** That is one imported from n8n's *Send and Wait for Response*, which
  0.1.0 took for a plain send. Import it again, and it asks and waits; that needs
  `server.public_url`. ([Fixed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#fixed))
- [ ] **A whole number read from a database is a number.** An integer column of
  PostgreSQL, MySQL or SQLite and a data table's `id` used to act as text or as
  nothing in an expression: `{{ $json.id > 0 }}` was false and
  `{{ $json.qty + 1 }}` was text. Reread the conditions and sums that
  worked around it. ([Fixed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#fixed))
- [ ] **An object built in an expression leaves out members that are not there.**
  They used to be sent as `null`. Write `null` yourself where the receiver needs
  it: `{{ { reason: $json.reason ?? null } }}`.
  ([Fixed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#fixed))
- [ ] **A webhook that answers *When the last node finishes* no longer echoes its
  request.** When the nodes after the trigger put nothing out, such as a Filter
  that keeps nothing, it used to answer `200` with the trigger's own data. It now
  answers `500 {"message":"No item to return was found"}`, or `[]` for *All
  entries*. Where a sender retries on a `500`, set *Response data* to *No data*.
  One that ends on a data table answers with the table's rows, and so does a chat:
  end it on an Edit Fields node to choose what the visitor sees.
  ([Fixed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#fixed))
- [ ] **`$('X').item` refuses an item that came round X** (down an IF's
  other arm or a Merge's other input), where it used to answer with the item
  of X at the same position. A workflow that relied on that now fails the
  expression; read X on the path the item took.
  ([Fixed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#fixed))
- [ ] **`workflow validate` reports broken expressions and unknown node
  names as blocking.** Activation and runs are not gated, but a CI step that
  runs `validate` can now fail: fix the expression it names. The run-time
  messages for these mistakes were reworded too, so update anything that
  matches on their text. ([Fixed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#fixed))
- [ ] **Cohere's v2 embed models.** The new Embeddings Cohere node calls
  `/v2/embed`; an imported n8n node left on a retired v2 model
  (`embed-english-v2.0`, n8n's default, and its light and multilingual
  versions) imports blocked. Pick a v3 model and embed the stored documents
  again, since old and new vectors do not match.
  ([Added](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#added))
- [ ] **A blank required field is refused where a version comes in.**
  `POST /workflows/validate`, activation, publishing (rollback included) and a
  manual run now count blank text, an empty `{{ }}` expression, an empty list
  or an unchosen resource locator as missing, where before only an absent
  field was. Versions already active keep running under the old rule until
  their next activation or publish: open each in the editor, where every
  blank required field is badged, and fill it first. Anything matching the
  message text should look for `<field> is required` instead of
  `requires parameter "<field>"`; the `config.required` code is unchanged.
  ([Changed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#changed))
- [ ] **A workflow that loads documents into a Vector Store now does so when a
  trigger starts it.** It calls the embeddings API and writes to the collection,
  and clears it first with **Clear Store** on. Look at such workflows before you
  upgrade.
  ([Fixed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#fixed))

- [ ] **Look for `Z`, `ZZ`, `S` and `DD` in `toFormat()` and `format()`**, and for
  `DateTime.fromISO()` and `.toDateTime()` on a day without a time. They now give
  what Luxon gives: `ZZ` is `+07:00` and `ZZZ` is `+0700`, and `2026-12-23` is
  midnight in the workflow's zone, no longer in UTC. The changelog has
  [every expression that answers differently](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#unreleased).

**CLI and MCP**

- [ ] **`kilasflow api` and the MCP `api` tool ask for consent on more
  operations.** Publishing a revision, writing schedules, tenants, tenant users,
  API and endpoint keys, variables and embed sessions, deleting data table rows,
  changing a column's uniqueness and clearing a file cell are refused without
  `--yes` (`confirm: true` over MCP). Add it to the scripts that call them; the
  changelog names every operation.
  ([Changed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#changed))
- [ ] **`--skills-used` is accepted only by verbs that write.** A read given
  it fails with an unknown flag (exit 2): drop it from read commands in
  scripts and agent prompts.
  ([Changed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#changed))
- [ ] **MCP tool names use underscores.** `workflow_get-version` is
  `workflow_get_version` and `workflow_publish-events` is
  `workflow_publish_events`; rename them in auto-approve and allow lists,
  an MCP Client Tool's Tools to expose or hide, and prompts.
  ([Changed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#changed))
- [ ] **The MCP server no longer offers `auth_login`**, and `auth_logout`
  and `skills_install` need `confirm: true`. Store a token with
  `kilasflow auth login` in a terminal or start the server with
  `KILASFLOW_TOKEN`. ([Security](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#security))
- [ ] **An MCP request without an id runs nothing.** It is a JSON-RPC
  notification, now acknowledged with `202`; a client must send an id with
  `tools/call`. ([Fixed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#fixed))

**Embedding hosts and API callers**

- [ ] **Embed sessions and workflow-bound keys are held to their
  workflow.** Retry, cancel and delete act only on the workflow's own runs
  (`404` for a sub-workflow run it started); node option lists answer only
  for that workflow (`403` otherwise); `settings.errorWorkflow` is held to
  the session's confinement, with the error workflow the published revision
  names granted at mint. Use the tenant key for anything wider.
  ([Security](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#security))
- [ ] **Scoped keys and embed sessions no longer read a wait's resume links.**
  `GET /executions/{id}` leaves out `resumeUrl` and `approvalUrl` for them. Read
  them with the tenant's own key. ([Security](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#security))
- [ ] **Data table writes are stricter.** A number column refuses `NaN` and
  infinities, and a CSV import writes all its rows or none (`422` naming the
  line). `GET /datastores/{id}/rows` reads one filter for each repeated
  `columnName`, `condition` and `value`; 0.1.0 split each of them at commas and
  ignored repeats, so a caller that sends `columnName=a,b` must now repeat them.
  Check callers that relied on either. ([Fixed](https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md#fixed))

### If you already use API endpoints

0.1.0 has no API endpoints. If you built some on a version between 0.1.0 and
0.2.0, look for callers that already send an `Idempotency-Key` with a `POST`,
`PUT`, `PATCH` or `DELETE`. The header used to do nothing. Now
[the endpoint acts on it](/concepts/api-endpoints/#idempotent-requests):

- A repeated request gets the first answer and does not run again. That goes for
  a failure the workflow answered and for a run that was cancelled too.
- A caller that sends the same key with every request gets a `409` from the second
  different request on.
- A key with a space, or over 255 characters, gets a `422`.
- The request goes through the queue, so it takes a little longer.

To leave the header to the workflow as before, set *Idempotency Key* to **Ignore**
under the node's *Options*. Answers take
[disk space](/operate/configuration-reference/#idempotencyretention).

### Embedding hosts and the SDK

- **`@kilaslab/flow-sdk` 0.2.0** has no breaking entry since 0.1.0: every
  entry in [`sdk/CHANGELOG.md`](https://github.com/kilaslab/kilas-flow/blob/main/sdk/CHANGELOG.md)
  added since `sdk-v0.1.0` is additive or a fix. The fixes a host may
  notice: a datastore session's `embedUrl` is `/embed/datastores/{id}`
  instead of empty, and `mountWorkflowEditor` and `mountExecutions` refuse a
  datastore or workspace session.
- **The embed protocol stays at version 2**, and embed tokens minted before
  the upgrade still verify, so the server can be upgraded before the host
  page. The server-side changes a host sees are in the checklist above:
  credential updates, embed confinement and data table writes.
- **`@kilaslab/flow-react`, `@kilaslab/flow-vue` and `@kilaslab/flow-svelte`**
  have their first release at 0.2.0; see [`sdk-react/CHANGELOG.md`](https://github.com/kilaslab/kilas-flow/blob/main/sdk-react/CHANGELOG.md),
  [`sdk-vue/CHANGELOG.md`](https://github.com/kilaslab/kilas-flow/blob/main/sdk-vue/CHANGELOG.md),
  [`sdk-svelte/CHANGELOG.md`](https://github.com/kilaslab/kilas-flow/blob/main/sdk-svelte/CHANGELOG.md)
  and [the React, Vue and Svelte components](/guides/embedding/#4-mount-the-editor-watch-the-run).
  Each names the `@kilaslab/flow-sdk` range it was tested against in
  `peerDependencies`.
- Pin the image and the SDK at the same version, as
  [Deploy for SaaS](/operate/deploy-for-saas/) says.

### Versions and tags

| Tag | Publishes |
| --- | --- |
| `v0.2.0` | the image `ghcr.io/kilaslab/kilasflow:v0.2.0` |
| `sdk-v0.2.0` | `@kilaslab/flow-sdk` 0.2.0 |
| `flow-react-v0.2.0` | `@kilaslab/flow-react` 0.2.0 |
| `flow-vue-v0.2.0` | `@kilaslab/flow-vue` 0.2.0 |
| `flow-svelte-v0.2.0` | `@kilaslab/flow-svelte` 0.2.0 |

Each tag publishes one artefact through `.github/workflows/release.yml`; the
order and pre-flight are under "Releasing" in
[`CONTRIBUTING.md`](https://github.com/kilaslab/kilas-flow/blob/main/CONTRIBUTING.md#releasing).
