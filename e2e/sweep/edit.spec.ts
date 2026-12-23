import { createWorkflow } from '../helpers/seed';
import { canvas, canvasTop, doc, flow, focus, main, node, Notes, open, perf, positions, test, tile, viewport } from './canvas-lib';

const edges = (page: any) => page.locator('.svelte-flow__edge').count();
const count = (page: any) => page.locator('.svelte-flow__node').count();
const selected = (page: any) => page.locator('.svelte-flow__node.selected').count();
const settleUi = (page: any) => page.waitForTimeout(350);
async function drag(page: any, from: { x: number; y: number }, to: { x: number; y: number }) {
	await page.mouse.move(from.x, from.y); await page.mouse.down();
	for (let i = 1; i <= 8; i += 1) await page.mouse.move(from.x + ((to.x - from.x) * i) / 8, from.y + ((to.y - from.y) * i) / 8);
	await page.mouse.up();
}
const centre = async (locator: any) => { const b = await locator.boundingBox(); return { x: b.x + b.width / 2, y: b.y + b.height / 2 }; };

test.use({ permissions: ['clipboard-read', 'clipboard-write'] });

test('first step and adding', async ({ page, server }) => {
	const n = new Notes(page, 'edit-add');
	const w = await createWorkflow(server.baseURL, doc('First flow', []));
	const errors = await open(page, server, w.id);
	await n.step('empty focus', () => focus(page));
	await n.step('open picker', async () => { await page.getByRole('button', { name: 'Add first workflow step' }).click(); await settleUi(page); await n.shot('picker'); return focus(page); });
	await n.step('escape picker', async () => { await page.keyboard.press('Escape'); await settleUi(page); return focus(page); });
	await n.step('pick manual', async () => {
		await page.getByRole('button', { name: 'Add first workflow step' }).click(); await settleUi(page);
		await page.keyboard.type('manual'); await settleUi(page); await page.keyboard.press('Enter'); await settleUi(page); await n.shot('first-node'); return { focus: await focus(page), count: await count(page) };
	});
	await n.step('plus of port', async () => {
		await page.locator('[data-add-step]').first().click(); await settleUi(page);
		await page.keyboard.type('edit fields'); await settleUi(page); await page.keyboard.press('Enter'); await settleUi(page);
		await n.shot('second-node'); return { focus: await focus(page), count: await count(page), edges: await edges(page), vp: await viewport(page) };
	});
	await n.step('drop a wire', async () => {
		const handle = page.locator('.svelte-flow__node').last().locator('.svelte-flow__handle-right');
		const from = await centre(handle);
		await page.mouse.move(from.x, from.y); await page.mouse.down(); await page.mouse.move(from.x + 60, from.y + 90, { steps: 6 }); await n.shot('wire-in-air'); await page.mouse.move(from.x + 140, from.y + 150, { steps: 4 }); await page.mouse.up(); await settleUi(page);
		await n.shot('wire-dropped-picker');
		await page.keyboard.type('no op'); await settleUi(page); await page.keyboard.press('Enter'); await settleUi(page); await n.shot('wire-dropped-node');
		return { focus: await focus(page), count: await count(page), edges: await edges(page) };
	});
	await n.step('tab adds after selection', async () => { await page.keyboard.press('Escape'); await tile(page, (await page.locator('.svelte-flow__node').last().getAttribute('data-id'))!).click(); await page.keyboard.press('Tab'); await settleUi(page); const f = await focus(page); await page.keyboard.press('Escape'); await settleUi(page); return { f, after: await focus(page) }; });
	await n.step('undo all', async () => { await canvas(page).click({ position: { x: 40, y: 200 } }); const log = []; for (let i = 0; i < 4; i += 1) { await page.keyboard.press('Control+z'); await page.waitForTimeout(150); log.push([await count(page), await edges(page)]); } return log; });
	await n.step('redo all', async () => { const log = []; for (let i = 0; i < 4; i += 1) { await page.keyboard.press('Control+Shift+z'); await page.waitForTimeout(150); log.push([await count(page), await edges(page)]); } return log; });
	n.save(errors);
});

