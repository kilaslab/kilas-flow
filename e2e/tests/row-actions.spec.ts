import type { Locator, Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { addColumn, apiJson, createDatastore, uniqueName } from '../fixtures/datastore';
import { createCredential, createSchedule, createWorkflow, manualWorkflowDocument, runWorkflow, waitForExecution } from '../helpers/seed';

// FEAT-f3hx3a AC1, AC3 and AC5: the dashboard lists offer what can be
// done with a row the same way: at most one inline icon button, then a "⋯"
// menu. Nothing in a row is red until the user reaches for it, a row draws at
// most one filled or outlined button, and numbers line up on the right.

const actions = (page: Page, name: string) => page.getByRole('button', { name: `Actions for ${name}`, exact: true });

/** Opens a row's menu from the keyboard; its first item takes focus. */
async function openMenu(page: Page, name: string): Promise<Locator> {
	await actions(page, name).focus();
	await page.keyboard.press('Enter');
	const menu = page.getByRole('menu', { name: `Actions for ${name}`, exact: true });
	await expect(menu).toBeVisible();
	await expect(menu.getByRole('menuitem').first()).toBeFocused();
	return menu;
}

/**
 * The destructive action of a row whose menu holds only that, from the
 * keyboard alone: closing the menu and cancelling the confirm both give focus
 * back to the row's menu button, and confirming does it. The row's button is
 * gone after that, so focus goes to `next`, not to the top of the page.
 */
async function destroyWithKeyboard(page: Page, name: string, item: string, heading: string, confirm: string, next: Locator): Promise<void> {
	const menu = await openMenu(page, name);
	await expect(menu.getByRole('menuitem')).toHaveText([item]);
	await page.keyboard.press('Escape');
	await expect(menu).toBeHidden();
	await expect(actions(page, name)).toBeFocused();

	const dialog = page.getByRole('dialog');
	await openMenu(page, name);
	await page.keyboard.press('Enter');
	await expect(dialog.getByRole('heading', { name: heading })).toBeVisible();
	await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused();
	await page.keyboard.press('Enter');
	await expect(dialog).toBeHidden();
	await expect(actions(page, name)).toBeFocused();

	await openMenu(page, name);
	await page.keyboard.press('Enter');
	await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused();
	const submit = dialog.getByRole('button', { name: confirm, exact: true });
	await expect(submit).toBeEnabled();
	await page.keyboard.press('Tab');
	await expect(submit).toBeFocused();
	await page.keyboard.press('Enter');
	await expect(dialog).toBeHidden();
	await expect(next).toBeFocused();
}

test('a credential is deleted through its row menu with the keyboard', async ({ page, server }) => {
	const name = uniqueName('E2E Row Credential');
	const other = uniqueName('E2E Kept Credential');
	for (const each of [name, other]) await createCredential(server.baseURL, { name: each, type: 'httpBearerAuth', fields: { token: 'e2e' } });
	await page.goto(`${server.baseURL}/credentials`);
	await destroyWithKeyboard(page, name, 'Delete', `Delete ${name}?`, 'Delete', actions(page, other));
	await expect(page.getByRole('main').getByRole('listitem').filter({ hasText: name })).toHaveCount(0);
	const left = await apiJson(server.baseURL, 'GET', '/credentials');
	expect(left.map((credential: { name: string }) => credential.name)).not.toContain(name);
});

test('a data table is deleted through its row menu with the keyboard', async ({ page, server }) => {
	const store = await createDatastore(server.baseURL, uniqueName('E2E Row Table'));
	await page.goto(`${server.baseURL}/datastores`);
	await destroyWithKeyboard(page, store.name, 'Delete data table', `Delete ${store.name}?`, 'Delete data table', page.getByRole('heading', { name: 'Data tables', level: 1 }));
	await expect(page.getByRole('link', { name: store.name })).toHaveCount(0);
	expect((await fetch(`${server.baseURL}/api/v1/datastores/${store.id}`)).status).toBe(404);
});

test('an API key is revoked through its row menu with the keyboard, and its row then has no menu', async ({ page, server }) => {
	const key = await apiJson(server.baseURL, 'POST', '/api-keys', { label: 'E2E Row Key' }, 201);
	await apiJson(server.baseURL, 'POST', '/api-keys', { label: 'E2E Kept Key' }, 201);
	await page.goto(`${server.baseURL}/settings`);
	await destroyWithKeyboard(page, 'E2E Row Key', 'Revoke', 'Revoke E2E Row Key?', 'Revoke', actions(page, 'E2E Kept Key'));
	const row = page.getByRole('list', { name: 'API keys' }).getByRole('listitem').filter({ hasText: 'E2E Row Key' });
	await expect(row.getByText('revoked', { exact: true })).toBeVisible();
	await expect(row.getByRole('button')).toHaveCount(0);
	const { items } = await apiJson(server.baseURL, 'GET', '/api-keys');
	expect(items.find((item: { id: string }) => item.id === key.id).revokedAt).toBeTruthy();
});

test('a variable is edited inline and deleted through its row menu with the keyboard', async ({ page, server }) => {
	for (const key of ['E2E_KEPT', 'E2E_ROW']) await apiJson(server.baseURL, 'POST', '/variables', { key, value: 'x' }, 201);
	await page.goto(`${server.baseURL}/settings`);
	await page.getByRole('button', { name: 'Edit E2E_ROW', exact: true }).click();
	await expect(page.getByRole('dialog').getByLabel('Key')).toHaveValue('E2E_ROW');
	await page.keyboard.press('Escape');
	await expect(page.getByRole('dialog')).toBeHidden();
	await destroyWithKeyboard(page, 'E2E_ROW', 'Delete', 'Delete E2E_ROW?', 'Delete', actions(page, 'E2E_KEPT'));
	const left = await apiJson(server.baseURL, 'GET', '/variables');
	expect(left.map((variable: { key: string }) => variable.key)).toEqual(['E2E_KEPT']);
});

test('a schedule is deleted through its row menu, and focus moves to the next one', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Row Schedule'));
	await apiJson(server.baseURL, 'POST', `/workflows/${workflow.id}/activate`);
	for (const cron of ['0 1 * * *', '0 2 * * *']) await createSchedule(server.baseURL, { workflowId: workflow.id, cron, active: true });
	await page.goto(`${server.baseURL}/schedules`);
	const name = 'E2E Row Schedule (At 01:00, every day, UTC)';
	await expect(page.getByRole('button', { name: `Edit ${name}`, exact: true })).toBeVisible();
	await destroyWithKeyboard(page, name, 'Delete', `Delete ${name}?`, 'Delete', actions(page, 'E2E Row Schedule (At 02:00, every day, UTC)'));
	await expect(actions(page, name)).toHaveCount(0);
	const left = await apiJson(server.baseURL, 'GET', '/schedules');
	expect(left.map((schedule: { cron: string }) => schedule.cron)).toEqual(['0 2 * * *']);
});

