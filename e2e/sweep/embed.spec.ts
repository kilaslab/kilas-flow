import { test as base, type Page } from '@playwright/test';

import { startPageHost, type PageHost } from '../helpers/chat';
import { startServer, type E2EServer } from '../helpers/server';
import { api, doc, link, node } from './hosted';
import { audit, prepare, shot, write } from './lib';

// A real second origin: a page Playwright fulfils itself may not frame loopback.
let pages: PageHost;
const test = base.extend<object, { stub: PageHost; server: E2EServer }>({
	stub: [async ({}, use) => { pages = await startPageHost(); await use(pages); await pages.close(); }, { scope: 'worker' }],
	server: [async ({ stub }, use) => { const s = await startServer({ allowedOrigin: stub.origin }); await use(s); await s.close(); }, { scope: 'worker' }]
});

interface Embed { server: string; origin: string; path: string; session: Record<string, unknown>; width?: string; height?: string; reply?: boolean }

/** A host page on the allowed origin that frames one embedded surface. */
async function host(page: Page, options: Embed): Promise<void> {
	const html = `<!doctype html><html><head><meta charset="utf-8"><title>Host</title><style>body{font:15px system-ui;margin:16px;background:#fff;color:#111}iframe{border:1px solid #ccc}</style></head><body>
<p><a href="#before">Link before</a></p>
<iframe id="f" title="Workflow" style="width:${options.width ?? '100%'};height:${options.height ?? '700px'}"></iframe>
<p><a href="#after">Link after</a></p>
<script>
window.__events=[];const s=${JSON.stringify(options.session)};const f=document.getElementById('f');
window.__send=(extra)=>f.contentWindow.postMessage({type:'kilasflow:embed-session',...s,...extra},${JSON.stringify(options.server)});
addEventListener('message',e=>{window.__events.push(e.data);if(e.data?.type==='kilasflow:embed-ready'&&${options.reply !== false})window.__send({})});
f.src=${JSON.stringify(options.server + options.path)};
</script></body></html>`;
	await page.goto(pages.serve(`/lab-${Math.random().toString(36).slice(2)}`, html));
}

const events = (page: Page) => page.evaluate(() => (window as any).__events.map((e: any) => `${e?.type} ${e?.code ?? ''}`));

const flow = (name: string) =>
	doc(name, [node('m', 'Manual Trigger', 'kilasflow.manual', 0), node('s', 'Prepare order', 'kilasflow.set', 240, { assignments: { total: '12000' } }), node('i', 'Is it big?', 'kilasflow.if', 480, { conditions: [{ field: 'total', operator: 'equals', value: '12000' }] })], [link('1', 'm', 's'), link('2', 's', 'i')]);

async function mint(base: string, body: Record<string, unknown>) {
	return api(base, 'POST', '/embed-sessions', body);
}

const SIZES = { full: ['100%', '700px'], short: ['100%', '360px'], narrow: ['420px', '640px'], tiny: ['340px', '320px'] } as const;

for (const [locale, theme, size] of [['en', 'dark', 'full'], ['id', 'light', 'full'], ['en', 'light', 'short'], ['id', 'dark', 'narrow'], ['en', 'light', 'tiny']] as const) {
	test(`embed editor ${locale} ${theme} ${size}`, async ({ page, server, stub }) => {
		const errors = await prepare(page, { width: 1280, height: 900 });
		const made = await api(server.baseURL, 'POST', '/workflows', flow('Order check'));
		const minted = await mint(server.baseURL, { workflowId: made.id, origin: stub.origin, scopes: ['workflow:write', 'workflow:run', 'workflow:publish', 'workflow:activate'] });
		const [width, height] = SIZES[size];
		const key = `embed/editor-${locale}-${theme}-${size}`;
		const started = Date.now();
		await host(page, { server: server.baseURL, origin: stub.origin, path: `/embed/${made.id}`, width, height, session: { token: minted.token, workflowId: made.id, scopes: minted.scopes, locale, branding: { name: 'Warung Sari Ops', accent: '#c2410c', theme, radius: 12 }, expiresAt: minted.expiresAt } });
		const frame = page.frameLocator('#f');
		await page.waitForTimeout(60);
		await shot(page, `${key}-0loading`);
		await frame.locator('.svelte-flow__node').first().waitFor({ timeout: 20_000 });
		const out: Record<string, unknown> = { ready: Date.now() - started };
		await page.waitForTimeout(600);
		await shot(page, `${key}-1`, { png: true });
		const inner = page.frames().find((f) => f.url().includes('/embed/'))!;
		out.audit = await audit(inner as unknown as Page).catch(String);
		// Step picker, node panel, menus and dialogs inside the frame.
		await frame.locator('.svelte-flow__node[data-id="s"]').dblclick({ timeout: 5000 }).catch((e) => (out.dbl = String(e).slice(0, 200)));
		await page.waitForTimeout(500);
		await shot(page, `${key}-2panel`, { png: size !== 'full' });
		await page.keyboard.press('Escape');
		await page.waitForTimeout(300);
		await page.locator('#f').click({ position: { x: 20, y: 200 } }).catch(() => undefined);
		await frame.getByRole('button', { name: /add step|tambah langkah|tambah node/i }).first().click({ timeout: 4000 }).catch((e) => (out.add = String(e).slice(0, 200)));
		await page.waitForTimeout(500);
		await shot(page, `${key}-3picker`, { png: size !== 'full' });
		await page.keyboard.press('Escape');
		await page.waitForTimeout(200);
		await frame.locator('.svelte-flow__node[data-id="i"]').click({ button: 'right', timeout: 4000 }).catch((e) => (out.menu = String(e).slice(0, 200)));
		await page.waitForTimeout(300);
		await shot(page, `${key}-4menu`);
		await page.keyboard.press('Escape');
		out.toolbar = await frame.locator('button').evaluateAll((all) => all.map((b) => b.getAttribute('aria-label') ?? b.textContent?.trim()).slice(0, 40));
		if (size === 'full') {
			// Keyboard: into the frame from the link before it and out again.
			await page.getByRole('link', { name: 'Link before' }).focus();
			const order: string[] = [];
			for (let i = 0; i < 70; i += 1) {
				await page.keyboard.press('Tab');
				const outer = await page.evaluate(() => document.activeElement?.textContent?.trim().slice(0, 20) || document.activeElement?.nodeName);
				const deep = outer === 'IFRAME' ? await inner.evaluate(() => { const e = document.activeElement!; return `${e.nodeName}[${(e.getAttribute('aria-label') ?? e.textContent ?? '').trim().slice(0, 30)}]`; }) : outer;
				order.push(String(deep));
				if (outer === 'Link after') break;
			}
			out.order = order;
		}
		out.events = await events(page);
		write(key, { errors, ...out });
	});
}

