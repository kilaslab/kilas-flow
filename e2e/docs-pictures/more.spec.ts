import { readFileSync } from 'node:fs';

import { APP, canvas, expect, expr, field, fit, flow, node, panel, shoot, snug, test, tile, wire } from './kit';

// The other guides: templates, endpoints, forms, questions, keys for an agent.

const template = (file: string) => {
	const document = JSON.parse(readFileSync(new URL(`../../examples/templates/${file}.json`, import.meta.url), 'utf-8'));
	return document.workflow ?? document;
};
const ids = (document: { nodes: { id: string }[] }) => document.nodes.map((one) => one.id);

test('a template on the canvas', async ({ app, page }) => {
	const document = template('lead-form-to-sheets-email-telegram');
	await page.setViewportSize({ width: 1040, height: 800 });
	await app.open(document);
	await fit(page, 1);
	await shoot(page, 'template-canvas', { of: ids(document).map((id) => tile(page, id)), pad: 24 });
});

test('vector store', async ({ app, page }) => {
	const { nodes, connections } = template('chatbot-from-your-documents');
	await page.setViewportSize({ width: 1240, height: 620 });
	for (const [name, root] of [['vector-fill', 'Upload document'], ['vector-search', 'Customer chat']]) {
		const part = new Set([nodes.find((one: { name: string }) => one.name === root).id]);
		for (let size = 0; size < part.size; ) {
			size = part.size;
			for (const { source, target } of connections) if (part.has(source.nodeId) || part.has(target.nodeId)) part.add(source.nodeId).add(target.nodeId);
		}
		const has = (id: string) => part.has(id);
		await app.open(flow('Chatbot', nodes.filter((one: { id: string }) => has(one.id)), connections.filter((one: { source: { nodeId: string } }) => has(one.source.nodeId))));
		await fit(page, 1);
		await shoot(page, name!, { of: [...part].map((id) => tile(page, id as string)), pad: 24 });
	}
});

test('api endpoint', async ({ app, page }) => {
	const endpoint = node('call', 'API Endpoint', 'apiEndpoint', 0, 0, { method: 'GET', version: 'v1', path: '/hello/:name', responseMode: 'responseNode', authentication: 'none' });
	const answer = node('answer', 'Respond to Webhook', 'respondToWebhook', 260, 0, { respondWith: 'json', responseBodyJSON: expr("{{ { greeting: 'Hello ' + $json.params.name } }}") });
	const { id } = await app.create(flow('Hello', [endpoint, answer], [wire('call', 'answer')]));
	await app.api('POST', `/workflows/${id}/activate`);
	const { baseUrl } = await app.api('GET', '/endpoints');
	for (const name of ['Ada', 'Budi', 'Sari']) expect((await page.request.get(`${APP}${baseUrl}/v1/hello/${name}`)).ok()).toBe(true);
	await page.route(`${APP}/**`, async (route) => {
		if (!route.request().url().includes('/api/v1/')) return route.fallback();
		if ((route.request().headers().accept ?? '').includes('event-stream')) return route.fallback();
		const response = await route.fetch();
		await route.fulfill({ response, body: (await response.text()).replaceAll(baseUrl, '/endpoints/k7m2q9x4tb') });
	});
	await page.setViewportSize({ width: 1040, height: 760 });
	await app.edit(id);
	await tile(page, 'call').click();
	await shoot(page, 'node-api-endpoint', { of: await snug(panel(page), { until: field(page, 'path') }), pad: 0, marks: [panel(page).getByRole('button', { name: /^Copy/ }).first(), field(page, 'method'), field(page, 'path')] });
	await page.goto(`${APP}/apis`);
	await expect(page.getByTestId('api-routes')).toContainText('/v1/hello/:name');
	await shoot(page, 'apis', { of: { x: 0, y: 0, width: 1040, height: 620 }, pad: 0, marks: [page.getByRole('link', { name: 'API', exact: true }).first()] });
});

