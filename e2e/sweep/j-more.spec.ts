import { addColumn, createDatastore, insertRow, listRows, uniqueName } from '../fixtures/datastore';
import { runWorkflow } from '../helpers/seed';
import { flow, n, scene, wire } from './hunt';

scene('csv-imports', async (h) => {
	const p = h.page;
	const store = await createDatastore(h.base, uniqueName('Csv'));
	await addColumn(h.base, store.id, 'nama', 'string');
	await addColumn(h.base, store.id, 'umur', 'number');
	const files: Record<string, string> = { semicolon: 'nama;umur\nRina;20\nBudi;30\n', bom: '\uFEFFnama,umur\nSari,21\n', quotes: 'nama,umur\n"Rina, ""R""\nsecond line",22\n', unknown: 'nama,kota\nAni,Bandung\n', bad: 'nama,umur\nAni,abc\n', empty: '', header: 'nama,umur\n', crlf: 'nama,umur\r\nIna,3\r\n\r\n' };
	for (const [what, text] of Object.entries(files))
		await h.step(`import ${what}`, async () => {
			await p.goto(`${h.base}/datastores/${store.id}`);
			await p.getByRole('button', { name: 'Import', exact: true }).first().click();
			const d = p.getByRole('dialog');
			await d.locator('input[type=file]').setInputFiles({ name: `${what}.csv`, mimeType: 'text/csv', buffer: Buffer.from(text) });
			await d.getByRole('button', { name: 'Upload' }).dblclick();
			await p.waitForTimeout(700);
			h.log(`${what}: ${(await d.innerText()).replace(/\s+/g, ' ').slice(0, 500)}`);
			await h.shot(what);
		});
	h.log(JSON.stringify((await listRows(h.base, store.id)).items.map((r: any) => [r.nama, r.umur])));
});

scene('grid-numbers-and-tab', async (h) => {
	const p = h.page;
	const store = await createDatastore(h.base, uniqueName('Nums'));
	await addColumn(h.base, store.id, 'name', 'string');
	await addColumn(h.base, store.id, 'points', 'number');
	for (let i = 0; i < 4; i += 1) await insertRow(h.base, store.id, { name: `P${i}`, points: i });
	await p.goto(`${h.base}/datastores/${store.id}`);
	const cell = (c: string, r: number) => p.getByRole('button', { name: new RegExp(`^Edit ${c} in row ${r}: `) });
	for (const text of ['1.5', '1,5', '1.000', '1e3', ' 7 ', '-0.5', '99999999999999999999'])
		await h.step(text, async () => {
			await cell('points', 2).click();
			await p.keyboard.press('ControlOrMeta+a');
			await p.keyboard.type(text);
			await p.keyboard.press('Enter');
			await p.waitForTimeout(250);
			h.log(`${JSON.stringify(text)} -> ${await cell('points', 2).textContent({ timeout: 500 }).catch(() => 'still editing')} text "${(await p.locator('main').innerText()).match(/[^\n]*(needs|must)[^\n]*/)?.[0] ?? ''}"`);
			await p.keyboard.press('Escape');
		});
	await cell('name', 3).click();
	await p.keyboard.type('Tabbed');
	await p.keyboard.press('Tab');
	await p.waitForTimeout(500);
	h.log(`focus after Tab: ${await p.evaluate(() => document.activeElement?.getAttribute('aria-label') ?? document.activeElement?.tagName)}`);
	await p.getByRole('button', { name: 'Add row' }).click();
	const d = p.getByRole('dialog');
	await d.getByRole('textbox').nth(1).fill('x1');
	await d.getByRole('button', { name: /add/i }).last().click();
	await p.waitForTimeout(300);
	await h.shot('row-refused');
	h.log((await d.innerText()).replace(/\s+/g, ' '));
});

