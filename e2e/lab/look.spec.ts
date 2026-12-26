import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import type { Page } from '@playwright/test';
import { test, expect } from '../fixtures';
import { createEmbedSession, createWorkflow } from '../helpers/seed';
import { forceTheme } from '../visual/fixtures';

// Lab only: the real boxes, in both themes and in an embedded editor, in each candidate font.
const OUT = 'lab/output';
mkdirSync(OUT, { recursive: true });
const VARIANT = process.env.LAB_VARIANT ?? 'after';
const FONTS = ['shipped', ...(process.env.LAB_FONTS ?? '').split(',').filter(Boolean)];

const ex = (value: string) => ({ mode: 'expression', value });
const DOC = (id: boolean) => ({
	schemaVersion: 1,
	name: id ? 'Balasan disetujui dulu' : 'Reply after approval',
	nodes: [
		{ id: 'manual', name: 'Pelanggan minta admin', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
		{
			id: 'mail', name: id ? 'Minta persetujuan' : 'Ask for approval', type: 'kilasflow.emailSend', typeVersion: 1, position: { x: 240, y: 0 },
			parameters: {
				operation: 'send', emailFormat: 'text', fromEmail: 'toko@example.com', toEmail: ex('{{ $json.admin.email }}'),
				subject: ex("{{ 'Kirim balasan ini ke ' + ($('Pelanggan minta admin').item.json.payload.contact?.name || 'pelanggan') + '?' }}"),
				text: ex("Halo {{ $json.name.toUpperCase() }},\npesanan {{ $json.order.id }} senilai Rp{{ $json.total * 1.11 }} siap dikirim.\nStatus: {{ $json.paid === true ? 'lunas' : 'belum' }} (O0 1lI)")
			}
		},
		{
			id: 'if', name: 'If', type: 'kilasflow.if', typeVersion: 1, position: { x: 480, y: 0 },
			parameters: { conditions: { combinator: 'and', conditions: [{ leftValue: ex('{{ $json.stok }}'), operator: { type: 'number', operation: 'lt' }, rightValue: 5 }, { leftValue: ex("{{ $json.name.trim() }}"), operator: { type: 'string', operation: 'equals' }, rightValue: ex("{{ $('Pelanggan minta admin').first().json.name }}") }] } }
		},
		{ id: 'code', name: 'Code', type: 'kilasflow.jsCode', typeVersion: 1, position: { x: 720, y: 0 }, parameters: { mode: 'runOnceForAllItems', jsCode: "// Total per pelanggan\nconst rows = $input.all();\nreturn rows.map((row) => ({\n  json: { name: row.json.name, total: row.json.qty * 1500, ok: row.json.qty >= 10 && row.json.paid !== false }\n}));" } }
	],
	connections: [
		{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'mail', port: 'main' } },
		{ id: 'c2', kind: 'main', source: { nodeId: 'mail', port: 'main' }, target: { nodeId: 'if', port: 'main' } },
		{ id: 'c3', kind: 'main', source: { nodeId: 'if', port: 'true' }, target: { nodeId: 'code', port: 'main' } }
	],
	settings: {}
});

async function useFont(page: Page, target: { addStyleTag: (o: { content: string }) => Promise<unknown>; evaluate: (f: any, a?: any) => Promise<any> }, font: string) {
	if (font === 'shipped') return;
	const data = readFileSync(`lab/fonts/${font}-latin-wght-normal.woff2`).toString('base64');
	await target.addStyleTag({ content: `@font-face{font-family:'Lab ${font}';src:url(data:font/woff2;base64,${data}) format('woff2');font-weight:100 900} :root,[data-theme]{--kf-font-mono:'Lab ${font}',monospace!important;--font-mono:'Lab ${font}',monospace!important} *{font-variant-ligatures:none}` });
	await target.evaluate((name: string) => document.fonts.load(`12px "Lab ${name}"`), font);
}

test.use({ viewport: { width: 1360, height: 900 }, deviceScaleFactor: 2, bypassCSP: true });

