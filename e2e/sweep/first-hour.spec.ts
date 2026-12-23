import { createWorkflow } from '../helpers/seed';
import { apiJson } from '../fixtures/datastore';
import { canvas, chain, doc, focus, frames, main, node, Notes, open, perf, prepare, settle, test, tile } from './canvas-lib';
import { tabOrder } from './lib';

const wait = (page: any, ms = 400) => page.waitForTimeout(ms);
const pick = async (page: any, text: string) => { await wait(page); await page.keyboard.type(text); await wait(page); await page.keyboard.press('Enter'); await wait(page, 500); };
const real = async (locator: any) => { const t = Date.now(); await locator.click({ timeout: 3000 }); return Date.now() - t; };

for (const width of [1440, 1280]) {
	test(`J04 agent slots ${width}`, async ({ page, server }) => {
		const n = new Notes(page, `j04-${width}`);
		const w = await createWorkflow(server.baseURL, doc('Shop helper', [node('chat', 'When chat message received', 'chatTrigger', 0, 0)]));
		const errors = await open(page, server, w.id, { width, height: width === 1280 ? 800 : 900 });
		await n.step('agent', async () => { await page.locator('[data-add-step]').first().click(); await pick(page, 'ai agent'); });
		await n.shot('agent', true);
		await n.step('model', async () => { await real(page.getByRole('button', { name: /Add a Chat Model/i })); await wait(page); await n.shot('picker-model'); await pick(page, 'chat model'); });
		await n.shot('model', true);
		await n.step('memory click', async () => { const ms = await real(page.getByRole('button', { name: /Add a Memory/i })); await pick(page, 'simple memory'); return ms; });
		await n.shot('memory', true);
		await n.step('tools click', async () => { const ms = await real(page.getByRole('button', { name: /Add a Tool/i })); await pick(page, 'calculator'); return ms; });
		await n.shot('tools', true);
		n.save(errors);
	});
}

test('J09 faults', async ({ page, server }) => {
	const n = new Notes(page, 'j09');
	for (const locale of ['en', 'id'] as const) {
		const w = await createWorkflow(server.baseURL, doc('Contact form', [node('form', 'Contact form', 'formTrigger', 0, 0, { path: 'contact', formTitle: 'Contact us', formFields: { values: [{ fieldLabel: 'Email', fieldType: 'email', requiredField: true }] } }), node('call', 'Call CRM', 'httpRequest', 280, 0), node('table', 'Save lead', 'dataTable', 560, 0)], [main('a', 'form', 'call'), main('b', 'call', 'table')]));
		const page2 = locale === 'en' ? page : await page.context().newPage();
		const errors = await open(page2, server, w.id, { locale });
		const nn = new Notes(page2, `j09/${locale}`);
		await nn.step('activate', async () => { await page2.getByTestId('editor-active-switch').click(); await wait(page2, 900); await nn.shot('activated', true); return (await page2.locator('[role=alert], [data-testid=run-issues-toast], [data-testid=canvas-problems]').allInnerTexts()); });
		await nn.step('run step', async () => { await tile(page2, 'call').click(); await page2.locator('[data-run-step="call"]').click(); await wait(page2, 900); await nn.shot('run-step', true); return { focus: await focus(page2) }; });
		nn.save(errors);
	}
});

