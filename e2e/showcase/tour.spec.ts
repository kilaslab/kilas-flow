import { mkdir } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { addColumn, createDatastore, insertRow } from '../fixtures/datastore';
import { chatAgentWorkflowDocument, startScriptedModel } from '../helpers/scripted-model';
import { startServer } from '../helpers/server';
import { createCredential, createEmbedSession, createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';

// One picture per surface. Every test seeds its own instance through the
// public API (the same surface a host uses), waits for the surface to render,
// and writes showcase/output/<name>.png. See playwright.showcase.config.ts.

const OUTPUT = join(dirname(fileURLToPath(import.meta.url)), 'output');

async function shoot(page: Page, name: string): Promise<void> {
	await mkdir(OUTPUT, { recursive: true });
	// Let fonts and the canvas' fit-view settle; a picture mid-transition
	// shows nothing a reviewer can use.
	await page.evaluate(() => document.fonts.ready);
	await page.waitForTimeout(600);
	await page.screenshot({ path: join(OUTPUT, `${name}.png`) });
}

// A support-desk flow: fetch the ticket, route VIP customers, shape a reply.
function triageWorkflow(url: string): Record<string, unknown> {
	return {
		schemaVersion: 1,
		name: 'Support triage',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 120 } },
			{
				id: 'fetch',
				name: 'Fetch ticket',
				type: 'kilasflow.httpRequest',
				typeVersion: 1,
				position: { x: 260, y: 120 },
				parameters: { method: 'GET', url }
			},
			{
				id: 'route',
				name: 'Is VIP?',
				type: 'kilasflow.if',
				typeVersion: 1,
				position: { x: 520, y: 120 },
				parameters: { conditions: [{ field: 'method', operator: 'equals', value: 'GET' }] }
			},
			{
				id: 'vip',
				name: 'Priority reply',
				type: 'kilasflow.set',
				typeVersion: 1,
				position: { x: 780, y: 0 },
				parameters: { assignments: { reply: 'A specialist will call you within the hour.' } }
			},
			{
				id: 'std',
				name: 'Standard reply',
				type: 'kilasflow.set',
				typeVersion: 1,
				position: { x: 780, y: 240 },
				parameters: { assignments: { reply: 'Thanks, we will get back to you today.' } }
			}
		],
		connections: [
			{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'fetch', port: 'main' } },
			{ id: 'c2', kind: 'main', source: { nodeId: 'fetch', port: 'main' }, target: { nodeId: 'route', port: 'main' } },
			{ id: 'c3', kind: 'main', source: { nodeId: 'route', port: 'true' }, target: { nodeId: 'vip', port: 'main' } },
			{ id: 'c4', kind: 'main', source: { nodeId: 'route', port: 'false' }, target: { nodeId: 'std', port: 'main' } }
		],
		settings: {}
	};
}

// An AI agent with a model and a tool, the shape most new workflows take.
const AGENT_WORKFLOW = {
	schemaVersion: 1,
	name: 'WhatsApp sales assistant',
	nodes: [
		{ id: 'chat', name: 'When chat message received', type: 'kilasflow.chatTrigger', typeVersion: 1, position: { x: 0, y: 0 } },
		{
			id: 'agent',
			name: 'Sales agent',
			type: 'kilasflow.agent',
			typeVersion: 1,
			position: { x: 320, y: 0 },
			parameters: { systemMessage: 'You answer product questions for a small shop.', prompt: '{{ $json.chatInput }}' }
		},
		{ id: 'model', name: 'Chat model', type: 'kilasflow.chatModel', typeVersion: 1, position: { x: 220, y: 220 }, parameters: { model: 'scripted' } },
		{
			id: 'reply',
			name: 'Format reply',
			type: 'kilasflow.set',
			typeVersion: 1,
			position: { x: 640, y: 0 },
			parameters: { assignments: { text: { mode: 'expression', value: '{{ $json.output }}' } } }
		}
	],
	connections: [
		{ id: 'c1', kind: 'main', source: { nodeId: 'chat', port: 'main' }, target: { nodeId: 'agent', port: 'main' } },
		{ id: 'c2', kind: 'ai_languageModel', source: { nodeId: 'model', port: 'model' }, target: { nodeId: 'agent', port: 'model' } },
		{ id: 'c3', kind: 'main', source: { nodeId: 'agent', port: 'main' }, target: { nodeId: 'reply', port: 'main' } }
	],
	settings: {}
};

