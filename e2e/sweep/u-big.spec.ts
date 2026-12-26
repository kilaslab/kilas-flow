import { addColumn, createDatastore, insertRow, uniqueName } from '../fixtures/datastore';
import { runWorkflow, waitForExecution } from '../helpers/seed';
import { startServer } from '../helpers/server';
import { flow, Hunt, n, scene, wire } from './hunt';
import { audit, frames } from './lib';

const text = (s: string) => s.replace(/\s+/g, ' ').slice(0, 700);

scene('ten-thousand-runs', async (h0) => {
	process.env.KILASFLOW_RATELIMIT_RUN_PER_MINUTE = '1000000';
	const server = await startServer({});
	const h = new Hunt(h0.page, h0.name, server, h0.stub);
	const p = h.page;
	const id = await h.make(flow('Sering jalan', [n('m', 'Manual Trigger', 'manual', 0, 0)]));
	let made = 0;
	const t0 = Date.now();
	await Promise.all(Array.from({ length: 24 }, async () => { while (made < 10000 && Date.now() - t0 < 110000) { made += 1; await runWorkflow(h.base, id).catch(async () => { made -= 1; await new Promise((r) => setTimeout(r, 200)); }); } }));
	h.log(`${made} runs in ${Date.now() - t0} ms`);
	const time = async (what: string, go: () => Promise<unknown>) => { const t = Date.now(); await go(); h.log(`${what}: ${Date.now() - t} ms`); };
	await time('open list', async () => { await p.goto(`${h.base}/executions`); await p.locator('main a[href^="/executions/"]').first().waitFor(); });
	await h.shot('list');
	for (let i = 0; i < 12; i += 1) await time(`more ${i}`, async () => { const c = await p.locator('main a[href^="/executions/"]').count(); await p.getByRole('button', { name: 'Load more' }).click(); await p.waitForFunction((k) => document.querySelectorAll('main a[href^="/executions/"]').length > k, c, { timeout: 8000 }); });
	await time('filter failed', async () => { await p.goto(`${h.base}/executions?status=failed`); await p.waitForTimeout(100); await p.locator('main').getByText(/no |none|nothing/i).first().waitFor(); });
	await time('workflow tab', async () => { await p.goto(`${h.base}/app/workflows/${id}/executions`); await p.getByTestId('workflow-run').first().waitFor(); });
	await h.shot('tab');
	await time('overview', async () => { await p.goto(`${h.base}/overview`); await p.waitForTimeout(100); await p.waitForLoadState('networkidle'); });
	await h.shot('overview');
	await time('editor', async () => { await p.goto(`${h.base}/app/workflows/${id}`); await p.getByTestId('toolbar-save').waitFor(); });
	await server.close();
});

