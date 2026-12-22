import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { CANVAS, ms, nodeInsideCanvas, settleViewport, token, viewportTrail, watchViewport } from '../helpers/motion';
import { createWorkflow } from '../helpers/seed';

// FEAT-zhdxc4 AC2 and FEAT-ys734v AC2: the inspector and the node picker open
// beside a 300-node canvas without stalling frames.
//
// Playwright's own recording is off here, which is why these are a file of
// their own (the option cannot change inside one). With the trace on, every
// action walks the whole page for a snapshot on the page's main thread: a CPU
// profile of the picker opening on this fixture put 126 ms in that walk and
// 28 ms in the editor. The video reads every frame back besides. The budget is the editor's, not the recorder's.
test.use({ trace: 'off', video: 'off', screenshot: 'off' });
test.beforeEach(async ({ page }) => {
	await page.emulateMedia({ reducedMotion: 'no-preference' });
});

const PICKER = '[data-testid="node-picker"]';

/** A workflow of `count` steps in rows of 20, a manual trigger first and every step wired to the next. */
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
	return { schemaVersion: 1, name: `E2E Motion ${count} nodes`, nodes, connections, settings: {} };
}

/** Nodes on the large fixture: above LARGE_CANVAS_NODES (motion.ts). */
const LARGE = 300;

/**
 * How many times each opening is measured, every time on a freshly loaded
 * page so that nothing is warm. A second worker boots servers and browsers on
 * the same machine, so one sample says as much about its neighbour as about
 * the editor: the median holds the usual opening, and a second bound every one.
 */
const FRAME_SAMPLES = 3;

type Frames = { long: number; counted: number; worst: number };

/** Opens the workflow afresh and waits until its canvas is still. */
async function openLarge(page: Page, baseURL: string, workflowID: string): Promise<void> {
	await page.goto(`${baseURL}/app/workflows/${workflowID}`);
	await expect(page.locator(`${CANVAS} .svelte-flow__node`)).toHaveCount(LARGE);
	await settleViewport(page);
}

/**
 * A frame counts as over 33 ms when it missed two refreshes of the 60 Hz
 * display: 50 ms or more. One that missed a single refresh lasts 33.3 ms, and
 * its timestamps jitter by about 0.1 ms, so the line is drawn just past them;
 * at 33.4 the same frame fell on either side of it by chance.
 */
const LONG_FRAME_MS = 34;

/**
 * Runs `action`, whose first effect is a pointer press, and counts the frames
 * over 33 ms in the `span` ms from that press.
 * Without an action it counts them on the idle page: how noisy the runner
 * itself is.
 */
async function longFrames(page: Page, span: number, action?: () => Promise<void>): Promise<Frames> {
	await page.evaluate(() => {
		const state = { frames: [] as number[], pressedAt: null as number | null, running: true };
		(window as unknown as { __kfFrames: typeof state }).__kfFrames = state;
		document.addEventListener('pointerdown', () => (state.pressedAt ??= performance.now()), { capture: true, once: true });
		const loop = (time: number) => {
			state.frames.push(time);
			if (state.running) requestAnimationFrame(loop);
		};
		requestAnimationFrame(loop);
	});
	await action?.();
	await page.waitForTimeout(span);
	return page.evaluate(({ span, longer }) => {
		const state = (window as unknown as { __kfFrames: { frames: number[]; pressedAt: number | null; running: boolean } }).__kfFrames;
		state.running = false;
		const from = state.pressedAt ?? state.frames[0];
		const result = { long: 0, counted: 0, worst: 0 };
		for (let i = 1; i < state.frames.length; i += 1) {
			if (state.frames[i] < from || state.frames[i] > from + span) continue;
			const took = state.frames[i] - state.frames[i - 1];
			result.counted += 1;
			result.worst = Math.max(result.worst, Math.round(took));
			if (took > longer) result.long += 1;
		}
		return result;
	}, { span, longer: LONG_FRAME_MS });
}

const median = (values: number[]) => values.slice().sort((a, b) => a - b)[Math.floor(values.length / 2)];