test('J06 form test and webhook', async ({ page, server }) => {
	const n = new Notes(page, 'j06');
	const w = await createWorkflow(server.baseURL, doc('Contact form', [node('form', 'Contact form', 'formTrigger', 0, 0, { path: 'contact', formTitle: 'Contact us', formFields: { values: [{ fieldLabel: 'Full name', fieldType: 'text', placeholder: 'Rina', requiredField: true }, { fieldLabel: 'Email', fieldType: 'email', requiredField: true }, { fieldLabel: 'Topic', fieldType: 'dropdown', fieldOptions: { values: [{ option: 'Price' }, { option: 'Help' }] } }, { fieldLabel: 'When', fieldType: 'date' }, { fieldLabel: 'Seats', fieldType: 'number' }, { fieldLabel: 'Message', fieldType: 'textarea' }] } }), node('set', 'Greet', 'set', 280, 0, { assignments: { hi: { mode: 'expression', value: '{{ $json["Full name"] }}' } } })], [main('a', 'form', 'set')]));
	const errors = await open(page, server, w.id);
	await n.step('execute', async () => { await page.getByTestId('canvas-execute').click(); await wait(page); await n.shot('dialog', true); return focus(page); });
	await n.step('run', async () => { await page.getByTestId('sample-input-run').click(); await wait(page, 1500); await n.shot('ran', true); return { focus: await focus(page), run: (await apiJson(server.baseURL, 'GET', `/executions?workflowId=${w.id}`)) }; });
	const id = await page.context().newPage();
	await open(id, server, w.id, { locale: 'id', theme: 'light', width: 390, height: 844 });
	const nn = new Notes(id, 'j06/phone-id');
	await nn.step('execute', async () => { await id.getByTestId('canvas-execute').click(); await wait(id); await nn.shot('dialog', true); });
	nn.save();
	n.save(errors);
});

test('J11 J12 keyboard only', async ({ page, server }) => {
	const n = new Notes(page, 'keyboard');
	const w = await createWorkflow(server.baseURL, doc('By keyboard', []));
	const errors = await open(page, server, w.id);
	await n.step('tab on empty', async () => { await page.keyboard.press('Tab'); await wait(page); await n.shot('empty-tab', true); return { focus: await focus(page), title: await page.locator('#node-picker-title').innerText() }; });
	await n.step('escape', async () => { await page.keyboard.press('Escape'); await wait(page); return focus(page); });
	await n.step('chat trigger', async () => { await page.keyboard.press('Tab'); await pick(page, 'chat'); return { focus: await focus(page), nodes: await page.locator('.svelte-flow__node').allInnerTexts() }; });
	await n.step('agent', async () => { await page.keyboard.press('n'); await pick(page, 'ai agent'); await n.shot('agent'); return focus(page); });
	await n.step('tabs from new agent', async () => tabOrder(page, 12));
	await n.step('slot by enter', async () => { const b = page.getByRole('button', { name: /Add a Chat Model/i }); await b.focus(); await page.keyboard.press('Enter'); await wait(page, 700); await n.shot('slot-picker', true); return focus(page); });
	await n.step('escape from slot', async () => { await page.keyboard.press('Escape'); await wait(page); return { focus: await focus(page), open: await page.getByTestId('node-picker').count() }; });
	await n.step('slot by enter 2', async () => { await page.getByRole('button', { name: /Add a Chat Model/i }).focus(); await page.keyboard.press('Enter'); await pick(page, 'chat model'); return focus(page); });
	await n.step('tabs from the model', async () => tabOrder(page, 16));
	n.save(errors);
});

test('J21 J25 J26 phone', async ({ page, server }) => {
	const n = new Notes(page, 'misc');
	const w = await createWorkflow(server.baseURL, doc('Orders', [node('manual', 'Manual Trigger', 'manual', 0, 0), node('bad', 'Call CRM', 'httpRequest', 280, 0, { url: 'http://127.0.0.1:9/' })], [main('a', 'manual', 'bad')]));
	const errors = await open(page, server, w.id);
	await n.step('dirty and run', async () => { await tile(page, 'bad').click(); await page.keyboard.press('d'); await page.keyboard.press('d'); await page.keyboard.press('Control+d'); await wait(page); await page.getByTestId('canvas-execute').click(); await wait(page, 3500); await n.shot('failed', true); });
	await n.step('view execution', async () => { const before = page.context().pages().length; await page.getByText('View execution').click(); await wait(page, 900); await n.shot('view-execution', true); return { tabs: page.context().pages().length - before, leaveDialog: await page.getByTestId('unsaved-leave-dialog').count() }; });
	n.save(errors);
	const c = await createWorkflow(server.baseURL, doc('Chat flow with a rather long name', [node('chat', 'When chat message received', 'chatTrigger', 0, 0), node('set', 'Reply', 'set', 280, 0, { assignments: { output: 'hi' } })], [main('a', 'chat', 'set')]));
	const p2 = await page.context().newPage(); await open(p2, server, c.id);
	const nn = new Notes(p2, 'misc/toast');
	await nn.step('save', async () => { await tile(p2, 'set').click(); await p2.keyboard.press('Control+d'); await p2.keyboard.press('Control+s'); await wait(p2, 700); await nn.shot('toast', true); await p2.getByTestId('workflow-chat-button').click({ timeout: 1500 }); });
	nn.save();
	for (const [name, look] of [['phone', { width: 390, height: 844 }], ['phone-id', { width: 390, height: 844, locale: 'id', theme: 'light' }]] as const) {
		const p = await page.context().newPage(); await open(p, server, c.id, look as any);
		const m = new Notes(p, `misc/${name}`);
		await m.shot('toolbar', true);
		await m.step('header', () => p.evaluate(() => { const h = document.querySelector('[data-workflow-editor] header')!; return { scroll: h.scrollWidth, client: h.clientWidth, controls: Array.from(h.querySelectorAll('button,a')).map((e) => { const b = e.getBoundingClientRect(); return `${(e.getAttribute('aria-label') ?? e.textContent ?? '').trim().slice(0, 30)} ${Math.round(b.left)}-${Math.round(b.right)}`; }) }; }));
		await m.step('panel', async () => { await tile(p, 'set').click(); await wait(p); await m.shot('panel', true); });
		m.save();
	}
});

