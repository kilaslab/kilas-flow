import type { Browser, Page } from '@playwright/test';
import { createWorkflow, createSchedule } from '../helpers/seed';
import { expect, prepare, shot, test, write } from './lib';

async function slowPage(browser: Browser, baseURL: string): Promise<Page> {
	const context = await browser.newContext({ viewport: { width: 1280, height: 800 }, baseURL });
	const page = await context.newPage();
	const cdp = await context.newCDPSession(page);
	await cdp.send('Network.enable');
	await cdp.send('Network.emulateNetworkConditions', { offline: false, latency: 400, downloadThroughput: 1_000_000 / 8, uploadThroughput: 1_000_000 / 8 });
	return page;
}

test('first load on a slow connection', async ({ browser, server }) => {
	test.setTimeout(180_000);
	const out: any[] = [];
	for (const [path, look] of [['/app/workflows', 'h1'], ['/overview', 'h1'], ['/credentials', 'h1'], ['/login', 'h1'], ['/app/workflows', 'h1']] as const) {
		const page = await slowPage(browser, server.baseURL);
		await prepare(page, {});
		const at = Date.now();
		await page.goto(path, { waitUntil: 'commit' });
		await page.locator(look).first().waitFor({ timeout: 40_000 });
		const heading = Date.now() - at;
		await page.waitForLoadState('networkidle');
		const files = await page.evaluate(() => performance.getEntriesByType('resource').map((e: any) => ({ n: e.name.replace(/^https?:\/\/[^/]+/, '').slice(0, 80), kb: +(e.transferSize / 1024).toFixed(1), start: Math.round(e.startTime), end: Math.round(e.responseEnd) })));
		out.push({ path, heading, files: files.length, kb: Math.round(files.reduce((a, f) => a + f.kb, 0)), idle: Math.max(...files.map((f) => f.end)), waterfall: files });
		await page.context().close();
	}
	write('first-load', out);
	console.log(JSON.stringify(out.map(({ waterfall, ...rest }) => rest)));
});

test('create a workflow on a slow connection', async ({ browser, server }) => {
	test.setTimeout(120_000);
	const page = await slowPage(browser, server.baseURL);
	await prepare(page, {});
	await page.goto('/app/workflows');
	await page.getByRole('button', { name: /New workflow/ }).first().click();
	await page.locator('#workflow-name').pressSequentially('Slow order', { delay: 150 });
	const at = Date.now();
	await page.getByRole('button', { name: /Create workflow/ }).click();
	await page.waitForTimeout(1500);
	await shot(page, 'create-1500ms', { png: true });
	await page.waitForURL(/workflows\/wf_/, { timeout: 60_000 });
	const url = Date.now() - at;
	await page.locator('.svelte-flow').first().waitFor({ timeout: 60_000 });
	console.log('create→url', url, 'canvas', Date.now() - at);
	await page.context().close();
});

test('a form sent twice', async ({ browser, server }) => {
	const flow = await createWorkflow(server.baseURL, {
		schemaVersion: 1, name: 'Sign up', connections: [], settings: {},
		nodes: [{ id: 'form', name: 'Form', type: 'kilasflow.formTrigger', typeVersion: 1, position: { x: 0, y: 0 }, parameters: { path: 'sign-up', formTitle: 'Sign up for the tasting', formDescription: 'Tell us who is coming.', formFields: { values: [{ fieldLabel: 'Name', fieldType: 'text', requiredField: true }, { fieldLabel: 'Email', fieldType: 'email' }] } } }]
	} as any);
	const active = await fetch(`${server.baseURL}/api/v1/workflows/${(flow as any).id}/activate`, { method: 'POST' });
	const body = await active.text();
	console.log('activate', active.status, body.slice(0, 600));
	const hooks = await (await fetch(`${server.baseURL}/api/v1/workflows/${(flow as any).id}/webhooks`)).text();
	console.log(hooks.slice(0, 500));
	const route = (body + hooks).match(/\/webhook\/[A-Za-z0-9_\-/]+/)?.[0];
	expect(route).toBeTruthy();
	const page = await (await browser.newContext({ viewport: { width: 900, height: 640 }, baseURL: server.baseURL, colorScheme: 'light' })).newPage();
	let hold = true;
	await page.route('**/webhook/**', async (r) => {
		if (r.request().method() === 'POST' && hold) await new Promise((done) => setTimeout(done, 2500));
		await r.continue().catch(() => {});
	});
	await page.goto(route!);
	await page.getByLabel('Name').fill('Ada');
	await page.getByLabel('Email').fill('ada@example.com');
	await shot(page, 'form-filled', { png: true });
	await page.getByRole('button', { name: 'Submit' }).click({ noWaitAfter: true });
	await page.waitForTimeout(800);
	await shot(page, 'form-sending', { png: true });
	await page.getByRole('button', { name: 'Submit' }).click({ noWaitAfter: true });
	await page.getByText('Form submitted').waitFor({ timeout: 15_000 });
	await shot(page, 'form-sent', { png: true });
	hold = false;
	await page.reload();
	await page.getByText('Form submitted').waitFor();
	const list = await (await fetch(`${server.baseURL}/api/v1/executions?workflowId=${(flow as any).id}`)).json();
	console.log('runs after double press and reload', Array.isArray(list) ? list.length : JSON.stringify(list).slice(0, 300));
	await page.goto(route!);
	expect(await page.getByLabel('Name').inputValue()).toBe('');
	await page.getByLabel('Name').fill('Ada');
	await page.getByLabel('Email').fill('ada@example.com');
	await page.getByRole('button', { name: 'Submit' }).click();
	await page.getByText('Form submitted').waitFor();
	const again = await (await fetch(`${server.baseURL}/api/v1/executions?workflowId=${(flow as any).id}`)).json();
	console.log('runs after sending again on purpose', Array.isArray(again) ? again.length : JSON.stringify(again).slice(0, 300));
});

test('words and pages', async ({ page, server }) => {
	await prepare(page, {});
	await page.goto(`${server.baseURL}/credentials`);
	await page.getByRole('button', { name: 'New credential' }).first().click();
	const field = page.getByRole('dialog').getByRole('combobox', { name: 'Type', exact: true });
	await field.fill('postg');
	await page.waitForTimeout(400);
	await shot(page, 'credential-type', { png: true });
	await page.getByRole('option', { name: 'PostgreSQL', exact: true }).click();
	await page.goto(`${server.baseURL}/settings`);
	await page.waitForTimeout(800);
	await shot(page, 'settings', { png: true });
	const table = await (await fetch(`${server.baseURL}/api/v1/datastores`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ name: 'Customers' }) })).json();
	await page.goto(`${server.baseURL}/datastores/${table.id}`);
	await page.getByRole('button', { name: /Add column/ }).first().click();
	await page.locator('#column-name').fill('Nama lengkap');
	await shot(page, 'column-name', { png: true });
	await page.getByRole('button', { name: 'Use nama_lengkap' }).click();
	expect(await page.locator('#column-name').inputValue()).toBe('nama_lengkap');
});

test('first visit in Indonesian', async ({ browser, server }) => {
	const page = await (await browser.newContext({ locale: 'id-ID', viewport: { width: 1280, height: 800 } })).newPage();
	await page.goto(`${server.baseURL}/app/workflows`);
	await page.waitForTimeout(1200);
	await shot(page, 'first-visit-id', { png: true });
	expect(await page.locator('html').getAttribute('lang')).toBe('id');
});
