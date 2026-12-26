import { flow, n, scene, wire } from './hunt';

const DOC = (name: string) => flow(name, [n('m', 'Manual Trigger', 'manual', 0, 0), n('h', 'Call API', 'httpRequest', 240, 0, { method: 'GET', url: 'https://example.com/a' }), n('z', 'Last', 'noOp', 480, 0)], [wire('m', 'h'), wire('h', 'z')]);

scene('credential-inside-a-step', async (h) => {
	const p = h.page;
	const id = await h.make(DOC('Credential'));
	await h.open(id);
	await h.node('h').click();
	const panel = p.getByRole('region', { name: 'Call API properties' });
	await panel.getByTestId('credential-auth-type').click();
	await p.getByRole('option', { name: 'HTTP Header Auth', exact: true }).click();
	await p.waitForTimeout(300);
	await h.shot('none-yet');
	await panel.getByTestId('credential-create-here').click();
	const d = p.getByRole('dialog');
	await d.getByRole('textbox', { name: 'Name', exact: true }).fill('Kunci 🚀');
	await d.getByRole('textbox', { name: 'Header name', exact: true }).fill('X-Key');
	await d.getByRole('textbox', { name: /value/i }).or(d.locator('input[type=password]')).last().fill('rahasia');
	await h.shot('filled');
	await d.getByRole('button', { name: 'Save credential' }).dblclick();
	await p.waitForTimeout(800);
	const list = await h.api('GET', '/credentials?limit=100');
	h.check('one credential from a double click', list.length === 1, list.map((c: any) => c.name));
	await h.shot('saved');
	let doc = await h.save(id);
	h.check('it is on the step', Object.values(doc.nodes[1].credentials ?? {}).includes(list[0]?.id), doc.nodes[1].credentials);
	await p.getByTestId('undo-toolbar').click();
	await p.waitForTimeout(150);
	doc = await h.save(id);
	h.log(`after undo: ${JSON.stringify(doc.nodes[1].credentials ?? null)}`);
	await p.getByTestId('redo-toolbar').click();
	await h.save(id);
	await h.api('DELETE', `/credentials/${list[0].id}`, undefined, 204).catch((e) => h.log(`delete while used: ${String(e).slice(0, 200)}`));
	await h.open(id);
	await h.node('h').click();
	await p.waitForTimeout(300);
	await h.shot('gone');
	h.log(`panel after the credential is gone: ${(await panel.innerText()).replace(/\s+/g, ' ').slice(0, 300)}`);
});

scene('workflow-settings', async (h) => {
	const p = h.page;
	const id = await h.make(DOC('Settings'));
	await h.open(id);
	const open = async () => { await p.getByTestId('workflow-settings-toolbar').or(p.getByRole('button', { name: 'Workflow settings' })).first().click(); await p.waitForTimeout(250); };
	await open();
	const d = p.getByTestId('workflow-settings-dialog');
	await h.shot('dialog');
	h.log((await d.innerText()).replace(/\s+/g, ' ').slice(0, 600));
	await d.getByLabel('Timezone').click();
	await p.keyboard.type('Jakarta');
	await p.waitForTimeout(250);
	await h.shot('zone');
	await p.keyboard.press('Enter');
	await p.waitForTimeout(150);
	await d.getByRole('button', { name: 'Apply' }).click();
	await p.waitForTimeout(250);
	let doc = await h.save(id);
	h.check('the zone is stored', /Jakarta/.test(JSON.stringify(doc.settings)), doc.settings);
	await p.getByTestId('undo-toolbar').click();
	doc = await h.save(id);
	h.log(`after undo ${JSON.stringify(doc.settings)}`);
	await open();
	for (const box of await d.locator('input:not([type=checkbox])').all()) {
		await box.fill('-5').catch(() => undefined);
	}
	await d.getByRole('button', { name: 'Apply' }).click();
	await p.waitForTimeout(250);
	await h.shot('odd');
	h.log(`odd values: ${(await d.innerText().catch(() => 'closed')).replace(/\s+/g, ' ').slice(0, 700)}`);
});

scene('history', async (h) => {
	const p = h.page;
	const id = await h.make(DOC('History'));
	for (const name of ['Two', 'Three']) { const doc = DOC('History'); doc.nodes[2].name = name; await h.api('PUT', `/workflows/${id}`, doc); }
	await h.open(id);
	await p.getByRole('button', { name: 'History', exact: true }).or(p.getByRole('button', { name: /version|history/i })).first().click();
	await p.waitForTimeout(600);
	await h.shot('open');
	const panel = p.locator('[data-history-panel]');
	h.log((await panel.innerText()).replace(/\s+/g, ' ').slice(0, 400));
	await panel.getByText(/Revision 1\b|\b1\b/).first().click();
	await p.waitForTimeout(700);
	await h.shot('preview');
	h.log(`canvas shows ${await h.node('z').textContent()}`);
	await panel.getByRole('button', { name: /restore/i }).first().click();
	await p.waitForTimeout(400);
	await h.shot('restore-asks');
	await p.getByRole('button', { name: /restore/i }).last().dblclick();
	await p.waitForTimeout(1200);
	await h.shot('restored');
	const w = await h.api('GET', `/workflows/${id}`);
	h.check('restored once', w.latestVersion.revision === 4 && w.latestVersion.document.nodes[2].name === 'Last', [w.latestVersion.revision, w.latestVersion.document.nodes[2].name]);
	h.log(`undo offered: ${await p.getByTestId('undo-toolbar').isEnabled()}`);
});

