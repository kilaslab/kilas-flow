/**
 * The browser half of Orderly's automation list: the page calls KilasFlow
 * itself with a workspace session, a token for one folder of workflows that
 * the backend minted (`workspaceSession` in host.ts). The token lists, reads,
 * creates and duplicates the folder's workflows, and nothing else: no save,
 * run or delete, and every workflow outside the folder answers 404.
 *
 * Framework-neutral and carried byte for byte by both example apps
 * (`make examples-core-check`).
 */
import type { EmbedSessionHandle } from '@kilaslab/flow-sdk/browser';

/** One row of the folder, as the workflow list returns it to an embed session. */
export interface Automation {
	id: string;
	name: string;
	active: boolean;
	updatedAt: string;
}

/** Hands back a fresh workspace session when the one in hand has expired. */
export type WorkspaceRefresher = () => Promise<EmbedSessionHandle>;

/**
 * Calls the KilasFlow API with the session's token in `X-KilasFlow-Embed`,
 * from this page's origin (the one the session is bound to). A 401 means the
 * token expired: it mints a new one once and retries.
 */
async function call<T>(
	baseUrl: string,
	session: EmbedSessionHandle,
	refresh: WorkspaceRefresher,
	path: string,
	init: { method?: string; body?: unknown } = {}
): Promise<{ result: T; session: EmbedSessionHandle }> {
	const send = (token: string) =>
		fetch(`${baseUrl}/api/v1${path}`, {
			method: init.method ?? 'GET',
			headers: { 'X-KilasFlow-Embed': token, ...(init.body === undefined ? {} : { 'Content-Type': 'application/json' }) },
			body: init.body === undefined ? undefined : JSON.stringify(init.body)
		});
	let current = session;
	let response = await send(current.token);
	if (response.status === 401) {
		current = await refresh();
		response = await send(current.token);
	}
	if (!response.ok) {
		const problem = (await response.json().catch(() => null)) as { detail?: string; title?: string } | null;
		throw new Error(problem?.detail ?? problem?.title ?? `KilasFlow answered ${response.status}`);
	}
	return { result: (await response.json()) as T, session: current };
}

/** The folder's automations, newest change first. */
export async function listAutomations(baseUrl: string, session: EmbedSessionHandle, refresh: WorkspaceRefresher) {
	const { result, session: current } = await call<Automation[]>(baseUrl, session, refresh, '/workflows');
	const automations = [...result].sort((a, b) => b.updatedAt.localeCompare(a.updatedAt));
	return { automations, session: current };
}

/**
 * Creates an automation in the folder: a Host Event trigger listening for
 * `order.created`, ready to build on in the editor. The server files it in the
 * folder itself; a create that sent `metadata` would be refused.
 */
export async function createAutomation(baseUrl: string, session: EmbedSessionHandle, refresh: WorkspaceRefresher, name: string) {
	const { result, session: current } = await call<{ id: string }>(baseUrl, session, refresh, '/workflows', {
		method: 'POST',
		body: {
			schemaVersion: 1,
			name,
			settings: {},
			nodes: [
				{
					id: 'order',
					name: 'Order created',
					type: 'kilasflow.hostEvent',
					typeVersion: 1,
					position: { x: 0, y: 0 },
					parameters: { events: ['order.created'] }
				}
			],
			connections: []
		}
	});
	return { id: result.id, session: current };
}
