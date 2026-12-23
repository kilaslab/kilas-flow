import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { addColumn, createDatastore, listRows, uniqueName } from '../fixtures/datastore';
import { createWorkflow } from '../helpers/seed';

// What stopped people in their first hour with the editor: a table list that
// never showed the table just made, a form's answers saved as an empty row,
// closing braces doubled, and a chat whose address did not appear.

const node = (page: Page, id: string) => page.locator(`[data-testid="workflow-canvas"] .svelte-flow__node[data-id="${id}"]`);
const at = (x: number) => ({ x, y: 0 });

test('a form, a table made halfway, and the answers in its columns', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: uniqueName('Leads'),
		nodes: [
			{
				id: 'form', name: 'Form', type: 'kilasflow.formTrigger', typeVersion: 1, position: at(0),
				parameters: { path: 'leads', formTitle: 'Leads', formFields: { values: [{ fieldLabel: 'Full name', fieldType: 'text' }, { fieldLabel: 'E-mail', fieldType: 'text' }] } }
			},
			{ id: 'save', name: 'Save', type: 'kilasflow.datastore', typeVersion: 1, position: at(260), parameters: { resource: 'row', operation: 'insert' } }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'form', port: 'main' }, target: { nodeId: 'save', port: 'main' } }],
		settings: {}
	});
	const refused: string[] = [];
	page.on('response', (response) => response.status() >= 500 && refused.push(response.url()));
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await node(page, 'save').click();
	const panel = page.getByRole('region', { name: 'Save properties' });
	const list = panel.getByRole('combobox', { name: 'Data table', exact: true });

	// No table yet: the panel says so and where to make one, and asks for no columns.
	await expect(panel.getByTestId('no-data-tables')).toContainText('No data tables yet');
	await expect(panel.getByTestId('no-data-tables').getByRole('link', { name: 'New data table' })).toHaveAttribute('href', '/datastores');
	await expect(panel.getByText('The columns appear here once Data table is chosen.')).toBeVisible();
	expect(refused).toEqual([]);

	const name = uniqueName('Leads table');
	const table = await createDatastore(server.baseURL, name);
	for (const column of ['full_name', 'email', 'source']) await addColumn(server.baseURL, table.id, column, 'string');
	await list.click();
	await page.getByRole('option', { name, exact: true }).click();

	// From the form's own fields, before anything ran.
	await expect(panel.getByTestId('automap-filled')).toContainText('full_name');
	await expect(panel.getByTestId('automap-filled')).toContainText('email');
	await expect(panel.getByTestId('automap-empty')).toContainText('source');

	await page.getByTestId('toolbar-save').click();
	await page.getByTestId('editor-active-switch').first().click();
	await node(page, 'form').click();
	const address = page.getByTestId('webhook-url').first();
	await expect(page.getByTestId('webhook-address').first()).toContainText('Form address');
	await expect(page.getByTestId('webhook-address').first()).toContainText('Live');
	const visitor = await page.context().newPage();
	await visitor.goto((await address.textContent())!.trim());
	await visitor.getByLabel('Full name').fill('Rina Wati');
	await visitor.getByLabel('E-mail').fill('rina@example.test');
	await visitor.getByRole('button').first().click();
	await expect
		.poll(async () => JSON.stringify(await listRows(server.baseURL, table.id)))
		.toContain('rina@example.test');
	const rows = JSON.stringify(await listRows(server.baseURL, table.id));
	expect(rows).toContain('Rina Wati');
});

test('closing braces the editor already wrote are stepped over', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: uniqueName('Braces'),
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: at(0) },
			{ id: 'set', name: 'Shape', type: 'kilasflow.set', typeVersion: 1, position: at(240), parameters: { assignments: { assignments: [{ id: 'a', name: 'greeting', type: 'string', value: '' }] } } },
			{ id: 'http', name: 'Call API', type: 'kilasflow.httpRequest', typeVersion: 1, position: at(480), parameters: { method: 'GET', url: '' } }
		],
		connections: [],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);

	await node(page, 'set').click();
	const value = page.getByRole('region', { name: 'Shape properties' }).getByRole('textbox', { name: 'Fields to Set field value' });
	await value.click();
	await page.keyboard.type('{{ $json.tier }} gets {{$json.gift}}!');
	await expect(value).toHaveValue('{{ $json.tier }} gets {{ $json.gift }}!');
	// One too many is said in the row, where it was saved without a word.
	await page.keyboard.type(' }}');
	await expect(page.locator('[data-assignment-problem]')).toContainText('extra }}');

	await node(page, 'http').click();
	const panel = page.getByRole('region', { name: 'Call API properties' });
	await panel.getByRole('textbox', { name: 'URL', exact: true }).click();
	await page.keyboard.type('{{ ({a: {b: 1}}).a.b }}');
	await expect(panel.getByRole('combobox', { name: 'URL', exact: true })).toHaveValue('{{ ({a: {b: 1}}).a.b }}');
});

test('a chat made public shows its address as it is saved', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: uniqueName('Chat'),
		nodes: [{ id: 'chat', name: 'Chat', type: 'kilasflow.chatTrigger', typeVersion: 1, position: at(0), parameters: { public: false } }],
		connections: [],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await node(page, 'chat').click();
	const address = page.getByTestId('webhook-address').first();
	await expect(address).toContainText('Turn on Make chat public');
	await page.getByRole('switch', { name: 'Make chat public' }).click();
	await expect(address).toContainText('Save the workflow');
	await page.getByTestId('toolbar-save').click();
	await expect(address.getByTestId('webhook-url')).toContainText('/webhook/');
});

test('the picker is searched in the words people have, and offers the memory that needs no account first', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: uniqueName('Picker'),
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: at(0) },
			{ id: 'agent', name: 'AI Agent', type: 'kilasflow.agent', typeVersion: 1, position: at(300) }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'agent', port: 'main' } }],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.getByRole('button', { name: 'Add a Memory to AI Agent' }).click();
	await expect(page.locator('#node-picker-search')).toHaveAttribute('placeholder', 'Search memory');
	await expect(page.getByRole('option').first()).toContainText('Simple Memory');
	await page.keyboard.press('Escape');

	await page.evaluate(() => localStorage.setItem('kilasflow.locale', 'id'));
	await page.reload();
	await page.getByTestId('toolbar-add-step').click();
	const search = page.locator('#node-picker-search');
	await search.fill('tabel');
	await expect(page.getByRole('option').first()).toContainText('Data table');
	await search.fill('formulir');
	await expect(page.getByRole('option').first()).toContainText('Form');
});
