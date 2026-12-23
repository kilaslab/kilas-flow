import { startPageHost, publishChat, agentChatDocument, echoChatDocument, widgetHostPage, startScriptedModel } from '../helpers/chat';
import { reviewedAgentDocument, startReviewedAgentStub } from '../helpers/reviewed-agent';
import { createWorkflow, runWorkflow } from '../helpers/seed';
import { publishOrdersApi } from '../fixtures/api-endpoints';
import { startServer } from '../helpers/server';
import { Book, who } from './a11y';
import { api, doc, FIELDS, form, link, node, publish, waiting } from './hosted';
import { settle, test, type Look } from './lib';
const LOOKS: [string, Look][] = [['dark', {}], ['light', { theme: 'light' }], ['light390id', { width: 390, height: 844, theme: 'light', locale: 'id' }]];
for (const [look, o] of LOOKS) {
	test(`form and approve ${look}`, async ({ page, server }) => {
		const U = server.baseURL;
		const b = await Book.start(page, `pub-${look}`, o);
		await page.emulateMedia({ colorScheme: o.theme ?? 'dark' });
		if (o.locale) await page.setExtraHTTPHeaders({ 'accept-language': 'id' });
		const { url } = await publish(U, form('Project request', { formDescription: 'Tell us about the work.', formFields: { values: FIELDS } }, [node('p', 'Page', 'kilasflow.form', 240, { operation: 'page', formFields: { values: [{ fieldLabel: 'Colour', fieldType: 'dropdown', requiredField: true, fieldOptions: { values: [{ option: 'Red' }] } }] } }), node('e', 'End', 'kilasflow.form', 480, { operation: 'completion', completionTitle: 'All set', completionMessage: 'Thanks' })], [link('1', 'form', 'p'), link('2', 'p', 'e')]), 'form');
		await b.step('form', async () => { await page.goto(url); });
		await b.tree('form'); await b.small('form'); if (look !== 'dark') await b.stress('form');
		await b.step('form-invalid', async () => { await page.getByRole('button').last().click(); await page.waitForTimeout(300); return { focus: await who(page), html: await page.locator('form').innerHTML().then((h) => h.slice(0, 1500)) }; });
		await b.step('form-noday', async () => { await page.getByLabel('Full name').fill('Ayu'); await page.getByLabel(/^Email/).first().fill('a@example.com'); await page.getByLabel(/^City/).selectOption('Bandung'); await page.getByLabel('WhatsApp').check(); await page.getByRole('button').last().click(); await page.waitForTimeout(600); return { focus: await who(page), inv: await page.locator('[aria-invalid]').evaluateAll((l) => l.map((e) => e.outerHTML.slice(0, 200))), alert: await page.locator('[role=alert]').allTextContents() }; });
		await b.step('form-page2', async () => { await page.getByLabel('Monday').check(); await page.getByRole('button').last().click(); await page.getByLabel(/^Colour/).waitFor(); });
		await b.step('form-done', async () => { await page.getByLabel(/^Colour/).selectOption('Red'); await page.getByRole('button').last().click(); await page.waitForTimeout(1200); return who(page); });
		await b.step('form-gone', async () => { await page.goto(`${U}/webhook/0123456789abcdef0123456789abcdef`); });
		const made = await api(U, 'POST', '/workflows', doc('Leave request', [node('m', 'Manual', 'kilasflow.manual', 0), node('w', 'Manager approves', 'kilasflow.wait', 240, { resume: 'form' })], [link('1', 'm', 'w')]));
		await b.step('approve', async () => { const { approvalUrl } = await waiting(U, made.id); await page.goto(U + approvalUrl); await page.waitForTimeout(700); });
		await b.tree('approve');
		await b.step('approve-done', async () => { await page.getByRole('button').first().click(); await page.waitForTimeout(900); return who(page); });
		await b.step('approve-wrong', async () => { await page.goto(`${U}/approve/nope`); await page.waitForTimeout(700); });
		await b.step('hosted-404', async () => { await page.goto(`${U}/form-waiting/nope`); });
	});
	test(`chat ${look}`, async ({ page }) => {
		const model = await startScriptedModel(); const kf = await startServer({ stubEndpoint: model.endpoint }); const host = await startPageHost();
		const b = await Book.start(page, `chat-${look}`, o);
		await page.emulateMedia({ colorScheme: o.theme ?? 'dark' });
		model.script = () => ['## Status\n\nOrder **#1** [tracking](https://t.example/1)\n\n1. a\n2. b\n\n', '| Item | Qty |\n|---|---|\n| Kopi | 2 |\n\n```json\n{"a":1}\n```\n'];
		const opts = { title: 'Warung Sari', subtitle: 'We answer fast.', responseMode: 'streaming', loadPreviousSession: 'memory', allowFileUploads: true } as any;
		const chat = await publishChat(kf.baseURL, agentChatDocument('Warung Sari', { initialMessages: 'Halo!', options: { ...opts, showWelcomeScreen: true } }, { baseURL: model.baseURL, stream: true }, { memory: true }));
		await b.step('welcome', async () => { await page.goto(chat.url); await page.waitForTimeout(400); });
		await b.step('open', async () => { await page.locator('button').first().click(); await page.waitForTimeout(300); return who(page); });
		await b.step('reply', async () => { await page.locator('textarea.kf-input').fill('Where?'); await page.keyboard.press('Enter'); await page.waitForTimeout(1500); return { focus: await who(page), log: await page.locator('.kf-messages').evaluate((e) => e.outerHTML.slice(0, 700)) }; });
		await b.tree('reply'); await b.small('reply'); await b.stress('reply');
		await b.step('error', async () => { await page.route(chat.url, (r) => (r.request().method() === 'POST' ? r.fulfill({ status: 500, body: '{}' }) : r.continue())); await page.locator('textarea.kf-input').fill('x'); await page.keyboard.press('Enter'); await page.waitForTimeout(500); return page.locator('[role=alert],[role=status],[aria-live]').evaluateAll((l) => l.map((e) => e.outerHTML.slice(0, 160))); });
		await page.unroute(chat.url);
		const widget = await publishChat(kf.baseURL, echoChatDocument('Widget', { mode: 'webhook', options: { allowedOrigins: '*' } } as any)).catch((e) => { b.out.fails.widgetPublish = String(e); return null; });
		const page2 = host.serve('/w', widgetHostPage({ instance: kf.baseURL, chat: { webhookUrl: widget?.url ?? chat.url, mode: 'window' } }));
		await b.step('widget-closed', async () => { await page.goto(page2); await page.waitForTimeout(800); return page.evaluate(() => [...document.querySelectorAll('*')].filter((e) => e.shadowRoot || e.tagName === 'IFRAME').map((e) => e.outerHTML.slice(0, 200))); });
		await b.step('widget-open', async () => { await page.locator('button').last().click(); await page.waitForTimeout(500); return who(page); });
		await b.tree('widget-open'); 
		await b.note('widget-esc', async () => { await page.keyboard.press('Escape'); await page.waitForTimeout(300); return who(page); });
		await kf.close(); await model.close(); await host.close();
	});
	test(`embed ${look}`, async ({ page }) => {
		const host = await startPageHost(); const s = await startServer({ allowedOrigin: host.origin });
		const b = await Book.start(page, `embed-${look}`, o);
		const made = await api(s.baseURL, 'POST', '/workflows', doc('Order check', [node('m', 'Manual Trigger', 'kilasflow.manual', 0), node('s', 'Prepare', 'kilasflow.set', 240, { assignments: { total: '1' } })], [link('1', 'm', 's')]));
		const run = await runWorkflow(s.baseURL, made.id);
		const table = await api(s.baseURL, 'POST', '/datastores', { name: 'Orders', columns: [] }); await api(s.baseURL, 'POST', `/datastores/${table.id}/columns`, { name: 'customer', type: 'string' }); await api(s.baseURL, 'POST', `/datastores/${table.id}/rows`, { values: { customer: 'Sari' } });
		const open = async (path: string, body: any) => { const t = await api(s.baseURL, 'POST', '/embed-sessions', { ...body, origin: host.origin }); const html = `<!doctype html><html lang="en"><title>Host</title><iframe id="f" title="Workflow" style="width:100%;height:95vh"></iframe><script>const f=document.getElementById('f');addEventListener('message',e=>{if(e.data?.type==='kilasflow:embed-ready')f.contentWindow.postMessage({type:'kilasflow:embed-session',...${JSON.stringify({ token: t.token, ...body, scopes: t.scopes, locale: o.locale ?? 'en', branding: { name: 'Ops', theme: o.theme ?? 'dark' }, expiresAt: t.expiresAt })}},'${s.baseURL}')});f.src='${s.baseURL}${path}'</script></html>`; await page.goto(host.serve(`/e${Math.random()}`, html)); await page.waitForTimeout(2500); return page.frames().find((f) => f.url().includes('/embed/'))!; };
		const scopes = ['workflow:write', 'workflow:run', 'workflow:publish', 'workflow:activate'];
		await b.note('editor', async () => { const f = await open(`/embed/${made.id}`, { workflowId: made.id, scopes }); await b.scan('editor', f); await f.locator('.svelte-flow__node[data-id="s"]').click(); await page.waitForTimeout(500); await b.scan('editor-panel', f); });
		await b.note('runs', async () => { const f = await open(`/embed/${made.id}/executions`, { workflowId: made.id, scopes }); await b.scan('runs', f); await f.locator('main button, main a, li button').first().click(); await page.waitForTimeout(500); await b.scan('run', f); });
		await b.note('table', async () => { const f = await open(`/embed/datastores/${table.id}`, { datastoreId: table.id, scopes: ['datastore:read', 'datastore:write'] }); await b.scan('table', f); });
		void run; await s.close(); await host.close();
	});
	test(`review and api docs ${look}`, async ({ page }) => {
		const stub = await startReviewedAgentStub(); const s = await startServer({ stubEndpoint: `127.0.0.1:${stub.port}` });
		const b = await Book.start(page, `review-${look}`, o);
		await page.emulateMedia({ colorScheme: o.theme ?? 'dark' });
		const w = await createWorkflow(s.baseURL, reviewedAgentDocument('Refund assistant', stub.port));
		const id = await runWorkflow(s.baseURL, w.id);
		await b.step('waiting-run', async () => { await page.goto(`${s.baseURL}/executions/${id}`); await page.getByTestId('waiting-question').waitFor(); });
		await b.step('review', async () => { const href = await page.getByTestId('waiting-question').getByRole('link').first().getAttribute('href'); await page.goto(new URL(href!, s.baseURL).href); await page.waitForTimeout(500); });
		await b.tree('review'); await b.small('review');
		await b.step('review-done', async () => { await page.getByRole('button').first().click(); await page.waitForTimeout(800); return who(page); });
		await s.close(); await stub.close();
		if (look !== 'light390id') { const p = await publishOrdersApi({ publicDocs: true }); await b.step('apidocs', async () => { await page.goto(`${p.server.baseURL}${p.baseUrl}/docs`); await page.getByText('Place an order').first().waitFor(); await page.waitForTimeout(800); }); await p.server.close(); }
	});
}
void settle;
