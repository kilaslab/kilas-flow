import type { Locator, Page } from '@playwright/test';
import { Person, phone, slow, test, type Fake } from './person';
import type { E2EServer } from '../helpers/server';

const search = (page: Page) => page.locator('#node-picker-search');
const option = (page: Page, name: RegExp | string) => page.getByRole('option', { name }).first();
const plus = (page: Page) => page.getByRole('button', { name: /^(Add a step after|Tambah langkah setelah)/ }).last();
const region = (page: Page) => page.locator('[data-testid="node-inspector"], aside').last();

async function pick(p: Person, page: Page, trigger: Locator, name: RegExp | string) {
	await p.click(trigger);
	await p.click(page.locator('[data-slot="select-content"]').getByRole('option', { name }).first());
}
async function add(p: Person, page: Page, name: string, query: string, re: RegExp) {
	await p.step(`${name}-plus`, () => p.click(plus(page)));
	await p.step(`${name}-search`, () => p.type(query));
	await p.step(`${name}-pick`, () => p.click(option(page, re)), 1000);
}

test('j1 non-developer, Indonesian', async ({ browser, server }) => {
	const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'id-ID', timezoneId: 'Asia/Jakarta', permissions: ['clipboard-read', 'clipboard-write'] });
	const page = await context.newPage();
	const p = new Person(page, 'j1');
	await p.step('open', () => page.goto(server.baseURL + '/'));
	await p.step('language', () => pick(p, page, page.getByRole('combobox', { name: /Language|Bahasa/ }), /Indonesia/));
	await p.step('new', () => p.click(page.getByRole('button', { name: /Alur kerja baru|Otomasi baru/ }).first()));
	await p.step('name', () => p.type('Simpan calon pelanggan'));
	await p.step('create', () => p.key('Enter'), 1500);
	await p.step('add-first', () => p.click(page.getByRole('button', { name: /langkah .* pertama|Mulai/ }).first()));
	await p.step('search-formulir', () => p.type('formulir'));
	await p.step('search-form', async () => search(page).fill('form'));
	await p.step('pick-form', () => p.key('Enter'), 1200);
	for (const [index, label] of ['Nama lengkap', 'Email', 'Nomor WhatsApp'].entries()) {
		await p.step(`field-${index + 1}`, () => p.click(region(page).getByRole('button', { name: /^(Add|Tambah).*(Field|kolom|isian)/i }).first()));
		await p.step(`label-${index + 1}`, async () => { await p.click(region(page).getByRole('textbox', { name: /Label/ }).last()); await p.type(label); });
	}
	await p.step('form-options', () => p.click(region(page).getByRole('combobox', { name: /Options|Opsi/ }).last()));
	await p.step('form-options-close', () => p.key('Escape'));
	await p.step('table-plus', () => p.click(plus(page)));
	await p.step('table-search-id', () => p.type('simpan ke tabel'));
	await p.step('table-search-id2', async () => search(page).fill('tabel'));
	await p.step('table-search-en', async () => search(page).fill('table'));
	await p.step('table-pick', () => p.click(option(page, /^Data table|^Tabel data/)), 1200);
	await p.step('table-list', () => p.click(region(page).getByRole('combobox', { name: /Data table|Tabel data/ }).last()));
	await p.step('table-list-close', () => p.key('Escape'));
	await p.step('save', () => p.click(page.getByTestId('toolbar-save')), 1200);
	await p.step('go-tables', () => p.click(page.getByRole('link', { name: /Data tables|Tabel data/ }).first()));
	await p.step('table-new', () => p.click(page.getByRole('button', { name: /Tabel data baru/ }).first()));
	await p.step('table-name', () => p.type('Calon pelanggan'));
	await p.step('table-created', () => p.key('Enter'), 1000);
	await p.step('table-open', async () => { if (!/datastores\/./.test(page.url())) await p.click(page.getByRole('link', { name: 'Calon pelanggan' })); });
	for (const [index, column] of ['Nama lengkap', 'email', 'whatsapp'].entries()) {
		await p.step(`column-${index + 1}`, () => p.click(page.locator('#dashboard-content').getByRole('button', { name: /Tambah kolom/ }).first()));
		await p.step(`column-${index + 1}-name`, () => p.type(column));
		await p.step(`column-${index + 1}-ok`, () => p.key('Enter'), 700);
		if (index === 0) {
			await p.step('column-1-fix', async () => { await page.locator('#column-name').fill('nama'); await p.key('Enter'); }, 700);
		}
	}
	await p.step('back-to-workflows', () => p.click(page.getByRole('link', { name: /^(Alur kerja|Otomasi)$/ }).first()));
	await p.step('back-to-editor', () => p.click(page.getByRole('link', { name: /Simpan calon pelanggan/ }).first()), 1200);
	await p.step('open-table-node', () => p.click(page.locator('.svelte-flow__node').last()), 800);
	const tableBox = () => region(page).getByRole('combobox', { name: /Data table|Tabel data/ }).last();
	await p.step('choose-table', () => p.click(tableBox()), 1500);
	if ((await page.getByRole('option', { name: /Calon pelanggan/ }).count()) === 0) {
		await p.step('choose-table-stale-reload', async () => { await p.key('Escape'); await page.reload(); }, 1500);
		await p.step('open-table-node-again', () => p.click(page.locator('.svelte-flow__node').last()), 1200);
		await p.step('choose-table-again', () => p.click(tableBox()), 800);
	}
	await p.step('chosen', () => p.click(page.getByRole('option', { name: /Calon pelanggan/ }).first()), 1500);
	await p.step('save-2', () => p.click(page.getByTestId('toolbar-save')), 1200);
	await p.step('execute', () => p.click(page.getByTestId('canvas-execute').first()), 1000);
	await p.step('execute-empty', () => p.click(page.getByTestId('sample-input-run')), 2500);
	await p.step('activate', () => p.click(page.getByTestId('editor-active-switch').first()), 1500);
	await p.step('form-node', () => p.click(page.locator('.svelte-flow__node').first()), 1000);
	const url = (await page.getByTestId('webhook-url').first().textContent({ timeout: 3000 }).catch(() => '')) ?? '';
	p.log(`form url ${url}`);
	const visitor = await context.newPage();
	const v = new Person(visitor, 'j1visitor');
	await v.step('open', () => visitor.goto(new URL(url.trim() || '/x', server.baseURL).toString()));
	await v.step('fill', async () => {
		const boxes = visitor.locator('input:not([type=hidden])');
		const values = ['Rina Wati', 'rina@example.com', '0812000111'];
		for (let i = 0; i < Math.min(3, await boxes.count()); i += 1) await boxes.nth(i).fill(values[i]);
	});
	await v.step('submit', () => v.click(visitor.locator('button').first()), 1500);
	await p.step('table-after', () => p.click(page.getByRole('link', { name: /Tabel data/ }).first()));
	await p.step('table-rows', () => p.click(page.getByRole('link', { name: 'Calon pelanggan' })), 800);
	await p.step('runs', () => p.click(page.getByRole('link', { name: /^Eksekusi$/ }).first()), 800);
	await p.step('run-open', () => p.click(page.locator('tbody tr').first().getByRole('link').first()), 1500);
	// The names did not match: map by hand, submit again.
	await p.step('edit', () => page.goto(server.baseURL + '/app/workflows'));
	await p.step('edit-open', () => p.click(page.getByRole('link', { name: /Simpan calon pelanggan/ }).first()), 1200);
	await p.step('edit-node', () => p.click(page.locator('.svelte-flow__node').last()), 1500);
	await p.step('map-mode', () => p.click(region(page).getByRole('combobox', { name: /Pemetaan|Mapping/i }).first()));
	await p.step('map-manual', () => p.click(page.locator('[data-slot="select-content"]').getByRole('option').first()), 1200);
	await p.step('map-dblclick', async () => { p.clicks += 2; await page.locator('.svelte-flow__node').last().dblclick(); }, 1200);
});