scene('runs-paging', async (h) => {
	const p = h.page;
	const id = await h.make(flow('Live runs', [n('m', 'Manual Trigger', 'manual', 0, 0), n('z', 'After', 'noOp', 480, 0)], [wire('m', 'z')]));
	const start = async (count: number) => { let done = 0; while (done < count) { try { await runWorkflow(h.base, id); done += 1; } catch { await new Promise((r) => setTimeout(r, 1000)); } } };
	await start(70);
	await p.waitForTimeout(1500);
	await p.goto(`${h.base}/executions`);
	await p.waitForTimeout(700);
	await p.getByRole('button', { name: 'Load more' }).click();
	await p.waitForTimeout(600);
	const ids = () => p.locator('main a[href^="/executions/"]').evaluateAll((e) => [...new Set(e.map((x) => x.getAttribute('href')))].length);
	h.log(`loaded ${await ids()}`);
	await start(60);
	await p.waitForTimeout(6000);
	h.log(`after 60 more ${await ids()}`);
	await h.shot('after');
	for (let i = 0; i < 5 && (await p.getByRole('button', { name: 'Load more' }).count()); i += 1) { await p.getByRole('button', { name: 'Load more' }).click(); await p.waitForTimeout(500); }
	h.check('all 130 are listed', (await ids()) === 130, String(await ids()));
	await p.goto(`${h.base}/app/workflows/${id}/executions`);
	await p.waitForTimeout(800);
	await h.shot('tab');
	for (let i = 0; i < 5 && (await p.getByRole('button', { name: /load more/i }).count()); i += 1) { await p.getByRole('button', { name: /load more/i }).click(); await p.waitForTimeout(500); }
	const cards = () => p.getByTestId('workflow-run').count();
	h.check('the tab lists all', (await cards()) === 130, String(await cards()));
	await p.getByTestId('workflow-run').nth(3).click();
	await p.keyboard.press('Escape');
	await start(3);
	await p.waitForTimeout(6000);
	h.log(`tab after 3 more: ${await cards()}, picked still ${await p.locator('[data-testid="workflow-run"][aria-current="true"]').count()}`);
});

scene('text-in-forms', async (h) => {
	const p = h.page;
	const id = await h.make(flow('Form', [n('f', 'Form', 'formTrigger', 0, 0, { formTitle: 'Daftar', formFields: { values: [{ fieldLabel: 'Nama lengkap', fieldType: 'text', requiredField: true }, { fieldLabel: 'Umur', fieldType: 'number' }, { fieldLabel: 'Berkas', fieldType: 'file' }] } }), n('z', 'After', 'noOp', 240, 0)], [wire('f', 'z')]));
	await h.open(id);
	await h.node('f').click();
	await p.waitForTimeout(500);
	await h.shot('form-panel');
	await p.getByTestId('toolbar-run').click();
	await p.waitForTimeout(500);
	await h.shot('sample');
	const d = p.getByRole('dialog');
	h.log((await d.innerText()).replace(/\s+/g, ' ').slice(0, 500));
	await d.getByRole('textbox').first().fill('Rina 🚀');
	await p.getByTestId('sample-input-run').dblclick();
	await p.waitForTimeout(2000);
	await h.shot('ran');
	h.log(`runs ${(await h.api('GET', `/executions?workflowId=${id}`)).items.map((x: any) => x.status)}`);
});

