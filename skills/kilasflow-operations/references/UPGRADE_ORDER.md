# Backups, upgrades, and the order they run in

This is the depth behind the operations skill: what a boot actually does, in
which order, what "ready" is really reporting, how each driver is backed up and
restored, how to upgrade without guessing, and the order the tenant deletion
runs in. It describes what the server does at boot, in its migration runner, its
per-datastore pass and fleet status, its readiness probes and its tenant
deletion, and the SQL migrations it ships for each driver.

## What a boot does, in order

1. **Configuration and database.** The process exits if it cannot reach the
   database, so a failed migration is a container that does not start rather
   than a server running against the wrong schema. A Compose stack orders on the
   database healthcheck for exactly this reason.
2. **SQL migrations.** Versioned SQL files, one set per driver, each
   with an up and a down, applied by a runner that
   records what it applied in a `schema_migrations` table it creates itself. A
   rollback is expressible through the down files, but no command runs them and
   there is no release-to-release compatibility policy: the backup is the way back.
3. **The per-datastore pass.** This is separate from the SQL migrations and is
   the part that surprises people: it versions the tables KilasFlow creates *for
   a tenant*. Each datastore's catalogue row carries a `schema_version`, and
   the server ships the steps that move a datastore from one version to
   the next.
   - One **transaction per step per datastore**, with the version stamp in the
     same transaction. A kill therefore leaves each datastore fully at its old
     version or fully at its new one, and the next boot resumes from there.
   - Every process role runs the pass, and two processes booting together apply
     each step once: the runner re-reads the catalogue row inside the step's
     transaction (`SELECT ... FOR UPDATE` on PostgreSQL). SQLite takes no row
     lock — the driver discards it — but a SQLite install is single-process by
     construction and runs on a one-connection pool, so the re-read is safe.
   - The listener does not open until the first pass ends.
   - After boot the pass repeats every 30 seconds, which is what clears a
     datastore an older peer created behind during a rolling deploy, without a
     restart.
   - Three refusals stop the boot: a step failure, a datastore **behind** the
     build with no step to reach it, and a datastore **ahead** of the build (a
     newer binary migrated it). Each names the datastore and both versions.
4. **The listener.** Only now does the API answer.

## What readiness reports

`kilasflow ready` (`get-ready`, `GET /api/v1/ready`) is the probe a load
balancer should use, and `kilasflow health` (`get-health`, `GET /api/v1/health`)
is the one it must not: liveness touches no dependency, so it stays `200`
through a database outage. Neither probe answers before the listener opens, so
give a container that upgrades a large database time for its first start: a
restart in the middle begins the running migration again.

Readiness answers `503` — exit code 6 in the CLI — in three states: the database
is unreachable, the fleet status cannot be read, or a datastore is **behind**.
Only the last carries a `datastores` block, and that same block is on the `200`
body as well, so a monitor reads the spread from a field rather than parsing
problem text:

| Field | Meaning |
| --- | --- |
| `schemaVersion` | the datastore schema version this build serves |
| `spread` | datastores per schema version, keyed by version |
| `behind` | datastores below the served version: a migration is outstanding |
| `ahead` | datastores above it: a newer build migrated them and this build refuses them |

A datastore **ahead** is reported but does not fail readiness, precisely so the
old replicas keep answering ready during a rolling upgrade while they refuse the
datastores the newer build migrated. `/ready` is public and the block therefore
discloses the installation's datastore count to anyone who can reach the port.

## Roles

One binary, three shapes via `--role`: `both` (the default) runs API, workers and
scheduler; `api` serves the API and the scheduler with no workers; `worker` runs
workers alone. Each process identifies itself as
`kilasflow-<host>-<pid>-<random>` in `lease_owner` and the logs (override with
`--worker-id`). The scheduler stays single by role, and several `api`/`both`
processes stay safe because the due claim advances `next_run_at` in the same
transaction that reads it.

Two things break it:

- **SQLite.** One writer, no `LISTEN`/`NOTIFY`, one file. Never point two
  processes at the same SQLite database, and a split role is refused at startup.
  Multi-worker topologies require PostgreSQL.
