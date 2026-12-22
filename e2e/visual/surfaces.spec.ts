import type { Page, Route } from '@playwright/test';

import { addColumn, apiJson, createDatastore, insertRow, saveWorkflowDocument } from '../fixtures/datastore';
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
		// The rewritten body has its own length: the original's length and
		// encoding headers must not travel with it.
		const headers = { ...response.headers() };
		delete headers['content-length'];
		delete headers['content-encoding'];
		await route.fulfill({ status: response.status(), headers, json: pinTimes(body, pinned) });
	});
}

// --- The design budget (FEAT-egm8bf AC3) ---
//
// What the audit's measure.js read off a page, computed in the page: the
// distinct font sizes, weights and corner radii of visible elements, the
// heights of visible controls, the distinct opaque backgrounds, and every
// text element whose colour fails 4.5:1 (3:1 at 18.66px bold / 24px) against
// the first opaque background behind it. Logged per surface, project and
// theme, so a run's output is the budget report.

export interface DesignMetrics {
	fontSizes: string[];
	/** Text under 11px, named so a failure says where it is. */
	smallText: string[];
	/** One example control per height, so an over-budget height says where it is. */
	heightOwners: Record<string, string>;
	/** One example element per radius. */
	radiusOwners: Record<string, string>;
	fontWeights: string[];
	radii: string[];
	controlHeights: number[];
	backgrounds: number;
	contrastFailures: string[];
	/** Icons drawn at a size that is not on the scale for where they are. */
	oddIcons: string[];
}

