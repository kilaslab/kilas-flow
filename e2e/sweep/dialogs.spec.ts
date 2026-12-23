import { saveWorkflowDocument } from '../fixtures/datastore';
import { createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';
import { audit, canvasTop, doc, flow, focus, main, node, Notes, open, perf, test, tile } from './canvas-lib';

for (const look of [{ key: 'en', o: {} }, { key: 'id-light', o: { locale: 'id' as const, theme: 'light' as const, width: 1280, height: 800 } }]) {
	test(`dialogs ${look.key}`, async ({ page, server, slow }) => {
		const n = new Notes(page, `dialogs-${look.key}`);
		const base = flow(slow.origin) as any;
		const w = await createWorkflow(server.baseURL, base);
		await saveWorkflowDocument(server.baseURL, w.id, { ...base, nodes: base.nodes.slice(0, 3), connections: base.connections.slice(0, 2) } as any);
		await saveWorkflowDocument(server.baseURL, w.id, { ...base, nodes: base.nodes.map((x: any) => (x.id === 'done' ? { ...x, name: 'Tell the team', position: { x: 900, y: 60 } } : x)) } as any);
		const errors = await open(page, server, w.id, look.o);
		await n.step('settings', async () => { await page.getByTestId('workflow-settings-toolbar').click(); await page.waitForTimeout(500); await n.shot('settings', true); const f = await focus(page); const a = await audit(page, '[role="dialog"]'); await page.keyboard.press('Escape'); await page.waitForTimeout(400); return { f, a, after: await focus(page) }; });
		await n.step('settings apply', async () => { await page.getByTestId('workflow-settings-toolbar').click(); await page.waitForTimeout(400); await page.locator('[role="dialog"] input').first().fill('30'); await page.keyboard.press('Enter'); await page.waitForTimeout(400); const o = await page.getByRole('dialog').count(); await n.shot('settings-applied'); if (o) { await page.locator('[role="dialog"] button').last().click(); } return { enterApplied: o === 0, after: await focus(page) }; });
		await n.step('export', async () => { await page.locator('header button', { hasText: /export|ekspor/i }).first().click(); await page.waitForTimeout(600); await n.shot('export', true); const f = await focus(page); const a = await audit(page, '[role="dialog"]'); await page.keyboard.press('Escape'); await page.waitForTimeout(400); return { f, a, after: await focus(page) }; });
		await n.step('discard', async () => { await page.keyboard.press('Control+z'); await page.waitForTimeout(200); await page.getByTestId('undo-toolbar').isDisabled(); });
		await n.step('history', async () => { await page.locator('header button[aria-haspopup="dialog"]').filter({ has: page.locator('svg.lucide-history') }).click(); await page.waitForTimeout(700); await n.shot('history', true); return focus(page); });
		await n.step('history pick', async () => { const rows = page.locator('[data-history-panel] ul li button'); await rows.nth(1).click(); await page.waitForTimeout(900); await n.shot('history-picked', true); return { rows: await rows.count(), a: await audit(page, '[data-history-panel]') }; });
		await n.step('history publish ask', async () => { await page.locator('[data-history-panel] button').filter({ has: page.locator('svg.lucide-upload') }).click(); await page.waitForTimeout(400); await n.shot('history-publish'); const f = await focus(page); await page.keyboard.press('Escape'); await page.waitForTimeout(200); return { f, after: await focus(page) }; });
		await n.step('history restore', async () => { await page.locator('[data-history-panel] button').filter({ has: page.locator('svg.lucide-rotate-ccw') }).click(); await page.waitForTimeout(300); await n.shot('history-restore-ask'); await page.locator('[role="alertdialog"] button').last().click(); await page.waitForTimeout(1200); await n.shot('history-restored', true); return { focus: await focus(page), nodes: await page.locator('.svelte-flow__node').count() }; });
		await n.step('timeline', async () => { await page.locator('header button[aria-haspopup="dialog"]').filter({ has: page.locator('svg.lucide-history') }).click(); await page.waitForTimeout(500); await page.locator('[data-history-panel] [role="tab"]').nth(1).click(); await page.waitForTimeout(500); await n.shot('timeline'); await page.keyboard.press('Escape'); await page.waitForTimeout(400); return focus(page); });
		await n.step('leave guard', async () => { await tile(page, 'manual').click(); await page.keyboard.press('Shift+S'); await page.waitForTimeout(400); await page.locator('a[href="/app/workflows"]').last().click(); await page.waitForTimeout(500); await n.shot('leave', true); const f = await focus(page); await page.keyboard.press('Escape'); await page.waitForTimeout(400); const a = await focus(page); await page.getByTestId('open-executions').click(); await page.waitForTimeout(500); const again = await page.getByTestId('unsaved-leave-dialog').count(); return { f, a, again }; });
		await n.step('save and leave', async () => { await page.getByTestId('unsaved-leave-dialog').locator('button').nth(2).click(); await page.waitForTimeout(1500); return page.url(); });
		n.save(errors);
	});
}

test('conflict', async ({ page, server, slow }) => {
	const n = new Notes(page, 'conflict');
	const base = flow(slow.origin) as any;
	const w = await createWorkflow(server.baseURL, base);
	const errors = await open(page, server, w.id);
	await n.step('conflict', async () => { await tile(page, 'shape').click(); await page.keyboard.press('d'); await saveWorkflowDocument(server.baseURL, w.id, { ...base, name: 'Changed elsewhere' } as any); await page.keyboard.press('Control+s'); await page.waitForTimeout(900); await n.shot('conflict', true); });
	n.save(errors);
});

test('executions tab', async ({ page, server, slow }) => {
	const n = new Notes(page, 'execs');
	const w = await createWorkflow(server.baseURL, flow(slow.origin));
	const bad = await createWorkflow(server.baseURL, doc('Fails halfway', [node('manual', 'Manual Trigger', 'manual', 0, 0), node('load', 'Load orders from the shop', 'jsCode', 280, 0, { mode: 'runOnceForAllItems', jsCode: 'return Array.from({length: 300}, (_, i) => ({ json: { order: i, name: "Customer " + i, note: "n".repeat(80) } }));' }), node('push', 'Push to ledger', 'jsCode', 560, 0, { mode: 'runOnceForAllItems', jsCode: "throw new Error('Ledger rejected order 1042: total is missing a currency');" }), node('done', 'Mark synced', 'noOp', 840, 0)], [main('f1', 'manual', 'load'), main('f2', 'load', 'push'), main('f3', 'push', 'done')]));
	const errors = await open(page, server, w.id, {}, '/executions');
	await n.shot('empty', true);
	for (let i = 0; i < 6; i += 1) await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, bad.id));
	await n.step('list', async () => { await open(page, server, bad.id, {}, '/executions'); await n.shot('list', true); return { a: await audit(page), focus: await focus(page), perf: await perf(page) }; });
	await n.step('pick another', async () => { await perf(page); await page.getByTestId('workflow-run').nth(2).click(); await page.waitForTimeout(60); await n.shot('switching'); await page.waitForTimeout(700); await n.shot('picked'); return { perf: await perf(page), focus: await focus(page) }; });
	await n.step('select node', async () => { await page.locator('[data-testid="execution-canvas"] .svelte-flow__node').nth(1).click(); await page.waitForTimeout(500); await n.shot('replay-node', true); });
	await n.step('scroll over replay canvas', async () => { const box = (await page.getByTestId('execution-canvas').boundingBox())!; const v = await page.locator('.svelte-flow__viewport').getAttribute('style'); await page.mouse.move(box.x + 100, box.y + 60); await page.mouse.wheel(0, 120); await page.waitForTimeout(400); return { v, after: await page.locator('.svelte-flow__viewport').getAttribute('style') }; });
	await n.step('filter none', async () => { await page.getByTestId('workflow-runs-status').click(); await page.waitForTimeout(300); await n.shot('filter-open'); await page.getByRole('option').nth(2).click(); await page.waitForTimeout(600); await n.shot('filter'); return focus(page); });
	await n.step('buttons', async () => { await open(page, server, bad.id, {}, '/executions'); return page.locator('main button, main a').evaluateAll((b) => b.map((x) => (x.getAttribute('aria-label') ?? x.textContent ?? '').trim().replace(/\s+/g, ' ').slice(0, 50))); });
	await n.step('debug in editor', async () => { await page.getByRole('link', { name: /debug|copy to editor/i }).or(page.getByRole('button', { name: /debug|copy to editor/i })).first().click(); await page.waitForTimeout(1500); await n.shot('debug', true); return { url: page.url(), top: await canvasTop(page) }; });
	await n.step('retry', async () => { await open(page, server, bad.id, {}, '/executions'); await page.getByRole('button', { name: /retry/i }).first().click(); await page.waitForTimeout(500); await n.shot('retry'); await page.waitForTimeout(1500); await n.shot('retried'); });
	await n.step('phone', async () => { await page.setViewportSize({ width: 390, height: 844 }); await page.waitForTimeout(500); await n.shot('phone', true); });
	n.save(errors);
});
