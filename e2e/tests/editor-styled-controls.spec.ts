import type { Locator, Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createEmbedSession, createWorkflow, httpWorkflowDocument, manualWorkflowDocument, runWorkflow, waitForExecution } from '../helpers/seed';
import { expectSelectValue, selectList } from '../helpers/styled-select';

// FEAT-f3hx3a in the editor: the inspector's selects, the workflow settings
// dialog's and the embed's run filters are the styled select the dashboard
// uses (dashboard-styled-controls.spec.ts), not native <select>s. Each is
// driven by the keyboard and by the pointer, and checked against what it
// writes: the saved document, the saved settings, the frame's filtered list.

/**
 * Picks `option` in the focused select with the keyboard only: Enter opens
 * the list, Home and ArrowDown walk to the option, Enter picks it. The list
 * closes, focus is back on the trigger and the trigger shows the choice.
 */
async function pickWithKeyboard(page: Page, list: Locator, trigger: Locator, option: string): Promise<void> {
	await expect(trigger).toBeFocused();
	await page.keyboard.press('Enter');
	await expect(list).toBeVisible();
	await expect(trigger).toHaveAttribute('aria-expanded', 'true');
	const names = (await list.getByRole('option').allTextContents()).map((name) => name.trim());
	const index = names.indexOf(option);
	expect(index, `"${option}" is one of ${JSON.stringify(names)}`).toBeGreaterThanOrEqual(0);
	await page.keyboard.press('Home');
	for (let i = 0; i < index; i += 1) await page.keyboard.press('ArrowDown');
	await expect(list.getByRole('option', { name: option, exact: true })).toHaveAttribute('data-highlighted', '');
	await page.keyboard.press('Enter');
	await expect(list).toBeHidden();
	await expect(trigger).toBeFocused();
	await expect(trigger).toHaveText(option);
}

/**
 * Picks `option` with the pointer, and checks first that the list is drawn
 * on top where it opened: the option is the element under its own corner,
 * not a panel or dialog it would have opened beneath.
 */
async function pickWithPointer(list: Locator, trigger: Locator, option: string): Promise<void> {
	await trigger.click();
	await expect(list).toBeVisible();
	const row = list.getByRole('option', { name: option, exact: true });
	await row.scrollIntoViewIfNeeded();
	await expect(row).toBeVisible();
	const onTop = await row.evaluate((element) => {
		const box = element.getBoundingClientRect();
		return element.ownerDocument.elementFromPoint(box.x + 4, box.y + box.height / 2)?.closest('[role="option"]') === element;
	});
	expect(onTop, `"${option}" is drawn above everything else`).toBe(true);
	await row.click();
	await expect(list).toBeHidden();
	await expect(trigger).toHaveText(option);
}

async function savedDocument(page: Page, baseURL: string, workflowID: string): Promise<{ nodes: { id: string; parameters?: Record<string, unknown> }[]; settings?: Record<string, unknown> }> {
	const response = await page.request.get(`${baseURL}/api/v1/workflows/${workflowID}`);
	return (await response.json()).latestVersion.document;
}

