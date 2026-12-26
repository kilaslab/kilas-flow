import { flow, n, scene, wire } from './hunt';

const DOC = (name: string) => flow(name, [n('m', 'Manual Trigger', 'manual', 0, 0), n('h', 'Call API', 'httpRequest', 240, 0, { method: 'GET', url: 'https://example.com/a' }), n('z', 'Last', 'noOp', 480, 0)], [wire('m', 'h'), wire('h', 'z')]);

scene('history', async (h) => {
	const p = h.page;
	const id = await h.make(DOC('History'));
	for (const name of ['Two', 'Three']) { const doc = DOC('History'); doc.nodes[2].name = name; await h.api('PUT', `/workflows/${id}`, doc); }
	await h.open(id);
	await h.node('h').click();
	await p.getByRole('region', { name: 'Call API properties' }).getByRole('textbox', { name: 'URL', exact: true }).fill('https://example.com/unsaved');
	await p.locator('button:has(svg.lucide-history)').first().click();
	const panel = p.locator('[data-history-panel]');
	await panel.waitFor();
	await p.waitForTimeout(500);
	await h.shot('open-unsaved');
	const rows = panel.locator('ul li button');
	h.log(`${await rows.count()} rows: ${(await rows.allInnerTexts()).join(' | ').replace(/\s+/g, ' ')}`);
	await rows.last().click();
	await p.waitForTimeout(600);
	await h.shot('preview-unsaved');
	const restore = panel.getByRole('button', { name: 'Restore', exact: true });
	h.check('restore waits while edits are unsaved', await restore.isDisabled());
	// Keys while a stored revision is on the canvas must not touch the draft.
	await h.node('h').click();
	await p.keyboard.press('Delete');
	await p.keyboard.press('ControlOrMeta+a');
	await p.keyboard.press('Delete');
	await p.keyboard.press('n');
	await p.waitForTimeout(200);
	await h.shot('keys-in-preview');
	await p.keyboard.press('Escape');
	if (await panel.isVisible()) await p.keyboard.press('Escape');
	const back = p.getByRole('button', { name: /back to draft/i });
	if (await back.count()) await back.first().click();
	await p.waitForTimeout(200);
	const kept = await h.save(id);
	h.check('the unsaved edit survived the look back', kept.nodes.length === 3 && kept.nodes[1].parameters.url.endsWith('unsaved'), kept.nodes);
	await p.locator('button:has(svg.lucide-history)').first().click();
	await p.waitForTimeout(500);
	await rows.last().click();
	await p.waitForTimeout(500);
	await restore.click();
	await p.waitForTimeout(200);
	await h.shot('restore-asks');
	await panel.getByRole('button', { name: 'Restore', exact: true }).last().dblclick();
	await p.waitForTimeout(1200);
	await h.shot('restored');
	const w = await h.api('GET', `/workflows/${id}`);
	h.check('restored once', w.latestVersion.revision === 5 && w.latestVersion.document.nodes[2].name === 'Last', [w.latestVersion.revision, w.latestVersion.document.nodes[2].name]);
	if (await panel.isVisible()) await p.keyboard.press('Escape');
	await h.node('z').click();
	await h.node('z').focus();
	await p.keyboard.press('Shift+ArrowDown');
	const next = await h.save(id);
	h.check('the next edit after a restore is saved', next.nodes[2].name === 'Last' && next.nodes[2].position.y !== 0, next.nodes[2]);
	await h.shot('after');
});

