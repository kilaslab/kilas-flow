import { addColumn, createDatastore, insertRow, uniqueName } from '../fixtures/datastore';
import { runWorkflow } from '../helpers/seed';
import { ALL, events, mint, openHost } from './host';
import { flow, n, scene, wire, type Hunt } from './hunt';
import { audit } from './lib';

const doc = (h: Hunt, name: string, slow = 0) =>
	flow(
		name,
		[
			n('m', 'Manual Trigger', 'manual', 0, 0),
			n('s', 'Set One', 'set', 240, 0, { assignments: { v: 'x' } }),
			...(slow ? [n('w', 'Wait', 'wait', 480, 0, { resume: 'timeInterval', amount: slow, unit: 'seconds' })] : []),
			n('h', 'HTTP Request', 'httpRequest', slow ? 720 : 480, 0, { url: h.stub.url('/ok'), method: 'GET' })
		],
		slow ? [wire('m', 's'), wire('s', 'w'), wire('w', 'h')] : [wire('m', 's'), wire('s', 'h')]
	);
const text = (s: string) => s.replace(/\s+/g, ' ').slice(0, 600);

scene('embed-commands', async (h) => {
	const id = await h.make(doc(h, 'Orders'));
	const session = await mint(h, { workflowId: id, branding: { name: 'Toko Maju', accent: '#0a7cff', theme: 'light' } });
	const { page, frames } = await openHost(h, [{ kind: 'editor', id, session }]);
	const f = frames[0];
	await f.getByTestId('toolbar-save').waitFor({ timeout: 30000 });
	await h.shot('open');
	const cmd = (c: string, ...a: any[]) => page.evaluate(([c, a]) => (window as any).kf[0][c as string](...(a as any[])).catch((e: any) => `REJECTED ${e}`), [c, a] as const);
	h.log(`save clean ${JSON.stringify(await cmd('save'))}`);
	h.log(`focus unknown ${JSON.stringify(await cmd('focusNode', 'nope'))}`);
	h.log(`focus s ${JSON.stringify(await cmd('focusNode', 's'))}`);
	await page.waitForTimeout(400);
	await h.shot('focused');
	h.log(`active in host after focusNode: ${await page.evaluate(() => document.activeElement?.tagName)}`);
	await h.step('edit then host save', async () => {
		await f.locator('.svelte-flow__node[data-id="s"]').click();
		await page.keyboard.press('ArrowRight');
		await page.keyboard.press('ArrowRight');
		await page.waitForTimeout(300);
		h.log(`save dirty ${JSON.stringify(await cmd('save'))}`);
		h.log(`position ${JSON.stringify((await h.stored(id)).nodes[1].position)}`);
	});
	h.log(`run ${JSON.stringify(await cmd('run'))}`);
	await h.shot('ran');
	await h.step('host typing keeps its keys', async () => {
		await page.locator('#outside').click();
		await page.keyboard.type('p d a tab');
		await page.keyboard.press('Backspace');
		h.check('host box holds what was typed', (await page.locator('#outside').inputValue()) === 'p d a ta');
		h.check('no step lost', (await f.locator('.svelte-flow__node').count()) === 3);
	});
	h.log(JSON.stringify(await events(page)));
	h.write('audit.json', await audit(page.frames().find((x) => x.url().includes('/embed/')) as any));
});

