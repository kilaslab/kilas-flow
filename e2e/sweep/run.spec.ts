import { createWorkflow, blockedChatWorkflowDocument } from '../helpers/seed';
import { agentDoc, audit, canvasTop, doc, flow, focus, main, node, Notes, open, perf, prepare, test, tile } from './canvas-lib';

test('run and fail', async ({ page, server, slow }) => {
	const n = new Notes(page, 'run');
	const w = await createWorkflow(server.baseURL, flow(slow.origin));
	const errors = await open(page, server, w.id);
	const top = await canvasTop(page);
	await perf(page);
	await n.step('execute', async () => {
		const tops: number[] = [];
		await page.getByTestId('canvas-execute').click();
		for (let i = 0; i < 10; i += 1) { await page.waitForTimeout(120); tops.push((await canvasTop(page)) - top); if (i === 3) await n.shot('running', true); }
		await page.waitForTimeout(1200); await n.shot('ran', true);
		return { tops, end: (await canvasTop(page)) - top, perf: await perf(page), focus: await focus(page) };
	});
	await n.step('audit after run', () => audit(page));
	await n.step('select after run', async () => { await tile(page, 'load').click(); await page.waitForTimeout(500); await n.shot('ran-selected'); });
	await n.step('edit makes it stale', async () => { await page.keyboard.press('d'); await page.waitForTimeout(300); await n.shot('stale'); await page.keyboard.press('d'); });
	await n.step('run a single step', async () => { await tile(page, 'shape').click(); await page.waitForTimeout(400); await page.locator('[data-run-step="shape"]').click(); await page.waitForTimeout(1800); await n.shot('single-step'); return focus(page); });
	const bad = await createWorkflow(server.baseURL, doc('Fails halfway', [node('manual', 'Manual Trigger', 'manual', 0, 0), node('load', 'Load orders', 'jsCode', 280, 0, { mode: 'runOnceForAllItems', jsCode: 'return [{ json: { order: 1042 } }];' }), node('push', 'Push to ledger', 'jsCode', 560, 0, { mode: 'runOnceForAllItems', jsCode: "throw new Error('Ledger rejected order 1042: total is missing a currency');" }), node('done', 'Mark synced', 'noOp', 840, 0)], [main('f1', 'manual', 'load'), main('f2', 'load', 'push'), main('f3', 'push', 'done')]));
	await open(page, server, bad.id);
	await n.step('failed run', async () => { await page.getByTestId('canvas-execute').click(); await page.waitForTimeout(2500); await n.shot('failed', true); return { moved: (await canvasTop(page)) - top, focus: await focus(page) }; });
	await n.step('failed node opened', async () => { await tile(page, 'push').click(); await page.waitForTimeout(500); await n.shot('failed-selected'); });
	const blocked = await createWorkflow(server.baseURL, doc('Refused', [node('manual', 'Manual Trigger', 'manual', 0, 0), node('h', 'Call CRM', 'httpRequest', 280, 0), node('g', 'Call shop', 'httpRequest', 560, 0)], [main('f1', 'manual', 'h'), main('f2', 'h', 'g')]));
	await open(page, server, blocked.id);
	await n.shot('blocked-idle');
	await n.step('refused run', async () => { await page.getByTestId('canvas-execute').click(); await page.waitForTimeout(900); await n.shot('refused', true); return (await canvasTop(page)) - top; });
	await n.step('activate refused', async () => { await page.getByTestId('editor-active-switch').click(); await page.waitForTimeout(900); await n.shot('activate-refused'); return { moved: (await canvasTop(page)) - top, checked: await page.getByTestId('editor-active-switch').getAttribute('aria-checked') }; });
	const long = await createWorkflow(server.baseURL, flow(slow.origin.replace(/$/, ''), 'Slow run'));
	await n.step('stop while running', async () => { await open(page, server, long.id); await page.getByTestId('canvas-execute').click(); await page.waitForTimeout(200); await n.shot('mid-run', true); await page.getByTestId('canvas-execute').click(); await page.waitForTimeout(900); await n.shot('stopped', true); return { buttons: await page.locator('button').evaluateAll((b) => b.map((x) => (x.getAttribute('aria-label') ?? x.textContent ?? '').trim()).filter((t) => /stop|cancel|running/i.test(t))) }; });
	const trig = await createWorkflow(server.baseURL, doc('Hook', [node('h', 'Webhook', 'webhook', 0, 0), node('s', 'Reply', 'set', 280, 0)], [main('c', 'h', 's')]));
	await n.step('activate', async () => { await open(page, server, trig.id); await page.getByTestId('editor-active-switch').click(); await page.waitForTimeout(900); await n.shot('activated'); return canvasTop(page); });
	await n.step('activate blocked by dirty', async () => { await tile(page, 's').click(); await page.keyboard.press('d'); await page.waitForTimeout(400); await n.shot('dirty-active'); return { disabled: await page.getByTestId('editor-active-switch').isDisabled() }; });
	await n.step('webhook execute', async () => { await page.getByTestId('canvas-execute').click(); await page.waitForTimeout(500); await n.shot('sample-dialog'); const f = await focus(page); await page.keyboard.press('Escape'); await page.waitForTimeout(400); return { f, after: await focus(page) }; });
	n.save(errors);
});