scene('arrow-keys-many-times', async (h) => {
	const p = h.page;
	const id = await h.make(DOC('Arrows'));
	await h.open(id);
	let bad = 0;
	for (let i = 0; i < 15; i += 1) {
		const id2 = ['m', 'h', 'z'][i % 3];
		const at = await h.centre(h.node(id2).locator('.kf-node-tile'));
		if (i % 2) await h.drag(at, { x: at.x + 6, y: at.y + (i % 4 === 1 ? 40 : -40) });
		const before = (await h.save(id)).nodes.find((x: any) => x.id === id2).position;
		await h.node(id2).click();
		await h.node(id2).focus();
		for (let k = 0; k < 4; k += 1) await p.keyboard.press('Shift+ArrowDown');
		await p.waitForTimeout(700);
		const after = (await h.save(id)).nodes.find((x: any) => x.id === id2).position;
		if (after.y === before.y) { bad += 1; h.log(`round ${i} ${id2}: did not move ${JSON.stringify([before, after])} focus on ${await p.evaluate(() => document.activeElement?.outerHTML.slice(0, 200))}`); await h.shot(`still-${i}`); }
		await h.clear();
		await p.waitForTimeout(400);
	}
	h.check('fifteen moves with the arrow keys', bad === 0, `${bad} did nothing`);
});

scene('settings-by-keyboard', async (h) => {
	const p = h.page;
	const id = await h.make(DOC('Settings'));
	await h.open(id);
	const open = async () => { await p.getByRole('button', { name: 'Workflow settings' }).first().click(); await p.waitForTimeout(300); };
	const d = p.getByTestId('workflow-settings-dialog');
	await open();
	await d.getByLabel('Timezone').click();
	await p.keyboard.type('Asia/Jak', { delay: 30 });
	await p.waitForTimeout(200);
	await h.shot('zone');
	await p.keyboard.press('Enter');
	await d.getByLabel('Execution timeout (seconds)').fill('90');
	await d.getByRole('button', { name: 'Apply' }).dblclick();
	await p.waitForTimeout(300);
	let doc = await h.save(id);
	h.check('both are stored', /Jakarta/.test(JSON.stringify(doc.settings)) && /90/.test(JSON.stringify(doc.settings)), doc.settings);
	for (const odd of ['-5', '0', '1.5', '1e3', '99999999999']) {
		await open();
		await d.getByLabel('Execution timeout (seconds)').fill(odd);
		await d.getByRole('button', { name: 'Apply' }).click();
		await p.waitForTimeout(250);
		const still = await d.isVisible();
		const said = still ? (await d.getByRole('alert').allInnerTexts()).join(' ') : '';
		if (still) await p.keyboard.press('Escape');
		await p.waitForTimeout(200);
		h.log(`${odd}: ${still ? `refused "${said}"` : JSON.stringify((await h.save(id)).settings)} ${await p.getByTestId('canvas-notes').textContent().catch(() => '')}`);
	}
	await h.shot('end');
});