scene('embed-token', async (h) => {
	const id = await h.make(doc(h, 'Orders'));
	const session = await mint(h, { workflowId: id });
	const next = await mint(h, { workflowId: id });
	const { page, frames } = await openHost(h, [{ kind: 'editor', id, session }], { renew: true });
	const f = frames[0];
	let expired = false;
	let minted = 0;
	await page.exposeFunction('newSession', async () => {
		minted += 1;
		await new Promise((r) => setTimeout(r, 1500));
		return next;
	});
	await page.route(`${h.base}/api/v1/**`, async (route) => {
		if (expired && route.request().headers()['x-kilasflow-embed'] === session.token) return route.fulfill({ status: 401, contentType: 'application/problem+json', body: JSON.stringify({ title: 'Unauthorized', status: 401, detail: 'the embed session has expired' }) });
		return route.continue();
	});
	await f.getByTestId('toolbar-save').waitFor({ timeout: 30000 });
	await h.step('type while it expires', async () => {
		await f.locator('.svelte-flow__node[data-id="h"]').click();
		await page.waitForTimeout(500);
		const url = f.getByRole('textbox', { name: /url/i }).first();
		await url.click();
		await page.keyboard.press('End');
		await page.keyboard.type('?a=1');
		expired = true;
		await page.keyboard.type('&b=2');
		await page.keyboard.press('ControlOrMeta+s');
		await page.waitForTimeout(500);
		await h.shot('save-refused');
		h.log(`status ${text(await f.locator('main').innerText())}`);
		await page.keyboard.type('&c=3');
		await page.waitForTimeout(2500);
		await h.shot('renewed');
		await page.keyboard.type('&d=4');
		h.log(`box ${await url.inputValue().catch(async () => url.innerText())}`);
		await page.keyboard.press('ControlOrMeta+s');
		await page.waitForTimeout(900);
		h.log(`stored ${JSON.stringify((await h.stored(id)).nodes[2].parameters)} minted ${minted}`);
		await h.shot('saved');
	});
	h.log(JSON.stringify(await events(page)));
});

scene('embed-token-ends-in-a-run', async (h) => {
	const id = await h.make(doc(h, 'Slow', 6));
	const session = await mint(h, { workflowId: id });
	const next = await mint(h, { workflowId: id });
	const { page, frames } = await openHost(h, [{ kind: 'editor', id, session }], { renew: true });
	const f = frames[0];
	let expired = false;
	await page.exposeFunction('newSession', async () => { await new Promise((r) => setTimeout(r, 1000)); return next; });
	await page.route(`${h.base}/api/v1/**`, async (route) => {
		if (expired && route.request().headers()['x-kilasflow-embed'] === session.token) return route.fulfill({ status: 401, contentType: 'application/problem+json', body: JSON.stringify({ title: 'Unauthorized', status: 401, detail: 'the embed session has expired' }) });
		return route.continue();
	});
	await f.getByTestId('canvas-execute').click({ timeout: 30000 });
	await page.waitForTimeout(1500);
	expired = true;
	await page.waitForTimeout(2500);
	await h.shot('after-expiry');
	await page.waitForTimeout(6000);
	await h.shot('end');
	const e = await events(page);
	h.log(JSON.stringify(e));
	h.check('host hears the end of the run', e.some((x) => x.type === 'execution-finished' && x.status === 'succeeded'));
});

scene('embed-read-only-and-few-scopes', async (h) => {
	const id = await h.make(doc(h, 'Orders'));
	for (const [name, scopes, extra] of [
		['read', ['workflow:read'], {}],
		['write', ['workflow:write'], {}],
		['run', ['workflow:run'], {}],
		['hidden-run', ALL, { branding: { hideRun: true, hideSave: true, name: 'Acme' } }],
		['publish', ['workflow:write', 'workflow:publish'], {}]
	] as const) {
		await h.step(name, async () => {
			const session = await mint(h, { workflowId: id, scopes, ...extra });
			const page = await h.page.context().newPage();
			h.watch(page, `${name} `);
			const { frames } = await openHost(h, [{ kind: 'editor', id, session }], { page });
			const f = frames[0];
			await f.locator('.svelte-flow__node').first().waitFor({ timeout: 30000 });
			await page.waitForTimeout(500);
			await h.shot(`${name}`, page);
			h.log(`${name} buttons: ${JSON.stringify(await f.getByRole('button').evaluateAll((b) => b.map((x) => (x.getAttribute('aria-label') ?? x.textContent ?? '').trim()).filter(Boolean)))}`);
			await f.locator('.svelte-flow__node[data-id="h"]').click();
			await page.waitForTimeout(400);
			await page.keyboard.press('Delete');
			await page.waitForTimeout(200);
			h.log(`${name} nodes after Delete ${await f.locator('.svelte-flow__node').count()}`);
			await page.keyboard.press('ControlOrMeta+Enter');
			await page.waitForTimeout(700);
			await f.locator('.svelte-flow__node[data-id="s"]').dblclick();
			await page.waitForTimeout(600);
			await h.shot(`${name}-node`, page);
			h.log(`${name} events ${JSON.stringify(await events(page))}`);
			await page.close();
		});
	}
});

