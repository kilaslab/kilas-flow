import type { Page } from '@playwright/test';

import { apiJson } from '../fixtures/datastore';
import { expect, test } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// What is typed in a field stays in that field: a box that takes another's
// place takes the focus too, a Delete meant for a button never reaches the
// step, and a number is stored as it was typed.

const step = (id: string, name: string, type: string, x: number, parameters: Record<string, unknown> = {}) => ({ id, name, type: `kilasflow.${type}`, typeVersion: 1, position: { x, y: 0 }, parameters });
const DOCUMENT = {
	schemaVersion: 1,
	name: 'Typing in fields',
	nodes: [
		step('manual', 'Manual Trigger', 'manual', 0),
		step('http', 'Call API', 'httpRequest', 240, { method: 'GET', url: { mode: 'expression', value: 'a{{ $json.b }}' }, sendQuery: true, queryParameters: { version: '' }, sendHeaders: true, headers: { mode: 'expression', value: '{{ $json.h }}' } }),
		step('set', 'Shape', 'set', 480, { assignments: { assignments: [{ id: '1', name: 'x', type: 'string', value: 'one\ntwo' }] } })
	],
	connections: [
		{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'http', port: 'main' } },
		{ id: 'c2', kind: 'main', source: { nodeId: 'http', port: 'main' }, target: { nodeId: 'set', port: 'main' } }
	],
	settings: {}
};
const node = (page: Page, id: string) => page.getByTestId('workflow-canvas').locator(`.svelte-flow__node[data-id="${id}"]`);
const panel = (page: Page, name: string) => page.getByRole('region', { name: `${name} properties` });

async function open(page: Page, baseURL: string): Promise<() => Promise<any[]>> {
	const { id } = await createWorkflow(baseURL, DOCUMENT);
	await page.goto(`${baseURL}/app/workflows/${id}`);
	return async () => {
		await page.keyboard.press('ControlOrMeta+s');
		await expect(page.getByTestId('toolbar-save')).toBeDisabled();
		return (await apiJson(baseURL, 'GET', `/workflows/${id}`)).latestVersion.document.nodes;
	};
}

test('Backspace held down empties a field and stops there', async ({ page, server }) => {
	const saved = await open(page, server.baseURL);
	await node(page, 'http').click();
	await panel(page, 'Call API').getByRole('combobox', { name: 'URL', exact: true }).press('ControlOrMeta+End');
	for (let press = 0; press < 20; press += 1) await page.keyboard.press('Backspace');
	// The plain field that took over is the one being typed in.
	const url = panel(page, 'Call API').getByRole('textbox', { name: 'URL', exact: true });
	await expect(url).toBeFocused();
	await page.keyboard.type('plain');
	await expect(url).toHaveValue('plain');

	// Rows have no such box: they stay an expression.
	const headers = panel(page, 'Call API').getByRole('combobox', { name: 'Headers', exact: true });
	await headers.press('ControlOrMeta+End');
	for (let press = 0; press < 20; press += 1) await page.keyboard.press('Backspace');
	await expect(headers).toBeFocused();
	await page.keyboard.type('dp');

	// The box of two lines becomes one of one line on the way.
	await node(page, 'set').click();
	await panel(page, 'Shape').locator('[data-field="assignments"] textarea').press('ControlOrMeta+End');
	for (let press = 0; press < 12; press += 1) await page.keyboard.press('Backspace');
	await page.keyboard.type('dp');
	const nodes = await saved();
	expect(nodes.map((step) => step.id)).toEqual(['manual', 'http', 'set']);
	expect(nodes[1].parameters.url).toBe('plain');
	expect(nodes[1].parameters.headers).toEqual({ mode: 'expression', value: 'dp' });
	expect(nodes[2].parameters.assignments.assignments[0].value).toBe('dp');
	expect(nodes[2].disabled ?? false).toBe(false);
});

test('Delete on a button of the panel or of a window over the canvas leaves the step', async ({ page, server }) => {
	const saved = await open(page, server.baseURL);
	await node(page, 'http').click();
	await panel(page, 'Call API').getByRole('switch', { name: 'Send headers' }).focus();
	await page.keyboard.press('Backspace');
	await expect(node(page, 'http')).toBeVisible();

	await node(page, 'http').dblclick();
	const view = page.getByTestId('node-view');
	await view.getByRole('button').last().focus();
	await page.keyboard.press('Delete');
	await expect(view).toBeVisible();
	await page.keyboard.press('Escape');

	await node(page, 'http').click();
	await page.keyboard.press('p');
	const pinned = page.getByTestId('pinned-data-dialog');
	await pinned.getByRole('button', { name: 'Cancel' }).focus();
	await page.keyboard.press('Backspace');
	await expect(pinned).toBeVisible();
	await page.keyboard.press('Escape');
	await expect(node(page, 'http')).toBeVisible();

	// On the canvas it is meant for the step.
	await node(page, 'http').click();
	await page.keyboard.press('Delete');
	expect((await saved()).map((step) => step.id)).toEqual(['manual', 'set']);
});

test('a number typed into a row or a number field is stored as it was typed', async ({ page, server }) => {
	const saved = await open(page, server.baseURL);
	await node(page, 'http').click();
	const version = panel(page, 'Call API').getByRole('textbox', { name: 'Query parameters field value', exact: true });
	for (const [text, stored] of [['1.05', 1.05], ['-0.5', -0.5], ['1.10', '1.10'], ['1234567890123456789', '1234567890123456789']] as const) {
		await version.fill('');
		await version.pressSequentially(text);
		await expect(version).toHaveValue(text);
		expect((await saved())[1].parameters.queryParameters.version).toBe(stored);
	}
	const timeout = panel(page, 'Call API').getByLabel('Request timeout (seconds)', { exact: true });
	await timeout.fill('');
	await timeout.pressSequentially('-0.5');
	await expect(timeout).toHaveValue('-0.5');
});
