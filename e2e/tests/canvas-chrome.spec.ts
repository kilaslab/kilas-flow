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
