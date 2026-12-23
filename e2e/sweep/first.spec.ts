import { addColumn, createDatastore } from '../fixtures/datastore';
import { createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';
import { expect, prepare, shot, test } from './lib';

const at = (x: number) => ({ x, y: 0 });
const pane = (page: any) => page.getByRole('tabpanel').first().locator('xpath=ancestor::section[1]');

for (const locale of ['en', 'id'] as const) {
	for (const theme of ['dark', 'light'] as const) {
		if (locale === 'id' && theme === 'light') continue;
		test(`form and table ${locale} ${theme}`, async ({ page, server }) => {
			await prepare(page, { locale, theme, width: 1440, height: 900 });
			const empty = await createWorkflow(server.baseURL, { schemaVersion: 1, name: `New ${locale} ${theme}`, nodes: [], connections: [], settings: {} } as any);
			await page.goto(`${server.baseURL}/app/workflows/${empty.id}`);
			await page.getByRole('button', { name: /first workflow step|langkah .* pertama/ }).first().click();
			await page.locator('#node-picker-search').fill('form');
			await page.waitForTimeout(400);
			await page.keyboard.press('Enter');
			await page.waitForTimeout(900);
			await shot(page, `form-new-${locale}-${theme}`, { png: true });
			await page.getByRole('tabpanel').first().evaluate((el: Element) => (el.scrollTop = el.scrollHeight));
			await page.waitForTimeout(200);
			await shot(page, `form-new-bottom-${locale}-${theme}`);
		});
	}
}

test('table states', async ({ page, server }) => {
	await prepare(page, { width: 1440, height: 900 });
	const document = (name: string, table?: string) => ({
		schemaVersion: 1, name,
		nodes: [
			{ id: 'start', name: 'Start', type: 'kilasflow.manual', typeVersion: 1, position: at(0) },
			{ id: 'lead', name: 'Lead', type: 'kilasflow.set', typeVersion: 1, position: at(200), parameters: { assignments: { assignments: [{ id: 'a', name: 'Telephone', type: 'string', value: '0812' }] } } },
			{ id: 'save', name: 'Save lead', type: 'kilasflow.datastore', typeVersion: 1, position: at(400), parameters: { resource: 'row', operation: 'insert', ...(table ? { dataTableId: { __rl: true, mode: 'list', value: table } } : {}) } }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'start', port: 'main' }, target: { nodeId: 'lead', port: 'main' } }, { id: 'c2', kind: 'main', source: { nodeId: 'lead', port: 'main' }, target: { nodeId: 'save', port: 'main' } }],
		settings: {}
	}) as any;
	const none = await createWorkflow(server.baseURL, document('No table yet'));
	await page.goto(`${server.baseURL}/app/workflows/${none.id}`);
	await page.locator('.svelte-flow__node[data-id="save"]').click();
	await page.waitForTimeout(1200);
	await shot(page, 'table-none', { png: true });
	await page.getByRole('combobox', { name: 'Data table', exact: true }).click();
	await page.waitForTimeout(400);
	await shot(page, 'table-none-open', { png: true });
	await page.keyboard.press('Escape');
	const table = await createDatastore(server.baseURL, 'Leads');
	for (const column of ['full_name', 'email', 'phone']) await addColumn(server.baseURL, table.id, column, 'string');
	const flow = await createWorkflow(server.baseURL, document('Nothing matches', table.id));
	await page.goto(`${server.baseURL}/app/workflows/${flow.id}`);
	await page.locator('.svelte-flow__node[data-id="save"]').click();
	await page.waitForTimeout(1000);
	await page.getByRole('button', { name: /^Execute workflow/ }).last().click();
	await page.waitForTimeout(3000);
	await shot(page, 'table-nothing-matched', { png: true });
	await page.locator('.svelte-flow__node[data-id="save"]').dblclick();
	await page.waitForTimeout(900);
	await shot(page, 'table-nothing-matched-view', { png: true });
});

test('phone panel', async ({ page, server }) => {
	await prepare(page, { width: 390, height: 844 });
	const flow = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'Phone', nodes: [{ id: 'http', name: 'Call API', type: 'kilasflow.httpRequest', typeVersion: 1, position: at(0), parameters: { method: 'GET', url: 'https://example.com' } }], connections: [], settings: {} } as any);
	await page.goto(`${server.baseURL}/app/workflows/${flow.id}`);
	await page.locator('.svelte-flow__node[data-id="http"]').click();
	await page.waitForTimeout(900);
	await shot(page, 'phone-panel', { png: true });
});

test('picker and braces', async ({ page, server }) => {
	await prepare(page, { width: 1440, height: 900, locale: 'id' });
	const flow = await createWorkflow(server.baseURL, {
		schemaVersion: 1, name: 'Picker',
		nodes: [
			{ id: 'start', name: 'Start', type: 'kilasflow.manual', typeVersion: 1, position: at(0) },
			{ id: 'if', name: 'If', type: 'kilasflow.if', typeVersion: 1, position: at(200) },
			{ id: 'agent', name: 'AI Agent', type: 'kilasflow.agent', typeVersion: 1, position: at(420) }
		],
		connections: [], settings: {}
	} as any);
	await page.goto(`${server.baseURL}/app/workflows/${flow.id}`);
	for (const word of ['formulir', 'tabel', 'simpan', 'surel', 'jadwal', 'jika']) {
		await page.getByTestId('toolbar-add-step').click();
		await page.locator('#node-picker-search').fill(word);
		await page.waitForTimeout(400);
		await shot(page.getByTestId('node-picker'), `picker-${word}`);
		await page.keyboard.press('Escape');
		await page.waitForTimeout(300);
	}
	await page.getByRole('button', { name: /Memory.*AI Agent/ }).first().click();
	await page.waitForTimeout(500);
	await shot(page.getByTestId('node-picker'), 'picker-memory');
	await page.getByRole('option').nth(1).click();
	await page.waitForTimeout(900);
	await shot(page, 'memory-second');
});