export async function measureDesign(page: Page): Promise<DesignMetrics> {
	return page.evaluate(() => {
		const parse = (value: string): [number, number, number, number] | null => {
			const match = value.match(/rgba?\(([^)]+)\)/);
			if (!match) return null;
			const parts = match[1].split(/[\s,/]+/).filter(Boolean).map(Number);
			return [parts[0], parts[1], parts[2], parts[3] ?? 1];
		};
		const luminance = ([r, g, b]: number[]) => {
			const lin = (c: number) => {
				const v = c / 255;
				return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
			};
			return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
		};
		const ratio = (a: number[], b: number[]) => {
			const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
			return (hi + 0.05) / (lo + 0.05);
		};
		// A colour space the browser may hand back as oklch() or color(): draw it
		// on a canvas pixel to get sRGB.
		const canvas = document.createElement('canvas');
		canvas.width = canvas.height = 1;
		const context = canvas.getContext('2d', { willReadFrequently: true })!;
		const rgba = (colour: string): [number, number, number, number] | null => {
			const direct = parse(colour);
			if (direct) return direct;
			context.clearRect(0, 0, 1, 1);
			context.fillStyle = '#000';
			context.fillStyle = colour;
			context.fillRect(0, 0, 1, 1);
			const [r, g, b, a] = context.getImageData(0, 0, 1, 1).data;
			return [r, g, b, a / 255];
		};
		const visible = (element: Element) => {
			const rect = element.getBoundingClientRect();
			if (rect.width === 0 || rect.height === 0) return false;
			if (rect.bottom < 0 || rect.right < 0 || rect.top > innerHeight || rect.left > innerWidth) return false;
			const style = getComputedStyle(element);
			return style.visibility !== 'hidden' && style.display !== 'none' && Number(style.opacity) > 0;
		};
		const backdrop = (element: Element): [number, number, number] => {
			let colour: [number, number, number] = [255, 255, 255];
			const stack: [number, number, number, number][] = [];
			for (let node: Element | null = element; node; node = node.parentElement) {
				const bg = rgba(getComputedStyle(node).backgroundColor);
				if (bg && bg[3] > 0) {
					stack.push(bg);
					if (bg[3] >= 1) break;
				}
			}
			for (const [r, g, b, a] of stack.reverse()) {
				colour = [colour[0] * (1 - a) + r * a, colour[1] * (1 - a) + g * a, colour[2] * (1 - a) + b * a];
			}
			return colour;
		};
		const sizes = new Set<string>();
		const weights = new Set<string>();
		const radii = new Set<string>();
		const heights = new Set<number>();
		const backgrounds = new Set<string>();
		const failures: string[] = [];
		const small: string[] = [];
		const owners: Record<string, string> = {};
		const radiusOwners: Record<string, string> = {};
		for (const element of Array.from(document.body.querySelectorAll('*'))) {
			if (!visible(element) || element.closest('svg')) continue;
			const style = getComputedStyle(element);
			const bg = rgba(style.backgroundColor);
			// A sticky note's fill is the author's colour choice, content rather
			// than chrome, so it does not count against the page's backgrounds.
			if (bg && bg[3] >= 1 && !element.closest('[data-testid="sticky-note"]')) backgrounds.add(bg.slice(0, 3).join(','));
			// A radius counts when it shapes a box: not a fully rounded end
			// (pills, circles, the trigger tile's half-pill), and not a mark
			// under 12px (ports, dots, badges' run counters).
			const radius = parseFloat(style.borderTopLeftRadius);
			if (radius > 0) {
				const box = element.getBoundingClientRect();
				const side = Math.min(box.width, box.height);
				if (side >= 12 && radius < side / 2 - 0.5) {
					radii.add(style.borderTopLeftRadius);
					if (!(style.borderTopLeftRadius in radiusOwners)) radiusOwners[style.borderTopLeftRadius] = `${element.tagName.toLowerCase()}.${(element.getAttribute('class') ?? '').split(/\s+/).slice(0, 5).join('.')}`;
				}
			}
			// A control is a field, a select, a tab, or a button drawn as a
			// control (with its own fill or border). Switches and checkboxes
			// are not controls of this kind, list rows are rows, and anything
			// on the canvas is scaled by the zoom.
			const filled = (style: CSSStyleDeclaration) => {
				const bgc = rgba(style.backgroundColor);
				const border = parseFloat(style.borderTopWidth) > 0 ? rgba(style.borderTopColor) : null;
				return (bgc !== null && bgc[3] > 0) || (border !== null && border[3] > 0);
			};
			// An input with neither fill nor border is an inline title edit
			// (the inspector's node name), which reads as text, not a field.
			const isControl =
				element.matches('[role="combobox"], [role="tab"]') ||
				(element.matches('input:not([type=checkbox]):not([type=radio]), select') && filled(style)) ||
				(element.matches('button, [role="button"]') && !element.matches('[role="switch"], [role="checkbox"], [role="option"]') && filled(style));
			const height = element.getBoundingClientRect().height;
			if (isControl && height < 40 && !element.closest('.svelte-flow__viewport, .svelte-flow__edgelabel-renderer')) {
				const h = Math.round(element.getBoundingClientRect().height);
				heights.add(h);
				if (!(h in owners)) owners[h] = `${element.tagName.toLowerCase()}[${element.getAttribute('aria-label') ?? element.getAttribute('data-testid') ?? (element.textContent ?? '').trim().slice(0, 20)}].${(element.getAttribute('class') ?? '').split(/\s+/).slice(0, 5).join('.')}`;
			}
			const ownText = Array.from(element.childNodes).some((child) => child.nodeType === Node.TEXT_NODE && (child.textContent ?? '').trim() !== '');
			if (!ownText) continue;
			sizes.add(style.fontSize);
			if (parseFloat(style.fontSize) < 11 && small.length < 8) {
				const cls = (element.getAttribute('class') ?? '').split(/\s+/).slice(0, 4).join('.');
				small.push(`${element.tagName.toLowerCase()}.${cls} "${(element.textContent ?? '').trim().slice(0, 24)}" ${style.fontSize}`);
			}
			weights.add(style.fontWeight);
			const fg = rgba(style.color);
			if (!fg || fg[3] === 0) continue;
			const under = backdrop(element);
			const text: [number, number, number] = [under[0] * (1 - fg[3]) + fg[0] * fg[3], under[1] * (1 - fg[3]) + fg[1] * fg[3], under[2] * (1 - fg[3]) + fg[2] * fg[3]];
			const px = parseFloat(style.fontSize);
			const large = px >= 24 || (px >= 18.66 && Number(style.fontWeight) >= 700);
			const value = ratio(text, under);
			if (value < (large ? 3 : 4.5) && !element.closest('[aria-disabled="true"], :disabled, [data-disabled]')) {
				const label = (element.textContent ?? '').trim().slice(0, 40);
				failures.push(`${element.tagName.toLowerCase()} "${label}" ${value.toFixed(2)}:1`);
			}
		}
		// Layout sizes, not painted ones: the canvas scales its tiles with the zoom.
		const oddIcons: string[] = [];
		for (const icon of Array.from(document.body.querySelectorAll('svg.lucide, [data-brand-mark]'))) {
			if (!visible(icon)) continue;
			const scale = icon.closest('.kf-node-tile') ? [20, 24, 32] : icon.matches('[data-brand-mark]') ? [16, 20, 24] : [14, 16, 20];
			const style = getComputedStyle(icon);
			const [width, height] = [Math.round(parseFloat(style.width)), Math.round(parseFloat(style.height))];
			if (width !== height || !scale.includes(width)) oddIcons.push(`${icon.getAttribute('data-brand-mark') ?? icon.getAttribute('class')} ${width}×${height} px, not ${scale.join('/')}`);
		}
		const sorted = (values: Iterable<string>) => [...values].sort((a, b) => parseFloat(a) - parseFloat(b));
		return {
			fontSizes: sorted(sizes),
			smallText: small,
			heightOwners: owners,
			radiusOwners,
			fontWeights: sorted(weights),
			radii: sorted(radii),
			controlHeights: [...heights].sort((a, b) => a - b),
			backgrounds: backgrounds.size,
			contrastFailures: failures,
			oddIcons
		};
	});
}