scene('language-and-theme-keep-edits', async (h) => {
	const p = h.page;
	const id = await h.make(DOC('Bahasa'));
	await h.open(id);
	await h.node('h').click();
	await p.getByRole('region', { name: 'Call API properties' }).getByRole('textbox', { name: 'URL', exact: true }).fill('https://example.com/unsaved');
	const language = p.getByRole('combobox', { name: 'Language', exact: true });
	await language.click();
	await p.getByRole('option', { name: 'Bahasa Indonesia' }).click();
	await p.waitForTimeout(600);
	await h.shot('id');
	h.check('the unsaved edit is there after a change of language', (await p.locator('textarea, input').evaluateAll((e) => e.some((x) => (x as HTMLInputElement).value.includes('unsaved')))));
	h.log(`undo ${await p.getByTestId('undo-toolbar').isEnabled()} save ${await p.getByTestId('toolbar-save').isEnabled()}`);
	await p.getByTestId('toolbar-save').click();
	await p.waitForTimeout(500);
	h.check('saved', (await h.stored(id)).nodes[1].parameters.url.endsWith('unsaved'));
	await p.getByTestId('toolbar-add-step').click();
	await p.waitForTimeout(200);
	await p.keyboard.type('formulir');
	await p.waitForTimeout(150);
	await p.keyboard.press('Enter');
	await p.waitForTimeout(400);
	h.log(`new step in Indonesian: ${(await h.save(id)).nodes.map((x: any) => x.name)}`);
	await h.shot('step');
});

scene('pinned-data', async (h) => {
	const p = h.page;
	const id = await h.make(DOC('Pins'));
	await h.open(id);
	await h.node('h').click();
	await h.node('h').focus();
	await p.keyboard.press('p');
	const d = p.getByTestId('pinned-data-dialog');
	const type = async (text: string) => { await d.locator('.cm-content').click(); await p.keyboard.press('ControlOrMeta+a'); await p.keyboard.press('Delete'); await p.evaluate((t) => document.execCommand('insertText', false, t), text); await p.getByTestId('pinned-data-save').click(); await p.waitForTimeout(300); };
	for (const text of ['', '{', '5', '"x"', '[1,2]', '[]', '{"a":1}', '[{"json":{"a":1}},{"b":2}]']) {
		if (!(await d.isVisible())) { await h.node('h').click({ button: 'right' }); await p.getByRole('menuitem', { name: 'Edit pinned data' }).click(); await p.waitForTimeout(300); }
		await type(text);
		h.log(`${text}: ${(await d.isVisible()) ? (await p.getByTestId('pinned-data-error').textContent().catch(() => 'open, no error')) : `stored ${JSON.stringify((await h.save(id)).pinData)}`}`);
	}
	await h.shot('pinned');
	if (await d.isVisible()) await p.keyboard.press('Escape');
	await h.node('h').click();
	await h.node('h').focus();
	await p.keyboard.press('F2');
	await p.locator('#node-rename-input').fill('Renamed');
	await p.keyboard.press('Enter');
	h.log(`pin after a rename: ${JSON.stringify((await h.save(id)).pinData)}`);
	await h.node('h').click();
	await h.node('h').focus();
	await p.keyboard.press('ControlOrMeta+d');
	await p.waitForTimeout(200);
	h.log(`pin after duplicating: ${JSON.stringify((await h.save(id)).pinData)}`);
	await p.getByTestId('toolbar-run').click();
	await p.waitForTimeout(1500);
	h.log(`${await p.getByTestId('canvas-notes').textContent().catch(() => '')}`);
	await h.shot('ran');
});