scene('wide-and-long-table', async (h) => {
	const p = h.page;
	const store = await createDatastore(h.base, uniqueName('Besar'));
	const t0 = Date.now();
	for (let c = 0; c < 49; c += 1) await addColumn(h.base, store.id, `kolom_${c}`, c % 4 === 1 ? 'number' : c % 4 === 2 ? 'boolean' : c % 4 === 3 ? 'date' : 'string');
	h.log(`columns ${Date.now() - t0} ms`);
	const cols = Array.from({ length: 49 }, (_, c) => `kolom_${c}`);
	const line = (r: number) => cols.map((_, c) => (c % 4 === 1 ? r : c % 4 === 2 ? 'true' : c % 4 === 3 ? '2026-12-01T00:00:00Z' : `isi ${r}-${c}`)).join(',');
	const t1 = Date.now();
	for (let part = 0; part < 12; part += 1) {
		const csv = [cols.join(','), ...Array.from({ length: 8500 }, (_, r) => line(part * 8500 + r))].join('\n');
		const form = new FormData();
		form.set('file', new Blob([csv], { type: 'text/csv' }), 'x.csv');
		const res = await fetch(`${h.base}/api/v1/datastores/${store.id}/rows/import`, { method: 'POST', body: csv, headers: { 'content-type': 'text/csv' } });
		if (part === 0 || res.status >= 300) h.log(`import part ${part}: ${res.status} ${(await res.text()).slice(0, 300)} size ${csv.length}`);
		if (res.status >= 300) break;
	}
	h.log(`rows ${Date.now() - t1} ms`);
	const time = async (what: string, go: () => Promise<unknown>) => { const t = Date.now(); await go(); h.log(`${what}: ${Date.now() - t} ms`); };
	await time('open', async () => { await p.goto(`${h.base}/datastores/${store.id}`); await p.getByRole('button', { name: /^Edit kolom_0 in row/ }).first().waitFor({ timeout: 30000 }); });
	await h.shot('open');
	await p.waitForTimeout(1500);
	await h.shot('counted');
	h.log(`scroll right ${JSON.stringify(await frames(p, async () => { await p.locator('table').hover(); for (let i = 0; i < 20; i += 1) { await p.mouse.wheel(300, 0); await p.waitForTimeout(30); } }))}`);
	await h.shot('right');
	for (let i = 0; i < 5; i += 1) await time(`more ${i}`, async () => { const c = await p.locator('tbody tr').count(); await p.getByRole('button', { name: 'Load more' }).click(); await p.waitForFunction((k) => document.querySelectorAll('tbody tr').length > k, c, { timeout: 15000 }); });
	await time('search', async () => { await p.locator('#datastore-search').fill('isi 99999-0'); await p.waitForFunction(() => document.querySelectorAll('tbody tr').length === 1, null, { timeout: 30000 }); });
	await h.shot('search');
	await p.locator('#datastore-search').fill('');
	await p.waitForTimeout(1500);
	await time('sort', async () => { await p.getByRole('button', { name: /kolom_0/ }).first().click(); await p.waitForTimeout(400); await p.waitForLoadState('networkidle'); });
	await h.shot('sorted');
	await h.step('new row dialog', async () => { await p.getByRole('button', { name: 'Add row' }).click(); await p.waitForTimeout(400); await h.shot('add-row'); h.log(JSON.stringify(await audit(p, '[role=dialog]')).slice(0, 500)); });
});

scene('run-with-a-thousand-node-runs', async (h) => {
	const p = h.page;
	const id = await h.make(
		flow('Loop', [n('m', 'Manual Trigger', 'manual', 0, 0), n('c', 'Make rows', 'jsCode', 200, 0, { mode: 'runOnceForAllItems', jsCode: 'return Array.from({length: 500}, (_, i) => ({json: {i, nama: "Orang " + i}}))' }), n('l', 'Loop Over Items', 'loop', 400, 0, { batchSize: 1, maxIterations: 600 }), n('s', 'Set One', 'set', 640, 120, { assignments: { v: 'x' } })], [wire('m', 'c'), wire('c', 'l'), wire('l', 's', 'loop'), wire('s', 'l')])
	);
	const run = await waitForExecution(h.base, await runWorkflow(h.base, id));
	h.log(`${run.status} ${JSON.stringify(run.error ?? '').slice(0, 300)}`);
	const time = async (what: string, go: () => Promise<unknown>) => { const t = Date.now(); await go(); h.log(`${what}: ${Date.now() - t} ms`); };
	await time('open run', async () => { await p.goto(`${h.base}/executions/${run.id}`); await p.waitForLoadState('networkidle'); });
	await h.shot('run');
	h.log(`elements ${await p.evaluate(() => document.querySelectorAll('*').length)}`);
	await time('in the editor', async () => { await p.goto(`${h.base}/app/workflows/${id}`); await p.getByTestId('toolbar-save').waitFor(); });
	h.log(`run ${JSON.stringify(await frames(p, async () => { await p.getByTestId('canvas-execute').click(); await p.waitForTimeout(8000); }))}`);
	await h.shot('ran');
	await h.step('logs panel', async () => { await p.getByTestId('logs-dock-toggle').click(); await p.waitForTimeout(700); await h.shot('logs'); h.log(text(await p.getByTestId('logs-dock').innerText())); });
	await h.step('node view of the looped step', async () => { await h.node('s').dblclick(); await p.waitForTimeout(800); await h.shot('view'); h.log(text(await p.getByTestId('node-view').innerText())); });
});

