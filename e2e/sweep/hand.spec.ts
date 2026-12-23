import type { Locator, Page } from '@playwright/test';
import { audit, expect, frames, perf, prepare, settle, shot, tabOrder, test, write, type Look } from './lib';
import { createCredential, createWorkflow } from '../helpers/seed';
import { listedOptions, pickOption } from '../helpers/styled-select';

const node = (page: Page, id: string) => page.locator(`[data-testid="workflow-canvas"] .svelte-flow__node[data-id="${id}"]`);
const N = (id: string, name: string, type: string, x: number, parameters: Record<string, unknown> = {}, typeVersion = 1) => ({ id, name, type, typeVersion, position: { x, y: 0 }, parameters });
const E = (value: string) => ({ mode: 'expression', value });
const link = (a: string, b: string) => ({ id: `${a}-${b}`, kind: 'main', source: { nodeId: a, port: 'main' }, target: { nodeId: b, port: 'main' } });
const CODE = "return [1, 2, 3].map((n) => ({ json: { n, label: 'row ' + n, customer: { name: 'Ayu', email: 'ayu@example.com', tags: ['vip', 'new'] }, paid: n > 1, note: 'A longer note that goes on for a while so that it has to wrap somewhere, item ' + n } }))";
const flow = (name: string, last: any) => ({ schemaVersion: 1, name, settings: {}, nodes: [N('manual', 'Manual Trigger', 'kilasflow.manual', 0), N('prepare', 'Prepare', 'kilasflow.jsCode', 240, { mode: 'runOnceForAllItems', jsCode: CODE }), { ...last, id: 'probe', position: { x: 480, y: 0 } }], connections: [link('manual', 'prepare'), link('prepare', 'probe')] });

async function open(page: Page, baseURL: string, last: any, run = false): Promise<Locator> {
	const workflow = await createWorkflow(baseURL, flow(`Hand ${last.name}`, last));
	await page.goto(`${baseURL}/app/workflows/${workflow.id}`);
	await expect(node(page, 'probe')).toBeVisible();
	if (run) {
		await page.getByTestId('toolbar-run').click();
		await expect(node(page, 'prepare').locator('[data-run-status]')).toHaveAttribute('data-run-status', 'succeeded', { timeout: 4000 }).catch(() => undefined);
		await page.waitForTimeout(600);
	}
	await node(page, 'probe').click({ position: { x: 12, y: 12 } });
	const panel = page.getByRole('region', { name: `${last.name} properties` });
	await expect(panel).toBeVisible();
	await page.waitForTimeout(200);
	return panel;
}
const step = async (log: any, name: string, act: () => Promise<unknown>) => {
	try {
		log[name] = (await act()) ?? 'ok';
	} catch (error) {
		log[name] = 'FAILED ' + String(error).slice(0, 500);
	}
};

const TALL: Look = { width: 1440, height: 2000 };

