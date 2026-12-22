import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { CANVAS, ms, nodeInsideCanvas, settleViewport, token, viewportTrail, watchViewport } from '../helpers/motion';
import { createWorkflow } from '../helpers/seed';

// FEAT-zhdxc4 AC2, AC3 and AC5, FEAT-ys734v AC2: the editor's motion comes
// from the --kf-dur-* and --kf-ease-* tokens in app.css.
// - The node picker and the inspector enter over --kf-dur-panel on
//   --kf-ease-out, sliding in, and leave over --kf-dur-exit on --kf-ease-in.
//   The canvas beside the inspector is resized once each way, and the view
//   pans to keep the selected node in sight.
// - The zoom buttons move the viewport over --kf-dur-canvas; Ctrl + wheel
//   zooms ×1.25 per 100 px of wheel travel, about the pointer.
// - Under prefers-reduced-motion nothing translates, scales or rotates: the
//   picker and the inspector only fade, over 120 ms at most, and the
//   viewport jumps.
//
// Animations are read in the page in the same task as the action that starts
// them, a frame later, so a slow round trip cannot let one finish unseen.

const PICKER = '[data-testid="node-picker"]';
const INSPECTOR = '[data-testid="node-inspector"]';

/** Opens a two-node workflow; `waitX` puts the second node further right, where the inspector will cover it. */
async function openEditor(page: Page, baseURL: string, waitX = 240): Promise<void> {
	const workflow = await createWorkflow(baseURL, {
		schemaVersion: 1,
		name: 'E2E Motion',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'wait', name: 'Wait', type: 'kilasflow.wait', typeVersion: 1, position: { x: waitX, y: 0 } }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'wait', port: 'main' } }],
		settings: {}
	});
	await page.goto(`${baseURL}/app/workflows/${workflow.id}`);
	await expect(page.locator(`${CANVAS} .svelte-flow__node`).first()).toBeVisible();
}

/** A timing function as one string: no spaces, and `.3` written `0.3`, as the computed style writes it. */
const bare = (value: string) => value.replace(/\s+/g, '').replace(/(^|[(,])\./g, '$10.');

type Running = { name: string; duration: number; easing: string; moves: boolean; opacity: boolean };

/**
 * Starts something in the page (a click, or Escape on an element) and, two
 * frames later, lists the CSS animations (not transitions) running on `read`: name, duration,
 * the computed timing function, and whether its keyframes move the element
 * or fade it.
 */
async function startAndRead(page: Page, action: { click?: string; escape?: string }, read: string): Promise<Running[] | null> {
	return page.evaluate(
		async ({ click, escape, read }) => {
			if (click) (document.querySelector(click) as HTMLElement).click();
			if (escape) document.querySelector(escape)!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
			await new Promise<void>((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve())));
			const element = document.querySelector(read);
			if (!element) return null;
			const style = getComputedStyle(element);
			// CSS animations only: a colour or outline transition on the panel is not its entrance.
			return element.getAnimations().filter((animation) => 'animationName' in animation).map((animation) => {
				const frames = (animation.effect as KeyframeEffect).getKeyframes();
				return {
					name: (animation as CSSAnimation).animationName ?? '',
					duration: Number(animation.effect!.getTiming().duration),
					easing: style.animationTimingFunction,
					moves: frames.some((frame) => ['transform', 'translate', 'scale', 'rotate'].some((property) => property in frame)),
					opacity: frames.some((frame) => 'opacity' in frame)
				};
			});
		},
		{ click: action.click, escape: action.escape, read }
	);
}

/**
 * Records, from now on, every CSS animation that starts and every transition
 * that runs anywhere in the page and translates, scales or rotates something.
 */
async function watchForMovement(page: Page): Promise<void> {
	await page.evaluate(() => {
		const moving: string[] = [];
		(window as unknown as { __kfMoving: string[] }).__kfMoving = moving;
		const MOVES = ['transform', 'translate', 'scale', 'rotate'];
		const describe = (target: EventTarget | null) =>
			target instanceof Element ? `${target.tagName.toLowerCase()}${target.getAttribute('data-testid') ? `[${target.getAttribute('data-testid')}]` : ''}.${[...target.classList].slice(0, 3).join('.')}` : '?';
		document.addEventListener(
			'animationstart',
			(event) => {
				const target = event.target;
				if (!(target instanceof Element)) return;
				for (const animation of target.getAnimations()) {
					if ((animation as CSSAnimation).animationName !== event.animationName) continue;
					const frames = (animation.effect as KeyframeEffect).getKeyframes();
					if (frames.some((frame) => MOVES.some((property) => property in frame))) moving.push(`animation ${event.animationName} on ${describe(target)}`);
				}
			},
			true
		);
		document.addEventListener(
			'transitionrun',
			(event) => {
				if (MOVES.includes(event.propertyName)) moving.push(`transition ${event.propertyName} on ${describe(event.target)}`);
			},
			true
		);
	});
}

