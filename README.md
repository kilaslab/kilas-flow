<h1 align="center">KilasFlow</h1>

<p align="center">
  <strong>The embeddable, Apache-2.0 workflow engine and API builder.</strong><br>
  Imports, runs and exports n8n workflows, on one Go binary you can put inside your own product.
</p>

<p align="center">
  <a href="https://github.com/kilaslab/kilas-flow/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/kilaslab/kilas-flow/actions/workflows/ci.yml/badge.svg"></a>
  <a href="https://github.com/kilaslab/kilas-flow/tags"><img alt="Latest release" src="https://img.shields.io/github/v/tag/kilaslab/kilas-flow?filter=v*&sort=semver&include_prereleases&label=release"></a>
  <a href="https://www.npmjs.com/package/@kilaslab/flow-sdk"><img alt="@kilaslab/flow-sdk on npm" src="https://img.shields.io/npm/v/@kilaslab/flow-sdk?label=%40kilaslab%2Fflow-sdk"></a>
  <a href="go.mod"><img alt="Go 1.27" src="https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white"></a>
  <a href="LICENSE"><img alt="License: Apache-2.0" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  <a href="https://kilaslab.github.io/kilas-flow/">Docs</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#build-an-api">API builder</a> ·
  <a href="#put-a-chat-on-your-site">Chat</a> ·
  <a href="#embed-it-in-your-product">Embed</a> ·
  <a href="CHANGELOG.md">Changelog</a>
</p>

![The KilasFlow editor after a run: an AI agent with a model, memory and a stock-check tool on the canvas, with the chat it answered and its logs docked underneath](.github/assets/editor.png)

KilasFlow is a visual workflow engine. You draw a workflow on a canvas: a trigger
(webhook, API endpoint, schedule, form, chat, Gmail, Slack, Telegram, WhatsApp
and more), then nodes that call APIs, query databases, branch, loop, wait for a
person, or run an AI agent with tools and memory. Every run goes through a durable queue,
and by default every node's input and output is kept so you can inspect it
afterwards.

## Why KilasFlow

- **Embed it, under your brand.** Signed iframe sessions, per-tenant scoping,
  white-label branding, and React, Vue, Svelte and plain TypeScript SDKs. Your
  customers build automations inside your app, with no KilasFlow account of
  their own.
- **Bring your n8n workflows.** Import n8n workflow JSON, run it with the same
  expressions (`{{ $json.email }}`), items and paired-item lineage, and export
  it back. After an
  import, a report names what you have to change.
- **Build APIs, not only automations.** An API Endpoint trigger turns a
  workflow into a route such as `GET /v1/orders/:id`, with auth, validation,
  rate limits and an OpenAPI document generated for you.
- **AI agents.** Agents and chains with tools, memory, structured output and
  RAG. An agent can give work to other agents, wait for a person before a tool
  runs, and use the model your rules choose for each item. They run on
  OpenAI-compatible (OpenAI, OpenRouter, Ollama), Anthropic, Azure OpenAI and
  Hugging Face models, with MCP as both a client and a server.
- **A chat for any workflow.** Make a Chat Trigger public and it answers on a
  page KilasFlow hosts, or in a widget on your own site.
- **One binary, nothing else to run.** The API, the workers and the editor are
  one Go binary. SQLite by default, PostgreSQL when you need it; the queue is a
  database table, so there is no Redis or message broker to operate.
- **Fast, and light to run.** In a [comparison with n8n
  3.7.6](https://kilaslab.github.io/kilas-flow/operate/capacity/) on two Xeon
  cores and 4 GiB, one process each, KilasFlow was faster in all 14 workflows: 38
  times for the smallest webhook, 3 times with 10,000 items, 1.2 times for a Code
  node with heavy arithmetic. It was ready in 0.5 s against 12 s and used 29 MiB
  idle against 363 MiB. It runs in 256 MiB, where n8n does not start. It answers
  runs that only compute before it saves them, so a server that is killed can lose
  the history of the last 0.2 seconds; n8n writes a row first. Scripts made of
  many small functions or objects are 5 to 15 times faster on Node.js, which
  KilasFlow can use too, as an opt-in, and with 500 KB payloads its peak memory
  was higher than n8n's. The page has every figure and the method (measured on 28
  December 2026).