test('embed errors and session end', async ({ page, server, stub }) => {
	await prepare(page, { width: 1000, height: 700 });
	const made = await api(server.baseURL, 'POST', '/workflows', flow('Order check'));
	const minted = await mint(server.baseURL, { workflowId: made.id, origin: stub.origin, scopes: ['workflow:write', 'workflow:run'] });
	const session = { token: minted.token, workflowId: made.id, scopes: minted.scopes, locale: 'en', branding: { theme: 'light', name: 'Warung Sari Ops' } };
	const base = { server: server.baseURL, origin: stub.origin, path: `/embed/${made.id}`, height: '520px' };
	const out: Record<string, unknown> = {};
	const look = async (name: string, wait = 900) => {
		await page.waitForTimeout(wait);
		await shot(page, `embed/${name}`, { png: true });
		out[name] = [await page.frameLocator('#f').locator('body').innerText().catch(() => ''), await events(page).catch(() => [])];
	};
	await host(page, { ...base, session, reply: false });
	await look('waiting', 500);
	await page.waitForTimeout(10_000);
	await look('no-session', 200);
	await host(page, { ...base, session: { ...session, token: 'not-a-token' } });
	await look('bad-token', 2500);
	await host(page, { ...base, session: { ...session, workflowId: 'wf_other' } });
	await look('other-workflow');
	await page.goto(`${server.baseURL}/embed/${made.id}`);
	await page.waitForTimeout(700);
	await shot(page, 'embed/top-level');
	// The session ends while the editor is open.
	await host(page, { ...base, session });
	const frame = page.frameLocator('#f');
	await frame.locator('.svelte-flow__node').first().waitFor();
	await page.route('**/api/v1/**', (route) => route.fulfill({ status: 401, contentType: 'application/problem+json', body: JSON.stringify({ status: 401, title: 'Unauthorized', detail: 'embed session expired' }) }));
	await frame.locator('.svelte-flow__node[data-id="s"]').click();
	await page.keyboard.press('Delete');
	await page.waitForTimeout(400);
	await frame.getByRole('button', { name: /^save/i }).first().click({ timeout: 3000 }).catch((e) => (out.save = String(e).slice(0, 150)));
	await look('expired-save', 1200);
	const again = await mint(server.baseURL, { workflowId: made.id, origin: stub.origin, scopes: ['workflow:write', 'workflow:run'] });
	await page.unroute('**/api/v1/**');
	await page.evaluate((token) => (window as any).__send({ token }), again.token);
	await look('refreshed', 1200);
	await page.route('**/api/v1/**', (route) => route.abort());
	await host(page, { ...base, session });
	await look('server-down', 9000);
	await page.unroute('**/api/v1/**');
	await page.frameLocator('#f').getByRole('button', { name: 'Try again' }).click({ timeout: 3000 }).catch((e) => (out.tryAgain = String(e).slice(0, 120)));
	await look('server-back', 1500);
	// A second visit: the frame opens in the host's theme before the session.
	await host(page, { ...base, session, reply: false });
	await look('waiting-second-visit', 500);
	write('embed/errors', out);
});

