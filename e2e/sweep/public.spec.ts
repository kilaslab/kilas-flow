import { publishOrdersApi } from '../fixtures/api-endpoints';
import { startServer } from '../helpers/server';
import { api, doc, link, node, publish, text } from './hosted';
import { audit, perf, prepare, settle, shot, tabOrder, test, write } from './lib';

test('titles, favicon, unknown routes', async ({ page, server }) => {
	const errors = await prepare(page, { width: 1280, height: 800 });
	const wf = await api(server.baseURL, 'POST', '/workflows', doc('Order check', [node('m', 'Manual', 'kilasflow.manual', 0)]));
	const table = await api(server.baseURL, 'POST', '/datastores', { name: 'Orders', columns: [] });
	const run = await api(server.baseURL, 'POST', `/workflows/${wf.id}/run`, {});
	const out: Record<string, unknown> = {};
	const paths = ['/', '/overview', '/app', '/app/workflows', `/app/workflows/${wf.id}`, `/app/workflows/${wf.id}/executions`, '/app/workflows/wf_nope', '/executions', `/executions/${run.id}`, '/executions/exec_nope', '/schedules', '/credentials', '/datastores', `/datastores/${table.id}`, '/datastores/ds_nope', '/apis', '/settings', '/login', '/approve/x', `/embed/${wf.id}`, `/embed/${wf.id}/executions`, `/embed/datastores/${table.id}`, '/embed', '/nope', '/app/nope', '/settings/nope', '/docs'];
	for (const path of paths) {
		await page.goto(server.baseURL + path);
		await settle(page);
		out[path] = { url: new URL(page.url()).pathname, title: await page.title(), icon: await page.locator('link[rel=icon]').getAttribute('href').catch(() => null), h1: await page.locator('h1').allInnerTexts().catch(() => []) };
		if (/nope|^\/$|^\/embed$|^\/app$/.test(path)) await shot(page, `public/route${path.replaceAll('/', '-')}`, { png: path === '/nope' });
	}
	for (const [theme, locale, width] of [['light', 'id', 1280], ['dark', 'en', 390]] as const) {
		const context = await page.context().browser()!.newContext();
		const tab = await context.newPage();
		await prepare(tab, { theme, locale, width, height: 844 });
		await tab.goto(`${server.baseURL}/nope/at/all`);
		await settle(tab);
		await shot(tab, `public/404-${theme}-${locale}-${width}`, { png: true });
		out[`404-${locale}`] = await text(tab);
		await context.close();
	}
	write('public/routes', { errors, out });
});

test('crash page', async ({ page, server }) => {
	const errors = await prepare(page, { width: 1280, height: 800, theme: 'light' });
	// A chunk that cannot be loaded, as after an upgrade: the tab is stale.
	await page.goto(`${server.baseURL}/overview`);
	await settle(page);
	await page.route('**/_app/immutable/**', (route) => route.fulfill({ status: 404, body: 'not found' }));
	await page.getByRole('link', { name: /credentials/i }).first().click();
	await page.waitForTimeout(2500);
	await shot(page, 'public/stale-chunk', { png: true });
	const out: Record<string, unknown> = { stale: await text(page), staleUrl: page.url() };
	await page.unroute('**/_app/immutable/**');
	// Data the page cannot render.
	await page.route('**/api/v1/workflows?**', (route) => route.fulfill({ status: 200, contentType: 'application/json', body: '{"items":[null,{"id":3}]}' }));
	await page.goto(`${server.baseURL}/app/workflows`);
	await page.waitForTimeout(1500);
	await shot(page, 'public/render-crash', { png: true });
	out.crash = await text(page);
	write('public/crash', { errors, out });
});

test('server down and back', async ({ page }) => {
	const server = await startServer({});
	const errors = await prepare(page, { width: 1280, height: 800 });
	await api(server.baseURL, 'POST', '/workflows', doc('Order check', [node('m', 'Manual', 'kilasflow.manual', 0)]));
	await page.goto(`${server.baseURL}/overview`);
	await settle(page);
	await server.close();
	const out: Record<string, unknown> = {};
	await page.getByRole('link', { name: /credentials/i }).first().click();
	for (const at of [500, 4000, 9000]) {
		await page.waitForTimeout(at === 500 ? 500 : at === 4000 ? 3500 : 5000);
		await shot(page, `public/down-credentials-${at}`, { png: at === 9000 });
		out[`credentials-${at}`] = await text(page);
	}
	// The server is back on the same port: does the page find its way?
	const again = await startServer({ pickPort: async () => server.port });
	await page.waitForTimeout(1500);
	await page.getByRole('button', { name: /try again|reload|coba lagi|muat ulang/i }).first().click({ timeout: 2000 }).catch((e) => (out.retry = String(e).slice(0, 120)));
	await page.waitForTimeout(2500);
	await shot(page, 'public/down-back');
	out.back = await text(page);
	// A list page that loses the server while it is open.
	await page.goto(`${again.baseURL}/app/workflows`);
	await settle(page);
	await page.getByRole('link', { name: /^executions/i }).first().click();
	await settle(page);
	await again.close();
	await page.getByRole('link', { name: /^workflows/i }).first().click();
	await page.waitForTimeout(6000);
	await shot(page, 'public/down-loaded-chunk', { png: true });
	out.loaded = await text(page);
	write('public/down', { errors: errors.slice(0, 20), out });
});

