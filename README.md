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
  <a href="#embed-it-in-your-product">Embed</a> ·
  <a href="CHANGELOG.md">Changelog</a>
</p>

![The KilasFlow editor: an AI agent workflow on the canvas, dark theme](.github/assets/editor.png)

KilasFlow is a visual workflow engine. You draw a workflow on a canvas: a trigger
(webhook, API endpoint, schedule, form, chat, Gmail, Slack, Telegram, WhatsApp),
then nodes that call APIs, query databases, branch, loop, wait for a person, or
run an AI agent with tools and memory. Every run goes through a durable queue,
and every node's input and output is kept so you can inspect it afterwards.

## Why KilasFlow

- **Embed it, under your brand.** Signed iframe sessions, per-tenant scoping,
  white-label branding, and React, Vue and plain TypeScript SDKs. Your customers
  build automations inside your app, with no KilasFlow account of their own.
- **Bring your n8n workflows.** Import n8n workflow JSON, run it with the same
  expressions (`{{ $json.email }}`), items and paired-item lineage, and export
  it back. An import report names anything that could not be carried over.
- **Build APIs, not only automations.** An API Endpoint trigger turns a
  workflow into a route such as `GET /v1/orders/:id`, with auth, validation,
  rate limits and an OpenAPI document generated for you.
- **AI agents.** Agents and chains with tools, memory, structured output and
  RAG, on OpenAI-compatible (OpenAI, OpenRouter, Ollama), Anthropic and Azure
  OpenAI models, with MCP as both a client and a server.
- **One binary, nothing else to run.** The API, the workers and the editor are
  one Go binary. SQLite by default, PostgreSQL when you need it; the queue is a
  database table, so there is no Redis or message broker to operate.
- **API-first and agent-friendly.** Everything the editor does is an `/api/v1`
  operation described by OpenAPI 3.1, and the same binary is a CLI and an MCP
  server, so coding agents can drive it.
- **Apache-2.0, with no n8n code.** Embed it, white-label it, resell it.

## What's new in 0.2.0

The full list is in the [changelog](CHANGELOG.md). The highlights:

**API builder**
- API Endpoint trigger and Respond to Webhook: one method on one path, served at
  `/endpoints/<workspace handle>/<version>/<path>`.
- Per-endpoint authentication (basic, header, JWT, workspace endpoint keys,
  HMAC signatures), CORS origins, IP allow-lists and per-caller rate limits.
- JSON Schema validation of body, query and path parameters, and an OpenAPI 3.1
  document built from the same settings, optionally published as a docs page.
- **Create REST API** turns a data table into CRUD routes in one click.
- Endpoints serve the published version, so drafts never reach callers, and an
  **API** page shows requests, errors and p50/p95 latency per route.
- AI answers can stream to the caller as server-sent events while they are
  generated.

**Embedding**
- `@kilaslab/flow-react`, `@kilaslab/flow-vue` and `@kilaslab/flow-svelte`:
  `<KilasFlowEditor>` and `<KilasFlowExecutions>`, with a token refresh that
  keeps the canvas open.
- Workspace-scoped embed sessions: a customer's folder of workflows, keyed by
  your own metadata.
- An embeddable data table grid (`mountDatastore`), run history in the embed,
  and a per-session allow-list of node types.
- Host metadata on workflows, per-tenant limits and usage metering (runs, node
  runs, LLM calls and tokens).

**Nodes and n8n parity**: 133 node types in a default install
- Apps: GitHub, Airtable, Supabase rows, WordPress, YouTube, LinkedIn, Facebook Graph API,
  OpenWeatherMap, Google Calendar and Google Docs, Gmail threads, drafts,
  labels and Send and Wait for Response, Google Shared Drives, and HTTP Request
  with generic OAuth2 and multipart bodies.
- AI: Anthropic and Azure OpenAI chat models; Azure OpenAI, Cohere, Mistral and
  Hugging Face embeddings; Pinecone, Qdrant and Supabase vector stores, with
  Cohere reranking on every store;
  Postgres and Redis chat memory; SerpAPI, Wikipedia, Think and Code tools; the
  MCP Server Trigger; a Summarization Chain that imports from n8n; text
  splitters; images, speech and translation in the OpenAI node.
