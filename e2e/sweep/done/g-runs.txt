import { runWorkflow, waitForExecution } from '../helpers/seed';
import { flow, n, scene, wire } from './hunt';

const ODD = `const deep = {}; let at = deep; for (let i = 0; i < 40; i++) { at.next = { i }; at = at.next; }
return [
 { json: { a: null, b: '', c: undefined, d: 0, e: false, html: '<script>alert(1)</script><b>bold</b>', url: 'https://example.com/x', long: 'y'.repeat(5000), arr: [], obj: {}, 'key with space': 1, 'tanggal': new Date(0), deep, 'اسم': 'مرحبا', emoji: '👩‍👩‍👧', nl: 'a\\nb\\tc', big: 12345678901234567890, neg: -0.1 } },
 { json: { a: [1, [2, [3]]], b: { c: { d: 'x' } }, extra: 'only here' } },
 { json: {} }
]`;

scene('odd-run-data', async (h) => {
	const p = h.page;
	const id = await h.make(flow('Odd data', [n('m', 'Manual Trigger', 'manual', 0, 0), n('odd', 'Odd', 'jsCode', 240, 0, { mode: 'runOnceForAllItems', jsCode: ODD }), n('z', 'After', 'noOp', 480, 0), n('file', 'File', 'jsCode', 480, 200, { mode: 'runOnceForAllItems', jsCode: "return [{json:{x:1},binary:{data:await this.helpers.prepareBinaryData(Buffer.from('hello, dunia'),'halo dunia ✓.txt','text/plain')}}]" })], [wire('m', 'odd'), wire('odd', 'z'), wire('odd', 'file')]));
	await h.open(id);
	await p.getByTestId('toolbar-run').click();
	await p.waitForTimeout(3000);
	h.log(`notes ${await p.getByTestId('canvas-notes').textContent().catch(() => '')}`);
	await h.shot('ran');
	await h.node('odd').dblclick();
	await p.waitForTimeout(500);
	const out = p.getByTestId('node-view').locator('[data-node-view-column="out"]');
	for (const mode of ['table', 'schema', 'json']) {
		await h.step(mode, async () => {
			await out.locator(`[data-mode="${mode}"]`).click();
			await p.waitForTimeout(300);
			await h.shot(`out-${mode}`);
			h.log(`${mode}: ${(await out.innerText()).replace(/\s+/g, ' ').slice(0, 700)}`);
		});
	}
	await h.step('search', async () => {
		await out.getByPlaceholder(/search/i).fill('bold');
		await p.waitForTimeout(200);
		await h.shot('search');
		h.log((await out.getByTestId('run-pane-count').textContent()) ?? '');
	});
	await p.keyboard.press('Escape');
	await p.keyboard.press('Escape');
	await h.node('file').click();
	await p.waitForTimeout(400);
	await h.shot('file');
	await h.step('file view', async () => {
		await p.getByTestId('binary-file-view').first().click();
		await p.waitForTimeout(500);
		await h.shot('file-view');
	});
});

scene('5000-rows', async (h) => {
	const p = h.page;
	const id = await h.make(flow('Rows', [n('m', 'Manual Trigger', 'manual', 0, 0), n('odd', 'Rows', 'jsCode', 240, 0, { mode: 'runOnceForAllItems', jsCode: "return Array.from({length:5000},(_,i)=>({json:{i,name:'row '+i,when:new Date(i*1e9).toISOString(),nested:{a:i}}}))" }), n('z', 'After', 'noOp', 480, 0)], [wire('m', 'odd'), wire('odd', 'z')]));
	await h.open(id);
	await p.getByTestId('toolbar-run').click();
	await p.waitForTimeout(5000);
	await h.node('odd').dblclick();
	await p.waitForTimeout(700);
	const out = p.getByTestId('node-view').locator('[data-node-view-column="out"]');
	h.log((await out.innerText()).replace(/\s+/g, ' ').slice(0, 300));
	await h.shot('table');
	await h.step('last page', async () => {
		for (let i = 0; i < 3; i += 1) await out.getByRole('button', { name: /next page/i }).click();
		h.log((await out.getByRole('navigation').innerText()).replace(/\s+/g, ' '));
		await h.shot('page4');
	});
	await h.step('per page 100', async () => {
		await out.getByRole('combobox').click();
		await p.getByRole('option').last().click();
		await p.waitForTimeout(500);
		h.log((await out.getByRole('navigation').innerText()).replace(/\s+/g, ' '));
		await h.shot('per-page');
	});
	await h.step('json', async () => {
		const t = Date.now();
		await out.locator('[data-mode="json"]').click();
		await p.waitForTimeout(200);
		h.log(`json ${Date.now() - t} ms`);
		await h.shot('json');
	});
});