/** Prints the samples to the log and the test's result, and holds them to the budget. */
function holdFrames(what: string, samples: Frames[], idle: Frames[], budget: { median: number; each: number }): void {
	const list = (frames: Frames[]) => frames.map((sample) => `${sample.long} of ${sample.counted} (worst ${sample.worst} ms)`).join(', ');
	const note = `${what} on ${LARGE} nodes, frames over 33 ms: ${list(samples)}; idle: ${list(idle)}`;
	test.info().annotations.push({ type: 'long frames', description: note });
	console.log(`[motion] ${note}`);
	for (const sample of samples) expect(sample.counted, 'frames were sampled').toBeGreaterThan(5);
	expect(median(samples.map((sample) => sample.long)), note).toBeLessThanOrEqual(budget.median);
	expect(Math.max(...samples.map((sample) => sample.long)), note).toBeLessThanOrEqual(budget.each);
}

/** FEAT-zhdxc4 AC2 allows 2 frames over 33 ms while the inspector opens. */
const INSPECTOR_FRAMES = { median: 1, each: 2 };
/** FEAT-ys734v AC2 allows none while the picker opens; one sample in three may hit its neighbour's work. */
const PICKER_FRAMES = { median: 0, each: 1 };

test('opening the inspector on a 300-node canvas keeps frames under 33 ms', async ({ page, server }) => {
	test.slow();
	const workflow = await createWorkflow(server.baseURL, largeWorkflow(LARGE));
	const samples: Frames[] = [];
	const idle: Frames[] = [];
	for (let sample = 0; sample < FRAME_SAMPLES; sample += 1) {
		await openLarge(page, server.baseURL, workflow.id);
		const span = Math.max(ms(await token(page, '--kf-dur-panel')), ms(await token(page, '--kf-dur-canvas'))) + 400;
		// The right-hand node of the fifth row: under the inspector once it
		// opens, so the open also pans the view.
		const target = page.locator(`${CANVAS} .svelte-flow__node[data-id="n99"]`);
		await expect(target).toBeVisible();
		idle.push(await longFrames(page, span));
		await watchViewport(page);
		samples.push(
			// Only the click: a check that polls the page in between is work too.
			await longFrames(page, span, () => target.click())
		);
		await expect(page.getByRole('region', { name: 'Step 99 properties' })).toBeVisible();
		await expect.poll(() => nodeInsideCanvas(page, 'n99')).toBe(true);
		// Above LARGE_CANVAS_NODES (motion.ts) the reveal jumps: one move from
		// where the view was to where the node is in sight, no frames between.
		// The animated pan is what cost 130 to 250 ms frames here.
		const moves = new Set((await viewportTrail(page)).map((point) => Math.round(point.x)));
		expect(moves.size, `the view jumps to the node on a ${LARGE}-node canvas: x went through ${[...moves].join(', ')}`).toBe(2);
	}
	holdFrames('the inspector opening', samples, idle, INSPECTOR_FRAMES);
});

test('opening the node picker on a 300-node canvas keeps frames under 33 ms', async ({ page, server }) => {
	test.slow();
	const workflow = await createWorkflow(server.baseURL, largeWorkflow(LARGE));
	const samples: Frames[] = [];
	const idle: Frames[] = [];
	for (let sample = 0; sample < FRAME_SAMPLES; sample += 1) {
		await openLarge(page, server.baseURL, workflow.id);
		const span = ms(await token(page, '--kf-dur-panel')) + 400;
		idle.push(await longFrames(page, span));
		samples.push(
			await longFrames(page, span, () => page.getByTestId('toolbar-add-step').click())
		);
		await expect(page.locator('#node-picker-search')).toBeFocused();
		// The list is drawn in steps, and all of it is there in the end: one
		// row for every node the footer counts.
		const options = page.locator(`${PICKER} [role="option"]`);
		const total = Number(/of (\d+)/.exec((await page.locator(PICKER).getByText(/ of \d+ nodes/).textContent()) ?? '')?.[1]);
		expect(total).toBeGreaterThan(100);
		await expect(options).toHaveCount(total);
	}
	holdFrames('the node picker opening', samples, idle, PICKER_FRAMES);
});