test('a node property select in the inspector is a styled select the keyboard and pointer drive, and a save keeps the pick', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, httpWorkflowDocument('E2E Inspector Select', 'https://example.com/'));
	await page.setViewportSize({ width: 1440, height: 900 });
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const nodes = page.locator('[data-testid="workflow-canvas"] .svelte-flow__node');
	await expect(nodes).toHaveCount(2);
	await nodes.filter({ hasText: 'Call stub' }).first().click();

	const panel = page.getByRole('region', { name: 'Call stub properties' });
	await expect(panel).toBeVisible();
	await expect(panel.locator('select')).toHaveCount(0);
	const method = panel.getByRole('combobox', { name: 'Method', exact: true });
	await expectSelectValue(method, 'GET');
	await expect(method).toHaveText('GET');
	// A closed select draws no list: the inspector pays for one only when it opens.
	await expect(selectList(page)).toHaveCount(0);

	// Keyboard: focus, open, walk, pick.
	await method.focus();
	await pickWithKeyboard(page, selectList(page), method, 'POST');
	await expectSelectValue(method, 'POST');

	// Escape closes the list and changes nothing, and leaves the inspector open.
	await page.keyboard.press('ArrowDown');
	await expect(selectList(page)).toBeVisible();
	await page.keyboard.press('ArrowDown');
	await page.keyboard.press('Escape');
	await expect(selectList(page)).toBeHidden();
	await expectSelectValue(method, 'POST');
	await expect(panel).toBeVisible();

	// The keys a native select kept from the canvas stay with the select:
	// Backspace and Delete delete no node and pick no "DELETE", Tab picks
	// nothing on its way out. A letter jumps, a repeated one steps on.
	await method.focus();
	await page.keyboard.press('Backspace');
	await page.keyboard.press('Delete');
	await expect(nodes).toHaveCount(2);
	await expectSelectValue(method, 'POST');
	await page.keyboard.press('p');
	await expectSelectValue(method, 'PUT');
	await page.keyboard.press('p');
	await expectSelectValue(method, 'PATCH');
	await method.focus();
	await page.keyboard.press('Tab');
	await expectSelectValue(method, 'PATCH');

	// Pointer: the list opens above the inspector, a click picks.
	await pickWithPointer(selectList(page), method, 'DELETE');
	await expectSelectValue(method, 'DELETE');

	const save = page.getByRole('button', { name: 'Save', exact: true });
	await save.click();
	await expect(save).toBeDisabled();
	await expect
		.poll(async () => (await savedDocument(page, server.baseURL, workflow.id)).nodes.find((node) => node.id === 'http')?.parameters?.method)
		.toBe('DELETE');

	await page.reload();
	await page.locator('[data-testid="workflow-canvas"] .svelte-flow__node').filter({ hasText: 'Call stub' }).first().click();
	const reloaded = page.getByRole('region', { name: 'Call stub properties' }).getByRole('combobox', { name: 'Method', exact: true });
	await expectSelectValue(reloaded, 'DELETE');
	await expect(reloaded).toHaveText('DELETE');
});