async function j2(p: Person, page: Page, server: E2EServer, fake: Fake, isPhone = false) {
	await p.step('open', () => page.goto(server.baseURL + '/app/workflows'));
	await p.step('new', () => p.click(page.getByRole('button', { name: 'New workflow' }).first()));
	await p.step('name', () => p.type('Order triage'));
	await p.step('create', async () => { await p.key('Enter'); await page.getByRole('button', { name: 'Add first workflow step' }).waitFor({ timeout: 25_000 }); });
	await p.step('add-first', () => p.click(page.getByRole('button', { name: 'Add first workflow step' }).first()));
	await p.step('search-webhook', () => p.type('webhook'));
	await p.step('pick-webhook', () => p.click(option(page, /^Webhook/)), 1200);
	await p.step('method', () => pick(p, page, page.getByRole('combobox', { name: 'HTTP method' }), 'POST'));
	await p.step('respond', () => pick(p, page, page.getByRole('combobox', { name: 'Respond', exact: true }), /Respond to Webhook|Using/));
	if (isPhone) await p.step('close1', () => p.click(page.getByRole('button', { name: /Close node/ }).first()));
	await add(p, page, 'http', 'http', /^HTTP Request/);
	await p.step('url', async () => { await p.click(page.getByRole('textbox', { name: 'URL', exact: true })); await p.type(`${fake.origin}/customers/{{$json.body.customerId`); });
	if (isPhone) await p.step('close2', () => p.click(page.getByRole('button', { name: /Close node/ }).first()));
	await add(p, page, 'if', 'if', /^IF/);
	await p.step('if-add', () => p.click(page.getByRole('button', { name: 'Add condition' }).last()));
	await p.step('if-left', async () => { await p.click(page.getByLabel('Conditions left value 1', { exact: true })); await p.type('{{$json.tier'); });
	await p.step('if-right', async () => { await p.click(page.getByLabel('Conditions right value 1', { exact: true })); await p.type('gold'); });
	if (isPhone) await p.step('close3', () => p.click(page.getByRole('button', { name: /Close node/ }).first()));
	await p.step('set-plus', () => p.click(page.getByRole('button', { name: /^Add a step after IF/ }).first()));
	await p.step('set-search', () => p.type('set'));
	await p.step('set-pick', () => p.click(option(page, /^Set/)), 1000);
	await p.step('set-add', () => p.click(page.getByRole('button', { name: /^Add (field|Field)/ }).last()));
	await p.step('set-fill', async () => {
		await p.click(page.getByRole('textbox', { name: /field name/i }).last());
		await p.type('message');
		await p.click(page.getByRole('textbox', { name: /field value/i }).last());
		await p.type('{{$json.name');
	});
	if (isPhone) await p.step('close4', () => p.click(page.getByRole('button', { name: /Close node/ }).first()));
	await add(p, page, 'respond', 'respond', /^Respond to Webhook/);
	if (isPhone) await p.step('close5', () => p.click(page.getByRole('button', { name: /Close node/ }).first()));
	await p.step('fit', () => p.click(page.getByTestId('fit-view').or(page.getByRole('button', { name: 'Fit View' })).first()));
	await p.step('execute', () => p.click(page.getByTestId('canvas-execute').first()), 1000);
	await p.step('sample', async () => {
		await page.locator('.cm-content, [aria-label="Request (JSON)"]').last().click();
		await page.keyboard.press('Control+A');
		await page.keyboard.insertText('{ "headers": {}, "query": {}, "body": { "customerId": 42 } }');
		p.keys += 60;
	});
	await p.step('run-sample', () => p.click(page.getByTestId('sample-input-run')), 2500);
	fake.fail = true;
	await p.step('execute-500', () => p.click(page.getByTestId('canvas-execute').first()), 1000);
	await p.step('run-500', () => p.click(page.getByTestId('sample-input-run')), 2500);
	await p.step('click-failed', () => p.click(page.locator('.svelte-flow__node').filter({ hasText: 'HTTP Request' }).first()), 800);
	await p.step('view-execution', () => p.click(page.getByRole('link', { name: 'View execution' }).first()), 1500);
	await p.step('save-and-leave', () => p.click(page.getByRole('button', { name: 'Save and leave' })), 1800);
	fake.fail = false;
	await p.step('retry', () => p.click(page.getByRole('button', { name: /^Retry/ }).first()), 1000);
	await p.step('retry-2', () => p.click(page.getByRole('menuitem').first()), 2500);
	await p.step('open-retry', () => p.click(page.getByRole('link', { name: 'Open the new run' }).first()), 1500);
	await p.step('executions', () => p.click(page.getByRole('link', { name: 'Executions' }).first()), 800);
	await p.step('back-editor', async () => { await page.goto(server.baseURL + '/app/workflows'); await p.click(page.getByRole('link', { name: /Order triage/ }).first()); }, 1500);
	await p.step('activate', () => p.click(page.getByTestId('editor-active-switch').first()), 1500);
	await p.step('webhook-node', () => p.click(page.locator('.svelte-flow__node').filter({ hasText: 'Webhook' }).first()), 1000);
	const url = (await page.getByTestId('webhook-url').first().textContent({ timeout: 3000 }).catch(() => '')) ?? '';
	if (url) {
		const answer = await page.request.post(new URL(url.trim(), server.baseURL).toString(), { data: { customerId: 42 } });
		p.log(`webhook ${url} answered ${answer.status()} ${(await answer.text()).slice(0, 300)}`);
	}
	await p.step('history', () => p.click(page.getByRole('button', { name: 'History', exact: true }).first()), 1000);
	await p.step('history-close', () => p.key('Escape'));
	await p.step('export', () => p.click(page.getByRole('button', { name: 'Export as n8n JSON' }).first()), 1200);
}

