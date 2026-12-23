import type { Page, Route } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow, manualWorkflowDocument, runWorkflow, waitForExecution } from '../helpers/seed';

// FEAT-zhdxc4 AC4: the editor and an execution's detail load behind
// skeletons drawn from the --kf-skeleton and --kf-shimmer tokens, not a line
// of text, and the swap from skeleton to content shifts the layout by no more
// than 0.01 (cumulative layout shift, from navigation until the content is
// in). Under prefers-reduced-motion the skeleton's sheen does not run.
//
// The API answer the page waits on is held back, so the skeleton is on screen
// long enough to be seen and read. The unit half (the boxes match the loaded
// layout's classes) is web/src/lib/components/**/…-skeleton.test.ts.

const CANVAS = '[data-testid="workflow-canvas"]';
const EDITOR_SKELETON = '[data-testid="editor-skeleton"]';
const DETAIL_SKELETON = '[data-testid="execution-detail-skeleton"]';
/** How long the held-back answer waits. */
const HOLD_MS = 1500;
const CLS_BUDGET = 0.01;

/**
 * Sums every layout shift not caused by input, from the first script on the
 * next document onward (buffered, so shifts before the observer runs count
 * too). Read it with `layoutShift`.
 */
async function recordLayoutShift(page: Page): Promise<void> {
	await page.addInitScript(() => {
		const state = { total: 0, entries: [] as Array<{ value: number; sources: string[] }> };
		(window as unknown as { __kfShift: typeof state }).__kfShift = state;
		new PerformanceObserver((list) => {
			for (const entry of list.getEntries() as Array<PerformanceEntry & { value: number; hadRecentInput: boolean; sources?: Array<{ node?: Node | null }> }>) {
				if (entry.hadRecentInput) continue;
				state.total += entry.value;
				state.entries.push({
					value: entry.value,
					sources: (entry.sources ?? []).map((source) => {
						const node = source.node;
						if (!(node instanceof Element)) return node?.nodeName ?? '?';
						return `${node.tagName.toLowerCase()}${node.getAttribute('data-testid') ? `[${node.getAttribute('data-testid')}]` : ''}.${[...node.classList].slice(0, 4).join('.')}`;
					})
				});
			}
		}).observe({ type: 'layout-shift', buffered: true });
	});
}

function layoutShift(page: Page): Promise<{ total: number; entries: Array<{ value: number; sources: string[] }> }> {
	return page.evaluate(() => {
		const state = (window as unknown as { __kfShift: { total: number; entries: Array<{ value: number; sources: string[] }> } }).__kfShift;
		return { total: state.total, entries: state.entries.slice() };
	});
}

/** Holds back every GET whose path is exactly `path` for HOLD_MS, then lets it through. */
async function holdBack(page: Page, path: string): Promise<void> {
	await page.route(
		(url) => url.pathname === path,
		async (route: Route) => {
			if (route.request().method() !== 'GET') return route.continue();
			await new Promise((resolve) => setTimeout(resolve, HOLD_MS));
			await route.continue();
		}
	);
}

/** The CSS animations running anywhere under `selector`, by name and duration. */
function animationsUnder(page: Page, selector: string): Promise<Array<{ name: string; duration: number }>> {
	return page.evaluate((selector) => {
		const root = document.querySelector(selector);
		if (!root) throw new Error(`${selector} is not on the page`);
		return root
			.getAnimations({ subtree: true })
			.filter((animation) => animation.playState === 'running')
			.map((animation) => ({ name: (animation as CSSAnimation).animationName ?? '', duration: Number(animation.effect?.getTiming().duration) }));
	}, selector);
}

function token(page: Page, name: string): Promise<string> {
	return page.evaluate((property) => getComputedStyle(document.documentElement).getPropertyValue(property).trim(), name);
}

function ms(value: string): number {
	const match = /^(\d*\.?\d+)(ms|s)$/.exec(value.trim());
	if (!match) throw new Error(`not a CSS time: ${JSON.stringify(value)}`);
	return Number(match[1]) * (match[2] === 's' ? 1000 : 1);
}

async function seedWorkflow(baseURL: string): Promise<string> {
	const workflow = await createWorkflow(baseURL, {
		schemaVersion: 1,
		name: 'E2E Skeletons',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'wait', name: 'Wait', type: 'kilasflow.wait', typeVersion: 1, position: { x: 240, y: 0 } }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'wait', port: 'main' } }],
		settings: {}
	});
	return workflow.id;
}

async function seedExecution(baseURL: string): Promise<string> {
	const workflow = await createWorkflow(baseURL, manualWorkflowDocument('E2E Skeleton Run'));
	const executionId = await runWorkflow(baseURL, workflow.id);
	await waitForExecution(baseURL, executionId);
	return executionId;
}

/** Lets anything that settles after the content (the canvas's fit, late fonts) land, so its shifts are counted. */
async function settle(page: Page): Promise<void> {
	await page.evaluate(() => new Promise<void>((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))));
	await page.waitForTimeout(500);
}