/** What watchForMovement saw, plus anything moving that is running right now. */
function movement(page: Page): Promise<string[]> {
	return page.evaluate(() => {
		const seen = [...(window as unknown as { __kfMoving: string[] }).__kfMoving];
		for (const animation of document.getAnimations()) {
			const frames = (animation.effect as KeyframeEffect | null)?.getKeyframes() ?? [];
			if (frames.some((frame) => ['transform', 'translate', 'scale', 'rotate'].some((property) => property in frame))) {
				seen.push(`running ${(animation as CSSAnimation).animationName ?? (animation as CSSTransition).transitionProperty ?? animation.id}`);
			}
		}
		return seen;
	});
}

type Recorded = Running & { inert: boolean; hidden: boolean; position: string; canvasWidth: number };

/**
 * Records, from now on, every CSS animation that starts on an element
 * matching `selector`, read as it starts: an exit as short as 140 ms cannot
 * end before a Playwright round trip reads it. Also notes whether the element
 * was inert and hidden from assistive technology then, how it was positioned
 * and how wide the canvas was.
 */
async function recordAnimations(page: Page, selector: string): Promise<void> {
	await page.evaluate((selector) => {
		const seen: unknown[] = [];
		(window as unknown as { __kfAnimations: unknown[] }).__kfAnimations = seen;
		document.addEventListener(
			'animationstart',
			(event) => {
				const target = event.target;
				if (!(target instanceof HTMLElement) || !target.matches(selector)) return;
				const animation = target.getAnimations().find((candidate) => (candidate as CSSAnimation).animationName === event.animationName);
				if (!animation) return;
				const frames = (animation.effect as KeyframeEffect).getKeyframes();
				const style = getComputedStyle(target);
				seen.push({
					name: event.animationName,
					duration: Number(animation.effect!.getTiming().duration),
					easing: style.animationTimingFunction,
					moves: frames.some((frame) => ['transform', 'translate', 'scale', 'rotate'].some((property) => property in frame)),
					opacity: frames.some((frame) => 'opacity' in frame),
					inert: target.inert,
					hidden: target.getAttribute('aria-hidden') === 'true',
					position: style.position,
					canvasWidth: document.querySelector('[data-testid="workflow-canvas"]')!.getBoundingClientRect().width
				});
			},
			true
		);
	}, selector);
}

function recorded(page: Page): Promise<Recorded[]> {
	return page.evaluate(() => (window as unknown as { __kfAnimations: Recorded[] }).__kfAnimations.slice());
}

/**
 * Watches the canvas's width from now on: every width a ResizeObserver
 * reports, the first being the width it starts at (resolved once that first
 * report is in, so a later action cannot slip in before it). A width that
 * animated would show up as many steps; a single resize is one.
 */
async function watchCanvasWidth(page: Page): Promise<void> {
	await page.evaluate(
		(canvas) =>
			new Promise<void>((resolve) => {
				const widths: number[] = [];
				(window as unknown as { __kfWidths: number[] }).__kfWidths = widths;
				new ResizeObserver((entries) => {
					for (const entry of entries) widths.push(Math.round(entry.contentRect.width));
					resolve();
				}).observe(document.querySelector(canvas)!);
			}),
		CANVAS
	);
}

/** The canvas widths seen since watchCanvasWidth, a repeat (a height-only resize) counted once. */
function canvasWidths(page: Page): Promise<number[]> {
	return page.evaluate(() => (window as unknown as { __kfWidths: number[] }).__kfWidths.filter((width, index, all) => index === 0 || width !== all[index - 1]));
}

type View = { x: number; y: number; zoom: number; at: number };

/**
 * Runs `action` and records every viewport it passes through until it has
 * been still for 500 ms, with the time of each since the first change.
 */