test('the workflow settings dialog\'s selects are styled selects, and Apply then Save keeps what they hold', async ({ page, server }) => {
	const handler = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Error Handler'));
	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Settings Selects'));
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(page.locator('[data-testid="workflow-canvas"] .svelte-flow__node')).toHaveCount(1);

	await page.getByTestId('workflow-settings-toolbar').click();
	const dialog = page.getByTestId('workflow-settings-dialog');
	await expect(dialog).toBeVisible();
	await expect(dialog.locator('select')).toHaveCount(0);

	const errorWorkflow = dialog.getByRole('combobox', { name: 'Error workflow', exact: true });
	const failed = dialog.getByRole('combobox', { name: 'Failed executions', exact: true });
	const manual = dialog.getByRole('combobox', { name: 'Manual executions', exact: true });
	const timezone = dialog.getByRole('combobox', { name: 'Timezone', exact: true });
	await expectSelectValue(errorWorkflow, '');
	await expect(errorWorkflow).toHaveText('None');
	await expectSelectValue(timezone, '');
	await expect(timezone).toHaveText('Server default');
	await expectSelectValue(failed, '');
	await expect(failed).toHaveText('Default (save)');

	// The error workflow by keyboard: the list offers every other workflow,
	// never this one.
	await errorWorkflow.focus();
	await page.keyboard.press('Enter');
	const list = selectList(page);
	await expect(list.getByRole('option', { name: 'E2E Error Handler', exact: true })).toBeVisible();
	await expect(list.getByRole('option', { name: 'E2E Settings Selects', exact: true })).toHaveCount(0);
	// Escape closes the list, not the dialog around it.
	await page.keyboard.press('Escape');
	await expect(list).toBeHidden();
	await expect(dialog).toBeVisible();
	await pickWithKeyboard(page, list, errorWorkflow, 'E2E Error Handler');
	await expectSelectValue(errorWorkflow, handler.id);

	// The saving rows by pointer, the list drawn above the dialog.
	await pickWithPointer(list, failed, 'Do not save');
	await expectSelectValue(failed, 'none');
	await pickWithPointer(list, manual, 'Save');
	await expectSelectValue(manual, 'true');

	// The zone list is the runtime's few hundred zones; the one picked is
	// scrolled to, still drawn above the dialog.
	await pickWithPointer(list, timezone, 'UTC');
	await expectSelectValue(timezone, 'UTC');

	await dialog.getByRole('button', { name: 'Apply', exact: true }).click();
	await expect(dialog).toBeHidden();
	const save = page.getByRole('button', { name: 'Save', exact: true });
	await save.click();
	await expect(save).toBeDisabled();
	await expect
		.poll(async () => (await savedDocument(page, server.baseURL, workflow.id)).settings)
		.toMatchObject({ errorWorkflow: handler.id, timezone: 'UTC', saveDataErrorExecution: 'none', saveManualExecutions: true });

	// Opening the dialog again shows what the draft holds.
	await page.getByTestId('workflow-settings-toolbar').click();
	await expect(dialog).toBeVisible();
	await expectSelectValue(errorWorkflow, handler.id);
	await expect(errorWorkflow).toHaveText('E2E Error Handler');
	await expectSelectValue(failed, 'none');
	await expectSelectValue(manual, 'true');
	await expectSelectValue(timezone, 'UTC');
});

test('the embedded run list\'s filters are styled selects inside the frame', async ({ page, server, stub }) => {
	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Embed Filter Selects'));
	const executionId = await runWorkflow(server.baseURL, workflow.id);
	expect((await waitForExecution(server.baseURL, executionId)).status).toBe('succeeded');
	const session = await createEmbedSession(server.baseURL, { workflowId: workflow.id, origin: stub.origin });

	const query = new URLSearchParams({ server: server.baseURL, workflow: workflow.id, token: session.token, scopes: session.scopes.join(','), surface: 'executions' });
	await page.goto(`${stub.url('/host')}?${query.toString()}`);
	const frame = page.frameLocator('#e2e-frame');
	const runs = frame.getByTestId('embed-executions');
	await expect(runs.getByRole('heading', { name: 'Runs' })).toBeVisible({ timeout: 30_000 });
	await expect(runs.locator('select')).toHaveCount(0);
	const row = runs.locator(`[data-testid="embed-execution-row"][data-execution-id="${executionId}"]`);
	await expect(row).toBeVisible();

	const status = runs.getByRole('combobox', { name: 'Status', exact: true });
	const trigger = runs.getByRole('combobox', { name: 'Trigger', exact: true });
	await expectSelectValue(status, '');
	await expect(status).toHaveText('All statuses');
	await expectSelectValue(trigger, '');

	// Keyboard: the list opens inside the frame.
	await status.focus();
	await pickWithKeyboard(page, selectList(frame), status, 'Failed');
	await expectSelectValue(status, 'failed');
	await expect(row).toHaveCount(0);
	await pickWithKeyboard(page, selectList(frame), status, 'All statuses');
	await expect(row).toBeVisible();

	// Pointer.
	await pickWithPointer(selectList(frame), trigger, 'Manual');
	await expectSelectValue(trigger, 'manual');
	await expect(row).toBeVisible();
	await pickWithPointer(selectList(frame), trigger, 'Webhook');
	await expect(row).toHaveCount(0);
	await runs.getByRole('button', { name: 'Clear filters' }).first().click();
	await expectSelectValue(trigger, '');
	await expect(trigger).toHaveText('All triggers');
	await expect(row).toBeVisible();
});