scene('zoom-motion-contrast', async (h) => {
	const id = await h.make(flow('Tampilan', [n('m', 'Manual Trigger', 'manual', 0, 0), n('s', 'Set One', 'set', 240, 0, { assignments: { v: 'x' } })], [wire('m', 's')]));
	const store = await createDatastore(h.base, uniqueName('T'));
	await addColumn(h.base, store.id, 'nama', 'string');
	await insertRow(h.base, store.id, { nama: 'Rina' });
	const run = await waitForExecution(h.base, await runWorkflow(h.base, id));
	for (const [name, o] of [
		['zoom200', { viewport: { width: 640, height: 400 }, deviceScaleFactor: 2 }],
		['forced-dark', { viewport: { width: 1280, height: 800 }, forcedColors: 'active', colorScheme: 'dark' }],
		['forced-light', { viewport: { width: 1280, height: 800 }, forcedColors: 'active', colorScheme: 'light' }],
		['reduced', { viewport: { width: 1280, height: 800 }, reducedMotion: 'reduce' }],
		['contrast', { viewport: { width: 1280, height: 800 }, contrast: 'more' }]
	] as const)
		await h.step(name, async () => {
			const c = await h.page.context().browser()!.newContext(o as any);
			await c.addInitScript(() => localStorage.setItem('kilasflow.whatsnew', 'x'));
			const p = await c.newPage();
			h.watch(p, `${name} `);
			for (const path of ['/app/workflows', `/app/workflows/${id}`, `/executions/${run.id}`, `/datastores/${store.id}`, '/credentials', '/schedules']) {
				await p.goto(`${h.base}${path}`);
				await p.waitForTimeout(700);
				await h.shot(`${name}-${path.split('/')[1]}${path.split('/')[3] ? '-one' : ''}`, p);
				const a = await audit(p);
				for (const k of ['pageOverflow', 'covered', 'outside']) if (a[k]) h.log(`${name} ${path} ${k}: ${JSON.stringify(a[k]).slice(0, 500)}`);
				if (path === `/app/workflows/${id}`) {
					await h.node('s', p).click({ force: true });
					await p.waitForTimeout(400);
					await h.shot(`${name}-panel`, p);
					await h.node('s', p).dblclick({ force: true }).catch(() => undefined);
					await p.waitForTimeout(500);
					await h.shot(`${name}-view`, p);
					await p.keyboard.press('Escape');
					await p.waitForTimeout(200);
					await p.getByRole('button', { name: 'Workflow settings' }).first().click().catch((e) => h.log(String(e).slice(0, 120)));
					await p.waitForTimeout(400);
					await h.shot(`${name}-settings`, p);
				}
				if (name === 'reduced') h.log(`running animations on ${path}: ${await p.evaluate(() => document.getAnimations().filter((x) => x.playState === 'running').map((x) => (x as any).animationName ?? (x as any).transitionProperty).slice(0, 10))}`);
			}
			await p.goto(`${h.base}/credentials`);
			await p.getByRole('button', { name: /new credential/i }).first().click();
			await p.waitForTimeout(400);
			await h.shot(`${name}-dialog`, p);
			await c.close();
		});
});