for (const theme of ['light', 'dark'] as const) {
	for (const font of FONTS) {
		test(`${theme} ${font}`, async ({ page, server }) => {
			await forceTheme(page, theme);
			const workflow = await createWorkflow(server.baseURL, DOC(false));
			await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`, { waitUntil: 'networkidle' });
			await useFont(page, page, font);
			const node = (id: string) => page.locator(`[data-testid="workflow-canvas"] .svelte-flow__node[data-id="${id}"]`);
			for (const id of ['mail', 'if', 'code']) {
				if (font !== 'shipped' && id === 'code' && theme === 'dark') continue;
				await node(id).dblclick();
				const dialog = page.getByRole('dialog');
				await expect(dialog).toBeVisible();
				await page.evaluate(() => document.fonts.ready);
				await page.mouse.move(0, 0);
				await page.waitForTimeout(400);
				const region = dialog.getByRole('region', { name: /properties/ });
				await ((await region.count()) ? region.first() : dialog).screenshot({ path: `${OUT}/${VARIANT}-${font}-${id}-${theme}.png` });
				if (font === 'shipped') await page.screenshot({ path: `${OUT}/${VARIANT}-page-${id}-${theme}.png` });
				await page.keyboard.press('Escape');
				await expect(dialog).toBeHidden();
			}
		});
	}
}

for (const theme of ['light', 'dark'] as const) {
	test(`embedded ${theme}`, async ({ page, server, stub }) => {
		const workflow = await createWorkflow(server.baseURL, DOC(true));
		const session = await createEmbedSession(server.baseURL, { workflowId: workflow.id, origin: stub.origin, testRuns: true });
		const query = new URLSearchParams({ server: server.baseURL, workflow: workflow.id, token: session.token, scopes: session.scopes.join(','), locale: 'id', theme, accent: '#147a6c', testRuns: 'true' });
		await page.goto(`${stub.url('/host')}?${query}`);
		const frame = page.frameLocator('#e2e-frame');
		await frame.locator('.svelte-flow__node[data-id="mail"]').dblclick();
		await expect(frame.getByRole('dialog')).toBeVisible();
		await page.waitForTimeout(800);
		await page.mouse.move(0, 0);
		await page.screenshot({ path: `${OUT}/${VARIANT}-embed-${theme}.png` });
	});
}

test('which events tell of an input that scrolled', async ({ page, browserName }) => {
	await page.setContent('<input id="i" style="width:100px" value="' + 'abcdef'.repeat(20) + '">');
	await page.evaluate(() => {
		const w = window as any; w.log = [];
		const i = document.getElementById('i') as HTMLInputElement;
		for (const type of ['scroll', 'select', 'selectionchange', 'blur', 'focus', 'keyup']) i.addEventListener(type, () => w.log.push(`${type}:${i.scrollLeft}`));
	});
	const step = async (name: string, act: () => Promise<unknown>) => { await act(); await page.waitForTimeout(120); return `${name} now=${await page.evaluate(() => (document.getElementById('i') as HTMLInputElement).scrollLeft)} ${await page.evaluate(() => { const w = window as any; const l = w.log.join(' '); w.log = []; return l; })}`; };
	const out: string[] = [];
	const i = page.locator('#i');
	out.push(await step('focus', () => i.focus()));
	out.push(await step('end', () => i.press('End')));
	out.push(await step('type', () => i.pressSequentially('xy')));
	out.push(await step('home', () => i.press('Home')));
	const b = (await i.boundingBox())!;
	out.push(await step('dragselect', async () => { await page.mouse.move(b.x + 20, b.y + 10); await page.mouse.down(); await page.mouse.move(b.x + 160, b.y + 10, { steps: 5 }); await page.waitForTimeout(400); }));
	out.push(await step('mouseup', () => page.mouse.up()));
	out.push(await step('wheel', () => page.mouse.move(b.x + 20, b.y + 10).then(() => page.mouse.wheel(-60, 0))));
	out.push(await step('blur', () => i.blur()));
	writeFileSync(`${OUT}/${VARIANT}-events-${browserName}.txt`, out.join('\n'));
});

test('double click', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'dbl', nodes: [{ id: 'mail', name: 'Mail', type: 'kilasflow.emailSend', typeVersion: 1, position: { x: 240, y: 0 }, parameters: { operation: 'send', emailFormat: 'text', subject: ex('Hi {{ $json.name }}') } }], connections: [], settings: {} });
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.locator('.svelte-flow__node[data-id="mail"]').click();
	const subject = page.getByRole('combobox', { name: 'Subject', exact: true });
	const out: string[] = [];
	const state = () => subject.evaluate((e: HTMLTextAreaElement) => JSON.stringify([e.selectionStart, e.selectionEnd, e.value, document.elementFromPoint(e.getBoundingClientRect().x + 14, e.getBoundingClientRect().y + 14)?.tagName]));
	await subject.dblclick({ position: { x: 14, y: 14 } }); out.push(await state());
	await page.keyboard.press('Escape');
	await subject.focus(); await subject.press('End'); await subject.dblclick({ position: { x: 14, y: 14 } }); out.push(await state());
	await subject.press('End'); await subject.pressSequentially(', bye'); await subject.dblclick({ position: { x: 14, y: 14 } }); out.push(await state());
	await page.waitForTimeout(700); await subject.dblclick({ position: { x: 14, y: 14 } }); out.push(await state());
	writeFileSync(`${OUT}/${VARIANT}-dbl.txt`, out.join('\n'));
});