async function seedRun(baseURL: string, stubURL: string): Promise<{ workflowId: string; executionId: string }> {
	const workflow = await createWorkflow(baseURL, triageWorkflow(stubURL));
	const executionId = await runWorkflow(baseURL, workflow.id);
	await waitForExecution(baseURL, executionId);
	return { workflowId: workflow.id, executionId };
}

test('01 workflows list', async ({ page, server, stub }) => {
	await seedRun(server.baseURL, stub.url('/echo'));
	await createWorkflow(server.baseURL, AGENT_WORKFLOW);
	await page.goto(`${server.baseURL}/app/workflows`);
	await expect(page.getByRole('link', { name: /Support triage/ })).toBeVisible();
	await shoot(page, '01-workflows');
});

test('02 editor with an AI agent', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, AGENT_WORKFLOW);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(page.locator('[data-testid="workflow-canvas"] .svelte-flow__node').first()).toBeVisible();
	await shoot(page, '02-editor-agent');
});

test('03 editor after a run, node detail open', async ({ page, server, stub }) => {
	const { workflowId } = await seedRun(server.baseURL, stub.url('/echo'));
	await page.goto(`${server.baseURL}/app/workflows/${workflowId}`);
	const canvas = page.locator('[data-testid="workflow-canvas"]');
	await expect(canvas.locator('.svelte-flow__node').first()).toBeVisible();
	await shoot(page, '03-editor-branching');
	await canvas.locator('.svelte-flow__node').filter({ hasText: 'Fetch ticket' }).first().dblclick();
	await page.waitForTimeout(800);
	await shoot(page, '04-node-detail');
});

test('05 executions list and one run', async ({ page, server, stub }) => {
	const { executionId } = await seedRun(server.baseURL, stub.url('/echo'));
	await seedRun(server.baseURL, stub.url('/echo'));
	await page.goto(`${server.baseURL}/executions`);
	await expect(page.locator('[data-dashboard-shell]')).toBeVisible();
	// The workflow filter's <option> carries the same name and is never
	// "visible", so look for it in the runs table.
	await expect(page.locator('table').getByText(/Support triage/).first()).toBeVisible();
	await shoot(page, '05-executions');
	await page.goto(`${server.baseURL}/executions/${executionId}`);
	await expect(page.locator('[data-dashboard-shell]')).toBeVisible();
	await shoot(page, '06-execution-detail');
});

test('07 credentials', async ({ page, server }) => {
	await createCredential(server.baseURL, { name: 'CRM API token', type: 'httpBearerAuth', fields: { token: 'showcase' } });
	await page.goto(`${server.baseURL}/credentials`);
	await expect(page.getByText('CRM API token').first()).toBeVisible();
	await shoot(page, '07-credentials');
});

test('08 editor embedded in a host page', async ({ page, server, stub }) => {
	const workflow = await createWorkflow(server.baseURL, triageWorkflow(stub.url('/echo')));
	const session = await createEmbedSession(server.baseURL, { workflowId: workflow.id, origin: stub.origin });
	await page.goto(
		`${stub.url('/host')}?server=${encodeURIComponent(server.baseURL)}` +
			`&workflow=${encodeURIComponent(workflow.id)}` +
			`&token=${encodeURIComponent(session.token)}` +
			`&scopes=${encodeURIComponent(session.scopes.join(','))}` +
			`&accent=${encodeURIComponent('#0ea5e9')}`
	);
	await expect(page.frameLocator('#e2e-frame').getByRole('button', { name: 'Add step' })).toBeVisible({ timeout: 30_000 });
	await shoot(page, '08-embedded-editor');
});

test('09 overview', async ({ page, server, stub }) => {
	await seedRun(server.baseURL, stub.url('/echo'));
	await page.goto(`${server.baseURL}/overview`);
	await expect(page.locator('[data-dashboard-shell]')).toBeVisible();
	await shoot(page, '09-overview');
});

