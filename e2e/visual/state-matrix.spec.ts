import type { Page } from '@playwright/test';

import { forceStates } from './force-state';
import { expect, forceTheme, test } from './fixtures';

// BUG-ywbvfa criterion 3: every primitive's default, hover, pressed,
// focus-visible and disabled states, captured per theme (the projects).
// The harness is web/src/lib/design-system/state-matrix.svelte.

const SECTIONS = ['button', 'icon-button', 'input', 'select', 'switch', 'tab', 'menu-item', 'list-row', 'nav', 'canvas-node'];

for (const section of SECTIONS) {
	test(`state matrix: ${section}`, async ({ page, stable }) => {
		await stable.goto(`/design/states?section=${section}`);
		await expect(page.getByTestId('matrix')).toBeVisible();
		if (section === 'canvas-node') await expect(page.locator('.svelte-flow__node .kf-node-tile')).toHaveCount(7);
		if (section === 'menu-item') await expect(page.getByRole('menuitem')).toHaveCount(6);
		if (section === 'nav') await expect(page.getByTestId('nav-panel').locator('a[data-force]')).toHaveCount(3);

		const { forced } = await forceStates(page);
		// Every section forces at least hover, pressed and focus-visible cells;
		// zero means the selector or the harness drifted and the shot proves nothing.
		expect(forced).toBeGreaterThanOrEqual(3);

		await expect(page).toHaveScreenshot(`${section}.png`);
	});
}

// FEAT-4bvcrb: the run-state language, on the editor node and the replay node
// from the one decoration. The screenshots are the record; the assertions
// below them gate on every platform, baselines or not.
const RUN_STATES = ['running', 'success', 'warning', 'error', 'waiting', 'disabled', 'pinned'];

/** What tells a state apart with the hue taken away: shapes, strokes, opacity. */
function shapeOf(page: Page, id: string): Promise<string> {
	return page.locator(`.svelte-flow__node[data-id="${id}"]`).evaluate((wrapper) => {
		const tile = wrapper.querySelector('.kf-node-tile')!;
		const ring = getComputedStyle(tile, '::after');
		const name = wrapper.querySelector('p')!;
		const badges = [...wrapper.querySelectorAll<HTMLElement>('.kf-run-badge')].map((badge) => {
			const style = getComputedStyle(badge);
			const corner = `${style.top === 'auto' ? 'bottom' : 'top'}-${style.left === 'auto' ? 'right' : 'left'}`;
			const glyph = badge.querySelector('svg')!.getAttribute('class')!.split(' ').find((name) => name.startsWith('lucide-') && name !== 'lucide-icon');
			return `${glyph}@${corner}/r${style.borderTopLeftRadius}/${style.backgroundColor === 'rgba(0, 0, 0, 0)' ? 'bare' : 'filled'}`;
		});
		return [
			`border:${getComputedStyle(tile).borderTopStyle}`,
			`ring:${ring.content === 'none' ? 'none' : `${ring.outlineStyle}+${ring.outlineOffset}`}`,
			`dim:${Number(getComputedStyle(tile.parentElement!).opacity) < 1 || Number(getComputedStyle(tile).opacity) < 1}`,
			`strike:${getComputedStyle(name).textDecorationLine}`,
			`badges:${badges.join('+') || 'none'}`
		].join(' ');
	});
}

