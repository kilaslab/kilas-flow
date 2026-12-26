import { addColumn, createDatastore, insertRow, listRows, uniqueName } from '../fixtures/datastore';
import { scene } from './hunt';

scene('grid-many', async (h) => {
	const p = h.page;
	const store = await createDatastore(h.base, uniqueName('Many'));
	await addColumn(h.base, store.id, 'name', 'string');
	await addColumn(h.base, store.id, 'points', 'number');
	await addColumn(h.base, store.id, 'joined', 'date');
	await h.api('POST', `/datastores/${store.id}/columns`, { name: 'plan', type: 'options', options: ['free', 'pro'] });
	for (let i = 0; i < 160; i += 20) await Promise.all(Array.from({ length: 20 }, (_, k) => insertRow(h.base, store.id, { name: k === 3 ? '<img src=x onerror=alert(1)> ' + 'long '.repeat(80) : `Person ${i + k}`, points: i + k, plan: 'free' })));
	await p.goto(`${h.base}/datastores/${store.id}`);
	await p.waitForTimeout(700);
	await h.shot('grid');
	for (let i = 0; i < 3; i += 1) { await p.getByRole('button', { name: 'Load more' }).click(); await p.waitForTimeout(500); }
	const cell = (c: string, r: number) => p.getByRole('button', { name: new RegExp(`^Edit ${c} in row ${r}: `) });
	h.log(`rows ${await p.getByRole('table').locator('tbody tr').count()}`);
	await h.step('a wrong number, then another cell', async () => {
		await cell('points', 5).click();
		await p.keyboard.type('abc');
		await cell('name', 6).click();
		await p.waitForTimeout(400);
		await h.shot('wrong-number');
		h.log(`alerts: ${(await p.getByRole('alert').allTextContents()).join('|')} open field: ${await p.locator('input[aria-label^="Edit"]').count()}`);
		await p.keyboard.press('Escape');
	});
	await h.step('edit then sort at once', async () => {
		await cell('points', 5).click();
		await p.keyboard.type('9999');
		await p.getByRole('button', { name: 'Sort by points ascending' }).click();
		await p.waitForTimeout(900);
		h.check('the edit is stored', (await listRows(h.base, store.id)).items.find((r: any) => r.id === 5).points === 9999);
		await p.getByRole('button', { name: /Sort by points/ }).click();
		await p.waitForTimeout(700);
		h.log(`first row: ${(await p.getByRole('table').locator('tbody tr').first().textContent())?.replace(/\s+/g, ' ')}`);
		await h.shot('sorted');
	});
	await h.step('numbers people type', async () => {
		for (const text of ['1.5', '1,5', '1.000', '1e3', ' 7 ', '-0', '99999999999999999999']) {
			await cell('points', 7).click();
			await p.keyboard.press('ControlOrMeta+a');
			await p.keyboard.type(text);
			await p.keyboard.press('Enter');
			await p.waitForTimeout(250);
			h.log(`${JSON.stringify(text)} -> ${await cell('points', 7).textContent().catch(() => 'still editing')} alert "${(await p.getByRole('alert').allTextContents()).join('|')}"`);
			await p.keyboard.press('Escape');
		}
	});
	await h.step('tab through cells', async () => {
		await cell('name', 8).click();
		await p.keyboard.type('Tabbed');
		await p.keyboard.press('Tab');
		await p.waitForTimeout(500);
		h.log(`focus after Tab: ${await p.evaluate(() => document.activeElement?.getAttribute('aria-label') ?? document.activeElement?.tagName)}`);
	});
	await h.step('add a row twice quickly', async () => {
		const before = (await h.api('GET', `/datastores/${store.id}/rows/count`)).count;
		await p.getByRole('button', { name: 'Add row' }).click();
		await p.getByRole('dialog').getByRole('textbox').first().fill('Twice');
		await p.getByRole('dialog').getByRole('button', { name: /add row|save/i }).last().dblclick();
		await p.waitForTimeout(800);
		h.check('one row', (await h.api('GET', `/datastores/${store.id}/rows/count`)).count === before + 1, before);
		await h.shot('added');
	});
	await h.step('delete more than 100 rows', async () => {
		await p.goto(`${h.base}/datastores/${store.id}`);
		await p.waitForTimeout(600);
		for (let i = 0; i < 2; i += 1) { await p.getByRole('button', { name: 'Load more' }).click(); await p.waitForTimeout(500); }
		await p.getByRole('checkbox').first().click();
		await p.waitForTimeout(200);
		await h.shot('ticked');
		await p.getByRole('button', { name: /Delete selected/ }).click();
		await p.waitForTimeout(300);
		await p.getByRole('dialog').getByRole('button', { name: /^Delete/ }).click();
		await p.waitForTimeout(900);
		await h.shot('deleted');
		h.log(`left ${(await h.api('GET', `/datastores/${store.id}/rows/count`)).count} alerts ${(await p.getByRole('alert').allTextContents()).join('|')}`);
	});
	await h.step('phone', async () => {
		await p.setViewportSize({ width: 375, height: 720 });
		await p.reload();
		await p.waitForTimeout(700);
		await h.shot('phone');
		h.log(`page width ${await p.evaluate(() => document.documentElement.scrollWidth)}`);
	});
});

scene('grid-csv-and-columns', async (h) => {
	const p = h.page;
	const store = await createDatastore(h.base, uniqueName('Csv'));
	await p.goto(`${h.base}/datastores/${store.id}`);
	await p.waitForTimeout(500);
	await h.shot('empty');
	await h.step('add a column twice quickly', async () => {
		await p.getByRole('button', { name: 'Add column' }).click();
		const d = p.getByRole('dialog');
		await d.getByRole('textbox').first().fill('Nama lengkap');
		await p.waitForTimeout(100);
		await h.shot('column-space');
		await d.getByRole('textbox').first().fill('nama');
		await d.getByRole('button', { name: /add column/i }).last().dblclick();
		await p.waitForTimeout(700);
		await h.shot('column-added');
		h.log((await p.getByRole('alert').allTextContents()).join('|'));
	});
	await addColumn(h.base, store.id, 'umur', 'number');
	await p.reload();
	await p.waitForTimeout(500);
	const files: Record<string, string> = {
		'semicolon': 'nama;umur\nRina;20\nBudi;30\n',
		'bom': '\uFEFFnama,umur\nSari,21\n',
		'quotes': 'nama,umur\n"Rina, ""R""\nsecond line",22\n',
		'unknown column': 'nama,kota\nAni,Bandung\n',
		'bad number': 'nama,umur\nAni,abc\n',
		'empty': '',
		'only header': 'nama,umur\n',
		'crlf blank lines': 'nama,umur\r\nIna,3\r\n\r\n'
	};
	for (const [what, text] of Object.entries(files))
		await h.step(`import ${what}`, async () => {
			await p.getByRole('button', { name: 'Import', exact: true }).first().click();
			const d = p.getByRole('dialog');
			await d.locator('input[type=file]').setInputFiles({ name: `${what}.csv`, mimeType: 'text/csv', buffer: Buffer.from(text) });
			await d.getByRole('button', { name: /^import/i }).last().click();
			await p.waitForTimeout(600);
			h.log(`${what}: ${(await d.innerText()).replace(/\s+/g, ' ').slice(0, 400)}`);
			await h.shot(`import-${what.replace(/\W/g, '-')}`);
			await p.keyboard.press('Escape');
			await p.waitForTimeout(300);
		});
	h.log(JSON.stringify((await listRows(h.base, store.id)).items.map((r: any) => [r.nama, r.umur])));
});
