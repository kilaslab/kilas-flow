---
title: Safety boundaries
description: What a workflow can reach, what it can't, and the settings that open or close it.
sidebar:
  order: 9
---

Anyone who can edit a workflow can make your server do things. When you embed KilasFlow,
that person may be a customer of your customer. This is what a workflow can reach before
you change anything:

| What | By default | Setting |
| --- | --- | --- |
| Hosts on the internet | Open | [`outbound.allowed_hosts`](#which-setting-to-use) narrows it |
| Private networks, this machine, cloud metadata | Blocked | [`outbound.allowed_private_endpoints`](#which-setting-to-use) |
| KilasFlow's own database | Blocked | None |
| SQLite files | The tenant's own folder | [`sql.sqlite_root`](/concepts/credentials/#sqlite-files) |
| Other files on the server | Blocked | [`files.root`](#files-on-the-servers-disk) |
| JavaScript and Go code | Runs in a sandbox | [`code.*`](#the-javascript-code-node) |
| Expressions in a field | Compute a value, [within limits](/reference/expression-grammar/#limits) | None |
| Environment variables | Only `KILASFLOW_WORKFLOW_ENV_…` | None |
| Programs on the server | The server's own workspace only | [`commands.mode`, `nodes.grant`](/guides/execute-command/) |
| Coding agents | Off | [`codingagent.mode`](/guides/coding-agent/) |
| Community packages from npm | Off | [`sidecar.enabled`](/operate/javascript-sidecar/) |

Some things are left to you. Read [what is not defended](#what-is-not-defended) before you
let others in.

## Outbound HTTP

These rules hold for every request a workflow makes, for credential tests and for the
lists an editor loads:

- The address must be `http` or `https`.
- The host must be on `outbound.allowed_hosts`, when you set that list.
- The IP address it resolves to must be public. The server connects to the address it
  checked, so a name that changes its answer gains nothing.
- Each redirect is checked again. A request with a
  [credential](/concepts/credentials/#where-a-credential-may-be-sent) goes only to the hosts
  that credential allows.

Mail, Redis, RabbitMQ, Kafka and SQL hosts pass the host list and the address check too. If a name
has a public and a private address, these connections are refused. An HTTP request goes to the
public one.

Refused addresses:

| Range | What it is |
| --- | --- |
| `127.0.0.0/8`, `::1`, `0.0.0.0/8`, `::` | This machine |
| `169.254.0.0/16`, `fe80::/10` | Link-local, with the **cloud metadata service** |
| `10/8`, `172.16/12`, `192.168/16`, `fc00::/7` | Private networks |
| `100.64.0.0/10` | Carrier-grade NAT |
| `192.0.0.0/24`, `240.0.0.0/4`, multicast | Reserved |
| `64:ff9b::/32`, `2002::/16`, `2001::/32`, `::/96`, `::ffff:0:0:0/96`, `::ffff:127.0.0.1` and the like | IPv6 forms that carry an IPv4 address |

### Which setting to use

| Setting | What it does |
| --- | --- |
| `outbound.allowed_hosts` | Only these hosts can be reached. `*.example.com` matches subdomains, and not `example.com`. |
| `outbound.allowed_private_endpoints` | Opens one private `host:port`, such as `127.0.0.1:11434` for a local model server. |
| `outbound.allow_private_networks` | Opens **every** private address, cloud metadata included, to every workflow. |

Write a private endpoint the way the workflow does: `localhost:11434` does not open
`127.0.0.1:11434`. Capitals and a final dot make no difference, and the service always
gets the plain name in the `Host` header.

The settings do not read each other. A host on `allowed_hosts` that resolves to `10.0.0.1`
is still refused, until you open that endpoint. A private endpoint also has to be on
`allowed_hosts`, when that list is set.

:::caution
Leave `outbound.allow_private_networks` off. To reach one internal service, name it in
`outbound.allowed_private_endpoints`.
:::

### Limits and proxies

| Limit | Default | Setting |
| --- | --- | --- |
| Redirects | 5 | `outbound.max_redirects` |
| Response body | 8 MiB | `outbound.max_response_bytes` |
| Request time | 30 s | `outbound.timeout` |

`0` means the default, not unlimited. A larger response fails the node with an error that
names the limit. AI models may take longer than `outbound.timeout`: a model step waits for
at least 60 seconds, or for the **Timeout** it sets.

`HTTP_PROXY` and `HTTPS_PROXY` are ignored for what workflows send. If traffic has to leave
through a proxy, redirect it outside KilasFlow and give that proxy its own rules.

## Databases

SQL nodes connect only with a credential. A credential that points at KilasFlow's own
database is refused, on SQLite and on PostgreSQL, under any name or path, and with a table
prefix too. That does not stop another application on the same PostgreSQL: [give KilasFlow
its own schema](/operate/deploy-for-saas/#a-schema-of-its-own).

A SQLite credential opens files in [its tenant's folder](/concepts/credentials/#sqlite-files)
only.

| Limit | A node's default | The most it can ask for |
| --- | --- | --- |
| Rows | 10,000 | `sql.max_rows`, 50,000 |
| Statement time | 30 s | `sql.max_statement_timeout`, 5 minutes |

A node that asks for more gets the ceiling, and is told so.

PostgreSQL, MySQL and Redis connections stay open between runs,
[`sql.pool_connections`](/operate/configuration-reference/#sqlpool_connections) for each
credential (10 by default). Tenants never share one. A PostgreSQL, MySQL or MariaDB session is
wiped before the next run gets it: its settings, user variables, locks, temporary tables and open
transaction are gone. A server that cannot wipe a session gets a new connection for every run:
MySQL before 5.7.3, MariaDB before 10.2, and one with `init_connect` set.

Two cases on PostgreSQL need care:

- **Row-level security with `set_config`.** A connection that called `set_config` or
  `setseed` is closed. A database function that calls them inside is not noticed, and the
  next run finds that setting as empty text.
- **A pooler in transaction mode.** The session belongs to the pooler, so use `SET LOCAL`.

A password you change only in the database is noticed within five minutes. Set
`sql.pool_connections` to `0` to connect for every run.

## The Go Code node

Go code is compiled to WebAssembly and runs with no access to files, the network, other
processes or environment variables. Only the standard library is available. `os` and `net`
compile, and then fail when the code uses them.

| Limit | Value |
| --- | --- |
| Run time | 10 s |
| Memory | 16 MiB |
| Output | 4 MiB |
| Build | 90 s |

No setting raises these. A node can lower the first two with **Time limit** and **Memory
limit**.

Building needs a Go toolchain, about 270 MB, which the Docker image does not have. The
editor says so on the node. Mount one and set `code.go_binary`, or put it on the `PATH`.
Code that was built before keeps running without it.

Builds are kept in `code.cache_dir` (default `./data/codecache`), up to
`code.cache_max_bytes` (2 GiB, `0` for no limit). The server runs what is in there, so only
its own user may write to it. An empty `code.cache_dir` keeps builds in memory.

A [module pack](/guides/wasm-module-pack/) runs in the same sandbox. It gets what its
manifest asks for: HTTP under the outbound rules, and the run's files.

## The JavaScript Code node

A script sees the data of its run and a fixed list of modules: `lodash`, `luxon`, `crypto`,
`util`, `buffer` and `url`. It has no npm, files, network or processes.
`this.helpers.httpRequest` is made by the server, under the outbound rules. `$env` holds only
the `KILASFLOW_WORKFLOW_ENV_` variables.

[JavaScript code](/guides/code-javascript/#limits-and-configuration) has the limits and their
settings. `code.javascript_enabled: false` turns the node off.

### Worker processes

Scripts run in **workers**, processes of their own, and never in the server:

- A worker serves one tenant. There are at most `code.javascript_max_concurrent`: by default one for
  each CPU, and no more than one per 64 MiB of the container's memory.
  One more may run for a tenant that would wait for the scripts of others.
- It has none of the server's settings or secrets in its environment.
- It ends after five idle minutes or a thousand runs.
- A worker that runs over twice its time limit plus five seconds is killed.
- If a worker crashes or runs out of memory, only its run fails.

### What confines a worker

On Linux the kernel confines a worker as well, for code that breaks out of the engine:

| Layer | What it takes away |
| --- | --- |
| Landlock | Every file but the time zone database. TCP from Linux 6.7, and signals to other processes from 6.12. |
| User, PID, network and IPC namespaces | Privileges, the sight of other processes, every connection, shared memory |
| `code.javascript_worker_uid` and `_gid` | The server's files, by their permissions |
| Memory limit, and first in line when memory runs out | The server going down with a script |

There is no seccomp filter. Outside Linux there are no such layers.

A layer the kernel refuses is left out, and the others stay. The log says once which ones
you have:

```text
level=INFO msg="JavaScript workers are confined" active="user namespace, PID namespace, network namespace, IPC namespace, undumpable, landlock (files, TCP, signals)"
level=WARN msg="JavaScript workers are only partly confined" active="undumpable, landlock (files, TCP, signals)" missing="own user; PID namespace; network namespace; IPC namespace" why="the kernel refused a worker's own user, PID, network and IPC namespaces: operation not permitted"
```

Docker's default seccomp profile refuses the namespaces, as in the second line. Code that
escaped the engine could then change the server's resource limits and, on kernels before 6.12,
signal the server. To close that, do one of these:

- **Set a worker user**: `code.javascript_worker_uid` and `code.javascript_worker_gid`, not the
  server's own. It needs `CAP_SETUID` and `CAP_SETGID`, and a `kilasflow` binary that user can
  run. The server refuses to start when it can't use that user.
- **Allow user namespaces**, with a seccomp profile that permits `clone` with `CLONE_NEWUSER`.

Only a worker user also closes two other gaps: Unix sockets on the disk, such as a local
database's, if that user has no permission for them, and the server's files where the kernel
has no Landlock (before Linux 5.13).

### Workers of the Node.js engine

With `code.javascript_engine: node`, scripts run on a [Node.js you
install](/guides/code-javascript/#the-nodejs-engine). Node.js is no sandbox, so the process is
the boundary. The server refuses to start without Landlock and either the namespaces or a worker
user with PID, network and IPC namespaces.

It is weaker than the built-in engine:

- Breaking out of the engine is easier, and lands in a process that can make any system call.
- Escaped code can read the Node.js executable and its libraries, and start Node.js again inside
  the same limits.
- It can see and change later runs of the same tenant in that worker, up to a thousand.
- A worker can pass its memory limit for a moment.
- Keeping Node.js patched is up to you.

### Workers of Python

[Python](/guides/code-python/) is off until the operator switches it on, and only the server's own
workspace has it. Its interpreter is compiled to WebAssembly and from there to Go, so the code's
memory is apart from the worker's. It is given no file but Python's own library, no connection, no
process and no thread, and it may ask the server for nothing.

Python is no sandbox either, so the process is the boundary here too. A worker needs Landlock, and either the namespaces or a
worker user with PID, network and IPC namespaces. Without them Python does not run, and the server
says so. Each run starts from a clean copy of the interpreter, and a worker never runs two tenants'
code.

It is an experiment, and nobody independent has reviewed its security yet. Switch it on only where
you trust everyone who can edit workflows.

## Coding Agent and Execute Command

[Coding Agent](/guides/coding-agent/#what-keeps-an-agent-in-its-place) runs Claude Code or
OpenCode. It is off until you set `codingagent.mode`. Each run is confined to its own folder,
needs Linux 6.2, and never holds the model's API key, unless it uses your own subscription.

[Execute Command](/guides/execute-command/) runs a program on the server. In the server's own
workspace that is a shell with the server user's rights, so whoever has an account there has the
server. It runs nothing until the server has an owner, and stays off on a server that [ever ran
without a sign-in](/guides/execute-command/#a-server-that-ran-without-a-sign-in) until you turn it
on. A customer's workspace gets it only when you [grant it](/guides/execute-command/#give-it-to-a-customers-workspace). Commands there reach
the tenant's folder and no network, and need Linux 6.12.

Embed sessions and scoped API keys can use neither.

## Community packages

HTTP requests of a package in the [JavaScript sidecar](/operate/javascript-sidecar/) follow the
outbound rules. What else stops it from opening sockets is a guard, not a sandbox against
malicious code. For a hard boundary use `sidecar.wrapper` or your container's network policy.

## Files on the server's disk

The **Read/Write Files from Disk** node is off until you set
[`files.root`](/operate/configuration-reference/#filesroot). Each tenant then works in its own
folder there, and a leading `/` in a path means that folder. A `..` or a symbolic link that leads
out is refused. There is no disk quota, so set one on the volume. Leave the setting empty on a
shared server, unless every tenant may keep files there.

Files that a run carries are bounded by `binary.max_bytes`, 16 MiB by default. A larger one is
refused. An empty `binary.root` turns files off.

## A bug in a node

If a node crashes, it fails with "the node stopped because of a bug in KilasFlow". The server and
other runs go on. **On error** applies, and **Retry on fail** does not, because the node may
already have sent something. The details are in the server's log, under `panicked`.

Running out of memory ends the whole server. Its runs start again. After the third start that ends
the same way, a run fails with `execution.crashed`. Give the process a memory limit and let your orchestrator restart it.

## What is *not* defended

- **A server without a sign-in.** Everyone who reaches the port is an administrator. That is a
  server that ran without one before 0.2.0, until it has an owner, and any with
  `auth.enabled: false`. The log says so at each start. See [who can use the
  server](/operate/security/#who-can-use-the-server).
- **Credentials without allowed hosts.** The API never returns a secret. But a dashboard user or a
  tenant-wide API key can point a credential at their own server and read it there. Fill in
  [Allowed hosts](/concepts/credentials/#where-a-credential-may-be-sent).
- **Request rates on most of the API.** Runs, webhook deliveries and events have a limit for each
  tenant, by default 120, 600 and 600 a minute
  ([`ratelimit`](/operate/configuration-reference/#ratelimitrun_per_minute)). So has the sign-in,
  with ten attempts a minute for each account and for each address. A tenant with 10,000 runs waiting gets
  `429` for further deliveries
  ([`execution.max_queued_per_tenant`](/operate/configuration-reference/#executionmax_queued_per_tenant)).
  Reads and edits have none.
- **History grows for ever.** Every input and output stays readable until you set
  [`execution.retention`](/operate/configuration-reference/#executionretention).
- **Steps can happen twice.** A run whose server died starts again from its first step. Send an
  idempotency key where the service takes one.
- **The database holds what callers sent.** Headers and bodies of webhook requests are stored as they
  arrived. The API and the editor hide secrets in them, but a table dump or a backup does not. Only
  the header that a Header-auth trigger checks is left out.
- **Pages your workflows return** can hold any script. They run [in a
  sandbox](/concepts/webhooks/#responses-render-sandboxed), apart from the dashboard.
- **Redis Chat Memory shares its keys.** See below.

### Redis Chat Memory

The node uses the Session key as the Redis key, without a tenant or workflow in front. By default the
chat client chooses that key. An end user could then read or append to any list in that Redis
database, and delete it through a Chat Memory Manager.

- Give each tenant its own credential with its own database, its own server, or a Redis ACL user
  limited to its keys.
- If the database holds anything else, choose "Define below" and put a prefix in the key:
  `acme:chat:{{ $json.sessionId }}`. The step fails without a session ID, so that people without one
  don't share a conversation. A step saved before 0.2.0 does not fail while its **Settings** tab shows
  *Results as before 0.2.0* switched on.

Simple Memory does not have this problem. It keeps each tenant's conversations apart, up to
`ai.max_memory_messages_per_tenant`.