test.describe('with motion', () => {
	test.beforeEach(async ({ page }) => {
		await page.emulateMedia({ reducedMotion: 'no-preference' });
	});

	test('the editor loads behind a skeleton of itself, and the editor lands without shifting the layout', async ({ page, server }) => {
		const id = await seedWorkflow(server.baseURL);
		await recordLayoutShift(page);
		await holdBack(page, `/api/v1/workflows/${id}`);
		await page.goto(`${server.baseURL}/app/workflows/${id}`);

		const skeleton = page.locator(EDITOR_SKELETON);
		await expect(skeleton).toBeVisible();
		await expect(skeleton).toHaveAttribute('aria-busy', 'true');
		// The loading sentence is for screen readers only; nothing reads "Loading…" on screen.
		await expect(page.getByRole('status').filter({ hasText: 'Loading workflow editor…' })).toHaveClass(/sr-only/);
		// The sheen runs, on --kf-shimmer.
		const shimmer = ms(await token(page, '--kf-shimmer'));
		const running = await animationsUnder(page, EDITOR_SKELETON);
		expect(running.length).toBeGreaterThan(0);
		for (const animation of running) expect(animation).toEqual({ name: 'kf-shimmer', duration: shimmer });

		// The skeleton's toolbar row and canvas sit where the editor's will.
		const skeletonCanvas = (await page.getByTestId('editor-skeleton-canvas').boundingBox())!;

		await expect(page.locator(`${CANVAS} .svelte-flow__node`).first()).toBeVisible();
		await expect(skeleton).toHaveCount(0);
		await settle(page);
		const canvas = (await page.locator(CANVAS).boundingBox())!;
		expect(Math.abs(canvas.y - skeletonCanvas.y), 'the canvas starts where the skeleton canvas started').toBeLessThanOrEqual(1);
		expect(Math.abs(canvas.height - skeletonCanvas.height), 'and is as tall').toBeLessThanOrEqual(1);
		expect(Math.abs(canvas.width - skeletonCanvas.width), 'and as wide: no inspector column opened').toBeLessThanOrEqual(1);

		const shift = await layoutShift(page);
		testInfo().annotations.push({ type: 'cls', description: `editor: ${shift.total.toFixed(4)} ${JSON.stringify(shift.entries)}` });
		expect(shift.total, JSON.stringify(shift.entries)).toBeLessThanOrEqual(CLS_BUDGET);
	});

	test('an execution loads behind a skeleton of its detail, and the detail lands without shifting the layout', async ({ page, server }) => {
		const id = await seedExecution(server.baseURL);
		await recordLayoutShift(page);
		await holdBack(page, `/api/v1/executions/${id}`);
		await page.goto(`${server.baseURL}/executions/${id}`);

		const skeleton = page.locator(DETAIL_SKELETON);
		await expect(skeleton).toBeVisible();
		await expect(skeleton).toHaveAttribute('aria-busy', 'true');
		await expect(page.getByRole('status').filter({ hasText: 'Loading execution…' })).toHaveClass(/sr-only/);
		const running = await animationsUnder(page, DETAIL_SKELETON);
		expect(running.length).toBeGreaterThan(0);
		for (const animation of running) expect(animation.name).toBe('kf-shimmer');
		const skeletonTop = (await skeleton.boundingBox())!.y;

		const detail = page.getByTestId('execution-detail');
		await expect(detail.getByRole('heading', { level: 1, name: 'E2E Skeleton Run' })).toBeVisible();
		await expect(detail.locator('.svelte-flow__node').first()).toBeVisible();
		await expect(skeleton).toHaveCount(0);
		await expect(page.getByTestId('execution-graph-skeleton')).toHaveCount(0);
		await settle(page);
		expect(Math.abs((await detail.boundingBox())!.y - skeletonTop), 'the detail starts where its skeleton started').toBeLessThanOrEqual(1);

		const shift = await layoutShift(page);
		testInfo().annotations.push({ type: 'cls', description: `execution detail: ${shift.total.toFixed(4)} ${JSON.stringify(shift.entries)}` });
		expect(shift.total, JSON.stringify(shift.entries)).toBeLessThanOrEqual(CLS_BUDGET);
	});

	test('an execution’s graph loads behind a canvas skeleton', async ({ page, server }) => {
		const id = await seedExecution(server.baseURL);
		await recordLayoutShift(page);
		await holdBack(page, `/api/v1/executions/${id}/document`);
		await page.goto(`${server.baseURL}/executions/${id}`);

		const graph = page.getByTestId('execution-graph-skeleton');
		await expect(graph).toBeVisible();
		await expect(graph).toHaveAttribute('aria-busy', 'true');
		const box = (await graph.boundingBox())!;
		const detail = page.getByTestId('execution-detail');
		await expect(detail.locator('.svelte-flow__node').first()).toBeVisible();
		await expect(graph).toHaveCount(0);
		await settle(page);
		const flow = (await page.getByTestId('execution-canvas').boundingBox())!;
		expect(Math.abs(flow.y - box.y)).toBeLessThanOrEqual(1);
		expect(Math.abs(flow.height - box.height)).toBeLessThanOrEqual(1);

		const shift = await layoutShift(page);
		expect(shift.total, JSON.stringify(shift.entries)).toBeLessThanOrEqual(CLS_BUDGET);
	});

	for (const { live, width } of [
		{ live: false, width: 'its default width' },
		{ live: true, width: 'its default width' },
		{ live: false, width: 'its widest' }
	]) {
		test(`a ${live ? 'live' : 'saved'} webhook’s address loads behind a skeleton, and lands without moving the fields under it, the inspector at ${width}`, async ({ page, server }) => {
			const workflow = await createWorkflow(server.baseURL, {
				schemaVersion: 1,
				name: 'E2E Skeleton Webhook',
				nodes: [{ id: 'hook', name: 'Webhook', type: 'kilasflow.webhook', typeVersion: 1, position: { x: 0, y: 0 }, parameters: { path: 'skeleton', httpMethod: 'POST' } }],
				connections: [],
				settings: {}
			});
			if (live) {
				const activated = await fetch(`${server.baseURL}/api/v1/workflows/${workflow.id}/activate`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: '{}' });
				expect(activated.ok, `activate: ${activated.status}`).toBe(true);
			}
			if (width === 'its widest') await page.addInitScript(() => localStorage.setItem('kilasflow.rail.width', '560'));
			await recordLayoutShift(page);
			await holdBack(page, `/api/v1/workflows/${workflow.id}/webhooks`);
			await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
			await page.locator(`${CANVAS} .svelte-flow__node[data-id="hook"]`).click();

			const panel = page.getByRole('region', { name: 'Webhook properties' });
			const card = panel.getByTestId('webhook-address');
			const skeleton = panel.getByTestId('webhook-address-skeleton');
			await expect(skeleton).toBeAttached();
			await expect(card.getByRole('status')).toHaveClass(/sr-only/);
			const shimmer = ms(await token(page, '--kf-shimmer'));
			const running = await animationsUnder(page, '[data-testid="webhook-address"]');
			expect(running.length).toBeGreaterThan(0);
			for (const animation of running) expect(animation).toEqual({ name: 'kf-shimmer', duration: shimmer });
			// The panel's own entrance is over before anything is measured, and
			// the answer is still held back.
			await expect.poll(() => page.locator('[data-testid="node-inspector"]').evaluate((element) => element.getAnimations().length)).toBe(0);
			const before = (await card.boundingBox())!;
			await expect(skeleton, 'the address was still loading when its placeholder was measured').toBeAttached();

			await expect(card.getByTestId('webhook-url')).toHaveText(/\/webhook\/[0-9a-f]{32}$/);
			await expect(card).toContainText(live ? 'Live' : 'Not live yet');
			await settle(page);
			const after = (await card.boundingBox())!;
			expect(Math.abs(after.y - before.y)).toBeLessThanOrEqual(1);
			expect(Math.abs(after.height - before.height), `the card is as tall as its placeholder: ${before.height} then ${after.height}`).toBeLessThanOrEqual(1);

			const shift = await layoutShift(page);
			const note = `webhook address (${live ? 'live' : 'saved'}, ${width}): card ${before.height} to ${after.height} px, cls ${shift.total.toFixed(4)} ${JSON.stringify(shift.entries)}`;
			testInfo().annotations.push({ type: 'cls', description: note });
			console.log(`[skeletons] ${note}`);
			expect(shift.total, JSON.stringify(shift.entries)).toBeLessThanOrEqual(CLS_BUDGET);
		});
	}
});

