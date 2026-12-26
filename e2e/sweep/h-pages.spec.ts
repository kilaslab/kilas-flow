import { createCredential, createSchedule, runWorkflow } from '../helpers/seed';
import { addColumn, createDatastore, insertRow } from '../fixtures/datastore';
import { flow, n, scene, wire, type Hunt } from './hunt';
import { audit } from './lib';

async function seed(h: Hunt) {
	const id = await h.make(flow('Order baru dari formulir', [n('m', 'Manual Trigger', 'manual', 0, 0), n('h', 'Call API', 'httpRequest', 240, 0, { method: 'GET', url: 'https://example.com' }), n('i', 'Check', 'if', 480, 0, { conditions: { combinator: 'and', conditions: [{ leftValue: 'a', rightValue: 'b', operator: { type: 'string', operation: 'equals' } }] } }), n('s', 'Fields', 'set', 720, 0, { assignments: { assignments: [{ id: '1', name: 'x', type: 'string', value: 'v' }] } })], [wire('m', 'h'), wire('h', 'i')]));
	const ok = await h.make(flow('Runs', [n('m', 'Manual Trigger', 'manual', 0, 0), n('z', 'After', 'noOp', 240, 0)], [wire('m', 'z')]));
	const run = await runWorkflow(h.base, ok);
	await createCredential(h.base, { name: 'Header', type: 'httpHeaderAuth', fields: { name: 'X', value: 'y' } }).catch((e) => h.log(String(e).slice(0, 200)));
	await createSchedule(h.base, { workflowId: ok, cron: '0 9 * * 1', active: true }).catch((e) => h.log(String(e).slice(0, 200)));
	const store = await createDatastore(h.base, 'Pelanggan');
	await addColumn(h.base, store.id, 'nama', 'string');
	await insertRow(h.base, store.id, { nama: 'Rina' });
	await h.page.waitForTimeout(800);
	return { id, run, store: store.id };
}

const LOOKS = [
	{ name: 'id-1280-light', locale: 'id', theme: 'light', width: 1280, height: 800 },
	{ name: 'id-375-dark', locale: 'id', theme: 'dark', width: 375, height: 720 },
	{ name: 'en-820-light', locale: 'en', theme: 'light', width: 820, height: 1100 },
	{ name: 'id-1440-dark-125', locale: 'id', theme: 'dark', width: 1152, height: 720 }
];
for (const look of LOOKS)
	scene(`look-${look.name}`, async (h) => {
		const { id, run, store } = await seed(h);
		const p = h.page;
		await p.setViewportSize({ width: look.width, height: look.height });
		await p.addInitScript(([locale, theme]) => { localStorage.setItem('kilasflow.locale', locale); localStorage.setItem('kilasflow.theme', theme); }, [look.locale, look.theme]);
		for (const [name, path] of Object.entries({ overview: '/', workflows: '/app/workflows', executions: '/executions', run: `/executions/${run}`, schedules: '/schedules', credentials: '/credentials', tables: '/datastores', table: `/datastores/${store}`, api: '/api-endpoints', settings: '/settings', editor: `/app/workflows/${id}`, runs: `/app/workflows/${id}/executions` }))
			await h.step(name, async () => {
				await p.goto(`${h.base}${path}`);
				await p.waitForLoadState('networkidle', { timeout: 5000 }).catch(() => undefined);
				await p.waitForTimeout(500);
				await h.shot(name);
				const a = await audit(p);
				h.log(`${name} ${JSON.stringify({ pageOverflow: a.pageOverflow, cut: a.cut?.slice(0, 12), unnamed: a.unnamed, outside: a.outside?.slice(0, 8), contrast: a.contrast?.slice(0, 8) })}`);
				h.write(`${name}.txt`, await p.evaluate(() => document.body.innerText));
			});
		if (look.width < 1024) {
			await h.step('phone panel', async () => {
				await p.goto(`${h.base}/app/workflows/${id}`);
				await p.waitForTimeout(700);
				for (const node of ['h', 'i', 's']) {
					await h.node(node).click({ timeout: 4000 });
					await p.waitForTimeout(400);
					await h.shot(`panel-${node}`);
					await p.keyboard.press('Escape');
					await p.waitForTimeout(300);
				}
			});
		} else
			for (const node of ['h', 'i', 's'])
				await h.step(`panel ${node}`, async () => {
					await p.goto(`${h.base}/app/workflows/${id}`);
					await p.waitForTimeout(700);
					await h.node(node).click({ timeout: 4000 });
					await p.waitForTimeout(400);
					await h.shot(`panel-${node}`);
					h.write(`panel-${node}.txt`, await p.getByTestId('node-inspector').innerText().catch(() => ''));
				});
	});

