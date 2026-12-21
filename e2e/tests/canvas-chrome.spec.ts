import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// FEAT-xj5tv6 AC1/AC2: the tile's chrome carries no per-node colour. Every
// tile shares one idle border; selecting a node of any category draws the
// same --kf-selection border and halo; the family colour lives on the glyph
// only, one colour per category.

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

// Nodes across the families, each configured so none is drawn as invalid
// (an invalid tile's red frame is a state, not chrome).
const DOCUMENT = {
	schemaVersion: 1,
	name: 'Customer support agent',
	nodes: [
		node('trigger', 'Manual Trigger', 'kilasflow.manual', 0, 0),
		node('ai', 'Support agent', 'kilasflow.agent', 260, 0, { prompt: '{{ $json.text }}' }),
		node('flow', 'Is VIP?', 'kilasflow.if', 520, 0, {
			conditions: {
				combinator: 'and',
				conditions: [{ leftValue: { mode: 'expression', value: '{{ $json.tier }}' }, operator: { type: 'string', operation: 'equals' }, rightValue: 'vip' }]
			}
		}),
		node('data', 'Shape reply', 'kilasflow.set', 780, 0, { assignments: { text: { mode: 'fixed', value: 'hi' } } }),
		node('app', 'Fetch order', 'kilasflow.httpRequest', 1040, 0, { method: 'GET', url: 'https://orders.example.test/1' }),
		node('utility', 'Done', 'kilasflow.noOp', 1300, 0)
	],
	connections: [main('c1', 'trigger', 'ai'), main('c2', 'ai', 'flow'), main('c3', 'flow', 'data', 'true'), main('c4', 'data', 'app'), main('c5', 'app', 'utility')],
	settings: {}
};

const IDS = ['trigger', 'ai', 'flow', 'data', 'app', 'utility'];
const tile = (page: Page, id: string) => page.locator(`[data-testid="workflow-canvas"] .svelte-flow__node[data-id="${id}"] .kf-node-tile`);

async function chrome(page: Page, id: string): Promise<{ border: string; shadow: string; glyph: string | null }> {
	return tile(page, id).evaluate((element) => {
		const style = getComputedStyle(element);
		const glyph = element.querySelector('svg[style*="--node-accent"]');
		return { border: style.borderTopColor, shadow: style.boxShadow, glyph: glyph ? getComputedStyle(glyph).color : null };
	});
}

test('every tile shares one idle border, one selection ring, and keeps its colour on the glyph', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	for (const id of IDS) await expect(tile(page, id)).toBeVisible();
	// Transitions off, so a read after a click is the settled value.
	await page.addStyleTag({ content: '*,*::before,*::after{transition:none!important;animation:none!important}' });

	const idle = await Promise.all(IDS.map((id) => chrome(page, id)));
	expect(new Set(idle.map((look) => look.border)).size, JSON.stringify(idle)).toBe(1);
	expect(new Set(idle.map((look) => look.shadow)).size, JSON.stringify(idle)).toBe(1);
	// The colour is on the glyph, one per family: at most six on any canvas
	// (AC1), and more than one here, so the families stay told apart.
	const glyphs = new Set(idle.map((look) => look.glyph).filter((colour): colour is string => colour !== null));
	expect(glyphs.size, JSON.stringify([...glyphs])).toBeLessThanOrEqual(6);
	expect(glyphs.size, JSON.stringify([...glyphs])).toBeGreaterThanOrEqual(3);

	const selected: { border: string; shadow: string }[] = [];
	for (const id of IDS) {
		// A click event, not a pointer at a point: the inspector the first
		// click opens may cover the next tile on screen.
		await tile(page, id).dispatchEvent('click');
		await expect(page.locator(`[data-testid="workflow-canvas"] .svelte-flow__node[data-id="${id}"]`)).toHaveClass(/selected/);
		const look = await chrome(page, id);
		selected.push({ border: look.border, shadow: look.shadow });
	}
	// The same ring on every category, and it is not the idle border.
	expect(new Set(selected.map((look) => look.border)).size, JSON.stringify(selected)).toBe(1);
	expect(new Set(selected.map((look) => look.shadow)).size, JSON.stringify(selected)).toBe(1);
	expect(selected[0].border).not.toBe(idle[0].border);
	const ring = await page.evaluate(() => {
		const probe = document.createElement('div');
		probe.style.color = 'var(--kf-selection)';
		document.body.append(probe);
		const colour = getComputedStyle(probe).color;
		probe.remove();
		return colour;
	});
	expect(selected[0].border).toBe(ring);
});