test('first paint on a slow connection', async ({ page, server }) => {
	const out: Record<string, unknown> = {};
	const cdp = await page.context().newCDPSession(page);
	await prepare(page, { width: 390, height: 844, theme: 'light' });
	await cdp.send('Network.enable');
	await cdp.send('Network.emulateNetworkConditions', { offline: false, latency: 300, downloadThroughput: (1.6 * 1024 * 1024) / 8, uploadThroughput: (750 * 1024) / 8 });
	const wf = await api(server.baseURL, 'POST', '/workflows', doc('Order check', [node('m', 'Manual', 'kilasflow.manual', 0)]));
	for (const path of ['/overview', '/login', `/app/workflows/${wf.id}`, '/approve/x', '/docs']) {
		await cdp.send('Network.clearBrowserCache');
		const at = Date.now();
		void page.goto(server.baseURL + path).catch(() => undefined);
		const marks: Record<string, unknown> = {};
		for (const ms of [500, 1000, 2000, 3500, 6000]) {
			await page.waitForTimeout(Math.max(0, at + ms - Date.now()));
			if (path !== '/docs' || ms > 3000) await shot(page, `public/slow${path.split('/').slice(0, 3).join('-')}-${ms}`).catch(() => undefined);
		}
		marks.paint = await page.evaluate(() => performance.getEntriesByType('paint').map((e) => `${e.name} ${Math.round(e.startTime)}`));
		marks.bytes = await page.evaluate(() => (performance.getEntriesByType('resource') as PerformanceResourceTiming[]).reduce((a, e) => a + e.transferSize, 0));
		marks.files = await page.evaluate(() => performance.getEntriesByType('resource').length);
		marks.perf = await perf(page).catch(() => null);
		out[path] = marks;
	}
	write('public/slow', out);
});

test('api reference', async ({ page }) => {
	const published = await publishOrdersApi({ publicDocs: true });
	const out: Record<string, unknown> = {};
	try {
		const errors = await prepare(page, { width: 1280, height: 860 });
		await page.goto(`${published.server.baseURL}${published.baseUrl}/docs`);
		await page.getByText('Place an order').first().waitFor();
		await page.waitForTimeout(800);
		await shot(page, 'docs/dark-1280', { png: true });
		out.title = await page.title();
		out.audit = await audit(page);
		out.tabs = await tabOrder(page, 10);
		await page.getByRole('button', { name: /test request/i }).first().click().catch((e) => (out.test = String(e).slice(0, 200)));
		await page.waitForTimeout(1200);
		await shot(page, 'docs/test-request', { png: true });
		await page.getByRole('dialog').getByText('Value', { exact: true }).first().click({ timeout: 2000 }).catch((e) => (out.value = String(e).slice(0, 200)));
		await page.keyboard.type('7');
		await page.getByRole('button', { name: /^send/i }).first().click({ timeout: 3000 }).catch((e) => (out.send = String(e).slice(0, 200)));
		await page.waitForTimeout(1500);
		await shot(page, 'docs/test-sent', { png: true });
		out.sent = await text(page);
		await page.keyboard.press('Escape');
		const phone = await page.context().browser()!.newContext({ colorScheme: 'light' });
		const tab = await phone.newPage();
		await prepare(tab, { width: 390, height: 844, theme: 'light' });
		await tab.goto(`${published.server.baseURL}${published.baseUrl}/docs`);
		await tab.waitForTimeout(2500);
		await shot(tab, 'docs/light-390', { png: true });
		await tab.route('**/vendor/scalar.js', async (route) => { await new Promise((r) => setTimeout(r, 1500)); await route.continue(); });
		void tab.goto(`${published.server.baseURL}/docs`).catch(() => undefined);
		await tab.waitForTimeout(900);
		await shot(tab, 'docs/engine-390-loading', { png: true });
		await tab.waitForTimeout(4500);
		await shot(tab, 'docs/engine-390', { png: true });
		await phone.close();
		const missing = await page.goto(`${published.server.baseURL}/endpoints/nobody/docs`);
		out.missing = `${missing?.status()} ${await text(page)}`;
		write('docs/result', { errors, ...out });
	} finally {
		await published.server.close();
	}
});

test('webhook answers in a browser', async ({ page, server }) => {
	await prepare(page, { width: 900, height: 600 });
	const out: Record<string, unknown> = {};
	const hook = (p: Record<string, unknown>, more: unknown[] = [], links: unknown[] = []) => doc('Hook', [node('h', 'Webhook', 'kilasflow.webhook', 0, { path: 'h', httpMethod: 'GET', ...p }), ...more], links);
	const cases: [string, any][] = [
		['immediate', hook({})],
		['text', hook({ options: { responseData: 'Thank you, we got it.' } })],
		['failing', hook({ responseMode: 'lastNode' }, [node('s', 'Stop', 'kilasflow.stopAndError', 240, { errorMessage: 'Stock is empty' })], [link('1', 'h', 's')])]
	];
	for (const [key, document] of cases) {
		try {
			const made = await publish(server.baseURL, document, 'h');
			const r = await page.goto(made.url);
			out[key] = `${r?.status()} ${r?.headers()['content-type']} ${await text(page)}`;
			await shot(page, `public/hook-${key}`);
		} catch (error) {
			out[key] = String(error).slice(0, 400);
		}
	}
	write('public/hooks', out);
});