scene('picker-search', async (h) => {
	const p = h.page;
	const id = await h.make(flow('Picker', [n('m', 'Manual Trigger', 'manual', 0, 0)]));
	for (const locale of ['en', 'id']) {
		await p.addInitScript((l) => localStorage.setItem('kilasflow.locale', l), locale);
		await h.open(id);
		await p.getByTestId('toolbar-add-step').click();
		const box = p.getByTestId('node-picker').getByRole('combobox').or(p.getByTestId('node-picker').getByRole('textbox')).or(p.getByTestId('node-picker').getByRole('searchbox')).first();
		for (const q of ['http', 'email', 'surel', 'kirim email', 'formulir', 'tabel', 'jadwal', 'jika', 'if', 'cabang', 'tunggu', 'wait', 'loop', 'ulang', 'gabung', 'merge', 'whatsapp', 'wa', 'telegram', 'kode', 'code', 'python', 'excel', 'csv', 'google', 'sheet', 'chatgpt', 'openai', 'gemini', 'claude', 'webhook', 'filter', 'saring', 'urutkan', 'sort', 'tanggal', 'date', 'pdf', 'gambar', 'database', 'postgres', 'mysql', 'slack', 'notion', 'xyzzy', 'HTTP ', ' http request', 'htp', 'set', 'edit fields', 'catatan', 'error', 'galat', 'subworkflow', 'ai', 'agen']) {
			await box.fill(q);
			await p.waitForTimeout(60);
			const found = await p.getByTestId('node-picker').getByRole('option').evaluateAll((e) => e.slice(0, 4).map((x) => (x.textContent ?? '').trim().replace(/\s+/g, ' ').slice(0, 40)));
			h.log(`${locale} "${q}" -> ${found.length ? found.join(' | ') : 'NOTHING: ' + (await p.getByTestId('node-picker').innerText()).replace(/\s+/g, ' ').slice(0, 120)}`);
		}
		await h.shot(`picker-${locale}`);
	}
});

scene('big-canvas', async (h) => {
	const p = h.page;
	for (const count of [300, 1000]) {
		const nodes = [n('n0', 'Manual Trigger', 'manual', 0, 0), ...Array.from({ length: count - 1 }, (_, i) => n(`n${i + 1}`, `Step ${i + 1}`, i % 3 ? 'noOp' : 'set', ((i + 1) % 40) * 200, Math.floor((i + 1) / 40) * 160, i % 3 ? {} : { assignments: { assignments: [{ id: 'a', name: 'x', type: 'string', value: { mode: 'expression', value: `{{ $('Step ${Math.max(1, i)}').item.json.x }}` } }] } }))];
		const id = await h.make(flow(`Big ${count}`, nodes, nodes.slice(1).map((x, i) => wire(`n${i}`, x.id))));
		await h.step(`${count} nodes`, async () => {
			let t = Date.now();
			await h.open(id);
			h.log(`${count}: opened in ${Date.now() - t} ms`);
			await h.shot(`big-${count}`);
			const timed = async (what: string, action: () => Promise<unknown>) => { t = Date.now(); await action(); await p.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))); h.log(`${count}: ${what} ${Date.now() - t} ms`); };
			await timed('select all', () => p.keyboard.press('ControlOrMeta+a'));
			await timed('copy', () => p.keyboard.press('ControlOrMeta+c'));
			await timed('duplicate', () => p.keyboard.press('ControlOrMeta+d'));
			await timed('undo', () => p.keyboard.press('ControlOrMeta+z'));
			await p.waitForTimeout(300);
			await timed('delete all', () => p.keyboard.press('Delete'));
			h.log(`tiles ${await h.canvas().locator('.svelte-flow__node').count()}`);
			await timed('undo', () => p.keyboard.press('ControlOrMeta+z'));
			await p.waitForTimeout(400);
			const d = await h.save(id);
			h.check('all nodes and wires are back', d.nodes.length === count && d.connections.length === count - 1, [d.nodes.length, d.connections.length]);
			await timed('tidy', () => p.keyboard.press('Shift+Alt+t'));
			await p.waitForTimeout(800);
			await h.shot(`tidy-${count}`);
			const s = await h.save(id);
			h.check('tidy keeps everything', s.nodes.length === count && s.connections.length === count - 1, [s.nodes.length, s.connections.length]);
			await timed('run', () => p.getByTestId('toolbar-run').click());
			await p.waitForTimeout(6000);
			h.log(`${count}: ${await p.getByTestId('canvas-notes').textContent().catch(() => '')}`);
			await h.shot(`ran-${count}`);
		});
	}
});
