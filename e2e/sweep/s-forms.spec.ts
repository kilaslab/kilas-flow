import { flow, n, scene, wire } from './hunt';
import { audit } from './lib';

const text = (s: string) => s.replace(/\s+/g, ' ').slice(0, 700);

scene('credential-every-type', async (h) => {
	const p = h.page;
	const raw = await h.api('GET', '/credential-types');
	const types = (raw.items ?? raw) as any[];
	await p.setViewportSize({ width: 1280, height: 720 });
	for (const t of types)
		await h.step(t.id, async () => {
			const fields: Record<string, string> = {};
			for (const f of t.fields ?? []) fields[f.key] = f.default ?? (f.kind === 'number' ? '1' : f.kind === 'boolean' ? 'true' : f.kind === 'json' ? '{"a":"b"}' : f.options?.length ? f.options[0].value : /url|host/i.test(f.key) ? 'https://example.com' : 'val');
			const made = await h.api('POST', '/credentials', { name: `C ${t.id}`, type: t.id, fields }, 201);
			await p.goto(`${h.base}/credentials`);
			const row = p.locator('tr, li', { hasText: `C ${t.id}` }).first();
			await row.waitFor();
			await row.getByRole('button').first().click().catch(() => undefined);
			if (!(await p.getByRole('dialog').count())) {
				await row.getByRole('button', { name: /edit/i }).first().click({ timeout: 2000 }).catch(() => undefined);
				await p.getByRole('menuitem', { name: /edit/i }).first().click({ timeout: 2000 }).catch(() => undefined);
			}
			const d = p.getByRole('dialog');
			await d.waitFor({ timeout: 3000 });
			await p.waitForTimeout(200);
			const found = await audit(p, '[role=dialog]');
			if (Object.keys(found).length) h.log(`${t.id} ${JSON.stringify(found).slice(0, 700)}`);
			if ((t.fields ?? []).some((f: any) => f.kind === 'json' || f.kind === 'multiline' || f.visibleWhen) || ['httpHeaderAuth', 'googleSheetsOAuth2Api', 'smtp', 'postgres'].includes(t.id)) await h.shot(t.id);
			await d.getByRole('button', { name: /^save/i }).click();
			await p.waitForTimeout(300);
			const now = await h.api('GET', `/credentials/${made.id}`);
			h.check(`${t.id} saved unchanged`, JSON.stringify(now.fields) === JSON.stringify(made.fields) && !(await p.getByRole('dialog').count()), JSON.stringify(now.fields) === JSON.stringify(made.fields) ? '' : { was: made.fields, now: now.fields });
			if (await p.getByRole('dialog').count()) { h.log(text(await d.innerText())); await h.shot(`${t.id}-refused`); }
			await h.api('DELETE', `/credentials/${made.id}`, undefined, 204);
		});
});

scene('credential-secret-kept', async (h) => {
	const p = h.page;
	const c = await h.api('POST', '/credentials', { name: 'Header', type: 'httpHeaderAuth', fields: { name: 'X-Key', value: 'first-secret' }, allowedDomains: ['127.0.0.1'] }, 201);
	const pg = await h.api('POST', '/credentials', { name: 'Database', type: 'postgres', fields: { host: '127.0.0.1', port: '1', database: 'x', user: 'u', password: 'p' } }, 201).catch((e) => h.log(String(e)));
	void pg;
	const id = await h.make(flow('Uses it', [n('m', 'Manual Trigger', 'manual', 0, 0), { ...n('h', 'HTTP Request', 'httpRequest', 240, 0, { url: h.stub.url('/ok'), method: 'GET', authentication: 'genericCredentialType', genericAuthType: 'httpHeaderAuth' }), credentials: { httpHeaderAuth: c.id } } as any], [wire('m', 'h')]));
	void id;
	await p.goto(`${h.base}/credentials`);
	const open = async (name: string) => {
		const row = p.locator('tr, li', { hasText: name }).first();
		await row.getByRole('button').first().click();
		if (!(await p.getByRole('dialog').count())) {
			await row.getByRole('button', { name: /edit/i }).first().click({ timeout: 2000 }).catch(() => undefined);
			await p.getByRole('menuitem', { name: /edit/i }).first().click({ timeout: 2000 }).catch(() => undefined);
		}
		await p.getByRole('dialog').waitFor();
	};
	await h.shot('list');
	await h.step('type into a stored secret, take it back, save', async () => {
		await open('Header');
		const secret = p.locator('[role=dialog] input[type=password]').first();
		await secret.click();
		await p.keyboard.type('x');
		await p.keyboard.press('Backspace');
		await h.shot('typed-and-taken-back');
		h.log(`placeholder ${await secret.getAttribute('placeholder')}`);
		await p.getByRole('dialog').getByRole('button', { name: /^save/i }).click();
		await p.waitForTimeout(500);
		await h.shot('after-save');
		h.log(text(await p.locator('body').innerText()));
		await p.keyboard.press('Escape');
	});
	await h.step('a failed test, then another credential', async () => {
		await open('Database');
		await p.getByRole('dialog').getByRole('button', { name: /test/i }).click();
		await p.getByRole('dialog').getByText(/failed|refused/i).first().waitFor({ timeout: 15000 });
		await h.shot('test-failed');
		await p.getByRole('dialog').getByRole('button', { name: /cancel/i }).click();
		await p.waitForTimeout(300);
		await open('Header');
		await p.waitForTimeout(300);
		await h.shot('other-credential');
		h.check('the other credential does not show the first one\'s failed test', !(await p.getByRole('dialog').innerText()).match(/failed|refused/i), text(await p.getByRole('dialog').innerText()));
	});
});