test('a schedule that cannot be deleted keeps its row and says why in the dialog', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Kept Schedule'));
	await apiJson(server.baseURL, 'POST', `/workflows/${workflow.id}/activate`);
	await createSchedule(server.baseURL, { workflowId: workflow.id, cron: '0 3 * * *', active: true });
	await page.route('**/api/v1/schedules/*', (route) =>
		route.request().method() === 'DELETE'
			? route.fulfill({ status: 409, contentType: 'application/problem+json', body: JSON.stringify({ title: 'Conflict', status: 409, detail: 'the schedule is busy' }) })
			: route.fallback()
	);
	await page.goto(`${server.baseURL}/schedules`);
	const name = 'E2E Kept Schedule (At 03:00, every day, UTC)';
	await openMenu(page, name);
	await page.keyboard.press('Enter');
	const dialog = page.getByRole('dialog');
	await dialog.getByRole('button', { name: 'Delete', exact: true }).click();
	await expect(dialog.getByRole('alert')).toHaveText('the schedule is busy');
	await dialog.getByRole('button', { name: 'Cancel' }).click();
	await expect(actions(page, name)).toBeFocused();
	// The dialog, which says it too, stays in the page until its exit has played.
	await expect(dialog).toBeHidden();
	await expect(page.getByRole('alert').filter({ hasText: 'the schedule is busy' })).toBeVisible();
});

