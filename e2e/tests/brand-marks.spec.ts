import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// A node that talks to a known service draws that service's own logo, on the
// canvas and in the picker, instead of a generic glyph; a generic node keeps
// its glyph on the tile.

test('brand nodes draw their logos on the canvas and in the picker, generic nodes keep their glyph', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'E2E Brand Marks',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'db', name: 'Orders table', type: 'kilasflow.supabase', typeVersion: 1, position: { x: 240, y: 0 }, parameters: {} },
			{ id: 'gem', name: 'Ask Gemini', type: 'kilasflow.googleGemini', typeVersion: 1, position: { x: 480, y: 0 }, parameters: {} },
			{ id: 'set', name: 'Shape', type: 'kilasflow.set', typeVersion: 1, position: { x: 720, y: 0 }, parameters: {} }
		],
		connections: [
			{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'db', port: 'main' } },
			{ id: 'c2', kind: 'main', source: { nodeId: 'db', port: 'main' }, target: { nodeId: 'gem', port: 'main' } },
			{ id: 'c3', kind: 'main', source: { nodeId: 'gem', port: 'main' }, target: { nodeId: 'set', port: 'main' } }
		],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const node = (id: string) => page.locator(`[data-testid="workflow-canvas"] .svelte-flow__node[data-id="${id}"]`);
	await expect(node('set')).toBeVisible();

	// A one-colour logo is an inline path in the brand's own colour.
	const supabase = node('db').locator('svg[data-brand-mark="supabase"] path');
	await expect(supabase).toHaveCount(1);
	expect(await supabase.evaluate((path) => getComputedStyle(path).fill)).toBe('rgb(63, 207, 142)');

	// A full-colour logo is an image that actually decoded.
	const gemini = node('gem').locator('img[data-brand-mark="gemini"]');
	await expect(gemini).toBeVisible();
	await expect.poll(() => gemini.evaluate((img) => (img as HTMLImageElement).naturalWidth)).toBeGreaterThan(0);

	// A generic node keeps its family glyph, a lucide icon at 20 px on the
	// 68 px tile (FEAT-38je8w), whatever the canvas zoom.
	const glyph = node('set').locator('svg[style*="--node-accent"]').first();
	await expect(glyph).toBeVisible();
	const box = (await glyph.boundingBox())!;
	const tile = (await node('set').locator('.kf-node-tile').boundingBox())!;
	expect(box.width / tile.width).toBeCloseTo(20 / 68, 1);
	await expect(node('set').locator('[data-brand-mark]')).toHaveCount(0);

	// The picker draws the same logo beside the node's name.
	await page.getByRole('button', { name: 'Add step' }).click();
	const picker = page.getByTestId('node-picker');
	await expect(picker).toBeVisible();
	await picker.locator('#node-picker-search').fill('Supabase');
	const row = picker.getByRole('option').filter({ hasText: 'Supabase' }).first();
	await expect(row).toBeVisible();
	await expect(row.locator('svg[data-brand-mark="supabase"]')).toHaveCount(1);
});