test('embed runs', async ({ page, server, stub }) => {
	await prepare(page, { width: 1100, height: 900 });
	const made = await api(server.baseURL, 'POST', '/workflows', flow('Order check'));
	const minted = await mint(server.baseURL, { workflowId: made.id, origin: stub.origin, scopes: ['workflow:read'] });
	const out: Record<string, unknown> = {};
	const session = (locale: string, theme: string) => ({ token: minted.token, workflowId: made.id, scopes: minted.scopes, locale, branding: { theme, name: 'Warung Sari Ops', accent: '#c2410c' } });
	const base = { server: server.baseURL, origin: stub.origin, path: `/embed/${made.id}/executions` };
	await host(page, { ...base, session: session('en', 'light') });
	await page.waitForTimeout(900);
	await shot(page, 'embed/runs-empty', { png: true });
	for (let i = 0; i < 40; i += 1) await api(server.baseURL, 'POST', `/workflows/${made.id}/run`, {});
	await page.waitForTimeout(2500);
	for (const [locale, theme, width, height] of [['en', 'light', '100%', '600px'], ['id', 'dark', '100%', '600px'], ['id', 'light', '360px', '420px']] as const) {
		const key = `embed/runs-${locale}-${theme}-${width === '100%' ? 'wide' : 'narrow'}`;
		await host(page, { ...base, session: session(locale, theme), width, height });
		await page.waitForTimeout(1000);
		await shot(page, key, { png: true });
		const inner = page.frames().find((f) => f.url().includes('/embed/'))!;
		out[key] = await audit(inner as unknown as Page).catch(String);
		const frame = page.frameLocator('#f');
		await frame.getByRole('combobox').first().click();
		await page.waitForTimeout(300);
		await shot(page, `${key}-status`);
		await page.keyboard.press('Escape');
		await frame.getByTestId('embed-open-execution').first().click();
		await page.waitForTimeout(1200);
		await shot(page, `${key}-trace`, { png: true });
		out[`${key}-trace`] = await audit(inner as unknown as Page).catch(String);
		out[`${key}-focus`] = await inner.evaluate(() => document.activeElement?.nodeName);
		await frame.getByTestId('embed-back-to-runs').click();
		await page.waitForTimeout(500);
		out[`${key}-focus-back`] = await inner.evaluate(() => `${document.activeElement?.nodeName} ${document.activeElement?.getAttribute('aria-label') ?? ''}`);
	}
	await host(page, { ...base, path: `/embed/${made.id}?execution=exec_nope`, session: session('en', 'light') });
	await page.waitForTimeout(1500);
	await shot(page, 'embed/trace-missing');
	write('embed/runs', out);
});

test('embed table', async ({ page, server, stub }) => {
	await prepare(page, { width: 1100, height: 900 });
	const out: Record<string, unknown> = {};
	const table = await api(server.baseURL, 'POST', '/datastores', { name: 'Orders', columns: [{ name: 'customer', type: 'string' }, { name: 'total', type: 'number' }, { name: 'paid', type: 'boolean' }, { name: 'due', type: 'date' }] });
	const base = { server: server.baseURL, origin: stub.origin, path: `/embed/datastores/${table.id}` };
	const write_ = await mint(server.baseURL, { datastoreId: table.id, origin: stub.origin, scopes: ['datastore:write'] });
	const read = await mint(server.baseURL, { datastoreId: table.id, origin: stub.origin, scopes: ['datastore:read'] });
	const session = (token: any, locale: string, theme: string) => ({ token: token.token, datastoreId: table.id, scopes: token.scopes, locale, branding: { theme, name: 'Warung Sari Ops' } });
	await host(page, { ...base, session: session(write_, 'en', 'light') });
	await page.waitForTimeout(1200);
	await shot(page, 'embed/table-empty', { png: true });
	await api(server.baseURL, 'POST', `/datastores/${table.id}/rows`, { rows: Array.from({ length: 60 }, (_, i) => ({ customer: `Customer ${i} ${i % 9 === 0 ? 'with a very long name that does not fit the column at all, really' : ''}`, total: i * 1000, paid: i % 2 === 0 })) }).catch((e) => (out.rows = String(e)));
	for (const [who, token, locale, theme, width, height] of [['write', write_, 'en', 'light', '100%', '600px'], ['read', read, 'id', 'dark', '100%', '600px'], ['write', write_, 'id', 'light', '380px', '420px']] as const) {
		const key = `embed/table-${who}-${locale}-${width === '100%' ? 'wide' : 'narrow'}`;
		await host(page, { ...base, session: session(token, locale, theme), width, height });
		await page.waitForTimeout(1200);
		await shot(page, key, { png: true });
		const inner = page.frames().find((f) => f.url().includes('/embed/'))!;
		out[key] = await audit(inner as unknown as Page).catch(String);
	}
	await host(page, { ...base, path: '/embed/datastores/ds_nope', session: { ...session(write_, 'en', 'light'), datastoreId: 'ds_nope' } });
	await page.waitForTimeout(1500);
	await shot(page, 'embed/table-missing', { png: true });
	out.missing = await page.frameLocator('#f').locator('body').innerText();
	write('embed/table', out);
});
