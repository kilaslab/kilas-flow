<<<<<<< HEAD
import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { addColumn, apiJson, createDatastore, insertRow } from '../fixtures/datastore';
import { installAxe, scan, scanHosted, type Violation } from '../helpers/axe';
import { echoChatDocument, publishChat } from '../helpers/chat';
import { createCredential, createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';

// The accessibility gate: axe-core's WCAG 2.2 A and AA rules over the main
// surfaces in both themes, and the ways through the editor that a rule cannot
// check, walked with the keyboard. It fails on what axe calls serious or
// critical. What it does not see is listed in docs: guides/accessibility.

/**
 * What may wait, and why. Keep it short: an entry names one rule on one
 * element, and goes when the reason does.
 */
const ALLOWED: { rule: string; selector: RegExp; why: string }[] = [];

const node = (id: string, name: string, type: string, x: number, parameters: Record<string, unknown> = {}) => ({ id, name, type, typeVersion: 1, position: { x, y: 0 }, parameters });
const wire = (id: string, from: string, to: string) => ({ id, kind: 'main', source: { nodeId: from, port: 'main' }, target: { nodeId: to, port: 'main' } });

// Fails in its last step, so one run shows a success, a failure and an error text.
const ORDERS = {
	schemaVersion: 1,
	name: 'Nightly order sync',
	nodes: [
		node('start', 'Manual Trigger', 'kilasflow.manual', 0),
		node('shape', 'Shape order', 'kilasflow.set', 280, { assignments: { total: { mode: 'expression', value: '{{ 18 + 1 }}' } } }),
		node('push', 'Push to ledger', 'kilasflow.stopAndError', 560, { errorMessage: 'The ledger is closed' })
	],
	connections: [wire('a', 'start', 'shape'), wire('b', 'shape', 'push')],
	settings: {}
};
const FORM = {
	schemaVersion: 1,
	name: 'Order form',
	nodes: [
		node('form', 'Form', 'kilasflow.formTrigger', 0, {
			path: 'order',
			formTitle: 'Order',
			formFields: {
				values: [
					{ fieldLabel: 'Name', fieldType: 'text' },
					{ fieldLabel: 'Email', fieldType: 'email' },
					{ fieldLabel: 'City', fieldType: 'dropdown', fieldOptions: { values: [{ option: 'Jakarta' }, { option: 'Bandung' }] } },
					{ fieldLabel: 'Days', fieldType: 'checkbox', requiredField: true, fieldOptions: { values: [{ option: 'Monday' }, { option: 'Friday' }] } }
				]
			}
		})
	],
	connections: [],
	settings: {}
};
const APPROVAL = {
	schemaVersion: 1,
	name: 'Leave request',
	nodes: [node('start', 'Manual Trigger', 'kilasflow.manual', 0), node('ask', 'Manager approves', 'kilasflow.wait', 280, { resume: 'form' })],
	connections: [wire('a', 'start', 'ask')],
	settings: {}
};

const blocking = (found: Violation[]) =>
	found
		.filter((violation) => violation.impact === 'serious' || violation.impact === 'critical')
		.map((violation) => ({ ...violation, nodes: violation.nodes.filter((where) => !ALLOWED.some((entry) => entry.rule === violation.rule && entry.selector.test(where))) }))
		.filter((violation) => violation.nodes.length > 0);

const tile = (page: Page, id: string) => page.locator(`[data-testid="workflow-canvas"] .svelte-flow__node[data-id="${id}"]`);

for (const theme of ['dark', 'light'] as const) {
	test(`the main surfaces have no serious accessibility problem that axe can see (${theme})`, async ({ page, server }) => {
		const base = server.baseURL;
		await installAxe(page);
		await page.emulateMedia({ colorScheme: theme, reducedMotion: 'reduce' });
		await page.addInitScript((value) => localStorage.setItem('kilasflow.theme', value), theme);

		const problems: string[] = [];
		const check = async (surface: string, look: typeof scan | typeof scanHosted = scan) => {
			for (const violation of blocking(await look(page))) problems.push(`${surface}: ${violation.rule} (${violation.help})\n    ${violation.nodes.slice(0, 5).join('\n    ')}`);
		};

		// Seeded through the API, so the pages below have something to show.
		const orders = await createWorkflow(base, ORDERS);
		const failed = await runWorkflow(base, orders.id);
		await waitForExecution(base, failed);
		await createCredential(base, { name: 'CRM token', type: 'httpBearerAuth', fields: { token: 'demo' } });
		await apiJson(base, 'POST', '/schedules', { workflowId: orders.id, cron: '0 9 * * 1-5', active: true }, 201);
		await apiJson(base, 'POST', '/variables', { key: 'REGION', value: 'jakarta' }, 201);
		const table = await createDatastore(base, 'Leads');
		await addColumn(base, table.id, 'company', 'string');
		await insertRow(base, table.id, { company: 'Warung Sari' });

		for (const [path, ready] of [
			['/overview', 'main h1'],
			['/app/workflows', 'main ul li a'],
			['/executions', 'main tbody tr'],
			[`/executions/${failed}`, '[data-testid="execution-canvas"] .svelte-flow__node'],
			[`/app/workflows/${orders.id}/executions`, '[data-testid="workflow-run"]'],
			['/schedules', 'main ul li'],
			['/credentials', 'main ul li'],
			['/datastores', 'main ul li a'],
			[`/datastores/${table.id}`, 'main td'],
			['/apis', 'main h1'],
			['/settings', 'main h1'],
			['/no-such-page', 'h1']
		] as const) {
			await page.goto(base + path);
			await page.locator(ready).first().waitFor();
			await check(path.replace(orders.id, ':id').replace(failed, ':id').replace(table.id, ':id'));
		}

		// A dialog with a form in it, and one with a mistake said beside its field.
		await page.goto(`${base}/credentials`);
		await page.getByRole('button', { name: 'New credential' }).first().click();
		await expect(page.getByRole('dialog')).toBeVisible();
		await check('new credential dialog');
		await page.goto(`${base}/app/workflows`);
		await page.getByRole('button', { name: /^Actions for/ }).first().click();
		await expect(page.getByRole('menu')).toBeVisible();
		await check('workflow menu');

		// The editor: canvas, picker, panel, node view, a run on the canvas, history.
		await page.goto(`${base}/app/workflows/${orders.id}`);
		await tile(page, 'shape').waitFor();
		await check('editor');
		await page.keyboard.press('n');
		await expect(page.getByTestId('node-picker')).toBeVisible();
		await check('node picker');
		await page.keyboard.press('Escape');
		await page.getByTestId('canvas-execute').click();
		await expect(page.getByTestId('canvas-notes').getByRole('alert')).toContainText('The ledger is closed');
		await check('editor after a failed run');
		await tile(page, 'shape').click();
		await expect(page.getByRole('region', { name: 'Shape order properties' })).toBeVisible();
		await check('node panel');
		await tile(page, 'shape').dblclick();
		await expect(page.getByRole('dialog')).toBeVisible();
		await check('node view');
		await page.keyboard.press('Escape');

		// What people outside the dashboard see.
		const form = await createWorkflow(base, FORM);
		const [hook] = await apiJson(base, 'GET', `/workflows/${form.id}/webhooks`);
		await apiJson(base, 'POST', `/workflows/${form.id}/activate`, {});
		await page.goto(base + hook.url);
		await check('hosted form', scanHosted);
		await page.getByRole('button', { name: 'Submit' }).click();
		await expect(page.getByRole('alert')).toContainText('Days');
		// The page that comes back opens on the field to look at.
		await expect(page.getByRole('checkbox', { name: 'Monday' })).toBeFocused();
		await check('hosted form with a mistake', scanHosted);
		const asked = await createWorkflow(base, APPROVAL);
		const waiting = await runWorkflow(base, asked.id);
		await expect.poll(async () => (await apiJson(base, 'GET', `/executions/${waiting}`)).status).toBe('waiting');
		await page.goto(base + (await apiJson(base, 'GET', `/executions/${waiting}`)).approvalUrl);
		await page.getByRole('button').first().waitFor();
		await check('approval page');
		const chat = await publishChat(base, echoChatDocument('Help', { initialMessages: 'Hello!', options: { title: 'Warung Sari' } }));
		await page.goto(chat.url);
		await page.locator('textarea').fill('Are you open?');
		await page.keyboard.press('Enter');
		await expect(page.getByRole('log')).toContainText('Are you open?');
		await check('hosted chat');

		expect(problems, problems.join('\n')).toEqual([]);

		if (theme === 'light') return;
		// The gate has to be able to fail: the same scan, on a real page with a
		// name and a colour taken away.
		await page.goto(`${base}/app/workflows`);
		await page.locator('main ul li a').first().waitFor();
		await page.evaluate(() => {
			const button = document.querySelector('main button[aria-label^="Actions for"]')!;
			button.removeAttribute('aria-label');
			button.removeAttribute('title');
			button.querySelectorAll('.sr-only').forEach((text) => text.remove());
			document.querySelector<HTMLElement>('main h1')!.style.color = '#444';
		});
		expect(blocking(await scan(page)).map((violation) => violation.rule).sort()).toEqual(['button-name', 'color-contrast']);
	});
}

test('a workflow is read, connected and left with the keyboard alone', async ({ page, server }) => {
	const document = { ...ORDERS, name: 'Two loose steps', connections: [wire('a', 'start', 'shape')] };
	const workflow = await createWorkflow(server.baseURL, document);

	// Past the menu to the page, with the first stop.
	await page.goto(`${server.baseURL}/app/workflows`);
	await page.getByText('Two loose steps').first().waitFor();
	await page.keyboard.press('Tab');
	await expect(page.getByRole('button', { name: 'Skip to content' })).toBeFocused();
	await page.keyboard.press('Enter');
	await expect(page.locator('#dashboard-content')).toBeFocused();

	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const shape = tile(page, 'shape');
	await shape.waitFor();
	// A page that was just opened gives Tab to the page, not to the node picker.
	await page.keyboard.press('Tab');
	await expect(page.getByTestId('node-picker')).toHaveCount(0);

	// What a node is, and which keys work on it, reach a screen reader.
	await expect(shape).toHaveAccessibleName('Shape order');
	await expect(shape).toHaveAccessibleDescription(/^Set\. .*Shift\+F10/);

	// A node that only has focus lets Tab go on; a selected one adds a step.
	await tile(page, 'start').focus();
	await page.keyboard.press('Tab');
	await expect(page.getByTestId('node-picker')).toHaveCount(0);
	await expect(tile(page, 'start')).not.toBeFocused();
	await shape.focus();
	await page.keyboard.press('Enter');
	await expect(shape).toHaveClass(/selected/);
	await page.keyboard.press('Tab');
	await expect(page.getByTestId('node-picker')).toBeVisible();
	await page.keyboard.press('Escape');
	await shape.focus();
	// Escape lets go of the node and stays on it.
	await page.keyboard.press('Escape');
	await expect(shape).not.toHaveClass(/selected/);
	await expect(shape).toBeFocused();

	// A wire without a drag.
	await page.keyboard.press('Shift+F10');
	await page.getByRole('menuitem', { name: 'Connect to…' }).press('Enter');
	const targets = page.getByRole('menu', { name: 'Connect to…' });
	await expect(targets.getByRole('menuitem')).toHaveText(['Push to ledger']);
	await expect(targets.getByRole('menuitem').first()).toBeFocused();
	await page.keyboard.press('Enter');
	await expect(page.locator('.svelte-flow__edge[aria-label="Shape order main to Push to ledger main"]')).toHaveCount(1);
	await expect(page.getByRole('status')).toHaveText(/Connected Shape order to Push to ledger\./);
	await expect(shape).toBeFocused();

	// The run says how it ended, and each node says what it did.
	await page.keyboard.press('Control+Enter');
	await expect(page.getByTestId('canvas-notes').getByRole('alert')).toContainText('The ledger is closed');
	await expect(shape).toHaveAccessibleDescription(/^Set, Succeeded, 1 item/);
	await expect(tile(page, 'push')).toHaveAccessibleDescription(/, Failed/);
});
||||||| b575cc111
=======
import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { addColumn, apiJson, createDatastore, insertRow } from '../fixtures/datastore';
import { installAxe, scan, scanHosted, type Violation } from '../helpers/axe';
import { echoChatDocument, publishChat } from '../helpers/chat';
import { createCredential, createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';

// The accessibility gate: axe-core's WCAG 2.2 A and AA rules over the main
// surfaces in both themes, and the ways through the editor that a rule cannot
// check, walked with the keyboard. It fails on what axe calls serious or
// critical. What it does not see is listed in docs: guides/accessibility.

/**
 * What may wait, and why. Keep it short: an entry names one rule on one
 * element, and goes when the reason does.
 */
const ALLOWED: { rule: string; selector: RegExp; why: string }[] = [];

const node = (id: string, name: string, type: string, x: number, parameters: Record<string, unknown> = {}) => ({ id, name, type, typeVersion: 1, position: { x, y: 0 }, parameters });
const wire = (id: string, from: string, to: string) => ({ id, kind: 'main', source: { nodeId: from, port: 'main' }, target: { nodeId: to, port: 'main' } });

// Fails in its last step, so one run shows a success, a failure and an error text.
const ORDERS = {
	schemaVersion: 1,
	name: 'Nightly order sync',
	nodes: [
		node('start', 'Manual Trigger', 'kilasflow.manual', 0),
		node('shape', 'Shape order', 'kilasflow.set', 280, { assignments: { total: { mode: 'expression', value: '{{ 18 + 1 }}' } } }),
		node('push', 'Push to ledger', 'kilasflow.stopAndError', 560, { errorMessage: 'The ledger is closed' })
	],
	connections: [wire('a', 'start', 'shape'), wire('b', 'shape', 'push')],
	settings: {}
};
const FORM = {
	schemaVersion: 1,
	name: 'Order form',
	nodes: [
		node('form', 'Form', 'kilasflow.formTrigger', 0, {
			path: 'order',
			formTitle: 'Order',
			formFields: {
				values: [
					{ fieldLabel: 'Name', fieldType: 'text' },
					{ fieldLabel: 'Email', fieldType: 'email' },
					{ fieldLabel: 'City', fieldType: 'dropdown', fieldOptions: { values: [{ option: 'Jakarta' }, { option: 'Bandung' }] } },
					{ fieldLabel: 'Days', fieldType: 'checkbox', requiredField: true, fieldOptions: { values: [{ option: 'Monday' }, { option: 'Friday' }] } }
				]
			}
		})
	],
	connections: [],
	settings: {}
};
const APPROVAL = {
	schemaVersion: 1,
	name: 'Leave request',
	nodes: [node('start', 'Manual Trigger', 'kilasflow.manual', 0), node('ask', 'Manager approves', 'kilasflow.wait', 280, { resume: 'form' })],
	connections: [wire('a', 'start', 'ask')],
	settings: {}
};

const blocking = (found: Violation[]) =>
	found
		.filter((violation) => violation.impact === 'serious' || violation.impact === 'critical')
		.map((violation) => ({ ...violation, nodes: violation.nodes.filter((where) => !ALLOWED.some((entry) => entry.rule === violation.rule && entry.selector.test(where))) }))
		.filter((violation) => violation.nodes.length > 0);

const tile = (page: Page, id: string) => page.locator(`[data-testid="workflow-canvas"] .svelte-flow__node[data-id="${id}"]`);

for (const theme of ['dark', 'light'] as const) {
	test(`the main surfaces have no serious accessibility problem that axe can see (${theme})`, async ({ page, server }) => {
		const base = server.baseURL;
		await installAxe(page);
		await page.emulateMedia({ colorScheme: theme, reducedMotion: 'reduce' });
		await page.addInitScript((value) => localStorage.setItem('kilasflow.theme', value), theme);

		const problems: string[] = [];
		const check = async (surface: string, look: typeof scan | typeof scanHosted = scan) => {
			for (const violation of blocking(await look(page))) problems.push(`${surface}: ${violation.rule} (${violation.help})\n    ${violation.nodes.slice(0, 5).join('\n    ')}`);
		};

		// Seeded through the API, so the pages below have something to show.
		const orders = await createWorkflow(base, ORDERS);
		const failed = await runWorkflow(base, orders.id);
		await waitForExecution(base, failed);
		await createCredential(base, { name: 'CRM token', type: 'httpBearerAuth', fields: { token: 'demo' } });
		await apiJson(base, 'POST', '/schedules', { workflowId: orders.id, cron: '0 9 * * 1-5', active: true }, 201);
		await apiJson(base, 'POST', '/variables', { key: 'REGION', value: 'jakarta' }, 201);
		const table = await createDatastore(base, 'Leads');
		await addColumn(base, table.id, 'company', 'string');
		await insertRow(base, table.id, { company: 'Warung Sari' });

		for (const [path, ready] of [
			['/overview', 'main h1'],
			['/app/workflows', 'main ul li a'],
			['/executions', 'main tbody tr'],
			[`/executions/${failed}`, '[data-testid="execution-canvas"] .svelte-flow__node'],
			[`/app/workflows/${orders.id}/executions`, '[data-testid="workflow-run"]'],
			['/schedules', 'main ul li'],
			['/credentials', 'main ul li'],
			['/datastores', 'main ul li a'],
			[`/datastores/${table.id}`, 'main td'],
			['/apis', 'main h1'],
			['/settings', 'main h1'],
			['/no-such-page', 'h1']
		] as const) {
			await page.goto(base + path);
			await page.locator(ready).first().waitFor();
			await check(path.replace(orders.id, ':id').replace(failed, ':id').replace(table.id, ':id'));
		}

		// A dialog with a form in it, and one with a mistake said beside its field.
		await page.goto(`${base}/credentials`);
		await page.getByRole('button', { name: 'New credential' }).first().click();
		await expect(page.getByRole('dialog')).toBeVisible();
		await check('new credential dialog');
		await page.goto(`${base}/app/workflows`);
		await page.getByRole('button', { name: /^Actions for/ }).first().click();
		await expect(page.getByRole('menu')).toBeVisible();
		await check('workflow menu');

		// The editor: canvas, picker, panel, node view, a run on the canvas, history.
		await page.goto(`${base}/app/workflows/${orders.id}`);
		await tile(page, 'shape').waitFor();
		await check('editor');
		await page.keyboard.press('n');
		await expect(page.getByTestId('node-picker')).toBeVisible();
		await check('node picker');
		await page.keyboard.press('Escape');
		await page.getByTestId('canvas-execute').click();
		await expect(page.getByTestId('canvas-notes').getByRole('alert')).toContainText('The ledger is closed');
		await check('editor after a failed run');
		await tile(page, 'shape').click();
		await expect(page.getByRole('region', { name: 'Shape order properties' })).toBeVisible();
		await check('node panel');
		await tile(page, 'shape').dblclick();
		await expect(page.getByRole('dialog')).toBeVisible();
		await check('node view');
		await page.keyboard.press('Escape');

		// What people outside the dashboard see.
		const form = await createWorkflow(base, FORM);
		const [hook] = await apiJson(base, 'GET', `/workflows/${form.id}/webhooks`);
		await apiJson(base, 'POST', `/workflows/${form.id}/activate`, {});
		await page.goto(base + hook.url);
		await check('hosted form', scanHosted);
		await page.getByRole('button', { name: 'Submit' }).click();
		await expect(page.getByRole('alert')).toContainText('Days');
		await expect(page).toHaveTitle('Please check: Order');
		await check('hosted form with a mistake', scanHosted);
		const asked = await createWorkflow(base, APPROVAL);
		const waiting = await runWorkflow(base, asked.id);
		await expect.poll(async () => (await apiJson(base, 'GET', `/executions/${waiting}`)).status).toBe('waiting');
		await page.goto(base + (await apiJson(base, 'GET', `/executions/${waiting}`)).approvalUrl);
		await page.getByRole('button').first().waitFor();
		await check('approval page');
		const chat = await publishChat(base, echoChatDocument('Help', { initialMessages: 'Hello!', options: { title: 'Warung Sari' } }));
		await page.goto(chat.url);
		await page.locator('textarea').fill('Are you open?');
		await page.keyboard.press('Enter');
		await expect(page.getByRole('log')).toContainText('Are you open?');
		await check('hosted chat');

		expect(problems, problems.join('\n')).toEqual([]);

		if (theme === 'light') return;
		// The gate has to be able to fail: the same scan, on a real page with a
		// name and a colour taken away.
		await page.goto(`${base}/app/workflows`);
		await page.locator('main ul li a').first().waitFor();
		await page.evaluate(() => {
			const button = document.querySelector('main button[aria-label^="Actions for"]')!;
			button.removeAttribute('aria-label');
			button.removeAttribute('title');
			button.querySelectorAll('.sr-only').forEach((text) => text.remove());
			document.querySelector<HTMLElement>('main h1')!.style.color = '#444';
		});
		expect(blocking(await scan(page)).map((violation) => violation.rule).sort()).toEqual(['button-name', 'color-contrast']);
	});
}

test('a workflow is read, connected and left with the keyboard alone', async ({ page, server }) => {
	const document = { ...ORDERS, name: 'Two loose steps', connections: [wire('a', 'start', 'shape')] };
	const workflow = await createWorkflow(server.baseURL, document);

	// Past the menu to the page, with the first stop.
	await page.goto(`${server.baseURL}/app/workflows`);
	await page.getByText('Two loose steps').first().waitFor();
	await page.keyboard.press('Tab');
	await expect(page.getByRole('button', { name: 'Skip to content' })).toBeFocused();
	await page.keyboard.press('Enter');
	await expect(page.locator('#dashboard-content')).toBeFocused();

	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const shape = tile(page, 'shape');
	await shape.waitFor();
	// A page that was just opened gives Tab to the page, not to the node picker.
	await page.keyboard.press('Tab');
	await expect(page.getByTestId('node-picker')).toHaveCount(0);

	// What a node is, and which keys work on it, reach a screen reader.
	await expect(shape).toHaveAccessibleName('Shape order');
	await expect(shape).toHaveAccessibleDescription(/^Set\. .*Shift\+F10/);

	// A node that only has focus lets Tab go on; a selected one adds a step.
	await tile(page, 'start').focus();
	await page.keyboard.press('Tab');
	await expect(page.getByTestId('node-picker')).toHaveCount(0);
	await expect(tile(page, 'start')).not.toBeFocused();
	await shape.focus();
	await page.keyboard.press('Space');
	await expect(shape).toHaveClass(/selected/);
	await page.keyboard.press('Tab');
	await expect(page.getByTestId('node-picker')).toBeVisible();
	await page.keyboard.press('Escape');
	await shape.focus();
	// Escape lets go of the node and stays on it.
	await page.keyboard.press('Escape');
	await expect(shape).not.toHaveClass(/selected/);
	await expect(shape).toBeFocused();

	// A wire without a drag.
	await page.keyboard.press('Shift+F10');
	await page.getByRole('menuitem', { name: 'Connect to…' }).press('Enter');
	const targets = page.getByRole('menu', { name: 'Connect to…' });
	await expect(targets.getByRole('menuitem')).toHaveText(['Push to ledger']);
	await expect(targets.getByRole('menuitem').first()).toBeFocused();
	await page.keyboard.press('Enter');
	await expect(page.locator('.svelte-flow__edge[aria-label="Shape order main to Push to ledger main"]')).toHaveCount(1);
	await expect(page.getByRole('status')).toHaveText(/Connected Shape order to Push to ledger\./);
	await expect(shape).toBeFocused();

	// The run says how it ended, and each node says what it did.
	await page.keyboard.press('Control+Enter');
	await expect(page.getByTestId('canvas-notes').getByRole('alert')).toContainText('The ledger is closed');
	await expect(shape).toHaveAccessibleDescription(/^Set, Succeeded, 1 item/);
	await expect(tile(page, 'push')).toHaveAccessibleDescription(/, Failed/);
});
>>>>>>> fix/accessibility
