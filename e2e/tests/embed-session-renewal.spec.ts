import type { Page } from '@playwright/test';

import { addColumn, createDatastore, insertRow, uniqueName } from '../fixtures/datastore';
import { expect, test } from '../fixtures';
import { createCredential, createEmbedSession, createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';

// A host's page left open for hours, or a laptop that slept: the session has
// ended and the host hands over a new one. The frame goes on where it was, and
// what could not be read meanwhile is read then.

const ENDED = 'ended';
const step = (id: string, name: string, type: string, x: number, more: Record<string, unknown> = {}) => ({ id, name, type: `kilasflow.${type}`, typeVersion: 1, position: { x, y: 0 }, parameters: {}, ...more });

/** Opens a frame on the host page. */
async function open(page: Page, server: { baseURL: string }, stub: { url(path: string): string }, subject: Record<string, string>, session: { token: string; scopes: string[] }) {
	const query = new URLSearchParams({ server: server.baseURL, ...subject, token: session.token, scopes: session.scopes.join(',') });
	await page.goto(`${stub.url('/host')}?${query}`);
	return page.frameLocator('#e2e-frame');
}

/** What the SDK's setSession posts. */
async function renew(page: Page, server: { baseURL: string }, message: Record<string, unknown>) {
	await page.evaluate(([origin, data]) => (document.querySelector('iframe') as HTMLIFrameElement).contentWindow!.postMessage({ type: 'kilasflow:embed-session', ...(data as object) }, origin as string), [server.baseURL, message] as const);
}

test('an editor opened with an ended session has everything once the host renews it, and keeps its edits when a renewal is unusable', async ({ page, server, stub }) => {
	const credential = await createCredential(server.baseURL, { name: 'Shop key', type: 'httpHeaderAuth', fields: { name: 'X-Key', value: 'k' }, allowedDomains: ['example.com'] });
	const { id } = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Renewed',
		nodes: [
			step('manual', 'Manual Trigger', 'manual', 0),
			step('http', 'Call API', 'httpRequest', 240, { parameters: { method: 'GET', url: 'https://example.com', authentication: 'genericCredentialType', genericAuthType: 'httpHeaderAuth' }, credentials: { httpHeaderAuth: credential.id } })
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'http', port: 'main' } }],
		settings: {}
	});
	const session = await createEmbedSession(server.baseURL, { workflowId: id, origin: stub.origin });
	const frame = await open(page, server, stub, { workflow: id }, { ...session, token: ENDED });
	await expect(frame.getByRole('alert')).toBeVisible({ timeout: 30_000 });
	await renew(page, server, { token: session.token, scopes: session.scopes });
	const http = frame.locator('.svelte-flow__node[data-id="http"]');
	await http.click();
	await expect(frame.getByTestId('credential-select')).toContainText('Shop key');

	await http.press('ArrowRight');
	await expect(frame.getByTestId('toolbar-save')).toBeEnabled();
	await renew(page, server, { token: session.token });
	await expect.poll(() => page.evaluate(() => (window as any).__e2eEvents.filter((event: any) => event.code === 'session-refused').length)).toBe(1);
	await expect(http).toBeVisible();
	await expect(frame.getByTestId('toolbar-save')).toBeEnabled();
});

test('the run list and the data table read again when the host renews the session', async ({ page, server, stub }) => {
	const { id } = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'Runs', nodes: [step('manual', 'Manual Trigger', 'manual', 0)], connections: [], settings: {} });
	await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, id));
	const runs = await createEmbedSession(server.baseURL, { workflowId: id, origin: stub.origin, scopes: ['workflow:read'] });
	let frame = await open(page, server, stub, { workflow: id, surface: 'executions' }, { ...runs, token: ENDED });
	await expect(frame.getByRole('button', { name: 'Try again' })).toBeVisible({ timeout: 30_000 });
	await renew(page, server, { token: runs.token, scopes: runs.scopes });
	await expect(frame.getByTestId('embed-execution-row')).toHaveCount(1);

	const store = await createDatastore(server.baseURL, uniqueName('Contacts'));
	await addColumn(server.baseURL, store.id, 'name', 'string');
	await insertRow(server.baseURL, store.id, { name: 'Rina' });
	const answer = await fetch(`${server.baseURL}/api/v1/embed-sessions`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ datastoreId: store.id, scopes: ['datastore:read'], origin: stub.origin }) });
	const table = (await answer.json()) as { token: string; scopes: string[] };
	frame = await open(page, server, stub, { datastore: store.id }, { ...table, token: ENDED });
	await expect(frame.getByRole('button', { name: 'Try again' })).toBeVisible({ timeout: 30_000 });
	await renew(page, server, { token: table.token, scopes: table.scopes, datastoreId: store.id });
	await expect(frame.getByRole('cell', { name: 'Rina' })).toBeVisible();
});

