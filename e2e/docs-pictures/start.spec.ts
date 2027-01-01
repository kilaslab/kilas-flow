import { APP, expect, expr, field, fields, fit, flow, node, panel, shoot, snug, test, tile, wire } from './kit';

// start/install and start/first-workflow, in the order of their steps.

test.describe('a new server', () => {
	test.use({ serverOptions: { signIn: 'auto' } });

	test('owner account', { tag: '@new-server' }, async ({ app, page }) => {
		await page.goto(APP);
		await expect(page).toHaveURL(/\/setup/);
		await page.getByLabel('Email', { exact: true }).fill('you@example.com');
		await page.getByLabel('Password', { exact: true }).fill('correct horse battery');
		const create = page.getByRole('button', { name: 'Create account', exact: true });
		await shoot(page, 'owner-account', { of: [page.getByRole('heading', { level: 1 }), page.locator('form')], pad: 40, marks: [create] });
		void app;
	});

	test('new workflow', async ({ app, page }) => {
		await page.setViewportSize({ width: 1040, height: 640 });
		await page.goto(`${APP}/app/workflows`);
		const create = page.getByRole('button', { name: 'New workflow' }).first();
		await expect(create).toBeVisible();
		await shoot(page, 'new-workflow', { of: { x: 0, y: 0, width: 1040, height: 330 }, pad: 0, marks: [create] });
		void app;
	});

	test('api key', async ({ app, page }) => {
		await page.setViewportSize({ width: 1040, height: 640 });
		await page.goto(`${APP}/settings`);
		const create = page.getByRole('button', { name: 'New API key' });
		await create.scrollIntoViewIfNeeded();
		await shoot(page, 'api-keys', { of: [page.getByRole('link', { name: 'Settings' }).first(), create], pad: { left: 20, right: 24, top: 60, bottom: 40 }, marks: [page.getByRole('link', { name: 'Settings' }).first(), create] });
		await create.click();
		const dialog = page.getByRole('dialog');
		await dialog.getByLabel('Label').fill('first workflow');
		await shoot(page, 'api-key-new', { of: dialog, pad: 0, marks: [dialog.getByRole('button', { name: 'Create key' })] });
		void app;
	});
});

const webhook = node('webhook', 'Webhook', 'webhook', 0, 0, { path: 'orders', httpMethod: 'POST', responseMode: 'responseNode' });
const price = node('price', 'Price order', 'set', 240, 0, {
	include: 'none',
	...fields(
		['customer', 'string', expr('{{ $json.body.customer }}')],
		['total', 'number', expr('{{ $json.body.quantity * $json.body.unitPrice }}')],
		['status', 'string', expr("{{ $json.body.quantity * $json.body.unitPrice > 100 ? 'review' : 'accepted' }}")]
	)
});
const respond = node('respond', 'Respond to Webhook', 'respondToWebhook', 480, 0, {
	respondWith: 'firstIncomingItem',
	responseCode: expr("{{ $json.status === 'review' ? 202 : 200 }}")
});
const triage = flow('Order triage', [webhook, price, respond], [wire('webhook', 'price'), wire('price', 'respond')]);
const ORDER = '{\n  "headers": {},\n  "query": {},\n  "body": { "customer": "Ada", "quantity": 3, "unitPrice": 45 }\n}';

test('first trigger', async ({ app, page }) => {
	await app.open(flow('Order triage', []));
	const plus = page.getByRole('button', { name: 'Add first workflow step' });
	await shoot(page, 'first-trigger', { of: [plus, page.getByText('Start with a trigger')], pad: { top: 70, bottom: 60, left: 190, right: 190 }, marks: [plus] });
	await plus.click();
	const picker = page.getByTestId('node-picker');
	await page.locator('#node-picker-search').fill('webhook');
	await expect(picker.getByRole('option').first()).toContainText('Webhook');
	await shoot(page, 'node-search', { of: [page.locator('#node-picker-search'), picker.getByRole('option').first()], pad: { top: 52, bottom: 30, left: 24, right: 12 }, marks: [page.locator('#node-picker-search'), { at: picker.getByRole('option').first(), pad: 0 }] });
});