test('j2 developer', async ({ browser, server, fake }) => {
	const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, permissions: ['clipboard-read', 'clipboard-write'] });
	const page = await context.newPage();
	await j2(new Person(page, 'j2'), page, server, fake);
});
test('j2 phone', async ({ browser, server, fake }) => {
	const page = await (await phone(browser)).newPage();
	await j2(new Person(page, 'j2phone'), page, server, fake, true);
});
test('j2 slow', async ({ browser, server, fake }) => {
	const page = await (await browser.newContext({ viewport: { width: 1440, height: 900 } })).newPage();
	await slow(page);
	const p = new Person(page, 'j2slow');
	const t0 = Date.now();
	const opening = page.goto(server.baseURL + '/');
	for (const second of [1, 2, 3, 4, 5, 6, 8]) {
		await page.waitForTimeout(Math.max(0, second * 1000 - (Date.now() - t0)));
		p.log(`first load ${second}s: text=${JSON.stringify((await page.evaluate(() => document.body?.innerText?.slice(0, 80)).catch(() => 'n/a')) ?? '')}`);
	}
	await opening.catch(() => undefined);
	const sizes = await page.evaluate(() => performance.getEntriesByType('resource').map((r: any) => ({ n: r.name.split('/').pop(), kb: Math.round(r.transferSize / 1024), end: Math.round(r.responseEnd) })).sort((a, b) => b.kb - a.kb).slice(0, 12));
	p.log('first load files ' + JSON.stringify(sizes));
	await j2(p, page, server, fake);
});