test('move select copy', async ({ page, server, slow, context }) => {
	const n = new Notes(page, 'edit-move');
	const w = await createWorkflow(server.baseURL, flow(slow.origin));
	const other = await createWorkflow(server.baseURL, doc('Other flow', [node('m', 'Manual Trigger', 'manual', 0, 0)]));
	const errors = await open(page, server, w.id);
	const top = await canvasTop(page);
	await n.step('drag one', async () => { const a = await positions(page); const c = await centre(tile(page, 'shape').locator('.kf-node-tile')); await drag(page, c, { x: c.x + 40, y: c.y + 120 }); await settleUi(page); const b = await positions(page); await n.shot('dragged'); return { a, b, focus: await focus(page), inspector: await page.getByTestId('node-inspector').count() }; });
	await n.step('undo drag', async () => { await page.keyboard.press('Control+z'); await settleUi(page); return positions(page); });
	await n.step('click without moving makes no history', async () => { await tile(page, 'done').click(); await settleUi(page); return { undoDisabled: await page.getByTestId('undo-toolbar').isDisabled(), state: await page.locator('header').innerText() }; });
	await n.step('box select with shift', async () => {
		await canvas(page).click({ position: { x: 40, y: 300 } }); await settleUi(page);
		await page.keyboard.down('Shift'); const box = (await canvas(page).boundingBox())!; await drag(page, { x: box.x + 30, y: box.y + 200 }, { x: box.x + box.width - 60, y: box.y + box.height - 160 }); await page.keyboard.up('Shift'); await settleUi(page);
		await n.shot('box-selected'); return { selected: await selected(page), inspector: await page.getByTestId('node-inspector').count(), focus: await focus(page) };
	});
	await n.step('drag many', async () => { const a = await positions(page); const c = await centre(page.locator('.svelte-flow__selection-wrapper')); await drag(page, c, { x: c.x, y: c.y + 60 }); await settleUi(page); const b = await positions(page); await n.shot('dragged-many'); await page.keyboard.press('Control+z'); await settleUi(page); return { a, b, undone: await positions(page) }; });
	await n.step('plain drag on the pane', async () => { const v = await viewport(page); const box = (await canvas(page).boundingBox())!; await drag(page, { x: box.x + 100, y: box.y + 120 }, { x: box.x + 260, y: box.y + 220 }); await settleUi(page); return { before: v, after: await viewport(page), selected: await selected(page) }; });
	await n.step('copy', async () => { await page.keyboard.press('Control+a'); await settleUi(page); await n.shot('all-selected'); await page.keyboard.press('Control+c'); await settleUi(page); await n.shot('copied'); return { canvasMoved: (await canvasTop(page)) - top, clip: (await page.evaluate(() => navigator.clipboard.readText())).slice(0, 80) }; });
	await n.step('paste', async () => { await page.keyboard.press('Control+v'); await settleUi(page); await n.shot('pasted'); return { count: await count(page), edges: await edges(page), selected: await selected(page), moved: (await canvasTop(page)) - top }; });
	await n.step('undo paste', async () => { await page.keyboard.press('Control+z'); await settleUi(page); return { count: await count(page), moved: (await canvasTop(page)) - top, selected: await selected(page) }; });
	await n.step('duplicate', async () => { await tile(page, 'shape').click(); await page.keyboard.press('Control+d'); await settleUi(page); await n.shot('duplicated'); return { count: await count(page), selected: await selected(page), moved: (await canvasTop(page)) - top }; });
	await n.step('cut', async () => { await page.keyboard.press('Control+x'); await settleUi(page); await n.shot('cut'); return { count: await count(page), focus: await focus(page) }; });
	await n.step('paste in another tab', async () => { const second = await context.newPage(); await open(second, server, other.id); await second.locator('.svelte-flow__pane').click({ position: { x: 60, y: 60 } }); await second.keyboard.press('Control+v'); await settleUi(second); const c = await count(second); await second.close(); return c; });
	await n.step('delete middle bridges', async () => { await page.bringToFront(); await tile(page, 'shape').click(); await page.keyboard.press('Delete'); await settleUi(page); await n.shot('deleted'); return { count: await count(page), edges: await edges(page), focus: await focus(page), moved: (await canvasTop(page)) - top }; });
	await n.step('undo delete', async () => { await page.keyboard.press('Control+z'); await settleUi(page); return { count: await count(page), edges: await edges(page) }; });
	await n.step('disable D', async () => { await tile(page, 'shape').click(); await page.keyboard.press('d'); await settleUi(page); await n.shot('disabled'); return tile(page, 'shape').locator('[data-disabled]').count(); });
	await n.step('pin P', async () => { await page.keyboard.press('p'); await settleUi(page); await n.shot('pin'); const f = await focus(page); await page.keyboard.press('Escape'); await settleUi(page); return { f, after: await focus(page) }; });
	await n.step('rename F2', async () => { await tile(page, 'done').click(); await page.keyboard.press('F2'); await settleUi(page); await n.shot('rename'); await page.keyboard.type('All finished'); await page.keyboard.press('Enter'); await settleUi(page); return { focus: await focus(page), name: await tile(page, 'done').innerText() }; });
	await n.step('rename title', async () => { await page.getByTestId('workflow-title').click(); await page.keyboard.type('A very long workflow name that people really do write in practice'); await page.keyboard.press('Enter'); await settleUi(page); await n.shot('title'); return focus(page); });
	await n.step('save', async () => { await page.keyboard.press('Control+s'); await page.waitForTimeout(150); await n.shot('saving'); await page.waitForTimeout(700); await n.shot('saved'); return { focus: await focus(page), state: await page.locator('header').innerText() }; });
	await n.step('perf', () => perf(page));
	n.save(errors);
});