scene('executions-list-live', async (h) => {
	const p = h.page;
	const id = await h.make(flow('Live runs', [n('m', 'Manual Trigger', 'manual', 0, 0), n('z', 'After', 'noOp', 480, 0)], [wire('m', 'z')]));
	const bad = await h.make(flow('Bad runs', [n('m', 'Manual Trigger', 'manual', 0, 0), n('c', 'Break', 'jsCode', 240, 0, { mode: 'runOnceForAllItems', jsCode: "throw new Error('stok habis')" })], [wire('m', 'c')]));
	for (let i = 0; i < 70; i += 10) await Promise.all(Array.from({ length: 10 }, (_, k) => runWorkflow(h.base, k === 0 ? bad : id)));
	await p.waitForTimeout(2500);
	await p.goto(`${h.base}/executions`);
	await p.waitForTimeout(700);
	const rows = p.locator('main tbody tr, main li').filter({ has: p.getByRole('checkbox') });
	h.log(`rows ${await rows.count()}`);
	await p.getByRole('button', { name: 'Load more' }).click();
	await p.waitForTimeout(600);
	const loaded = await rows.count();
	for (let i = 0; i < 60; i += 20) await Promise.all(Array.from({ length: 20 }, () => runWorkflow(h.base, id)));
	await p.waitForTimeout(7000);
	const hrefs = await p.locator('main a[href^="/executions/"]').evaluateAll((e) => e.map((x) => x.getAttribute('href')));
	h.log(`loaded ${loaded}, after 60 new runs ${await rows.count()} rows, ${new Set(hrefs).size} different`);
	await h.shot('after-poll');
	await h.step('load to the end', async () => {
		for (let i = 0; i < 5 && (await p.getByRole('button', { name: 'Load more' }).count()); i += 1) { await p.getByRole('button', { name: 'Load more' }).click(); await p.waitForTimeout(500); }
		const all = await p.locator('main a[href^="/executions/"]').evaluateAll((e) => [...new Set(e.map((x) => x.getAttribute('href')))].length);
		h.check('every run is listed once after paging', all === 130, `${all} of 130`);
	});
	await h.step('filter failed', async () => {
		await p.getByTestId('status-filter').click();
		await p.getByRole('option', { name: 'Failed', exact: true }).click();
		await p.waitForTimeout(700);
		h.log(`failed ${await rows.count()} url ${p.url()}`);
		await h.shot('failed');
		await p.getByRole('link', { name: 'Executions' }).first().click();
		await p.waitForTimeout(400);
		h.log(`after pressing Executions in the menu: ${p.url()}`);
	});
	await h.step('open one, retry, back', async () => {
		await p.locator('main a[href^="/executions/"]').first().click();
		await p.waitForTimeout(800);
		await h.shot('detail');
		await p.goBack();
		await p.waitForTimeout(500);
		h.log(`back: ${p.url()} rows ${await rows.count()}`);
	});
	const last = await runWorkflow(h.base, bad);
	await waitForExecution(h.base, last);
});

scene('server-restart-during-a-run', async (h) => {
	const p = h.page;
	const id = await h.make(flow('Slow', [n('m', 'Manual Trigger', 'manual', 0, 0), n('w', 'Slow', 'jsCode', 240, 0, { mode: 'runOnceForAllItems', jsCode: 'await new Promise(r => setTimeout(r, 5000)); return items' }), n('z', 'After', 'noOp', 480, 0)], [wire('m', 'w'), wire('w', 'z')]));
	await h.open(id);
	await p.getByTestId('toolbar-run').click();
	await p.waitForTimeout(1200);
	process.kill(h.server.pid, 'SIGSTOP');
	await p.waitForTimeout(3000);
	await h.shot('server-frozen');
	process.kill(h.server.pid, 'SIGCONT');
	await p.waitForTimeout(6000);
	await h.shot('server-again');
	h.log(`button ${await p.getByTestId('toolbar-run').textContent()} notes ${await p.getByTestId('canvas-notes').textContent().catch(() => '')}`);
	// One poll answered by a proxy with 502.
	let bad = 1;
	await p.route('**/api/v1/executions/exec*', async (route) => (bad-- > 0 ? route.fulfill({ status: 502, contentType: 'text/html', body: 'Bad gateway' }) : route.continue()));
	await p.getByTestId('toolbar-run').click();
	await p.waitForTimeout(8500);
	h.log(`after one 502: button ${await p.getByTestId('toolbar-run').textContent()} notes ${await p.getByTestId('canvas-notes').textContent().catch(() => '')}`);
	await h.shot('one-502');
});