test.describe('with reduced motion', () => {
	test.beforeEach(async ({ page }) => {
		await page.emulateMedia({ reducedMotion: 'reduce' });
	});

	test('the skeletons stand still', async ({ page, server }) => {
		const workflowId = await seedWorkflow(server.baseURL);
		await holdBack(page, `/api/v1/workflows/${workflowId}`);
		await page.goto(`${server.baseURL}/app/workflows/${workflowId}`);
		await expect(page.locator(EDITOR_SKELETON)).toBeVisible();
		expect(await animationsUnder(page, EDITOR_SKELETON)).toEqual([]);
		// The blocks are still drawn: the shape is the indicator.
		const blocks = page.locator(`${EDITOR_SKELETON} .kf-skeleton`);
		expect(await blocks.count()).toBeGreaterThan(10);
		expect(await blocks.first().evaluate((element) => getComputedStyle(element).animationName)).toBe('none');
		await expect(page.locator(`${CANVAS} .svelte-flow__node`).first()).toBeVisible();

		const executionId = await seedExecution(server.baseURL);
		await holdBack(page, `/api/v1/executions/${executionId}`);
		await page.goto(`${server.baseURL}/executions/${executionId}`);
		await expect(page.locator(DETAIL_SKELETON)).toBeVisible();
		expect(await animationsUnder(page, DETAIL_SKELETON)).toEqual([]);
		await expect(page.getByTestId('execution-detail').getByRole('heading', { level: 1, name: 'E2E Skeleton Run' })).toBeVisible();
	});
});

/** The running test's info, for annotations. */
function testInfo() {
	return test.info();
}