- **API-first and agent-friendly.** Everything the editor does is an `/api/v1`
  operation described by OpenAPI 3.1, and the same binary is a CLI and an MCP
  server, so coding agents can drive it.
- **Apache-2.0, with no n8n code.** Embed it, white-label it, resell it.

## What's new since 0.1.0

Everything below came after `v0.1.0`, the first release, and is on `main`, which
the [quick start](#quick-start) builds. The [changelog](CHANGELOG.md) has the
full list by version, and the
[tags page](https://github.com/kilaslab/kilas-flow/tags) shows which versions you
can pull.

**Chat**
- A public Chat Trigger: a hosted chat page, or a `<kilasflow-chat>` widget
  that every instance serves, with streaming answers, file uploads, earlier
  messages, and basic auth or a KilasFlow sign-in.
- Respond to Chat sends messages while the run is still working, or asks a
  question and waits for the answer.
- The editor's test chat sits in a dock under the canvas, next to the logs of
  the run it started.

**API builder**
- API Endpoint trigger: one method on one path, with authentication (basic,
  header, JWT, endpoint keys, HMAC signatures), CORS origins, IP allow-lists and
  per-caller rate limits.
- JSON Schema validation of body, query and path, and an OpenAPI 3.1 document
  built from the same settings, optionally published as a docs page.
- **Create REST API** turns a data table into CRUD routes in one click.
- AI answers can stream to the caller as server-sent events, and an **API** page
  shows requests, errors and p50/p95 latency per route.
- An endpoint can run its workflow in memory and save it after it has answered,
  for routes where speed matters more than surviving a crash.
- Sign-up and log-in without code: password hashing, a JWT node, and answers
  that set cookies.
- Files in requests and forms, and live updates that a web page listens to.

**Embedding**
- React, Vue and Svelte components for the editor, the run history and the data
  table grid, with a token refresh that keeps the canvas open.
- Workspace sessions: a customer's folder of workflows, keyed by your own
  metadata, with an allow-list of node types.
- Per-tenant limits, such as runs per month, and usage metering (runs, node runs, LLM
  calls and tokens).
- Two complete example apps, in Next.js and SvelteKit.
- Node packs for your own product: triggers for the events your host publishes,
  and workflows your product's AI agent can call as tools.

**AI agents**
- An agent can hand work to other agents, run several tools at once, plan a long
  task, and switch to a fallback model when the first one fails.
- Human Review holds a tool until a person says yes, on a page, in the chat, on
  Telegram or by mail.
- Limits on tool calls, tokens and cost for each item, a summary of long
  conversations, and rules that choose the model.

**Nodes and n8n import**

<!-- generated:node-types -->
A default install has 165 node types.
<!-- /generated:node-types -->

- New apps include Notion, Microsoft Excel 365, Google Calendar, Docs, Tasks and
  Analytics, GitHub, Airtable, Supabase, Reddit, Hacker News, WordPress, YouTube
  and LinkedIn; Slack also signs in with OAuth2.
- New AI nodes include Anthropic, Azure OpenAI and Hugging Face models; Pinecone,
  Qdrant and Supabase vector stores with Cohere reranking; Postgres and Redis chat
  memory; and the MCP Server Trigger.
- A Coding Agent node runs Claude Code or OpenCode on a folder, with memory,
  tools and skills. It is off until you turn it on.
- Code nodes can run on your own Node.js instead of the built-in engine, which has become
  several times faster at loops and JSON.
- Expressions read regular expressions, `new Date()` and small functions.
- Gmail, Telegram and any SMTP mailbox can send a message and wait for the
  person's answer.
- Mail, Google and RSS triggers look for new items on the days and hours you set.
- RabbitMQ and Kafka triggers start a run for each message, and the Database
  Transaction node saves several steps as a whole.
- A loop can go back through an If, with no Loop Over Items node (at most 100
  passes).
- The import dialog maps the sub-workflows a file calls, and the import report
  attaches missing credentials in place.

**Editor**
- A node view with Input, parameters and Output side by side, run data as a
  table, JSON or schema, and fields you drag into parameters.
- Expressions show their result as you type, and required fields that are empty
  are marked while you edit.
- A trigger that can't reach its service says so, with what is wrong.
- A visual pass over the canvas, menus, dialogs and pickers in both themes, with
  visual regression tests in CI.

**CLI and MCP**
- Nearly every API operation now has its own command, and so its own MCP tool:
  editing and publishing workflows, table rows, schedules, credentials, endpoints
  and tenants.
- A running server answers AI agents at `/mcp`, with a key you limit. There is a plugin
  for Claude Code, OpenClaw, Codex and Grok, a skill for Hermes, and Claude and ChatGPT
  can sign in
  ([guide](https://kilaslab.github.io/kilas-flow/guides/connect-an-ai-agent/)).

**Operations**
- Runs over many items take far less time and memory, runs of one tenant no
  longer wait for each other in PostgreSQL, and an idle server asks its database
  far less often.
- Tested by upgrading a filled 0.1.0, by killing servers, workers and databases
  while they work, and by hours of load. The lost and doubled work that found is
  fixed.
- A run that waits for an HTTP Request or an AI model no longer holds up other workflows.
- Large runs share a set part of the memory and take turns, and small containers get
  [a guide of their own](https://kilaslab.github.io/kilas-flow/operate/deployment/#small-pods).
- Graceful shutdown: running work drains within `server.shutdown_timeout`.
- Security hardening across expressions, outbound requests, webhooks, embed
  sessions and credentials; see the Security sections of the changelog.

Coming from 0.1.0? Read
[Upgrading from 0.1.0](https://kilaslab.github.io/kilas-flow/operate/upgrades/)
first: some changes need an action, including several for CLI and MCP users
(`--skills-used`, the MCP tool names, signing in over MCP).

<p>
  <img alt="Node view: input, parameters and output side by side, with the matching item highlighted" src=".github/assets/node-view.png" width="49%">
  <img alt="The API page: requests, errors and latency per route" src=".github/assets/api-monitoring.png" width="49%">
</p>

## Quick start

### Docker

You need Docker, plus `git`, `openssl` and `curl`. This builds the image from
`main`, which can take a few minutes the first time.

```bash
git clone https://github.com/kilaslab/kilas-flow && cd kilas-flow

cp .env.example .env
printf 'KILASFLOW_ENCRYPTION_KEY=%s\n' "$(openssl rand -base64 32)" >> .env
docker compose -f compose.yaml -f compose.build.yaml up -d --build

# Once the server is up:
curl -fsS http://localhost:8080/api/v1/ready
# {...,"status":"ok","database":"ok",...}
```

Open **<http://localhost:8080>**, create the owner account, and make a workflow or
import one you exported from n8n. The API reference the server generates for itself
is at <http://localhost:8080/docs>.

- For PostgreSQL instead of SQLite, add `-f compose.postgres.yaml`. Decide before
  the first run; data does not move between the two.
- To run a released image instead of building, check out its
  [tag](https://github.com/kilaslab/kilas-flow/tags), set
  `KILASFLOW_IMAGE=ghcr.io/kilaslab/kilasflow:vX.Y.Z` in `.env` and run
  `docker compose up -d`. Pin the full version: `vX.Y` and `latest` move on to
  later releases. `v0.1.0` has none of what is new above, the API builder
  included, and a release refuses a database that a newer build has migrated.

The settings you copied keep the port on this computer. To let others in, see
[On a server](https://kilaslab.github.io/kilas-flow/start/install/#on-a-server).
A server that ran without a sign-in before keeps doing so after an upgrade, until
you [create its owner account](https://kilaslab.github.io/kilas-flow/operate/upgrades/#a-server-that-ran-without-a-sign-in).

### From source

You need Go 1.27, Node.js 24 and pnpm, or `devbox shell`, which pins them.

```bash
make setup       # Go modules, Air, the editor's pnpm packages
make build-all   # builds the editor and embeds it in bin/kilasflow
./bin/kilasflow  # API and editor on http://localhost:8080; the first visit creates your account
```

`make dev` runs the API with hot reload on `:8080` and the editor on `:5173`.

KilasFlow runs with no configuration. To change a setting, copy
`config.example.yaml` to `config.yaml` or set `KILASFLOW_<SECTION>_<KEY>`
(for example `KILASFLOW_SERVER_PORT=9090`); environment variables win.
Credentials are encrypted with AES-256-GCM under `KILASFLOW_ENCRYPTION_KEY`; until
you set it, the server runs but cannot store credentials.
[`config.example.yaml`](config.example.yaml) and the
[configuration reference](https://kilaslab.github.io/kilas-flow/operate/configuration-reference/)
cover every key; [`.env.example`](.env.example) has the ones a Compose install
usually needs.

## Build an API

Put an **API Endpoint** node at the start of a workflow, end it with **Respond
to Webhook**, activate it, and the route answers. In the editor that is two
nodes and a switch; through the API, against the quick-start instance, it is
this (with `jq` installed, and a key from **Settings › API keys**):

```bash
export KILASFLOW_TOKEN=kfa1_…   # the key you made
AUTH="Authorization: Bearer $KILASFLOW_TOKEN"

# 1. Save the workflow: GET /v1/hello/:name, answered by a Respond to Webhook node.
WF=$(curl -fsS -X POST http://localhost:8080/api/v1/workflows -H "$AUTH" \
  -H 'Content-Type: application/json' -d @- <<'EOF' | jq -r .id
{
  "schemaVersion": 1,
  "name": "Hello API",
  "settings": {},
  "nodes": [
    { "id": "endpoint", "name": "GET /hello/:name", "type": "kilasflow.apiEndpoint",
      "typeVersion": 1, "position": { "x": 0, "y": 0 },
      "parameters": { "method": "GET", "path": "/hello/:name" } },
    { "id": "respond", "name": "Respond", "type": "kilasflow.respondToWebhook",
      "typeVersion": 1, "position": { "x": 300, "y": 0 },
      "parameters": {
        "respondWith": "json", "responseCode": 200,
        "responseBodyJSON": { "mode": "expression",
          "value": "{{ JSON.stringify({ message: 'Hello, ' + $json.params.name + '!' }) }}" } } }
  ],
  "connections": [
    { "id": "c1", "kind": "main",
      "source": { "nodeId": "endpoint", "port": "main" },
      "target": { "nodeId": "respond", "port": "main" } }
  ]
}
EOF
)

# 2. Activate it. The route goes live under the workspace's own handle.
curl -fsS -X POST -H "$AUTH" "http://localhost:8080/api/v1/workflows/$WF/activate" > /dev/null
BASE=$(curl -fsS -H "$AUTH" http://localhost:8080/api/v1/endpoints | jq -r .baseUrl)  # /endpoints/<handle>

# 3. Call it.
curl "http://localhost:8080$BASE/v1/hello/Ada"
# {"message":"Hello, Ada!"}
```

The route itself is public until you say otherwise. From here, add a JSON Schema to validate requests, require
an endpoint key, set a rate limit, stream an AI answer, or read the generated
document at `GET /api/v1/endpoints/openapi.json`. The
[API endpoints guide](https://kilaslab.github.io/kilas-flow/concepts/api-endpoints/)
covers each.

## Put a chat on your site

Start a workflow with a **Chat Trigger**, switch on **Make chat public** and
activate it. In the default mode the chat's address is a full-page chat you can
link to. For a chat on your own page, set **Mode** to **Embedded chat widget** and
load the widget from your instance. Any site may use it until you list yours under
**Options › Allowed origins (CORS)**:

```html
<script type="module" src="https://flows.example.com/chat-widget/v1/element.js"></script>

<kilasflow-chat
  webhook-url="https://flows.example.com/webhook/<route>"
  title="Support"
  subtitle="We usually answer within a minute."
></kilasflow-chat>
```

The trigger shows its address once the workflow is saved. The
[chat widget guide](https://kilaslab.github.io/kilas-flow/guides/chat-widget/)
covers theming, authentication and the JavaScript API.

![The chat widget open on a coffee shop's page, answering a question about a subscription](.github/assets/chat-widget.png)

## Embed it in your product

Your backend mints a short-lived embed session with a tenant key, and the page
mounts the editor with it. The server has to ask for a sign-in,
`KILASFLOW_EMBED_SIGNING_KEY` set, and your page's origin in
`KILASFLOW_EMBED_ALLOWED_ORIGINS`; the
[embed quickstart](https://kilaslab.github.io/kilas-flow/guides/embed-quickstart/)
walks through a complete host. For a whole two-tenant SaaS in your stack, read
[the example apps](https://kilaslab.github.io/kilas-flow/guides/embed-in-your-saas/)
in [`examples/`](examples/): Next.js with `@kilaslab/flow-react` and SvelteKit
with `@kilaslab/flow-svelte`, tested in CI.

![The editor embedded in an example app, in the customer's own colours](.github/assets/embedded-editor.png)

> [!NOTE]
> The components need `@kilaslab/flow-sdk` 0.2.0 or later: 0.1.0 mounts the
> editor only. `npm view @kilaslab/flow-react version` shows whether a version is
> on npm. If it answers `E404`, or you want what is on `main`, run the example
> apps, or build the packages in a KilasFlow checkout (`pnpm install && pnpm build`
> in `sdk/`, then in `sdk-react/`, `sdk-vue/` or `sdk-svelte/`) and install them
> into your app from there:
> `npm install --install-links ../kilas-flow/sdk ../kilas-flow/sdk-react`.

```ts
// Backend (Node), with @kilaslab/flow-sdk
import { KilasFlowClient } from '@kilaslab/flow-sdk/server';

const kilasflow = new KilasFlowClient({
  baseUrl: 'https://flows.example.com',
  apiKey: process.env.KILASFLOW_API_KEY!, // a tenant-scoped kfa1_… key
});

export function mintEditorSession(workflowId: string) {
  return kilasflow.createEmbedSession({
    workflowId,
    scopes: ['workflow:read', 'workflow:write', 'workflow:run'],
    origin: 'https://app.example.com', // the exact origin of the page that frames the editor
    branding: { name: 'Acme Flows', accent: '#0ea5e9' },
  });
}
```

<details open>
<summary><strong>React</strong>: <code>@kilaslab/flow-react</code></summary>

```tsx
import { KilasFlowEditor } from '@kilaslab/flow-react';
import type { EmbedSessionHandle } from '@kilaslab/flow-sdk/browser';

export function WorkflowEditor({ session }: { session: EmbedSessionHandle }) {
  return (
    <KilasFlowEditor
      baseUrl="https://flows.example.com"
      session={session}
      refreshSession={() => fetch('/api/kilasflow/session', { method: 'POST' }).then((r) => r.json())}
      onWorkflowSaved={(event) => console.log('saved revision', event.revision)}
      style={{ height: 640 }}
    />
  );
}
```
</details>

<details>
<summary><strong>Vue 3</strong>: <code>@kilaslab/flow-vue</code></summary>

```vue
<script setup lang="ts">
import { KilasFlowEditor } from '@kilaslab/flow-vue';
import type { EmbedSessionHandle } from '@kilaslab/flow-sdk/browser';

defineProps<{ session: EmbedSessionHandle }>();
const refresh = () => fetch('/api/kilasflow/session', { method: 'POST' }).then((r) => r.json());
</script>

<template>
  <KilasFlowEditor
    base-url="https://flows.example.com"
    :session="session"
    :refresh-session="refresh"
    @workflow-saved="(event) => console.log('saved revision', event.revision)"
    style="height: 640px"
  />
</template>
```
</details>

**Svelte 5**: `@kilaslab/flow-svelte` has the same components, with callback props
(`onWorkflowSaved`) and `bind:this` for `save()`; see
[`sdk-svelte/README.md`](sdk-svelte/README.md) for the code.

<details>
<summary><strong>Any framework</strong>: <code>@kilaslab/flow-sdk</code></summary>

```ts
import { mountWorkflowEditor, type EmbedSessionHandle } from '@kilaslab/flow-sdk/browser';

const session: EmbedSessionHandle = await fetch('/api/kilasflow/session', { method: 'POST' }).then((r) => r.json());

const editor = mountWorkflowEditor({
  container: document.getElementById('editor')!,
  baseUrl: 'https://flows.example.com',
  session,
  onEvent: (event) => {
    if (event.type === 'workflow-saved') console.log('saved revision', event.revision);
  },
});
// later: editor.save(), editor.run(), editor.unmount()
```
</details>

The SDK also mounts the run history (`mountExecutions`) and a data table grid
(`mountDatastore`), which the components wrap as `<KilasFlowExecutions>` and
`<KilasFlowDatastore>`, and its server client covers the `/api/v1` surface. See
[Embedding the editor](https://kilaslab.github.io/kilas-flow/guides/embedding/)
and [Using the host SDK](https://kilaslab.github.io/kilas-flow/guides/sdk/).

## Drive it from a coding agent

The binary is also a command line client of the API. With `--json`, or when its
output is not a terminal, a command answers in JSON, and
`kilasflow api <operation-id>` reaches any operation that has no command of its
own. With the binary that `make build-all` leaves in `bin/`:

```bash
export KILASFLOW_URL=http://localhost:8080
export KILASFLOW_TOKEN=kfa1_…    # from Settings › API keys
./bin/kilasflow context          # the server, who you are and what is there
./bin/kilasflow workflow list
./bin/kilasflow skills install   # agent skills, into .agents/skills
```

`kilasflow mcp serve` offers the same commands as MCP tools over stdio, or over
HTTP with `--http <port>` and a bearer token in `KILASFLOW_MCP_TOKEN`. For a client that reads an `mcpServers` file:

```json
{
  "mcpServers": {
    "kilasflow": {
      "command": "/path/to/kilasflow",
      "args": ["mcp", "serve"],
      "env": { "KILASFLOW_URL": "http://localhost:8080", "KILASFLOW_TOKEN": "kfa1_…" }
    }
  }
}
```

The [CLI reference](https://kilaslab.github.io/kilas-flow/reference/cli/) lists
every command, and which ones need `--yes`.

## KilasFlow and n8n

KilasFlow is an independent project. It reads and writes n8n's workflow format
so teams can move work between the two.

| | KilasFlow | n8n |
| --- | --- | --- |
| Licence | Apache-2.0 | Sustainable Use License |
| Embedding in your product | Built in: signed iframe sessions, tenants, branding, React, Vue and Svelte components | A separate commercial offer ([n8n OEM](https://n8n.io/oem/)); n8n's branding stays visible in the editor |
| n8n workflows | Imports, runs and exports n8n workflow JSON | Native format |

The [n8n migration guide](https://kilaslab.github.io/kilas-flow/guides/n8n-migration/)
explains what an import keeps, maps and flags, and
[What KilasFlow is, and what it isn't yet](https://kilaslab.github.io/kilas-flow/start/what-kilasflow-is/)
lists the known gaps.

## Documentation

The docs live in [`docs/`](docs) and are published at
<https://kilaslab.github.io/kilas-flow/>. Serve them locally with
`make docs`, after `pnpm install` in `docs/`.

| | |
| --- | --- |
| Get started | [Install](https://kilaslab.github.io/kilas-flow/start/install/) · [Your first workflow](https://kilaslab.github.io/kilas-flow/start/first-workflow/) · [What it is](https://kilaslab.github.io/kilas-flow/start/what-kilasflow-is/) |
| Build | [Workflow templates](https://kilaslab.github.io/kilas-flow/templates/) · [API endpoints](https://kilaslab.github.io/kilas-flow/concepts/api-endpoints/) · [Chat Trigger](https://kilaslab.github.io/kilas-flow/concepts/chat-trigger/) · [Expressions](https://kilaslab.github.io/kilas-flow/concepts/expressions/) · [Data tables](https://kilaslab.github.io/kilas-flow/guides/data-tables/) · [Node catalogue](https://kilaslab.github.io/kilas-flow/reference/node-catalogue/) |
| Embed | [Embed quickstart](https://kilaslab.github.io/kilas-flow/guides/embed-quickstart/) · [Example apps](https://kilaslab.github.io/kilas-flow/guides/embed-in-your-saas/) · [Embedding](https://kilaslab.github.io/kilas-flow/guides/embedding/) · [SaaS playbook](https://kilaslab.github.io/kilas-flow/guides/saas-playbook/) · [White label](https://kilaslab.github.io/kilas-flow/guides/white-label/) |
| Migrate | [From n8n](https://kilaslab.github.io/kilas-flow/guides/n8n-migration/) · [Community nodes](https://kilaslab.github.io/kilas-flow/guides/community-nodes/) |
| Operate | [Configuration](https://kilaslab.github.io/kilas-flow/operate/configuration-reference/) · [Deployment](https://kilaslab.github.io/kilas-flow/operate/deployment/) · [Upgrades](https://kilaslab.github.io/kilas-flow/operate/upgrades/) · [Security](https://kilaslab.github.io/kilas-flow/operate/security/) |
| Reference | [REST API](https://kilaslab.github.io/kilas-flow/reference/api/) · [CLI](https://kilaslab.github.io/kilas-flow/reference/cli/) · [Host SDK](https://kilaslab.github.io/kilas-flow/reference/sdk/) |

KilasFlow is on `0.x`: there is no release-to-release compatibility promise
yet, so pin exact versions of the image and the SDK packages.

## Repository layout

```
cmd/kilasflow/   the binary: server, CLI and MCP server in one
internal/        engine, API, importer, expression evaluator, credentials, AI runtime
nodes/           built-in node definitions and executors
packs/           declarative node packs (Telegram, WAHA)
web/             the SvelteKit editor, embedded into the binary at build time
sdk/             @kilaslab/flow-sdk, the TypeScript host SDK
sdk-react/       @kilaslab/flow-react, React components for embedding
sdk-vue/         @kilaslab/flow-vue, Vue 3 components for embedding
sdk-svelte/      @kilaslab/flow-svelte, Svelte 5 components for embedding
sdk-chat/        the chat widget and hosted chat page, embedded into the binary
examples/        two host apps that embed KilasFlow: Next.js and SvelteKit
sidecar/         the JavaScript sidecar for n8n community nodes
skills/          agent skills bundled into the binary
docs/            the documentation site
e2e/             Playwright suites against a real binary
```

## Contributing

Contributions are welcome. [CONTRIBUTING.md](CONTRIBUTING.md) covers setup, the
checks a change must pass (`make lint`, `make test`, `make docs-build`) and the
commit conventions. Work is tracked as [Pine](https://github.com/underworld14/pine)
tickets in [`.pine/tickets/`](.pine/tickets), committed with the code.

- [Code of conduct](CODE_OF_CONDUCT.md)
- [Security policy](SECURITY.md): report vulnerabilities privately, never in a public issue
- [Changelog](CHANGELOG.md)
- Maintainer: [@underworld14](https://github.com/underworld14), for the `kilaslab` organization

## License

[Apache-2.0](LICENSE). The editor's fonts, Atkinson Hyperlegible Next and JetBrains Mono,
are under the SIL Open Font License 1.1; a running instance serves both licence texts
at `/vendor/fonts/`.