test('wires and menus', async ({ page, server }) => {
	const n = new Notes(page, 'edit-wires');
	const w = await createWorkflow(server.baseURL, doc('Wires', [
		node('a', 'Manual Trigger', 'manual', 0, 0), node('b', 'First', 'set', 280, 0), node('c', 'Second', 'set', 560, 0), node('d', 'Third', 'set', 560, 220), node('e', 'Lone', 'set', 280, 220)
	], [main('ab', 'a', 'b'), main('bc', 'b', 'c')]));
	const errors = await open(page, server, w.id);
	const edge = (id: string) => page.locator(`.svelte-flow__edge[data-id="${id}"]`);
	const mid = async (id: string) => page.evaluate((i) => { const p = document.querySelector(`.svelte-flow__edge[data-id="${i}"] path`) as SVGPathElement; const q = p.getPointAtLength(p.getTotalLength() / 2); const c = p.getScreenCTM()!; return { x: q.x * c.a + c.e, y: q.y * c.d + c.f }; }, id);
	await n.step('connect', async () => { const from = await centre(tile(page, 'b').locator('.svelte-flow__handle-right')); const to = await centre(tile(page, 'd').locator('.svelte-flow__handle-left')); await page.mouse.move(from.x, from.y); await page.mouse.down(); await page.mouse.move(to.x - 60, to.y - 20, { steps: 8 }); await n.shot('connecting'); await page.mouse.move(to.x, to.y, { steps: 4 }); await n.shot('connecting-over'); await page.mouse.up(); await settleUi(page); return edges(page); });
	await n.step('connect dropped on the body of a node', async () => { const from = await centre(tile(page, 'e').locator('.svelte-flow__handle-right')); const to = await centre(tile(page, 'd').locator('.kf-node-tile')); await drag(page, from, to); await settleUi(page); await n.shot('dropped-on-body'); const r = { edges: await edges(page), picker: await page.getByRole('dialog').count() }; await page.keyboard.press('Escape'); await settleUi(page); return r; });
	await n.step('hover wire', async () => { const p = await mid('ab'); await page.mouse.move(p.x, p.y + 3); await settleUi(page); await n.shot('wire-hover'); });
	await n.step('click wire', async () => { const p = await mid('bc'); await page.mouse.move(p.x - 25, p.y, { steps: 3 }); await page.mouse.click(p.x - 25, p.y); await settleUi(page); await n.shot('wire-selected'); return { sel: await page.locator('.svelte-flow__edge.selected').count(), focus: await focus(page) }; });
	await n.step('reconnect end', async () => { const end = await centre(tile(page, 'c').locator('.svelte-flow__handle-left')); const to = await centre(tile(page, 'd').locator('.svelte-flow__handle-left')); const before = await edges(page); await drag(page, end, to); await settleUi(page); await n.shot('reconnect'); const r = { before, after: await edges(page), dialog: await page.getByRole('dialog').count() }; await page.keyboard.press('Escape'); return r; });
	await n.step('delete wire', async () => { const p = await mid('bc'); await page.mouse.click(p.x - 25, p.y); const before = await edges(page); await page.keyboard.press('Delete'); await settleUi(page); return { before, after: await edges(page), focus: await focus(page) }; });
	await n.step('context node', async () => { await tile(page, 'b').click({ button: 'right' }); await settleUi(page); await n.shot('menu-node'); const f = await focus(page); await page.keyboard.press('Escape'); await settleUi(page); return { f, after: await focus(page) }; });
	await n.step('context pane', async () => { let native = false; await page.evaluate(() => { (window as any).__ctx = []; document.addEventListener('contextmenu', (e) => (window as any).__ctx.push(e.defaultPrevented)); }); await canvas(page).click({ button: 'right', position: { x: 60, y: 300 } }); await settleUi(page); native = !(await page.evaluate(() => (window as any).__ctx.at(-1))); await n.shot('menu-pane'); return { browserMenuOpens: native, menus: await page.getByRole('menu').count() }; });
	await n.step('context wire', async () => { await page.keyboard.press('Escape'); const p = await mid('ab'); await page.mouse.click(p.x - 25, p.y, { button: 'right' }); await settleUi(page); await n.shot('menu-wire'); return { browserMenuOpens: !(await page.evaluate(() => (window as any).__ctx.at(-1))), menus: await page.getByRole('menu').count() }; });
	await n.step('context selection', async () => { await page.keyboard.press('Escape'); await page.keyboard.down('Shift'); const box = (await canvas(page).boundingBox())!; await drag(page, { x: box.x + 20, y: box.y + 60 }, { x: box.x + box.width - 60, y: box.y + box.height - 120 }); await page.keyboard.up('Shift'); await settleUi(page); const c = await centre(page.locator('.svelte-flow__selection-wrapper')); await page.mouse.click(c.x, c.y, { button: 'right' }); await settleUi(page); await n.shot('menu-selection'); return { sel: await selected(page), browserMenuOpens: !(await page.evaluate(() => (window as any).__ctx.at(-1))), menus: await page.getByRole('menu').count() }; });
	await n.step('tidy', async () => { await page.keyboard.press('Escape'); await page.getByTestId('tidy-up').click(); await page.waitForTimeout(600); await n.shot('tidied'); return positions(page); });
	await n.step('sticky', async () => { await canvas(page).click({ position: { x: 40, y: 40 } }); await page.keyboard.press('Shift+S'); await page.waitForTimeout(500); await n.shot('sticky-added'); return { focus: await focus(page), notes: await page.getByTestId('sticky-note').count() }; });
	await n.step('sticky dblclick', async () => { await page.keyboard.press('Escape'); await page.getByTestId('sticky-note').first().dblclick({ position: { x: 30, y: 40 } }); await page.waitForTimeout(500); await n.shot('sticky-dbl'); return focus(page); });
	await n.step('zoom keys', async () => { await page.keyboard.press('Escape'); await settleUi(page); await canvas(page).click({ position: { x: 40, y: 40 } }); const log: string[] = []; for (const k of ['+', '-', '0', '1']) { await page.keyboard.press(k); await page.waitForTimeout(500); log.push(`${k} ${await viewport(page)}`); } return log; });
	await n.step('shortcuts dialog', async () => { await page.keyboard.press('?'); await settleUi(page); await n.shot('shortcuts'); const f = await focus(page); await page.keyboard.press('Escape'); await settleUi(page); const still = await page.locator('#shortcut-title').count(); if (still) await page.getByRole('button', { name: 'Close', exact: true }).click(); return { f, escapeCloses: still === 0, after: await focus(page) }; });
	await n.step('shortcuts from the button', async () => { await page.getByRole('button', { name: 'Keyboard shortcuts' }).click(); await settleUi(page); const f = await focus(page); await page.keyboard.press('Tab'); const t = await focus(page); await page.keyboard.press('Escape'); await settleUi(page); const still = await page.locator('#shortcut-title').count(); if (still) await page.getByRole('button', { name: 'Close', exact: true }).click(); return { f, t, still, after: await focus(page) }; });
	n.save(errors);
});