test('http everything on', async ({ page, server }) => {
	const log: any = {};
	log.errors = await prepare(page, TALL);
	await createCredential(server.baseURL, { name: 'Shop API key', type: 'httpHeaderAuth', fields: { name: 'X-Api-Key', value: 'abc' } });
	const panel = await open(page, server.baseURL, N('p', 'Call API', 'kilasflow.httpRequest', 0, { method: 'POST', url: 'https://api.example.com/orders', sendQuery: true, queryParameters: { page: '1', limit: E('{{ $json.n }}') }, sendHeaders: true, headers: { Accept: 'application/json' }, sendBody: true, bodyType: 'json', body: '{\n  "id": 1,\n  "name": "Ayu",\n  "items": [1,2,3]\n}', bodyFields: { total: '10' } }), true);
	await shot(panel, 'hand/http-all');
	for (const type of ['form', 'multipart', 'raw', 'binary']) {
		const values = await page.evaluate(() => null);
		void values;
		await step(log, `body ${type}`, async () => {
			const select = panel.getByRole('combobox', { name: 'Body type', exact: true });
			const names = await listedOptions(page, select);
			log.bodyTypes = names;
			const want = names.find((n) => n.toLowerCase().includes(type));
			if (!want) return 'no option';
			await pickOption(page, select, want);
			await page.waitForTimeout(150);
			await shot(panel, `hand/http-body-${type}`);
		});
	}
	await step(log, 'auth header', async () => {
		await pickOption(page, panel.getByTestId('credential-auth-type'), 'HTTP Header Auth');
		await page.waitForTimeout(150);
		await shot(panel, 'hand/http-auth-header');
		await pickOption(page, panel.getByRole('combobox', { name: 'HTTP Header Auth', exact: true }), 'Shop API key');
		await page.waitForTimeout(150);
		await shot(panel, 'hand/http-auth-picked');
		await panel.getByRole('button', { name: 'Test', exact: true }).click();
		await page.waitForTimeout(800);
		await shot(panel, 'hand/http-auth-tested');
	});
	await step(log, 'keyvalue to expression', async () => {
		const mode = panel.getByRole('switch', { name: 'Headers: expression mode' });
		await mode.click();
		const text = await panel.getByRole('combobox', { name: 'Headers', exact: true }).inputValue();
		await shot(panel, 'hand/http-headers-expression');
		await mode.click();
		await page.waitForTimeout(100);
		await shot(panel, 'hand/http-headers-back');
		return text;
	});
	write('hand/http', log);
});

for (const [name, last] of Object.entries({
	set: N('p', 'Shape', 'kilasflow.set', 0, { assignments: { assignments: [{ id: 'a', name: 'fullName', type: 'string', value: E('{{ $json.customer.name }}') }, { id: 'b', name: 'total', type: 'number', value: 12 }, { id: 'c', name: 'paid', type: 'boolean', value: true }, { id: 'd', name: 'tags', type: 'array', value: ['a', 'b'] }, { id: 'e', name: 'meta', type: 'object', value: { a: 1 } }, { id: 'f', name: 'multi', type: 'string', value: 'one\ntwo\nthree\nfour' }] } }),
	if: N('p', 'Is it paid', 'kilasflow.if', 0, { conditions: { combinator: 'and', conditions: [{ id: 'a', leftValue: E('{{ $json.customer.email }}'), rightValue: 'example.com', operator: { type: 'string', operation: 'contains' } }, { id: 'b', leftValue: E('{{ $json.n }}'), rightValue: 2, operator: { type: 'number', operation: 'gt' } }, { id: 'c', leftValue: E('{{ $json.paid }}'), rightValue: '', operator: { type: 'boolean', operation: 'true', singleValue: true } }] } }),
	switch: N('p', 'Route', 'kilasflow.switch', 0, { rules: { values: [{ outputKey: 'VIP', conditions: { combinator: 'and', conditions: [{ id: 'a', leftValue: E('{{ $json.n }}'), rightValue: 2, operator: { type: 'number', operation: 'gt' } }] } }, { conditions: { combinator: 'and', conditions: [] } }] } }),
	merge: N('p', 'Join', 'kilasflow.merge', 0, { mode: 'combine' }),
	schedule: N('p', 'Every morning', 'kilasflow.schedule', 0, { rule: { interval: [{ field: 'days', triggerAtHour: 9 }, { field: 'weeks' }, { field: 'cronExpression', expression: '0 9 * * 1-5' }] } }),
	form: N('p', 'Ask', 'kilasflow.formTrigger', 0, { path: 'ask', formTitle: 'Order', formFields: { values: [{ fieldLabel: 'Name', fieldType: 'text', requiredField: true }, { fieldLabel: 'Size', fieldType: 'dropdown', fieldOptions: { values: [{ option: 'S' }, { option: 'M' }] } }] } }),
	datastore: N('p', 'Save row', 'kilasflow.datastore', 0, {}),
	agent: N('p', 'Agent', 'kilasflow.agent', 0, {}),
	webhook: N('p', 'Webhook', 'kilasflow.webhook', 0, { path: 'orders', httpMethod: 'POST', options: { rawBody: true, responseHeaders: { entries: [{ name: 'X', value: 'y' }] } } }),
	respond: N('p', 'Reply', 'kilasflow.respondToWebhook', 0, { respondWith: 'json', responseBody: '{"ok": true}' }),
	telegram: N('p', 'Notify', 'pack.telegram', 0, { resource: 'message', operation: 'sendMessage', chatId: '1', text: E('Hello {{ $json.customer.name }}') }),
	postgres: N('p', 'Query', 'kilasflow.postgres', 0, { operation: 'executeQuery', query: 'select *\nfrom orders\nwhere id = $1' }, 2),
	code: N('p', 'Code', 'kilasflow.jsCode', 0, { jsCode: CODE })
})) {
	test(`kind ${name}`, async ({ page, server }) => {
		const log: any = {};
		log.errors = await prepare(page, TALL);
		const panel = await open(page, server.baseURL, last, true);
		await shot(panel, `hand/${name}`);
		log.audit = await audit(page, `section[aria-label="${last.name} properties"]`);
		await page.setViewportSize({ width: 1440, height: 900 });
		await page.reload();
		await page.waitForTimeout(1500);
		await node(page, 'probe').focus();
		await page.keyboard.press('Enter');
		await page.waitForTimeout(600);
		await shot(page, `hand/${name}-view`);
		await page.keyboard.press('Escape');
		await page.setViewportSize({ width: 390, height: 844 });
		await page.reload();
		await page.waitForTimeout(1500);
		await node(page, 'probe').click({ position: { x: 12, y: 12 } }).catch(() => undefined);
		await page.waitForTimeout(400);
		await shot(page, `hand/${name}-phone`);
		log.phone = await audit(page);
		await node(page, 'probe').focus();
		await page.keyboard.press('Enter');
		await page.waitForTimeout(600);
		await shot(page, `hand/${name}-phone-view`);
		write(`hand/${name}`, log);
	});
}

