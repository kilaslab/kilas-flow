---
title: Embed KilasFlow in your SaaS
description: A walk through the two example host apps, a Next.js one and a SvelteKit one, that put the editor, the run history and the data table grid inside a two-tenant SaaS. Every excerpt is the apps' own code, and CI drives both apps in a browser.
---

Orderly is a pretend order-management SaaS that gives its customers
automations, built on KilasFlow and shown under Orderly's brand. It lives in the
repository twice, once per stack, with the same pages:

- `examples/nextjs`: Next.js 16 App Router with `@kilaslab/flow-react`.
- `examples/sveltekit`: SvelteKit 3 with `@kilaslab/flow-svelte`.

This page reads their code in the order a request meets it. Orderly has two
customers, Acme Coffee and Birch Books, each a KilasFlow tenant with its own API
key, and three users: Ana (Acme admin), Vic (Acme viewer) and Bima (Birch
admin).

**This page is checked.** Every excerpt below is compared with the example's
file on each change, so it cannot drift from code that runs. CI's **Embed
example apps** job builds both apps and drives each one in a browser against a
real KilasFlow: sessions minted, the editor loaded, a test order's run in the
run history and its row in the grid, and Acme failing to reach Birch's
automation.

For the concepts behind each step, keep the
[SaaS integration playbook](/guides/saas-playbook/) and
[Embedding and multi-tenancy](/guides/embedding/) open beside this page.

## Run the apps

You need Node 22.17 or later, pnpm and Docker. From the repository root:

<!-- snippet: source examples/README.md -->
```sh
node examples/setup.mjs
cd examples/nextjs && pnpm install && pnpm dev       # http://localhost:3000
cd examples/sveltekit && pnpm install && pnpm dev    # http://localhost:3001
```