// The editor's own run feedback: run the workflow from the toolbar, open a
// node's Last run, then edit a node so the badges downstream of the edit fade.
const canvas = (page: Page) => page.locator('[data-testid="workflow-canvas"]');
const graphNode = (page: Page, id: string) => canvas(page).locator(`.svelte-flow__node[data-id="${id}"]`);
const runState = (page: Page, id: string) => graphNode(page, id).locator('[data-run-status]');

test('10 a run on the canvas with Last run, then stale badges after an edit', async ({ page, server, stub }) => {
	const workflow = await createWorkflow(server.baseURL, triageWorkflow(stub.url('/echo')));
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(graphNode(page, 'fetch')).toBeVisible();
	await page.getByTestId('toolbar-run').click();
	await expect(runState(page, 'route')).toHaveAttribute('data-run-state', 'success');
	await graphNode(page, 'fetch').click();
	await expect(page.getByRole('region', { name: 'Last run of Fetch ticket' })).toBeVisible();
	await shoot(page, '10-run-and-last-run');

	// Switching the routing node off leaves its badge and everything after it
	// marked as from before the edit; the nodes before it stay current.
	await graphNode(page, 'route').click();
	await page.keyboard.press('d');
	await expect(runState(page, 'route')).toHaveAttribute('data-run-stale', 'true');
	await shoot(page, '11-stale-after-edit');
});

test('12 Last run in the narrow node dialog', async ({ page, server, stub }) => {
	const workflow = await createWorkflow(server.baseURL, triageWorkflow(stub.url('/echo')));
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(graphNode(page, 'fetch')).toBeVisible();
	await page.getByTestId('toolbar-run').click();
	await expect(runState(page, 'fetch')).toHaveAttribute('data-run-state', 'success');
	// Selected at full width, then narrowed: below 1024 px the inspector is a
	// dialog over the canvas, and at 900 px the sidebar covers part of it.
	await graphNode(page, 'fetch').click();
	await page.setViewportSize({ width: 900, height: 800 });
	const dialog = page.getByRole('dialog', { name: 'Fetch ticket properties' });
	await expect(dialog.getByRole('region', { name: 'Last run of Fetch ticket' })).toBeVisible();
	await shoot(page, '12-narrow-last-run');
});

test('13 a webhook run asks for a sample request', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'New order webhook',
		nodes: [
			{
				id: 'webhook',
				name: 'New order',
				type: 'kilasflow.webhook',
				typeVersion: 1,
				position: { x: 0, y: 0 },
				parameters: { path: 'orders', httpMethod: 'POST' }
			},
			{
				id: 'shape',
				name: 'Shape order',
				type: 'kilasflow.set',
				typeVersion: 1,
				position: { x: 280, y: 0 },
				parameters: { assignments: { total: { mode: 'expression', value: '{{ $json.body.total }}' } } }
			}
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'webhook', port: 'main' }, target: { nodeId: 'shape', port: 'main' } }],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(graphNode(page, 'webhook')).toBeVisible();
	await page.getByTestId('toolbar-run').click();
	await expect(page.getByTestId('sample-input-dialog')).toBeVisible();
	await shoot(page, '13-webhook-sample-request');
});

test('14 a data table sorted by a column', async ({ page, server }) => {
	const store = await createDatastore(server.baseURL, 'Leads');
	await addColumn(server.baseURL, store.id, 'company', 'string');
	await addColumn(server.baseURL, store.id, 'score', 'number');
	const leads: Array<[string, number]> = [
		['Warung Sari', 42],
		['Toko Makmur', 87],
		['Kopi Senja', 65],
		['Batik Lestari', 91],
		['Bengkel Jaya', 23],
		['Laundry Bersih', 74]
	];
	for (const [company, score] of leads) await insertRow(server.baseURL, store.id, { company, score });
	await page.goto(`${server.baseURL}/datastores/${store.id}`);
	await expect(page.getByRole('heading', { name: 'Leads' })).toBeVisible();
	const header = page.getByRole('button', { name: /sort.*score/i });
	await header.click();
	await header.click();
	await expect(page.getByRole('cell', { name: /^Edit score in row \d+: \d+$/ }).first()).toHaveAccessibleName(/: 91$/);
	await shoot(page, '14-data-table-sorted');
});