test('J26 wide node and run focus', async ({ page, server, slow }) => {
	const n = new Notes(page, 'wide');
	const w = await createWorkflow(server.baseURL, doc('Wide', [node('manual', 'Manual Trigger', 'manual', 0, 0), node('sw', 'Route by plan', 'switch', 280, 0, {}), node('agent', 'Agent', 'agent', 560, 200)], [main('a', 'manual', 'sw')]));
	const errors = await open(page, server, w.id);
	await n.step('after agent', async () => { await tile(page, 'agent').locator('[data-add-step]').click(); await pick(page, 'no op'); await tile(page, 'agent').click(); await page.keyboard.press('Tab'); await pick(page, 'no op'); await n.shot('after-agent', true); return page.evaluate(() => Array.from(document.querySelectorAll('.svelte-flow__node')).map((e) => { const b = e.getBoundingClientRect(); return [e.getAttribute('data-id'), Math.round(b.x), Math.round(b.y), Math.round(b.width), Math.round(b.height)]; })); });
	await n.step('run step focus', async () => { await tile(page, 'manual').click(); await page.locator('[data-run-step="manual"]').click(); await wait(page, 60); const during = await focus(page); await wait(page, 1500); return { during, after: await focus(page) }; });
	n.save(errors);
});

test('speed 300', async ({ page, server }) => {
	const n = new Notes(page, 'speed');
	const w = await createWorkflow(server.baseURL, chain('Big', 300));
	const errors = await open(page, server, w.id);
	await wait(page, 1000);
	for (let i = 0; i < 2; i += 1) {
		await perf(page);
		await n.step(`tidy ${i}`, async () => ({ ...(await frames(page, async () => { await page.getByTestId('tidy-up').click(); await wait(page, 900); })), long: (await perf(page)).long }));
		await n.step(`undo ${i}`, async () => ({ ...(await frames(page, async () => { await page.keyboard.press('Control+z'); await wait(page, 600); })), long: (await perf(page)).long }));
		await n.step(`disable ${i}`, async () => { await page.keyboard.press('Escape'); await canvas(page).locator('.svelte-flow__node').first().click(); await wait(page, 600); const f = await frames(page, async () => { await page.keyboard.press('d'); await wait(page, 500); }); await page.keyboard.press('Control+z'); await wait(page, 500); return f; });
		await n.step(`undo delete ${i}`, async () => { await page.keyboard.press('Control+a'); await wait(page, 500); await page.keyboard.press('Delete'); await wait(page, 800); const f = await frames(page, async () => { await page.keyboard.press('Control+z'); await wait(page, 900); }); return f; });
	}
	n.save(errors);
});