/**
 * Logs the surface's design metrics and holds the budgets the UI already
 * meets (FEAT-egm8bf AC3, FEAT-pqnxx4 AC1, FEAT-6m295t AC1): no text under
 * 4.5:1 (3:1 large), at most six font sizes and none under 11px, at most
 * three weights, at most four box radii, at most three control heights on
 * the 24/28/32 steps, and at most twelve backgrounds on editor pages (a
 * sticky note's fill is content, not chrome, and is not counted). An icon is
 * 14, 16 or 20 px, a logo 16, 20 or 24, and a node's picture on its tile 20,
 * 24 or 32 (FEAT-38je8w AC1 and AC2, icon-size-lint.test.ts).
 */
async function report(page: Page, surface: string, testInfo: { project: { name: string } }): Promise<void> {
	const metrics = await measureDesign(page);
	console.log(`DESIGN-BUDGET ${JSON.stringify({ surface, project: testInfo.project.name, ...metrics })}`);
	const where = `${surface} (${testInfo.project.name})`;
	expect.soft(metrics.contrastFailures, `${where}: text under its contrast minimum`).toEqual([]);
	expect.soft(metrics.oddIcons, `${where}: icons off the scale`).toEqual([]);
	expect.soft(metrics.fontSizes.length, `${where}: font sizes ${metrics.fontSizes.join(', ')}`).toBeLessThanOrEqual(6);
	expect.soft(Math.min(...metrics.fontSizes.map(parseFloat)), `${where}: text under 11px: ${metrics.smallText.join('; ')}`).toBeGreaterThanOrEqual(11);
	expect.soft(metrics.fontWeights.length, `${where}: font weights ${metrics.fontWeights.join(', ')}`).toBeLessThanOrEqual(3);
	// FEAT-egm8bf AC3: at most twelve distinct backgrounds on an editor page.
	if (surface.startsWith('editor') || ['inspector', 'node-picker', 'version-panel', 'chat-panel'].includes(surface)) {
		expect.soft(metrics.backgrounds, `${where}: distinct background colours`).toBeLessThanOrEqual(12);
	}
	// FEAT-egm8bf AC3: at most four radii that shape a box.
	const radiusList = Object.entries(metrics.radiusOwners).map(([radius, owner]) => `${radius} ${owner}`).join('; ');
	expect.soft(metrics.radii.length, `${where}: radii ${radiusList}`).toBeLessThanOrEqual(4);
	// FEAT-egm8bf AC3 / FEAT-kpn0m3 AC5: at most three control heights, all on the 24/28/32 steps.
	const owners = Object.entries(metrics.heightOwners).map(([h, owner]) => `${h}px ${owner}`).join('; ');
	expect.soft(metrics.controlHeights.length, `${where}: control heights ${owners}`).toBeLessThanOrEqual(3);
	expect.soft(metrics.controlHeights.filter((h) => ![24, 28, 32].includes(h)), `${where}: control heights off the 24/28/32 steps: ${owners}`).toEqual([]);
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

// The shape of an imported template, written here because n8n's own templates
// may not be committed (FEAT-xj5tv6 AC4): setup notes in stickies of every
// colour, around and behind a short flow. One note is longer than its box and
// mixes headings, lists, bold, code, links, an image and a linked image; one
// lies behind three nodes, whose labels are read on its fill.
const SETUP_NOTE = [
	'## Setup',
	'![Overview of the flow](https://example.com/overview.png)',
	'1. Add your **CRM credential** in Settings',
	'2. Point the webhook at your form, and send `email` and `company`',
	'3. Read the [field guide](https://example.com/fields)',
	'',
	'[![Watch the walkthrough](https://example.com/play.png)](https://example.com/video)',
	'',
	'### Before you go live',
	'- Use a test list first: every lead is written to the CRM.',
	'- Keep the score threshold in one place, the **Score over 70?** step.',
	'- Turn on retries for the CRM step; it rate-limits after 100 calls a minute.',
	'- Leads without a company domain are skipped, not failed.'
].join('\n');
const sticky = (id: string, x: number, y: number, color: number, content: string, width = 300, height = 200) =>
	node(id, `Sticky ${id}`, 'kilasflow.stickyNote', x, y, { content, color, width, height });
const TEMPLATE = {
	schemaVersion: 1,
	name: 'Lead enrichment template',
	nodes: [
		sticky('s1', -40, -260, 1, SETUP_NOTE),
		sticky('s2', 300, -260, 2, '## How it works\nEach lead is enriched, scored and filed.'),
		sticky('s3', 640, -260, 3, '## Scoring\nScores above 70 go to sales.'),
		sticky('s4', 980, -260, 4, '### Need help?\nRead the docs.', 240, 160),
		sticky('s5', 260, -40, 5, '## Qualify the lead\nShapes the form fields, then scores them.', 780, 260),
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
			await apiJson(base, 'POST', '/api-keys', { label: 'Storefront backend' }, 201);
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
		// Auto: a surface that only lists (workflows, executions, credentials)
		// takes no id from the workspace, yet needs it seeded before it loads.
		{ scope: 'worker', auto: true }
	]
});

