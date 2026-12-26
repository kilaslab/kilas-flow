import { devices } from '@playwright/test';
import { apiJson } from '../fixtures/datastore';
import { startServer } from '../helpers/server';
import { createServer } from 'node:http';
import { flow, Hunt, n, scene, wire } from './hunt';
import { audit } from './lib';

const text = (s: string) => s.replace(/\s+/g, ' ').slice(0, 700);

scene('tablet', async (h) => {
	const id = await h.make(flow('Tablet', [n('m', 'Manual Trigger', 'manual', 0, 0), n('h', 'HTTP Request', 'httpRequest', 240, 0, { url: h.stub.url('/ok'), method: 'GET' })], [wire('m', 'h')]));
	for (const [name, w, hh] of [['portrait', 820, 1180], ['landscape', 1180, 820], ['phone', 390, 844]] as const)
		await h.step(name, async () => {
			const c = await h.page.context().browser()!.newContext({ viewport: { width: w, height: hh }, hasTouch: true, isMobile: true, deviceScaleFactor: 1, userAgent: devices['iPad Mini'].userAgent });
			await c.addInitScript(() => localStorage.setItem('kilasflow.whatsnew', 'x'));
			const p = await c.newPage();
			h.watch(p, `${name} `);
			await h.open(id, p);
			await h.shot(name, p);
			const cdp = await c.newCDPSession(p);
			const touch = async (type: string, pts: { x: number; y: number }[]) => cdp.send('Input.dispatchTouchEvent', { type, touchPoints: pts } as any);
			await h.step(`${name} tap a node`, async () => {
				await h.node('h', p).tap();
				await p.waitForTimeout(500);
				await h.shot(`${name}-tapped`, p);
				const at = await h.centre(h.node('h', p));
				await p.touchscreen.tap(at.x, at.y); await p.waitForTimeout(60); await p.touchscreen.tap(at.x, at.y);
				await p.waitForTimeout(700);
				await h.shot(`${name}-double-tapped`, p);
				h.log(`${name} node view open: ${await p.getByTestId('node-view').count()}`);
				const a = await audit(p, (await p.getByTestId('node-view').count()) ? '[data-testid=node-view]' : 'body');
				h.log(`${name} audit ${JSON.stringify(a).slice(0, 900)}`);
				await p.keyboard.press('Escape');
			});
			await h.step(`${name} move a node by touch`, async () => {
				await p.keyboard.press('Escape');
				await p.waitForTimeout(300);
				const at = await h.centre(h.node('m', p));
				await touch('touchStart', [at]);
				for (let i = 1; i <= 8; i += 1) { await touch('touchMove', [{ x: at.x + i * 4, y: at.y + i * 10 }]); await p.waitForTimeout(16); }
				await touch('touchEnd', []);
				await p.waitForTimeout(400);
				const doc = await h.save(id, p);
				h.log(`${name} trigger now at ${JSON.stringify(doc.nodes[0].position)}`);
				await h.shot(`${name}-moved`, p);
			});
			await h.step(`${name} pan`, async () => {
				const b = (await h.canvas(p).boundingBox())!;
				const vp = () => p.locator('.svelte-flow__viewport').getAttribute('style');
				const before = await vp();
				const s = { x: b.x + b.width * 0.5, y: b.y + b.height * 0.75 };
				await touch('touchStart', [s]);
				for (let i = 1; i <= 8; i += 1) { await touch('touchMove', [{ x: s.x - i * 6, y: s.y - i * 6 }]); await p.waitForTimeout(16); }
				await touch('touchEnd', []);
				await p.waitForTimeout(300);
				h.log(`${name} pan ${before} -> ${await vp()}`);
			});
			await h.step(`${name} drag from the picker`, async () => {
				await p.getByTestId('toolbar-add-step').tap();
				await p.waitForTimeout(500);
				await h.shot(`${name}-picker`, p);
				await p.keyboard.type('set');
				await p.waitForTimeout(300);
				const option = p.getByTestId('node-picker').getByRole('option').first();
				const from = await h.centre(option);
				const b = (await h.canvas(p).boundingBox())!;
				await touch('touchStart', [from]);
				await p.waitForTimeout(600);
				const to = { x: b.x + b.width * 0.3, y: b.y + b.height * 0.3 };
				for (let i = 1; i <= 10; i += 1) { await touch('touchMove', [{ x: from.x + ((to.x - from.x) * i) / 10, y: from.y + ((to.y - from.y) * i) / 10 }]); await p.waitForTimeout(20); }
				await touch('touchEnd', []);
				await p.waitForTimeout(700);
				h.log(`${name} steps after a drag ${await p.locator('.svelte-flow__node').count()}`);
				await h.shot(`${name}-dragged`, p);
				if (await p.getByTestId('node-picker').count()) { await p.getByTestId('node-picker').getByRole('option').first().tap(); await p.waitForTimeout(700); }
				h.log(`${name} steps after a tap ${await p.locator('.svelte-flow__node').count()}`);
				await h.shot(`${name}-added`, p);
			});
			await h.step(`${name} wire by touch`, async () => {
				await p.keyboard.press('Escape');
				await p.waitForTimeout(300);
				const src = p.locator('.svelte-flow__node[data-id="h"] .svelte-flow__handle.source').first();
				const from = await h.centre(src);
				await touch('touchStart', [from]);
				for (let i = 1; i <= 8; i += 1) { await touch('touchMove', [{ x: from.x + i * 6, y: from.y - i * 12 }]); await p.waitForTimeout(20); }
				await touch('touchEnd', []);
				await p.waitForTimeout(500);
				await h.shot(`${name}-wire`, p);
				h.log(`${name} picker after a wire let go on the canvas: ${await p.getByTestId('node-picker').count()}`);
			});
			await h.step(`${name} long press menu`, async () => {
				await p.keyboard.press('Escape'); await p.keyboard.press('Escape');
				const at = await h.centre(h.node('h', p));
				await touch('touchStart', [at]);
				await p.waitForTimeout(900);
				await touch('touchEnd', []);
				await p.waitForTimeout(400);
				h.log(`${name} menu after a long press: ${await p.getByTestId('node-context-menu').count()}`);
				await h.shot(`${name}-long-press`, p);
			});
			await c.close();
		});
});