test('form', async ({ app, page }) => {
	const id = await app.open(
		flow('Contact form', [
			node('form', 'Contact form', 'formTrigger', 0, 0, {
				formTitle: 'Contact us',
				formDescription: 'We answer within one working day.',
				path: 'contact',
				formFields: {
					values: [
						{ fieldLabel: 'Name', fieldType: 'text', requiredField: true },
						{ fieldLabel: 'Email', fieldType: 'email', requiredField: true },
						{ fieldLabel: 'Request', fieldType: 'textarea', requiredField: true, placeholder: 'Tell us briefly' }
					]
				}
			})
		])
	);
	await app.api('POST', `/workflows/${id}/activate`);
	const [{ url }] = await (await page.request.get(`${APP}/api/v1/workflows/${id}/webhooks`)).json();
	await page.setViewportSize({ width: 720, height: 700 });
	await page.emulateMedia({ colorScheme: test.info().project.name as 'light' | 'dark' });
	await page.goto(`${APP}${url}`);
	await page.getByLabel(/Name/).fill('Sari');
	await page.getByLabel(/Email/).fill('sari@example.com');
	await shoot(page, 'form-page', { of: page.locator('form'), pad: { top: 110, left: 32, right: 32, bottom: 24 } });
});

const QUESTION = {
	formTitle: 'Order A-7 needs a yes',
	formDescription: 'Ada ordered for 1800. Go ahead?',
	formFields: {
		values: [
			{ fieldLabel: 'Decision', fieldType: 'radio', requiredField: true, fieldOptions: { values: [{ option: 'Approve' }, { option: 'Reject' }] } },
			{ fieldLabel: 'Reason', fieldType: 'textarea' }
		]
	}
};

test('ask a person', async ({ app, page }) => {
	await page.setViewportSize({ width: 1200, height: 900 });
	const { id: mail } = await app.credential('Shop mail', 'smtp', { host: 'mail.kopikilas.example', port: '465', user: 'hello@kopikilas.example', password: 'sample' });
	await app.open(
		flow(
			'Approve large orders',
			[
				node('hook', 'Webhook', 'webhook', 0, 0, { path: 'orders', httpMethod: 'POST' }),
				node(
					'ask',
					'Ask the manager',
					'emailSend',
					240,
					0,
					{
						operation: 'sendAndWait',
						fromEmail: 'hello@kopikilas.example',
						toEmail: 'manager@kopikilas.example',
						subject: expr('Order {{ $json.body.id }} needs a yes'),
						message: expr('{{ $json.body.customer }} ordered for {{ $json.body.total }}. Go ahead?'),
						responseType: 'customForm',
						formFields: QUESTION.formFields
					},
					{ credentials: { smtp: mail } }
				)
			],
			[wire('hook', 'ask')]
		)
	);
	await tile(page, 'ask').click();
	await shoot(page, 'ask-settings', { of: await snug(panel(page)), pad: 0, marks: [field(page, 'operation'), field(page, 'responseType')] });
	const { id } = await app.create(flow('Approve large orders', [node('start', 'Manual Trigger', 'manual', 0, 0), node('ask', 'Ask the manager', 'wait', 240, 0, { resume: 'form', ...QUESTION })], [wire('start', 'ask')]));
	const run = await app.run(id, ['waiting']);
	await page.setViewportSize({ width: 820, height: 760 });
	await page.goto(`${APP}/executions/${run}`);
	const link = page.getByTestId('waiting-question').getByRole('link', { name: 'Review' });
	await shoot(page, 'ask-waiting', { of: page.getByTestId('waiting-question'), pad: 16, marks: [link] });
	const [answer] = await Promise.all([page.waitForEvent('popup'), link.click()]);
	await answer.setViewportSize({ width: 720, height: 700 });
	await answer.emulateMedia({ colorScheme: test.info().project.name as 'light' | 'dark' });
	await shoot(answer, 'ask-page', { of: answer.locator('form'), pad: { top: 110, left: 32, right: 32, bottom: 24 } });
});

test.describe('a server with an owner', () => {
	test.use({ serverOptions: { signIn: 'auto' } });
	test('a key for an agent', async ({ app, page }) => {
		await page.setViewportSize({ width: 1040, height: 860 });
		await page.goto(`${APP}/settings`);
		const connect = page.getByRole('button', { name: 'Connect an AI agent' });
		await connect.scrollIntoViewIfNeeded();
		await connect.click();
		const dialog = page.getByRole('dialog');
		await shoot(page, 'agent-key', { of: dialog, pad: 0, marks: [dialog.getByRole('button', { name: 'Create key' })] });
		void app;
	});
});

