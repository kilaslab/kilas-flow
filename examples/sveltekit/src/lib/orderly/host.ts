/**
 * Orderly's backend half of the KilasFlow integration.
 *
 * Orderly is a pretend order-management SaaS with two customers, Acme Coffee
 * and Birch Books. Each customer is one KilasFlow tenant with its own API key,
 * and this file is everything the host's backend does with those keys:
 * provisioning, authorization, minting embed sessions, publishing host events
 * and reading usage. It runs on the server only. The browser never sees a key,
 * only the short-lived session tokens minted below.
 *
 * The file is framework-neutral and carried byte for byte by
 * examples/nextjs/lib/orderly/host.ts and
 * examples/sveltekit/src/lib/orderly/host.ts (`make examples-core-check`).
 * Each app only maps its own requests, cookies and env onto it.
 */
import { createHmac, randomInt, randomUUID, timingSafeEqual } from 'node:crypto';
import {
	KilasFlowError,
	tenantClientFactory,
	type EmbedScope,
	type EmbedSessionRequest,
	type KilasFlowClient
} from '@kilaslab/flow-sdk/server';
import type { EmbedSessionHandle } from '@kilaslab/flow-sdk/browser';
import type { WorkflowCreateInput } from '@kilaslab/flow-sdk';

// --- The host's own customers and users ----------------------------------------

export type TenantSlug = 'acme' | 'birch';
export type Role = 'admin' | 'viewer';

/** One Orderly customer: one KilasFlow tenant, its look and its language. */
export interface Tenant {
	slug: TenantSlug;
	name: string;
	/** The language the embedded frames speak. KilasFlow ships `en` and `id`. */
	locale: 'en' | 'id';
	/** The host metadata value that files this customer's automations in one folder. */
	workspace: string;
	/** White-label values for every frame. Values only, never markup. */
	branding: NonNullable<EmbedSessionRequest['branding']>;
}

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

/** Orderly's user directory. A real host reads this from its own database. */
export interface User {
	id: string;
	name: string;
	email: string;
	tenant: TenantSlug;
	role: Role;
}

export const USERS: readonly User[] = [
	{ id: 'ana', name: 'Ana Putri', email: 'ana@acme.example', tenant: 'acme', role: 'admin' },
	{ id: 'vic', name: 'Vic Tan', email: 'vic@acme.example', tenant: 'acme', role: 'viewer' },
	{ id: 'bima', name: 'Bima Sakti', email: 'bima@birch.example', tenant: 'birch', role: 'admin' }
];

/**
 * Orderly's roles mapped onto embed scopes. KilasFlow has no roles of its own
 * for a host's users: the host decides what each session may do when it mints.
 */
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

/** The metadata key Orderly files automations under; the value is the tenant's workspace. */
export const WORKSPACE_KEY = 'orderly:workspace';

/** How long a sign-in lasts. The signed cookie value carries its own expiry. */
export const SESSION_TTL_SECONDS = 8 * 60 * 60;

/** Marks the automation Orderly provisions for every customer. */
const STARTER_KEY = 'orderly:starter';
/** Set once the starter has been activated, so provisioning never turns it back on. */
const STARTER_ACTIVATED_KEY = 'orderly:starter-activated';
/** The one host event Orderly publishes. */
export const ORDER_EVENT = 'order.created';
/** The only node types an Orderly customer may place. */
export const NODE_TYPES = [
	'kilasflow.hostEvent',
	'kilasflow.datastore',
	'kilasflow.if',
	'kilasflow.filter',
	'kilasflow.switch',
	'kilasflow.set',
	'kilasflow.noOp',
	'kilasflow.httpRequest',
	'kilasflow.stickyNote'
];

/** A refusal the app turns into its own 401, 403 or 404 page or response. */
export class HostError extends Error {
	constructor(
		readonly status: 401 | 403 | 404,
		message: string
	) {
		super(message);
		this.name = 'HostError';
	}
}

// --- Configuration -------------------------------------------------------------

export interface HostConfig {
	/** Where this backend reaches KilasFlow, e.g. http://127.0.0.1:8080. */
	kilasflowUrl: string;
	/** Where the browser reaches KilasFlow. Often the same; different behind a proxy or in a container. */
	publicUrl: string;
	/** This app's exact origin, e.g. http://localhost:3000. Every session is bound to it. */
	appOrigin: string;
	/** Signs the sign-in cookie. At least 32 characters. */
	sessionSecret: string;
	/** One KilasFlow API key per customer, from your secret store. */
	tenantKeys: Partial<Record<TenantSlug, string>>;
}