const canvasNodes = (page: Page) => page.locator('[data-testid="workflow-canvas"] .svelte-flow__node');

/** Ids differ per seed: an execution id is masked wherever a surface prints one. */
// Ids the server mints per run: executions and data tables.
const volatile = (page: Page) => [page.getByText(/exec_[0-9a-f]{8}-/), page.getByText(/datastore_[0-9a-f]{8}-/)];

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
		const row = page.getByText('Customer support agent').first();
		await expect(row).toBeVisible();
		await report(page, 'workflows-list', workspaceTest.info());
		await expect(page).toHaveScreenshot('workflows-list.png', { mask: volatile(page) });
	});

	workspaceTest('editor with a nine-node agent workflow', async ({ page, stable, workspace }) => {
		await openEditor(page, stable.goto, workspace.agentId, 'Support agent');
		await expect(canvasNodes(page)).toHaveCount(9);
		await report(page, 'editor-agent', workspaceTest.info());
		await expect(page).toHaveScreenshot('editor-agent.png', { mask: volatile(page) });
	});

	workspaceTest('editor with a sticky-heavy template', async ({ page, stable, workspace }) => {
		await openEditor(page, stable.goto, workspace.templateId, 'Shape lead');
		// The traits the fixture stands for, so an edit cannot lose one unseen.
		const setup = page.locator('.svelte-flow__node[data-id="s1"]').getByTestId('sticky-note');
		expect(await setup.evaluate((note) => note.scrollHeight - note.clientHeight), 'a note longer than its box').toBeGreaterThan(0);
		await expect(setup.getByTitle('Overview of the flow')).toHaveCount(1);
		await expect(setup.getByRole('link')).toHaveText(['field guide', 'Watch the walkthrough']);
		const behind = (await page.locator('.svelte-flow__node[data-id="s5"]').boundingBox())!;
		for (const id of ['shape', 'score', 'note']) {
			const tile = (await page.locator(`.svelte-flow__node[data-id="${id}"]`).boundingBox())!;
			expect(tile.x >= behind.x && tile.y >= behind.y && tile.x + tile.width <= behind.x + behind.width && tile.y + tile.height <= behind.y + behind.height, `${id} lies on the note behind it`).toBe(true);
		}
		await report(page, 'editor-stickies', workspaceTest.info());
		await expect(page).toHaveScreenshot('editor-stickies.png', { mask: volatile(page) });
	});

	workspaceTest('inspector open', async ({ page, stable, workspace }) => {
		await openEditor(page, stable.goto, workspace.agentId, 'Support agent');
		await canvasNodes(page).filter({ hasText: 'Is VIP?' }).first().click();
		await expect(page.getByRole('region', { name: 'Is VIP? properties' })).toBeVisible();
		await report(page, 'inspector', workspaceTest.info());
		await expect(page).toHaveScreenshot('inspector.png', { mask: volatile(page) });
	});

	workspaceTest('node picker', async ({ page, stable, workspace }) => {
		await openEditor(page, stable.goto, workspace.agentId, 'Support agent');
		await page.getByRole('button', { name: 'Add step' }).click();
		const picker = page.getByTestId('node-picker');
		await expect(picker.getByRole('option').first()).toBeVisible();
		// The full catalogue grows with every new node, so the baseline would
		// move for reasons that are not the picker's look. A narrow search
		// keeps one stable row, and the count footer is masked.
		await picker.locator('#node-picker-search').fill('Wikipedia');
		await expect(picker.getByRole('option')).toHaveCount(1);
		await report(page, 'node-picker', workspaceTest.info());
		await expect(page).toHaveScreenshot('node-picker.png', { mask: [...volatile(page), picker.getByText(/ of \d+ nodes/)] });
	});

	// Its own workflow, gone again before the next surface lists them.
	workspaceTest('coding agent node', async ({ page, stable, server }) => {
		const base = server.baseURL;
		const workflow = await createWorkflow(base, {
			schemaVersion: 1,
			name: 'Fix the cart',
			nodes: [
				node('manual', 'Manual Trigger', 'kilasflow.manual', 0, 0),
				node('fix', 'Fix the cart', 'kilasflow.codingAgent', 280, 0, {
					prompt: 'The cart total is wrong when a line has a discount. Fix it and run the tests.',
					folder: 'shop',
					permission: 'commands',
					commands: 'npm test'
				})
			],
			connections: [main('a1', 'manual', 'fix')],
			settings: {}
		});
		try {
			await openEditor(page, stable.goto, workflow.id, 'Fix the cart');
			await canvasNodes(page).filter({ hasText: 'Fix the cart' }).first().click();
			await expect(page.getByRole('region', { name: 'Fix the cart properties' })).toBeVisible();
			await report(page, 'coding-agent', workspaceTest.info());
			await expect(page).toHaveScreenshot('coding-agent.png', { mask: volatile(page) });
		} finally {
			await apiJson(base, 'DELETE', `/workflows/${workflow.id}`, undefined, 204);
		}
	});

	workspaceTest('version panel', async ({ page, stable, workspace }) => {
		await openEditor(page, stable.goto, workspace.agentId, 'Support agent');
		await page.getByRole('button', { name: 'History' }).click();
		await expect(page.getByRole('heading', { name: /version/i }).first()).toBeVisible();
		await report(page, 'version-panel', workspaceTest.info());
		await expect(page).toHaveScreenshot('version-panel.png', { mask: volatile(page) });
	});

	workspaceTest('chat panel', async ({ page, stable, workspace }) => {
		await openEditor(page, stable.goto, workspace.agentId, 'Support agent');
		await page.getByTestId('workflow-chat-button').click();
		await expect(page.getByTestId('workflow-chat-panel')).toBeVisible();
		await report(page, 'chat-panel', workspaceTest.info());
		await expect(page).toHaveScreenshot('chat-panel.png', { mask: volatile(page) });
	});

	workspaceTest('executions list', async ({ page, stable }) => {
		await stable.goto('/executions');
		await expect(page.locator('table').getByText('Nightly order sync').first()).toBeVisible();
		await report(page, 'executions-list', workspaceTest.info());
		await expect(page).toHaveScreenshot('executions-list.png', { mask: volatile(page) });
	});

	workspaceTest('failed execution replay', async ({ page, stable, workspace }) => {
		await stable.goto(`/executions/${workspace.failedExecutionId}`);
		await expect(page.getByText(/Ledger rejected order 1042/).first()).toBeVisible();
		await report(page, 'execution-failed', workspaceTest.info());
		await expect(page).toHaveScreenshot('execution-failed.png', { mask: volatile(page) });
	});

	workspaceTest('credentials with the new-credential dialog open', async ({ page, stable }) => {
		await stable.goto('/credentials');
		await expect(page.getByText('CRM API token').first()).toBeVisible();
		await page.getByRole('button', { name: 'New credential' }).first().click();
		await expect(page.getByRole('dialog')).toBeVisible();
		await report(page, 'credentials-dialog', workspaceTest.info());
		await expect(page).toHaveScreenshot('credentials-dialog.png', { mask: volatile(page) });
	});

	// The lists of FEAT-f3hx3a whose rows no other surface shows: the
	// credentials surface above has a dialog over its rows.
	workspaceTest('credentials list', async ({ page, stable }) => {
		await stable.goto('/credentials');
		await expect(page.getByText('CRM API token').first()).toBeVisible();
		await report(page, 'credentials-list', workspaceTest.info());
		await expect(page).toHaveScreenshot('credentials-list.png', { mask: volatile(page) });
	});

	workspaceTest('data tables list', async ({ page, stable }) => {
		await stable.goto('/datastores');
		await expect(page.getByRole('link', { name: 'Leads' })).toBeVisible();
		await report(page, 'datastores-list', workspaceTest.info());
		await expect(page).toHaveScreenshot('datastores-list.png', { mask: volatile(page) });
	});

	workspaceTest('data table detail', async ({ page, stable, workspace }) => {
		await stable.goto(`/datastores/${workspace.datastoreId}`);
		await expect(page.getByRole('heading', { name: 'Leads' })).toBeVisible();
		await expect(page.getByText('Batik Lestari')).toBeVisible();
		await report(page, 'datastore-detail', workspaceTest.info());
		await expect(page).toHaveScreenshot('datastore-detail.png', { mask: volatile(page) });
	});

	workspaceTest('settings', async ({ page, stable }) => {
		await stable.goto('/settings');
		await expect(page.getByText('Storefront backend')).toBeVisible();
		await report(page, 'settings', workspaceTest.info());
		// A key's prefix is random.
		await expect(page).toHaveScreenshot('settings.png', { mask: [...volatile(page), page.getByText(/^[0-9a-f]{12}$/)] });
	});
});
