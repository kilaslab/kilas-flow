import type { Page, Route } from '@playwright/test';

import { addColumn, createDatastore, insertRow, saveWorkflowDocument } from '../fixtures/datastore';
import { createCredential, createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';
import { expect, test } from './fixtures';

// The twelve product surfaces of FEAT-egm8bf AC1, screenshotted in both
// themes at 1440×900 and 1280×800 (the *-1440 and *-1280 projects).
//
// Every worker seeds the same workspace once, through the public API, and the
// tests only navigate and screenshot. What a run cannot make identical is
// pinned instead of masked, so the pictures still show it:
//
// - the page's clock is fixed, so relative times read the same;
// - every ISO timestamp in a JSON response is replaced, in its order within
//   that response, by a fixed instant a minute apart, so absolute dates,
//   relative times and durations read the same while sorting is kept;
// - ids, which differ per seed, are only masked where a surface prints one.

const FIXED_NOW = new Date('2026-03-02T10:00:00.000Z');
const FIXED_BASE = Date.parse('2026-03-02T09:00:00.000Z');
const ISO = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$/;

function collectTimes(value: unknown, into: Set<string>): void {
	if (typeof value === 'string') {
		if (ISO.test(value)) into.add(value);
	} else if (Array.isArray(value)) {
		for (const item of value) collectTimes(item, into);
	} else if (value && typeof value === 'object') {
		for (const item of Object.values(value)) collectTimes(item, into);
	}
}

function pinTimes(value: unknown, pinned: Map<string, string>): unknown {
	if (typeof value === 'string') return pinned.get(value) ?? value;
	if (Array.isArray(value)) return value.map((item) => pinTimes(item, pinned));
	if (value && typeof value === 'object') {
		const out: Record<string, unknown> = {};
		for (const [key, item] of Object.entries(value)) {
			// Durations a server measured are wall-clock noise.
			out[key] = /^(?:durationMs|duration_ms|elapsedMs)$/.test(key) && typeof item === 'number' ? 1240 : pinTimes(item, pinned);
		}
		return out;
	}
	return value;
}

/** Rewrites the timestamps of every JSON API response the page reads. */
async function pinResponses(page: Page): Promise<void> {
	await page.clock.setFixedTime(FIXED_NOW);
	await page.route('**/api/v1/**', async (route: Route) => {
		const request = route.request();
		if (request.method() !== 'GET' || (request.headers()['accept'] ?? '').includes('text/event-stream')) {
			await route.continue();
			return;
		}
		const response = await route.fetch();
		if (!(response.headers()['content-type'] ?? '').includes('application/json')) {
			await route.fulfill({ response });
			return;
		}
		const body = await response.json();
		const seen = new Set<string>();
		collectTimes(body, seen);
		const order = [...seen].sort((a, b) => Date.parse(a) - Date.parse(b));
		const pinned = new Map(order.map((time, index) => [time, new Date(FIXED_BASE + index * 60_000).toISOString()]));
		await route.fulfill({ response, json: pinTimes(body, pinned) });
	});
}

// --- The seeded workspace ---

const node = (id: string, name: string, type: string, x: number, y: number, parameters: Record<string, unknown> = {}) => ({
	id,
	name,
	type,
	typeVersion: 1,
	position: { x, y },
	parameters
});
const main = (id: string, source: string, target: string, sourcePort = 'main') => ({
	id,
	kind: 'main',
	source: { nodeId: source, port: sourcePort },
	target: { nodeId: target, port: 'main' }
});

// Nine nodes: a chat trigger, an agent with its model, memory and a tool, a
// branch, and three app steps, one per category the canvas colours.
const AGENT = {
	schemaVersion: 1,
	name: 'Customer support agent',
	nodes: [
		node('chat', 'When chat message received', 'kilasflow.chatTrigger', 0, 0),
		node('agent', 'Support agent', 'kilasflow.agent', 300, 0, {
			systemMessage: 'You answer order questions for a small shop.',
			prompt: '{{ $json.chatInput }}'
		}),
		node('model', 'Chat model', 'kilasflow.chatModel', 200, 220, { model: 'scripted' }),
		node('memory', 'Conversation memory', 'kilasflow.memoryBuffer', 340, 220, { sessionId: '{{ $json.sessionId }}' }),
		node('calc', 'Calculator', 'kilasflow.calculatorTool', 480, 220, { toolName: 'calculator', toolDescription: 'does arithmetic' }),
		node('vip', 'Is VIP?', 'kilasflow.if', 640, 0),
		node('gmail', 'Email the VIP desk', 'kilasflow.gmail', 900, -120),
		node('table', 'Log to Supabase', 'kilasflow.supabase', 900, 120),
		node('reply', 'Format reply', 'kilasflow.set', 1160, 0, { assignments: { text: { mode: 'expression', value: '{{ $json.output }}' } } })
	],
	connections: [
		main('c1', 'chat', 'agent'),
		{ id: 'c2', kind: 'ai_languageModel', source: { nodeId: 'model', port: 'model' }, target: { nodeId: 'agent', port: 'model' } },
		{ id: 'c3', kind: 'ai_memory', source: { nodeId: 'memory', port: 'memory' }, target: { nodeId: 'agent', port: 'memory' } },
		{ id: 'c4', kind: 'ai_tool', source: { nodeId: 'calc', port: 'tool' }, target: { nodeId: 'agent', port: 'tools' } },
		main('c5', 'agent', 'vip'),
		main('c6', 'vip', 'gmail', 'true'),
		main('c7', 'vip', 'table', 'false'),
		main('c8', 'gmail', 'reply'),
		main('c9', 'table', 'reply')
	],
	settings: {}
};

// The shape of an imported template: setup notes in stickies of every
// colour, around and behind a short flow.
const sticky = (id: string, x: number, y: number, color: number, content: string, width = 300, height = 200) =>
	node(id, `Sticky ${id}`, 'kilasflow.stickyNote', x, y, { content, color, width, height });
const TEMPLATE = {
	schemaVersion: 1,
	name: 'Lead enrichment template',
	nodes: [
		sticky('s1', -40, -260, 1, '## Setup\n1. Add your CRM credential\n2. Point the webhook at your form'),
		sticky('s2', 300, -260, 2, '## How it works\nEach lead is enriched, scored and filed.'),
		sticky('s3', 640, -260, 3, '## Scoring\nScores above 70 go to sales.'),
		sticky('s4', 980, -260, 4, '### Need help?\nRead the docs.', 240, 160),
		sticky('s5', 260, -40, 5, '', 620, 260),
		node('hook', 'New lead', 'kilasflow.manual', 0, 60),
		node('shape', 'Shape lead', 'kilasflow.set', 320, 60),
		node('score', 'Score over 70?', 'kilasflow.if', 600, 60),
		node('note', 'Done', 'kilasflow.noOp', 900, 60),
		sticky('s6', 900, 220, 6, 'Leads under 70 are dropped here.', 260, 140),
		sticky('s7', -40, 220, 7, '> Tip: test with a sample lead first.', 260, 140)
	],
	connections: [main('t1', 'hook', 'shape'), main('t2', 'shape', 'score'), main('t3', 'score', 'note', 'true')],
	settings: {}
};

// A run that fails in its second step with a message that never changes.
const FAILING = {
	schemaVersion: 1,
	name: 'Nightly order sync',
	nodes: [
		node('manual', 'Manual Trigger', 'kilasflow.manual', 0, 0),
		node('load', 'Load orders', 'kilasflow.jsCode', 280, 0, { mode: 'runOnceForAllItems', jsCode: "return [{ json: { order: 1042, total: 18.5 } }];" }),
		node('push', 'Push to ledger', 'kilasflow.jsCode', 560, 0, { mode: 'runOnceForAllItems', jsCode: "throw new Error('Ledger rejected order 1042: total is missing a currency');" }),
		node('done', 'Mark synced', 'kilasflow.noOp', 840, 0)
	],
	connections: [main('f1', 'manual', 'load'), main('f2', 'load', 'push'), main('f3', 'push', 'done')],
	settings: {}
};

const SUCCEEDING = {
	...FAILING,
	name: 'Daily order summary',
	nodes: FAILING.nodes.map((item) =>
		item.id === 'push' ? { ...item, name: 'Sum totals', parameters: { mode: 'runOnceForAllItems', jsCode: 'return [{ json: { total: 18.5 } }];' } } : item
	)
};

interface Workspace {
	agentId: string;
	templateId: string;
	failingId: string;
	failedExecutionId: string;
	datastoreId: string;
}

const workspaceTest = test.extend<object, { workspace: Workspace }>({
	workspace: [
		async ({ server }, use) => {
			const base = server.baseURL;
			// Created in a fixed order, so every list sorts the same way.
			const summary = await createWorkflow(base, SUCCEEDING);
			const failing = await createWorkflow(base, FAILING);
			const template = await createWorkflow(base, TEMPLATE);
			const agent = await createWorkflow(base, AGENT);
			// Two more saves, so the version panel lists three versions.
			await saveWorkflowDocument(base, agent.id, { ...AGENT, nodes: AGENT.nodes.map((n) => (n.id === 'reply' ? { ...n, name: 'Shape reply' } : n)) });
			await saveWorkflowDocument(base, agent.id, AGENT);
			// Runs one after the other: the executions list is ordered by start.
			await waitForExecution(base, await runWorkflow(base, summary.id));
			await waitForExecution(base, await runWorkflow(base, summary.id));
			const failedExecutionId = await runWorkflow(base, failing.id);
			await waitForExecution(base, failedExecutionId);
			await createCredential(base, { name: 'CRM API token', type: 'httpBearerAuth', fields: { token: 'visual' } });
			await createCredential(base, { name: 'Support inbox', type: 'httpBasicAuth', fields: { user: 'support', password: 'visual' } });
			const store = await createDatastore(base, 'Leads');
			await addColumn(base, store.id, 'company', 'string');
			await addColumn(base, store.id, 'score', 'number');
			await addColumn(base, store.id, 'qualified', 'boolean');
			for (const [company, score] of [
				['Warung Sari', 42],
				['Toko Makmur', 87],
				['Kopi Senja', 65],
				['Batik Lestari', 91],
				['Bengkel Jaya', 23]
			] as const) {
				await insertRow(base, store.id, { company, score, qualified: score > 70 });
			}
			await use({ agentId: agent.id, templateId: template.id, failingId: failing.id, failedExecutionId, datastoreId: store.id });
		},
		{ scope: 'worker' }
	]
});

const canvasNodes = (page: Page) => page.locator('[data-testid="workflow-canvas"] .svelte-flow__node');

async function openEditor(page: Page, goto: (path: string) => Promise<void>, id: string, firstNode: string): Promise<void> {
	await goto(`/app/workflows/${id}`);
	await expect(canvasNodes(page).filter({ hasText: firstNode }).first()).toBeVisible();
}

workspaceTest.describe('product surfaces', () => {
	workspaceTest.beforeEach(async ({ page }) => {
		await pinResponses(page);
	});

	workspaceTest('workflows list', async ({ page, stable }) => {
		await stable.goto('/app/workflows');
		await expect(page.getByRole('link', { name: /Customer support agent/ })).toBeVisible();
		await expect(page).toHaveScreenshot('workflows-list.png');
	});

	workspaceTest('editor with a nine-node agent workflow', async ({ page, stable, workspace }) => {
		await openEditor(page, stable.goto, workspace.agentId, 'Support agent');
		await expect(canvasNodes(page)).toHaveCount(9);
		await expect(page).toHaveScreenshot('editor-agent.png');
	});

	workspaceTest('editor with a sticky-heavy template', async ({ page, stable, workspace }) => {
		await openEditor(page, stable.goto, workspace.templateId, 'Shape lead');
		await expect(page).toHaveScreenshot('editor-stickies.png');
	});

	workspaceTest('inspector open', async ({ page, stable, workspace }) => {
		await openEditor(page, stable.goto, workspace.agentId, 'Support agent');
		await canvasNodes(page).filter({ hasText: 'Is VIP?' }).first().click();
		await expect(page.getByRole('region', { name: 'Is VIP? properties' })).toBeVisible();
		await expect(page).toHaveScreenshot('inspector.png');
	});

	workspaceTest('node picker', async ({ page, stable, workspace }) => {
		await openEditor(page, stable.goto, workspace.agentId, 'Support agent');
		await page.getByRole('button', { name: 'Add step' }).click();
		const picker = page.getByTestId('node-picker');
		await expect(picker.getByRole('option').first()).toBeVisible();
		await expect(page).toHaveScreenshot('node-picker.png');
	});

	workspaceTest('version panel', async ({ page, stable, workspace }) => {
		await openEditor(page, stable.goto, workspace.agentId, 'Support agent');
		await page.getByRole('button', { name: 'History' }).click();
		await expect(page.getByRole('heading', { name: /version/i }).first()).toBeVisible();
		await expect(page).toHaveScreenshot('version-panel.png');
	});

	workspaceTest('chat panel', async ({ page, stable, workspace }) => {
		await openEditor(page, stable.goto, workspace.agentId, 'Support agent');
		await page.getByTestId('workflow-chat-button').click();
		await expect(page.getByTestId('workflow-chat-panel')).toBeVisible();
		await expect(page).toHaveScreenshot('chat-panel.png');
	});

	workspaceTest('executions list', async ({ page, stable }) => {
		await stable.goto('/executions');
		await expect(page.locator('table').getByText('Nightly order sync').first()).toBeVisible();
		await expect(page).toHaveScreenshot('executions-list.png', { mask: [page.locator('[data-visual-id]')] });
	});

	workspaceTest('failed execution replay', async ({ page, stable, workspace }) => {
		await stable.goto(`/executions/${workspace.failedExecutionId}`);
		await expect(page.getByText(/Ledger rejected order 1042/).first()).toBeVisible();
		await expect(page).toHaveScreenshot('execution-failed.png', { mask: [page.locator('[data-visual-id]')] });
	});

	workspaceTest('credentials with the new-credential dialog open', async ({ page, stable }) => {
		await stable.goto('/credentials');
		await expect(page.getByText('CRM API token').first()).toBeVisible();
		await page.getByRole('button', { name: 'New credential' }).first().click();
		await expect(page.getByRole('dialog')).toBeVisible();
		await expect(page).toHaveScreenshot('credentials-dialog.png');
	});

	workspaceTest('data table detail', async ({ page, stable, workspace }) => {
		await stable.goto(`/datastores/${workspace.datastoreId}`);
		await expect(page.getByRole('heading', { name: 'Leads' })).toBeVisible();
		await expect(page.getByText('Batik Lestari')).toBeVisible();
		await expect(page).toHaveScreenshot('datastore-detail.png', { mask: [page.locator('[data-visual-id]')] });
	});

	workspaceTest('settings', async ({ page, stable }) => {
		await stable.goto('/settings');
		await expect(page.getByRole('heading').first()).toBeVisible();
		await expect(page).toHaveScreenshot('settings.png');
	});
});