- Multi-page forms and waits for a form; new data table column types
  (`integer`, `decimal`, `dateOnly`, `options`, `json`, `reference`, `file`)
  and unique and required columns; a Read/Write Files from Disk node that stays
  off until the operator turns it on.

**Editor**
- An n8n-style node view: Input, parameters and Output side by side, run data
  as a table, JSON or schema, and fields you drag into parameters.
- Expressions show their result and flag unknown nodes and JavaScript syntax
  errors as you type; empty
  required fields are marked while you edit.
- Replace an unsupported node from an import in place, follow one item through
  a node, and view or download the files a run produced.

**Operations**
- Graceful shutdown: running work drains within `server.shutdown_timeout`, and
  `docker compose down` waits for it.
- n8n's per-workflow execution saving settings are honoured.
- The specialised AI chains and the OpenAI and Gemini nodes now write to the AI
  call log too, each call tagged with why it was made, and their tokens count
  toward usage.
- Security hardening across expressions, outbound requests, webhooks, embed
  sessions and credentials; see the changelog's Security section.

Two changes are breaking for CLI and MCP users (`--skills-used` and MCP tool
names); they are listed under **Changed** in the changelog.

<p>
  <img alt="Node view: input, parameters and output side by side" src=".github/assets/node-view.png" width="49%">
  <img alt="The API page: requests, errors and latency per route" src=".github/assets/api-monitoring.png" width="49%">
</p>

## Quick start

### Docker

You need Docker and nothing else.

```bash
git clone https://github.com/kilaslab/kilas-flow && cd kilas-flow

cp .env.example .env
printf 'KILASFLOW_ENCRYPTION_KEY=%s\n' "$(openssl rand -base64 32)" >> .env
printf 'KILASFLOW_IMAGE=ghcr.io/kilaslab/kilasflow:v0.2.0\n' >> .env
docker compose up -d

curl -fsS http://localhost:8080/api/v1/ready
# {"status":"ok","database":"ok",...}
```

Open **<http://localhost:8080/app/workflows>** and create a workflow, or import
one you exported from n8n. The API reference the server generates for itself
is at <http://localhost:8080/docs>.

- Pin the full `v0.2.0` tag: `v0.2` and `latest` move on to later releases.
- For PostgreSQL instead of SQLite, add `-f compose.postgres.yaml`. Decide before
  the first run; data does not move between the two.
- To run `main`, build the image from the checkout:
  `docker compose -f compose.yaml -f compose.build.yaml up -d --build`.