scene('embed-two-editors', async (h) => {
	const a = await h.make(doc(h, 'First flow'));
	const b = await h.make(doc(h, 'Second flow'));
	const store = await createDatastore(h.base, uniqueName('Kontak'));
	await addColumn(h.base, store.id, 'nama', 'string');
	await insertRow(h.base, store.id, { nama: 'Rina' });
	const { page, frames } = await openHost(h, [
		{ kind: 'editor', id: a, session: await mint(h, { workflowId: a, branding: { theme: 'light', name: 'Satu' } }), style: 'height:420px', options: { locale: 'id' } },
		{ kind: 'editor', id: b, session: await mint(h, { workflowId: b, branding: { theme: 'dark', name: 'Two' } }), style: 'height:420px', options: { locale: 'en' } },
		{ kind: 'datastore', id: store.id, session: await mint(h, { datastoreId: store.id }), style: 'height:300px' }
	]);
	for (const f of frames.slice(0, 2)) await f.getByTestId('toolbar-save').waitFor({ timeout: 30000 });
	await page.waitForTimeout(800);
	await page.setViewportSize({ width: 1440, height: 1250 });
	await h.shot('both');
	await h.step('edit both', async () => {
		for (const i of [0, 1]) {
			await frames[i].locator('.svelte-flow__node[data-id="s"]').click();
			await page.keyboard.press('Shift+ArrowDown');
			await page.waitForTimeout(200);
		}
		await page.keyboard.press('ControlOrMeta+s');
		await page.waitForTimeout(800);
		h.log(`a ${JSON.stringify((await h.stored(a)).nodes[1].position)} b ${JSON.stringify((await h.stored(b)).nodes[1].position)}`);
	});
	await h.step('copy from one, paste in the other', async () => {
		await page.context().grantPermissions(['clipboard-read', 'clipboard-write']).catch(() => undefined);
		await frames[0].locator('.svelte-flow__node[data-id="s"]').click();
		await page.keyboard.press('ControlOrMeta+c');
		await page.waitForTimeout(200);
		const box = (await frames[1].getByTestId('workflow-canvas').boundingBox())!;
		await page.mouse.click(box.x + 30, box.y + box.height * 0.5);
		await page.keyboard.press('ControlOrMeta+v');
		await page.waitForTimeout(500);
		h.log(`second has ${await frames[1].locator('.svelte-flow__node').count()} steps`);
	});
	await h.shot('after');
	h.log(JSON.stringify(await events(page)));
});

scene('embed-unmount', async (h) => {
	const id = await h.make(doc(h, 'Slow', 5));
	const { page, frames } = await openHost(h, [{ kind: 'editor', id, session: await mint(h, { workflowId: id }) }]);
	await frames[0].getByTestId('toolbar-save').waitFor({ timeout: 30000 });
	h.log(
		`run then unmount: ${await page.evaluate(async () => {
			const w = window as any;
			const running = w.kf[0].run().then((x: any) => JSON.stringify(x), (e: any) => `REJECTED ${e}`);
			await new Promise((r) => setTimeout(r, 1500));
			w.kf[0].unmount();
			return running;
		})}`
	);
	h.log(`frames left ${await page.locator('iframe').count()}`);
	await page.evaluate(() => (window as any).mount(0));
	await frames[0].getByTestId('toolbar-save').waitFor({ timeout: 30000 });
	await page.waitForTimeout(1200);
	await h.shot('mounted-again-during-the-run');
	await page.waitForTimeout(6000);
	h.log(JSON.stringify((await h.api('GET', `/executions?workflowId=${id}`)).items.map((x: any) => x.status)));
	h.log(JSON.stringify(await events(page)));
});

