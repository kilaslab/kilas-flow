import { createWorkflow } from '../helpers/seed';
import { canvas, chain, frames, Notes, open, perf, test, tile, viewport } from './canvas-lib';

test.describe.configure({ mode: 'serial' });
for (const size of [10, 100, 300]) {
	test(`speed ${size}`, async ({ page, server }) => {
		const n = new Notes(page, `speed-${size}`);
		const w = await createWorkflow(server.baseURL, chain(`Chain ${size}`, size));
		const start = Date.now();
		const errors = await open(page, server, w.id);
		await n.step('open', async () => ({ wall: Date.now() - start, perf: await perf(page) }));
		await n.step('time to tiles', async () => { const t = Date.now(); await page.reload(); await page.waitForSelector('.svelte-flow__node'); return Date.now() - t; });
		await page.waitForTimeout(800);
		const box = (await canvas(page).boundingBox())!;
		const mid = { x: box.x + box.width / 2, y: box.y + box.height / 2 };
		await n.step('wheel pan', () => frames(page, async () => { await page.mouse.move(mid.x, mid.y); for (let i = 0; i < 40; i += 1) { await page.mouse.wheel(i % 20 < 10 ? 30 : -30, 10); await page.waitForTimeout(16); } }));
		await n.step('wheel zoom', () => frames(page, async () => { await page.keyboard.down('Control'); for (let i = 0; i < 30; i += 1) { await page.mouse.wheel(0, i < 15 ? -60 : 60); await page.waitForTimeout(16); } await page.keyboard.up('Control'); }));
		await n.step('mouse pan', async () => { const v = await viewport(page); const f = await frames(page, async () => { await page.mouse.move(box.x + 200, box.y + 30); await page.mouse.down(); for (let i = 0; i < 40; i += 1) { await page.mouse.move(box.x + 200 + i * 6, box.y + 30 + i * 3); await page.waitForTimeout(8); } await page.mouse.up(); }); return { f, moved: v !== (await viewport(page)) }; });
		await n.step('fit', () => frames(page, async () => { await page.keyboard.press('1'); await page.waitForTimeout(500); }));
		const first = tile(page, 'n2').locator('.kf-node-tile');
		await n.step('select opens inspector', async () => { await perf(page); const f = await frames(page, async () => { await first.click(); await page.waitForTimeout(500); }); return { f, perf: await perf(page) }; });
		await n.step('select another', () => frames(page, async () => { await tile(page, 'n4').locator('.kf-node-tile').click(); await page.waitForTimeout(400); }));
		await n.step('drag a node', async () => { await perf(page); const b = (await tile(page, 'n4').locator('.kf-node-tile').boundingBox())!; const f = await frames(page, async () => { await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2); await page.mouse.down(); for (let i = 0; i < 50; i += 1) { await page.mouse.move(b.x + b.width / 2 + i * 3, b.y + b.height / 2 + i); await page.waitForTimeout(8); } await page.mouse.up(); await page.waitForTimeout(200); }); return { f, perf: await perf(page) }; });
		await n.step('typing in the inspector', async () => { await perf(page); await page.getByTestId('node-inspector').locator('input:not([disabled]), textarea').nth(1).focus(); const f = await frames(page, async () => { await page.keyboard.type('hello world this is typing', { delay: 30 }); }); return { f, perf: await perf(page) }; });
		await n.step('open node view', () => frames(page, async () => { await tile(page, 'n4').locator('.kf-node-tile').dblclick(); await page.waitForTimeout(600); }));
		await n.step('close node view', async () => { await n.shot('node-view'); return frames(page, async () => { await page.keyboard.press('Escape'); await page.waitForTimeout(500); }); });
		await n.step('open picker', () => frames(page, async () => { await page.getByTestId('toolbar-add-step').click(); await page.waitForTimeout(500); }));
		await n.step('close picker', () => frames(page, async () => { await page.keyboard.press('Escape'); await page.waitForTimeout(400); }));
		await n.step('select all', () => frames(page, async () => { await canvas(page).click({ position: { x: 5, y: 5 } }); await page.keyboard.press('Control+a'); await page.waitForTimeout(500); }));
		await n.step('drag all', async () => { const b = (await page.locator('.svelte-flow__node').nth(3).locator('.kf-node-tile').boundingBox())!; return frames(page, async () => { await page.mouse.move(b.x + 10, b.y + 10); await page.mouse.down(); for (let i = 0; i < 30; i += 1) { await page.mouse.move(b.x + 10 + i * 3, b.y + 10 + i); await page.waitForTimeout(8); } await page.mouse.up(); await page.waitForTimeout(200); }); });
		await n.step('undo', () => frames(page, async () => { await page.keyboard.press('Control+z'); await page.waitForTimeout(300); }));
		await n.step('tidy', () => frames(page, async () => { await page.getByTestId('tidy-up').click(); await page.waitForTimeout(700); }));
		await n.step('execute', async () => { await perf(page); const f = await frames(page, async () => { await page.getByTestId('canvas-execute').click(); await page.waitForTimeout(4000); }); return { f, perf: await perf(page) }; });
		await n.shot('end');
		n.save(errors);
	});
}

test.describe('touch', () => {
	test.use({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 844 } });
	test('touch', async ({ page, server, context }) => {
		const n = new Notes(page, 'touch');
		const w = await createWorkflow(server.baseURL, chain('Phone flow', 4));
		const errors = await open(page, server, w.id, { width: 390, height: 844 });
		await n.shot('idle');
		const cdp = await context.newCDPSession(page);
		const touch = async (type: string, points: { x: number; y: number }[]) => cdp.send('Input.dispatchTouchEvent', { type: type as any, touchPoints: points });
		await n.step('one finger pan', async () => { const v = await viewport(page); await touch('touchStart', [{ x: 200, y: 200 }]); for (let i = 1; i < 10; i += 1) { await touch('touchMove', [{ x: 200 + i * 8, y: 200 + i * 5 }]); await page.waitForTimeout(16); } await touch('touchEnd', []); await page.waitForTimeout(200); return [v, await viewport(page)]; });
		await n.step('pinch', async () => { const v = await viewport(page); await touch('touchStart', [{ x: 160, y: 300 }, { x: 220, y: 300 }]); for (let i = 1; i < 10; i += 1) { await touch('touchMove', [{ x: 160 - i * 8, y: 300 }, { x: 220 + i * 8, y: 300 }]); await page.waitForTimeout(16); } await touch('touchEnd', []); await page.waitForTimeout(200); return [v, await viewport(page)]; });
		await n.step('fit', async () => { await page.getByTestId('fit-view').tap(); await page.waitForTimeout(500); await n.shot('fit'); });
		await n.step('tap node', async () => { await tile(page, 'n1').tap(); await page.waitForTimeout(600); await n.shot('tapped'); });
		await n.step('close', async () => { await page.keyboard.press('Escape'); await page.waitForTimeout(400); await n.shot('closed'); });
		n.save(errors);
	});
});