scene('variables', async (h) => {
	const p = h.page;
	await p.goto(`${h.base}/app/settings`);
	const key = p.getByLabel('Key', { exact: true });
	const value = p.getByLabel('Value', { exact: true });
	const add = p.getByRole('button', { name: 'Add variable' });
	for (const [k, v] of [['NAMA', 'satu'], ['1X', 'x'], ['a b', 'x'], ['EMOJI', '🚀 “kutip” \\ {{ $json.x }}'], ['NAMA', 'dua'], ['KOSONG', '']]) {
		await key.fill(k);
		await value.fill(v);
		await add.dblclick();
		await p.waitForTimeout(500);
		h.log(`${k}=${v}: ${JSON.stringify(await h.api('GET', '/variables').catch(String))} | said ${(await p.getByRole('alert').allInnerTexts()).join(' ; ')}`);
	}
	await key.scrollIntoViewIfNeeded();
	await h.shot('variables');
	await p.setViewportSize({ width: 375, height: 740 });
	await p.waitForTimeout(300);
	await h.shot('phone');
	h.check('no sideways scroll on a phone', await p.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
});

scene('hosted-form', async (h) => {
	const p = h.page;
	const values = [{ fieldLabel: 'Nama', fieldType: 'text', requiredField: true }, { fieldLabel: 'Email', fieldType: 'email' }, { fieldLabel: 'Umur', fieldType: 'number' }, { fieldLabel: 'Tanggal', fieldType: 'date' }, { fieldLabel: 'Catatan “panjang” 🚀', fieldType: 'textarea' }, { fieldLabel: 'Kota', fieldType: 'dropdown', fieldOptions: { values: [{ option: 'Jakarta' }, { option: 'Sleman, DIY' }] } }];
	const id = await h.make(flow('Form', [n('f', 'Form', 'formTrigger', 0, 0, { path: 'daftar', formTitle: 'Daftar', formDescription: 'Isi dulu', formFields: { values } }), n('w', 'Slow', 'jsCode', 240, 0, { mode: 'runOnceForAllItems', jsCode: 'const t=Date.now(); while(Date.now()-t<800); return $input.all()' })], [wire('f', 'w')]));
	const [hook] = await h.api('GET', `/workflows/${id}/webhooks`);
	await h.api('POST', `/workflows/${id}/activate`, {});
	await p.goto(h.base + hook.url);
	await h.shot('form');
	const button = p.getByRole('button', { name: /submit|kirim/i });
	await button.click();
	await h.shot('empty');
	await p.getByLabel(/Nama/).fill('  Ánh “x” <b>🚀</b> ');
	await p.getByLabel(/Email/).fill('a+b@contoh.id');
	await p.getByLabel(/Umur/).fill('1.05');
	await p.getByLabel(/Tanggal/).fill('2026-12-29');
	await p.getByLabel(/Catatan/).fill('baris satu\nbaris dua');
	await p.getByLabel(/Kota/).selectOption('Sleman, DIY').catch((e) => h.log(String(e).slice(0, 100)));
	await button.dblclick();
	await p.waitForTimeout(2500);
	await h.shot('sent');
	const runs = (await h.api('GET', `/executions?workflowId=${id}`)).items;
	h.check('one run from a double click on Submit', runs.length === 1, runs.map((r: any) => r.status));
	const run = await h.api('GET', `/executions/${runs[0].id}`);
	h.log(JSON.stringify(run).slice(0, 900));
	for (const [w, name] of [[375, 'phone'], [820, 'tablet']] as const) {
		await p.setViewportSize({ width: w, height: 800 });
		await p.goto(h.base + hook.url);
		await h.shot(name);
		h.check(`no sideways scroll at ${w}`, await p.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
	}
});

scene('drag-run-data-into-fields', async (h) => {
	const p = h.page;
	const id = await h.make(flow('Drag', [n('m', 'Manual Trigger', 'manual', 0, 0), n('c', 'Data', 'jsCode', 240, 0, { mode: 'runOnceForAllItems', jsCode: "return [{json:{nama:'Ánh','a b':1.05,'x\\'y':'k',daftar:[{id:12345678901234567}],kosong:null}}]" }), n('s', 'Shape', 'set', 480, 0, { assignments: { assignments: [{ id: '1', name: 'x', type: 'string', value: 'awal ' }] } })], [wire('m', 'c'), wire('c', 's')]));
	await h.open(id);
	await p.getByTestId('toolbar-run').click();
	await p.waitForTimeout(2000);
	await h.node('s').dblclick();
	await p.waitForTimeout(700);
	await h.shot('view');
	const view = p.getByRole('dialog');
	const sources = view.locator('[draggable="true"]');
	h.log(`${await sources.count()} things to drag: ${(await sources.allInnerTexts()).slice(0, 14).join(' | ').replace(/\s+/g, ' ')}`);
	const count = Math.min(await sources.count(), 6);
	const box = view.locator('[data-field="assignments"] input, [data-field="assignments"] textarea').last();
	for (let i = 0; i < count; i += 1)
		await h.step(`drag ${i}`, async () => {
			await sources.nth(i).dragTo(box);
			await p.waitForTimeout(250);
			h.log(`   ${JSON.stringify((await h.save(id)).nodes[2].parameters.assignments)}`);
			await p.keyboard.press('ControlOrMeta+z');
			await p.waitForTimeout(200);
		});
	await h.shot('dragged');
	h.log(`left: ${JSON.stringify((await h.save(id)).nodes[2].parameters.assignments)}`);
});
