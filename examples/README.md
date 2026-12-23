# Example host apps

Two copies of **Orderly**, a pretend order-management SaaS that ships KilasFlow
to its own customers under its own brand:

| App | Stack | Port |
| --- | --- | --- |
| [`nextjs/`](nextjs/) | Next.js 16 App Router, `@kilaslab/flow-react` | 3000 |
| [`sveltekit/`](sveltekit/) | SvelteKit 3, `@kilaslab/flow-svelte` | 3001 |

Both are the same product with the same pages, so you can read the one in your
own stack. Orderly has two customers, **Acme Coffee** and **Birch Books**. Each
one is a KilasFlow tenant with its own API key, workflows, runs and data table.

## What they show

- **Server-side minting.** The browser never holds an API key. The backend
  checks the signed-in user, then mints a short-lived embed session bound to
  the app's exact origin, with the scopes that user's role gets.
- **The embedded editor**, **run history** and **data table grid**, through
  `<KilasFlowEditor>`, `<KilasFlowExecutions>` and `<KilasFlowDatastore>`, each
  refreshing its own token before it expires.
- **Workspace sessions over host metadata.** A customer's automations are
  filed in a folder (`orderly:workspace` in the workflow's metadata). The
  automation list reads and creates workflows straight from the browser with a
  token for that folder only.
- **White-label.** Acme gets an amber, light, English editor. Birch gets a
  green, dark, Indonesian one. The values travel in the session.
- **Host events.** "Place a test order" publishes `order.created` once. Every
  active automation of that customer that listens for it runs, and the starter
  automation writes the order into the customer's `orders` table.
- **Usage per tenant**, as KilasFlow meters it, for billing.
- **Roles.** Ana and Bima are admins. Vic is a viewer: read-only editor and
  grid, and no admin buttons.
- **Isolation.** Acme's users cannot open Birch's automations through the app,
  and Acme's tokens read Birch's workflows as ones that do not exist.

All the KilasFlow calls live in one framework-neutral file,
`lib/orderly/host.ts`, which both apps carry byte for byte
(`make examples-core-check`). The rest of each app is routing and markup.

## Run them

You need Node 22.17 or later, pnpm and Docker.

```sh
node examples/setup.mjs
cd examples/nextjs && pnpm install && pnpm dev       # http://localhost:3000
cd examples/sveltekit && pnpm install && pnpm dev    # http://localhost:3001
```

`setup.mjs` does five things, and is safe to run again:

1. Builds the SDK and the wrappers from this checkout, which the apps install
   by path.
2. Writes `examples/.env` for KilasFlow with fresh secrets: authentication on,
   an operator key, and both apps' origins allowed to frame the editor.
3. Starts KilasFlow with `docker compose up` on http://localhost:8080, built
   from the checkout, which takes a few minutes the first time.
4. Creates the two tenants with the operator key and mints one API key for
   each (`provision.mjs`). This is the job your own control plane runs when a
   customer signs up.
5. Writes `nextjs/.env.local` and `sveltekit/.env` with the tenant keys. The
   apps never see the operator key.

Then sign in as Ana (Acme, admin), Vic (Acme, viewer) or Bima (Birch, admin).

Already running KilasFlow yourself? Skip Docker:

```sh
KILASFLOW_URL=http://127.0.0.1:8080 KILASFLOW_AUTH_OPERATOR_KEY=kfa1_… node examples/setup.mjs --no-docker
```

Its `KILASFLOW_EMBED_ALLOWED_ORIGINS` must list `http://localhost:3000` and
`http://localhost:3001`, and it has to ask for a sign-in, as every new
server does.

## From the checkout to the published packages

The apps depend on the packages in this repository by path:

```json
"@kilaslab/flow-sdk": "file:../../sdk",
"@kilaslab/flow-react": "file:../../sdk-react"
```

The orders page uses `<KilasFlowDatastore>`, so the switch needs a release of the
wrapper that has it: `npm view @kilaslab/flow-react version` (or `flow-svelte`)
prints the newest one on npm, and the package's changelog says whether the
component is in it. Then copy an app out of the repository and switch with one
command:

```sh
pnpm add @kilaslab/flow-sdk@latest @kilaslab/flow-react@latest     # nextjs
pnpm add @kilaslab/flow-sdk@latest @kilaslab/flow-svelte@latest    # sveltekit
```

Run `setup.mjs --skip-packages` after that. To pull a released KilasFlow
image instead of building one, set `KILASFLOW_IMAGE` in `examples/.env` to a
release newer than v0.1.0.

## Tested

CI's **Embed example apps** job builds both apps against the packages in the
checkout and drives each one in Chromium against a freshly built KilasFlow
(`make test-examples`, `e2e/examples/embed-examples.spec.ts`): sign-in, the
folder list, a test order whose run appears in the run history and whose row
appears in the grid, a new automation filed in the folder, a viewer's
read-only frames, and Acme failing to reach Birch's automation.

The guide that walks through the code is
[Embed KilasFlow in your SaaS](../docs/src/content/docs/guides/embed-in-your-saas.md).

## Templates

[`templates/`](templates/) is the template library, one workflow document per use
case. The [gallery](https://kilaslab.github.io/kilas-flow/templates/) shows each with
what it needs. A new one is a file here and a page in
`docs/src/content/docs/templates/` with the same name.

## Example workflows

[`workflows/`](workflows/) holds workflow documents to create with
`kilasflow workflow create --file`:

- [`coding-agent-review.json`](workflows/coding-agent-review.json) clones a
  repository, has Claude Code review it without changing anything, and returns
  one item per finding. It needs the
  [Coding Agent node](https://github.com/kilaslab/kilas-flow/blob/main/docs/src/content/docs/guides/coding-agent.md)
  switched on.
- [`coding-agent-chat.json`](workflows/coding-agent-chat.json) talks to Claude
  Code from the editor's Chat panel: each message is a task, and a Simple Memory
  keeps the conversation. It needs the same node.