scene('keyboard-only', async (h) => {
	const p = h.page;
	const id = await h.make(flow('Keyboard', []));
	await h.open(id);
	await p.keyboard.press('n');
	await p.waitForTimeout(300);
	await p.keyboard.type('manual');
	await p.waitForTimeout(150);
	await p.keyboard.press('Enter');
	await p.waitForTimeout(500);
	await p.keyboard.press('Escape');
	await p.waitForTimeout(150);
	h.log(`focus ${await p.evaluate(() => document.activeElement?.className?.toString().slice(0, 60))}`);
	for (const q of ['set', 'http request', 'if']) {
		await p.keyboard.press('n');
		await p.waitForTimeout(250);
		await p.keyboard.type(q);
		await p.waitForTimeout(150);
		await p.keyboard.press('Enter');
		await p.waitForTimeout(500);
	}
	await h.shot('built');
	let d = await h.save(id);
	h.check('a chain of four built from the keyboard', d.nodes.length === 4 && d.connections.length === 3, [d.nodes.map((x: any) => x.name), d.connections.length]);
	await p.keyboard.press('Delete');
	await p.waitForTimeout(200);
	d = await h.save(id);
	h.check('Delete right after adding removes it', d.nodes.length === 3, d.nodes.map((x: any) => x.name));
	await p.keyboard.press('ControlOrMeta+z');
	await p.waitForTimeout(200);
	d = await h.save(id);
	h.check('Ctrl+Z brings it back', d.nodes.length === 4);
	await p.keyboard.press('ControlOrMeta+Enter');
	await p.waitForTimeout(1500);
	await h.shot('ran');
	h.log(`alerts ${(await p.getByRole('alert').allTextContents()).join('|')} notes ${await p.getByTestId('canvas-problems').textContent().catch(() => '')}`);
});

scene('workflow-list-actions', async (h) => {
	const p = h.page;
	for (const name of ['Satu', 'Dua 🚀', '<b>Tiga</b>', 'E'.repeat(200)]) await h.make(flow(name, [n('m', 'Manual Trigger', 'manual', 0, 0)]));
	await p.goto(`${h.base}/app/workflows`);
	await p.waitForTimeout(600);
	await h.shot('list');
	const menu = async (row: number) => { await p.locator('main').getByRole('button', { name: /actions|more/i }).nth(row).click(); await p.waitForTimeout(200); };
	await h.step('menu', async () => { await menu(0); h.log((await p.getByRole('menuitem').allTextContents()).map((t) => t.trim()).join(' | ')); await h.shot('menu'); });
	await h.step('duplicate twice', async () => {
		await p.getByRole('menuitem', { name: /duplicate/i }).dblclick();
		await p.waitForTimeout(1000);
		h.log(`after a double click on Duplicate: ${(await p.locator('main a[href^="/app/workflows/wf"]').allTextContents()).map((t) => t.trim().slice(0, 40)).join(' | ')} url ${p.url()}`);
		await h.shot('duplicated');
	});
	await h.step('search and select all', async () => {
		await p.goto(`${h.base}/app/workflows`);
		await p.getByPlaceholder(/search/i).fill('tiga');
		await p.waitForTimeout(600);
		await h.shot('search');
		await p.getByRole('checkbox').first().click();
		await p.waitForTimeout(200);
		await h.shot('ticked');
		h.log((await p.locator('main').innerText()).replace(/\s+/g, ' ').slice(0, 300));
	});
	await h.step('import dialog', async () => {
		await p.goto(`${h.base}/app/workflows`);
		await p.getByRole('button', { name: 'Import n8n' }).first().click();
		await p.waitForTimeout(300);
		const d = p.getByRole('dialog');
		for (const [what, text] of Object.entries({ broken: '{"nodes": [', notn8n: '{"a":1}', empty: '{"nodes":[],"connections":{}}', html: '<html>', ok: JSON.stringify({ name: 'Impor', nodes: [{ id: 'a', name: 'Start', type: 'n8n-nodes-base.manualTrigger', typeVersion: 1, position: [0, 0], parameters: {} }], connections: {} }) })) {
			await d.locator('textarea').first().fill(text);
			await d.getByRole('button', { name: 'Import workflow' }).dblclick({ timeout: 2000 }).catch((e) => h.log(`   ${what}: ${String(e).slice(0, 90)}`));
			await p.waitForTimeout(700);
			h.log(`${what}: ${(await d.innerText().catch(() => 'closed')).replace(/\s+/g, ' ').slice(0, 300)}`);
			await h.shot(`import-${what}`);
		}
		const list = await h.api('GET', '/workflows?limit=100');
		h.log(`imported ${(list.items ?? list).filter((x: any) => x.name.startsWith('Impor')).length} time(s)`);
	});
});
