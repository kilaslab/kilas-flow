import { flow, n, scene, wire } from './hunt';

const DOC = (name: string, url = 'https://example.com/a') => flow(name, [n('m', 'Manual Trigger', 'manual', 0, 0), n('h', 'Call API', 'httpRequest', 240, 0, { method: 'GET', url }), n('z', 'Last', 'noOp', 480, 0)], [wire('m', 'h'), wire('h', 'z')]);

scene('offline-save-and-run', async (h) => {
	const id = await h.make(DOC('Offline', h.stub.url('/items')));
	const p = h.page;
	await h.open(id);
	await h.node('h').click();
	const url = p.getByRole('region', { name: 'Call API properties' }).getByRole('textbox', { name: 'URL', exact: true });
	await url.fill(h.stub.url('/items?x=1'));
	await p.context().setOffline(true);
	await p.keyboard.press('ControlOrMeta+s');
	await p.waitForTimeout(700);
	await h.shot('offline-save');
	h.log(`alerts ${(await p.getByRole('alert').allTextContents()).join('|')}`);
	h.check('the edit is kept', (await url.inputValue()).endsWith('x=1') && (await p.getByTestId('toolbar-save').isEnabled()));
	await p.getByTestId('toolbar-run').click();
	await p.waitForTimeout(1200);
	await h.shot('offline-run');
	h.check('Execute is back after a run that never started', /Execute/.test((await p.getByTestId('toolbar-run').textContent()) ?? ''), await p.getByTestId('toolbar-run').textContent());
	await p.context().setOffline(false);
	await p.keyboard.press('ControlOrMeta+s');
	await p.waitForTimeout(700);
	h.check('saves once back online', (await h.stored(id)).nodes[1].parameters.url.endsWith('x=1'));
	await p.getByTestId('toolbar-run').click();
	await p.waitForTimeout(2500);
	await h.shot('online-run');
	h.log(`notes ${await p.getByTestId('canvas-notes').textContent().catch(() => '')} alerts ${(await p.getByRole('alert').allTextContents()).join('|')}`);
});

scene('offline-in-the-middle-of-a-run', async (h) => {
	const doc = flow('Mid run', [n('m', 'Manual Trigger', 'manual', 0, 0), n('w', 'Wait', 'wait', 240, 0, { amount: 4, unit: 'seconds' }), n('z', 'Last', 'noOp', 480, 0)], [wire('m', 'w'), wire('w', 'z')]);
	const id = await h.make(doc);
	const p = h.page;
	await h.open(id);
	await p.getByTestId('toolbar-run').click();
	await p.waitForTimeout(1200);
	await h.shot('running');
	await p.context().setOffline(true);
	await p.waitForTimeout(6000);
	await h.shot('offline');
	h.log(`run button ${await p.getByTestId('toolbar-run').textContent()} notes ${await p.getByTestId('canvas-notes').textContent().catch(() => '')}`);
	await p.context().setOffline(false);
	await p.waitForTimeout(8000);
	await h.shot('online');
	h.log(`run button ${await p.getByTestId('toolbar-run').textContent()} notes ${await p.getByTestId('canvas-notes').textContent().catch(() => '')} status ${await h.node('z').locator('[data-run-status]').getAttribute('data-run-status').catch(() => 'none')}`);
	h.check('the canvas shows the end of the run after the line came back', /Execute/.test((await p.getByTestId('toolbar-run').textContent()) ?? ''));
	const list = await h.api('GET', `/executions?workflowId=${id}`);
	h.log(`runs on the server ${list.items.map((x: any) => x.status)}`);
});