test('j3 AI builder', async ({ browser, server, fake }) => {
	const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, permissions: ['clipboard-read', 'clipboard-write'] });
	const page = await context.newPage();
	const p = new Person(page, 'j3');
	await p.step('open', () => page.goto(server.baseURL + '/app/workflows'));
	await p.step('new', () => p.click(page.getByRole('button', { name: 'New workflow' }).first()));
	await p.step('create', async () => { await p.type('Shop assistant'); await p.key('Enter'); }, 1500);
	await p.step('add-first', () => p.click(page.getByRole('button', { name: 'Add first workflow step' }).first()));
	await p.step('pick-chat', async () => { await p.type('chat'); await p.key('Enter'); }, 1200);
	await p.step('agent', async () => { await p.click(plus(page)); await p.type('agent'); await p.key('Enter'); }, 1200);
	await p.step('model-pick', async () => { await p.click(page.getByRole('button', { name: 'Add a Chat Model to AI Agent' })); await p.click(option(page, /OpenAI-Compatible/)); }, 1200);
	await p.step('model-base', async () => { await p.click(region(page).getByRole('textbox', { name: /Base URL/i }).first()); await page.keyboard.press('Control+A'); await p.type(`${fake.origin}/v1`); }, 1500);
	await p.step('model-name', async () => { const box = region(page).getByRole('textbox', { name: 'Model', exact: true }).first(); if (await box.count()) { await p.click(box); await page.keyboard.press('Control+A'); await p.type('gpt-4o-mini'); } else await p.click(region(page).getByRole('combobox', { name: /Model/ }).last()); }, 800);
	await p.step('model-close', () => p.key('Escape'));
	await p.step('memory-pick', async () => { await p.click(page.getByRole('button', { name: 'Add a Memory to AI Agent' })); await p.click(option(page, /Simple Memory/)); }, 1000);
	await p.step('tool-pick', async () => { await p.click(page.getByRole('button', { name: 'Add a Tools to AI Agent' })); await p.type('calc'); await p.key('Enter'); }, 1000);
	await p.step('tool-describe', async () => { await p.click(region(page).getByRole('textbox', { name: 'Tool description' })); await p.type('does arithmetic'); });
	await p.step('open-chat', () => p.click(page.getByTestId('workflow-chat-button').first()));
	await p.step('send', async () => { await p.type('What is 17 times 23?'); await p.key('Enter'); }, 3500);
	await p.step('send-2', async () => { await p.type('Thanks and hello again'); await p.key('Enter'); }, 3000);
	await p.step('logs-row', () => p.click(page.getByTestId('ai-call-row').first()), 700);
	await p.step('trigger', () => p.click(page.locator('.svelte-flow__node').filter({ hasText: 'When chat message' }).first()), 800);
	await p.step('public', () => p.click(page.getByRole('switch', { name: 'Make chat public' })), 800);
	await p.step('save', () => p.click(page.getByTestId('toolbar-save')), 1200);
	await p.step('activate', () => p.click(page.getByTestId('editor-active-switch').first()), 2000);
	const url = await page.getByTestId('webhook-url').first().textContent({ timeout: 3000 }).catch(() => null);
	p.log(`chat url ${url}`);
	if (url) {
		await p.step('hosted', () => page.goto(new URL(url.trim(), server.baseURL).toString()), 1500);
		await p.step('hosted-send', async () => { await p.click(page.locator('textarea.kf-input')); await p.type('What is 17 times 23?'); await p.key('Enter'); }, 3000);
	}
	p.log(`model calls:\n${fake.seen.join('\n').slice(0, 5000)}`);
});