scene('embed-375-and-short', async (h) => {
	const id = await h.make(doc(h, 'Pesanan masuk dari WhatsApp dengan nama yang panjang sekali'));
	for (const [name, w, hgt, style, locale, theme] of [['phone', 375, 720, 'height:600px', 'id', 'light'], ['short', 1200, 500, 'height:360px', 'id', 'dark'], ['narrow', 1200, 800, 'height:600px;width:520px', 'en', 'light']] as const) {
		await h.step(name, async () => {
			const page = await h.page.context().newPage();
			h.watch(page, `${name} `);
			await page.setViewportSize({ width: w, height: hgt });
			const { frames } = await openHost(h, [{ kind: 'editor', id, session: await mint(h, { workflowId: id, branding: { theme, name: 'Toko Maju Jaya Abadi Sentosa' } }), style, options: { locale } }], { page });
			const f = frames[0];
			await f.getByTestId('toolbar-save').waitFor({ timeout: 30000 });
			await page.waitForTimeout(600);
			await h.shot(name, page);
			h.write(`${name}-audit.json`, await audit(page.frames().find((x) => x.url().includes('/embed/')) as any));
			await f.getByTestId('toolbar-add-step').click();
			await page.waitForTimeout(500);
			await h.shot(`${name}-picker`, page);
			await page.keyboard.press('Escape');
			await f.locator('.svelte-flow__node[data-id="h"]').click({ force: true });
			await page.waitForTimeout(500);
			await h.shot(`${name}-panel`, page);
			await f.locator('.svelte-flow__node[data-id="h"]').dblclick({ force: true, timeout: 3000 }).catch((e) => h.log(`dbl ${String(e).slice(0, 80)}`));
			await page.waitForTimeout(600);
			await h.shot(`${name}-view`, page);
			await page.keyboard.press('Escape');
			for (const b of [/settings|pengaturan/i, /history|riwayat/i, /shortcut|pintasan/i]) {
				await f.getByRole('button', { name: b }).first().click({ timeout: 2500 }).catch((e) => h.log(`no ${b} ${String(e).slice(0, 80)}`));
				await page.waitForTimeout(500);
				await h.shot(`${name}-${String(b).slice(1, 9)}`, page);
				const d = f.getByRole('dialog').last();
				if (await d.count()) {
					const box = await d.boundingBox();
					const fb = await page.locator('iframe').boundingBox();
					h.log(`${name} ${b} dialog ${JSON.stringify(box)} frame ${JSON.stringify(fb)}`);
					h.write(`${name}-dialog-${String(b).slice(1, 9)}.json`, await audit(page.frames().find((x) => x.url().includes('/embed/')) as any, '[role=dialog]'));
				}
				await page.keyboard.press('Escape');
				await page.waitForTimeout(300);
			}
			await page.close();
		});
	}
});

scene('embed-runs-and-table', async (h) => {
	const id = await h.make(doc(h, 'Orders'));
	for (let i = 0; i < 30; i += 1) await runWorkflow(h.base, id).catch(() => undefined);
	const store = await createDatastore(h.base, uniqueName('Kontak pelanggan'));
	await addColumn(h.base, store.id, 'nama', 'string');
	await addColumn(h.base, store.id, 'umur', 'number');
	await addColumn(h.base, store.id, 'aktif', 'boolean');
	await addColumn(h.base, store.id, 'sejak', 'date');
	for (let i = 0; i < 12; i += 1) await insertRow(h.base, store.id, { nama: `Orang ${i}`, umur: i, aktif: i % 2 === 0, sejak: '2026-12-01T00:00:00Z' });
	for (const [name, w, locale, theme, scopes] of [['wide', 1200, 'id', 'light', ['datastore:write']], ['phone', 375, 'id', 'dark', ['datastore:write']], ['read', 1200, 'en', 'system', ['datastore:read']]] as const) {
		await h.step(name, async () => {
			const page = await h.page.context().newPage();
			h.watch(page, `${name} `);
			await page.setViewportSize({ width: w, height: 1150 });
			const session = await mint(h, { workflowId: id, scopes: ['workflow:run'], branding: { theme } });
			const table = await mint(h, { datastoreId: store.id, scopes, branding: { theme } });
			const { frames } = await openHost(h, [{ kind: 'executions', id, session, style: 'height:480px', options: { locale } }, { kind: 'datastore', id: store.id, session: table, style: 'height:560px', options: { locale } }], { page });
			await frames[0].getByTestId('embed-execution-row').first().waitFor({ timeout: 30000 });
			await page.waitForTimeout(700);
			await h.shot(`${name}`, page);
			for (const fr of page.frames().filter((x) => x.url().includes('/embed/'))) h.write(`${name}-${fr.url().includes('datastores') ? 'table' : 'runs'}.json`, await audit(fr as any));
			await frames[0].getByTestId('embed-open-execution').nth(3).click();
			await page.waitForTimeout(900);
			await h.shot(`${name}-trace`, page);
			if (name !== 'read') {
				await frames[1].getByRole('button', { name: /^(Edit|Ubah).*nama/i }).first().click().catch((e) => h.log(String(e).slice(0, 200)));
				await page.keyboard.press('ControlOrMeta+a');
				await page.keyboard.type('Sari');
				await page.keyboard.press('Enter');
				await page.waitForTimeout(600);
			}
			h.log(`refresh ${JSON.stringify(await page.evaluate(() => (window as any).kf[1].refresh().catch((e: any) => String(e))))}`);
			await h.shot(`${name}-edited`, page);
			h.log(text(await frames[1].locator('main').innerText()));
			h.log(`events ${JSON.stringify((await events(page)).map((e) => ({ ...e, at: 0 })))}`);
			await page.close();
		});
	}
});

