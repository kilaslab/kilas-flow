import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';
import { expectSelectValue, listedOptions, pickOption } from '../helpers/styled-select';

// Settings that were a JSON list to write by hand, or a list of every field a
// node has, as the forms they are now.

const canvas = (page: Page) => page.locator('[data-testid="workflow-canvas"]');
const node = (page: Page, id: string) => canvas(page).locator(`.svelte-flow__node[data-id="${id}"]`);
const at = (id: string, name: string, type: string, x: number, parameters: Record<string, unknown> = {}) => ({ id, name, type, typeVersion: 1, position: { x, y: 0 }, parameters });

async function stored(baseURL: string, id: string, nodeID: string): Promise<any> {
	const body = await (await fetch(`${baseURL}/api/v1/workflows/${id}`)).json();
	return body.latestVersion.document.nodes.find((candidate: any) => candidate.id === nodeID).parameters;
}

async function save(page: Page) {
	const button = page.getByRole('button', { name: 'Save', exact: true });
	await button.click();
	await expect(button).toBeDisabled();
}

test('a Switch is written as rules, and keeps the rules an import wrote as a list', async ({ page, server }) => {
	const rule = { outputKey: 'Gold', conditions: { combinator: 'and', conditions: [{ leftValue: { mode: 'expression', value: '{{ $json.tier }}' }, operator: { type: 'string', operation: 'equals' }, rightValue: 'gold' }] } };
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Rules',
		nodes: [at('manual', 'Manual Trigger', 'kilasflow.manual', 0), at('route', 'Route', 'kilasflow.switch', 200, { rules: [rule] })],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'route', port: 'main' } }],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await node(page, 'route').click();
	const panel = page.getByRole('region', { name: 'Route properties' });
	const rules = panel.locator('[data-field="rules"]');
	await expect(rules.getByLabel('Output name', { exact: true })).toHaveValue('Gold');

	await rules.getByRole('button', { name: /^Add / }).last().click();
	const second = rules.locator('[data-row]').filter({ has: page.getByLabel('Output name', { exact: true }) }).nth(1);
	await second.getByLabel('Conditions left value 1', { exact: true }).fill('silver');
	await second.getByLabel('Output name', { exact: true }).fill('Silver');
	// The canvas has an output for it as soon as it is there.
	await expect(node(page, 'route')).toContainText('Silver');
	await save(page);

	const parameters = await stored(server.baseURL, workflow.id, 'route');
	expect(parameters.rules.values).toHaveLength(2);
	expect(parameters.rules.values[0]).toEqual(rule);
	expect(parameters.rules.values[1]).toMatchObject({ outputKey: 'Silver', conditions: { conditions: [{ leftValue: 'silver' }] } });
});

test('Gmail shows what the chosen operation reads, and its options are fields', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Mail',
		nodes: [at('mail', 'Mail', 'kilasflow.gmail', 0, { resource: 'message', operation: 'send' })],
		connections: [],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await node(page, 'mail').click();
	const panel = page.getByRole('region', { name: 'Mail properties' });
	const resource = panel.locator('[data-field="resource"]').getByRole('combobox');
	const operation = panel.locator('[data-field="operation"]').getByRole('combobox');

	await expect(panel.locator('[data-field="to"]')).toBeVisible();
	await expect(panel.locator('[data-field="messageId"]')).toHaveCount(0);
	expect(await listedOptions(page, operation)).not.toContain('Trash');
	await panel.getByLabel('Add Options', { exact: true }).click();
	await page.getByRole('option', { name: 'CC', exact: true }).click();
	await panel.getByLabel('CC', { exact: true }).fill('ayu@example.com');
	await save(page);
	expect((await stored(server.baseURL, workflow.id, 'mail')).options).toEqual({ ccList: 'ayu@example.com' });

	// A thread is not sent: the choice moves to what a thread has.
	await pickOption(page, resource, 'Thread');
	await expectSelectValue(operation, 'get');
	expect(await listedOptions(page, operation)).toContain('Trash');
	await expect(panel.locator('[data-field="threadId"]')).toBeVisible();
	await expect(panel.locator('[data-field="to"]')).toHaveCount(0);
});
