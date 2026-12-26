import type { Frame, Page } from '@playwright/test';

import { expect, test } from '../fixtures';
import { installAxe, scan } from '../helpers/axe';
import { createEmbedSession, createWorkflow } from '../helpers/seed';

// A trigger that polls or holds a connection open can fail without a run to
// show for it. The editor says so, above the canvas, on the trigger and in its
// panel, and the workflow list marks the workflow.

// The poller looks every fifteen seconds, and the editor asks every ten.
const POLLED = { timeout: 45_000 };

function feedWorkflow(name: string, url: string): Record<string, unknown> {
	return {
		schemaVersion: 1,
		name,
		nodes: [
			{ id: 'feed', name: 'Release notes', type: 'kilasflow.rssFeedReadTrigger', typeVersion: 1, position: { x: 0, y: 0 }, parameters: { feedUrl: url } },
			{ id: 'keep', name: 'Keep', type: 'kilasflow.noOp', typeVersion: 1, position: { x: 240, y: 0 } }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'feed', port: 'main' }, target: { nodeId: 'keep', port: 'main' } }],
		settings: {}
	};
}

async function call(baseURL: string, method: string, path: string, body?: unknown): Promise<any> {
	const response = await fetch(`${baseURL}/api/v1${path}`, { method, headers: { 'content-type': 'application/json' }, body: body === undefined ? undefined : JSON.stringify(body) });
	expect(response.ok, `${method} ${path}: ${response.status}`).toBe(true);
	return response.json();
}

async function shot(page: Page, name: string) {
	if (process.env.KILASFLOW_SHOTS) await page.screenshot({ path: `${process.env.KILASFLOW_SHOTS}/${name}.png` });
}

test('a trigger that cannot do its work says why, until it can', async ({ page, server, stub }) => {
	test.setTimeout(180_000);
	await installAxe(page);
	// The stub answers this with JSON, which is no feed.
	const workflow = await createWorkflow(server.baseURL, feedWorkflow('Follow releases', stub.url('/private-path')));
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const tile = page.locator('.svelte-flow__node[data-id="feed"]');
	await expect(tile).toBeVisible();
	await expect(page.getByTestId('trigger-notes')).toHaveCount(0);
	await expect(tile.locator('[data-trigger-state]')).toHaveCount(0);

	await page.getByTestId('editor-active-switch').click();
	await expect(tile.locator('[data-trigger-state="pending"]')).toBeVisible({ timeout: 15_000 });
	const note = page.getByTestId('trigger-notes').getByRole('listitem');
	await expect(note).toContainText("Release notes isn't starting runs.", POLLED);
	await expect(note).toContainText("The answer isn't something this trigger can read.");
	await expect(note).toContainText('Next try at');
	await expect(tile.locator('[data-trigger-state="failing"]')).toBeVisible();
	// Where it failed is for the server's log, not for everybody who may look.
	const answer = await call(server.baseURL, 'GET', `/workflows/${workflow.id}/triggers`);
	expect(answer).toMatchObject([{ nodeId: 'feed', kind: 'poll', state: 'failing', problem: 'unexpected_answer' }]);
	expect(JSON.stringify(answer)).not.toContain('private-path');
	expect(await scan(page)).toEqual([]);
	await shot(page, 'trigger-failing-dark');

	await note.getByRole('button', { name: 'Show Release notes' }).press('Enter');
	const panel = page.locator('[data-trigger-status="failing"]');
	await expect(panel).toContainText('Not starting runs.');
	await shot(page, 'trigger-failing-panel');
	await note.getByRole('button', { name: 'Dismiss the note about Release notes' }).press('Enter');
	await expect(page.getByTestId('trigger-notes')).toHaveCount(0);
	await expect(tile.locator('[data-trigger-state="failing"]')).toBeVisible();

	await page.evaluate(() => localStorage.setItem('kilasflow.theme', 'light'));
	await page.reload();
	await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
	await expect(note).toBeVisible();
	await tile.click();
	await expect(panel).toBeVisible();
	expect(await scan(page)).toEqual([]);
	await shot(page, 'trigger-failing-light');

	// The list has it too, on a phone as an icon.
	await page.goto(`${server.baseURL}/app/workflows`);
	await expect(page.getByTestId('workflow-trigger-failing')).toBeVisible();
	expect(await scan(page)).toEqual([]);
	await shot(page, 'trigger-list');

	// Publishing the repaired workflow checks at once, not at the next try.
	const stored = await call(server.baseURL, 'GET', `/workflows/${workflow.id}`);
	await call(server.baseURL, 'PUT', `/workflows/${workflow.id}`, { ...feedWorkflow('Follow releases', stub.url('/feed')), baseVersionId: stored.latestVersion.id });
	await call(server.baseURL, 'POST', `/workflows/${workflow.id}/activate`);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(tile.locator('[data-trigger-state="ok"]')).toBeVisible(POLLED);
	await expect(page.getByTestId('trigger-notes')).toHaveCount(0);
	await tile.dblclick();
	await expect(page.locator('[data-trigger-status="ok"]')).toContainText('Last checked at');
	await shot(page, 'trigger-ok-panel');
	await page.goto(`${server.baseURL}/app/workflows`);
	await expect(page.getByTestId('workflow-active-switch')).toBeVisible();
	await expect(page.getByTestId('workflow-trigger-failing')).toHaveCount(0);
});