for (const look of [{ theme: 'light', locale: 'en' }, { theme: 'dark', locale: 'id' }] as Look[]) {
	test(`look ${look.theme} ${look.locale}`, async ({ page, server }) => {
		await prepare(page, { ...TALL, ...look });
		for (const [type, version, parameters] of [['kilasflow.httpRequest', 1, { sendQuery: true }], ['kilasflow.gmail', 1, {}], ['kilasflow.if', 1, { conditions: { combinator: 'and', conditions: [{ id: 'a', leftValue: 'x', rightValue: 'y', operator: { type: 'string', operation: 'equals' } }] } }], ['pack.telegram', 1, {}], ['kilasflow.webhook', 1, { path: 'x' }], ['kilasflow.agent', 1, {}]] as [string, number, any][]) {
			const workflow = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'Look', settings: {}, connections: [], nodes: [N('probe', 'Probe', type, 0, parameters, version)] });
			await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
			await node(page, 'probe').click({ position: { x: 12, y: 12 } });
			const panel = page.locator('section', { has: page.locator('#node-tabpanel') }).last();
			await expect(panel).toBeVisible();
			await page.waitForTimeout(250);
			await shot(panel, `look/${look.theme}-${look.locale}-${type}`);
			await page.locator('#node-tab-settings').click();
			await shot(panel, `look/${look.theme}-${look.locale}-${type}-settings`);
		}
	});
}

