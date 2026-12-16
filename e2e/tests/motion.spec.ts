import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// FEAT-zhdxc4 AC3 and AC5, FEAT-ys734v AC2: the editor's motion comes from the
// --kf-dur-* and --kf-ease-* tokens in app.css.
// - The node picker enters over --kf-dur-panel on --kf-ease-out, sliding in,
//   and leaves over --kf-dur-exit on --kf-ease-in.
// - The zoom buttons move the viewport over --kf-dur-canvas; Ctrl + wheel
//   zooms ×1.25 per 100 px of wheel travel, about the pointer.
// - Under prefers-reduced-motion nothing translates, scales or rotates: the
//   picker only fades, over 120 ms at most, and the viewport jumps.
//
// Animations are read in the page in the same task as the action that starts
// them, a frame later, so a slow round trip cannot let one finish unseen.

const CANVAS = '[data-testid="workflow-canvas"]';
const PICKER = '[data-testid="node-picker"]';

async function openEditor(page: Page, baseURL: string): Promise<void> {
	const workflow = await createWorkflow(baseURL, {
		schemaVersion: 1,
		name: 'E2E Motion',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'wait', name: 'Wait', type: 'kilasflow.wait', typeVersion: 1, position: { x: 240, y: 0 } }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'wait', port: 'main' } }],
		settings: {}
	});
	await page.goto(`${baseURL}/app/workflows/${workflow.id}`);
	await expect(page.locator(`${CANVAS} .svelte-flow__node`).first()).toBeVisible();
}

/** A token's value on the document root, as written in app.css. */
function token(page: Page, name: string): Promise<string> {
	return page.evaluate((property) => getComputedStyle(document.documentElement).getPropertyValue(property).trim(), name);
}

function ms(value: string): number {
	const match = /^(\d*\.?\d+)(ms|s)$/.exec(value.trim());
	if (!match) throw new Error(`not a CSS time: ${JSON.stringify(value)}`);
	return Number(match[1]) * (match[2] === 's' ? 1000 : 1);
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

/**
 * Clicks `button` and records every zoom the viewport passes through until it
 * has been still for 500 ms, with the time of each.
 */
async function zoomTrail(page: Page, button: string): Promise<{ zoom: number; at: number }[]> {
	return page.evaluate(async (selector) => {
		const viewport = document.querySelector('.svelte-flow__viewport') as HTMLElement;
		const zoomOf = () => new DOMMatrixReadOnly(getComputedStyle(viewport).transform).a;
		const start = performance.now();
		const trail = [{ zoom: zoomOf(), at: 0 }];
		const observer = new MutationObserver(() => trail.push({ zoom: zoomOf(), at: performance.now() - start }));
		observer.observe(viewport, { attributes: true, attributeFilter: ['style'] });
		(document.querySelector(selector) as HTMLElement).click();
		let last = -1;
		while (trail.length !== last) {
			last = trail.length;
			await new Promise((resolve) => setTimeout(resolve, 500));
		}
		observer.disconnect();
		return trail;
	}, button);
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

	test('the zoom buttons move the viewport over --kf-dur-canvas', async ({ page, server }) => {
		await openEditor(page, server.baseURL);
		const canvas = ms(await token(page, '--kf-dur-canvas'));
		expect(canvas).toBeCloseTo(280, 3);
		const trail = await zoomTrail(page, '[data-testid="zoom-out"]');
		const from = trail[0].zoom;
		const to = trail.at(-1)!.zoom;
		expect(to).toBeLessThan(from - 0.01);
		const between = trail.filter((step) => step.zoom < from - 1e-3 && step.zoom > to + 1e-3);
		expect(between.length, 'the zoom passes through values on its way').toBeGreaterThan(0);
		// Over the token, not a frame: the last step lands near its end.
		expect(trail.at(-1)!.at).toBeGreaterThan(canvas * 0.6);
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

		// The inspector opens on a click on the node.
		await page.locator(`${CANVAS} .svelte-flow__node[data-id="wait"]`).click();
		await expect(page.getByRole('region', { name: 'Wait properties' })).toBeVisible();
		await page.waitForTimeout(400);

		expect(await movement(page)).toEqual([]);
	});

	test('the zoom buttons move the viewport at once', async ({ page, server }) => {
		await openEditor(page, server.baseURL);
		const trail = await zoomTrail(page, '[data-testid="zoom-out"]');
		const from = trail[0].zoom;
		const to = trail.at(-1)!.zoom;
		expect(to).toBeLessThan(from - 0.01);
		expect(trail.filter((step) => step.zoom < from - 1e-3 && step.zoom > to + 1e-3)).toEqual([]);
	});
});
