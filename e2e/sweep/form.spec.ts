import { createServer } from 'node:http';
import { chromium, firefox, webkit } from '@playwright/test';
import { apiJson } from '../fixtures/datastore';
import { createWorkflow } from '../helpers/seed';
import { shot, test, write } from './lib';

const node = (id: string, name: string, type: string, parameters: Record<string, unknown>) => ({ id, name, type: `kilasflow.${type}`, typeVersion: 1, position: { x: 0, y: 0 }, parameters });
const fields = (label: string) => ({ values: [{ fieldLabel: label, fieldType: 'text' }] });
async function publish(baseURL: string, name: string, nodes: Array<{ id: string }>) {
	const connections = nodes.slice(1).map((target, index) => ({ id: `c${index}`, kind: 'main', source: { nodeId: nodes[index].id, port: 'main' }, target: { nodeId: target.id, port: 'main' } }));
	const workflow = await createWorkflow(baseURL, { schemaVersion: 1, name, nodes, connections, settings: {} });
	const [hook] = await apiJson(baseURL, 'GET', `/workflows/${workflow.id}/webhooks`);
	await apiJson(baseURL, 'POST', `/workflows/${workflow.id}/activate`, {});
	return baseURL + hook.url;
}
const form = (path: string) => [
	node('form', 'Form', 'formTrigger', { path, formTitle: 'Book a table', formDescription: 'We answer within a few seconds.', formFields: fields('Name') }),
	node('more', 'More', 'form', { options: { formTitle: 'How many guests?', buttonLabel: 'Book' }, formFields: fields('Guests') }),
	node('pause', 'Pause', 'wait', { resume: 'timeInterval', amount: 6, unit: 'seconds' }),
	node('end', 'End', 'form', { operation: 'completion', respondWith: 'text', completionTitle: 'Your table is ready', completionMessage: 'Table 7 by the window, at 19:00.' })
];

for (const look of [
	{ name: 'desktop-light', locale: 'en-US', colorScheme: 'light', viewport: { width: 1280, height: 800 } },
	{ name: 'phone-dark-id', locale: 'id-ID', colorScheme: 'dark', viewport: { width: 390, height: 844 } }
] as const)
	test(`pause ${look.name}`, async ({ browser, server }) => {
		const address = await publish(server.baseURL, look.name, form(look.name));
		const context = await browser.newContext({ ...look, javaScriptEnabled: false });
		const page = await context.newPage();
		const seen: string[] = [];
		const start = Date.now();
		page.on('response', (r) => r.url().includes('form') || r.url().includes('webhook') ? seen.push(`${Date.now() - start} ${r.request().method()} ${r.status()} ${new URL(r.url()).pathname.slice(0, 24)} refresh=${r.headers()['refresh']?.slice(0, 8) ?? '-'}`) : 0);
		await page.goto(address);
		await page.getByRole('textbox').fill('Ada');
		await page.getByRole('button').click();
		await page.getByRole('textbox').fill('4');
		await page.getByRole('button').click();
		await page.waitForTimeout(700);
		await shot(page, `${look.name}-1-just-sent`, { png: true });
		seen.push(await page.locator('main').ariaSnapshot());
		await page.waitForTimeout(9000);
		await shot(page, `${look.name}-2-ten-seconds-later`, { png: true });
		seen.push('title ' + (await page.title()));
		await page.reload(); seen.push('reload ' + (await page.title()));
		for (const step of ['back', 'back again']) { await page.goBack().catch((e) => seen.push(String(e).slice(0, 80))); seen.push(step + ' ' + (await page.title()) + ' ' + new URL(page.url()).pathname.slice(0, 20)); }
		write(`${look.name}.json`, seen);
	});

test('browsers', async ({ server }) => {
	test.setTimeout(200_000);
	const result: Record<string, unknown> = {};
	const probe = createServer((request, response) => {
		const url = request.url ?? '';
		if (url.startsWith('/there')) return response.end('<title>there</title>');
		response.setHeader('content-type', 'text/html');
		response.setHeader('content-security-policy', "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; sandbox allow-forms");
		if (url === '/header') response.setHeader('refresh', '1; url=/there');
		response.end('<title>waiting</title>' + (url === '/meta' ? '<meta http-equiv="refresh" content="1;url=/there">' : ''));
	});
	await new Promise<void>((done) => probe.listen(0, '127.0.0.1', done));
	const at = `http://127.0.0.1:${(probe.address() as any).port}`;
	const address = await publish(server.baseURL, 'browsers', form('browsers'));
	for (const type of [chromium, firefox, webkit]) {
		try {
			const browser = await type.launch();
			const context = await browser.newContext({ javaScriptEnabled: false });
			const page = await context.newPage();
			for (const kind of ['meta', 'header']) { await page.goto(`${at}/${kind}`); await page.waitForTimeout(3000); result[`${type.name()} ${kind}`] = await page.title(); }
			await page.goto(address);
			await page.getByRole('textbox').fill('Ada'); await page.getByRole('button').click();
			await page.getByLabel('Guests').fill('4'); await page.getByRole('button').click();
			await page.getByRole('heading').first().waitFor();
			result[`${type.name()} sent`] = await page.title();
			await page.waitForTimeout(9000);
			result[`${type.name()} later`] = await page.title();
			await page.goBack(); result[`${type.name()} back`] = await page.title() + ' ' + new URL(page.url()).pathname.slice(0, 16);
			await browser.close();
		} catch (error) { result[type.name() + ' error'] = String(error).slice(0, 300); }
	}
	probe.close();
	write('browsers.json', result);
});