test('picker', async ({ page, server }) => {
	const log: any = {};
	log.errors = await prepare(page, { width: 1440, height: 900 });
	const workflow = await createWorkflow(server.baseURL, flow('Picker', N('p', 'Shape', 'kilasflow.set', 0)));
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(node(page, 'probe')).toBeVisible();
	await settle(page);
	await perf(page);
	log.open = await frames(page, async () => {
		await page.getByRole('button', { name: 'Add step', exact: true }).first().click();
		await expect(page.getByTestId('node-picker')).toBeVisible();
		await page.waitForTimeout(500);
	});
	log.openPerf = await perf(page);
	await shot(page, 'picker/open');
	const picker = page.getByTestId('node-picker');
	const list = picker.locator('#node-picker-list');
	log.scroll = await list.evaluate((e) => ({ s: e.scrollHeight, c: e.clientHeight }));
	for (let i = 1; i < 6; i += 1) {
		await list.evaluate((e, at) => (e.scrollTop = at), i * 780);
		await page.waitForTimeout(80);
		await shot(picker, `picker/scroll-${i}`);
	}
	for (const q of ['http', 'whatsapp', 'email', 'ai', 'if', 'loop', 'database', 'sql', 'send message', 'cron', 'excel', 'jadwal', 'delay', 'condition', 'json', 'stripe', 'gpt', 'claude', 'file', 'variable']) {
		await picker.getByRole('combobox').fill(q);
		await page.waitForTimeout(60);
		log[`q ${q}`] = (await picker.getByRole('option').allInnerTexts()).slice(0, 8).map((t) => t.split('\n')[0]);
	}
	await picker.getByRole('combobox').fill('stripe');
	await page.waitForTimeout(80);
	await shot(picker, 'picker/no-match');
	await picker.getByRole('combobox').fill('sheets');
	await page.waitForTimeout(80);
	await shot(picker, 'picker/sheets');
	await perf(page);
	for (const c of 'google sheets') await page.keyboard.type(c);
	log.typePerf = await perf(page);
	await page.keyboard.press('Escape');
	await page.waitForTimeout(300);
	log.focusAfterEscape = await page.evaluate(() => document.activeElement?.getAttribute('aria-label') ?? document.activeElement?.textContent?.trim() ?? document.activeElement?.nodeName);
	await page.setViewportSize({ width: 390, height: 844 });
	await page.waitForTimeout(300);
	await shot(page, 'picker/phone-before');
	await step(log, 'phone', async () => {
		await page.getByRole('button', { name: 'Add step' }).first().click();
		await page.waitForTimeout(500);
		await shot(page, 'picker/phone');
	});
	write('hand/picker', log);
});