scene('long-texts', async (h) => {
	const p = h.page;
	const long = 'Pesanan_masuk_dari_WhatsApp_'.repeat(6).slice(0, 118);
	const spaced = 'Kirim laporan penjualan harian ke pemilik toko setiap pagi sebelum buka '.repeat(3).slice(0, 118);
	const ids: string[] = [];
	for (const name of [long, spaced, 'المبيعات اليومية 📦 日報', 'B']) ids.push(await h.make(flow(name, [n('m', 'Manual Trigger', 'manual', 0, 0), n('s', long.slice(0, 90), 'set', 240, 0, { assignments: { v: 'x' } })], [wire('m', 's')])));
	await h.step('tags', async () => {
		const d = await h.stored(ids[0]);
		await h.api('PUT', `/workflows/${ids[0]}`, { schemaVersion: 1, name: d.name, nodes: d.nodes, connections: d.connections, settings: d.settings ?? {}, tags: [long.slice(0, 30), spaced.slice(0, 30), 'a', 'b', 'c', 'd', 'e'] });
	});
	await h.api('POST', '/credentials', { name: long, type: 'httpHeaderAuth', fields: { name: 'X', value: 'a' } }, 201);
	await h.api('POST', '/schedules', { workflowId: ids[0], cron: '*/5 * * * *', active: true }, 201).catch((e) => h.log(String(e).slice(0, 200)));
	await h.api('POST', '/datastores', { name: long.slice(0, 60) }, 201).catch((e) => h.log(String(e).slice(0, 200)));
	await h.api('POST', '/variables', { key: 'NAMA_' + 'X'.repeat(45), value: long.repeat(5) }, 201).catch((e) => h.log(String(e).slice(0, 200)));
	for (const id of ids.slice(0, 2)) await h.api('POST', `/workflows/${id}/run`, {}, 202);
	for (const [w, hgt] of [[1440, 900], [375, 740]] as const) {
		await p.setViewportSize({ width: w, height: hgt });
		for (const path of ['/app/workflows', '/credentials', '/schedules', '/datastores', '/executions', '/overview', '/settings', '/apis', `/app/workflows/${ids[0]}`, `/app/workflows/${ids[0]}/executions`]) {
			await p.goto(`${h.base}${path}`);
			await p.waitForTimeout(700);
			await h.shot(`${w}${path.replace(ids[0], 'x').replace(/\//g, '-')}`);
			const a = await audit(p);
			for (const k of ['pageOverflow', 'cut', 'covered', 'outside', 'unnamed']) if (a[k]) h.log(`${w} ${path.replace(ids[0], 'x')} ${k}: ${JSON.stringify(a[k]).slice(0, 700)}`);
		}
	}
});

scene('import-dialog', async (h) => {
	const p = h.page;
	await p.goto(`${h.base}/app/workflows`);
	const wf = (i: number) => JSON.stringify({ name: `Impor ${i}`, nodes: [{ parameters: {}, id: 'a', name: 'When clicking', type: 'n8n-nodes-base.manualTrigger', typeVersion: 1, position: [0, 0] }, { parameters: { workflowId: { __rl: true, value: `w${i}`, mode: 'id' } }, id: 'b', name: 'Call', type: 'n8n-nodes-base.executeWorkflow', typeVersion: 1.2, position: [200, 0] }], connections: { 'When clicking': { main: [[{ node: 'Call', type: 'main', index: 0 }]] } } });
	for (let i = 0; i < 20; i += 1)
		await h.step(`file ${i}`, async () => {
			if (i === 0 || !(await p.getByRole('dialog').count())) await p.getByRole('button', { name: /import/i }).first().click();
			await p.locator('#import-file').setInputFiles({ name: `impor-${i}.json`, mimeType: 'application/json', buffer: Buffer.from(wf(i)) });
			if (i === 0) { await p.waitForTimeout(800); await h.shot('chosen'); }
			await p.getByRole('dialog').getByRole('button', { name: /^import/i }).click();
			await p.getByRole('button', { name: /another/i }).waitFor();
			if (i === 0) await h.shot('report');
			await p.getByRole('button', { name: /another/i }).click();
			await p.waitForTimeout(100);
		});
	await p.keyboard.press('Escape');
	await p.waitForTimeout(400);
	h.log(`listed: ${((await p.locator('main').innerText()).match(/Impor \d+/g) ?? []).length}`);
	await h.shot('list');
	await h.step('several files at once', async () => {
		await p.getByRole('button', { name: /import/i }).first().click();
		h.log(`multiple allowed: ${await p.locator('#import-file').getAttribute('multiple')}`);
		const dt = await p.evaluateHandle(() => { const d = new DataTransfer(); d.items.add(new File(['{}'], 'a.json', { type: 'application/json' })); return d; });
		await p.getByRole('dialog').dispatchEvent('drop', { dataTransfer: dt });
		await p.waitForTimeout(300);
		await h.shot('dropped');
		h.log(`at ${p.url()}`);
	});
});
