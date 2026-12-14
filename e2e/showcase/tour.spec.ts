import { mkdir } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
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