test('interactions', async ({ page, server }) => {
	const log: any = {};
	log.errors = await prepare(page, { width: 1440, height: 900 });
	let panel = await open(page, server.baseURL, N('p', 'Shape', 'kilasflow.set', 0, {}), true);
	await step(log, 'set by hand', async () => {
		await panel.getByRole('button', { name: 'Add field' }).click();
		log.focusAfterAdd = await page.evaluate(() => document.activeElement?.getAttribute('aria-label') ?? document.activeElement?.nodeName);
		await shot(panel, 'inter/set-added');
		const boxes = panel.locator('#node-tabpanel input');
		log.setInputs = await boxes.evaluateAll((l) => l.map((e: any) => `${e.getAttribute('aria-label')}|${e.placeholder}`));
		await boxes.nth(0).fill('total');
		await boxes.nth(1).click();
		await page.keyboard.type('{{');
		await page.waitForTimeout(150);
		await shot(panel, 'inter/set-expression-start');
		await page.keyboard.type('$json.');
		await page.waitForTimeout(300);
		await shot(panel, 'inter/set-expression-assist');
	});
	log.tab = await (async () => {
		await panel.getByRole('textbox', { name: 'Node name' }).focus();
		return tabOrder(page, 22);
	})();
	panel = await open(page, server.baseURL, N('p', 'Render', 'kilasflow.markdown', 0, { mode: 'markdownToHtml' }), true);
	await step(log, 'expression assist', async () => {
		const box = panel.getByLabel('Markdown', { exact: true });
		await box.click();
		await page.keyboard.type('Hi {{');
		await page.waitForTimeout(100);
		await page.keyboard.type('$json.cus');
		await page.waitForTimeout(500);
		await shot(panel, 'inter/assist-open');
		await page.keyboard.press('Enter');
		await page.waitForTimeout(700);
		await shot(panel, 'inter/assist-done');
		log.assistValue = await panel.getByRole('combobox', { name: 'Markdown', exact: true }).inputValue();
		log.caret = await panel.getByRole('combobox', { name: 'Markdown', exact: true }).evaluate((e: any) => e.selectionStart + '/' + e.value.length);
	});
	await step(log, 'drag from input', async () => {
		const p2 = await open(page, server.baseURL, N('p', 'Fetch', 'kilasflow.httpRequest', 0, { url: 'http://127.0.0.1:1/', sendQuery: true, queryParameters: { q: '' }, options: {} }), true);
		void p2;
		await node(page, 'probe').dblclick({ position: { x: 12, y: 12 } });
		const view = page.getByTestId('node-view');
		await expect(view).toBeVisible();
		await page.waitForTimeout(400);
		await shot(page, 'inter/view-run');
		const field = view.locator('[data-schema-field="label"]').first();
		await field.dragTo(view.getByRole('textbox', { name: 'URL', exact: true }));
		await page.waitForTimeout(700);
		await shot(page, 'inter/dragged-url');
		const kv = view.getByRole('textbox', { name: /field value/i }).first();
		await field.dragTo(kv);
		await page.waitForTimeout(400);
		await shot(page, 'inter/dragged-kv');
		log.kvAfterDrag = await view.locator('#node-tabpanel').innerText();
	});
	await step(log, 'json field while typing', async () => {
		const p3 = await open(page, server.baseURL, N('p', 'Token', 'kilasflow.jwt', 0, {}));
		const claims = p3.getByRole('textbox', { name: 'Claims', exact: true });
		await claims.click();
		await claims.fill('{"a": 1}');
		const save = page.getByRole('button', { name: 'Save', exact: true });
		log.jsonSaveEnabledWhileFocused = await save.isEnabled();
		await page.keyboard.press('Control+s');
		await page.waitForTimeout(800);
		log.jsonAfterCtrlS = { save: await save.isEnabled(), value: await claims.inputValue() };
		await claims.fill('{"a": ');
		await claims.blur();
		await shot(p3, 'inter/json-invalid');
		await node(page, 'prepare').click({ position: { x: 12, y: 12 } });
		await node(page, 'probe').click({ position: { x: 12, y: 12 } });
		await page.waitForTimeout(150);
		log.jsonInvalidAfterLeaving = await p3.getByRole('textbox', { name: 'Claims', exact: true }).inputValue();
	});
	await step(log, 'number field', async () => {
		const p4 = await open(page, server.baseURL, N('p', 'First ten', 'kilasflow.limit', 0, {}));
		const max = p4.getByRole('textbox', { name: 'Max Items', exact: true });
		await max.fill('ten');
		await max.blur();
		await page.waitForTimeout(100);
		await shot(p4, 'inter/number-text');
		await max.fill('');
		await max.blur();
		log.numberEmptied = await max.inputValue();
		await max.fill('5');
		const mode = p4.getByRole('switch', { name: 'Max Items: expression mode' });
		await mode.click();
		await mode.click();
		await page.getByRole('button', { name: 'Save', exact: true }).click();
	});
	await step(log, 'wait datetime', async () => {
		const p5 = await open(page, server.baseURL, N('p', 'Hold', 'kilasflow.wait', 0, { resume: 'specificTime' }));
		log.waitText = (await p5.innerText()).slice(0, 600);
		await shot(p5, 'inter/wait');
	});
	await step(log, 'long names', async () => {
		const long = 'A node with a really long name that nobody would type but an import could bring along with it';
		const p6 = await open(page, server.baseURL, N('p', long, 'kilasflow.slack', 0, { channelId: { __rl: true, mode: 'id', value: 'C0123456789-very-long-channel-identifier-that-does-not-fit' } }, 2));
		await shot(p6, 'inter/long');
	});
	write('hand/interactions', log);
});

