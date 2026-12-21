import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// DIAGNOSTIC ONLY (branch diag/inspector-reveal, never merged).
const CANVAS = '[data-testid="workflow-canvas"]';

function largeWorkflow(count: number): Record<string, unknown> {
	const COLUMNS = 20;
	const nodes = Array.from({ length: count }, (_, index) => ({
		id: `n${index}`,
		name: index === 0 ? 'Manual Trigger' : `Step ${index}`,
		type: index === 0 ? 'kilasflow.manual' : 'kilasflow.noOp',
		typeVersion: 1,
		position: { x: 200 * (index % COLUMNS), y: 140 * Math.floor(index / COLUMNS) },
		parameters: {}
	}));
	const connections = nodes.slice(1).map((node, index) => ({
		id: `c${index}`,
		kind: 'main',
		source: { nodeId: nodes[index].id, port: 'main' },
		target: { nodeId: node.id, port: 'main' }
	}));
	return { schemaVersion: 1, name: `E2E Diag ${count} nodes`, nodes, connections, settings: {} };
}

async function settle(page: Page): Promise<void> {
	let last = '';
	await expect
		.poll(
			async () => {
				const now = await page.locator(`${CANVAS} .svelte-flow__viewport`).evaluate((el) => getComputedStyle(el).transform);
				const same = now === last;
				last = now;
				return same;
			},
			{ intervals: [150] }
		)
		.toBe(true);
}

async function sample(page: Page): Promise<void> {
	await page.evaluate(() => {
		const state = { frames: [] as number[], pressedAt: null as number | null, running: true, loaf: [] as string[] };
		(window as unknown as { __d: typeof state }).__d = state;
		document.addEventListener('pointerdown', () => (state.pressedAt ??= performance.now()), { capture: true, once: true });
		const loop = (time: number) => {
			state.frames.push(time);
			if (state.running) requestAnimationFrame(loop);
		};
		requestAnimationFrame(loop);
		try {
			new PerformanceObserver((list) => {
				for (const e of list.getEntries() as unknown as Array<{ duration: number; renderStart: number; styleAndLayoutStart: number; startTime: number; scripts: Array<{ duration: number; invoker: string; sourceFunctionName: string; forcedStyleAndLayoutDuration: number }> }>) {
					const end = e.startTime + e.duration;
					const render = e.renderStart ? (e.styleAndLayoutStart || end) - e.renderStart : 0;
					const layout = e.styleAndLayoutStart ? end - e.styleAndLayoutStart : 0;
					const scripts = e.scripts
						.slice()
						.sort((a, b) => b.duration - a.duration)
						.slice(0, 3)
						.map((s) => `${Math.round(s.duration)}ms ${s.invoker} ${s.sourceFunctionName || '?'} fsl=${Math.round(s.forcedStyleAndLayoutDuration)}`)
						.join(' | ');
					state.loaf.push(`${Math.round(e.duration)}ms r=${Math.round(render)} l=${Math.round(layout)} :: ${scripts}`);
				}
			}).observe({ type: 'long-animation-frame', buffered: false });
		} catch {
			/* none */
		}
	});
}

async function measure(page: Page, span: number): Promise<string> {
	await page.waitForTimeout(span);
	return page.evaluate((span) => {
		const s = (window as unknown as { __d: { frames: number[]; pressedAt: number | null; running: boolean; loaf: string[] } }).__d;
		s.running = false;
		const from = s.pressedAt ?? s.frames[0];
		let long = 0;
		let counted = 0;
		const deltas: number[] = [];
		for (let i = 1; i < s.frames.length; i += 1) {
			if (s.frames[i] < from || s.frames[i] > from + span) continue;
			counted += 1;
			const d = s.frames[i] - s.frames[i - 1];
			if (d > 33.4) long += 1;
			if (d > 20) deltas.push(Math.round(d));
		}
		return `${long} of ${counted}; deltas>20 ${deltas.join(',')}\n  ${s.loaf.join('\n  ')}`;
	}, span);
}

async function open(page: Page, baseURL: string, flags: Record<string, string>): Promise<void> {
	await page.addInitScript((flags) => {
		for (const [k, v] of Object.entries(flags)) localStorage.setItem(k, v);
	}, flags);
	const workflow = await createWorkflow(baseURL, largeWorkflow(300));
	await page.goto(`${baseURL}/app/workflows/${workflow.id}`);
	await expect(page.locator(`${CANVAS} .svelte-flow__node`).first()).toBeVisible();
	await settle(page);
	await page.waitForTimeout(500);
}

const SPAN = 680;
const variants: Array<[string, Record<string, string>]> = [
	['baseline', {}],
	['instant', { 'kf-diag-reveal': 'instant' }],
	['after', { 'kf-diag-reveal': 'after' }],
	['allvisible', { 'kf-diag-allvisible': '1' }],
	['allvisible+instant', { 'kf-diag-allvisible': '1', 'kf-diag-reveal': 'instant' }]
];

for (const [name, flags] of variants) {
	test(`diag ${name}: cold pan+open n99`, async ({ page, server }) => {
		test.slow();
		await open(page, server.baseURL, flags);
		await sample(page);
		await page.locator(`${CANVAS} .svelte-flow__node[data-id="n99"]`).click();
		await expect(page.getByRole('region', { name: 'Step 99 properties' })).toBeVisible();
		console.log(`[diag] ${name} cold-pan: ${await measure(page, SPAN)}`);
	});
}

test('diag baseline: cold open n0 without pan', async ({ page, server }) => {
	test.slow();
	await open(page, server.baseURL, {});
	await sample(page);
	await page.locator(`${CANVAS} .svelte-flow__node[data-id="n0"]`).click();
	await expect(page.getByRole('region', { name: 'Manual Trigger properties' })).toBeVisible();
	console.log(`[diag] baseline cold-nopan: ${await measure(page, SPAN)}`);
});

test('diag baseline: warm pan+open n99', async ({ page, server }) => {
	test.slow();
	await open(page, server.baseURL, {});
	await page.locator(`${CANVAS} .svelte-flow__node[data-id="n0"]`).click();
	await expect(page.getByRole('region', { name: 'Manual Trigger properties' })).toBeVisible();
	await page.locator(`${CANVAS} .svelte-flow__pane`).click({ position: { x: 20, y: 20 } });
	await expect(page.getByRole('region', { name: 'Manual Trigger properties' })).toHaveCount(0);
	await page.waitForTimeout(600);
	await settle(page);
	await sample(page);
	await page.locator(`${CANVAS} .svelte-flow__node[data-id="n99"]`).click();
	await expect(page.getByRole('region', { name: 'Step 99 properties' })).toBeVisible();
	console.log(`[diag] baseline warm-pan: ${await measure(page, SPAN)}`);
});