test('chat and logs', async ({ page, server, model }) => {
	const n = new Notes(page, 'chat');
	const w = await createWorkflow(server.baseURL, agentDoc('Customer support agent', model.baseURL));
	model.chunkDelayMs = 60;
	model.script = (t: string) => t.includes('long') ? Array.from({ length: 120 }, (_, i) => (i % 10 === 0 ? `\n\n### Part ${i / 10}\n\n` : `- line ${i} with some more words in it, a link https://example.com/${i}\n`)) : ['Here is ', 'the **answer**:\n\n', '| Item | Price |\n|---|---|\n| Tea | 5.000 |\n', '\n```js\nconst a = 1;\n```\n', 'Anything else?'];
	const errors = await open(page, server, w.id);
	await n.step('open chat', async () => { await page.getByTestId('workflow-chat-button').click(); await page.waitForTimeout(500); await n.shot('open', true); return focus(page); });
	await n.step('send', async () => { await perf(page); await page.getByTestId('workflow-chat-input').fill('What do you sell?'); await page.keyboard.press('Enter'); await page.waitForTimeout(350); await n.shot('streaming', true); await page.waitForTimeout(3000); await n.shot('answered', true); return { perf: await perf(page), focus: await focus(page) }; });
	await n.step('long', async () => { await page.getByTestId('workflow-chat-input').fill('a long one please'); await page.keyboard.press('Enter'); await page.waitForTimeout(3500); await n.shot('long-streaming'); const at = await page.getByTestId('workflow-chat-messages').evaluate((e) => [e.scrollTop + e.clientHeight, e.scrollHeight]); await page.waitForTimeout(7500); await n.shot('long-answered'); return { at, perf: await perf(page) }; });
	await n.step('audit', () => audit(page));
	await n.step('scroll up while streaming', async () => { await page.getByTestId('workflow-chat-input').fill('another long one'); await page.keyboard.press('Enter'); await page.waitForTimeout(2000); await page.getByTestId('workflow-chat-messages').hover(); await page.mouse.wheel(0, -400); await page.waitForTimeout(300); const a = await page.getByTestId('workflow-chat-messages').evaluate((e) => e.scrollTop); await page.waitForTimeout(800); const b = await page.getByTestId('workflow-chat-messages').evaluate((e) => e.scrollTop); await page.waitForTimeout(7000); return { a, b }; });
	await n.step('escape', async () => { await page.getByTestId('workflow-chat-input').focus(); await page.keyboard.press('Escape'); await page.waitForTimeout(300); return focus(page); });
	await n.step('resize dock', async () => { await page.getByTestId('logs-dock-toggle').click(); await page.waitForTimeout(300); const g = (await page.getByTestId('logs-dock-resize').boundingBox())!; await page.mouse.move(700, g.y + 4); await n.shot('grip-hover'); await page.mouse.down(); await page.mouse.move(700, 200, { steps: 10 }); await page.mouse.up(); await page.waitForTimeout(300); await n.shot('dock-tall'); return page.getByTestId('logs-dock').boundingBox(); });
	await n.step('narrow 1280', async () => { await page.setViewportSize({ width: 1280, height: 800 }); await page.waitForTimeout(400); await n.shot('1280'); });
	const blocked = await createWorkflow(server.baseURL, blockedChatWorkflowDocument('Blocked chat'));
	await n.step('blocked', async () => { await page.setViewportSize({ width: 1440, height: 900 }); await page.goto(`${server.baseURL}/app/workflows/${blocked.id}`); await page.waitForTimeout(1200); if (!(await page.getByTestId('workflow-chat-input').count())) await page.getByTestId('workflow-chat-button').click(); await page.waitForTimeout(300); await page.getByTestId('workflow-chat-input').fill('hello'); await page.keyboard.press('Enter'); await page.waitForTimeout(1500); await n.shot('blocked'); });
	await n.step('phone', async () => { await page.setViewportSize({ width: 390, height: 844 }); await page.waitForTimeout(500); await n.shot('phone', true); return audit(page); });
	model.chunkDelayMs = 0;
	n.save(errors);
});
