---
title: Embed quickstart
description: Fifteen minutes from a built binary to the workflow editor embedded in a host page on another origin, with a workflow saved and run and its events arriving in the host. Every command on the page is run in CI.
---

This page takes you from a built KilasFlow to the workflow editor embedded in a
host application, in about fifteen minutes. You start KilasFlow with
authentication and embedding on, provision two tenants, start the reference host
on a different origin, then save and run a workflow inside the embedded editor
and watch the events arrive in the host page.

The host is `sdk/examples/reference-host`, a small Node server and one HTML page
in the repository. It is the code the
[SaaS integration playbook](/guides/saas-playbook/) and
[Embedding and multi-tenancy](/guides/embedding/) quote.

**This page is tested.** On every change, CI reads this file, runs each command
block below in order against a freshly built binary, opens the host page in a
browser and does step 5. The only thing it changes is the two port numbers. The
code excerpts are compared with the reference host's files, so they cannot drift
from the code that ran. The test is `e2e/tests/embed-quickstart.spec.ts`.

## Two install paths

| Path | KilasFlow | The SDK | Use it |
| --- | --- | --- | --- |
| **From source** | `bin/kilasflow`, built from a checkout | built from `sdk/` in the same checkout | to test a change on `main` |
| **Released** | the image of a release, `ghcr.io/kilaslab/kilasflow:vX.Y.Z` | the same version of `@kilaslab/flow-sdk`, from npm | for a real host |