test('j3 by keyboard alone', async ({ browser, server, fake }) => {
	const page = await (await browser.newContext({ viewport: { width: 1440, height: 900 } })).newPage();
	const p = new Person(page, 'j3keys');
	const focused = () => page.evaluate(() => { const e = document.activeElement as HTMLElement | null; return !e || e === document.body ? 'BODY' : `${e.tagName.toLowerCase()}[${(e.getAttribute('aria-label') ?? (e as HTMLInputElement).labels?.[0]?.textContent ?? e.textContent ?? '').trim().replace(/\s+/g, ' ').slice(0, 50)}]`; });
	const tabTo = async (re: RegExp, max = 60, key = 'Tab') => {
		const path: string[] = [];
		for (let i = 0; i < max; i += 1) {
			await p.key(key);
			const at = await focused();
			path.push(at);
			if (re.test(at)) { p.log(`   tab x${i + 1} -> ${at}`); return; }
		}
		p.log(`   NOT REACHED ${re} in ${max}: ${path.join(' > ').slice(0, 1500)}`);
		throw new Error(`not reached ${re}`);
	};
	await p.step('open', () => page.goto(server.baseURL + '/app/workflows'));
	await p.step('new', async () => { await tabTo(/New workflow/); await p.key('Enter'); });
	await p.step('create', async () => { await p.type('Keyboard only'); await p.key('Enter'); }, 1500);
	p.log(`   focus after create: ${await focused()}`);
	await p.step('first-tab', () => p.key('Tab'));
	await p.step('chat', async () => { await p.type('chat'); await p.key('Enter'); }, 1200);
	p.log(`   focus after adding: ${await focused()}`);
	await p.step('second-tab', () => p.key('Tab'));
	p.log(`   focus after second tab: ${await focused()}`);
	await p.step('agent', async () => { if (!(await search(page).isVisible())) { await p.key('Escape'); await tabTo(/Add a step after/); await p.key('Enter'); } await p.type('agent'); await p.key('Enter'); }, 1200);
	p.log(`   focus after agent: ${await focused()}`);
	await p.step('model-slot', async () => { await tabTo(/Add a Chat Model/, 80); await p.key('Enter'); }, 700);
	await p.step('model', async () => { await p.type('compat'); await p.key('Enter'); }, 1200);
	await p.step('model-base', async () => { await tabTo(/Base URL/, 40); await page.keyboard.press('Control+A'); await p.type(`${fake.origin}/v1`); });
	await p.step('escape', () => p.key('Escape'));
	p.log(`   focus after escape: ${await focused()}`);
	await p.step('save', () => p.key('Control+s'), 1000);
	await p.step('run', () => p.key('Control+Enter'), 1000);
	p.log(`   focus after run key: ${await focused()}`);
	await p.step('say', async () => { await p.type('hello'); await p.key('Enter'); }, 3000);
	await p.step('trigger', async () => { await tabTo(/When chat message received/, 80, 'Shift+Tab'); await p.key('Enter'); }, 800);
	await p.step('public', async () => { await tabTo(/Make chat public/, 60); await p.key('Space'); }, 800);
	await p.step('save-2', () => p.key('Control+s'), 1200);
	await p.step('active', async () => { await tabTo(/Workflow active/, 80, 'Shift+Tab'); await p.key('Space'); }, 1500);
});