test('export and import', async ({ page, server }) => {
	const n8n = { name: 'Leads from the site', nodes: [{ id: '1', name: 'Webhook', type: 'n8n-nodes-base.webhook', typeVersion: 2, position: [0, 0], parameters: { path: 'leads' } }, { id: '2', name: 'Slack it', type: 'n8n-nodes-base.slack', typeVersion: 2.2, position: [220, 0], parameters: { text: 'hi' }, credentials: { slackApi: { id: '9', name: 'My Slack' } } }, { id: '3', name: 'Unknown thing', type: 'n8n-nodes-base.somethingNew', typeVersion: 1, position: [440, 0], parameters: {} }], connections: { Webhook: { main: [[{ node: 'Slack it', type: 'main', index: 0 }]] }, 'Slack it': { main: [[{ node: 'Unknown thing', type: 'main', index: 0 }]] } } };
	for (const [name, look] of [['en', { width: 1440, height: 900 }], ['id-light', { width: 1280, height: 800, locale: 'id', theme: 'light' }], ['phone', { width: 390, height: 844 }]] as const) {
		const p = await page.context().newPage();
		const errors = await prepare(p, look as any);
		const n = new Notes(p, `dialogs/${name}`);
		await p.goto(`${server.baseURL}/app/workflows`); await settle(p);
		await n.step('open import', async () => { await p.getByRole('button', { name: /Import/i }).first().click(); await wait(p); await n.shot('import', true); return focus(p); });
		await n.step('empty', async () => { await p.locator('[role=dialog] form button[type=submit]').click(); await wait(p); await n.shot('import-empty'); });
		await n.step('bad json', async () => { await p.locator('#import-paste').fill('{"name": oops'); await p.locator('[role=dialog] form button[type=submit]').click(); await wait(p); await n.shot('import-bad'); });
		await n.step('import', async () => { await p.locator('#import-paste').fill(JSON.stringify(n8n, null, 1)); await wait(p, 900); await n.shot('import-filled', true); await p.locator('[role=dialog] form button[type=submit]').click(); await wait(p, 1200); await n.shot('import-report', true); return focus(p); });
		await n.step('to editor', async () => { await p.locator('[role=dialog] [data-slot=dialog-footer] button').last().click(); await p.waitForSelector('[data-testid="workflow-canvas"]'); await wait(p, 900); await n.shot('imported-editor', true); return focus(p); });
		await n.step('export', async () => { await p.getByRole('button', { name: /n8n/i }).filter({ visible: true }).last().click(); await wait(p, 900); await n.shot('export', true); return focus(p); });
		await n.step('escape export', async () => { await p.keyboard.press('Escape'); await wait(p); return focus(p); });
		n.save(errors);
	}
});

test('slow network create', async ({ page, server }) => {
	test.setTimeout(90_000);
	const errors = await prepare(page, { width: 1440, height: 900 });
	const n = new Notes(page, 'slow');
	const cdp = await page.context().newCDPSession(page);
	await cdp.send('Network.emulateNetworkConditions', { offline: false, latency: 400, downloadThroughput: 125_000, uploadThroughput: 125_000 });
	await page.goto(`${server.baseURL}/app/workflows`, { timeout: 60_000 });
	await page.getByRole('button', { name: /New workflow/ }).first().waitFor({ timeout: 40_000 });
	await wait(page, 3000);
	await page.getByRole('button', { name: /New workflow/ }).first().click(); await wait(page); await page.keyboard.type('Slow one'); await page.keyboard.press('Enter');
	const t = Date.now();
	const log: string[] = [];
	for (let i = 0; i < 40; i += 1) {
		await wait(page, 400);
		const state = await page.evaluate(() => `${location.pathname.slice(0, 20)} dialog=${document.querySelectorAll('[role=dialog]').length} skeleton=${document.querySelectorAll('.kf-skeleton').length} canvas=${document.querySelectorAll('[data-testid="workflow-canvas"]').length} list=${document.querySelectorAll('table').length} text=${(document.querySelector('[role=dialog]')?.textContent ?? '').trim().slice(-30)}`);
		log.push(`${Date.now() - t}ms ${state}`);
		if (i % 4 === 0) await n.shot(`t${String(Date.now() - t).padStart(5, '0')}`);
		if (state.includes('canvas=1')) break;
	}
	n.out.log = log;
	await n.shot('ready', true);
	n.save(errors);
});