The steps below are the source path, because CI runs it on every change.
[The released path](#the-released-path) names the two steps that change.

## Before you start

- A checkout of the repository with the binary built. Follow
  [Building from source](/start/install/#building-from-source): `make setup`,
  then `make build-all`. You need Go 1.27, Node 24 and pnpm 10, and you end with
  `bin/kilasflow`.
- `openssl` and `curl`.
- Two terminals, both in the root of the checkout.

## 1. Write the settings

One file holds the settings for this try-out, so both terminals read the same
values. Every key is generated here, and nothing is reused from another
installation.

<!-- snippet: e2e settings -->
```sh
cat > .env.quickstart <<EOF
KILASFLOW_SERVER_HOST=127.0.0.1
KILASFLOW_SERVER_PORT=8080
KILASFLOW_DATABASE_DSN=quickstart-data/kilasflow.db
KILASFLOW_AUTH_ENABLED=true
KILASFLOW_AUTH_SIGNING_KEY=$(openssl rand -base64 32)
KILASFLOW_AUTH_OPERATOR_KEY=kfa1_$(openssl rand -hex 6)_$(openssl rand -hex 32)
KILASFLOW_AUTH_BOOTSTRAP_EMAIL=owner@example.com
KILASFLOW_BOOTSTRAP_PASSWORD=$(openssl rand -hex 16)
KILASFLOW_ENCRYPTION_KEY=$(openssl rand -base64 32)
KILASFLOW_EMBED_SIGNING_KEY=$(openssl rand -base64 32)
KILASFLOW_EMBED_ALLOWED_ORIGINS=http://localhost:4174
EOF
```

| Setting | Why this quickstart needs it |
| --- | --- |
| `KILASFLOW_AUTH_ENABLED` and the signing key | Without authentication every request is the shared `default` tenant, and tenant keys do nothing. |
| `KILASFLOW_AUTH_OPERATOR_KEY` | The key that creates tenants. It must have the shape `kfa1_<hex>_<secret>`, or the server refuses to start. |
| The bootstrap email and password | The first dashboard account, required on the first start with authentication on. |
| `KILASFLOW_ENCRYPTION_KEY` | The host stores one credential per tenant. Without the key the server cannot store one. |
| `KILASFLOW_EMBED_SIGNING_KEY` | Signs embed sessions. Without it embedding answers `503`. |
| `KILASFLOW_EMBED_ALLOWED_ORIGINS` | The origin of the host page, exactly. An empty list disables embedding. |
| `KILASFLOW_DATABASE_DSN` | A database of its own, so the try-out does not touch `./data`. |

The file holds secrets. Its name matches `.env.*` in the repository's
`.gitignore`, so git does not pick it up.

## 2. Start KilasFlow

In the first terminal:

<!-- snippet: e2e server -->
```sh
set -a; . ./.env.quickstart; set +a
./bin/kilasflow
```

The log ends with `http server listening`, and a line above it says
`registered the operator API key`. Leave it running.

## 3. Provision two tenants

In the second terminal. The operator key creates the two tenants and one API key
for each. A key's token is shown once, so it goes straight into the settings
file:

<!-- snippet: e2e provision -->
```sh
set -a; . ./.env.quickstart; set +a
KILASFLOW_URL=http://127.0.0.1:8080
op() { curl -fsS -H "Authorization: Bearer $KILASFLOW_AUTH_OPERATOR_KEY" -H 'Content-Type: application/json' "$@"; }
token() { node -pe 'JSON.parse(require("fs").readFileSync(0, "utf8")).token'; }

op -X POST $KILASFLOW_URL/api/v1/tenants -d '{"id":"acme","name":"Acme"}'
op -X POST $KILASFLOW_URL/api/v1/tenants -d '{"id":"birch","name":"Birch"}'

echo "TENANT_A_API_KEY=$(op -X POST $KILASFLOW_URL/api/v1/tenants/acme/api-keys -d '{"label":"quickstart host"}' | token)" >> .env.quickstart
echo "TENANT_B_API_KEY=$(op -X POST $KILASFLOW_URL/api/v1/tenants/birch/api-keys -d '{"label":"quickstart host"}' | token)" >> .env.quickstart
```

The first two commands print each tenant. `.env.quickstart` now ends with two
lines that start `TENANT_A_API_KEY=kfa1_` and `TENANT_B_API_KEY=kfa1_`.

## 4. Build the SDK and start the host

Still in the second terminal. The host depends on the SDK by path, so the SDK is
built first:

<!-- snippet: e2e host -->
```sh
(cd sdk && pnpm install && pnpm build)
cd sdk/examples/reference-host
npm install
set -a; . ../../../.env.quickstart; set +a
PORT=4174 KILASFLOW_URL=http://127.0.0.1:8080 npm start
```

It prints `Reference host on http://localhost:4174`. Before that line it has
provisioned each tenant through that tenant's own key: a workflow with a webhook
trigger, a credential for the trigger, and a data table.

The host is on `http://localhost:4174` and KilasFlow on
`http://127.0.0.1:8080`. They are two origins, which is the shape a real
integration has.

## 5. Save and run a workflow in the embedded editor

Open **http://localhost:4174/t/acme**. The editor loads inside the host page,
with the name and accent the host chose, and shows one node, **Signup webhook**.

1. Hover the **Signup webhook** node and click the **+** beside it.
2. Search for **No Operation** and pick it.
3. Click **Save**.
4. Click **Execute**. The workflow starts at a webhook, so the editor asks for
   a sample request to run it with. Keep the one it offers and click
   **Run with this request**.

The **Activity** list under the editor is the host page's own log. It now shows,
newest first:

<!-- snippet: e2e activity -->
```text
editor: execution-finished
  stream closed
  execution.completed
  node.completed (…)
  node.started (…)
  …
editor: execution-started
editor: dirty-changed
editor: workflow-saved
```

`editor:` lines are the events the editor posts to the host page. The indented
lines are the run's live events, which the page reads from KilasFlow with a
ticket its backend minted.

Then click **Fire signup webhook**. The host's backend delivers to the tenant's
webhook, waits for the run, writes a row into the tenant's data table, and the
**Datastore · signups** list gains that row.

`http://localhost:4174/t/birch` is the second tenant: its own key, workflow,
credential and data table, in the same host process.

## What the host did

Three pieces of code make the loop. They are copied from the reference host.

**The backend mints the session.** The page holds no key. It asks its own
backend, which checks the tenant and asks KilasFlow for a short-lived token for
one workflow and one origin (`server.mjs`):

<!-- snippet: source sdk/examples/reference-host/server.mjs -->
```js
if (action === 'embed-session' && request.method === 'POST') {
	const session = await tenant.client.createEmbedSession({
		workflowId: tenant.workflowId,
		scopes: ['workflow:read', 'workflow:write', 'workflow:run'],
		origin,
		branding: tenant.branding
	});
	return json(200, { ...session, baseUrl: kilasflowUrl });
}
```

**The page mounts the editor.** `mountWorkflowEditor` creates the iframe, does
the handshake and hands every editor event to `onEvent` (`tenant.html`):

<!-- snippet: source sdk/examples/reference-host/tenant.html -->
```js
const session = await (await api('embed-session', { method: 'POST' })).json();

const editor = mountWorkflowEditor({
	container: document.getElementById('editor'),
	baseUrl: session.baseUrl,
	session,
	// The tenant's language, not the reader's: this page is the customer's
	// product, so it decides how the editor it embeds reads.
	locale: info.locale,
	onError: (error) => log(`error: ${error.message}`),
	onEvent: (event) => {
		log(`editor: ${event.type}`);
		if (event.type === 'execution-started') {
			// Typed live events for the run the user just started. The
			// ticket comes from our own backend per execution — the page
			// never sees the API key — and the SDK mints a fresh one on
			// every reconnect, resuming after the last event received.
			subscribeExecutionEvents({
				baseUrl: session.baseUrl,
				executionId: event.executionId,
				onEvent: (execution) => log(`  ${execution.type}${execution.nodeId ? ` (${execution.nodeId})` : ''}`),
				onClose: () => log('  stream closed'),
				ticket: async () => {
					const response = await api(`stream-ticket?executionId=${event.executionId}`);
					return (await response.json()).ticket;
				}
			});
		}
	}
});
```

**The backend mints a ticket for the run's live events.** A browser's
`EventSource` cannot send a key, so the backend checks that the run is this
tenant's and mints a single-use ticket (`server.mjs`):

<!-- snippet: source sdk/examples/reference-host/server.mjs -->
```js
if (action === 'stream-ticket' && request.method === 'GET') {
	const executionId = url.searchParams.get('executionId');
	if (!executionId) return json(400, { error: 'executionId is required' });
	if (!await ownExecution(tenant, executionId)) return notFound(response);
	return json(200, await tenant.client.createStreamTicket(executionId));
}
```

## What the browser may and may not do

The token in the browser is not a key. The test that runs this page also checks
each of these against the running server:

| Rule | What you see |
| --- | --- |
| Only a listed origin can frame the editor. | `/embed/*` is served with a `Content-Security-Policy` that names the allowed origins. A page on any other origin gets a blocked frame. |
| The dashboard cannot be framed by another site. | Every other page is served with `frame-ancestors 'self'` and `X-Frame-Options: SAMEORIGIN`. |
| A session is minted for a listed origin only. | Another origin answers `422`: `origin "…" is not in this deployment's embed allowlist`. |
| A session works from its own origin only. | A request with another `Origin` answers `403`: `This embed session is not allowed from that origin.` |
| A session reaches one workflow. | Listing workflows answers `403`: `This embed session cannot list workflows.` Another workflow answers `403`: `This embed session is scoped to a different workflow.` |
| A session cannot put a workflow live unless the host minted that scope. | Activation answers `403`: `This embed session cannot change activation.` |
| A tenant's key reaches that tenant only. | Acme's key reading Birch's workflow answers `404`. |

You can read the framing policy yourself:

<!-- snippet: e2e framing -->
```sh
curl -sI http://127.0.0.1:8080/embed/any | grep -i '^content-security-policy'
# Content-Security-Policy: frame-ancestors 'self' http://localhost:4174
```

The rules in full are in [Embed sessions in depth](/guides/embed-sessions/).

## If it does not work

| What you see | Cause |
| --- | --- |
| The server stops at once and names the operator key | `KILASFLOW_AUTH_OPERATOR_KEY` is not shaped `kfa1_<hex>_<secret>`. |
| The host stops with `acme has no API key` | Step 3 did not write the two `TENANT_…_API_KEY` lines. Check that step 2 is still running, then repeat step 3 with a new `.env.quickstart` and an empty `quickstart-data`. |
| The editor area stays empty | The page's origin is not in `KILASFLOW_EMBED_ALLOWED_ORIGINS` exactly. `http://localhost:4174` and `http://127.0.0.1:4174` are two origins. |
| The host answers `500` and the error names a `422` | The host's origin (`http://localhost:` and its `PORT`) is not in the allowlist. |
| Saving answers `403` behind a proxy | Set `KILASFLOW_SERVER_PUBLIC_URL` ([operator checklist](/guides/embedding/#operator-checklist)). |

## Clean up

Stop both processes with Ctrl+C, then remove what the try-out wrote, from the
root of the checkout:

<!-- snippet: e2e cleanup -->
```sh
rm -rf .env.quickstart quickstart-data sdk/examples/reference-host/.reference-state.json
```

## The released path

CI does not run this path; it runs the source path above. A release is an image
and an SDK with the same version number. `v0.1.0` with SDK `0.1.0` is the first
such pair, and the commands below use it. For a newer pair, check that both
halves exist: the image has a `vX.Y.Z` tag on the
[tags page](https://github.com/kilaslab/kilas-flow/tags), and
`npm view @kilaslab/flow-sdk versions` lists the SDK. Use the newest pair for a
real host: `0.1.0` has none of what the changelog lists after it.

Two steps change and the rest stays the same:

- **Step 2.** Run the published image with the same settings file in place of
  the binary: `docker run --rm -p 8080:8080 --env-file .env.quickstart` with a
  volume for `/app/data` and the image `ghcr.io/kilaslab/kilasflow:v0.1.0`. Set
  `KILASFLOW_SERVER_HOST=0.0.0.0` in the file, because the process listens
  inside the container, and remove the `KILASFLOW_DATABASE_DSN` line.
- **Step 4.** Skip the SDK build. In the host's directory, run
  `npm install --save-exact @kilaslab/flow-sdk@0.1.0` in place of `npm install`.
  It replaces the `file:../..` dependency in the host's `package.json`.

Pin both: the full image tag, not `latest`, and the exact SDK version.

## Where to go next

- [SaaS integration playbook](/guides/saas-playbook/): the whole integration in
  order, from provisioning to production.
- [Embedding and multi-tenancy](/guides/embedding/): the detail behind each
  piece of the reference host.
- [Using the host SDK](/guides/sdk/): the two entry points and the handshake.