scene('form-and-chat-on-a-phone', async (h) => {
	const words = 'Tentu, ini penjelasan yang cukup panjang tentang pesanan Anda. '.repeat(40);
	const model = createServer((q, r) => {
		const chunks: Buffer[] = [];
		q.on('data', (c) => chunks.push(c));
		q.on('end', async () => {
			const body = JSON.parse(Buffer.concat(chunks).toString() || '{}');
			if (!body.stream) { r.writeHead(200, { 'content-type': 'application/json' }); r.end(JSON.stringify({ choices: [{ message: { role: 'assistant', content: words }, finish_reason: 'stop' }], usage: { prompt_tokens: 1, completion_tokens: 1, total_tokens: 2 } })); return; }
			r.writeHead(200, { 'content-type': 'text/event-stream' });
			const list = words.split(' ');
			for (let i = 0; i < list.length; i += 1) { r.write(`data: ${JSON.stringify({ choices: [{ delta: { content: list[i] + (i % 40 === 39 ? '\n\n' : ' ') }, index: 0 }] })}\n\n`); await new Promise((x) => setTimeout(x, 25)); }
			r.write(`data: ${JSON.stringify({ choices: [{ delta: {}, index: 0, finish_reason: 'stop' }], usage: { prompt_tokens: 1, completion_tokens: 300, total_tokens: 301 } })}\n\ndata: [DONE]\n\n`); r.end();
		});
	});
	await new Promise<void>((r) => model.listen(0, '127.0.0.1', () => r()));
	const port = (model.address() as any).port;
	const server = await startServer({ stubEndpoint: `127.0.0.1:${port}` });
	const api = (m: string, path: string, b?: unknown, w = 200) => apiJson(server.baseURL, m, path, b, w);
	const cred = await api('POST', '/credentials', { name: 'AI', type: 'openAiApi', fields: { apiKey: 'k' }, allowedDomains: ['127.0.0.1'] }, 201).catch((e) => h.log(String(e)));
	const chat = flow('Toko chat', [
		n('c', 'When chat message received', 'chatTrigger', 0, 0, { public: true, options: { title: 'Toko Maju', responseMode: 'streaming' } }),
		n('a', 'Assistant', 'agent', 300, 0, { prompt: '{{ $json.chatInput }}', systemMessage: 'x' }),
		{ ...n('o', 'Model', 'openAiChatModel', 300, 200, { model: 'gpt-4o', baseUrl: `http://127.0.0.1:${port}` }), ...(cred ? { credentials: { openAiApi: { id: (cred as any).id, name: 'AI' } } } : {}) } as any
	], [wire('c', 'a'), { id: 'x', kind: 'ai_languageModel', source: { nodeId: 'o', port: 'ai_languageModel' }, target: { nodeId: 'a', port: 'ai_languageModel' } }]);
	const phone = async (width = 375, height = 667) => { const c = await h.page.context().browser()!.newContext({ viewport: { width, height }, hasTouch: true, isMobile: true, locale: 'id-ID' }); const p = await c.newPage(); h.watch(p, 'phone '); return p; };
	await h.step('chat dock in the editor, long streamed answer', async () => {
		const id = (await api('POST', '/workflows', chat, 201)).id;
		const p = h.page;
		await p.goto(`${server.baseURL}/app/workflows/${id}`);
		await p.getByTestId('workflow-chat-button').click();
		await p.waitForTimeout(500);
		await p.getByTestId('workflow-chat-input').fill('Halo, jelaskan');
		await p.keyboard.press('Enter');
		await p.waitForTimeout(3500);
		await h.shot('dock-streaming');
		const box = p.getByTestId('workflow-chat-messages');
		const at = () => box.evaluate((e) => { let x: any = e; while (x && x.scrollHeight <= x.clientHeight + 2) x = x.parentElement; return x ? [Math.round(x.scrollTop), Math.round(x.scrollHeight - x.clientHeight)] : null; });
		h.log(`follows ${JSON.stringify(await at())}`);
		await box.hover();
		await p.mouse.wheel(0, -400);
		await p.waitForTimeout(100);
		const up = await at();
		await p.waitForTimeout(1500);
		h.log(`scrolled up ${JSON.stringify(up)} later ${JSON.stringify(await at())}`);
		await h.shot('dock-scrolled-up');
		await p.getByTestId('workflow-chat-input').click();
		await p.keyboard.type('pertanyaan kedua');
		await p.waitForTimeout(500);
		h.log(`input while streaming "${await p.getByTestId('workflow-chat-input').inputValue()}"`);
		await p.waitForTimeout(6000);
		await h.shot('dock-done');
		h.log(`input after "${await p.getByTestId('workflow-chat-input').inputValue()}"`);
		await api('POST', `/workflows/${id}/activate`, {});
		const [hook] = await api('GET', `/workflows/${id}/webhooks`);
		const ph = await phone();
		await ph.goto(server.baseURL + hook.url);
		await ph.waitForTimeout(900);
		await h.shot('phone-chat', ph);
		await ph.locator('textarea.kf-input').fill('Halo');
		await ph.keyboard.press('Enter');
		await ph.waitForTimeout(3000);
		await h.shot('phone-streaming', ph);
		await ph.waitForTimeout(9000);
		await h.shot('phone-done', ph);
		h.log(`page wider than the screen: ${await ph.evaluate(() => document.documentElement.scrollWidth > innerWidth)}`);
		await ph.context().close();
	});
	await h.step('form', async () => {
		const values = [
			{ fieldLabel: 'Nama lengkap pemesan sesuai kartu identitas yang masih berlaku', fieldType: 'text', requiredField: true },
			{ fieldLabel: 'Email', fieldType: 'email' }, { fieldLabel: 'Jumlah', fieldType: 'number' }, { fieldLabel: 'Tanggal', fieldType: 'date' },
			{ fieldLabel: 'Catatan', fieldType: 'textarea' }, { fieldLabel: 'Kota', fieldType: 'dropdown', fieldOptions: { values: [{ option: 'Jakarta' }, { option: 'Bandung' }] } }, { fieldLabel: 'Bukti', fieldType: 'file' }
		];
		const id = (await api('POST', '/workflows', flow('Form', [n('f', 'Form', 'formTrigger', 0, 0, { path: 'pesan', formTitle: 'Pesanan', formDescription: 'https://' + 'sangatpanjang'.repeat(12), formFields: { values } })]), 201)).id;
		await api('POST', `/workflows/${id}/activate`, {});
		const [hook] = await api('GET', `/workflows/${id}/webhooks`);
		for (const w of [320, 375]) {
			const ph = await phone(w, 640);
			await ph.goto(server.baseURL + hook.url);
			await ph.waitForTimeout(400);
			await ph.screenshot({ path: `sweep/output/${h.name}/form-${w}.jpg`, type: 'jpeg', quality: 70, fullPage: true });
			h.log(`form at ${w} wider than the screen: ${await ph.evaluate(() => [document.documentElement.scrollWidth, innerWidth])}; ${JSON.stringify(await audit(ph)).slice(0, 700)}`);
			h.log(`font size of inputs ${await ph.locator('input').first().evaluate((e) => getComputedStyle(e).fontSize)}`);
			await ph.getByRole('button').last().tap();
			await ph.waitForTimeout(500);
			await h.shot(`form-${w}-empty-sent`, ph);
			await ph.locator('input[type=text]').first().fill('Rina').catch(() => undefined);
			await ph.locator('input[type=number]').first().fill('1.5').catch(() => undefined);
			await ph.getByRole('button').last().tap();
			await ph.waitForTimeout(1200);
			await h.shot(`form-${w}-sent`, ph);
			h.log(text(await ph.locator('body').innerText()));
			await ph.context().close();
		}
	});
	await server.close();
	model.close();
});