test('ticked workflows are deleted together after the app’s own dialog, and focus moves to the next row', async ({ page, server }) => {
	const names = ['E2E Bulk A', 'E2E Bulk B', 'E2E Bulk C', 'E2E Bulk D'];
	const ids: string[] = [];
	for (const name of names) ids.push((await createWorkflow(server.baseURL, manualWorkflowDocument(name))).id);
	await apiJson(server.baseURL, 'POST', `/workflows/${ids[1]}/activate`);
	await page.goto(`${server.baseURL}/app/workflows?q=E2E+Bulk&sort=name`);
	for (const name of names.slice(0, 3)) await page.getByRole('checkbox', { name: `Select ${name}`, exact: true }).check();
	const remove = page.getByRole('main').getByRole('button', { name: 'Delete', exact: true });
	const dialog = page.getByRole('dialog');

	// Cancelling deletes nothing and gives focus back.
	await remove.focus();
	await page.keyboard.press('Enter');
	await expect(dialog.getByRole('heading', { name: 'Delete 3 workflows?' })).toBeVisible();
	await expect(dialog).toContainText('E2E Bulk A, E2E Bulk B, E2E Bulk C. Executions stay in history. This cannot be undone.');
	await expect(dialog).toContainText('1 of them is active');
	await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused();
	await page.keyboard.press('Enter');
	await expect(dialog).toBeHidden();
	await expect(remove).toBeFocused();

	// One of the three is refused: the others go, and it stays ticked with the reason.
	let refuse = true;
	await page.route(`**/api/v1/workflows/${ids[2]}`, (route) =>
		refuse && route.request().method() === 'DELETE'
			? route.fulfill({ status: 409, contentType: 'application/problem+json', body: JSON.stringify({ title: 'Conflict', status: 409, detail: 'the workflow is busy' }) })
			: route.fallback()
	);
	await page.keyboard.press('Enter');
	await dialog.getByRole('button', { name: 'Delete', exact: true }).click();
	await expect(dialog).toBeHidden();
	await expect(page.getByRole('alert').filter({ hasText: '2 deleted. 1 could not be deleted: the workflow is busy' })).toBeVisible();
	await expect(page.getByRole('checkbox', { name: 'Select E2E Bulk C', exact: true })).toBeChecked();
	await expect(remove).toBeFocused();

	refuse = false;
	await page.keyboard.press('Enter');
	await expect(dialog.getByRole('heading', { name: 'Delete 1 workflow?' })).toBeVisible();
	await dialog.getByRole('button', { name: 'Delete', exact: true }).click();
	await expect(dialog).toBeHidden();
	await expect(actions(page, 'E2E Bulk D')).toBeFocused();
	const left = await apiJson(server.baseURL, 'GET', '/workflows');
	expect(left.map((workflow: { id: string }) => workflow.id).filter((id: string) => ids.includes(id))).toEqual([ids[3]]);
});

test('a waiting run is stopped from its row, which then offers the menu of a finished one', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		...manualWorkflowDocument('E2E Row Stop'),
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'pause', name: 'Pause', type: 'kilasflow.wait', typeVersion: 1, position: { x: 240, y: 0 }, parameters: { resume: 'timeInterval', amount: 1, unit: 'hours' } }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'pause', port: 'main' } }]
	});
	const id = await runWorkflow(server.baseURL, workflow.id);
	await page.goto(`${server.baseURL}/executions?workflowId=${workflow.id}`);
	const stop = page.getByRole('button', { name: `Stop execution ${id}`, exact: true });
	await expect(stop).toBeVisible();
	await expect(stop).toHaveAttribute('title', `Stop execution ${id}`);
	await expect(page.getByTestId('execution-actions')).toHaveCount(0);
	await stop.click();
	await expect(actions(page, `execution ${id}`)).toBeVisible();
	await expect(stop).toHaveCount(0);
});

/** For each row, how many of its buttons are painted with a fill or an outline. */
function heavyButtons(rows: Locator): Promise<number[]> {
	return rows.evaluateAll((elements) => {
		const clear = (color: string) => color === 'transparent' || /^rgba\(.*, 0\)$/.test(color) || /\/ 0\)$/.test(color);
		return elements.map(
			(row) =>
				[...row.querySelectorAll('button, a[data-slot="button"]')].filter((button) => {
					// The switch is the row's state, not an action.
					if (button.getAttribute('role') === 'switch') return false;
					const style = getComputedStyle(button);
					return !clear(style.backgroundColor) || (parseFloat(style.borderTopWidth) > 0 && !clear(style.borderTopColor));
				}).length
		);
	});
}

