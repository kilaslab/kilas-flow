---
title: Safety boundaries
description: Everything a running workflow can and cannot reach, on one page.
sidebar:
  order: 9
---

Anyone who can edit a workflow can make your server do things. When you embed
KilasFlow, that person may be a customer of your customer. So KilasFlow limits
what a workflow can reach: the addresses it calls, the databases it opens, the
code it runs, the files it stores and the requests it accepts.

Some things are left to you. A server that ran without a sign-in before 0.2.0 still
does after an upgrade, and everyone who can reach it is its administrator until you
create its owner account.
Read [What is *not* defended](#what-is-not-defended) before you let others in.

## Outbound HTTP

Every outbound request a node makes goes through `internal/safehttp`: the HTTP
Request node, a declarative pack's generated request, a chat model call, a
Telegram call, edit-time option loading. Nothing gets its own `http.Client`.

Three checks run at three different moments, and the separation is the point.

**Before the dial, on the URL.** The scheme must be `http` or `https`, the
hostname must be non-empty, and if the deployment configured an
`outbound.allowed_hosts` list the host must be on it. The client applies this
check to every request it sends, not only to the ones whose caller checked the
URL first, so a credential test or a trigger's webhook registration is held to
the allowlist like a node is. It is still "a first pass only": the address a
hostname resolves to is checked again at dial time, which is what actually stops
DNS rebinding.

**At dial time, on the address actually connected to.** The dialer resolves the
host itself, walks the returned addresses in order, skips any the policy refuses,
and connects to the **literal IP** of the first one that passes, so the address
that was inspected is the address that was contacted. A resolver that returned a
public address on the first lookup and a private one on the second has nothing
to gain.

Note that skipping rather than failing is the behaviour: a hostname resolving to
both a private and a public address is still reachable, over the public one. The
guard is "this connection did not go anywhere internal", not "this hostname has
no internal address anywhere in its record".

Refused ranges, with the reason each is on the list:

| Range | Why |
| --- | --- |
| loopback (`127.0.0.0/8`, `::1`) | the host's own services |
| unspecified (`0.0.0.0`, `::`) | resolves to a local interface |
| link-local (`169.254.0.0/16`, `fe80::/10`) | **carries the cloud metadata service, the single most valuable SSRF target on a hosted install** |
| multicast and interface-local multicast | not a request target |
| private (`10/8`, `172.16/12`, `192.168/16`) | the deployment's own network |
| shared address space (`100.64.0.0/10`) | carrier-grade NAT |
| `192.0.0.0/24`, `240.0.0.0/4` | reserved |
| "this network" (`0.0.0.0/8`) | Linux dials `0.0.0.1` and its neighbours to the local host |
| unique-local IPv6 (`fc00::/7`) | the IPv6 private range |
| NAT64 (`64:ff9b::/32`) | reaches an IPv4 private address through translation |
| 6to4 (`2002::/16`), Teredo (`2001::/32`) | carry an IPv4 address that a relay on the path may deliver to |
| IPv4-compatible (`::/96`), IPv4-translated (`::ffff:0:0:0/96`) | carry an IPv4 address in their low 32 bits |

IPv4-mapped IPv6 forms are refused too, so `::ffff:127.0.0.1` does not slip past.
The IPv6 ranges that embed an IPv4 address are refused whole rather than decoded,
because none of them is a place tenant traffic has a reason to go.

**On every redirect hop.** A redirect can point anywhere, so the destination gets
the same scheme and allowlist check the original URL did. Each hop also
re-enters the dialer, so the address check runs again as well. After five hops
the request fails. A request carrying a credential is held tighter still: each
hop must stay inside the credential's `allowedDomains`, a credential with an
empty list may only stay on the first request's hostname, and no hop may step
down from `https` to `http`. A hop that breaks one of those stops the chain with
the last in-scope response; see [redirects](/concepts/credentials/#redirects).

**Beyond HTTP.** A mail (SMTP, IMAP), Redis or SQL host is a TCP host a
credential names, not a URL, so it is dialled by its own code. Each applies the
same two gates: the host must be on `outbound.allowed_hosts` when the list is
set, and the address it resolves to must clear the private-address guard.

### The levers do not consult each other

This is the single most misunderstood thing in this area, so it is worth stating
flatly:

- `outbound.allowed_hosts` is a **hostname** allowlist. It is read at pre-flight
  and never looks at an IP.
- `outbound.allow_private_networks` is a blanket **IP-range** disable. It is read
  at dial time and never looks at the allowlist.
- `outbound.allowed_private_endpoints` is a list of literal `host:port` pairs,
  also read at dial time. A target on it is admitted past the address guard and
  nothing else is.

None of them read each other. An allowlisted host that resolves to `10.0.0.1` is
still refused at dial. A private address is still reachable when
`allow_private_networks` is on, allowlist or not.

The practical consequence is about which lever to reach for, not about
all-or-nothing. `allowed_hosts` narrows by hostname and must still clear the
address check, so it can never admit an internal target on its own. The setting
that admits one is `outbound.allowed_private_endpoints`, which takes a literal
`host:port` and lets that target, and nothing else, through the address guard:
use it for a loopback model server at `127.0.0.1:11434` instead of
`allow_private_networks`, which lifts the guard for every outbound request in
the installation. Do not set that one to make a test pass. A suite running with
it on has a security posture production does not, and can never catch a
regression in the guard.

An entry of the form `*.example.com` matches any subdomain and **not** the bare
parent domain.

### Bounds

| Bound | Default | Config key |
| --- | --- | --- |
| Redirects | 5 | `outbound.max_redirects` |
| Response body | 8 MiB | `outbound.max_response_bytes` |
| Request timeout | 30 s | `outbound.timeout` |

A configured value of `0` means "keep the default", not "unbounded". An
over-limit response body is never read into memory whole. The HTTP Request node
fails with an error that names the limit; it passes no part of the answer on.

Tenant-authored egress never goes through a proxy, even when `HTTP_PROXY` or
`HTTPS_PROXY` is set in the process environment. A proxy would receive the
dial with only its own address checked, and the real target would never be
resolved or checked against the private-address guard. An operator who needs
egress through a proxy terminates it outside this client, where the proxy
enforces its own policy.

The edit-time option loader and the webhook lifecycle coordinator are handed the
same policy, built out of `outbound.*`, so a custom allowlist, timeout or
response-size bound applies to them exactly as it applies to a workflow's own
HTTP node. `cmd/kilasflow/main.go` is where that wiring
lives, and it is worth re-reading whenever a section is added to the policy.

### Credentials narrow it further

A [credential's](/concepts/credentials/) own `allowedDomains` is checked against
the target host **before the secret touches the request**, everywhere a
credential can be applied, trigger lifecycle requests included. It is a narrowing on top of the policy above, never a
replacement: a credential permitted to reach `example.com` still cannot reach it
if the deployment's outbound policy refuses the resolved address.

An empty list is not always "any host". A type whose service lives at one
address is held to it: an OpenRouter key to `openrouter.ai`, a Google credential
to Google's hosts. A type that names its own server is held to that server's
host: an OpenAI credential to its Base URL (`api.openai.com` unless set), a
Telegram credential to its Bot API base URL, a WAHA credential to its instance.
The default is applied where the scope is checked, so credentials stored before
it existed are covered too. Only the generic HTTP types, and pack types that
declare no default, still mean any host when their list is empty.

Two further rules close the ways a document could aim a credential it may use.
The compiler refuses a node that attaches a credential type the node does not
declare, so an HTTP Request node cannot carry an OpenAI key to a URL of its
choosing. And an embed session or a scoped API key may not save or run a
document that attaches an unscoped credential; see
[what is not defended](#what-is-not-defended) for the tenant's own writers.

### A failed request names its host, never its URL

Go's transport error prints the whole request URL, and a credential can sit in
its query or its path. Every outbound call site passes that error through
`safehttp.RedactError`, which keeps the operation, the scheme and host (port
included) and the cause, and withholds the path, the query and any userinfo:
`Get "http://127.0.0.1:18999": dial tcp …: connection refused`. A node's error is
also scrubbed of the secret values of every credential the node resolved before
the runner records it; see [keeping a secret out of error
text](/concepts/credentials/#keeping-a-secret-out-of-error-text).

### The JavaScript sidecar (opt-in)

The claim above, that *every* outbound request a node makes goes through
`internal/safehttp`, holds for a community node's HTTP: it is proxied back to
the host and issued through the same client, under the deployment's policy and
the conjunction of every credential's `allowedDomains`.

Its *other* routes rest on a defence-in-depth guard rather than that client. A
package can only open a socket, resolve a name, send a datagram or call `fetch`
through a JavaScript guard and Node's permission model; any direct attempt fails
the run, even if the package swallowed the error. Those are seat belts, not a
sandbox against malicious code, and the [sidecar page](/operate/javascript-sidecar/)
states exactly what they do not stop. For a hard boundary, use `sidecar.wrapper`
or the container network policy.

## Databases

There are two separate protections here and the structural one matters more.

**A node never sees a DSN.** SQL node connections are built from scratch out of
credential fields and opened through `database/sql`, never through KilasFlow's
own GORM handle. There is no default connection, no inferred one, and no
selectable one, so a workflow cannot name a connection string of its own. The
`internal/database` package is explicit that its handle is KilasFlow's storage
only and is never exposed to workflows.

**A SQLite credential cannot open KilasFlow's own file.** This is the backstop
for the one case where the structural separation is not enough, because a SQLite
credential names a filesystem path and that path could coincidentally be the
engine's database. The guard:

- refuses a URI form outright: a `file:` prefix or a `?` could carry `?mode=` or
  an attached database, so only plain file paths are accepted;
- refuses `:memory:`, which is not a durable target;
- resolves symlinks through the directory and then the file before comparing, so
  `/var/…` and `/private/var/…` on macOS normalise to the same thing, which
  closes the gap two names for one file would leave;
- compares by inode when both files exist, so a hard link or a relative spelling
  cannot slip past;
- checks the `-wal`, `-shm` and `-journal` sidecars as well as the file itself.

On a match the connection is refused. The same guard is applied at **edit time**,
so a SQLite credential naming KilasFlow's own database is refused when it is
tested exactly as it is when a workflow runs.

**A SQLite credential stays inside its tenant's directory.** Refusing
KilasFlow's own file is not enough on a multi-tenant install. A path read as the
credential spells it reaches every other tenant's databases too, and creates a
file anywhere the process can write. SQLite paths are therefore confined to
`<sql.sqlite_root>/<tenant>/` and read relative to it. The guard, built once
for the process, is narrowed to the tenant at each call site: node run, option
loader, credential test.

The guard refuses:

- an absolute path;
- a `..` that leaves the directory;
- any symbolic link on the way. A tenant cannot make one through a workflow, so
  one found there was put there by someone else;
- anything that is not a regular file.

The tenant ID has to be one plain directory name. `sql.sqlite_unconfined: true`
is the single-tenant escape hatch back to unconfined paths, and it is warned
about at boot. The zero guard, and an empty root, refuse every SQLite credential.

**A SQLite open cannot hold a request or a worker.** The driver opens the file
with no context, and only a running statement can be interrupted, so a blocked
open would ignore every deadline. It therefore runs in a goroutine the caller
abandons at its deadline, or after 30 seconds when the caller has none. If the
driver returns later, the handle it opened is closed. While that open is still
stuck, the same file is refused straight away rather than queued behind it, and
at most eight stuck opens are allowed in the process.

A network target has its own half of the same guard. A PostgreSQL or MySQL
credential whose database name, port and host match the installation's own DSN is
refused before anything dials, and when the spelling differs the addresses both
names resolve to are compared, so a second name for the same server is refused
too. A table prefix does not scope the refusal. Anything holding the connection
can read every table under it, so the whole database is refused however the
credential spells its target. What this is not is a defence against the *host
application* that shares the database: it stops KilasFlow's own SQL nodes, and a
shared-database deployment still needs a dedicated schema.

PostgreSQL, MySQL and Redis connections stay open between node runs
(`sql.pool_connections`, 10 for each credential). A kept connection goes only to
a run of the same workspace with the same credential values and allowed domains,
so a changed or deleted credential is never used again, and it is never in two
runs at once. A PostgreSQL session is wiped before the next run gets it: roles,
advisory locks, prepared statements and temporary tables are gone. One that
cannot be wiped is closed, and so is one whose run called `set_config` or
`setseed`, because PostgreSQL does not bring a setting such as `app.user_id`
back to the unset state a row-level security policy may look for. A function
that calls either inside is not noticed: what it set is empty text in the next
run. Behind a pooler in transaction mode the session belongs to the pooler, so
keep to `SET LOCAL`-style settings inside one statement there.

A MySQL or MariaDB session is wiped the same way, by the server's own reset
command: user variables, temporary tables, locks, prepared statements and an
open transaction are gone. The reset leaves the chosen database and the active
role alone, so those are compared with what they were when the connection was
opened, together with the server's `sql_mode` and time zone, and a session that
differs is closed. A server older than MySQL 5.7.3 or MariaDB 10.2 has no such
command, one with `init_connect` set prepares only new connections, and some
proxies (Vitess up to version 24) accept the command and clean nothing, which is
checked: all three are connected to afresh for every node run.

Every connection ends after five minutes. A password changed on the database
itself, and not in the credential, is therefore noticed within five minutes;
`sql.pool_connections: 0` opens a connection for every node run.

**Query ceilings clamp rather than refuse.** A deployment sets `sql.max_rows`
(default 50,000) and `sql.max_statement_timeout` (default 5 minutes); a node's own
limits default to 10,000 rows and 30 seconds. A node asking for more than the
ceiling is quietly clamped to it and told which values were clamped, rather than
failing. The workflow still runs, bounded.

## The Go Code node

A Code node's Go source is compiled to a WebAssembly module and run under
[wazero](https://wazero.io) **with no host functions at all**.

The module gets WASI's standard streams and nothing else: no preopened
directory, no environment, no arguments, no host imports. The package states the
conclusion directly: there is no capability through which user code could reach
the filesystem, the network, another process, or KilasFlow's own database. It is
not that those are blocked; there is nothing to call.

The guest is compiled with `GOPROXY=off`, so user code builds against the
standard library only and a *build* cannot reach the network either. Notably the
wrapper imports `os` and `net` into the guest **deliberately**: they compile fine
and then fail at run time inside the sandbox, which is a far better guarantee
than "it would not have compiled".

| Bound | Default |
| --- | --- |
| Run time | 10 s |
| Memory | 256 pages = 16 MiB |
| Output | 4 MiB |
| Toolchain build | 90 s |

These are compile-time defaults with no configuration keys. A workflow may
**tighten** them through the node's `scriptTimeoutSeconds` and `memoryMB`
parameters, each applied only if strictly smaller, and can never raise them.

There are three separate costs in running a Code node and only one of them is
charged to the user's time limit: the toolchain build (cached by source hash),
wazero's translation of the module to machine code (cached per process, and
across restarts when `code.cache_dir` is set), and the user's program actually
running. Only the third is bounded by the time limit. If a Code node ever
reports a limit for work that plainly does not take that long, something has
crept back inside that timer.

**A deployment may not be able to run Code nodes at all.** The Go toolchain is
not in the distroless image. That is reported through the node catalogue's
`unavailable` field so the editor says so before a workflow is saved, rather than
being discovered when the workflow runs.

The message names what to provide, because there is no way to install a package
in a shell-less image. A toolchain is roughly 270MB; mount one and point the
server at it with `code.go_binary` (`KILASFLOW_CODE_GO_BINARY`), or put its `bin`
directory on the process's `PATH`. Code nodes whose source was already compiled
keep running from the artifact cache either way, so losing the toolchain costs
new code, not the workflows already in use. A node pack is different: it ships as
WebAssembly its author already compiled, so it needs no toolchain at all.

Three keys describe the caches, all under `code.`: `go_binary` (default `go`),
`cache_dir` (default `./data/codecache`, inside the data volume) and
`cache_max_bytes` (default 2 GiB, `0` unbounded). A compiled artifact, wazero's
translation of it and the toolchain's build cache all live under `cache_dir`, and
all of them are keyed on the runtime version, so an artifact built against an
older host contract is rebuilt rather than loaded. Those directories hold native
machine code the server executes, so they must be writable only by the kilasflow
user; setting `cache_dir` to an empty value keeps every cache in memory instead.

## The JavaScript Code node

Code (JavaScript) runs n8n-style JavaScript on [goja](https://github.com/dop251/goja),
an ECMAScript engine written in Go and linked into the binary. Nothing is
installed beside the server. This section is about that engine; an operator can
choose [Node.js](#workers-of-the-nodejs-engine) in its place.

**What the code can reach is what the Go behind its globals can reach, and that
is nothing outside its own run.** The engine has no host API of its own: every
global a script sees (`$input`, `$('Name')`, `console`, `require()` and the
modules it returns) is a function KilasFlow wrote or one from a vendored library
(Luxon, lodash, and the `Buffer` and `URL` of goja's companion `goja_nodejs`).
They live in the package `internal/jsrun`, which may not import anything that
opens a file, a socket or a process. A test in `internal/guardrails` enforces
that on every run, rather than a review having to notice. Another walks each
global, including a symbol-keyed one, and the own properties of each sampled
instance, against a reviewed list. It does not call a getter or a function, so a
value that exists only as a call's result is listed only when a sample builds
it. It fails on anything new, and on any Go value whose fields or methods a
script could read or call. `require()` answers from a fixed list (`lodash`,
`luxon`, `crypto`, `util`, `buffer`, `url`) and there is no npm. `$env` holds
the same `KILASFLOW_WORKFLOW_ENV_` allowlist an expression sees, and a file on
an item crosses as its metadata, never its bytes.

**Code is read before it runs.** Constructs the engine would run differently
from V8, and bodies too large or too deeply nested to parse safely, are refused
by name when the workflow is saved or imported, so a workflow that uses one
never activates. The [Code (JavaScript)](/guides/code-javascript/#what-is-refused-and-when)
page lists them.

Every bound on a script has a default and a key: its own running time, its
input, its returned items and its console output, its helper calls, its worker's
heap and how many scripts run at once. The [Code
(JavaScript)](/guides/code-javascript/#limits-and-configuration) page lists
them, along with the bounds that are fixed. A node may **tighten** the time
limit and can never raise it. The time limit charges the user's program only:
starting the engine, loading a library and handling the input and output are not
counted. So a limit reported for work that plainly does not take that long means
something has crept inside that clock. `code.javascript_enabled: false` turns
the node off: it is greyed out in the editor and every run is refused, naming
the key.

### Worker processes

goja cannot interrupt a single built-in call, and a built-in can be asked to
allocate or loop as far as a number tells it: `'x'.repeat(2**30)` is one call.
The runtime refuses the known cases up front with a `RangeError`, but a list of
known cases is a denylist, and a denylist cannot promise it is complete. So no
script runs in the server process. Each runs in a **worker**: the kilasflow
binary itself, started again by the server, holding one script at a time on a
fresh engine.

- The server keeps at most `code.javascript_max_concurrent` workers, starts
  them when a script needs one, reuses them, retires one that has been idle for
  five minutes, and replaces each after a thousand runs.
- A worker runs one tenant's scripts and never another's. A script whose
  tenant has no idle worker gets a fresh one, and when the server already
  keeps as many workers as it may, the worker that has been idle longest,
  another tenant's, is stopped to make room. A deployment without tenants is
  one group.
- The server prepares every job itself: the input is encoded and checked against
  its cap before a worker sees it. Nothing is run in the server. Validation
  parses a node's code there, and compiles it only to see that it compiles.
  While a script runs, the worker asks the server for what the code reads from
  other nodes, over the same pipes.
- The server trusts a worker only as far as its code could go. Every message
  of a job carries that job's nonce. The input's lineage and file references
  never leave the server: a worker hands back the code's results as the JSON
  the code returned, and the server decodes them itself, checking the output
  and console caps and every file a result names or gives inline as base64;
  the server, never the worker, stores a file given inline. A worker that
  breaks any of this fails its run with an engine fault and is never used
  again.
- A worker still running at twice its time limit plus five seconds is stuck in
  something its own clock cannot stop. The server kills it, and the run fails
  with the time-limit error. Cancelling an execution kills the worker running
  it.
- A worker that dies mid-run fails that run with the memory-limit error when it
  ran out of memory or was killed by the kernel, and with an engine fault
  naming its exit otherwise, which the server logs with the start and the end
  of what the worker wrote to stderr. The next run gets a fresh worker; the
  server is not involved.
- A worker's environment holds only the marker that makes it one,
  `GOMAXPROCS`, `GOMEMLIMIT`, `GOTRACEBACK`, and the server's `TZ` and
  `ZONEINFO` if set. It holds none of the server's configuration or secrets. It
  starts in `/` and exits when the server closes its stdin.
- On Linux, each worker also has an address-space limit of four times its heap
  ceiling plus 3 GiB, which turns an allocation no watchdog could stop into the
  worker failing to allocate; sets its `oom_score_adj` to 1000, so the kernel
  chooses a worker before the server when memory runs out; runs with
  `no_new_privs`; and is killed by the kernel if the server dies, even from
  inside a built-in that never reads its stdin again. The server makes itself
  undumpable, so its environment cannot be read through `/proc` by another
  process of its user, a worker included, and it leaves no core dump.

### What confines a worker

On Linux a worker is also a privilege boundary, as far as the kernel grants one.
What keeps a script from reading a file is first that the engine exposes nothing
that opens one; the layers below are for code that escaped the engine itself.

| Layer | What it takes away | Where it comes from |
| --- | --- | --- |
| User namespace | The worker is `nobody` (65534) in a user namespace of its own, with no capability, even over its own namespaces | the server, when it starts the worker |
| Own user | With `code.javascript_worker_uid` and `code.javascript_worker_gid` set, the worker runs as that user and group, with none of the server's groups, so the server's files are closed to it by their permissions too, as long as they are not world-readable, and it cannot signal the server or change its limits | the server; needs `CAP_SETUID` and `CAP_SETGID`, and the kilasflow binary executable by that user |
| PID namespace | The server and every other process have no number the worker could signal, trace, or change the limits of | the server |
| Network namespace | Only a loopback interface, and that down: no connection leaves the worker | the server |
| IPC namespace | No System V or POSIX queue or shared memory is shared with anything outside | the server |
| Own session | A signal to its own process group reaches only the worker | the server |
| Landlock | No file may be opened, created, removed, renamed or run, except reading the time zone database, so `Intl` and luxon zones still resolve; no tracing of a process outside the worker. From Linux 6.7 (landlock ABI 4) also no TCP connection or bind; from Linux 6.12 (ABI 6) also no signal to, and no abstract Unix socket of, a process outside the worker | the worker itself, before it reads its first job |
| Undumpable | No other process of the same user can trace it or read its memory through `/proc` | the worker itself |

The worker's pipes to the server are open before any of this, so jobs, the
questions a script asks and the helpers the server carries out for it
(`this.helpers.httpRequest` is made by the server, never by the worker) are
unaffected. A worker's cold start is about 8 ms with every layer in place, a
quarter of a millisecond more than without the namespaces, and a worker is
reused for up to a thousand jobs of the same tenant, so code that escaped the
engine and stayed in a worker never sees another tenant's jobs. A tenant's
script that finds no worker of its own pays that cold start once.

**What the kernel will not grant costs that layer and nothing else.** The server
asks for the strongest start first and falls back when the kernel refuses it.
Docker's default seccomp profile refuses user namespaces, for one. It keeps to
what it got once a worker has started with it, and asks for the stronger start
again every ten minutes, since a refusal can pass; a start that fails whatever
it asks for, such as a binary the worker may not run, gives nothing up. A worker
whose kernel has no landlock (before Linux 5.13, or with the LSM not enabled)
runs without it. The server logs once, when its first worker starts, which
layers are in place and which are missing and why:

```text
level=INFO msg="JavaScript workers are confined" active="user namespace, PID namespace, network namespace, IPC namespace, undumpable, landlock (files, TCP, signals)"
level=WARN msg="JavaScript workers are only partly confined" active="undumpable, landlock (files, TCP, signals)" missing="own user; PID namespace; network namespace; IPC namespace" why="the kernel refused a worker's own user, PID, network and IPC namespaces: operation not permitted"
```

A configured worker user is never given up. The server starts one worker as
that user when it boots and refuses to boot when it cannot, naming the keys; the
user must not be the server's own. Outside Linux
none of these layers exist, and the log says so once.

What the layers do not cover, so that nobody reads more into them:

- In a user namespace the worker is still the server's user to the host's
  filesystem. Landlock is what closes the server's files to it; where the kernel
  has no landlock, only a configured worker user does.
- Landlock does not govern connecting to a Unix socket by its path, such as a
  local database's. The network namespace does not either; a configured worker
  user whose permissions exclude the socket does.
- Where the kernel grants no PID namespace and no worker user is configured, the
  worker runs as the server's user. That is the case for the distroless image
  under Docker's default seccomp profile. Landlock then keeps its tracing to
  itself on any kernel, but its signals only from Linux 6.12: on older kernels
  such as 5.15, 6.1 or 6.6, code that escaped the engine could signal the
  server, and on any kernel it could change the server's resource limits. Close
  this by configuring a worker user, or by allowing user namespaces (a seccomp
  profile that allows `clone` with `CLONE_NEWUSER`).
- There is deliberately no seccomp filter. A system-call profile is left to a
  change written and reviewed by a person.

### Workers of the Node.js engine

With `code.javascript_engine: node` a worker is the operator's Node.js. The
server prepares each job, answers its questions and distrusts its results
exactly as above, a worker still serves one tenant, and every job still gets a
fresh VM. What changes is where the boundary is.

goja has no way to a file, a socket or a process, so code would first have to
break the engine. V8 inside Node.js is different: `node:vm`, which keeps one job
from another, is documented as no security mechanism, and code that gets out of
it is in a process with all of Node.js in it. KilasFlow removes the known ways
out and tests them, and does not rely on that. **The process is the boundary**,
so a worker of this engine starts only with every layer that can hold it:

| Layer | goja worker | Node.js worker |
| --- | --- | --- |
| User, PID, network and IPC namespaces, or a configured worker user with the last three | asked for, given up where the kernel refuses | required; the server does not boot without them |
| Landlock: no file, TCP or outside signal | used where the kernel has it | required; also allows reading and running the node executable, and reading its libraries, the loader's cache and `/etc/localtime` |
| `no_new_privs`, own session, dies with the server, `oom_score_adj` 1000 | yes | yes |
| Undumpable | yes | no: running node resets it. Landlock and the PID namespace keep other processes from tracing it, and it leaves no core dump |
| Memory past the heap ceiling | address-space limit of four times the ceiling plus 3 GiB | V8's heap limit at the ceiling; the server kills a worker whose own memory passes the ceiling plus 192 MiB; a data limit of twice the ceiling plus 1 GiB |
| Environment | the worker's marker and Go's settings, `TZ`, `ZONEINFO` | `LC_ALL` and `TZ` |
| Inside the engine | no host API at all | Node's permission model with nothing granted, no native addons, no WebAssembly, no code from strings outside the VM |

A test runs code outside the VM, where an escape would put it, and has it try to
read, list, create and remove files, read another process's environment, signal
the server, start a shell, load an addon and open TCP, UDP and Unix sockets.
Each is refused with Node's permission model on, and by the kernel alone with it
off. Changing the mode or the times of a file is the exception: the kernel layer
has no rule for those, so only the permission model, which is always on, refuses
them.

What is weaker than with goja, so that the choice is an informed one:

- An escape from the VM is likelier than one from goja, and lands in a process
  that can make any system call. There is no seccomp filter here either, so what
  stands between it and the host is the kernel's own correctness.
- Code that escaped can read the node executable and the libraries it loads, and
  start node again, inside the same confinement.
- Code that escaped can see and change later jobs of the same tenant on that
  worker, up to a thousand. With goja that is true too, after a harder escape.
- The memory limit is checked every ten milliseconds outside V8's heap, so a
  worker can pass it briefly, up to the data limit.
- Node.js and V8 are yours to keep patched. KilasFlow ships neither.

## The Coding Agent node

[Coding Agent](/guides/coding-agent/) (`kilasflow.codingAgent`) starts Claude
Code or OpenCode, programs of somebody else's that act on whatever they read. It
is off by default (`codingagent.mode`), and once on it is the widest thing a
workflow can do here. Every process of a run is treated as hostile.

| Layer | What it takes away |
| --- | --- |
| Landlock | Every file but the run's folder, home and scratch and the system's own programs; tracing and, from Linux 6.12, signalling a process outside the run. Refused below Linux 6.2 |
| Network namespace | Everything but a loopback interface that holds the run's proxies. Needs user namespaces or root; Docker's default seccomp profile allows neither |
| Landlock, by port | Where there is no namespace: every TCP port but the proxies' (from Linux 6.7), on any address |
| System call filter | Any socket but TCP, io_uring, tracing, the kernel's keyrings, extended attributes, setting the limits or the priority of another process, and calls newer than Linux 6.15. It lists what is refused and is not an allow list |
| Supervisor, asked by the filter | Changing the mode, the owner or the times of a file outside the run's folders, watching one, and, before Linux 6.12, signalling a process outside the run. Landlock does not see these. The supervisor finds the file itself and makes the change only inside the folders |
| Model proxy | The API key: the agent holds a token for this run that opens model calls alone. A run on the owner's own [subscription](/guides/coding-agent/#your-own-subscription) goes without: the agent's program holds that sign-in, one workspace of one person may use it, and it stops at editing files unless the operator raises that |
| Tool server | The credentials of connected tools: the agent asks for a call, which runs in KilasFlow under the rules above, and is told the answer. It lists the connected tools alone and ends with the run |
| Skills | What a run is told besides its prompt: the connected ones at the commit named, without the tools and hooks their front matter asks for |
| Supervisor | Outliving the run: every descendant is killed when it ends, is cancelled, or the server dies |
| The node | Permission and commands from an expression; embed sessions and scoped API keys |

Agents of one machine share its user, its disk and its memory. The
[guide](/guides/coding-agent/#what-does-not) says what is left open and when.

## The Execute Command node

[Execute Command](/guides/execute-command/) (`kilasflow.executeCommand`) runs a
command on the server. In the server's own workspace that is a shell for its
owner, with the server user's own reach, and the boundary is who has an account
there: it runs nothing until the server has its owner, nor by itself on one that
ever ran without a sign-in (`commands.mode`), and embed sessions and scoped API keys
never have it. Every other tenant is without it
until the operator grants it by name, and its commands are then treated as
hostile.

| Layer | What it takes away, in a customer's workspace |
| --- | --- |
| Landlock | Every file but the tenant's folder, a temporary folder and the system's own programs; signals to, and tracing of, other processes. Refused below Linux 6.12 |
| Network | All of it: an empty network namespace, or no TCP port on any address where the kernel gives none |
| System call filter, the one of the Coding Agent | Every other kind of socket, io_uring and the kernel's keyrings; changing the mode, owner or times of a file outside its folder; another process's limits and priority; memory that no process is counted for |
| Supervisor, in every workspace | Outliving the command: all it started ends with it, at a limit, a cancel or the server's death |
| Limits, in every workspace | Time, output, memory, processes, and commands at once |
| The environment, in every workspace | The server's own variables |

It is refused when the server runs as root. Disk space and processor time are the
operator's to bound, as the [guide](/guides/execute-command/#give-it-to-a-customers-workspace)
says. An expression in a command line is read by the shell; the node's variables
and arguments are not.

## Expressions

A node parameter cannot become code. The [expression grammar](/concepts/expressions/)
starts from a fixed set of roots such as `$json`, and allows field reads,
operators and calls to functions on a closed list. It has no statements, no
assignment and no access to the host. No denylist blocks `require('fs')`: it
cannot be written. Unknown functions fail at parse time,
which means at save time. An expression holds at most 128 KiB of text and nests
at most 1,000 levels deep; a longer or deeper one is refused. An evaluation stops
after 10 million steps and fails its
node, and `repeat`, `padStart` and `padEnd` build at most 16 MiB of text, so an
expression cannot hold a worker or exhaust the server's memory.

`$env` exposes only variables prefixed `KILASFLOW_WORKFLOW_ENV_`, so a workflow
cannot read the database DSN or the credential master key out of the process
environment. The allowlist is built once at composition; nothing reads
`os.Environ()` during execution.

## Node packs that carry code

Most [node packs](/reference/node-packs/) are a description: the server makes their
requests itself, under the policy above. A pack with a WebAssembly module runs it in
the same sandbox as the Go Code node, with only the host functions its manifest asks
for: `http`, which goes through the same policy and scopes, and reading or writing
the run's binary data. See [Build a WASM module pack](/guides/wasm-module-pack/).

## Files on the server's disk

The **Read/Write Files from Disk** node is the only one that reads or writes the
server's own files, and it is off until you set
[`files.root`](/operate/configuration-reference/#filesroot). Each tenant then works
in a folder of its own below that directory, and a leading `/` in a path means that
folder. A `..` or a symbolic link that leads out of it is refused. The node keeps no
disk quota, so set one on the volume, and leave the setting empty on a shared
server unless every tenant may keep files there.

## A bug in a node

Every node runs behind a guard. If its code panics, that node fails with "the
node stopped because of a bug in KilasFlow", and the server and every other run
go on. **On Error** and the error workflow apply as for any failure. The node is
not tried again, even with **Retry on Fail**, because it may have sent something
already. The details are in the server's log, under `panicked`, and nowhere else.

Go gives no way to survive a few faults: running out of memory, a stack
overflow, and a library's own goroutine that panics. Those end the process. Its
runs are taken up again once their leases expire, here or on another server. A
run starts at most three times, so one that ends the server each time then
fails with `execution.crashed`. Give the process a memory limit and let your
orchestrator restart it.

## Payloads

Binary payloads are bounded by `binary.max_bytes`, default 16 MiB, and an
oversized write is refused rather than truncated. The store is scoped to the
tenant and execution before an executor sees it. Every path segment (tenant,
execution and reference ID alike) is validated against a conservative pattern,
wherever it came from.

An unset `binary.root` disables payload storage entirely, and a node that needs
it fails with a message saying so rather than silently dropping an attachment.

## Inbound requests

The [webhook surface](/concepts/webhooks/) bounds the request body at 1 MiB
(`webhook.max_body_bytes`) and the synchronous response wait at 30 seconds
(`webhook.response_timeout`). Route identifiers carry 128 bits of entropy from
`crypto/rand`, and every kind of miss returns an identical `404`. Every answer
the surface sends carries a `Content-Security-Policy` sandbox without
`allow-same-origin`, so a page a workflow returns runs in an opaque origin rather
than as the instance, and a workflow-set policy cannot loosen it: see [responses
render sandboxed](/concepts/webhooks/#responses-render-sandboxed).

## What is *not* defended

These are as important as the list above.

**A server can still run without a sign-in**: one that did so before 0.2.0, until it
has an owner, and any with `auth.enabled: false`. Reaching the port is then
equivalent to being an administrator, and the server logs that on every boot. A new
server asks its first visitor to create the owner. See
[who can use the server](/operate/security/#who-can-use-the-server).

**Most of the API has no rate limit.** What starts work does: by default a tenant
may start 120 manual runs, receive 600 webhook deliveries and publish 600 events a
minute, and more than that answers `429`
([settings](/operate/configuration-reference/#ratelimitrun_per_minute)). A tenant
with 10,000 runs waiting in the queue gets `429` for further webhook deliveries
until some have started
([`execution.max_queued_per_tenant`](/operate/configuration-reference/#executionmax_queued_per_tenant)).
Sign-in
allows ten attempts a minute per account and per address, and caps how many
password hashes are computed at once. Reads and edits through the API are not
limited.

**Execution retention is off by default.** `execution.retention` deletes a
finished execution, with its node runs and its stored payloads, once it has been
finished for longer than the configured age, and a pruner sweeps every fifteen
minutes. Zero, the default, keeps everything: history grows without bound and
every input and output a workflow ever handled stays readable. Two things that
are not retention policies are easy to confuse with one: reclaiming an expired
lease deletes that execution's node runs so the recovered attempt can rewrite
them, and a suspension keeps the checkpoint it will resume from.

**A recovered execution re-runs from the beginning.** A suspension is the only
thing that carries a checkpoint; a worker that died mid-run is reclaimed and
restarts the graph, so a workflow with non-idempotent side effects can perform
them twice. After two hand-offs the execution is settled `failed` rather than run
again, which bounds the repeats but not the first duplication.

**A wait no longer holds a worker, but it does hold a row.** A `Wait` node parks
the execution in storage, with status `waiting`, no worker and no lease. A pause
of hours costs a row rather than a slot, and the pool of
`execution.max_concurrent` (10 by default) stays free for other runs. What is
bounded is the suspension: seven days at most, and a call-resumed wait that
nobody answers fails by name at its own deadline. A run's own budget is still
`execution.default_timeout` (2 minutes) unless the workflow names its own
`settings.executionTimeout`.

**The tenant's own writers can exfiltrate any unscoped credential in their
tenant.** No credential endpoint returns a plaintext secret: reads come back
redacted, and the one path that decrypts is called only by the runtime. But a
dashboard user or a tenant-wide API key that can author and run a workflow can
point a credential at a host they control and read it off the wire, subject only
to that credential's allowed domains (its type's default when none were saved)
and the egress policy. A generic HTTP credential saved with no allowed domains
is therefore readable by anyone with that access. Grant the access on that
basis, or scope the credential.

The two narrowed callers are held back from exactly this. An
[embed session](/concepts/tenancy-and-embedding/) and a scoped API key may not
save, publish, restore, run or retry a document that attaches an unscoped
credential, and a credential they may attach is refused at every host outside
its scope whatever URL they type. The rule does not try to predict which host a
node will reach, because an expression in a URL decides that at run time. It
asks instead that every credential such a caller's document carries be bounded.

**Redis Chat Memory keys are the session key, unprefixed.** For n8n
compatibility the Redis Chat Memory node writes a conversation to the Redis key
named by its Session Key exactly as it resolves, with no tenant, workflow or
node prefix, and neither it nor n8n's node has a key-prefix option. Isolation
comes only from the credential: the node reaches the host and database the
executing tenant's own credential names, so tenants that share a Redis
server must each have a separate credential pointing at a separate database
(`database` on the credential), a separate server, or a Redis ACL user limited
to that tenant's key pattern. Within one database the key is whatever the
session id resolves to, and the default Session Key, and "Connected Chat
Trigger Node", take it from the chat client: an end user who chooses it can
read the list under any key, append to it, and with a Chat Memory Manager that
deletes, remove it. Choose "Define below" and write a prefix into the
expression (`acme:chat:{{ $json.sessionId }}`) whenever the database holds
anything else. Simple Memory has none of this exposure: it is keyed by tenant,
workflow and session in the server's own database, and bounded per tenant by
`ai.max_memory_messages_per_tenant`.

**Storage keeps what the caller sent.** Redaction is a read-surface guarantee:
API responses, the live event feed and the inspector withhold credential keys and
normalise header names, but a raw table dump, a database backup or a support
export carries inbound trigger headers and bodies exactly as they arrived, with
one exception: the header a Header-auth trigger verified is withheld by the name
its credential gives before the delivery is stored, since that value is the
shared secret. See [the security posture](/operate/security/) for what that asks
of an operator.

## Configuration is generated from the code

`config.example.yaml` and
[the configuration reference](/operate/configuration-reference/) are generated
from the `Config` structs by `make generate-config-reference`, not written by
hand, so every section the code defines appears in both. The pages on this site
name the keys they rely on rather than reproducing the list. A struct change
with no regenerated pair fails `make generate-config-reference-check`, which is
what stops a list like this one from silently going stale.

## Source

`internal/safehttp/safehttp.go` (`Policy.CheckURL`, `Policy.CheckAddress`,
`ReadBody`, and the `DialContext` and `CheckRedirect` closures `NewClient`
builds), `internal/safehttp/redact.go` (`RedactError`),
`internal/sqlnode/sqlnode.go` (`Guard`,
`sqlitePath`, `Ceiling`), `internal/runcode/` (the wazero sandbox and its
limits), `internal/credentials/credentials.go` (`AllowsHost`),
`internal/credentials/scope.go` (default scopes and `Unscoped`),
`internal/api/handlers/embedscope.go` (`confinedDocumentProblem`),
`internal/binary/binary.go`, `internal/expression/doc.go`,
`internal/repository/execution_retention.go` (`PruneExpired`),
`internal/engine/wait_service.go` (suspension, resume and the wait sweep),
`internal/api/middleware/loginlimit.go` (the sign-in limiter),
`cmd/kilasflow/main.go` (`outboundPolicy`, `databaseGuard`,
`workflowEnvironment`, `nodeAvailability`).