/** What the app shows on its usage page, for the signed-in user's tenant. */
export interface UsageSummary {
	from: string;
	to: string;
	executions: number;
	succeeded: number;
	failed: number;
	nodeRuns: number;
	durationMs: number;
}

/** What publishing one order started. */
export interface OrderOutcome {
	orderId: string;
	/** The automations that heard `order.created` and the run each started. */
	started: { workflowId: string; executionId: string }[];
}

/** Everything Orderly's backend knows about one customer's KilasFlow tenant. */
interface Provisioned {
	ordersTableId: string;
}

export type Orderly = ReturnType<typeof createOrderly>;

export function createOrderly(config: HostConfig) {
	const appOrigin = new URL(config.appOrigin).origin;
	// A token bound to an origin the host did not mean is a token for someone
	// else's page, so the configured value must already be exactly an origin.
	if (appOrigin !== config.appOrigin) {
		throw new Error(`APP_ORIGIN must be an exact origin such as http://localhost:3000, got ${config.appOrigin}`);
	}
	if (config.sessionSecret.length < 32) throw new Error('SESSION_SECRET must be at least 32 characters');

	// One fixed-key client per tenant. There is no shared client whose key
	// could be swapped, so a request cannot go out as the wrong customer.
	const forTenant = tenantClientFactory({ baseUrl: config.kilasflowUrl });
	const clients = {} as Record<TenantSlug, KilasFlowClient>;
	for (const slug of Object.keys(TENANTS) as TenantSlug[]) {
		const key = config.tenantKeys[slug];
		if (!key) throw new Error(`no KilasFlow API key for ${slug}: run examples/setup.mjs, or set ${slug.toUpperCase()}_API_KEY`);
		clients[slug] = forTenant(key);
	}

	const provisioning = new Map<TenantSlug, Promise<Provisioned>>();

	/**
	 * Makes sure the tenant has Orderly's orders table and starter automation,
	 * once per process. Safe to re-run: both are looked up before they are made.
	 */
	function provisioned(slug: TenantSlug): Promise<Provisioned> {
		let pending = provisioning.get(slug);
		if (!pending) {
			pending = provision(clients[slug], TENANTS[slug]);
			// A failure (KilasFlow not up yet) is retried on the next request.
			pending.catch(() => provisioning.delete(slug));
			provisioning.set(slug, pending);
		}
		return pending;
	}

	function sign(payload: string): string {
		return createHmac('sha256', config.sessionSecret).update(payload).digest('base64url');
	}

	function client(user: User): KilasFlowClient {
		return clients[user.tenant];
	}

	/**
	 * Mints one session for the signed-in user. The origin is the configured
	 * constant, never a request header; the branding and the user come from
	 * the host's own records.
	 */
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

	/**
	 * The workflow, if it is in the user's customer's folder. Another tenant's id
	 * answers 404 from KilasFlow itself (the tenant key cannot see it); a
	 * workflow of this tenant outside the folder answers 404 here.
	 */
	async function ownWorkflow(user: User, workflowId: string) {
		try {
			const workflow = await client(user).getWorkflow(workflowId);
			if (workflow.metadata?.[WORKSPACE_KEY] !== TENANTS[user.tenant].workspace) throw new HostError(404, 'No such automation');
			return workflow;
		} catch (error) {
			if (error instanceof KilasFlowError && (error.status === 404 || error.status === 422)) throw new HostError(404, 'No such automation');
			throw error;
		}
	}

	return {
		/** The KilasFlow address the browser loads frames and API calls from. */
		baseUrl: config.publicUrl,

		users: USERS,

		tenantOf(user: User): Tenant {
			return TENANTS[user.tenant];
		},

		/**
		 * The cookie value that signs `userId` in until SESSION_TTL_SECONDS
		 * from now. Set the cookie's own max-age to the same.
		 */
		signIn(userId: string, now = Date.now()): string {
			if (!USERS.some((user) => user.id === userId)) throw new HostError(404, 'No such user');
			const payload = `${userId}.${Math.floor(now / 1000) + SESSION_TTL_SECONDS}`;
			return `${payload}.${sign(payload)}`;
		},

		/** The user a cookie value names, or null for no cookie, a forged one or an expired one. */
		currentUser(cookie: string | undefined, now = Date.now()): User | null {
			// Read from the right, so a user id may hold dots (an email, say).
			const parts = (cookie ?? '').split('.');
			const signature = parts.pop();
			const expires = parts.pop();
			const userId = parts.join('.');
			if (!userId || !expires || !signature) return null;
			const expected = Buffer.from(sign(`${userId}.${expires}`));
			const given = Buffer.from(signature);
			if (expected.length !== given.length || !timingSafeEqual(expected, given)) return null;
			if (!/^\d+$/.test(expires) || Number(expires) * 1000 <= now) return null;
			return USERS.find((user) => user.id === userId) ?? null;
		},

		/**
		 * A session for the user's folder of automations: the browser lists
		 * and creates them itself, with the token, and sees nothing outside it.
		 */
		async workspaceSession(user: User): Promise<EmbedSessionHandle> {
			await provisioned(user.tenant);
			return mint(user, { workspace: { key: WORKSPACE_KEY, value: TENANTS[user.tenant].workspace }, allow: { nodeTypes: NODE_TYPES } }, SCOPES[user.role].workspace);
		},

		/** The automation's name, after the same check `editorSession` makes. */
		async automationName(user: User, workflowId: string): Promise<string> {
			return (await ownWorkflow(user, workflowId)).name;
		},

		/**
		 * A session for one automation's editor and run history. Minting is the
		 * host's authorization decision: KilasFlow checks the workflow is the
		 * tenant's, only Orderly knows it is this user's to open.
		 */
		async editorSession(user: User, workflowId: string): Promise<EmbedSessionHandle> {
			const { ordersTableId } = await provisioned(user.tenant);
			await ownWorkflow(user, workflowId);
			return mint(user, { workflowId, allow: { datastores: [ordersTableId], nodeTypes: NODE_TYPES } }, SCOPES[user.role].workflow);
		},

		/** A session for the tenant's orders table, read-only for a viewer. */
		async ordersSession(user: User): Promise<EmbedSessionHandle> {
			const { ordersTableId } = await provisioned(user.tenant);
			return mint(user, { datastoreId: ordersTableId }, SCOPES[user.role].orders);
		},

		/**
		 * Publishes `order.created` for a made-up order. Every active automation
		 * of this tenant that listens for it runs; KilasFlow fans it out.
		 */
		async simulateOrder(user: User): Promise<OrderOutcome> {
			if (user.role !== 'admin') throw new HostError(403, 'Only an admin can place a test order');
			await provisioned(user.tenant);
			const eventId = randomUUID();
			const orderId = `${user.tenant === 'acme' ? 'AC' : 'BB'}-${randomInt(1000, 10_000)}`;
			const customers = ['Sari', 'Budi', 'Dewi', 'Rizky', 'Maya'];
			const outcome = await client(user).publishEvent(
				{
					eventId,
					type: ORDER_EVENT,
					payload: { orderId, customer: customers[randomInt(customers.length)], total: randomInt(5, 200) },
					occurredAt: new Date().toISOString()
				},
				{ idempotencyKey: `order:${eventId}` }
			);
			return {
				orderId,
				started: (outcome.matched ?? []).map(({ workflowId, executionId }) => ({ workflowId, executionId }))
			};
		},

		/** This month's metered usage of the user's tenant, as KilasFlow counts it. */
		async usage(user: User): Promise<UsageSummary> {
			const usage = await client(user).getUsage({ granularity: 'total' });
			const totals = usage.totals;
			return {
				from: usage.from,
				to: usage.to,
				executions: totals.executions,
				succeeded: totals.succeeded,
				failed: totals.failed,
				nodeRuns: totals.nodeRuns,
				durationMs: totals.durationMs
			};
		}
	};
}