test('15 run history embedded in a host page', async ({ page, server, stub }) => {
	const { workflowId } = await seedRun(server.baseURL, stub.url('/echo'));
	await seedRun(server.baseURL, stub.url('/echo'));
	const session = await createEmbedSession(server.baseURL, { workflowId, origin: stub.origin });
	const query = new URLSearchParams({
		server: server.baseURL,
		workflow: workflowId,
		token: session.token,
		scopes: session.scopes.join(','),
		surface: 'executions'
	});
	await page.goto(`${stub.url('/host')}?${query.toString()}`);
	await expect(page.frameLocator('#e2e-frame').getByTestId('embed-executions').getByRole('heading', { name: 'Runs' })).toBeVisible({
		timeout: 30_000
	});
	await shoot(page, '15-embedded-run-history');
});

// The node view after a run: what came in, the parameters and what went out,
// with the item under the pointer marked on the other side.
const LINEAGE_SHOWCASE = {
	schemaVersion: 1,
	name: 'Order lines',
	nodes: [
		{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
		{
			id: 'orders',
			name: 'Load orders',
			type: 'kilasflow.jsCode',
			typeVersion: 1,
			position: { x: 240, y: 0 },
			parameters: {
				mode: 'runOnceForAllItems',
				jsCode: "return [['Warung Sari', 3], ['Toko Makmur', 1], ['Kopi Senja', 5]].map(([customer, cups]) => ({ json: { customer, cups } }))"
			}
		},
		{
			id: 'price',
			name: 'Price order',
			type: 'kilasflow.jsCode',
			typeVersion: 1,
			position: { x: 480, y: 0 },
			parameters: { mode: 'runOnceForAllItems', jsCode: 'return items.map((item) => ({ json: { customer: item.json.customer, total: item.json.cups * 18000 } }))' }
		}
	],
	connections: [
		{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'orders', port: 'main' } },
		{ id: 'c2', kind: 'main', source: { nodeId: 'orders', port: 'main' }, target: { nodeId: 'price', port: 'main' } }
	],
	settings: {}
};

test('21 the node view with an item marked across the node', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, LINEAGE_SHOWCASE);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(graphNode(page, 'price')).toBeVisible();
	await page.getByTestId('toolbar-run').click();
	await expect(graphNode(page, 'price').locator('[data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');
	await graphNode(page, 'price').dblclick();
	const view = page.getByTestId('node-view');
	await expect(view).toBeVisible();
	await view.locator('[data-node-view-column="in"]').getByRole('radio', { name: 'Table' }).click();
	const rows = (side: 'in' | 'out') => view.locator(`[data-node-view-column="${side}"]`).getByTestId('run-table').locator('tbody tr');
	await expect(rows('out')).toHaveCount(3);
	await rows('in').nth(1).hover();
	await expect(rows('out').nth(1)).toHaveAttribute('data-paired', 'true');
	await shoot(page, '21-node-view-paired-items');
});