async function viewTrail(page: Page, action: () => Promise<void>): Promise<View[]> {
	await page.evaluate(() => {
		const element = document.querySelector('.svelte-flow__viewport') as HTMLElement;
		const read = () => {
			const matrix = new DOMMatrixReadOnly(getComputedStyle(element).transform);
			return { x: matrix.e, y: matrix.f, zoom: matrix.a };
		};
		const trail = [{ ...read(), at: 0 }];
		let first: number | null = null;
		const observer = new MutationObserver(() => {
			first ??= performance.now();
			trail.push({ ...read(), at: performance.now() - first });
		});
		observer.observe(element, { attributes: true, attributeFilter: ['style'] });
		(window as unknown as { __kfView: { trail: typeof trail; observer: MutationObserver } }).__kfView = { trail, observer };
	});
	await action();
	return page.evaluate(async () => {
		const { trail, observer } = (window as unknown as { __kfView: { trail: { x: number; y: number; zoom: number; at: number }[]; observer: MutationObserver } }).__kfView;
		let last = -1;
		while (trail.length !== last) {
			last = trail.length;
			await new Promise((resolve) => setTimeout(resolve, 500));
		}
		observer.disconnect();
		return trail;
	});
}

/** The views strictly between a trail's ends, on whichever of x and zoom moved. */
function between(trail: View[]): View[] {
	const from = trail[0];
	const to = trail.at(-1)!;
	const inside = (value: number, a: number, b: number, slack: number) => value > Math.min(a, b) + slack && value < Math.max(a, b) - slack;
	return trail.filter((view) => inside(view.zoom, from.zoom, to.zoom, 1e-3) || inside(view.x, from.x, to.x, 0.5));
}

/** Presses a canvas key, focus on the canvas. */
async function pressOnCanvas(page: Page, key: string): Promise<void> {
	await page.locator(CANVAS).focus();
	await page.keyboard.press(key);
}

/**
 * Every way to move the viewport by a control or a key, in an order that
 * gives each something to do: the workflow opens at zoom 1 with both nodes in
 * view, so each step back needs a step away before it.
 */
const VIEW_MOVES: { name: string; act: (page: Page) => Promise<void>; ends: (from: View, to: View) => boolean }[] = [
	{ name: 'the - key', act: (page) => pressOnCanvas(page, '-'), ends: (from, to) => to.zoom < from.zoom - 0.05 },
	{ name: 'the + key', act: (page) => pressOnCanvas(page, '+'), ends: (from, to) => to.zoom > from.zoom + 0.05 },
	{ name: 'the zoom out button', act: (page) => page.getByTestId('zoom-out').click(), ends: (from, to) => to.zoom < from.zoom - 0.05 },
	{ name: 'the 0 key', act: (page) => pressOnCanvas(page, '0'), ends: (_, to) => Math.abs(to.zoom - 1) < 1e-3 },
	{ name: 'the zoom in button', act: (page) => page.getByTestId('zoom-in').click(), ends: (from, to) => to.zoom > from.zoom + 0.05 },
	{ name: 'the 1 key (fit view)', act: (page) => pressOnCanvas(page, '1'), ends: (_, to) => to.zoom <= 1 + 1e-3 },
	{ name: 'the - key again', act: (page) => pressOnCanvas(page, '-'), ends: (from, to) => to.zoom < from.zoom - 0.05 },
	{ name: 'the fit view button', act: (page) => page.getByTestId('fit-view').click(), ends: (from, to) => to.zoom > from.zoom + 0.05 }
];

/** Opens a workflow whose Work step keeps a run running for about four seconds. */
async function openRunning(page: Page, baseURL: string): Promise<void> {
	const code = (id: string, name: string, x: number, source: string) => ({ id, name, type: 'kilasflow.jsCode', typeVersion: 1, position: { x, y: 0 }, parameters: { mode: 'runOnceForAllItems', jsCode: source } });
	const wire = (id: string, from: string, to: string) => ({ id, kind: 'main', source: { nodeId: from, port: 'main' }, target: { nodeId: to, port: 'main' } });
	const workflow = await createWorkflow(baseURL, {
		schemaVersion: 1,
		name: 'E2E Motion live run',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			code('work', 'Work', 240, 'const end = Date.now() + 4000; while (Date.now() < end) {} return items'),
			code('after', 'After', 480, 'return items')
		],
		connections: [wire('c1', 'manual', 'work'), wire('c2', 'work', 'after')],
		settings: {}
	});
	await page.goto(`${baseURL}/app/workflows/${workflow.id}`);
	await expect(page.locator(`${CANVAS} .svelte-flow__node`)).toHaveCount(3);
	await settleViewport(page);
}

function startRun(page: Page): Promise<void> {
	return page.getByTestId('toolbar-run').click();
}