test('every list draws its row actions as 24 px icon buttons with a tooltip, and at most one filled or outlined button a row', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Row Pattern'));
	await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, workflow.id));
	await createCredential(server.baseURL, { name: 'E2E Row Pattern', type: 'httpBearerAuth', fields: { token: 'e2e' } });
	const store = await createDatastore(server.baseURL, 'E2E Row Pattern');
	await addColumn(server.baseURL, store.id, 'email', 'string');
	await apiJson(server.baseURL, 'POST', '/api-keys', { label: 'E2E Row Pattern' }, 201);
	await apiJson(server.baseURL, 'POST', '/variables', { key: 'E2E_ROW_PATTERN', value: 'E2E Row Pattern' }, 201);
	await apiJson(server.baseURL, 'POST', '/endpoint-keys', { name: 'E2E Row Pattern' }, 201);
	await apiJson(server.baseURL, 'POST', `/workflows/${workflow.id}/activate`);
	await createSchedule(server.baseURL, { workflowId: workflow.id, cron: '0 1 * * *', active: true });

	const lists: { path: string; row: Locator; inline: string | null }[] = [
		{ path: '/app/workflows', row: page.getByRole('list', { name: 'Workflows' }).getByRole('listitem'), inline: null },
		{ path: '/executions', row: page.locator('tbody tr'), inline: null },
		{ path: '/credentials', row: page.getByRole('list', { name: 'Credentials' }).getByRole('listitem'), inline: 'Edit E2E Row Pattern' },
		{ path: '/datastores', row: page.getByRole('list', { name: 'Data tables' }).getByRole('listitem'), inline: 'Rename E2E Row Pattern' },
		{ path: '/settings', row: page.getByRole('list', { name: 'API keys' }).getByRole('listitem'), inline: null },
		{ path: '/settings', row: page.getByRole('list', { name: 'Variables' }).getByRole('listitem'), inline: 'Edit E2E_ROW_PATTERN' },
		{ path: '/schedules', row: page.getByRole('list', { name: 'Schedules' }).getByRole('listitem'), inline: 'Edit E2E Row Pattern (At 01:00, every day, UTC)' },
		{ path: '/apis', row: page.getByRole('list', { name: 'Endpoint keys' }).getByRole('listitem'), inline: null }
	];
	for (const { path, row: all, inline } of lists) {
		await page.goto(`${server.baseURL}${path}`);
		const row = all.filter({ hasText: 'E2E Row Pattern' });
		await expect(row, path).toHaveCount(1);
		await page.mouse.move(0, 0);
		expect(Math.max(...(await heavyButtons(row))), `${path}: filled or outlined buttons in a row`).toBeLessThanOrEqual(1);

		const buttons = row.locator('[data-slot="row-actions"] button');
		await expect(buttons, path).toHaveCount(inline ? 2 : 1);
		if (inline) await expect(buttons.first(), path).toHaveAccessibleName(inline);
		await expect(buttons.last(), path).toHaveAccessibleName(/^Actions for /);
		for (const button of await buttons.all()) {
			const box = (await button.boundingBox())!;
			expect([Math.round(box.width), Math.round(box.height)], `${path}: button size`).toEqual([24, 24]);
			expect(await button.getAttribute('title'), `${path}: tooltip`).toBe(await button.getAttribute('aria-label'));
		}
	}

	// The measure sees a filled button where there is one.
	await page.goto(`${server.baseURL}/datastores`);
	await expect(page.getByRole('button', { name: 'New data table' })).toBeVisible();
	expect(Math.max(...(await heavyButtons(page.getByRole('main'))))).toBeGreaterThanOrEqual(1);
});

test('a destructive item is neutral until it has focus, then takes the danger colour', async ({ page, server }) => {
	await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Row Danger'));
	await page.goto(`${server.baseURL}/app/workflows`);
	const menu = await openMenu(page, 'E2E Row Danger');
	const color = (item: string) => menu.getByRole('menuitem', { name: item, exact: true }).evaluate((element) => getComputedStyle(element).color);
	const danger = await menu.evaluate((element) => {
		const probe = element.appendChild(document.createElement('span'));
		probe.style.color = 'var(--kf-danger)';
		const value = getComputedStyle(probe).color;
		probe.remove();
		return value;
	});
	// Rename has the focus; Duplicate and Delete are both at rest.
	expect(await color('Delete')).toBe(await color('Duplicate'));
	expect(await color('Delete')).not.toBe(danger);
	await page.keyboard.press('End');
	await expect(menu.getByRole('menuitem', { name: 'Delete', exact: true })).toBeFocused();
	expect(await color('Delete')).toBe(danger);
});

test('the duration column is right-aligned under a right-aligned header', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Row Duration'));
	await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, workflow.id));
	await page.goto(`${server.baseURL}/executions`);
	const duration = page.getByTestId('execution-duration').first();
	await expect(duration).toHaveCSS('text-align', 'right');
	await expect(duration).toHaveCSS('font-variant-numeric', 'tabular-nums');
	await expect(page.getByRole('columnheader', { name: 'Duration', exact: true })).toHaveCSS('text-align', 'right');
});