test('transaction', async ({ app, page }) => {
	const query = (id: string, name: string, x: number, y: number, text: string) => node(id, name, 'postgres', x, y, { operation: 'executeQuery', query: text }, { typeVersion: 2 });
	const exists = { combinator: 'and', conditions: [{ leftValue: expr('{{ $json.id }}'), operator: { type: 'number', operation: 'exists' }, rightValue: '' }] };
	await page.setViewportSize({ width: 1240, height: 640 });
	await app.open(
		flow(
			'Take an order',
			[
				node('api', 'API Endpoint', 'apiEndpoint', 0, 0, { method: 'POST', version: 'v1', path: '/orders', responseMode: 'responseNode', authentication: 'none' }),
				node('tx', 'Database Transaction', 'databaseTransaction', 240, 0, { database: 'postgres' }, { settings: { onError: 'continueErrorOutput' } }),
				query('take', 'Take from stock', 480, 220, 'UPDATE products SET stock = stock - 1 WHERE id = $1 AND stock > 0 RETURNING id'),
				node('left', 'Any left?', 'if', 700, 220, { conditions: exists }),
				query('write', 'Write the order', 940, 140, 'INSERT INTO orders (product_id, email) VALUES ($1, $2) RETURNING id'),
				node('stop', 'Sold out', 'stopAndError', 940, 320, { errorMessage: 'sold out' }),
				node('yes', 'Respond with 201', 'respondToWebhook', 520, -60, { respondWith: 'json', responseCode: 201 }),
				node('no', 'Respond with 409', 'respondToWebhook', 760, 20, { respondWith: 'json', responseCode: 409 })
			],
			[wire('api', 'tx'), wire('tx', 'take', 'loop'), wire('take', 'left'), wire('left', 'write', 'true'), wire('left', 'stop', 'false'), wire('write', 'tx'), wire('tx', 'yes', 'done'), wire('tx', 'no', 'error', 'main')]
		)
	);
	await fit(page, 1);
	await shoot(page, 'transaction-canvas', { of: ['api', 'tx', 'take', 'left', 'write', 'stop', 'yes', 'no'].map((id) => tile(page, id)), pad: 30 });
	void canvas;
});

test('chat widget', async ({ app, page, shop }) => {
	const site = shop.url;
	const { id } = await app.create(
		flow('Website chat', [
			node('chat', 'When chat message received', 'chatTrigger', 0, 0, { public: true, mode: 'webhook', options: { allowedOrigins: site } }),
			node('answer', 'Answer', 'set', 240, 0, { include: 'none', assignments: { assignments: [{ id: 'a', name: 'output', type: 'string', value: 'Yes, every day before noon.' }] } })
		], [wire('chat', 'answer')])
	);
	await app.api('POST', `/workflows/${id}/activate`);
	const [{ url }] = await (await page.request.get(`${APP}/api/v1/workflows/${id}/webhooks`)).json();
	const dark = test.info().project.name === 'dark';
	shop.page = `<!doctype html><meta name="color-scheme" content="${dark ? 'dark' : 'light'}"><title>Kopi Kilas</title>
<style>body{margin:0;padding:56px 48px;font:17px/1.6 system-ui,sans-serif;background:${dark ? '#17130f' : '#f6efe6'};color:${dark ? '#f1e7da' : '#3a2a1d'}}h1{font-size:44px;line-height:1.1;margin:0 0 12px;max-width:9em}p{max-width:22em;margin:0}</style>
<h1>Coffee from Toraja, roasted on Tuesdays</h1><p>Order before noon and it leaves the same day.</p>
<script type="module" src="${APP}/chat-widget/v1/element.js"></script>
<kilasflow-chat webhook-url="${APP}${url}" title="Support" subtitle="We usually answer within a minute."></kilasflow-chat>`;
	await page.setViewportSize({ width: 960, height: 640 });
	await page.emulateMedia({ colorScheme: dark ? 'dark' : 'light' });
	await page.goto(`${site}/site`);
	await page.getByRole('button', { name: /chat/i }).first().click();
	await page.locator('textarea.kf-input').fill('Do you deliver to Ubud?');
	await page.getByRole('button', { name: 'Send message' }).click();
	await expect(page.getByText('Yes, every day before noon.')).toBeVisible({ timeout: 20_000 });
	await shoot(page, 'chat-widget');
});