test('22 a file from a run, viewed in the editor', async ({ page, server }) => {
	const code = [
		"const report = await this.helpers.prepareBinaryData(Buffer.from(JSON.stringify({ day: '2026-12-15', orders: 42, revenue: 756000, top: ['Kopi Senja', 'Warung Sari'] })), 'daily-report.json', 'application/json')",
		"const receipt = await this.helpers.prepareBinaryData(Buffer.from('Thanks for your order!'), 'receipt.txt', 'text/plain')",
		'return [{ json: { files: 2 }, binary: { report, receipt } }]'
	].join('\n');
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Daily report',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'files', name: 'Build report', type: 'kilasflow.jsCode', typeVersion: 1, position: { x: 240, y: 0 }, parameters: { mode: 'runOnceForAllItems', jsCode: code } }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'files', port: 'main' } }],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(graphNode(page, 'files')).toBeVisible();
	await page.getByTestId('toolbar-run').click();
	await expect(graphNode(page, 'files').locator('[data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');
	await graphNode(page, 'files').click();
	const lastRun = page.getByRole('region', { name: 'Last run of Build report' });
	await expect(lastRun).toBeVisible();
	await lastRun.getByRole('button', { name: 'View daily-report.json' }).click();
	await expect(page.getByTestId('binary-file-dialog').getByTestId('binary-file-text')).toContainText('revenue');
	await shoot(page, '22-run-file-view');
});

test('23 a required field marked while editing', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Sync CRM',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'http', name: 'Call CRM', type: 'kilasflow.httpRequest', typeVersion: 1, position: { x: 240, y: 0 }, parameters: { method: 'GET' } }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'http', port: 'main' } }],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(graphNode(page, 'http').locator('[data-invalid="true"]')).toHaveCount(1);
	await graphNode(page, 'http').click();
	await expect(page.getByRole('region', { name: 'Call CRM properties' }).getByTestId('property-required-empty')).toBeVisible();
	await shoot(page, '23-required-field');
});

test('24 condition operators that follow each row’s type', async ({ page, server }) => {
	const operator = (type: string, operation: string) => ({ type, operation });
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Route big orders',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{
				id: 'if',
				name: 'Big order?',
				type: 'kilasflow.if',
				typeVersion: 1,
				position: { x: 240, y: 0 },
				parameters: {
					conditions: {
						combinator: 'and',
						options: { caseSensitive: true },
						conditions: [
							{ leftValue: '={{ $json.customer }}', operator: operator('string', 'startsWith'), rightValue: 'Toko' },
							{ leftValue: '={{ $json.total }}', operator: operator('number', 'gte'), rightValue: '100000' },
							{ leftValue: '={{ $json.items }}', operator: operator('array', 'lengthGt'), rightValue: '2' },
							{ leftValue: '={{ $json.orderedAt }}', operator: operator('dateTime', 'afterOrEquals'), rightValue: '2026-12-01' }
						]
					}
				}
			}
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'if', port: 'main' } }],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(graphNode(page, 'if')).toBeVisible();
	await graphNode(page, 'if').click();
	const panel = page.getByRole('region', { name: 'Big order? properties' });
	await expect(panel.getByLabel('Conditions operator 3', { exact: true })).toHaveAttribute('data-value', 'lengthGt');
	await shoot(page, '24-condition-operators');
});

test('25 a new webhook with a path of its own', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'New lead webhook', nodes: [], connections: [], settings: {} });
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.getByRole('button', { name: 'Add first workflow step' }).click();
	await expect(page.locator('#node-picker-search')).toBeFocused();
	await page.keyboard.type('Webhook');
	await expect(page.getByRole('dialog').getByRole('option').first()).toContainText('Webhook');
	await page.keyboard.press('Enter');
	await expect(page.getByRole('dialog')).toBeHidden();
	const hook = canvas(page).locator('.svelte-flow__node[aria-label^="Webhook"]');
	await hook.click();
	const panel = page.getByRole('region', { name: 'Webhook properties' });
	await expect(panel.getByRole('textbox', { name: 'Path', exact: true })).toHaveValue(/^[0-9a-f-]{36}$/);
	await page.getByRole('button', { name: 'Save', exact: true }).click();
	await expect(panel.getByTestId('webhook-url')).toContainText('http');
	await shoot(page, '25-webhook-path');
});

// A field written as an expression, evaluated against the node's last run.
function receiptWorkflow(): Record<string, unknown> {
	const nodes = LINEAGE_SHOWCASE.nodes.slice(0, 2);
	return {
		schemaVersion: 1,
		name: 'Order receipts',
		nodes: [
			...nodes,
			{
				id: 'receipt',
				name: 'Write receipt',
				type: 'kilasflow.markdown',
				typeVersion: 1,
				position: { x: 480, y: 0 },
				parameters: {
					mode: 'markdownToHtml',
					markdown: { mode: 'expression', value: 'Order for {{ $json.customer }}: {{ $json.cups }} cups' },
					destinationKey: 'html'
				}
			}
		],
		connections: [
			LINEAGE_SHOWCASE.connections[0],
			{ id: 'c2', kind: 'main', source: { nodeId: 'orders', port: 'main' }, target: { nodeId: 'receipt', port: 'main' } }
		],
		settings: {}
	};
}