> [!WARNING]
> Authentication is **off** by default: anyone who can reach the port owns the
> installation. Keep it on localhost, or turn it on as the
> [install guide](https://kilaslab.github.io/kilas-flow/start/install/) shows
> before you expose it.

### From source

You need Go 1.27, Node.js and pnpm, or `devbox shell`, which pins them.

```bash
make setup       # Go modules, Air, the editor's pnpm packages
make build-all   # builds the editor and embeds it in bin/kilasflow
./bin/kilasflow  # API and editor on http://localhost:8080
```

`make dev` runs the API with hot reload on `:8080` and the editor on `:5173`.

KilasFlow runs with no configuration. To change a setting, copy
`config.example.yaml` to `config.yaml` or set `KILASFLOW_<SECTION>_<KEY>`
(for example `KILASFLOW_SERVER_PORT=9090`); environment variables win.
Credentials are encrypted with AES-256-GCM under `KILASFLOW_ENCRYPTION_KEY`.
[`.env.example`](.env.example) and the
[configuration reference](https://kilaslab.github.io/kilas-flow/operate/configuration-reference/)
cover every key.

## Build an API

Put an **API Endpoint** node at the start of a workflow, end it with **Respond
to Webhook**, activate it, and the route answers. In the editor that is two
nodes and a switch; through the API, against the quick-start instance, it is
this (with `jq` installed):

```bash
# 1. Save the workflow: GET /v1/hello/:name, answered by a Respond to Webhook node.
WF=$(curl -fsS -X POST http://localhost:8080/api/v1/workflows \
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
curl -fsS -X POST "http://localhost:8080/api/v1/workflows/$WF/activate" > /dev/null
BASE=$(curl -fsS http://localhost:8080/api/v1/endpoints | jq -r .baseUrl)  # /endpoints/<handle>

# 3. Call it.
curl "http://localhost:8080$BASE/v1/hello/Ada"
# {"message":"Hello, Ada!"}
```

With authentication on, add `-H "Authorization: Bearer $KILASFLOW_API_KEY"` to
the `/api/v1` calls. From here, add a JSON Schema to validate requests, require
an endpoint key, set a rate limit, stream an AI answer, or read the generated
document at `GET /api/v1/endpoints/openapi.json`. The
[API endpoints guide](https://kilaslab.github.io/kilas-flow/concepts/api-endpoints/)
covers each.

## Embed it in your product

Your backend mints a short-lived embed session with a tenant key, and the page
mounts the editor with it. The server needs authentication on and
`KILASFLOW_EMBED_SIGNING_KEY` set; the
[embed quickstart](https://kilaslab.github.io/kilas-flow/guides/embed-quickstart/)
walks through a complete host. For a whole two-tenant SaaS in your stack, read
[the example apps](https://kilaslab.github.io/kilas-flow/guides/embed-in-your-saas/)
in [`examples/`](examples/): Next.js with `@kilaslab/flow-react` and SvelteKit
with `@kilaslab/flow-svelte`, tested in CI.

```ts
// Backend (Node): npm install @kilaslab/flow-sdk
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
<summary><strong>React</strong>: <code>npm install @kilaslab/flow-react @kilaslab/flow-sdk react</code></summary>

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
<summary><strong>Vue 3</strong>: <code>npm install @kilaslab/flow-vue @kilaslab/flow-sdk vue</code></summary>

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

**Svelte 5**: `npm install @kilaslab/flow-svelte @kilaslab/flow-sdk svelte` gives the same two components, with callback props (`onWorkflowSaved`) and `bind:this` for `save()`; see [`sdk-svelte/README.md`](sdk-svelte/README.md).

<details>
<summary><strong>Any framework</strong>: <code>npm install @kilaslab/flow-sdk</code></summary>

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
(`mountDatastore`), and its server client covers the `/api/v1` surface. See
[Embedding the editor](https://kilaslab.github.io/kilas-flow/guides/embedding/)
and [Using the host SDK](https://kilaslab.github.io/kilas-flow/guides/sdk/).

## KilasFlow and n8n

KilasFlow is an independent project. It reads and writes n8n's workflow format
so teams can move work between the two.

| | KilasFlow | n8n |
| --- | --- | --- |
| Licence | Apache-2.0 | Sustainable Use License |
| Embedding in your product | Built in: signed iframe sessions, tenants, branding, React and Vue components | Separate commercial Embed licence |
| n8n workflows | Imports, runs and exports n8n workflow JSON | Native format |

The [n8n migration guide](https://kilaslab.github.io/kilas-flow/guides/n8n-migration/)
explains what an import keeps, maps and flags, and
[What KilasFlow is, and what it isn't yet](https://kilaslab.github.io/kilas-flow/start/what-kilasflow-is/)
lists the known gaps.

## Documentation

The docs live in [`docs/`](docs) and are published at
<https://kilaslab.github.io/kilas-flow/>. Serve them locally with `make docs`.

| | |
| --- | --- |
| Get started | [Install](https://kilaslab.github.io/kilas-flow/start/install/) · [Your first workflow](https://kilaslab.github.io/kilas-flow/start/first-workflow/) · [What it is](https://kilaslab.github.io/kilas-flow/start/what-kilasflow-is/) |
| Build | [API endpoints](https://kilaslab.github.io/kilas-flow/concepts/api-endpoints/) · [Expressions](https://kilaslab.github.io/kilas-flow/concepts/expressions/) · [Data tables](https://kilaslab.github.io/kilas-flow/guides/data-tables/) · [Node catalogue](https://kilaslab.github.io/kilas-flow/reference/node-catalogue/) |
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

[Apache-2.0](LICENSE).