`setup.mjs` builds the SDK and the wrappers from the checkout, starts KilasFlow
with Docker Compose, creates both tenants with the operator key and writes each
app's environment with the tenant keys. The apps never see the operator key.
[The examples README](https://github.com/kilaslab/kilas-flow/tree/main/examples)
has the details, and how to point the apps at a KilasFlow you already run.

## One module holds every KilasFlow call

Both apps carry the same framework-neutral file, `lib/orderly/host.ts`, byte for
byte (`make examples-core-check` fails when they differ). The rest of each app is
routing and markup. It starts with one client per tenant, each fixed to that
tenant's key:

<!-- snippet: source examples/nextjs/lib/orderly/host.ts -->
```ts
// One fixed-key client per tenant. There is no shared client whose key
// could be swapped, so a request cannot go out as the wrong customer.
const forTenant = tenantClientFactory({ baseUrl: config.kilasflowUrl });
const clients = {} as Record<TenantSlug, KilasFlowClient>;
for (const slug of Object.keys(TENANTS) as TenantSlug[]) {
	const key = config.tenantKeys[slug];
	if (!key) throw new Error(`no KilasFlow API key for ${slug}: run examples/setup.mjs, or set ${slug.toUpperCase()}_API_KEY`);
	clients[slug] = forTenant(key);
}
```

There is no shared client whose key a request could swap, so a bug in a page
cannot send a call as the wrong customer.

## Mint sessions on the server

The browser never holds an API key. Every frame gets a short-lived embed session
that the backend mints after its own checks. `mint` puts in the parts the host
decides: the origin is a configured constant (never a request header), and the
branding and the user come from Orderly's own records.

<!-- snippet: source examples/nextjs/lib/orderly/host.ts -->
```ts
async function mint(user: User, subject: Pick<EmbedSessionRequest, 'workflowId' | 'datastoreId' | 'workspace' | 'allow'>, scopes: EmbedScope[]) {
	const tenant = TENANTS[user.tenant];
	const session = await client(user).createEmbedSession({
		...subject,
		scopes,
		origin: appOrigin,
		branding: tenant.branding,
		actor: { id: user.id, displayName: user.name }
	});
	return session as EmbedSessionHandle;
}
```

The scopes come from the user's role. A viewer gets read scopes only, so the same
editor opens read-only:

<!-- snippet: source examples/nextjs/lib/orderly/host.ts -->
```ts
const SCOPES: Record<Role, { workflow: EmbedScope[]; workspace: EmbedScope[]; orders: EmbedScope[] }> = {
	admin: {
		workflow: ['workflow:read', 'workflow:write', 'workflow:run', 'workflow:publish', 'workflow:activate'],
		workspace: ['workflow:read', 'workflow:write'],
		orders: ['datastore:read', 'datastore:write']
	},
	viewer: {
		workflow: ['workflow:read'],
		workspace: ['workflow:read'],
		orders: ['datastore:read']
	}
};
```

Opening one automation mints only after Orderly has checked the workflow is in
this customer's folder. KilasFlow itself would refuse another tenant's workflow,
because the tenant key cannot see it; the folder check is the host's own rule on
top.

<!-- snippet: source examples/nextjs/lib/orderly/host.ts -->
```ts
async editorSession(user: User, workflowId: string): Promise<EmbedSessionHandle> {
	const { ordersTableId } = await provisioned(user.tenant);
	await ownWorkflow(user, workflowId);
	return mint(user, { workflowId, allow: { datastores: [ordersTableId], nodeTypes: NODE_TYPES } }, SCOPES[user.role].workflow);
},
```

`allow` narrows what the embedded editor offers: this tenant's orders table in
the data table node, and only the node types Orderly sells.

## Render the frames

In Next.js the editor is a client component, and a Server Component can render
it directly: the session is plain data, and the refresher is a Server Function
that mints again with the same checks.

<!-- snippet: source examples/nextjs/app/(app)/automations/[id]/page.tsx -->
```tsx
<KilasFlowEditor
	className="frame"
	baseUrl={orderly.baseUrl}
	session={session}
	locale={tenant.locale}
	title={`${name} editor`}
	refreshSession={refreshEditorSession.bind(null, id)}
/>
```

In SvelteKit the page's server load mints the session, and the refresher asks
the app's own endpoint, which checks the signed-in user again:

<!-- snippet: source examples/sveltekit/src/routes/(app)/automations/[id]/+page.svelte -->
```svelte
<KilasFlowEditor
	class="frame"
	baseUrl={data.baseUrl}
	session={data.session}
	locale={data.tenant.locale}
	title="{data.name} editor"
	refreshSession={() => refresh({ kind: 'workflow', workflowId: data.id })}
/>
```

The run history (`<KilasFlowExecutions>`) and the orders grid
(`<KilasFlowDatastore>`) are mounted the same way, each from its own session.
The grid's session names one data table:

<!-- snippet: source examples/nextjs/lib/orderly/host.ts -->
```ts
async ordersSession(user: User): Promise<EmbedSessionHandle> {
	const { ordersTableId } = await provisioned(user.tenant);
	return mint(user, { datastoreId: ordersTableId }, SCOPES[user.role].orders);
},
```

## List a customer's automations with a workspace session

A customer's automations are filed in a folder: the workflow's host metadata
`orderly:workspace` holds the customer's folder name. A workspace session is a
token for that folder only, so the automation list calls KilasFlow straight from
the browser:

<!-- snippet: source examples/nextjs/lib/orderly/host.ts -->
```ts
async workspaceSession(user: User): Promise<EmbedSessionHandle> {
	await provisioned(user.tenant);
	return mint(user, { workspace: { key: WORKSPACE_KEY, value: TENANTS[user.tenant].workspace }, allow: { nodeTypes: NODE_TYPES } }, SCOPES[user.role].workspace);
},
```

With it, the browser lists, reads, creates and duplicates workflows in the
folder, and nothing else. A workflow it creates is filed in the folder by KilasFlow. Any
workflow outside the folder, including another tenant's, answers 404. The call
carries the token in `X-KilasFlow-Embed`, from the origin the session is bound
to:

<!-- snippet: source examples/nextjs/lib/orderly/workspace.ts -->
```ts
const send = (token: string) =>
	fetch(`${baseUrl}/api/v1${path}`, {
		method: init.method ?? 'GET',
		headers: { 'X-KilasFlow-Embed': token, ...(init.body === undefined ? {} : { 'Content-Type': 'application/json' }) },
		body: init.body === undefined ? undefined : JSON.stringify(init.body)
	});
```

## Brand every frame per customer

Each tenant's branding travels in its sessions, so one KilasFlow serves an amber,
light, English editor to Acme and a green, dark, Indonesian one to Birch:

<!-- snippet: source examples/nextjs/lib/orderly/host.ts -->
```ts
export const TENANTS: Record<TenantSlug, Tenant> = {
	acme: {
		slug: 'acme',
		name: 'Acme Coffee',
		locale: 'en',
		workspace: 'acme-ops',
		branding: { name: 'Acme Automations', accent: '#b45309', theme: 'light', fontFamily: 'system', radius: 8 }
	},
	birch: {
		slug: 'birch',
		name: 'Birch Books',
		locale: 'id',
		workspace: 'birch-ops',
		branding: { name: 'Otomasi Birch', accent: '#047857', theme: 'dark', fontFamily: 'system', radius: 12 }
	}
};
```

The language is the frame's `locale` property, and the accent, theme, font and
corner radius are values only, never markup. See
[White label](/guides/white-label/) for every field.

## Send your events into workflows

"Place a test order" publishes `order.created` once. Every active automation of
that customer with a Host Event trigger for it runs, and the starter automation
writes the order into the customer's `orders` table. The idempotency key makes a
retried publish start nothing twice:

<!-- snippet: source examples/nextjs/lib/orderly/host.ts -->
```ts
const outcome = await client(user).publishEvent(
	{
		eventId,
		type: ORDER_EVENT,
		payload: { orderId, customer: customers[randomInt(customers.length)], total: randomInt(5, 200) },
		occurredAt: new Date().toISOString()
	},
	{ idempotencyKey: `order:${eventId}` }
);
```

## Show usage per customer

KilasFlow meters runs per tenant, so the usage page reads the tenant's own
totals for this month, ready for billing:

<!-- snippet: source examples/nextjs/lib/orderly/host.ts -->
```ts
const usage = await client(user).getUsage({ granularity: 'total' });
const totals = usage.totals;
```

## Embedded chat

Not in the example apps. A workflow that starts from a public Chat Trigger has
its own embed surface, the `<kilasflow-chat>` widget every instance serves; it
needs no embed session. See [the chat widget](/guides/chat-widget/).

## From the checkout to the published packages

The apps install the SDK and the wrappers from the repository by path. The
orders page uses `<KilasFlowDatastore>`, so the switch needs a release of the
wrapper that has it: `npm view @kilaslab/flow-react version` (or `flow-svelte`)
prints the newest one on npm, and the package's changelog says whether the
component is in it. Then the switch is one command in the copied app:

<!-- snippet: source examples/README.md -->
```sh
pnpm add @kilaslab/flow-sdk@latest @kilaslab/flow-react@latest     # nextjs
pnpm add @kilaslab/flow-sdk@latest @kilaslab/flow-svelte@latest    # sveltekit
```