// FEAT-6m295t criterion 3: in light, an idle tile's border is the soft
// --kf-border-strong (L ≈ 0.80), never a near-black outline. Only a selected
// or failing tile may go darker than L 0.60.
test('light tiles keep a soft border: none darker than L 0.60 at rest', async ({ page, server }) => {
	await page.addInitScript(() => localStorage.setItem('kilasflow.theme', 'light'));
	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
	for (const id of IDS) await expect(tile(page, id)).toBeVisible();
	const lightness = await page.evaluate(() => {
		// sRGB → OKLab L (Ottosson), on the colour the browser computed.
		const lin = (c: number) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4);
		const okL = (css: string) => {
			const canvas = document.createElement('canvas');
			canvas.width = canvas.height = 1;
			const context = canvas.getContext('2d')!;
			context.fillStyle = css;
			context.fillRect(0, 0, 1, 1);
			const [r, g, b] = Array.from(context.getImageData(0, 0, 1, 1).data.slice(0, 3)).map((v) => lin(v / 255));
			const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b);
			const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b);
			const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
			return 0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s;
		};
		return Array.from(document.querySelectorAll('[data-testid="workflow-canvas"] .svelte-flow__node:not(.selected) .kf-node-tile')).map((element) => ({
			id: element.closest('.svelte-flow__node')?.getAttribute('data-id'),
			l: okL(getComputedStyle(element).borderTopColor)
		}));
	});
	expect(lightness.length).toBe(IDS.length);
	const dark = lightness.filter((entry) => entry.l < 0.6);
	expect(dark, JSON.stringify(lightness)).toEqual([]);
	// The idle border is the strong border token, around L 0.80.
	for (const entry of lightness) expect(entry.l).toBeGreaterThan(0.7);
});

// FEAT-6m295t criterion 4: the minimap follows the theme's tokens too. It
// appears above twelve nodes; in light its panel is the light card surface,
// and the same canvas in dark draws a different (dark) one.
test('the minimap takes the light card surface in light and the dark one in dark', async ({ page, server }) => {
	const nodes = Array.from({ length: 14 }, (_, i) => node(`n${i}`, `Step ${i}`, 'kilasflow.noOp', i * 220, (i % 3) * 120));
	const connections = nodes.slice(1).map((target, i) => main(`c${i}`, nodes[i].id, target.id));
	const workflow = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'Minimap theme', nodes, connections, settings: {} });
	const panel = async (theme: 'light' | 'dark') => {
		await page.addInitScript((value) => localStorage.setItem('kilasflow.theme', value), theme);
		await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
		await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
		await expect(page.locator('.svelte-flow__minimap')).toBeVisible();
		return page.evaluate(() => {
			const map = document.querySelector('.svelte-flow__minimap');
			const probe = document.createElement('div');
			probe.style.backgroundColor = 'var(--card)';
			document.body.append(probe);
			const card = getComputedStyle(probe).backgroundColor;
			probe.remove();
			// xyflow paints bgColor on the minimap panel itself.
			const painted = map ? getComputedStyle(map).backgroundColor : '';
			return { card, painted };
		});
	};
	const light = await panel('light');
	expect(light.painted, JSON.stringify(light)).toBe(light.card);
	const dark = await panel('dark');
	expect(dark.painted, JSON.stringify(dark)).toBe(dark.card);
	expect(dark.painted).not.toBe(light.painted);
});