/** What animates on the canvas right now, read in one task with whether the Work step is still running. */
function runMotion(page: Page): Promise<{ running: boolean; keyframes: string[]; moving: string[]; dash: string; badge: number }> {
	return page.evaluate((canvas) => {
		const root = document.querySelector(canvas)!;
		const animations = root.getAnimations({ subtree: true });
		const MOVES = ['transform', 'translate', 'scale', 'rotate'];
		const edge = root.querySelector('.kf-edge-running');
		return {
			running: Boolean(root.querySelector('[data-id="work"] [data-run-state="running"]') && edge),
			keyframes: animations.filter((animation) => 'animationName' in animation).map((animation) => (animation as CSSAnimation).animationName),
			moving: animations.filter((animation) => MOVES.includes((animation as CSSTransition).transitionProperty)).map((animation) => (animation as CSSTransition).transitionProperty),
			dash: edge ? getComputedStyle(edge).strokeDasharray : 'none',
			badge: root.querySelectorAll('[data-run-badge="running"]').length
		};
	}, CANVAS);
}

/** Hovers `selector` and lists the transitions that run on it, recorded as each starts. */
async function transitionsOnHover(page: Page, selector: string): Promise<{ property: string; duration: number }[]> {
	await page.evaluate((selector) => {
		const seen: { property: string; duration: number }[] = [];
		(window as unknown as { __kfHover: typeof seen }).__kfHover = seen;
		const element = document.querySelector(selector)!;
		element.addEventListener('transitionrun', (event) => {
			if (event.target !== element) return;
			const property = (event as TransitionEvent).propertyName;
			const transition = element.getAnimations().find((animation) => (animation as CSSTransition).transitionProperty === property);
			seen.push({ property, duration: Number(transition?.effect?.getTiming().duration ?? Number.NaN) });
		});
	}, selector);
	await page.locator(selector).hover();
	await page.waitForTimeout(200);
	return page.evaluate(() => (window as unknown as { __kfHover: { property: string; duration: number }[] }).__kfHover);
}