test('the host\'s save says whether there was something to save', async ({ page, server, stub }) => {
	const { id } = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'Host save', nodes: [step('manual', 'Manual Trigger', 'manual', 0)], connections: [], settings: {} });
	const session = await createEmbedSession(server.baseURL, { workflowId: id, origin: stub.origin });
	const frame = await open(page, server, stub, { workflow: id }, session);
	const node = frame.locator('.svelte-flow__node[data-id="manual"]');
	await node.click({ timeout: 30_000 });
	const save = () =>
		page.evaluate(
			(origin) =>
				new Promise<any>((resolve) => {
					const requestId = `save-${Math.random()}`;
					window.addEventListener('message', (event) => event.data?.requestId === requestId && resolve(event.data));
					(document.querySelector('iframe') as HTMLIFrameElement).contentWindow!.postMessage({ type: 'kilasflow:command', requestId, command: 'save' }, origin);
				}),
			server.baseURL
		);
	expect(await save()).toMatchObject({ ok: true, saved: false, dirty: false, revision: 1 });
	await node.press('ArrowRight');
	await expect(frame.getByTestId('toolbar-save')).toBeEnabled();
	expect(await save()).toMatchObject({ ok: true, saved: true, dirty: false, revision: 2 });
});

test('a host that hands over one ended session after the other is not asked without end', async ({ page, server, stub }) => {
	const { id } = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'Gone', nodes: [step('manual', 'Manual Trigger', 'manual', 0)], connections: [], settings: {} });
	const session = await createEmbedSession(server.baseURL, { workflowId: id, origin: stub.origin });
	// Answers as the SDK's guide shows: each time the frame asks.
	await page.addInitScript(() => {
		if (window !== window.top) return;
		(window as any).asked = 0;
		window.addEventListener('message', (event) => {
			if (event.data?.type !== 'kilasflow:unauthorized' && event.data?.type !== 'kilasflow:session-expiring') return;
			const token = `ended-${++(window as any).asked}`;
			(event.source as Window).postMessage({ type: 'kilasflow:embed-session', token, scopes: ['workflow:read', 'workflow:write'], expiresAt: new Date(Date.now() - 3_600_000).toISOString() }, event.origin);
		});
	});
	const frame = await open(page, server, stub, { workflow: id }, { ...session, token: ENDED });
	await expect(frame.getByRole('alert')).toBeVisible({ timeout: 30_000 });
	await page.waitForTimeout(5_000);
	expect(await page.evaluate(() => (window as any).asked)).toBeLessThanOrEqual(2);
});

test('the run list asks for a session again after one of its runs was open', async ({ page, server, stub }) => {
	const { id } = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'Runs', nodes: [step('manual', 'Manual Trigger', 'manual', 0)], connections: [], settings: {} });
	await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, id));
	const runs = await createEmbedSession(server.baseURL, { workflowId: id, origin: stub.origin, scopes: ['workflow:read'] });
	const frame = await open(page, server, stub, { workflow: id, surface: 'executions' }, runs);
	await frame.getByTestId('embed-open-execution').click({ timeout: 30_000 });
	await frame.getByRole('button', { name: 'All runs' }).click();
	await expect(frame.getByTestId('embed-execution-row')).toHaveCount(1);
	await renew(page, server, { token: ENDED, scopes: runs.scopes });
	await frame.getByRole('button', { name: 'Refresh' }).click();
	await expect.poll(() => page.evaluate(() => (window as any).__e2eEvents.filter((event: any) => event.type === 'kilasflow:unauthorized').length)).toBe(1);
});