scene('options-and-modes', async (h) => {
	const p = h.page;
	const id = await h.make(flow('Options', [n('m', 'Manual Trigger', 'manual', 0, 0), n('s', 'Shape', 'set', 240, 0, { assignments: { assignments: [{ id: '1', name: 'x', type: 'string', value: 'v' }] } }), n('i', 'Check', 'if', 480, 0, { conditions: { combinator: 'and', conditions: [{ leftValue: 'a', rightValue: 'b', operator: { type: 'string', operation: 'equals' } }] } }), n('h', 'Call API', 'httpRequest', 240, 200, { method: 'POST', url: 'https://example.com', sendBody: true, bodyType: 'json', bodyFields: { a: '1', b: { mode: 'expression', value: '{{ $json.x }}' } } })], [wire('m', 's'), wire('s', 'i')]));
	await h.open(id);
	const before = JSON.stringify((await h.save(id)).nodes);
	for (const [node, name, field] of [['s', 'Shape', 'assignments'], ['i', 'Check', 'conditions'], ['h', 'Call API', 'bodyFields']])
		await h.step(`flip ${field}`, async () => {
			await h.node(node).click();
			const panel = p.getByRole('region', { name: `${name} properties` });
			const flip = panel.locator(`[data-field="${field}"] [data-mode-toggle]`).first();
			await flip.click();
			await p.waitForTimeout(200);
			await h.shot(`${field}-expression`);
			await flip.click();
			await p.waitForTimeout(200);
			const after = JSON.stringify((await h.save(id)).nodes);
			h.check(`${field} there and back is unchanged`, after === before, after.slice(0, 700));
			await panel.locator(`[data-field="${field}"]`).getByRole('button', { name: /^Add/ }).last().click();
			await p.waitForTimeout(150);
			await p.keyboard.type('nama');
			await p.waitForTimeout(150);
			await h.shot(`${field}-added`);
			h.log(`typed after Add: ${JSON.stringify((await h.save(id)).nodes.find((x: any) => x.id === node).parameters[field]).slice(0, 400)}`);
			while (JSON.stringify((await h.save(id)).nodes) !== before && (await p.getByTestId('undo-toolbar').isEnabled())) await p.getByTestId('undo-toolbar').click();
			h.check('undo back to the start', JSON.stringify((await h.save(id)).nodes) === before);
		});
});

scene('chat', async (h) => {
	const p = h.page;
	const id = await h.make(flow('Chat', [n('c', 'When chat message received', 'chatTrigger', 0, 0), n('s', 'Reply', 'set', 240, 0, { assignments: { output: { mode: 'expression', value: '{{ $json.chatInput }}' } } })], [wire('c', 's')]));
	await h.open(id);
	await p.getByTestId('workflow-chat-button').click();
	const box = p.getByTestId('workflow-chat-input');
	await box.fill('satu');
	await box.press('Enter');
	await box.press('Enter');
	await box.fill('dua');
	await box.press('Enter');
	await p.waitForTimeout(4000);
	h.log(`messages: ${(await p.getByTestId('workflow-chat-messages').innerText()).replace(/\s+/g, ' ').slice(0, 300)}`);
	h.log(`left in the box: "${await box.inputValue()}" runs ${(await h.api('GET', `/executions?workflowId=${id}`)).items.length}`);
	await box.fill('baris satu\nbaris dua\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n<b>x</b> [x](javascript:alert(1)) `kode`');
	await box.press('Enter');
	await p.waitForTimeout(2500);
	await h.shot('markdown');
	await p.getByTestId('workflow-chat-new').click();
	await p.waitForTimeout(400);
	await h.shot('new');
	h.log(`after New: ${(await p.getByTestId('workflow-chat-messages').innerText().catch(() => '')).replace(/\s+/g, ' ').slice(0, 200)}`);
});

scene('schedules-and-variables', async (h) => {
	const p = h.page;
	const id = await h.make(flow('Jadwal', [n('m', 'Manual Trigger', 'manual', 0, 0), n('z', 'After', 'noOp', 240, 0)], [wire('m', 'z')]));
	h.log(id);
	await p.goto(`${h.base}/schedules`);
	await p.getByRole('button', { name: 'New schedule' }).first().click();
	await p.waitForTimeout(400);
	const d = p.getByRole('dialog');
	await h.shot('schedule');
	h.log((await d.innerText()).replace(/\s+/g, ' ').slice(0, 500));
	await d.getByRole('button', { name: 'Save schedule' }).click();
	await p.waitForTimeout(400);
	await h.shot('schedule-empty');
	h.log(`empty: ${(await d.getByRole('alert').allTextContents()).join('|')}`);
	await p.keyboard.press('Escape');
	await p.goto(`${h.base}/settings`);
	const add = async (name: string, value: string) => {
		await p.getByRole('button', { name: 'Add variable' }).first().click();
		const v = p.getByRole('dialog');
		await v.getByRole('textbox').nth(0).fill(name);
		await v.getByRole('textbox').nth(1).fill(value);
		await v.getByRole('button', { name: /add variable|save/i }).last().dblclick();
		await p.waitForTimeout(500);
		h.log(`variable ${name}: ${(await v.isVisible().catch(() => false)) ? `refused ${(await v.getByRole('alert').allTextContents()).join('|')}` : 'saved'}`);
		if (await v.isVisible().catch(() => false)) await p.keyboard.press('Escape');
		await p.waitForTimeout(200);
	};
	await h.step('variables', async () => {
		await add('API_URL', 'https://example.com');
		await add('API_URL', 'again');
		await add('nama toko', 'x');
		await add('', 'x');
		await add('EMPTY', '');
		await h.shot('variables');
		h.log(JSON.stringify(await h.api('GET', '/variables')).slice(0, 500));
	});
});