test('webhook settings', async ({ app, page }) => {
	await page.setViewportSize({ width: 1040, height: 700 });
	await app.open(flow('Order triage', [webhook]));
	await tile(page, 'webhook').click();
	const settings = await snug(panel(page), { until: field(page, 'responseMode') });
	const left = (await tile(page, 'webhook').boundingBox())!.x - 70;
	await shoot(page, 'webhook-settings', {
		of: { ...settings, x: left, width: settings.x + settings.width - left },
		pad: 0,
		marks: [field(page, 'path'), field(page, 'httpMethod'), field(page, 'responseMode')]
	});
});

test('add a step', async ({ app, page }) => {
	await app.open(flow('Order triage', [webhook]));
	await tile(page, 'webhook').hover();
	const plus = page.getByRole('button', { name: 'Add a step after Webhook' });
	await shoot(page, 'add-step', { of: tile(page, 'webhook'), pad: { top: 60, bottom: 50, left: 170, right: 200 }, marks: [plus] });
});

test('fields and expressions', async ({ app, page }) => {
	await app.open(triage);
	await tile(page, 'price').click();
	await shoot(page, 'set-fields', { of: await snug(panel(page), { until: field(page, 'include') }), pad: 0, marks: [field(page, 'include'), field(page, 'assignments')] });
	await tile(page, 'respond').click();
	const code = field(page, 'responseCode');
	await code.hover();
	await shoot(page, 'expression-switch', { of: [field(page, 'respondWith'), code], pad: 20, marks: [code.getByRole('switch').or(code.getByRole('button', { name: /expression/i })).first()] });
});

test('wait for a real request', async ({ app, page }) => {
	await page.setViewportSize({ width: 1040, height: 720 });
	await app.open(triage);
	await page.getByTestId('canvas-execute').click();
	const dialog = page.getByRole('dialog').first();
	await dialog.getByTestId('listen-start').click();
	const waiting = dialog.getByTestId('listen-for-request');
	await expect(waiting.getByTestId('listen-url')).toBeVisible();
	await shoot(page, 'webhook-listen', { of: dialog, pad: 0, marks: [waiting] });
});

test('run with a request', async ({ app, page }) => {
	await page.setViewportSize({ width: 1040, height: 420 });
	await app.open(triage);
	await fit(page);
	const execute = page.getByTestId('canvas-execute');
	await shoot(page, 'order-triage', { of: [tile(page, 'webhook'), tile(page, 'respond'), execute], pad: { top: 60, bottom: 24, left: 60, right: 60 }, marks: [execute] });
	await page.setViewportSize({ width: 1040, height: 720 });
	await execute.click();
	const dialog = page.getByTestId('sample-input-dialog').or(page.getByRole('dialog')).first();
	await dialog.locator('.cm-content, textarea').first().fill(ORDER);
	const run = dialog.getByTestId('sample-input-run');
	await shoot(page, 'sample-request', { of: dialog, pad: 0, marks: [dialog.locator('.cm-editor, textarea').first(), run] });
	await run.click();
	await expect(page.getByTestId('canvas-notes')).toContainText('Run succeeded');
	await page.setViewportSize({ width: 1200, height: 640 });
	await tile(page, 'price').dblclick();
	const view = page.getByTestId('node-view');
	await expect(view).toBeVisible();
	await view.locator('[data-node-view-column="out"]').getByRole('radio', { name: 'JSON' }).click();
	await view.locator('[data-node-view-column="in"]').getByRole('radio', { name: 'JSON' }).click();
	await shoot(page, 'node-view', {
		of: view,
		pad: 0,
		marks: [
			{ at: view.locator('[data-node-view-column="in"]'), pad: -4, badge: 'above' },
			{ at: view.locator('[data-node-view-column="parameters"]'), pad: -4, badge: 'above' },
			{ at: view.locator('[data-node-view-column="out"]'), pad: -4, badge: 'above' }
		]
	});
});

test('switch it on', async ({ app, page }) => {
	await app.open(triage);
	const on = page.getByTestId('editor-active-switch');
	await shoot(page, 'active-switch', { of: [page.getByTestId('toolbar-save'), on], pad: { top: 10, bottom: 14, left: 20, right: 140 }, marks: [{ at: on, pad: 6 }] });
	await on.click();
	await expect(on).toBeChecked();
	await tile(page, 'webhook').click();
	const address = page.getByTestId('webhook-address').first();
	await expect(address).toContainText('Live');
	await shoot(page, 'webhook-url', { of: [panel(page).getByRole('tablist'), address], pad: { top: 56, bottom: 20, left: 12, right: 12 }, marks: [address.getByRole('button', { name: 'Copy URL' })] });
});