- **Clock skew.** Leases compare wall clocks across processes, so a worker whose
  clock runs ahead reclaims executions that are still running; persistence stays
  at-most-once, but a graph's side effects happen twice. Run NTP everywhere.
  A lease lasts a minute and is renewed every 20 seconds for as long as its run
  goes on, so 40 seconds ahead is enough. A process logs a warning at the start
  when its clock is 10 seconds away from the database's.

## Backup and restore

These run on the server's own machine with the server's own settings, like
`-reset-password`. No API operation does it: a backup holds every tenant.

```sh
(umask 077 && docker compose run --rm -T kilasflow -backup - > backup.tar.gz)
docker compose run --rm -T kilasflow -check-backup - < backup.tar.gz
docker compose stop kilasflow
docker compose run --rm -T kilasflow -restore - -replace < backup.tar.gz
docker compose start kilasflow
```

- `-backup` takes the database as it is at one moment and the files of `binary.root`,
  `sql.sqlite_root`, `files.root`, `commands.root` and the coding agents' folders, while the
  server runs, on both drivers. It applies no migration, so a new build can back up the
  database of an old one.
- The encryption key is not in it. `-check-backup` and `-restore` refuse a backup whose
  credentials the configured key does not open. `-backup` needs the key
  too, and refuses one that opens none of them. With the key lost for good, `-lost-key` lets a
  backup or a restore go on, and each credential has to be deleted and made again.
- `-restore` refuses a server that holds data, unless you add `-replace`. Ask the person before you
  do. It also refuses while any process still uses the database, and replaces nothing until it has
  read the whole file. What was there stays beside it: `*.before-restore-<time>`, and the schema
  `before_restore_<time>` on PostgreSQL. Tell the person where it is, and never delete it yourself.
- A backup goes back into the same driver and the same `database.table_prefix`, and into the same
  or a newer schema version.
- On SQLite the server copies the database before it applies migrations, to
  `<database>.before-upgrade-<old schema version>`. `-restore` takes that file too.

## Is there a newer version

`kilasflow updates check` (`check-updates`) has the server ask GitHub for the newest release and for
published security faults of the version it runs, and installs nothing. `kilasflow updates`
(`get-updates`) gives the last answer and asks nobody. Both are for the server's own workspace and
the operator's key. The server looks by itself, once a day, only with `updates.check: true`. A fault
in `faults` is a reason to tell the person at once: its `fixedIn` is the version to go to.

## Upgrade order

1. **Back up first**, per the driver above. There is no release-to-release
   compatibility promise yet; the backup is the rollback plan.
2. **Check the data path is writable** by the container user when it is a bind
   mount. An upgrade that cannot write its data directory fails exactly like a
   fresh install that cannot.
3. **Start the new build and watch the first boot.** It applies pending SQL
   migrations and then the per-datastore pass; the listener opens only when both
   succeed, and either failure stops the container rather than degrading it.
4. **Check readiness before sending traffic**, then read the `datastores` block
   to see the spread the instance reports.
5. **Know what the build cannot serve.** Every process role that boots must carry
   what the catalogue needs: the `kilasflow.code` node wants a Go toolchain and
   `code.go_binary`/`PATH` pointed at it, the opt-in JavaScript sidecar wants
   Node 24 plus the operator's community packages beside the binary. A node the
   deployment cannot run is reported as unavailable in the catalogue rather than
   failing at execution time, so an upgrade that drops a runtime shows up as a
   catalogue entry, not as a broken run.

## One upgrade that changes an address

A database populated by a build that predates webhook routes can hold webhook
bindings with no route, and a webhook is only ever matched by its route, never by
its path label. The `webhook_route_backfill` migration gives each such binding a
minted route on the first boot (the log line is `applied migration` with that
name), so the address changes from `/webhook/<label>` to `/webhook/<route>`.
Bindings that already have a route are not touched.

Read the new address with the `list-workflow-webhooks` operation
(`GET /workflows/{id}/webhooks`,
`kilasflow workflow webhooks <workflowId>`), and activate again any workflow
whose trigger registers its own address with the sender (Telegram, WAHA) so the
sender learns it.

## Switching drivers is not an upgrade

There is no migration between SQLite and PostgreSQL or back: the new side comes
up empty, and anything worth keeping has to be exported through the API first.

