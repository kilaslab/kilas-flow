---
title: Deployment
description: Run KilasFlow as one container with SQLite, with PostgreSQL, or as several processes.
sidebar:
  order: 1
---

KilasFlow runs as one container. Start with SQLite, and move to PostgreSQL when you
need more than one process.

| Setup | Use it when | What it gives up |
| --- | --- | --- |
| [One container, SQLite](#one-container-with-sqlite) | One server is enough | One process and one writer at a time, no replication |
| [One container, PostgreSQL](#one-container-with-postgresql) | You already run PostgreSQL, or expect to grow | A database to look after |
| [Several processes, PostgreSQL](#several-processes) | You need more runs at once, or no single point of failure | More to keep in step: versions, clocks, files |

If KilasFlow runs beside your own product, read [Deploy for a
SaaS](/operate/deploy-for-saas/) too.

## One container with SQLite

[Installation](/start/install/) does this with Docker Compose. Without Compose, build
the image and run it:

```sh
mkdir data
chmod 777 data
make docker
docker run -d --name kilasflow -p 127.0.0.1:8080:8080 \
  -e KILASFLOW_SERVER_PUBLISHED_ON=127.0.0.1:8080 \
  -v ./data:/app/data kilasflow:latest
```

Open **http://localhost:8080** and create the owner account. If the page asks for a
setup code, it is in `docker logs kilasflow`.

- `chmod` is needed because the container runs as a user that isn't root. That user has
  to be able to write the directory.
- `KILASFLOW_SERVER_PUBLISHED_ON` tells the server how its port is published. Without it,
  creating the owner always takes the setup code.
- `kilasflow:latest` is the code in your checkout. To run a release, skip `make docker`
  and name `ghcr.io/kilaslab/kilasflow:vX.Y.Z`, with a version from the [tags
  page](https://github.com/kilaslab/kilas-flow/tags).

The database is the file `/app/data/kilasflow.db`.

## One container with PostgreSQL

```sh
docker compose -f compose.yaml -f compose.build.yaml -f compose.postgres.yaml up -d --build
```

This builds your checkout and starts a PostgreSQL container beside it. To run a
[release](/start/install/#running-a-release), leave out `compose.build.yaml` and `--build`. The database's
name, user and password come from `KILASFLOW_POSTGRES_DB`, `KILASFLOW_POSTGRES_USER` and
`KILASFLOW_POSTGRES_PASSWORD`, which are all `kilasflow` until you set them.

To use a PostgreSQL server you already have, set these on the container instead:

```sh
KILASFLOW_DATABASE_DRIVER=postgres
KILASFLOW_DATABASE_DSN='postgres://kilasflow:change-me@db.internal:5432/kilasflow?sslmode=require'
```

[Vector search](/guides/vector-search/) needs [an extension](/start/install/#postgresql-requirements) in
that database.

KilasFlow creates its tables when it starts, and exits if it cannot reach the database.
Changing from SQLite to PostgreSQL does not move your data: the new database starts
empty.

## Several processes

Point more processes at the same PostgreSQL database to run more workflows at once.
They share one queue, and each run goes to one worker.

### Roles

Every process runs the same image. `--role` says what it does:

| `--role` | API and editor | Scheduler | Workers |
| --- | :---: | :---: | :---: |
| `both` (default) | yes | yes | yes |
| `api` | yes | yes | no |
| `worker` | no | no | yes |

The usual split is one `api` process and several `worker` processes. If your [API
endpoints](/concepts/api-endpoints/) must answer quickly, run several `both` processes
behind a load balancer instead. A `both` process can run a request itself, while an `api`
process always hands it to the queue.

[Roles and sizing](/operate/deploy-for-saas/#roles-and-sizing) says how many database
connections each process takes.

### What every process needs

- **PostgreSQL.** SQLite takes one process. A split role on SQLite is refused at startup.
  Processes tell each other about new runs with `LISTEN`. Behind a pooler in transaction mode that
  does not work, and a run queued by an `api` process waits up to 250 ms.
- **The same clock.** Run NTP on every machine. A worker whose clock is 40 seconds ahead of
  the others takes over runs that are still going, and their HTTP calls and messages
  happen twice. The log warns at the start when a clock is 10 seconds away from the
  database's.
- **The same keys and the same files.** Give them the same `KILASFLOW_` variables, and one
  [shared volume](/operate/deploy-for-saas/#shared-files) for `binary.root`.
- **`ai.memory_store: database`**, which is the default. With `memory`, each process
  keeps its own agent conversations and a restart forgets them.

A worker is called `kilasflow-<host>-<pid>-<random>` in the logs. `--worker-id` sets a
name of your own.

### Stopping a process

On `SIGTERM` a process takes no new runs. Runs in progress have until
[`server.shutdown_timeout`](/operate/configuration-reference/#servershutdown_timeout)
(15 seconds) to finish, less up to 2 seconds for writing the result.

After that, a run that changed nothing and sent nothing goes back to the queue, and another server
or the next start runs it from its first step. A run that may have changed something is cancelled.
Every HTTP Request, app or AI model step counts as that, a `GET` too. A run whose caller still waits
for a webhook's answer is cancelled as well, and the caller gets a `503`.

Set your orchestrator's grace period at least 5 seconds above that timeout, because the server then
writes the [request log](/concepts/api-endpoints/#monitoring) for up to 4 seconds. Docker's default of 10 seconds
is too short, so `compose.yaml` sets `stop_grace_period: 20s`. Kubernetes waits 30
seconds.

If a process is killed, another worker starts its [saved](/concepts/execution-model/#when-a-run-is-saved) runs again from the first step, or
from the wait they had come through, within about a minute. That is how long a lease
lasts: a worker renews it every 20 seconds while its run goes on.

A run that ends while the database is away or has no disk space left is stored as soon as that
works again. It is repeated only if its process stops before then, or if that process alone lost
the database and another worker took the run over. If other writes work and only that run's data
is refused, for five minutes or because of the data itself, the run fails and says why.

Runs that were cut off twice make their third and last attempt one after another, so that
the one that brings the server down is found out and the others get through. The next
one starts when the last has ended, or after five minutes.

## Sharing a database with your app

Give KilasFlow a schema and a role of its own, as [Deploy for a
SaaS](/operate/deploy-for-saas/#a-schema-of-its-own) shows. A table prefix only prevents
name collisions. It does not stop your app's database user from reading KilasFlow's
credentials and runs.

## Memory

Give the container a memory limit, with `--memory` or Kubernetes' `resources.limits`.
The server keeps itself to 70% of it, and to less while scripts need the room. Set
`GOMEMLIMIT` to choose the number yourself.

From 1 GiB on, it uses up to a quarter of the container to work faster. `GOGC=100` turns
that off.

The data of large runs may take 60% of the container together, and less below 700 MiB.
A run that needs more fails at the step that went past it, and the others go on. See [Runs with much
data](/operate/limits/#runs-with-much-data).

JavaScript code runs in worker processes beside the server, so leave room for them. There
are up to
[`code.javascript_max_concurrent`](/operate/configuration-reference/#codejavascript_max_concurrent)
(by default one per CPU, and no more than one per 64 MiB of the limit). While memory is short, the
next script waits until there is room for it. Tenants take turns, and one with no script at
work gets a place beside the others once theirs have all run for a second. Each takes a few tens of MiB when idle, and up to
[`code.javascript_heap_ceiling_mb`](/operate/configuration-reference/#codejavascript_heap_ceiling_mb)
while it runs: 1 GiB, or half the container's limit where that is less.

The limit is for one script. When several nearly fill the container together, the server
stops the one that holds the most. A run from the queue then starts again once, and any other
fails with a message that says so. Lower
`code.javascript_max_concurrent` if that happens often. Without a memory limit on the
container only that setting bounds them: this many scripts, at a quarter more than the limit
each, should fit beside the server. With `code.javascript_engine: node`, count 192 MiB more
than the limit for each.

When memory runs out on Linux, the kernel stops a script before it stops the server.
Kubernetes from 1.28 ends the whole container instead (on cgroup v2). The pod restarts, and its
runs start again from the first step, or from the last wait. With `singleProcessOOMKill: true`
in the kubelet's configuration (1.32 and later) only the script ends.

## Small pods

| Memory limit | What fits |
| --- | --- |
| 512 MiB | Many large runs at once too, also on SQLite. |
| 256 MiB | Everyday workflows, Code steps included. A good size to start with. On SQLite, many large runs at once can now and then restart the server. |
| 128 MiB | Small workflows, Code steps included. Many large runs at once can end a script or the server. |
| 96 MiB | Small workflows without Code steps. The server logs a warning. |
| 64 MiB | The same, without Hash password and Verify password. Larger runs can end the server. |

Every step of a run counts, also one without data: a loop with two steps in it makes about 4,000
rounds in 128 MiB. Put longer ones in a sub-workflow, which lets go of its data when it ends.

On Kubernetes with cgroup v2, a script that ends this way restarts the whole pod, unless
`singleProcessOOMKill` is on. See [Memory](#memory).

If you must run large workflows in 128 MiB, set
[`execution.max_concurrent`](/operate/configuration-reference/#executionmax_concurrent) to 1.
They then finish one after the other, sooner than side by side, and the server ends far less
often. But a run that waits for a slow service holds up all others.

A start with these values for Kubernetes, as part of the container's entry:

```yaml
resources:
  requests: { cpu: 100m, memory: 256Mi }
  limits: { cpu: 500m, memory: 256Mi }
securityContext:
  runAsNonRoot: true
  runAsUser: 65532
  readOnlyRootFilesystem: true
  allowPrivilegeEscalation: false
  capabilities: { drop: [ALL] }
startupProbe:
  httpGet: { path: /api/v1/health, port: 8080 }
  periodSeconds: 2
  failureThreshold: 900 # up to 30 minutes
livenessProbe:
  httpGet: { path: /api/v1/health, port: 8080 }
  timeoutSeconds: 10
readinessProbe:
  httpGet: { path: /api/v1/ready, port: 8080 }
  timeoutSeconds: 10
volumeMounts:
  - { name: data, mountPath: /app/data }
  - { name: tmp, mountPath: /tmp }
```

- **The first start after an upgrade.** The server answers no probe until its database is up to date,
  which takes longer with a large database on a slow disk. If Kubernetes restarts the pod
  meanwhile, the step that was running begins again, so `startupProbe` waits up to 30 minutes. A
  normal start is as quick as before.
- **CPU.** With little CPU, a busy server answers its health checks late. Kubernetes gives them
  one second by default and restarts the pod after three misses, so set `timeoutSeconds`. A CPU
  limit is optional.
- **Memory.** Set a limit, because the server sizes itself by it. It uses no more CPUs and script
  processes than one per 64 MiB, even if the machine has many. The log says so at the start.
  `GOMAXPROCS` and `code.javascript_max_concurrent` set other numbers.
- **Code steps.** At 256 MiB about two scripts run at once, and one at 128, so that they fit beside
  the server. Many Code steps at a time take up to twice as long there. Call slow services with the
  HTTP Request step, which does not take up a script.
- **Below 128 MiB**, 4 workflows work at once instead of 10. Those that
  [wait for another service](/concepts/execution-model/#timeouts-and-concurrency) do not count, as long
  as they hold little data. Use the Execute Sub-workflow step to call workflows of the same server. Over
  HTTP each call is a run of its own, and callers with much data can fill all places.
- **Many callers at once.** 128 MiB is enough for about 1,000 callers who wait at the same moment
  with small requests, or about 600 with 15 to 300 KB each. Give the server 256 MiB for twice as many.
  While memory is short, requests that start a run wait in the order they came before the server
  reads them, so their answer takes longer. A sender that gives up before its turn still has its
  run. Health checks don't wait behind them, but with thousands of connections at 128 MiB they can
  take a few seconds, so keep `timeoutSeconds: 10`.
- **Large runs.** A run of three steps fits about 8,000 small items at 96 and 128 MiB, and 16,000
  at 192. With a Wait step it is half as many. One that needs more fails with a message, and the
  server goes on. Raise `execution.run_memory_mb` if you have few runs at once, or the limit if you
  have many.
- **Pictures.** Edit Image needs memory for every pixel, whatever the size of the file. At 128 MiB
  it can make a photo of 12 megapixels smaller. It refuses lossless WebP files above about 90 KB
  there, and above 350 KB at 256 MiB. Use PNG, JPEG or lossy WebP.
- **Large webhooks.** A request may have 1 MiB. At 128 MiB raise
  [`webhook.max_body_bytes`](/operate/configuration-reference/#webhookmax_body_bytes) to 2 MB at
  the most, and use 256 MiB for larger ones.
- **Files that a step sends** are in memory while it does. Outlook needs three and a half times
  their size, Summarization three times, Send Email two and a half times, Gmail twice, GitHub and
  AI models (for a picture) one and a half times, uploads and audio once. At
  128 MiB a run has 32 MB for that, so Gmail takes attachments up to 16 MB. A step that needs more
  fails and says so.
- **Files.** Make `tmp` an `emptyDir` on disk. With SQLite, `data` is a volume that one pod mounts, so
  run one replica with the `Recreate` strategy. Set `fsGroup: 65532` in the pod's
  `securityContext` so that the server may write there.
- **More than one pod** needs PostgreSQL. See [Several processes](#several-processes), and count the
  [database connections](/operate/deploy-for-saas/#roles-and-sizing): 19 a pod, or 13 below 128 MiB.
  Add `lifecycle: { preStop: { sleep: { seconds: 5 } } }`, so that a pod that goes gets no more
  calls when it stops (Kubernetes 1.30 and later).

## Logs and stored runs

The server logs to standard output, as JSON in the Docker image and as text elsewhere
([`log.format`](/operate/configuration-reference/#logformat)). Each finished run is one
line. `log.execution_level: warn` keeps only the failed ones.

**A new server on SQLite makes room by itself.** When less than 1 GB of its disk is left, or
less than two fifths of a disk smaller than 2.5 GB, it deletes the oldest finished runs until
there is that much again. Runs that wait or are at work always stay. If the disk fills up all the
same, webhooks, forms, chats and API endpoints answer `503` until there is room.

Each workspace keeps its newest 100 runs. When the server has answered `503` for a minute and the
runs are what fills the disk, newer ones go too, down to the last one. Files on another disk
(`binary.root`) count the same way: when that disk runs low, the oldest runs go, with or without
a file. `KILASFLOW_EXECUTION_MAKE_ROOM=false` switches all of this off.

A server upgraded from 0.1.0 deletes nothing and warns in its log instead. `true` switches it on
there. KilasFlow can't see the disk of a PostgreSQL server: set `execution.retention_runs` for
that.

Otherwise runs and old workflow versions are kept forever until you set a limit:

- [`execution.retention`](/operate/configuration-reference/#executionretention), such as
  `720h`, deletes a run with its files that long after it finished.
  With SQLite on a slow disk and little memory, clearing runs with large data can make
  webhooks wait for some seconds, and a few get a `503`. More memory or PostgreSQL avoids
  that.
  A run that waited in a *Wait* keeps a second copy of its data until it is over. The copy stays
  until the run is deleted if the run ended before version 0.2.0, was too large to read again, or
  the server stopped just as it ended.
- [`execution.retention_runs`](/operate/configuration-reference/#executionretention_runs), such
  as `10000`, keeps that many runs in each workspace and deletes older ones once a minute. Set
  it when strangers can call your webhooks: an age limit alone doesn't stop many calls in one day
  from filling the disk. A run stores what came in and what each step gave, so a call with 1 MB
  and one step behind it takes 4 to 5 MB. With SQLite on a slow disk (a few hundred reads and
  writes a second) leave it off: deleting that often slows the webhooks down.
- [`history.retention`](/operate/configuration-reference/#historyretention) and
  [`history.max_versions`](/operate/configuration-reference/#historymax_versions) limit
  the versions of each workflow. The active one, the newest one and those a stored run
  used always stay.

## Health checks

| Endpoint | Use it for | Answers `503` when |
| --- | --- | --- |
| `GET /api/v1/health` | Liveness | Never: it answers `200` as long as the process serves |
| `GET /api/v1/ready` | Readiness | The database is unreachable, or a data table still has to be migrated |

Both are public. `/ready` has a `datastores` block with the number of data tables on
the server and their schema versions, so anyone who can reach the port can read that
number. The block is missing when the database is unreachable.

For figures to alert on, turn on [Metrics](/operate/metrics/).

## Isolating JavaScript workers

On Linux the server confines each JavaScript worker as far as the kernel allows, and
logs once which layers it got. Docker's default seccomp profile refuses user namespaces,
so in a plain `docker run` a worker has the server's user. Code that escaped the
JavaScript engine could then change the server's resource limits and, before Linux 6.12,
send it signals.

Do one of these if you run code you don't trust:

- Use a seccomp profile that allows `clone` with `CLONE_NEWUSER`.
- On a server that runs as root, set `code.javascript_worker_uid` and
  `code.javascript_worker_gid` to a user of its own. It must not be the server's user,
  and it must be able to execute the kilasflow binary. The server refuses to start if it
  cannot start a worker as that user.

[Safety boundaries](/concepts/safety-boundaries/#what-confines-a-worker) lists the layers.
[Python](/guides/code-python/#switch-it-on) needs all of them, or it does not run.

## Optional parts

| Part | What it needs |
| --- | --- |
| Code node in Go | A Go toolchain, which the image does not have. Mount one and set `code.go_binary` (`KILASFLOW_CODE_GO_BINARY`), or put it on `PATH`. Until then the node is listed as unavailable. |
| [Coding Agent](/guides/coding-agent/) | A container of its own, from `compose.agent-runner.yaml`. |
| [JavaScript on Node.js](/guides/code-javascript/#the-nodejs-engine) | Node.js in the image, and a kernel that lets the server confine its workers fully. Set `code.javascript_engine: node`. |
| [JavaScript sidecar](/operate/javascript-sidecar/) | Node 24 and the npm packages, in every process that starts with `sidecar.enabled`. |

Compiled Go code is cached in `code.cache_dir` (`./data/codecache`), up to
`code.cache_max_bytes` (2 GiB, `0` for no limit). The server executes those files, so only
its own user may write there. Without a writable volume, set `code.cache_dir` to an empty
value.
