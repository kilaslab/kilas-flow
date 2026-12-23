---
title: Architecture
description: What is inside the one KilasFlow process, and which part may call which.
sidebar:
  order: 1
---

You run KilasFlow as one program. It answers the HTTP API, runs your workflows
and serves the editor, and it keeps its data in one database.

You need the details below if you want to change KilasFlow, or to know what is
inside the thing you deploy. To build workflows or embed the editor you don't:
read [How a run works](/concepts/execution-model/) instead.

One rule shapes the code. The part that runs workflows, the engine, knows
nothing about the HTTP API or about the database library. The API calls the
engine, and the engine reaches storage only through interfaces it declares
itself.

## One process

KilasFlow is a single Go binary that does three things at once.

It serves an HTTP API under `/api/v1`, built with [huma](https://huma.rocks) so
that the OpenAPI document is generated from the same Go types that serve the
requests. It runs a pool of worker goroutines that claim queued executions from
the database and run them, and starts the run of a webhook or an API endpoint at
once when it has a place free. And it serves the editor: a SvelteKit application
compiled to static files and embedded with `//go:embed all:dist` in
`internal/web`, so the API and the user interface arrive on the same origin from
the same process.

The `all:` prefix in that embed directive is load-bearing rather than
decorative. Without it, `go:embed` skips every path whose name begins with `_`,
and SvelteKit puts all of its JavaScript and CSS in an `_app` directory. A plain
`dist` pattern would compile cleanly and produce a binary that serves
`index.html` with no assets behind it.

On PostgreSQL the same binary can also run split, some processes with `--role api`
and some with `--role worker`; see [Deployment](/operate/deployment/). The default
is `both`.

There is no separate frontend to deploy, no reverse proxy to configure between
the two halves, and no CORS to reason about in the default deployment. The cost
is that a frontend change requires a rebuild of the binary, which is why the
documentation site you are reading is deliberately *not* part of that tree.

## The layers, and the rule that keeps them apart

```
  HTTP  ──▶  internal/api        transport: huma operations, middleware, /docs
             internal/api/handlers
                    │
                    ▼
             internal/engine     execution: the runner, the worker pool
             internal/workflow   the document, the compiler, the IR
             internal/node       the node catalogue
             nodes/              the built-in node implementations
                    │  (repository interfaces)
                    ▼
             internal/repository GORM implementations, tenant-scoped
             internal/database   connection, migrations
```

The engine's package comment states the constraint directly: `internal/engine`
must not import `internal/api`, must not import `gorm.io/gorm`, and must not
import the agent framework. Transport is a caller rather than a dependency;
persistence is reached through repository-shaped interfaces declared in
`internal/engine` itself; the AI runtime is reached through `internal/ai`.

That is not architectural decoration. It is what makes the engine testable
without a database and what lets either the ORM or the agent framework be
replaced without touching execution semantics. `internal/workflow` is subject to
the same discipline in the other direction: it declares a `Catalog` interface
that the node registry satisfies, so the document model never depends on the
catalogue of nodes it validates against.

## Composition happens once, at boot

Almost everything interesting about a running instance is decided in
`cmd/kilasflow/main.go`, in an order that matters. The node registry is
assembled there, built-ins first and then the generated packs, and is read-only
for the rest of the process's life. The executor registry, the outbound HTTP
policy, the database guard and the option loaders are all built and bound in the
same pass.

The reason to do it there rather than lazily is that a wrong binding should be a
startup failure rather than a runtime one. Several checks exist purely to
enforce that:

- A pack bound to an executor this server has not installed is refused at
  registration rather than at its first request, and a node type and version
  registered twice is refused with both sources named.
- Every webhook lifecycle hook a registered trigger declares is verified to have
  an implementation bound, once the packs and the built-ins have both
  registered. A trigger declaring a hook nobody registered would otherwise save,
  activate, and silently never register itself with the remote service.
- Enabling authentication with no signing key configured refuses to start,
  because the alternative is a server that answers every request with `401` and
  that nobody can reach to fix.

One thing is checked on each request instead of at boot: node availability,
which is whether this deployment can run a given node type. A distroless image
carries no Go toolchain, so it cannot build a Code node, and that is reported
through the node catalogue's `unavailable` field so the editor can say so before
a workflow is saved.

## Persistence

Storage defaults to SQLite at `./data/kilasflow.db` through a pure-Go driver, so
the binary has no cgo dependency and no database to install. PostgreSQL is the
supported alternative, and the only one, for a deployment that needs more than
one process against the same data. A *workflow* can also reach MySQL and MariaDB
databases through the SQL nodes, but the engine never keeps its own data in
them.

`internal/database` opens exactly one handle and is explicit that it is never
exposed to workflows. The SQL nodes build their connections from credential
fields through `database/sql`; there is no default, inferred or selectable
connection they could name, and a node never sees a DSN at all. That structural
separation is the primary defence, and the path guard described under
[safety boundaries](/concepts/safety-boundaries/) is the backstop for the one
case where a SQLite file path could coincidentally point at KilasFlow's own.

Schema changes are numbered SQL files under `migrations/`, one directory per
dialect, run by a hand-written runner in `internal/database/migrate.go`. Nothing
reflects over Go structs to derive a schema: the schema is whatever the
checked-in SQL says it is, which is the only form an operator can review before
letting it run against a database they share with something else.

Everything above the repository layer depends on repository *interfaces* rather
than on the GORM handle, and every repository operation takes a `TenantScope` as
its first argument. See [tenancy and embedding](/concepts/tenancy-and-embedding/)
for what that scope is and where it comes from.

## The workflow document is ours

KilasFlow defines its own canonical workflow document in `internal/workflow`, and
never executes any other format. `internal/interop/n8n` converts n8n's JSON into
that document on import and back on export. It does nothing else, and the
project depends on no n8n package at run time.

This is a licensing decision as much as a technical one. Reimplementing the
interchange format is what lets KilasFlow read and write n8n workflow JSON under
Apache-2.0 without containing any n8n code. You will notice one consequence
everywhere in these pages: the format's conventions are kept exactly, because a
document has to survive a round trip through this server unchanged. Thirteen
connection channel names are spelled as n8n spells them (a fourteenth, `ai_skill`,
is KilasFlow's own), `typeVersion` stays a JSON number, and a resource locator
keeps its `__rl` sentinel.

## The API reference page is self-hosted

`/docs` is rendered by `internal/docspage` rather than by Huma's built-in
endpoint, because every built-in renderer loads its JavaScript from unpkg. The
Scalar bundle is copied out of `node_modules` into the frontend build by
`web/scripts/vendor-docs.mjs` (on install and before every build), and a strict
`Content-Security-Policy` on the response blocks the webfont and registry calls
Scalar still attempts at runtime.

The result is a documentation page that makes **zero external requests**. It
works air-gapped, and an embedding customer's traffic never reaches a third
party. `TestDocsUIHasNoExternalDependencies` guards the page; the CSP guards the
runtime. The cost is the size of the bundle `vendor-docs.mjs` reports, about 3.6
MB of the binary. A binary built without a frontend build serves a fallback page
pointing at the raw specification rather than a blank screen.

The editor's fonts are self-hosted for the same reason. Atkinson Hyperlegible
Next and Atkinson Hyperlegible Mono come from their `@fontsource-variable`
packages into the frontend build, and so into the binary: 52 KB of woff2 for a
page in a Latin script, and another 30 KB when it holds Latin Extended letters.
They are under the SIL Open Font License 1.1, and the same script copies their
licence texts into the build, served at
`/vendor/fonts/atkinson-hyperlegible-next-LICENSE.txt` and
`/vendor/fonts/atkinson-hyperlegible-mono-LICENSE.txt`.

## Package map

The concept pages name the packages they draw on; this is the same tree read
top-down, for a contributor looking for where something lives.

```
cmd/kilasflow/          entrypoint; wiring only
cmd/nodepackgen/        generates a node pack from an OpenAPI document
internal/
  api/                  HTTP transport, routes, generated OpenAPI, docs page
  api/handlers/         the operations under /api/v1
  docspage/             renders the API reference pages from one OpenAPI document
  api/middleware/       request identity, access logging, panic recovery
  config/               layered configuration
  database/             GORM setup for SQLite and PostgreSQL
  repository/           persistence interfaces and their GORM implementations
  web/                  embeds and serves the built SPA

  workflow/             the canonical workflow document: shape, validation, versions
  node/                 the node contract and the registry
  property/             the description language for a configurable field
  engine/               executes a compiled workflow graph
  execution/            a run and its per-node runs
  events/               the execution event contract and the in-process broker
  expression/           evaluates the `{{ … }}` templates a parameter may carry
  conditions/           the filter language IF, Filter and Switch share
  datetime/             the one place instants become text and text becomes instants
  binary/               payload storage for items that refer to files

  credentials/          stores and resolves the secrets workflows reference
  auth/                 sessions, API keys and the principal a request carries
  datastore/            the workflow-facing data store: columns, rows, filters, files
  activation/           the one path that switches a workflow on and off
  webhook/              maps an inbound request to its workflow and trigger node
  endpoints/            serves API endpoints; endpointcrud, endpointdocs, endpointlog,
                        apiroute and apischema belong to it
  chatfiles/            the files a public chat message brings
  chatwidget/           serves the browser chat widget
  scheduler/            runs cron-triggered workflows
  poller/               runs the triggers that ask a service for news (Gmail, Drive, RSS)
  consumer/             keeps the triggers running that read a message broker (RabbitMQ, Kafka)
  hostevents/           starts workflows on the events a host publishes
  triggerfilter/        decides whether a trigger's item starts a run
  tools/                runs a workflow as a tool of the host's own agent
  outbound/             delivers signed events to a tenant's address
  embed/                issues and validates iframe editor sessions
  tenantsettings/       the per-tenant settings; tenantlimits holds the plan quotas
  tenantpurge/          deletes a tenant and everything it owns
  ratelimit/            the per-tenant allowance for runs, deliveries and events
  idempotency/          makes a retried request run once
  metrics/              the series a scraper reads
  safehttp/             outbound clients that refuse to reach internal infrastructure

  routing/              interprets declarative node metadata as an HTTP request
  nodepack/             the on-disk format of a node pack, and the loader
  packinstall/          installs, removes and lists packs in a server's packs directory
  wasmpack/             community node packs compiled to WebAssembly
  sidecarnode/          programmatic community nodes run in the JavaScript sidecar
  loadoptions/          resolves a property's selectable values at edit time
  sqlbuild/             turns a described operation into a bound SQL statement
  sqlguard/             decides whether a text is one SQL statement the server will send
  sqlnode/              connects workflows to databases the user configures
  redisclient/, mail/   the Redis, SMTP and IMAP clients, under the outbound policy
  rabbitmq/             the RabbitMQ consumer, and the guard between it and the broker
  kafkaclient/          the Kafka consumer, its guarded dial and what a cluster may bring into memory
  awssigv4/, jwtkey/    signing AWS requests, and reading a JWT credential's key
  runcode/              compiles and executes user-supplied Go for the Code node
  jsrun/                runs Code-node JavaScript on an embedded engine, with n8n's globals
  jsworker/             the worker processes that JavaScript runs in, apart from the server
  ai/                   agent contracts and the built-in tool loop
  codingagent/          runs Claude Code or OpenCode for the Coding Agent node
  interop/n8n/          converts between n8n workflow JSON and our document
  cli/                  the agent CLI verbs the binary serves besides `serve`
  mcp/                  the Model Context Protocol adapter over those verbs
  skills/               reads the agent skills bundle at skills/
  guardrails/           checks for invariants no single package owns

nodes/                  the built-in node definitions and executors
pkg/sdk/                the Go module authors of WebAssembly node packs build against
packs/                  declarative node packs — WAHA (generated), Telegram (hand-written); GOWA is an importer mapping with no pack yet
sidecar/                the JavaScript sidecar process for community nodes
third_party/            vendored upstream specs the packs are generated from, and the Code node's JS libraries
sdk/                    @kilaslab/flow-sdk, the TypeScript host SDK
sdk-react/, sdk-vue/, sdk-svelte/   the embedding components for each framework
sdk-chat/               @kilaslab/flow-chat, the chat widget's source
examples/               two example host apps
skills/                 the agent skills bundle embedded in the binary
schemas/                the published workflow JSON Schema
web/                    SvelteKit SPA (the editor)
docs/                   this documentation site
e2e/                    Playwright suites against a real binary
```

The AI nodes run on `ai.LoopRuntime`, a deterministic tool loop behind the
`ai.AgentRuntime` interface. Microsoft Agent Framework for Go and CloudWeGo's
Eino were both tried behind that interface and left out: neither did something
the loop lacks, and each brought its own dependencies and its own way of keeping
a conversation. A framework that earns its place goes in a package of its own and
nowhere else.

## Where to go next

[The execution model](/concepts/execution-model/) is the page to read first: it
follows one workflow from a trigger through the queue to a recorded execution,
and everything else here is a detail of some step in it.

## Source

`cmd/kilasflow/main.go`, `internal/engine/doc.go`, `internal/web/embed.go`,
`internal/database/database.go`, `internal/database/migrate.go`,
`internal/workflow/doc.go`, `internal/interop/n8n/n8n.go`.
