---
title: Architecture
description: What is inside the one KilasFlow process, and which part of the code may call which.
sidebar:
  order: 1
---

KilasFlow is one Go program with one database. Read this if you want to change its code. To
build workflows, read [How a run works](/concepts/execution-model/).

## One process

The program does three things:

- It serves the HTTP API under `/api/v1`. The OpenAPI document is generated from the Go types
  that serve it, with [huma](https://huma.rocks).
- It runs your workflows. A pool of workers takes queued runs from the database. A webhook or an
  API endpoint starts its run at once when a place is free.
- It serves the editor, a SvelteKit app compiled into the program. A change to the editor needs a
  new build.

On PostgreSQL you can [split it](/operate/deployment/) into processes with `--role api` and
`--role worker`. The default is `both`.

## Layers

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

- `internal/engine` imports neither `internal/api` nor `gorm.io/gorm` nor an agent framework. It
  reaches storage through interfaces it declares itself, and AI models through `internal/ai`.
- `internal/workflow` does not know the node registry. It declares a `Catalog` interface, and the
  registry fulfils it.
- Every repository call that serves a tenant takes a `TenantScope` as its first argument. See [What
  separates tenants](/concepts/tenancy-and-embedding/).

Everything is put together once, at start, in `cmd/kilasflow/main.go`: the nodes, the packs, the
outbound rules and the database guard. A wrong binding stops the server there. [The node
registry](/concepts/node-registry/#where-nodes-come-from) lists those errors.

## Storage

The default is SQLite in `./data/kilasflow.db`, through a driver in pure Go, so the program needs
no cgo. Use PostgreSQL for more than one process. Workflows can also connect to MySQL and MariaDB,
but KilasFlow never keeps its own data there.

The schema is numbered SQL files under `migrations/`, one directory for each database. Nothing is
derived from Go types, so you can read a migration before it runs.

SQL nodes never get KilasFlow's own connection. They open theirs from a credential, and [a
guard](/concepts/safety-boundaries/#databases) refuses one that points at KilasFlow's database.

## The workflow document

KilasFlow runs only its own format, defined in `internal/workflow`. `internal/interop/n8n` converts
n8n's JSON on import and export. It uses no n8n package or code.

An imported document has to survive an export, so the format keeps n8n's names. Among them are its
connection types, `typeVersion` as a JSON number, and `__rl` in a resource locator.

## No outside requests

The API reference at `/docs` and the editor's fonts are part of the program, so both work without
internet. A strict `Content-Security-Policy` blocks what the reference page would still load. The
fonts are Atkinson Hyperlegible Next and, for expressions and code, JetBrains Mono, both under the
SIL Open Font License 1.1. Their licences are served at
`/vendor/fonts/atkinson-hyperlegible-next-LICENSE.txt` and
`/vendor/fonts/jetbrains-mono-LICENSE.txt`.

## Package map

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
  signin/               whether the server asks for a sign-in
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
  consumer/             runs the triggers that read a message broker (RabbitMQ, Kafka)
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
  rabbitmq/             the RabbitMQ client, which checks what the broker sends
  kafkaclient/          the Kafka client, which checks every broker and what it sends
  awssigv4/, jwtkey/    signing AWS requests, and reading a JWT credential's key
  runcode/              compiles and executes user-supplied Go for the Code node
  jsrun/                runs Code-node JavaScript on an embedded engine, with n8n's globals
  jsworker/             the worker processes that JavaScript runs in, apart from the server
  ai/                   agent contracts and the built-in tool loop
  codingagent/          runs Claude Code or OpenCode for the Coding Agent node
  hostcommand/          runs programs for the Execute Command node
  interop/n8n/          converts between n8n workflow JSON and our document
  cli/                  the agent CLI verbs the binary serves besides `serve`
  mcp/                  the Model Context Protocol adapter over those verbs
  skills/               reads the agent skills bundle at skills/
  guardrails/           checks for invariants no single package owns

nodes/                  the built-in node definitions and executors
pkg/sdk/                the Go module authors of WebAssembly node packs build against
packs/                  declarative node packs: WAHA (generated) and Telegram (hand-written)
sidecar/                the JavaScript sidecar process for community nodes
third_party/            vendored upstream specs the packs are generated from, the JavaScript engine and the Code node's JS libraries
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
