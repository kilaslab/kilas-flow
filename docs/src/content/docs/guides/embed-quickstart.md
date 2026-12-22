---
title: Embed quickstart
description: Fifteen minutes. The workflow editor inside a web page of your own, for two customers, with a workflow saved and run and its events arriving in your page.
next:
  link: /guides/saas-playbook/
  label: Integration playbook
---

You are going to run two servers. One is KilasFlow. The other is a small web app,
the **host**, which plays the part of your product. It has two customers, Acme and
Birch, and shows each of them the workflow editor inside its own page.

Along the way you see the three pieces of code that a real product needs. They
are at the end, in [What the host did](#what-the-host-did).

:::tip[Want to see the result first?]
The [example apps](/guides/embed-in-your-saas/) are a fuller version of this in
Next.js and SvelteKit. One script sets them up with Docker.
:::

## Before you start

- **KilasFlow, from [Installation](/start/install/).** Docker is enough: the image
  you built there is `kilasflow:local`. A binary you [built
  yourself](/start/install/#building-from-source) works too.
- **Node 24 and pnpm 10**, for the host and the SDK.
- **`openssl` and `curl`.**
- **Two terminals**, both in the root of the checkout.
- **Port 8080 free.** If KilasFlow is still running from before, stop it with
  `docker compose down`. Your data stays.

CI runs every command on this page against the latest code, and does step 5 in a
browser.

## 1. Write the settings

Both terminals read their settings from one file. This makes it, with fresh keys:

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

You don't have to read this table to go on. It is here for when you set up your
own server:

| Setting | What it is for |
| --- | --- |
| `KILASFLOW_AUTH_ENABLED` and the signing key | Turns sign-in on. Without it there is only one tenant, and tenant keys do nothing. |
| `KILASFLOW_AUTH_OPERATOR_KEY` | The key that creates tenants. It has to look like `kfa1_<hex>_<secret>`. |
| The bootstrap email and password | The first account for KilasFlow's own dashboard. |
| `KILASFLOW_ENCRYPTION_KEY` | Protects stored credentials. The host stores one for each tenant. |
| `KILASFLOW_EMBED_SIGNING_KEY` | Signs the sessions that open the editor. Without it embedding answers `503`. |
| `KILASFLOW_EMBED_ALLOWED_ORIGINS` | Which site may show the editor, exactly as the browser writes it. |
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

It is ready when the log says `http server listening`. Leave it running. The Docker
one forgets everything when you stop it, which is what you want here.

## 3. Make two customers

A customer is a **tenant** in KilasFlow, with an API key of its own. In the second
terminal, make two:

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

`.env.quickstart` now ends with a key for each. In a real product, this happens
when a customer signs up.

## 4. Build the SDK and start the host

Still in the second terminal. The host uses the JavaScript SDK from this checkout,
so build that first:

<!-- snippet: e2e host -->
```sh
(cd sdk && pnpm install && pnpm build)
cd sdk/examples/reference-host
npm install
set -a; . ../../../.env.quickstart; set +a
PORT=4174 KILASFLOW_URL=http://127.0.0.1:8080 npm start
```

It prints `Reference host on http://localhost:4174`. By then it has given each
tenant a first workflow and a data table, using that tenant's key.

## 5. Use the editor inside the page

Open **http://localhost:4174/t/acme**. This is the host's page, with Acme's name
and colour, and the editor is inside it. It shows one node, **Signup webhook**.

1. Hover the **Signup webhook** node and click the **+** beside it.
2. Search for **No Operation** and pick it.
3. Click **Save**.
4. Click **Execute**, keep the sample request it offers, and click
   **Run with this request**.

Now look at the **Activity** list under the editor. It belongs to the host page,
and the newest line is on top:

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

Your page hears what happens in the editor (the `editor:` lines) and can follow a
run as it goes (the indented ones).

Click **Fire signup webhook** to have the host start the workflow itself. When the
run is done, the host writes a row, and it appears under **Datastore · signups**.

Then open **http://localhost:4174/t/birch**. That is the other customer: another
name, another colour, another language (Birch's editor is in Indonesian), and
nothing of Acme's in sight.

## What the host did

These three pieces are what you write in your own product. They are copied from
`sdk/examples/reference-host`.

### Your server asks for a session

The page never holds a key. It asks its own server, which checks who the customer
is and asks KilasFlow for a short-lived token, good for one workflow on one site:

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

`mountWorkflowEditor` puts the editor in an element of your page and tells you what
happens in it through `onEvent`:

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

To show a run live, the page needs a ticket that works once. Your server checks
that the run belongs to this customer, then asks for one:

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

The token in the browser can do very little. CI checks each of these against the
running server:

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
| The host stops with `acme has no API key` | Step 3 did not write the two `TENANT_…_API_KEY` lines. Stop both servers, go back to the root of the checkout, run the [clean up](#clean-up) line and start again from step 1. |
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

## With a published version

This page runs the latest code. For a real product you use a release: the
KilasFlow image and the SDK with the same version number. CI does not run this
variant.

`v0.1.0` with SDK `0.1.0` is the first pair. Look for a newer one on the
[tags page](https://github.com/kilaslab/kilas-flow/tags) and with
`npm view @kilaslab/flow-sdk versions`, because `0.1.0` has none of what the
changelog lists after it. Keep your checkout on `main`, where this page's host is.
Two steps change:

- **Step 2.** Use the Docker command with `ghcr.io/kilaslab/kilasflow:v0.1.0` in
  place of `kilasflow:local`.
- **Step 4.** Skip the first line, and in the host's folder run
  `npm install --save-exact @kilaslab/flow-sdk@0.1.0` in place of `npm install`.

Name the full versions, not `latest`.

## Where to go next

- **[Integration playbook](/guides/saas-playbook/)**: the whole job in order, from
  the first tenant to production.
- **[Example apps](/guides/embed-in-your-saas/)**: the same idea in Next.js and
  SvelteKit, with run history, data tables and roles.
- **[Branding and languages](/guides/white-label/)**: names, colours, dark mode and
  Indonesian.
- **[Embed sessions](/guides/embed-sessions/)**: everything a session can and
  can't do.
