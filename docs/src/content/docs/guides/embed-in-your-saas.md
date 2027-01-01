---
title: Example apps
description: Two complete apps, in Next.js and SvelteKit, that give two customers the editor, run history and data tables.
---

The repository has a small product called Orderly, whose customers build automations in
KilasFlow's editor under Orderly's brand. Start your own integration from it, or read how it
does a thing. There are two copies:

- `examples/nextjs`: Next.js 16 with `@kilaslab/flow-react`.
- `examples/sveltekit`: SvelteKit 3 with `@kilaslab/flow-svelte`.

## Run the apps

You need Node 22.17 or later, pnpm and Docker. From the root of the repository:

<!-- snippet: source examples/README.md -->
```sh
node examples/setup.mjs
cd examples/nextjs && pnpm install && pnpm dev       # http://localhost:3000
cd examples/sveltekit && pnpm install && pnpm dev    # http://localhost:3001
```

`setup.mjs` builds the packages, starts KilasFlow with Docker, creates a tenant for each
customer and writes their keys into the apps' settings. To use a KilasFlow that you already
run, see [the README](https://github.com/kilaslab/kilas-flow/tree/main/examples).

Sign in as Ana (admin at Acme Coffee), Vic (viewer at Acme Coffee) or Bima (admin at Birch
Books).

![Orderly, signed in as Ana at Acme Coffee, with the editor inside its own page after a run](../../../assets/home/embed-acme.webp)

## One client per customer

Every call to KilasFlow is in one file, `lib/orderly/host.ts`, which is the same in both apps.
It starts with one client for each tenant, so no request can go out with another customer's key:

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

## Sessions from your server

`mint` adds what the app decides itself. The origin is a setting, never a request header, and
the brand and the user come from Orderly's own data:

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

The user's role picks the scopes. A viewer gets the same editor, read-only:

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

Before it mints, the app checks that the workflow is in this customer's folder. `allow` limits
the editor to the customer's orders table and the node types that Orderly offers:

<!-- snippet: source examples/nextjs/lib/orderly/host.ts -->
```ts
async editorSession(user: User, workflowId: string): Promise<EmbedSessionHandle> {
	const { ordersTableId } = await provisioned(user.tenant);
	await ownWorkflow(user, workflowId);
	return mint(user, { workflowId, allow: { datastores: [ordersTableId], nodeTypes: NODE_TYPES } }, SCOPES[user.role].workflow);
},
```

## The editor in a page

In Next.js a Server Component renders the editor. The function that renews the session is a
Server Function with the same checks:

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

In SvelteKit the page's server load mints the session, and an endpoint of the app renews it:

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

`<KilasFlowExecutions>` shows the run history in the same way, and `<KilasFlowDatastore>` the
orders. The orders need a session for their data table:

<!-- snippet: source examples/nextjs/lib/orderly/host.ts -->
```ts
async ordersSession(user: User): Promise<EmbedSessionHandle> {
	const { ordersTableId } = await provisioned(user.tenant);
	return mint(user, { datastoreId: ordersTableId }, SCOPES[user.role].orders);
},
```

## The list of automations

Each customer's workflows carry the customer's folder in their metadata, under
`orderly:workspace`. A [workspace session](/guides/embed-sessions/#workspace-sessions) lets the
browser list, read, create and duplicate the workflows of that folder:

<!-- snippet: source examples/nextjs/lib/orderly/host.ts -->
```ts
async workspaceSession(user: User): Promise<EmbedSessionHandle> {
	await provisioned(user.tenant);
	return mint(user, { workspace: { key: WORKSPACE_KEY, value: TENANTS[user.tenant].workspace }, allow: { nodeTypes: NODE_TYPES } }, SCOPES[user.role].workspace);
},
```

The page then calls KilasFlow itself, with the token in a header:

<!-- snippet: source examples/nextjs/lib/orderly/workspace.ts -->
```ts
const send = (token: string) =>
	fetch(`${baseUrl}/api/v1${path}`, {
		method: init.method ?? 'GET',
		headers: { 'X-KilasFlow-Embed': token, ...(init.body === undefined ? {} : { 'Content-Type': 'application/json' }) },
		body: init.body === undefined ? undefined : JSON.stringify(init.body)
	});
```

## A brand for each customer

One KilasFlow shows Acme a light editor in English and Birch a dark one in Indonesian. The
[brand](/guides/white-label/) goes into each session, and the language is the `locale` of the
component:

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

## Events from your product

**Place a test order** publishes `order.created`. Every active automation of that customer that
listens for it runs, and the starter one writes the order into the `orders` table. With the
idempotency key, a repeated request starts nothing twice:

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

## Usage for the bill

The usage page reads what ran for this customer this month:

<!-- snippet: source examples/nextjs/lib/orderly/host.ts -->
```ts
const usage = await client(user).getUsage({ granularity: 'total' });
const totals = usage.totals;
```

## Use the published packages

The apps install the SDK and the components from the repository. In your own copy, take them
from npm:

<!-- snippet: source examples/README.md -->
```sh
pnpm add @kilaslab/flow-sdk@latest @kilaslab/flow-react@latest     # nextjs
pnpm add @kilaslab/flow-sdk@latest @kilaslab/flow-svelte@latest    # sveltekit
```

`npm view @kilaslab/flow-react version` prints the newest release. The orders page needs one
that has `<KilasFlowDatastore>`, which the package's changelog tells you.