/**
 * Creates what Orderly gives every customer, unless the tenant has it already:
 * an `orders` data table and one active starter automation, filed in the
 * customer's folder, that saves each `order.created` event into the table.
 *
 * Two hosts can share a tenant (both example apps run against one KilasFlow),
 * and their first requests can provision at the same moment. The table's name
 * is unique per tenant, so the loser of that race reads the winner's table.
 * Two starters can still both be created; every pass keeps the one with the
 * lowest id and deletes the others, so each order is saved once. (Between
 * those deletes and the survivor's activation an order is saved by no
 * starter; that window exists only while two hosts provision at once.)
 *
 * The starter is activated once: a label records it, so a customer who turns
 * it off keeps it off, and an activation that failed is tried again on the
 * next pass.
 */
async function provision(client: KilasFlowClient, tenant: Tenant): Promise<Provisioned> {
	const ordersTableId = await ordersTable(client);
	for (let attempt = 1; ; attempt += 1) {
		try {
			await starter(client, tenant, ordersTableId);
			return { ordersTableId };
		} catch (error) {
			// The other host deleted the survivor this pass picked: look again.
			if (!(error instanceof KilasFlowError && error.status === 404) || attempt === 3) throw error;
		}
	}
}

/** Makes sure exactly one starter exists, and activates it the first time. */
async function starter(client: KilasFlowClient, tenant: Tenant, ordersTableId: string): Promise<void> {
	const listStarters = () => client.listWorkflows({ metadata: { [STARTER_KEY]: 'true' } });
	let starters = await listStarters();
	if (starters.length === 0) {
		await client.createWorkflow(starterDocument(tenant, ordersTableId));
		starters = await listStarters();
	}
	const [keep, ...extra] = [...starters].sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
	if (!keep) throw new Error(`the starter automation for ${tenant.name} was created but is not listed`);
	for (const duplicate of extra) {
		try {
			await client.deleteWorkflow(duplicate.id);
		} catch (error) {
			// The other host deleted it first.
			if (!(error instanceof KilasFlowError && error.status === 404)) throw error;
		}
	}
	if (keep.metadata?.[STARTER_ACTIVATED_KEY] === 'true') return;
	// Active, so a published order.created runs it.
	if (!keep.active) await client.activateWorkflow(keep.id);
	await client.setWorkflowMetadata(keep.id, { ...keep.metadata, [STARTER_ACTIVATED_KEY]: 'true' });
}