test.describe('with motion', () => {
	test.beforeEach(async ({ page }) => {
		await page.emulateMedia({ reducedMotion: 'no-preference' });
	});

	test('the node picker slides in over --kf-dur-panel on --kf-ease-out and out over --kf-dur-exit on --kf-ease-in', async ({ page, server }) => {
		await openEditor(page, server.baseURL);
		const panel = ms(await token(page, '--kf-dur-panel'));
		const exit = ms(await token(page, '--kf-dur-exit'));
		const easeOut = bare(await token(page, '--kf-ease-out'));
		const easeIn = bare(await token(page, '--kf-ease-in'));
		expect(panel).toBeCloseTo(220, 3);
		expect(exit).toBeCloseTo(140, 3);

		const entering = await startAndRead(page, { click: '[data-testid="toolbar-add-step"]' }, PICKER);
		expect(entering, 'the picker is open').not.toBeNull();
		expect(entering).toHaveLength(1);
		expect(entering![0]).toMatchObject({ moves: true, opacity: true });
		expect(entering![0].duration).toBeCloseTo(panel, 3);
		expect(bare(entering![0].easing)).toBe(easeOut);
		await expect(page.locator('#node-picker-search')).toBeFocused();

		const leaving = await startAndRead(page, { escape: '#node-picker-search' }, PICKER);
		expect(leaving, 'the picker stays while it leaves').not.toBeNull();
		expect(leaving).toHaveLength(1);
		expect(leaving![0]).toMatchObject({ moves: true, opacity: true });
		expect(leaving![0].duration).toBeCloseTo(exit, 3);
		expect(leaving![0].name).not.toBe(entering![0].name);
		expect(bare(leaving![0].easing)).toBe(easeIn);
		// While it leaves it is out of the accessibility tree and lets clicks through.
		await expect(page.getByRole('dialog')).toHaveCount(0);
		await expect(page.locator(PICKER)).toHaveCount(0);
	});

	test('the node picker opened again starts at the top and draws no more rows than fill it, wherever it was left', async ({ page, server }) => {
		await openEditor(page, server.baseURL);
		const options = page.locator(`${PICKER} [role="option"]`);
		await page.getByTestId('toolbar-add-step').click();
		await expect(page.locator('#node-picker-search')).toBeFocused();
		await page.keyboard.press('End');
		await expect(options.last()).toHaveAttribute('aria-selected', 'true');
		const total = await options.count();
		await page.keyboard.press('Escape');
		await expect(page.locator(PICKER)).toHaveCount(0);

		// Read in the page, in the frame that opens it: the rest of the list
		// follows within a few hundred milliseconds. Rows taken out again count
		// too: a list drawn down to the old row and then cut short is all that
		// work in one frame, and by its end looks like one that was never drawn.
		const first = await page.evaluate(async (picker) => {
			const option = '[role="option"]';
			let removed = 0;
			const observer = new MutationObserver((records) => {
				for (const record of records) {
					for (const node of record.removedNodes) {
						if (node instanceof Element) removed += (node.matches(option) ? 1 : 0) + node.querySelectorAll(option).length;
					}
				}
			});
			observer.observe(document.body, { childList: true, subtree: true });
			(document.querySelector('[data-testid="toolbar-add-step"]') as HTMLElement).click();
			// Asked for before the picker's own, so no further rows are in yet.
			await new Promise((resolve) => requestAnimationFrame(resolve));
			observer.disconnect();
			const rows = [...document.querySelectorAll(`${picker} ${option}`)];
			return { drawn: rows.length, removed, selected: rows.findIndex((row) => row.getAttribute('aria-selected') === 'true'), fill: Math.ceil(innerHeight / 40) };
		}, PICKER);
		expect(first.drawn).toBeGreaterThan(0);
		expect(first.drawn, `of ${total} rows`).toBeLessThanOrEqual(first.fill);
		expect(first.removed, 'rows drawn and taken out again as it opened').toBe(0);
		expect(total).toBeGreaterThan(first.fill);
		expect(first.selected).toBe(0);
		await expect(options).toHaveCount(total);
	});

	test('the inspector slides in over --kf-dur-panel and out over --kf-dur-exit; the canvas resizes once and pans to the node', async ({ page, server }) => {
		// The second node far to the right: once fitted it sits where the
		// inspector's column will be.
		await openEditor(page, server.baseURL, 1600);
		const panel = ms(await token(page, '--kf-dur-panel'));
		const exit = ms(await token(page, '--kf-dur-exit'));
		const canvasDur = ms(await token(page, '--kf-dur-canvas'));
		const easeOut = bare(await token(page, '--kf-ease-out'));
		const easeIn = bare(await token(page, '--kf-ease-in'));
		await settleViewport(page);
		const fullWidth = Math.round((await page.locator(CANVAS).boundingBox())!.width);
		await recordAnimations(page, INSPECTOR);
		await watchCanvasWidth(page);
		await watchViewport(page);

		await page.locator(`${CANVAS} .svelte-flow__node[data-id="wait"]`).click();
		const region = page.getByRole('region', { name: 'Wait properties' });
		await expect(region).toBeVisible();
		await expect.poll(async () => (await recorded(page)).length).toBeGreaterThan(0);
		const [entering] = await recorded(page);
		expect(entering).toMatchObject({ moves: true, opacity: true, inert: false, hidden: false });
		expect(entering.duration).toBeCloseTo(panel, 3);
		expect(bare(entering.easing)).toBe(easeOut);

		// The view pans, over the canvas token, until the node is beside the panel.
		await expect.poll(() => nodeInsideCanvas(page, 'wait')).toBe(true);
		await page.waitForTimeout(canvasDur + 200);
		const trail = await viewportTrail(page);
		const from = trail[0].x;
		const to = trail.at(-1)!.x;
		expect(to, 'the view moved left to bring the node out from under the panel').toBeLessThan(from - 1);
		expect(trail.filter((step) => step.x < from - 0.5 && step.x > to + 0.5).length, 'the pan passes through positions on its way').toBeGreaterThan(0);

		// The canvas took one step to its new width, never a run of them.
		const narrowWidth = Math.round((await page.locator(CANVAS).boundingBox())!.width);
		expect(narrowWidth).toBeLessThan(fullWidth - 100);
		const opened = await canvasWidths(page);
		expect(opened[0]).toBe(fullWidth);
		expect(opened.slice(1)).toEqual([narrowWidth]);

		// Closing: a click on empty canvas clears the selection. The panel
		// stays while it leaves, over the canvas, which is already full width.
		await page.locator(`${CANVAS} .svelte-flow__pane`).click({ position: { x: 20, y: 20 } });
		await expect.poll(async () => (await recorded(page)).length).toBeGreaterThan(1);
		const leaving = (await recorded(page))[1];
		expect(leaving).toMatchObject({ moves: true, opacity: true, inert: true, hidden: true, position: 'absolute' });
		expect(leaving.duration).toBeCloseTo(exit, 3);
		expect(leaving.name).not.toBe(entering.name);
		expect(bare(leaving.easing)).toBe(easeIn);
		expect(Math.round(leaving.canvasWidth), 'the canvas widens as the exit starts, not after it').toBe(fullWidth);
		// While it leaves it is out of the accessibility tree; then it is gone.
		await expect(region).toHaveCount(0);
		await expect(page.locator(INSPECTOR)).toHaveCount(0);
		expect((await canvasWidths(page)).slice(1)).toEqual([narrowWidth, fullWidth]);
	});

	test('the inspector opens its column first and builds the fields after that frame is drawn', async ({ page, server }) => {
		await openEditor(page, server.baseURL);
		await settleViewport(page);
		// What the panel holds the moment it is added, and the frame its fields came in.
		await page.evaluate((selector) => {
			const state = { empty: null as boolean | null, frames: 0, filledAfter: null as number | null };
			(window as unknown as { __kfFill: typeof state }).__kfFill = state;
			const filled = () => Boolean(document.querySelector(`${selector} section`));
			new MutationObserver(() => {
				if (state.empty !== null || !document.querySelector(selector)) return;
				state.empty = !filled();
				const loop = () => {
					state.frames += 1;
					if (filled()) state.filledAfter = state.frames;
					else requestAnimationFrame(loop);
				};
				requestAnimationFrame(loop);
			}).observe(document.body, { childList: true, subtree: true });
		}, INSPECTOR);
		await page.locator(`${CANVAS} .svelte-flow__node[data-id="wait"]`).click();
		await expect(page.getByRole('region', { name: 'Wait properties' })).toBeVisible();
		const fill = await page.evaluate(() => (window as unknown as { __kfFill: { empty: boolean | null; filledAfter: number | null } }).__kfFill);
		expect(fill.empty, 'the panel opens without its fields').toBe(true);
		expect(fill.filledAfter, 'and has them within a few frames').toBeLessThanOrEqual(4);
		expect(fill.filledAfter).toBeGreaterThan(1);
	});

	test('the arrow keys reach a row the picker has not drawn yet', async ({ page, server }) => {
		await openEditor(page, server.baseURL);
		// End, in the same task as the open: only the first rows are there.
		const reached = await page.evaluate(async () => {
			(document.querySelector('[data-testid="toolbar-add-step"]') as HTMLElement).click();
			await new Promise((resolve) => setTimeout(resolve, 0));
			const search = document.querySelector('#node-picker-search')!;
			const drawn = document.querySelectorAll('[data-testid="node-picker"] [role="option"]').length;
			search.dispatchEvent(new KeyboardEvent('keydown', { key: 'End', bubbles: true, cancelable: true }));
			await new Promise((resolve) => setTimeout(resolve, 0));
			const active = search.getAttribute('aria-activedescendant');
			return { drawn, active, exists: Boolean(active && document.getElementById(active)), after: document.querySelectorAll('[data-testid="node-picker"] [role="option"]').length };
		});
		expect(reached.drawn).toBeGreaterThan(0);
		expect(reached.after, 'the list was cut short when End was pressed').toBeGreaterThan(reached.drawn);
		expect(reached.exists, `aria-activedescendant names a row that exists: ${reached.active}`).toBe(true);
	});

	test('fit view, the zoom buttons and the + - 0 1 keys move the viewport over --kf-dur-canvas', async ({ page, server }) => {
		await openEditor(page, server.baseURL);
		await settleViewport(page);
		const canvas = ms(await token(page, '--kf-dur-canvas'));
		expect(canvas).toBeCloseTo(280, 3);
		for (const move of VIEW_MOVES) {
			const trail = await viewTrail(page, () => move.act(page));
			const to = trail.at(-1)!;
			expect(move.ends(trail[0], to), `${move.name}: zoom ${trail[0].zoom} to ${to.zoom}`).toBe(true);
			expect(between(trail).length, `${move.name} passes through views on its way`).toBeGreaterThan(0);
			// Over the token, not a frame: the last step lands near its end.
			expect(to.at, `${move.name} took the token's time`).toBeGreaterThan(canvas * 0.6);
		}
	});

	test('going to a node pans to it over --kf-dur-canvas', async ({ page, server }) => {
		// The editor's one "go to this node" move (revealNode), which a click, an
		// issue and a report's link all end in. The second node sits where the
		// inspector opens, so the view has to move.
		await openEditor(page, server.baseURL, 1600);
		await settleViewport(page);
		const canvas = ms(await token(page, '--kf-dur-canvas'));
		const trail = await viewTrail(page, () => page.locator(`${CANVAS} .svelte-flow__node[data-id="wait"]`).click());
		expect(trail.at(-1)!.x).toBeLessThan(trail[0].x - 1);
		expect(between(trail).length, 'the pan passes through views on its way').toBeGreaterThan(0);
		expect(trail.at(-1)!.at).toBeGreaterThan(canvas * 0.6);
		expect(await nodeInsideCanvas(page, 'wait')).toBe(true);
	});

	test('on a live run the running step spins and its wire marches', async ({ page, server }) => {
		// The other half of the reduced-motion check below: what it finds absent
		// is there when motion is allowed.
		await openRunning(page, server.baseURL);
		await startRun(page);
		await expect(page.locator(`${CANVAS} .svelte-flow__edge[data-id="c2"] .kf-edge-running`)).toHaveCount(1);
		const live = await runMotion(page);
		expect(live.running).toBe(true);
		expect(live.keyframes).toEqual(expect.arrayContaining(['kf-run-spin', 'kf-run-march']));
	});

	test('Ctrl + wheel zooms ×1.25 per 100 px, about the pointer', async ({ page, server }) => {
		await openEditor(page, server.baseURL);
		const pane = page.locator(`${CANVAS} .svelte-flow__pane`);
		const box = (await page.locator(`${CANVAS} .svelte-flow__zoom`).boundingBox())!;
		const view = () =>
			page.locator(`${CANVAS} .svelte-flow__viewport`).evaluate((element) => {
				const matrix = new DOMMatrixReadOnly(getComputedStyle(element).transform);
				return { x: matrix.e, y: matrix.f, zoom: matrix.a };
			});
		await expect(pane).toBeVisible();
		// Away from the nodes, which sit around the middle after the initial fit.
		const pointer = { x: box.x + box.width * 0.25, y: box.y + box.height * 0.3 };
		await page.mouse.move(pointer.x, pointer.y);
		// The initial fit has settled: two reads a frame or more apart agree.
		let last = '';
		await expect
			.poll(async () => {
				const now = JSON.stringify(await view());
				const same = now === last;
				last = now;
				return same;
			}, { intervals: [100] })
			.toBe(true);
		const before = await view();
		expect(before.zoom).toBeLessThanOrEqual(1);
		const flowAt = (v: { x: number; y: number; zoom: number }) => ({ x: (pointer.x - box.x - v.x) / v.zoom, y: (pointer.y - box.y - v.y) / v.zoom });

		await page.keyboard.down('Control');
		await page.mouse.wheel(0, -100);
		await page.keyboard.up('Control');
		await expect.poll(async () => (await view()).zoom).toBeCloseTo(before.zoom * 1.25, 3);
		const after = await view();
		expect(flowAt(after).x).toBeCloseTo(flowAt(before).x, 0);
		expect(flowAt(after).y).toBeCloseTo(flowAt(before).y, 0);

		// Two half notches out come back to where it started.
		await page.keyboard.down('Control');
		await page.mouse.wheel(0, 50);
		await page.mouse.wheel(0, 50);
		await page.keyboard.up('Control');
		await expect.poll(async () => (await view()).zoom).toBeCloseTo(before.zoom, 3);

		// Without the key the wheel still pans, as it did, and does not zoom.
		await page.mouse.wheel(0, 100);
		await expect.poll(async () => (await view()).y).toBeLessThan(before.y - 10);
		expect((await view()).zoom).toBeCloseTo(before.zoom, 3);
	});
});