async function openRunReceipt(page: Page, baseURL: string) {
	const workflow = await createWorkflow(baseURL, receiptWorkflow());
	await page.goto(`${baseURL}/app/workflows/${workflow.id}`);
	await expect(graphNode(page, 'receipt')).toBeVisible();
	await page.getByTestId('toolbar-run').click();
	await expect(graphNode(page, 'receipt').locator('[data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');
	await graphNode(page, 'receipt').click();
	const panel = page.getByRole('region', { name: 'Write receipt properties' });
	await expect(panel).toBeVisible();
	return panel;
}

test('26 an expression showing its result for an item of the last run', async ({ page, server }) => {
	const panel = await openRunReceipt(page, server.baseURL);
	const result = panel.getByTestId('expression-result');
	await expect(result.locator('output')).toHaveText('Order for Warung Sari: 3 cups');
	await result.getByRole('button', { name: 'Next item' }).click();
	await expect(result).toContainText('Result 2/3:');
	await expect(result.locator('output')).toHaveText('Order for Toko Makmur: 1 cups');
	await shoot(page, '26-expression-result');
});

test('27 the fields a node received, offered while typing an expression', async ({ page, server }) => {
	const panel = await openRunReceipt(page, server.baseURL);
	await panel.getByRole('combobox', { name: 'Markdown', exact: true }).fill('Order for {{ $json.');
	await expect(panel.getByRole('listbox', { name: /suggestions/i }).getByRole('option', { name: /\$json\.customer/ })).toBeVisible();
	await shoot(page, '27-expression-suggestions');
});

test('28 the node picker over a canvas coloured by what each node does', async ({ page, server, stub }) => {
	const workflow = await createWorkflow(server.baseURL, triageWorkflow(stub.url('/echo')));
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(graphNode(page, 'std')).toBeVisible();
	await graphNode(page, 'std').click();
	await page.keyboard.press('Tab');
	const picker = page.getByRole('dialog');
	await expect(picker.getByRole('option').first()).toHaveAttribute('aria-selected', 'true');
	await page.keyboard.press('ArrowDown');
	await page.keyboard.press('ArrowDown');
	await picker.getByRole('listbox').evaluate((element) => element.scrollBy(0, 160));
	await shoot(page, '28-node-picker');
});

// An n8n support flow the importer can only partly carry: two steps of a
// type KilasFlow has no equivalent for, and a Python Code node.
function partialN8nImport(): Record<string, unknown> {
	const node = (id: string, name: string, type: string, x: number, y: number, parameters: Record<string, unknown> = {}) => ({
		id,
		name,
		type,
		typeVersion: 1,
		position: [x, y],
		parameters
	});
	return {
		name: 'Escalate overdue tickets',
		nodes: [
			node('start', 'Every hour', 'n8n-nodes-base.manualTrigger', 0, 0),
			node('look', 'Find overdue', 'n8n-nodes-base.helpdeskSearch', 260, 0, { query: 'status:open age>2d' }),
			{ ...node('score', 'Score urgency', 'n8n-nodes-base.code', 520, 0, { language: 'python', pythonCode: 'return items' }), typeVersion: 2 },
			node('page', 'Page on-call', 'n8n-nodes-base.helpdeskSearch', 780, 0, { query: 'assign:oncall' }),
			node('done', 'Done', 'n8n-nodes-base.noOp', 1040, 0)
		],
		connections: {
			'Every hour': { main: [[{ node: 'Find overdue', type: 'main', index: 0 }]] },
			'Find overdue': { main: [[{ node: 'Score urgency', type: 'main', index: 0 }]] },
			'Score urgency': { main: [[{ node: 'Page on-call', type: 'main', index: 0 }]] },
			'Page on-call': { main: [[{ node: 'Done', type: 'main', index: 0 }]] }
		}
	};
}

async function importPartial(baseURL: string): Promise<string> {
	const response = await fetch(`${baseURL}/api/v1/workflows/import`, {
		method: 'POST',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({ format: 'n8n', workflow: partialN8nImport() })
	});
	expect(response.status).toBe(201);
	return ((await response.json()) as { workflow: { id: string } }).workflow.id;
}

test('33 the import report, one entry per cause with the nodes it hit', async ({ page, server }) => {
	const id = await importPartial(server.baseURL);
	await page.goto(`${server.baseURL}/app/workflows/${id}`);
	await expect(graphNode(page, 'look')).toBeVisible();
	await page.getByRole('button', { name: /^Import report/ }).click();
	const drawer = page.getByRole('dialog', { name: 'Import report' });
	await expect(drawer.locator('[data-diagnostic-nodes]').filter({ hasText: '2 nodes:' })).toBeVisible();
	await shoot(page, '33-import-report');
});

test('34 an unsupported step from an import, with Replace node', async ({ page, server }) => {
	const id = await importPartial(server.baseURL);
	await page.goto(`${server.baseURL}/app/workflows/${id}`);
	await expect(graphNode(page, 'look')).toBeVisible();
	await graphNode(page, 'look').click();
	const summary = page.locator('[data-unsupported-summary]');
	await expect(summary.getByTestId('replace-node')).toBeVisible();
	await summary.locator('[data-unsupported-original] summary').click();
	await expect(summary.locator('[data-unsupported-original] pre')).toContainText('status:open');
	await shoot(page, '34-replace-unsupported');
});

test('35 a workflow’s Executions tab, its runs beside the one picked', async ({ page, server, stub }) => {
	const { workflowId } = await seedRun(server.baseURL, stub.url('/echo'));
	for (let i = 0; i < 2; i++) await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, workflowId));
	await page.goto(`${server.baseURL}/app/workflows/${workflowId}/executions`);
	const cards = page.getByTestId('workflow-run');
	await expect(cards).toHaveCount(3);
	await cards.nth(1).click();
	await expect(cards.nth(1)).toHaveAttribute('aria-current', 'true');
	const picked = await cards.nth(1).getAttribute('data-run-id');
	await expect(page.getByTestId('execution-detail')).toContainText(picked!);
	await shoot(page, '35-workflow-executions');
});