scene('dates-and-numbers', async (h) => {
	const id = await h.make(flow('Tanggal', [n('m', 'Manual Trigger', 'manual', 0, 0)]));
	for (let i = 0; i < 3; i += 1) await runWorkflow(h.base, id);
	await h.api('POST', '/schedules', { workflowId: id, cron: '30 7 * * 1-5', active: true, timezone: 'Asia/Jakarta' }, 201).catch((e) => h.log(String(e).slice(0, 300)));
	const store = await createDatastore(h.base, uniqueName('Angka'));
	await addColumn(h.base, store.id, 'harga', 'number');
	await addColumn(h.base, store.id, 'sejak', 'date');
	await insertRow(h.base, store.id, { harga: 1234567.891, sejak: '2026-12-01T17:30:00Z' });
	for (const [locale, zone] of [['en', 'America/New_York'], ['id', 'Asia/Jakarta']] as const) {
		const c = await h.page.context().browser()!.newContext({ viewport: { width: 1440, height: 900 }, locale: locale === 'id' ? 'id-ID' : 'en-US', timezoneId: zone });
		await c.addInitScript((l) => { localStorage.setItem('kilasflow.whatsnew', 'x'); localStorage.setItem('kilasflow.locale', l); }, locale);
		const p = await c.newPage();
		h.watch(p, `${locale} `);
		for (const path of ['/executions', '/schedules', `/datastores/${store.id}`, '/overview', '/app/workflows', `/app/workflows/${id}/executions`]) {
			await p.goto(`${h.base}${path}`);
			await p.waitForTimeout(700);
			await h.shot(`${locale}-${path.split('/')[1]}${path.split('/')[3] ?? ''}`, p);
			h.log(`${locale} ${path}: ${text(await p.locator('main').innerText())}`);
		}
		await h.step(`${locale} schedule form`, async () => {
			await p.goto(`${h.base}/schedules`);
			await p.getByRole('button', { name: /new schedule|jadwal baru/i }).first().click();
			await p.waitForTimeout(500);
			await h.shot(`${locale}-schedule-form`, p);
			h.log(text(await p.getByRole('dialog').innerText()));
			h.log(JSON.stringify(await audit(p, '[role=dialog]')).slice(0, 500));
		});
		await c.close();
	}
});

scene('versions-and-settings', async (h) => {
	const p = h.page;
	const base = flow('Versi', [n('m', 'Manual Trigger', 'manual', 0, 0), n('s', 'Set One', 'set', 240, 0, { assignments: { v: 'x' } })], [wire('m', 's')]);
	const id = await h.make(base);
	const put = async (d: any) => h.api('PUT', `/workflows/${id}`, d);
	await put({ ...base, nodes: [base.nodes[0], { ...base.nodes[1], parameters: { assignments: { v: 'y'.repeat(4000), w: 'baris\nkedua' } } }, n('h', 'HTTP Request', 'httpRequest', 480, 0, { url: 'https://example.com' })], connections: [...base.connections, wire('s', 'h')] });
	await put({ ...base, nodes: [base.nodes[0]], connections: [], settings: { timezone: 'Asia/Jakarta' } });
	for (let i = 0; i < 25; i += 1) await put({ ...base, nodes: [base.nodes[0], { ...base.nodes[1], name: `Set ${i}` }] });
	await h.open(id);
	await p.getByRole('button', { name: 'History' }).click();
	await p.waitForTimeout(700);
	await h.shot('history');
	const panel = p.locator('[data-history-panel]');
	h.log(text(await panel.innerText()));
	h.log(`buttons ${JSON.stringify([...new Set(await panel.getByRole('button').evaluateAll((b) => b.map((x) => (x.getAttribute('aria-label') ?? x.textContent ?? '').trim())))].slice(0, 30))}`);
	await h.step('compare', async () => {
		const b = panel.getByRole('button', { name: /compare/i });
		h.log(`compare buttons ${await b.count()}`);
		await b.nth(2).click();
		await p.waitForTimeout(600);
		await h.shot('compare');
		h.log(text(await p.getByRole('dialog').last().innerText()));
		h.log(JSON.stringify(await audit(p, '[role=dialog]')).slice(0, 700));
	});
	await p.keyboard.press('Escape');
	await p.keyboard.press('Escape');
	await h.step('settings', async () => {
		await p.getByRole('button', { name: 'Workflow settings' }).first().click();
		await p.waitForTimeout(500);
		await h.shot('settings');
		h.log(text(await p.getByRole('dialog').innerText()));
	});
});
