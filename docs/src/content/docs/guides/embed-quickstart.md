---
title: Embed quickstart
description: Put the workflow editor inside a web page of your own, for two customers, in about fifteen minutes.
---

You will run KilasFlow and a small web app that plays the part of your product, the
**host**. It has two customers, Acme and Birch, and shows each of them the editor inside its
own page. At the end are the [three pieces of code](#what-the-host-did) that your product
needs.

## Before you start

- KilasFlow from [Installation](/start/install/), as the Docker image `kilasflow:local` or
  as a [binary you built](/start/install/#building-from-source).
- Node 24 and pnpm 10, `openssl` and `curl`.
- Two terminals, both in the root of the checkout.
- Port 8080 free. Stop a KilasFlow that is still running with `docker compose down`. Your
  data stays.

## 1. Write the settings

This makes a file with fresh keys, for both terminals:

<!-- snippet: e2e settings -->
```sh
cat > .env.quickstart <<EOF
KILASFLOW_SERVER_HOST=127.0.0.1
KILASFLOW_SERVER_PORT=8080
KILASFLOW_DATABASE_DSN=quickstart-data/kilasflow.db
KILASFLOW_AUTH_OPERATOR_KEY=kfa1_$(openssl rand -hex 6)_$(openssl rand -hex 32)
KILASFLOW_AUTH_BOOTSTRAP_EMAIL=owner@example.com
KILASFLOW_BOOTSTRAP_PASSWORD=$(openssl rand -hex 16)
KILASFLOW_ENCRYPTION_KEY=$(openssl rand -base64 32)
KILASFLOW_EMBED_SIGNING_KEY=$(openssl rand -base64 32)
KILASFLOW_EMBED_ALLOWED_ORIGINS=http://localhost:4174
EOF
```

| Setting | What it is for |
| --- | --- |
| `KILASFLOW_AUTH_OPERATOR_KEY` | Creates tenants. It must look like `kfa1_<hex>_<secret>`. |
| The bootstrap email and password | The owner's account. |
| `KILASFLOW_ENCRYPTION_KEY` | Protects the credentials that the host stores. |
| `KILASFLOW_EMBED_SIGNING_KEY` | Signs the sessions that open the editor. |
| `KILASFLOW_EMBED_ALLOWED_ORIGINS` | The site that may show the editor. |
| `KILASFLOW_DATABASE_DSN` | A database of its own, apart from `./data`. |

## 2. Start KilasFlow

In the first terminal, with Docker:

<!-- snippet: e2e server-docker -->
```sh
docker run --rm -p 127.0.0.1:8080:8080 --env-file .env.quickstart \
  -e KILASFLOW_SERVER_HOST=0.0.0.0 \
  -e KILASFLOW_DATABASE_DSN=/app/data/quickstart.db \
  kilasflow:local
```

Or with the binary:

<!-- snippet: e2e server -->
```sh
set -a; . ./.env.quickstart; set +a
./bin/kilasflow
```

It is ready when the log says `http server listening`. Leave it running. With Docker,
everything is gone when you stop it.

## 3. Make two customers

A customer is a **tenant** with an API key of its own. In the second terminal, make two:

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

`.env.quickstart` now ends with a key for each. In a real product you do this when a
customer signs up.

## 4. Start the host

In the second terminal, build the SDK and start the host with it:

<!-- snippet: e2e host -->
```sh
(cd sdk && pnpm install && pnpm build)
cd sdk/examples/reference-host
npm install
set -a; . ../../../.env.quickstart; set +a
PORT=4174 KILASFLOW_URL=http://127.0.0.1:8080 npm start
```

It prints `Reference host on http://localhost:4174`. It has also given each tenant a first
workflow and a data table.

## 5. Use the editor

Open **http://localhost:4174/t/acme**. This is the host's page with Acme's name and colour,
and the editor inside it shows one node, **Signup webhook**.

![The host’s page with the editor inside it: 1, the plus beside Signup webhook. 2, Fire signup webhook, which belongs to the host](../../../assets/guides/embed-host-light.webp)

1. Hover the **Signup webhook** node and click the **+** beside it.
2. Search for **No Operation** and pick it.
3. Click **Save**.
4. Click **Execute workflow**, keep the sample request it offers, and click
   **Run with this request**.

The **Activity** list under the editor belongs to the host. It shows what the host's page
heard from the editor, and the run as it went, with the newest line on top:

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

Click **Fire signup webhook**, and the host starts the workflow itself. When the run is done,
the host writes a row under **Datastore · signups**.

Then open **http://localhost:4174/t/birch**, the other customer. It has another name,
another colour and an editor in Indonesian, and you see nothing of Acme's.

## What the host did

These three pieces are what you write in your own product. They come from
`sdk/examples/reference-host`.

### Your server asks for a session

The page has no API key. It asks its own server, which checks who the customer is and gets a
short-lived token for one workflow on one site:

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

### Your page opens the editor

`mountWorkflowEditor` puts the editor in your page, and `onEvent` says what happens in it:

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

### Your server lets the page follow a run

To show a run live, the page needs a ticket that works once. Your server first checks that
the run belongs to this customer:

<!-- snippet: source sdk/examples/reference-host/server.mjs -->
```js
if (action === 'stream-ticket' && request.method === 'GET') {
	const executionId = url.searchParams.get('executionId');
	if (!executionId) return json(400, { error: 'executionId is required' });
	if (!await ownExecution(tenant, executionId)) return notFound(response);
	return json(200, await tenant.client.createStreamTicket(executionId));
}
```

## What the browser cannot do

The token opens one workflow, from one site, for a few minutes. Everything else is refused:

| Try this | What you get |
| --- | --- |
| Show the editor on a site that is not in the settings | An empty frame. |
| Show the KilasFlow dashboard in another site's frame | An empty frame. |
| Ask for a session for another site | `422`, `origin "…" is not in this deployment's embed allowlist` |
| Use the token from another site | `403`, `This embed session is not allowed from that origin.` |
| List the workflows | `403`, `This embed session cannot list workflows.` |
| Open another workflow | `403`, `This embed session is scoped to a different workflow.` |
| Switch the workflow on, without the scope for it | `403`, `This embed session cannot change activation.` |
| Read Birch's workflow with Acme's API key | `404` |

You can read which sites may show the editor:

<!-- snippet: e2e framing -->
```sh
curl -sI http://127.0.0.1:8080/embed/any | grep -i '^content-security-policy'
# Content-Security-Policy: frame-ancestors 'self' http://localhost:4174
```

[Embed sessions](/guides/embed-sessions/) has the rules in full.

## If it does not work

| What you see | What to do |
| --- | --- |
| The server stops at once and names the operator key | Give `KILASFLOW_AUTH_OPERATOR_KEY` the shape `kfa1_<hex>_<secret>`. |
| The host stops with `acme has no API key` | Step 3 did not write the two keys. Stop both servers, [clean up](#clean-up) and start again from step 1. |
| The editor stays empty | Open the page at the address in `KILASFLOW_EMBED_ALLOWED_ORIGINS`. `http://localhost:4174` and `http://127.0.0.1:4174` are two addresses. |
| The host answers `500`, and the error names a `422` | Put the host's address, with its `PORT`, in the same setting. |
| Saving answers `403` behind a proxy | Set [`KILASFLOW_SERVER_PUBLIC_URL`](/guides/embedding/#operator-checklist). |

## Clean up

Stop both servers with Ctrl+C. Then run this in the root of the checkout:

<!-- snippet: e2e cleanup -->
```sh
rm -rf .env.quickstart quickstart-data sdk/examples/reference-host/.reference-state.json
```

## With a published version

This quickstart runs the latest code. Your product should run a release, with the same
version of the image and the SDK. Look for the newest on the [tags
page](https://github.com/kilaslab/kilas-flow/tags) and with
`npm view @kilaslab/flow-sdk versions`. The first is `v0.1.0` with SDK `0.1.0`, and it has
none of what the changelog lists after it.

To try a release here, keep your checkout on `main` and change two steps:

- **Step 2.** Use `ghcr.io/kilaslab/kilasflow:v0.1.0` in place of `kilasflow:local`.
- **Step 4.** Skip the first line, and in the host's folder run
  `npm install --save-exact @kilaslab/flow-sdk@0.1.0` in place of `npm install`.

Name full versions, not `latest`.

Next, the [Integration playbook](/guides/saas-playbook/) takes you from here to production.
The [example apps](/guides/embed-in-your-saas/) do the same in Next.js and SvelteKit.