test('samples and first mistakes', async ({ browser, server }) => {
	const page = await (await browser.newContext({ viewport: { width: 1280, height: 800 } })).newPage();
	const p = new Person(page, 'samples');
	await p.step('open', () => page.goto(server.baseURL + '/'));
	await p.step('use-manual', () => p.click(page.getByRole('button', { name: /Use this|Run it by hand/ }).first()), 1500);
	await p.step('run-manual', () => p.click(page.getByTestId('canvas-execute').first()), 2000);
	await p.step('open-node', async () => { p.clicks += 1; await page.locator('.svelte-flow__node').last().click(); }, 1000);
	await p.step('http', async () => { await p.click(plus(page)); await p.type('http'); await p.key('Enter'); }, 1000);
	await p.step('localhost', async () => { await p.click(page.getByRole('textbox', { name: 'URL', exact: true })); await p.type('http://localhost:3000/orders'); await p.click(page.getByTestId('canvas-execute').first()); }, 2500);
	await p.step('localhost-node', () => p.click(page.locator('.svelte-flow__node').filter({ hasText: 'HTTP Request' }).first()), 800);
	await p.step('list', async () => { await p.click(page.getByRole('link', { name: 'All workflows' }).first()); await p.click(page.getByRole('button', { name: 'Save and leave' })); }, 1500);
	await p.step('help', () => p.click(page.getByRole('button', { name: 'Help' }).first()));
	await p.step('help-close', () => p.key('Escape'));
	await p.step('executions-api', () => p.click(page.getByRole('link', { name: 'API', exact: true }).first()), 700);
});