test('an embedded editor that may only look shows it, in the language and on the screen it has', async ({ page, server, stub }) => {
	test.setTimeout(120_000);
	const workflow = await createWorkflow(server.baseURL, feedWorkflow('Follow releases', stub.url('/private-path')));
	await call(server.baseURL, 'POST', `/workflows/${workflow.id}/activate`);
	const session = await createEmbedSession(server.baseURL, { workflowId: workflow.id, scopes: ['workflow:read'], origin: stub.origin });
	await page.emulateMedia({ colorScheme: 'dark' });
	await page.setViewportSize({ width: 390, height: 844 });
	const query = new URLSearchParams({ server: server.baseURL, workflow: workflow.id, token: session.token, scopes: 'workflow:read', locale: 'id', theme: 'dark' });
	await page.goto(`${stub.url('/host')}?${query}`);
	const embedded = (): Frame | undefined => page.frames().find((frame) => frame.url().includes('/embed/'));
	await expect.poll(() => Boolean(embedded()), { timeout: 30_000 }).toBe(true);
	const note = embedded()!.getByTestId('trigger-notes').getByRole('listitem');
	await expect(note).toContainText('Release notes tidak memulai run.', POLLED);
	await expect(note).toContainText('Jawabannya tidak bisa dibaca trigger ini.');
	await expect(note.getByRole('button', { name: 'Lihat Release notes' })).toBeVisible();
	await shot(page, 'trigger-embed-phone-dark-id');
	const wide = await embedded()!.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
	expect(wide).toBeLessThanOrEqual(0);
});

test('a revision published from the history is looked at at once', async ({ page, server, stub }) => {
	test.setTimeout(90_000);
	const hook = feedWorkflow('Follow releases', stub.url('/private-path'));
	const saved = await createWorkflow(server.baseURL, hook);
	const nodes = hook.nodes as Record<string, unknown>[];
	const stored = await call(server.baseURL, 'GET', `/workflows/${saved.id}`);
	await call(server.baseURL, 'PUT', `/workflows/${saved.id}`, {
		...hook,
		nodes: [{ ...nodes[0], type: 'kilasflow.webhook', parameters: { path: 'called' } }, nodes[1]],
		baseVersionId: stored.latestVersion.id
	});
	await call(server.baseURL, 'POST', `/workflows/${saved.id}/activate`);
	await page.goto(`${server.baseURL}/app/workflows/${saved.id}`);
	await expect(page.locator('.svelte-flow__node[data-id="feed"]')).toBeVisible();
	await page.getByRole('button', { name: 'History', exact: true }).click();
	const history = page.locator('[data-history-panel]');
	await history.getByRole('list', { name: 'Saved revisions' }).getByRole('button').last().click();
	await history.getByRole('button', { name: 'Publish', exact: true }).click();
	await page.getByLabel('Confirm publish').getByRole('button', { name: 'Publish', exact: true }).click();
	await page.getByRole('button', { name: 'Back to draft' }).last().click();
	await expect(page.getByTestId('trigger-notes')).toContainText('Release notes', POLLED);
});