test('credential forms', async ({ page, server }) => {
	const log: any = {};
	log.errors = await prepare(page, { width: 1440, height: 1500 });
	const types = (await (await fetch(`${server.baseURL}/api/v1/credential-types`)).json()) as any[];
	await page.goto(`${server.baseURL}/credentials`);
	await settle(page);
	await page.getByRole('button', { name: /new credential/i }).first().click();
	const dialog = page.getByRole('dialog');
	await expect(dialog).toBeVisible();
	for (const type of types) {
		await step(log, type.id, async () => {
			await pickOption(page, dialog.getByRole('combobox', { name: 'Type', exact: true }), type.displayName);
			await page.waitForTimeout(60);
			await shot(dialog, `cred/${type.id}`);
			return (await dialog.innerText()).slice(0, 900);
		});
	}
	await dialog.getByRole('button', { name: 'Save credential' }).click();
	await page.waitForTimeout(150);
	await shot(dialog, 'cred/_errors');
	write('hand/credentials', log);
});

test('credential from node', async ({ page, server }) => {
	const log: any = {};
	await prepare(page, { width: 1440, height: 900 });
	const panel = await open(page, server.baseURL, N('p', 'Notify', 'pack.telegram', 0, {}));
	await panel.getByTestId('credential-create-here').click({ timeout: 5000 });
	const dialog = page.getByRole('dialog');
	await expect(dialog).toBeVisible();
	await page.waitForTimeout(300);
	await shot(page, 'inter/cred-from-node');
	log.focus = await page.evaluate(() => document.activeElement?.id);
	log.tab = await tabOrder(page, 12);
	await page.keyboard.press('Escape');
	await page.waitForTimeout(300);
	log.back = await page.evaluate(() => document.activeElement?.textContent?.trim().slice(0, 60) ?? document.activeElement?.nodeName);
	write('hand/cred-from-node', log);
});

test('large workflow feel', async ({ page, server }) => {
	const log: any = {};
	await prepare(page, { width: 1440, height: 900 });
	const nodes = Array.from({ length: 150 }, (_, i) => ({ ...N(`n${i}`, `Step ${i}`, i % 3 === 0 ? 'kilasflow.httpRequest' : i % 3 === 1 ? 'kilasflow.set' : 'kilasflow.if', 0, i % 3 === 0 ? { url: 'https://example.com/{{x}}' } : {}), position: { x: (i % 15) * 240, y: Math.floor(i / 15) * 160 } }));
	const workflow = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'Big', settings: {}, nodes, connections: nodes.slice(1).filter((_, i) => i % 3 !== 2).map((n, i) => link(nodes[i].id, n.id)).slice(0, 0) });
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(node(page, 'n63')).toBeVisible();
	await settle(page);
	await perf(page);
	log.select = await frames(page, async () => {
		await node(page, 'n63').click({ position: { x: 6, y: 6 } });
		await expect(page.getByRole('region', { name: 'Step 63 properties' })).toBeVisible();
		await page.waitForTimeout(300);
	});
	log.selectPerf = await perf(page);
	const url = page.getByRole('region', { name: 'Step 63 properties' }).getByRole('textbox', { name: 'URL', exact: true });
	await url.click();
	log.type = await frames(page, async () => {
		await page.keyboard.type('/orders?status=paid&page=1', { delay: 25 });
	});
	log.typePerf = await perf(page);
	log.next = await frames(page, async () => {
		for (const id of ['n64', 'n65', 'n66', 'n67', 'n48']) await node(page, id).click({ position: { x: 6, y: 6 } });
	});
	log.nextPerf = await perf(page);
	write('hand/large', log);
});