## Offboarding a tenant: the order the deletion runs in

`delete-tenant` (`DELETE /api/v1/tenants/{id}`, `kilasflow tenant delete
<tenantId> --yes`) removes the customer and everything KilasFlow holds for
it. It is irreversible, has no export-before-delete and no soft delete, and it
runs on the operator credential alone — any other principal, including the
customer's own valid key, gets `403` and cannot learn from the answer whether the
tenant exists. A deletion that fails still leaves the tenant locked out; that is
the safe direction.

The order of the deletion is forced by foreign keys, by in-flight
triggers and by the fact that a filesystem has no transaction to join:

| Step | Empties | Why there |
| --- | --- | --- |
| `lock-out` | `api_keys`, `users` (an update) | the tenant cannot write while its rows go |
| `stop-triggers` | — | remote registrations are unregistered while their credentials still exist |
| `triggers` | `poll_cursors`, `schedules`, `host_event_deliveries`, `host_event_subscriptions`, `tool_bindings`, `rate_limit_buckets`, `webhook_deliveries`, `webhook_routes`, `webhook_bindings`, `endpoint_handles`, `endpoint_keys`, `endpoint_requests` | intake closes before the definitions go |
| `binaries` | — | the payload directory precedes the rows that name its payloads |
| `files` | — | the tenant's folder under `files.root` (Read/Write Files from Disk), so a recreated tenant with the same id starts empty; skipped without `files.root`. The tenant's coding agents are ended and their folders deleted here too |
| `runs` | `execution_node_runs`, `execution_waits`, `execution_plans`, `execution_custom_data`, `executions`, `idempotency_keys` | waits are deleted before executions (`RESTRICT`) |
| `definitions` | `secret_bindings`, `variables`, `credentials`, `credential_events`, `workflow_versions`, `workflow_publish_events`, `workflow_static_data`, `dedupe_keys`, `dedupe_marks`, `workflow_tags`, `workflow_metadata`, `chat_memory_messages`, `endpoint_answers`, `workflows`, `outbound_events`, `usage_days`, `usage_day_shares`, `usage_model_days` | versions before workflows (`RESTRICT`). The usage ledger goes too: read `kilasflow tenant usage <tenantId>` first if the tenant still has to be billed |
| `sessions` | — | the process's in-memory agent sessions, best effort; only with `ai.memory_store: memory` |
| `datastores` | `datastore_import_jobs`, `datastore_columns`, `datastores` | catalogue rows and their physical tables together |
| `vectors` | the four `vector_documents_*` tables, `vector_store_documents`, `vector_collections` | each is guarded: SQLite, or PostgreSQL without the `vector` extension, has no `vector_documents_*` table; `vector_store_documents` holds a SQLite install's vector documents |
| `identity` | `api_keys`, `oauth_tokens`, `oauth_grants`, `users`, `tenants` | forced by `RESTRICT`; the tenant row goes last |

One transaction **per step**, not one for the whole deletion, because
`DROP TABLE` takes exclusive locks and a single transaction would hold them
across every other tenant's reads. Binaries and in-memory state cannot join a
transaction at all, which is why the deletion is safe to repeat rather than
atomic.

Retry semantics: repeat the request until it converges. A failed step answers
`500` with a problem naming the step and saying the request can be repeated;
steps after it are not attempted. An unknown id answers `200` with zero counts,
deliberately, so a stale embed session's leftovers are cleaned up too.
`tenantRemoved: false` with every count at zero is the confirmation that nothing
is left. The deletion is detached from the request context, so a client timeout
is not a stopped deletion — send it again.

What it cannot reach, and what an operator must handle beside it: backups, WAL
archives and replicas; logs; embed sessions already issued (they keep their
scopes until they expire — 15 minutes by default, 30 at most); secrets in an
external secret manager (only the binding rows go); registrations
`stop-triggers` could not remove; triggers owned by another replica; agent memory
in other processes (`ai.memory_store: memory` only) or in the tenant's own
PostgreSQL or Redis; payloads on another host's local disk when `binary.root` is
not shared; and a worker still executing a run, which can recreate a payload
directory until its next database write fails.