test.describe('with reduced motion', () => {
	test.beforeEach(async ({ page }) => {
		await page.emulateMedia({ reducedMotion: 'reduce' });
	});

	test('the picker and the inspector open without anything translating, scaling or rotating', async ({ page, server }) => {
		await openEditor(page, server.baseURL);
		for (const name of ['--kf-dur-panel', '--kf-dur-exit', '--kf-dur-canvas', '--kf-dur-base', '--kf-dur-emphasis']) {
			expect(ms(await token(page, name)), name).toBe(0);
		}
		const fast = ms(await token(page, '--kf-dur-fast'));
		expect(fast).toBeLessThanOrEqual(120);
		await watchForMovement(page);

		// The picker only fades, in and out, over --kf-dur-fast.
		const entering = await startAndRead(page, { click: '[data-testid="toolbar-add-step"]' }, PICKER);
		expect(entering).not.toBeNull();
		for (const animation of entering!) {
			expect(animation).toMatchObject({ moves: false, opacity: true });
			expect(animation.duration).toBeLessThanOrEqual(120 + 1e-6);
		}
		await expect(page.locator('#node-picker-search')).toBeFocused();
		const leaving = await startAndRead(page, { escape: '#node-picker-search' }, PICKER);
		for (const animation of leaving ?? []) {
			expect(animation).toMatchObject({ moves: false });
			expect(animation.duration).toBeLessThanOrEqual(120 + 1e-6);
		}
		await expect(page.locator(PICKER)).toHaveCount(0);

		// The inspector opens on a click on the node, and closes on a click on
		// empty canvas: a fade each way, over --kf-dur-fast at most.
		await recordAnimations(page, INSPECTOR);
		await page.locator(`${CANVAS} .svelte-flow__node[data-id="wait"]`).click();
		const region = page.getByRole('region', { name: 'Wait properties' });
		await expect(region).toBeVisible();
		await expect.poll(async () => (await recorded(page)).length).toBeGreaterThan(0);
		await page.waitForTimeout(400);
		await page.locator(`${CANVAS} .svelte-flow__pane`).click({ position: { x: 20, y: 20 } });
		await expect(region).toHaveCount(0);
		await expect(page.locator(INSPECTOR)).toHaveCount(0);
		const fades = await recorded(page);
		expect(fades.length).toBeGreaterThanOrEqual(1);
		for (const animation of fades) {
			expect(animation).toMatchObject({ moves: false, opacity: true });
			expect(animation.duration).toBeLessThanOrEqual(120 + 1e-6);
		}
		await page.waitForTimeout(400);

		expect(await movement(page)).toEqual([]);
	});

	test('fit view, the zoom buttons and the + - 0 1 keys move the viewport at once', async ({ page, server }) => {
		await openEditor(page, server.baseURL);
		await settleViewport(page);
		for (const move of VIEW_MOVES) {
			const trail = await viewTrail(page, () => move.act(page));
			expect(move.ends(trail[0], trail.at(-1)!), `${move.name}: zoom ${trail[0].zoom} to ${trail.at(-1)!.zoom}`).toBe(true);
			expect(between(trail), `${move.name} jumps`).toEqual([]);
		}
	});

	test('on a live run nothing moves: running rings and edges are static, and colour feedback stays within 120 ms', async ({ page, server }) => {
		await openRunning(page, server.baseURL);
		await watchForMovement(page);
		await startRun(page);

		// While the step runs: its ring and its wire are drawn, and still.
		const ring = page.locator(`${CANVAS} .svelte-flow__node[data-id="work"] [data-run-state="running"]`);
		await expect(ring).toBeVisible();
		await expect(page.locator(`${CANVAS} .svelte-flow__edge[data-id="c2"] .kf-edge-running`)).toHaveCount(1);
		const live = await runMotion(page);
		expect(live.running, 'the step was still running when its animations were read').toBe(true);
		expect(live.keyframes, 'no keyframe animation on the canvas').toEqual([]);
		expect(live.moving, 'no transition that moves anything').toEqual([]);
		// Still told apart without motion: the dash and the running colour stay.
		expect(live.dash).not.toBe('none');
		expect(live.badge).toBe(1);

		// Colour feedback is kept, not killed: the add button's hover fades in.
		await page.mouse.move(2, 2);
		const feedback = await transitionsOnHover(page, '[data-testid="toolbar-add-step"]');
		expect(feedback.length, 'hovering the button changes a colour over time').toBeGreaterThan(0);
		for (const transition of feedback) {
			expect(['color', 'background-color', 'border-top-color', 'border-right-color', 'border-bottom-color', 'border-left-color', 'outline-color', 'text-decoration-color', 'fill', 'stroke', 'opacity', 'box-shadow']).toContain(transition.property);
			expect(transition.duration, transition.property).toBeGreaterThan(0);
			expect(transition.duration, transition.property).toBeLessThanOrEqual(120 + 1e-6);
		}

		// The finished badge arrives without its settle, and nothing moved on the way.
		await expect(page.locator(`${CANVAS} .svelte-flow__node[data-id="work"] [data-run-state="success"]`)).toBeVisible({ timeout: 30_000 });
		await page.waitForTimeout(300);
		expect(await movement(page)).toEqual([]);
	});
});