scene('embed-confined', async (h) => {
	const one = await h.api('POST', '/credentials', { name: 'CRM milik toko', type: 'httpHeaderAuth', fields: { name: 'X-Key', value: 'a' }, allowedDomains: ['127.0.0.1'] }, 201);
	await h.api('POST', '/credentials', { name: 'Rahasia lain', type: 'httpHeaderAuth', fields: { name: 'X-Key', value: 'b' } }, 201);
	const id = await h.make(doc(h, 'Orders'));
	const session = await mint(h, { workflowId: id, allow: { credentials: [one.id], nodeTypes: ['kilasflow.if', 'kilasflow.set', 'kilasflow.httpRequest', 'kilasflow.manual'] } });
	const { page, frames } = await openHost(h, [{ kind: 'editor', id, session }]);
	const f = frames[0];
	await f.getByTestId('toolbar-add-step').click({ timeout: 30000 });
	await page.waitForTimeout(500);
	await h.shot('picker');
	h.log(`picker: ${text(await f.getByTestId('node-picker').innerText())}`);
	await page.keyboard.type('slack');
	await page.waitForTimeout(400);
	await h.shot('picker-nothing');
	h.log(`slack: ${text(await f.getByTestId('node-picker').innerText())}`);
	await page.keyboard.press('Escape');
	await page.keyboard.press('Escape');
	await f.locator('.svelte-flow__node[data-id="h"]').click();
	await page.waitForTimeout(600);
	await f.getByRole('button', { name: /authentication/i }).first().click({ timeout: 3000 }).catch(async () => f.getByRole('combobox').first().click().catch(() => undefined));
	await page.waitForTimeout(400);
	await h.shot('auth');
	h.log(`panel: ${text(await f.getByTestId('node-inspector').innerText().catch(() => ''))}`);
	await h.step('paste a step that is not allowed', async () => {
		await page.keyboard.press('Escape');
		await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
		await page.evaluate(() => navigator.clipboard.writeText(JSON.stringify({ nodes: [{ parameters: { select: 'channel', text: 'hi' }, id: 'x1', name: 'Slack', type: 'n8n-nodes-base.slack', typeVersion: 2, position: [0, 200] }], connections: {} })));
		const box = (await f.getByTestId('workflow-canvas').boundingBox())!;
		await page.mouse.click(box.x + 30, box.y + box.height * 0.6);
		await page.keyboard.press('ControlOrMeta+v');
		await page.waitForTimeout(900);
		await h.shot('pasted');
		await page.keyboard.press('ControlOrMeta+s');
		await page.waitForTimeout(900);
		await h.shot('saved');
		h.log(text(await f.locator('main').innerText()));
	});
	h.log(JSON.stringify(await events(page)));
});