/** The tenant's `orders` table, made on first use. */
async function ordersTable(client: KilasFlowClient): Promise<string> {
	const find = async () => (await client.listDatastores()).items?.find((table) => table.name === 'orders')?.id;
	const found = await find();
	if (found) return found;
	try {
		const created = await client.createDatastore({
			name: 'orders',
			columns: [
				{ name: 'orderId', type: 'string' },
				{ name: 'customer', type: 'string' },
				{ name: 'total', type: 'number' }
			]
		});
		return created.id;
	} catch (error) {
		// Another host made it between the list and the create.
		if (error instanceof KilasFlowError && error.status === 409) {
			const raced = await find();
			if (raced) return raced;
		}
		throw error;
	}
}

/** The starter automation: Host Event "order.created" into the orders table. */
function starterDocument(tenant: Tenant, ordersTableId: string): WorkflowCreateInput {
	return {
		schemaVersion: 1,
		name: tenant.locale === 'id' ? 'Simpan pesanan baru' : 'Save new orders',
		settings: {},
		// The folder label is set in the create, so the workflow never exists unfiled.
		metadata: { [WORKSPACE_KEY]: tenant.workspace, [STARTER_KEY]: 'true' },
		nodes: [
			{
				id: 'order',
				name: 'Order created',
				type: 'kilasflow.hostEvent',
				typeVersion: 1,
				position: { x: 0, y: 0 },
				parameters: { events: [ORDER_EVENT] }
			},
			{
				id: 'save',
				name: 'Save to orders',
				type: 'kilasflow.datastore',
				typeVersion: 1,
				position: { x: 280, y: 0 },
				parameters: {
					resource: 'row',
					operation: 'insert',
					dataTableId: { __rl: true, mode: 'id', value: ordersTableId },
					columns: {
						mappingMode: 'defineBelow',
						value: {
							orderId: { mode: 'expression', value: '{{ $json.payload.orderId }}' },
							customer: { mode: 'expression', value: '{{ $json.payload.customer }}' },
							total: { mode: 'expression', value: '{{ $json.payload.total }}' }
						}
					}
				}
			}
		],
		connections: [{ id: 'order-save', kind: 'main', source: { nodeId: 'order', port: 'main' }, target: { nodeId: 'save', port: 'main' } }]
	};
}