// Its own server, as e2e/tests/ai-logs.spec.ts boots one: the instance may
// reach only the scripted model, which answers with a calculator call and
// then the sum, so the reply has a tool step and the logs a filled run.
test('36 the chat and its run in the dock under the canvas', async ({ page }) => {
	const model = await startScriptedModel();
	const server = await startServer({ stubEndpoint: `127.0.0.1:${model.port}` });
	try {
		const workflow = await createWorkflow(server.baseURL, chatAgentWorkflowDocument('Shop assistant', model.port));
		await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
		await expect(page.locator('[data-testid="workflow-canvas"] .svelte-flow__node').first()).toBeVisible();
		await page.getByTestId('workflow-chat-button').click();
		await page.getByTestId('workflow-chat-input').fill('What is 17 × 23? I need it for an invoice.');
		await page.keyboard.press('Enter');
		await expect(page.getByTestId('workflow-chat-messages').locator('[data-role="assistant"]')).toContainText('17 times 23 is 391.', { timeout: 30_000 });
		const dock = page.getByTestId('logs-dock');
		await expect(dock.getByTestId('chat-logs-overview').locator('li').first()).toBeVisible();
		await expect(dock.getByTestId('ai-logs-panel').getByRole('treeitem')).toHaveCount(3);
		// A little taller than the default, so the steps and the calls both
		// read, and the canvas fitted again to the room the dock left it.
		const height = page.getByTestId('logs-dock-resize');
		await height.focus();
		for (let step = 0; step < 5; step++) await page.keyboard.press('ArrowUp');
		await page.getByTestId('workflow-canvas').focus();
		await page.keyboard.press('1');
		await page.mouse.move(1, 1);
		await shoot(page, '36-canvas-chat-dock');
	} finally {
		await server.close();
		await model.close();
	}
});
