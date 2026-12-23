import type { Page } from '@playwright/test';

import { expect, test } from '../fixtures';
import { createWorkflow, listExecutionIds } from '../helpers/seed';

// The editor answers without getting in the way: what an action or a run came
// to is said over the canvas and never pushes it, a run can be stopped where
// it was started, and focus goes back to where it came from.

test.use({ permissions: ['clipboard-read', 'clipboard-write'] });

const node = (id: string, name: string, type: string, x: number, parameters: Record<string, unknown> = {}) => ({
	id,
	name,
	type: `kilasflow.${type}`,
	typeVersion: 1,
	position: { x, y: 0 },
	parameters
});
const main = (id: string, source: string, target: string) => ({ id, kind: 'main', source: { nodeId: source, port: 'main' }, target: { nodeId: target, port: 'main' } });
const WAITING = {
	schemaVersion: 1,
	name: 'Wait for the shop',
	nodes: [node('start', 'Manual Trigger', 'manual', 0), node('wait', 'Pause', 'wait', 240, { resume: 'timeInterval', amount: 120, unit: 'seconds' }), node('done', 'Done', 'noOp', 480)],
	connections: [main('c1', 'start', 'wait'), main('c2', 'wait', 'done')],
	settings: {}
};
const tile = (page: Page, id: string) => page.locator(`[data-testid="workflow-canvas"] .svelte-flow__node[data-id="${id}"] .kf-node-tile`);
const top = async (page: Page, id: string) => Math.round((await tile(page, id).boundingBox())!.y);

test('a copy and a run are reported over the canvas, and the run is stopped where it was started', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, WAITING);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(tile(page, 'start')).toBeVisible();
	const still = await top(page, 'start');

	await tile(page, 'start').click();
	await page.keyboard.press('ControlOrMeta+c');
	const notes = page.getByTestId('canvas-notes');
	await expect(notes).toContainText('Copied 1 node.');
	expect(await top(page, 'start')).toBe(still);
	await notes.getByRole('button', { name: 'Dismiss' }).click();
	await expect(notes).toHaveCount(0);

	const button = page.getByTestId('canvas-execute');
	await button.click();
	await expect(button).toHaveText('Stop run');
	await expect(notes).toContainText('View execution');
	expect(await top(page, 'start')).toBe(still);
	await button.click();
	await expect(notes).toContainText('Run stopped.');
	await expect(button).toHaveText('Execute workflow');
	await expect(button).toBeFocused();
	await expect(notes.getByRole('alert')).toHaveCount(0);

	const [id] = await listExecutionIds(server.baseURL, workflow.id);
	const record = await (await fetch(`${server.baseURL}/api/v1/executions/${id}`)).json();
	expect(record.status).toBe('cancelled');
});

test('a refused activation lists each fault once, and the nodes stay where they are', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		...WAITING,
		name: 'Unfinished hook',
		nodes: [node('start', 'Webhook', 'webhook', 0), node('done', 'Reply', 'set', 240)],
		connections: [main('c1', 'start', 'done')]
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(tile(page, 'start')).toBeVisible();
	const still = await top(page, 'start');
	await page.getByTestId('editor-active-switch').click();
	const list = page.getByRole('list', { name: 'Workflow validation issues' });
	await expect(list.getByRole('listitem')).toHaveText(['Webhook: Path is required', 'Reply: Fields to Set is required']);
	await expect(page.getByRole('alert')).toHaveText("This workflow can't be activated yet. Fix these first:");
	// The list took its room from above the nodes, not from under the pointer.
	await expect.poll(() => top(page, 'start')).toBe(still);
});

test('Escape closes the shortcut list, and focus goes back to where it was', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, WAITING);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const opener = page.getByRole('button', { name: 'Keyboard shortcuts', exact: true });
	await opener.click();
	const dialog = page.getByRole('dialog', { name: 'Keyboard shortcuts' });
	await expect(dialog).toBeVisible();
	await expect(dialog).toContainText('Tidy up');
	expect(await dialog.evaluate((element) => element.contains(document.activeElement) && element.scrollHeight <= element.clientHeight + 1)).toBe(true);
	await page.keyboard.press('Escape');
	await expect(dialog).toHaveCount(0);
	await expect(opener).toBeFocused();

	// Renaming the workflow leaves focus on its name.
	await page.getByTestId('workflow-title').click();
	await page.keyboard.type('Renamed');
	await page.keyboard.press('Enter');
	await expect(page.getByTestId('workflow-title')).toBeFocused();
	await expect(page.getByTestId('workflow-title')).toHaveText('Renamed');
});