scene('double-clicks', async (h) => {
	const p = h.page;
	const count = async () => (await h.api('GET', '/workflows?limit=100')).items?.length ?? (await h.api('GET', '/workflows?limit=100')).length;
	await p.goto(`${h.base}/app/workflows`);
	await p.waitForTimeout(600);
	await h.shot('list');
	const before = await count();
	await p.getByRole('button', { name: /new workflow|create workflow/i }).first().dblclick();
	await p.waitForTimeout(500);
	await h.shot('dialog');
	const dialog = p.getByRole('dialog');
	if (await dialog.count()) {
		await dialog.getByRole('textbox').first().fill('Twice');
		await dialog.getByRole('button', { name: /create/i }).last().dblclick();
	}
	await p.waitForTimeout(1500);
	h.check('a double click creates one workflow', (await count()) === before + 1, [before, await count(), p.url()]);
	await h.shot('created');
	const id = await h.make(DOC('Run twice', h.stub.url('/items')));
	await h.open(id);
	for (const button of ['toolbar-run', 'canvas-execute']) {
		const was = (await h.api('GET', `/executions?workflowId=${id}`)).items.length;
		await p.getByTestId(button).dblclick();
		await p.waitForTimeout(2500);
		const now = (await h.api('GET', `/executions?workflowId=${id}`)).items;
		h.check(`a double click on ${button} runs once`, now.length === was + 1, [was, now.length, now.map((x: any) => x.status)]);
	}
	await h.node('z').click();
	const switchOn = p.getByTestId('editor-active-switch');
	await switchOn.dblclick();
	await p.waitForTimeout(1200);
	h.log(`switch after a double click: ${await switchOn.getAttribute('aria-checked')} server ${(await h.api('GET', `/workflows/${id}`)).active}`);
	await h.shot('switch');
	await p.getByTestId('node-view').count();
	const runs = (await h.api('GET', `/executions?workflowId=${id}`)).items;
	await p.goto(`${h.base}/executions/${runs[0].id}`);
	await p.waitForTimeout(800);
	await p.getByTestId('retry-execution').dblclick().catch((e) => h.log(String(e).slice(0, 120)));
	await p.waitForTimeout(400);
	await h.shot('retry');
	const item = p.getByRole('menuitem').first();
	if (await item.count()) await item.dblclick().catch(() => undefined);
	await p.waitForTimeout(1500);
	h.log(`runs after a double retry: ${(await h.api('GET', `/executions?workflowId=${id}`)).items.length} (was ${runs.length})`);
});

scene('server-errors-on-save', async (h) => {
	const id = await h.make(DOC('Save errors'));
	const p = h.page;
	await h.open(id);
	await h.node('h').click();
	const url = p.getByRole('region', { name: 'Call API properties' }).getByRole('textbox', { name: 'URL', exact: true });
	let status = 500;
	await p.route(`**/api/v1/workflows/${id}`, async (route) => (route.request().method() === 'PUT' && status ? route.fulfill({ status, contentType: status === 502 ? 'text/html' : 'application/json', body: status === 502 ? '<html>Bad gateway</html>' : JSON.stringify({ title: 'x', status, detail: '' }) }) : route.continue()));
	for (const code of [500, 502, 503, 413, 429]) {
		status = code;
		await url.fill(`https://example.com/${code}`);
		await p.keyboard.press('ControlOrMeta+s');
		await p.waitForTimeout(400);
		h.log(`${code}: ${(await p.getByRole('alert').allTextContents()).join('|')}`);
		h.check(`${code} keeps the edit`, (await url.inputValue()).endsWith(String(code)));
	}
	await h.shot('error');
	status = 0;
	// Typing goes on while a slow save is on its way.
	await p.route(`**/api/v1/workflows/${id}`, async (route) => { if (route.request().method() === 'PUT') await new Promise((r) => setTimeout(r, 900)); await route.fallback(); });
	await url.fill('https://example.com/slow');
	await p.keyboard.press('ControlOrMeta+s');
	await url.focus();
	await p.keyboard.press('End');
	await p.keyboard.type('-and-more', { delay: 60 });
	await p.waitForTimeout(1500);
	h.check('typing during a save is not lost', (await url.inputValue()) === 'https://example.com/slow-and-more', await url.inputValue());
	h.check('and is still marked unsaved', await p.getByTestId('toolbar-save').isEnabled());
	const d = await h.save(id);
	h.check('and saves', d.nodes[1].parameters.url === 'https://example.com/slow-and-more', d.nodes[1].parameters.url);
});
