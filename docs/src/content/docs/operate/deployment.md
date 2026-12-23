---
title: Deployment
description: Three ways to run KilasFlow for real, and what each one gives up.
sidebar:
  order: 1
---

KilasFlow runs as one container. `make docker` builds the image, which is
distroless and runs as a user that isn't root.

- **Start with one container and SQLite.** The data is one file, so there is no
  database to run.
- **Move to PostgreSQL** when you need more than one process. SQLite allows only
  one.
- **Add worker processes** on the same PostgreSQL database to run more workflows
  at once.

The settings, and what each setup gives up, are below. If KilasFlow will run
beside your own product, read [Deploy for a SaaS](/operate/deploy-for-saas/) as
well.

## Single container with SQLite

The default. The database is a file at `/app/data/kilasflow.db` inside the
container, on a declared `VOLUME`, created with its parent directories on
first boot:

```sh
mkdir data
chmod 777 data
make docker
docker run -d --name kilasflow -p 127.0.0.1:8080:8080 \
  -e KILASFLOW_SERVER_PUBLISHED_ON=127.0.0.1:8080 \
  -v ./data:/app/data kilasflow:latest
```

Open **http://localhost:8080** and create the owner account. The `PUBLISHED_ON`
variable tells the server how its port is published, which it cannot see itself.
Leave it out, or wait longer than an hour, and creating the owner takes the setup
code from `docker logs kilasflow`; [Installation](/start/install/#on-a-server) has the rest about proxies
and other computers.

`kilasflow:latest` is the tag `make docker` writes next to the versioned one, so
this runs the code in your checkout. To run a release, skip `make docker` and use
`ghcr.io/kilaslab/kilasflow:vX.Y.Z` with a version from the
[tags page](https://github.com/kilaslab/kilas-flow/tags) in place of
`kilasflow:latest`; see [Running a release](/start/install/#running-a-release).

The `chmod` is load-bearing rather than ceremonial: the process runs as
`nonroot`, so a bind mount owned by root with default permissions is a
database the server cannot write to. `scripts/smoke-docker.sh` proves exactly
this shape: non-root image, bind mount, health, OpenAPI document, SPA fallback,
and the database file appearing on the host.

Give the container a memory limit (`--memory`, or `resources.limits` in
Kubernetes) and the server keeps itself to 70 per cent of it where it can,
leaving the rest to JavaScript workers and the system. A run that needs more
still gets it. Set `GOMEMLIMIT` to choose the number yourself, for instance
where Code nodes hold a lot of data: what their workers may take is set by
[`code.javascript_max_concurrent`](/operate/configuration-reference/#codejavascript_max_concurrent)
and [`code.javascript_heap_ceiling_mb`](/operate/configuration-reference/#codejavascript_heap_ceiling_mb).

What it gives up: SQLite tolerates a single writer, so everything that writes
shares one connection and every execution worker serialises on it. Reading has
connections of its own and does not wait for that. One process, one
file, no replication. Backups are file copies; see
[Backups and upgrades](/operate/upgrades/).

## Container with external PostgreSQL

The Compose overlay `compose.postgres.yaml` is the working description:

```sh
docker compose -f compose.yaml -f compose.build.yaml -f compose.postgres.yaml up -d --build
```

This builds the code in your checkout. To run a release, name its image in `.env`
as [Running a release](/start/install/#running-a-release) shows, and leave out
`compose.build.yaml` and `--build`.

It sets `KILASFLOW_DATABASE_DRIVER=postgres` and the DSN from
`KILASFLOW_POSTGRES_USER/PASSWORD/DB` (defaulting to `kilasflow` throughout). It
waits on the database healthcheck before starting the app. KilasFlow applies its
migrations at boot and exits if it cannot reach the database, so losing that
race is a container that dies and restarts until PostgreSQL is ready. The stack
also keeps the database port off the host, since nothing outside the stack needs
it. `scripts/smoke-postgres.sh` proves this stack end to end.

Two facts that surprise operators coming from the SQLite default:

- **Switching backends does not move data.** The schema is created fresh from
  `migrations/postgres` and the stack comes up empty. Decide before the first
  run, or export what matters first.
- **The pool follows the workers.** With `max_open_conns` unset the pool
  derives from `execution.max_concurrent` plus headroom for the scheduler, the
  sweepers, the webhook receiver and the API (clamped to 4–50, idle matching
  open). Raising the worker count raises the pool with it; setting either key
  takes it over. SQLite always reports one, the connection that writes, because the single-writer pin and
  the WAL pragma set are a pair and a configuration claiming otherwise would
  send an operator hunting the wrong thing.

Queue wakeups over `LISTEN`/`NOTIFY` and claim granularity over
`FOR UPDATE SKIP LOCKED` are built into the PostgreSQL tier, as is the guard
that refuses a workflow credential naming the installation's own database (see
[Security](/operate/security/)). What is written here is what the tier does
today.

## Multiple workers against one PostgreSQL database

Throughput scales by running more processes against the same database, not a
bigger machine. Point two (or more) processes at the same PostgreSQL DSN and
each runs its own worker pool over the same durable queue: every claim stamps
a fenced lease owner, so of any number of workers racing for one execution
exactly one wins, and every later write carries that fencing token. A worker
whose lease was reclaimed cannot write over its successor.

### Roles

One binary, three shapes via `--role` (default `both`, today's behaviour):

- `both` runs the API, the workers and the scheduler in one process.
- `api` serves the API and the scheduler with no workers.
- `worker` (or `workers`) runs workers with no API and no scheduler.

A process that is `both` starts the run of a webhook or an API endpoint itself when
it has a place free. Behind an `api` process every run passes the queue, which
takes longer for each request and keeps the runs away from the process that
answers. If your endpoints must answer quickly, run `both` processes behind the
load balancer.

A split deployment is one `api` process beside N `worker` processes. The
scheduler stays single by role, since workers never run it. Several `api`/`both`
processes stay safe anyway: the due claim advances `next_run_at` inside the same
transaction that reads it, so one due time still queues exactly one execution.
The triggers that read a [message queue](/guides/message-queues/#several-servers-and-limits)
run where the scheduler does, each on one of these processes at a time. A
split role on the SQLite driver is refused at startup: SQLite holds one writer,
no `LISTEN`/`NOTIFY` and one file, so two processes on it are a corruption story
rather than a scaling story.

These behaviours make it work:

- **Distinct worker identities.** Each process identifies itself as
  `kilasflow-<host>-<pid>-<random>` in `lease_owner` and the logs, so two
  containers never share an identity even when both start at pid 1.
  `--worker-id` overrides the default when an operator wants stable names.
- **Push wake with a poll fallback.** Queuing an execution notifies every
  listening process over PostgreSQL `LISTEN`/`NOTIFY`, so an idle worker in
  another process picks work up in milliseconds rather than at its next
  look at the queue. A process with idle workers still looks every 25 to 100 ms:
  a dropped notification costs latency, never a
  stuck execution.
- **Live events fan out.** A worker publishes node progress into its own
  broker and relays the event's identifiers (tenant, execution, node, sequence,
  type, status, but never the node's output, which would exceed the ~8000-byte
  NOTIFY cap) to every API process, which republishes them into its own broker.
  A browser connected to the API process sees the run live; the durable trace
  behind `GET` stays complete whether or not a notice lands.
- **Cancel interrupts the holder.** `Cancel` persists `cancelling` in the
  row and notifies the process holding the lease, which stops its run between
  nodes. The runner checks the request before scheduling each node, and the
  holder polls the row on its tick even when the notice is dropped. A node that
  ignores its context still finishes its current attempt; the next node never
  starts, and the terminal write records `cancelled` with the lease released.
- **Shutdown drains, `kill -9` is reclaimed.** `SIGTERM` stops workers
  claiming new work at once, so a queued execution stays queued for another
  process. A run already executing keeps going: one that finishes inside
  `server.shutdown_timeout` (less a settle margin of the smaller of 2 s and a
  quarter of it) settles normally; one still running when that window closes
  is interrupted and written as cancelled with its lease released, so
  nothing is left running with a lease held. Size the orchestrator's
  termination grace period above `server.shutdown_timeout`: Docker's default
  is 10 s and Kubernetes' is 30 s, so `compose.yaml` sets
  `stop_grace_period: 20s` for the default 15 s window.
  A process that dies without settling (`kill -9`, power loss)
  leaves the lease held until it expires, and then another worker reclaims the
  execution and runs it, with the partial trace cleared and the dead worker's
  writes fenced out.
- **A held webhook is answered before the process exits.** At the signal
  the HTTP server releases every open request, event streams included,
  except a webhook whose caller waits for the workflow's answer. That one
  keeps waiting for its run, inside `server.shutdown_timeout` less a
  margin of a quarter of the window (at most one second), and answers with
  the run's result or, when the window runs out first or the shutdown
  interrupted the run, a `503`. It never answers an empty `200`. A process
  that also runs the workers interrupts its own in-flight runs at the
  signal (above), so the run's own answer reaches a held caller mainly when
  a separate worker process runs it.

What breaks it:

- **Clock skew.** Leases compare wall clocks across processes: a worker
  whose clock runs ahead of the others by two thirds of a lease (twice
  `execution.default_timeout`, 30 seconds at least, renewed every third of
  that) considers their leases expired and reclaims executions that are still
  running. Persistence stays at-most-once (fencing), but the graph's side
  effects (HTTP calls, sent messages) happen twice. Run NTP on every worker,
  and give them all the same `execution.default_timeout`: a worker judges the
  others' leases by the length of its own. A clock that *jumps* ahead is another matter and is taken care of: when a
  laptop wakes, a paused virtual machine resumes or NTP makes a large
  correction, a process judges leases by the clock as it was for one lease
  longer, so the workers that are alive have time to renew. A process that was
  itself paused renews the leases of its own runs before it claims anything;
  if it was paused for longer than its leases had left, another worker has taken them over
  in the meantime, as it would for a process that died.
- **SQLite.** One writer, no `LISTEN`/`NOTIFY`, one file: never point two
  processes at the same SQLite database. Multi-worker topologies require
  the PostgreSQL driver.
- **`ai.memory_store: memory`.** Simple Memory's conversations are then
  kept in each process alone, so consecutive turns of one chat that run on
  different workers see different histories, and a restart forgets them.
  The default, `database`, keeps them in the shared database, at most
  `ai.max_memory_messages_per_tenant` messages per tenant; an `api` or
  `worker` process started with `memory` logs a warning saying so.

## Shared customer database with the `kflow_` prefix

The topology the white-label operator most wants: KilasFlow's tables live
alongside the host application's in one PostgreSQL database, distinguished by
a table prefix. This is supported as a naming convention today and must be
understood as exactly that: **a table prefix is a naming convention, not an
isolation boundary**. It stops table-name collisions. What it does not stop is
the *host application* reading `credentials`, `workflows` and every execution
payload: both live in one database, and no prefix changes what the other
client's role may read. KilasFlow does guard its own side: a
`kilasflow.postgres` node whose credential names the installation's own host,
port and database is refused before it dials, prefix or no prefix, and SQL
targets are held to the instance egress policy like HTTP ones (see
[Security](/operate/security/)).

The only deployment that genuinely isolates KilasFlow from its host database
is a dedicated schema owned by a role with no rights outside it, with
`search_path` set on the KilasFlow connection. A guard inside the process
stops KilasFlow's own SQL nodes and nothing else; only database privileges
stop everything else. The schema, role and DSN recipe, and the SaaS topology
around it, are on [Deploy for SaaS](/operate/deploy-for-saas/).

## Logs and stored history

The server logs to standard output, as text by default. The Docker image sets
`log.format: json`, which is the format to use anywhere a collector reads the log.
Every finished execution leaves one line with its status, workflow and failing
node; `log.execution_level: warn` keeps only the failed ones.

Runs and revisions are kept forever until you set a limit, so a busy install's
database grows with every run:

- [`execution.retention`](/operate/configuration-reference/#executionretention)
  deletes a run, its trace and its files once it has been finished for that long,
  such as `720h`.
- [`history.retention`](/operate/configuration-reference/#historyretention) and
  [`history.max_versions`](/operate/configuration-reference/#historymax_versions)
  bound the revisions kept of each workflow. The active one, the newest one
  and those a stored run used always stay.

## Health endpoints

Two endpoints for a load balancer or orchestrator, and the distinction is
deliberate:

- `GET /api/v1/health` is liveness. It answers `200` for as long as the
  process is serving and touches no dependency, so a database outage does not
  get the process killed and restarted into the same outage.
- `GET /api/v1/ready` is readiness. It answers `503` when the database is
  unreachable, and also while a datastore migration is outstanding, which means
  a datastore is below the schema version this build serves. Its `datastores`
  block reports the schema-version spread as counts and versions only, and it is
  served on the `200` body beside `status` and `database` and on the `503` a
  migration in flight answers, so a monitor reads the spread from a field rather
  than parsing `detail`. A `503` for an unreachable database carries no block:
  it cannot read the catalogue. Note that `/ready` is public: the block
  therefore discloses the installation's total datastore count to anyone who can
  reach the port.

For the series an operator alerts on (queue depth, claim latency, execution
outcomes by trigger, webhook outcomes, per-node-type durations), see
[Metrics](/operate/metrics/), the opt-in Prometheus endpoint served on its own
listener, never on this API.

The [Coding Agent](/guides/coding-agent/) node runs its agents in a container of
their own, which the overlay `compose.agent-runner.yaml` adds to this stack.

The opt-in JavaScript sidecar needs Node 24 in the image and the operator's
community packages installed beside the binary: the catalogue is read from
them at boot, so **every** process role that boots with `sidecar.enabled`
must carry both. See [JavaScript sidecar](/operate/javascript-sidecar/).

The Code (JavaScript) node needs nothing in the image: its engine is linked into
the binary. (`code.javascript_engine: node` runs it on a Node.js you install
instead, for speed, and the server then boots only where the kernel lets it
confine a worker fully; see
[the Node.js engine](/guides/code-javascript/#the-nodejs-engine).) It runs each script in a worker process the server starts from its
own executable, so `ps` shows the kilasflow binary more than once, and a
process that runs workflows needs room for them. Budget up to
`code.javascript_max_concurrent` workers (one per CPU by default) on top of the
server, each idling at a few tens of MiB and allowed a live heap up to
`code.javascript_heap_ceiling_mb` (1 GiB by default) while it runs. On Linux a
worker tells the kernel to kill it first when memory runs out, so an undersized
container loses a script rather than the server. See
[safety boundaries](/concepts/safety-boundaries/#worker-processes), and
[Code (JavaScript)](/guides/code-javascript/#limits-and-configuration) for every
key that bounds the workers.

On Linux each worker is also confined as far as the kernel grants it, with user,
PID, network and IPC namespaces of its own, and landlock. The server logs once
which layers it got. Docker's default seccomp profile refuses user namespaces,
so in a plain `docker run` the workers get landlock but not the namespaces; a
seccomp profile that allows `clone` with `CLONE_NEWUSER` gives them both.
Without the namespaces, a worker runs as the server's user: code that escaped
the engine could change the server's resource limits on any kernel, and signal
it on kernels before Linux 6.12. Allow user namespaces, or, on a server running
as root, run every worker as a user of its own with `code.javascript_worker_uid`
and `code.javascript_worker_gid` (not the server's user, and able to execute the
kilasflow binary; the server refuses to boot when it cannot start a worker as
that user). See [what confines a
worker](/concepts/safety-boundaries/#what-confines-a-worker). Note that the
`Code` node needs a Go toolchain at run time to compile source it has not seen
before, and the distroless image does not have one. The server reports the node
as unavailable through the node catalogue rather than failing at execution time,
and the message names what to provide: mount a toolchain and set
`code.go_binary` (`KILASFLOW_CODE_GO_BINARY`) to its `go` binary, or put its
`bin` directory on the process's `PATH`. Nothing else is needed: the build runs
with the network disabled against the standard library only.

`code.cache_dir` (default `./data/codecache`, inside the data volume) is where a
compiled artifact and wazero's translation of it are kept, so a restart reuses
them instead of rebuilding; `code.cache_max_bytes` bounds that directory (default
2 GiB, `0` unbounded). Those files are native machine code the server executes,
so the directory must stay writable only by the kilasflow user. An empty
`code.cache_dir` keeps every cache in memory, which is what a deployment with no
writable volume should use.