test('run states: one node per state, and each still reads through a greyscale filter', async ({ page, stable }) => {
	await stable.goto('/design/states?section=run-state');
	await expect(page.locator('.svelte-flow__node .kf-node-tile')).toHaveCount(RUN_STATES.length * 2 + 1);

	// Distinguishable without hue: no two states share a shape signature, and
	// the replay node draws each state exactly as the editor node does.
	const shapes = new Map<string, string>();
	for (const state of RUN_STATES) {
		const editor = await shapeOf(page, `editor-${state}`);
		shapes.set(state, editor);
		if (state !== 'disabled' && state !== 'pinned') expect(await shapeOf(page, `replay-${state}`), `replay ${state}`).toBe(editor);
	}
	shapes.set('not reached', await shapeOf(page, 'replay-skipped'));
	expect(new Set(shapes.values()).size, JSON.stringify([...shapes], null, 1)).toBe(shapes.size);

	// Criterion 3: badges of at least 14 px, counts of at least 11 px.
	for (const badge of await page.locator('.kf-run-badge').all()) {
		const box = (await badge.boundingBox())!;
		expect(Math.min(box.width, box.height)).toBeGreaterThanOrEqual(14);
	}
	const counts = page.locator('.kf-run-badge-count, .svelte-flow__edge-label, .kf-run-caption');
	expect(await counts.count()).toBeGreaterThan(0);
	for (const text of await counts.all()) {
		expect(Number.parseFloat(await text.evaluate((element) => getComputedStyle(element).fontSize))).toBeGreaterThanOrEqual(11);
	}

	// The state is named for assistive technology, not only drawn.
	await expect(page.locator('[data-id="editor-success"]').getByRole('img', { name: 'Succeeded, 12 items, 3 runs' })).toBeVisible();
	await expect(page.locator('[data-id="replay-error"]').getByRole('img', { name: 'Failed' })).toBeVisible();
	await expect(page.locator('[data-id="editor-pinned"]').getByRole('img', { name: 'pinned' })).toBeVisible();

	// A status never repaints a port: every port keeps the one neutral port colour.
	const ports = await page.locator('.svelte-flow__node .kf-port').evaluateAll((elements) => [...new Set(elements.filter((element) => !element.closest('[data-disabled]')).map((element) => getComputedStyle(element).borderTopColor))]);
	expect(ports).toHaveLength(1);

	await expect(page).toHaveScreenshot('run-state.png');
	await page.addStyleTag({ content: 'html{filter:grayscale(1)}' });
	await expect(page).toHaveScreenshot('run-state-greyscale.png');
});

// Not through `stable`: that fixture freezes every animation, and this test
// is about the animations.
test('run states: motion runs on the motion tokens, and stands still under reduced motion', async ({ page, server, kfTheme }) => {
	const animations = () =>
		page.evaluate(() => {
			const read = (selector: string) => {
				const style = getComputedStyle(document.querySelector(selector)!);
				return `${style.animationName} ${style.animationDuration} ${style.animationIterationCount}`;
			};
			return {
				wire: read('.svelte-flow__edge-path.kf-edge-running'),
				dash: getComputedStyle(document.querySelector('.svelte-flow__edge-path.kf-edge-running')!).strokeDasharray,
				spinner: read('[data-run-badge="running"] > svg'),
				settle: read('[data-run-badge="success"]'),
				tokens: [getComputedStyle(document.documentElement).getPropertyValue('--kf-march').trim(), getComputedStyle(document.documentElement).getPropertyValue('--kf-dur-emphasis').trim()]
			};
		});
	// A build may minify the token (.4s); the computed style never does.
	const seconds = (token: string) => `${token.endsWith('ms') ? Number.parseFloat(token) / 1000 : Number.parseFloat(token)}s`;

	await forceTheme(page, kfTheme);
	await page.goto(`${server.baseURL}/design/states?section=run-state`);
	await expect(page.locator('.svelte-flow__edge-path.kf-edge-running')).toHaveCount(2);
	const moving = await animations();
	expect(moving.wire).toBe(`kf-run-march ${seconds(moving.tokens[0])} infinite`);
	expect(moving.spinner).toBe(`kf-run-spin ${seconds(moving.tokens[0])} infinite`);
	expect(moving.settle).toBe(`kf-run-settle ${seconds(moving.tokens[1])} 1`);

	await page.emulateMedia({ reducedMotion: 'reduce' });
	const still = await animations();
	expect(still.wire.startsWith('none')).toBe(true);
	expect(still.spinner.startsWith('none')).toBe(true);
	expect(still.settle.startsWith('none')).toBe(true);
	// The static fallback: the wire is still dashed, and the ring still drawn.
	expect(still.dash).not.toBe('none');
	expect(await shapeOf(page, 'editor-running')).toContain('ring:solid');
});
