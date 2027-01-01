import type { Page } from '@playwright/test';

import { apiJson } from '../fixtures/datastore';
import { expect, test } from '../fixtures';
import { createWorkflow, listExecutionIds } from '../helpers/seed';

// FEAT-k5d2mw. A step that asks for rows opens with the first one there, and
// the triggers most workflows start with are at the top of the list.

async function add(page: Page, query: string): Promise<void> {
	// Not the N key: the caret may still be in a field of the last step.
	await page.getByTestId('toolbar-add-step').click();
	await expect(page.getByRole('combobox', { name: 'Search nodes' })).toBeFocused();
	await page.keyboard.type(query);
	await page.getByTestId('node-picker').getByRole('option', { name: new RegExp(`^${query}`) }).first().click();
	await expect(page.getByTestId('node-picker')).toHaveCount(0);
}

test('the common triggers come first, and IF and Set open with a row to fill in', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'First rows', nodes: [], connections: [], settings: {} });
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(page.getByTestId('workflow-canvas')).toBeVisible();

	await page.keyboard.press('n');
	const options = page.getByTestId('node-picker').getByRole('option');
	await expect(options.nth(0)).toContainText('Manual Trigger');
	await expect(options.nth(1)).toContainText('Webhook');
	await expect(options.nth(2)).toContainText('Schedule');
	await options.nth(0).click();

	await add(page, 'Set');
	const set = page.getByRole('region', { name: 'Set properties' });
	await set.getByRole('textbox', { name: 'Fields to set field name', exact: true }).fill('city');
	await set.getByRole('textbox', { name: 'Fields to set field value', exact: true }).fill('Bandung');

	await add(page, 'IF');
	const panel = page.getByRole('region', { name: 'IF properties' });
	const left = panel.getByLabel('Conditions left value 1', { exact: true });
	await expect(left).toBeVisible();
	await expect(panel).toContainText('Nothing to compare yet');
	await left.fill('{{ $json.city }}');
	await expect(panel).not.toContainText('Nothing to compare yet');
	await panel.getByLabel('Conditions right value 1', { exact: true }).fill('Bandung');

	await page.keyboard.press('ControlOrMeta+s');
	await expect(page.getByTestId('toolbar-save')).toBeDisabled();
	await page.getByTestId('toolbar-run').click();
	await expect.poll(() => listExecutionIds(server.baseURL, workflow.id)).toHaveLength(1);
	const [run] = await listExecutionIds(server.baseURL, workflow.id);
	await expect.poll(async () => (await apiJson(server.baseURL, 'GET', `/executions/${run}`)).status).toBe('succeeded');
});

test('a new Schedule already has a time, and says so once its last rule is gone', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'Daily', nodes: [], connections: [], settings: {} });
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(page.getByTestId('workflow-canvas')).toBeVisible();
	await add(page, 'Schedule');
	const panel = page.getByRole('region', { name: 'Schedule properties' });
	await expect(panel.getByRole('textbox', { name: 'Trigger at hour' })).toHaveValue('9');
	await expect(page.getByText('Add a schedule: without one it never starts')).toHaveCount(0);
	await panel.getByRole('button', { name: 'Remove Trigger interval 1', exact: true }).click();
	await page.getByTestId('toolbar-run').click();
	await expect(page.getByText('Add a schedule: without one it never starts').first()).toBeVisible();
});

// The hours of a Schedule were read in the server's zone, usually UTC, and
// nothing on the step said so: nine in the morning ran at four in Jakarta.
test.describe('in Jakarta', () => {
	test.use({ timezoneId: 'Asia/Jakarta' });
	test('a new Schedule runs on the clock of whoever adds it, and an older one offers to', async ({ page, server }) => {
		const settingsOf = async (id: string) => (await apiJson(server.baseURL, 'GET', `/workflows/${id}`)).latestVersion.document.settings;
		const workflow = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'Morning', nodes: [], connections: [], settings: {} });
		await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
		await expect(page.getByTestId('workflow-canvas')).toBeVisible();
		await add(page, 'Schedule');
		await expect(page.getByTestId('schedule-zone')).toContainText('your time zone, Asia/Jakarta');
		await page.keyboard.press('ControlOrMeta+s');
		await expect.poll(() => settingsOf(workflow.id)).toMatchObject({ timezone: 'Asia/Jakarta' });

		const older = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'Older', nodes: [{ id: 's', name: 'Schedule', type: 'kilasflow.schedule', typeVersion: 1, position: { x: 0, y: 0 }, parameters: { rule: { interval: [{ field: 'days', triggerAtHour: 9 }] } } }], connections: [], settings: {} });
		await page.goto(`${server.baseURL}/app/workflows/${older.id}`);
		await page.locator('[data-testid="workflow-canvas"] .svelte-flow__node').click();
		const zone = page.getByTestId('schedule-zone');
		await expect(zone).toContainText('may not be yours');
		await zone.getByRole('button', { name: 'Use Asia/Jakarta' }).click();
		await expect(zone).toContainText('your time zone, Asia/Jakarta');
		await page.keyboard.press('ControlOrMeta+s');
		await expect.poll(() => settingsOf(older.id)).toMatchObject({ timezone: 'Asia/Jakarta' });
	});
});
