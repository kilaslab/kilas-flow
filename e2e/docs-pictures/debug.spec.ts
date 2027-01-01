import { APP, canvas, expect, expr, field, fields, fit, flow, node, ORDERS, panel, shoot, snug, test, tile, wire, type App, type Shop } from './kit';

// guides/test-and-debug and concepts/expressions.

const orders = (shop: Shop, parameters: Record<string, unknown> = {}) =>
	flow(
		'Morning orders',
		[
			node('start', 'Every morning', 'schedule', 0, 0, { rule: { interval: [{ field: 'cronExpression', expression: '0 7 * * *' }] } }),
			node('fetch', 'Fetch orders', 'httpRequest', 220, 0, { method: 'GET', url: `${shop.url}/orders` }),
			node('message', 'Write message', 'set', 440, 0, { include: 'none', ...fields(['text', 'string', expr('{{ $json.customer }} ordered {{ $json.item }}')]), ...parameters }),
			node('tell', 'Tell the team', 'httpRequest', 660, 0, { method: 'POST', url: `${shop.url}/notify` })
		],
		[wire('start', 'fetch'), wire('fetch', 'message'), wire('message', 'tell')]
	);
const ran = async (app: App, shop: Shop) => {
	const id = await app.open(orders(shop));
	await app.page.getByTestId('toolbar-run').click();
	await expect(app.page.getByTestId('canvas-notes')).toContainText('Run succeeded');
	return id;
};

test('toolbar', async ({ app, page, shop }) => {
	await app.open(orders(shop));
	await shoot(page, 'editor-toolbar', {
		of: [page.getByTestId('toolbar-save'), page.getByTestId('editor-active-switch')],
		pad: { top: 10, bottom: 34, left: 12, right: 20 },
		marks: [page.getByTestId('toolbar-run'), page.getByTestId('workflow-view-tabs'), page.getByTestId('workflow-settings-toolbar'), page.getByRole('button', { name: 'History' }), page.getByTestId('editor-active-switch')].map((at) => ({ at, badge: 'under' as const, pad: 2 }))
	});
});

test('execute step', async ({ app, page, shop }) => {
	await ran(app, shop);
	await fit(page);
	await tile(page, 'message').click({ button: 'right' });
	const menu = page.getByRole('menu');
	const item = (name: string) => menu.getByRole('menuitem', { name: new RegExp(`^${name}`) });
	await shoot(page, 'node-menu', { of: [tile(page, 'message'), menu], pad: 30, marks: ['Pin data', 'Execute step', 'Execute previous nodes'].map((name) => ({ at: item(name), pad: 0 })) });
});

test('input and output', async ({ app, page, shop }) => {
	await page.setViewportSize({ width: 1200, height: 560 });
	await ran(app, shop);
	await tile(page, 'message').dblclick();
	const view = page.getByTestId('node-view');
	const column = (side: string) => view.locator(`[data-node-view-column="${side}"]`);
	await column('in').getByRole('radio', { name: 'Table' }).click();
	await column('out').getByRole('radio', { name: 'Table' }).click();
	await shoot(page, 'node-data', { of: view, pad: 0, marks: [column('in').getByRole('radiogroup'), column('out').getByRole('radiogroup')] });
});

test('expression', async ({ app, page, shop }) => {
	await ran(app, shop);
	await page.goto(page.url());
	await app.open(
		flow(
			'Order receipts',
			[node('load', 'Load orders', 'jsCode', 0, 0, { jsCode: `return ${JSON.stringify(ORDERS.map((json) => ({ json })))};` }), node('start', 'Manual Trigger', 'manual', -220, 0), node('write', 'Write receipt', 'markdown', 220, 0, { mode: 'markdownToHtml', markdown: expr('Thank you, {{ $json.customer }}!'), destinationKey: 'html' })],
			[wire('start', 'load'), wire('load', 'write')]
		)
	);
	await page.getByTestId('toolbar-run').click();
	await expect(page.getByTestId('canvas-notes')).toContainText('Run succeeded');
	await tile(page, 'write').click();
	const one = field(page, 'markdown');
	await panel(page).getByRole('button', { name: /^Last run/ }).click();
	await shoot(page, 'expression-result', { of: one, pad: 16, marks: [one.getByText('Expression', { exact: true }).first(), one.getByTestId('expression-result')] });
});

test('executions', async ({ app, page, shop }) => {
	await page.setViewportSize({ width: 1180, height: 760 });
	const { id } = await app.create(orders(shop));
	for (let i = 0; i < 2; i += 1) await app.run(id);
	await app.api('PUT', `/workflows/${id}`, orders(shop, { ...fields(['text', 'string', expr('{{ $json.customer.name.toUpperCase() }}')]) }));
	await app.run(id, ['failed']);
	await page.goto(`${APP}/app/workflows/${id}/executions`);
	const detail = page.getByTestId('execution-detail');
	await expect(detail.locator('.svelte-flow__node').first()).toBeVisible();
	await detail.locator('.svelte-flow__node').filter({ hasText: 'Write message' }).click();
	await shoot(page, 'executions-tab', {
		of: [page.getByTestId('workflow-view-tabs'), page.getByTestId('workflow-run').first(), detail],
		pad: { top: 10, left: 0, right: 0, bottom: 0 },
		marks: [page.getByTestId('workflow-view-tabs').getByText('Executions', { exact: true }), { at: page.getByTestId('workflow-run').first(), pad: -2 }, detail.getByTestId('debug-in-editor'), detail.getByTestId('retry-execution')]
	});
});

test('workflow settings', async ({ app, page, shop }) => {
	await app.create(flow('Tell me what failed', [node('error', 'Error Trigger', 'errorTrigger', 0, 0)]));
	await app.open(orders(shop));
	await page.getByTestId('workflow-settings-toolbar').click();
	const dialog = page.getByTestId('workflow-settings-dialog');
	const errors = dialog.getByRole('combobox', { name: 'Error workflow', exact: true });
	await errors.click();
	await page.getByRole('option', { name: 'Tell me what failed' }).click();
	await shoot(page, 'workflow-settings', { of: dialog, pad: 0, marks: [errors, dialog.getByLabel(/Execution timeout/)] });
});

test('node settings', async ({ app, page, shop }) => {
	await app.open(orders(shop));
	await tile(page, 'fetch').click();
	const tab = panel(page).getByRole('tab', { name: 'Settings' });
	await tab.click();
	await shoot(page, 'node-settings', { of: await snug(panel(page)), pad: 0, marks: [tab] });
	void canvas;
});

test('test run', async ({ app, page, shop }) => {
	// The switch is there for a workflow that reads the mark.
	await app.open(flow('Order messages', [node('start', 'Manual Trigger', 'manual', 0, 0), node('real', 'Real run?', 'if', 240, 0, { conditions: { combinator: 'and', conditions: [{ leftValue: expr('{{ $execution.test }}'), operator: { type: 'boolean', operation: 'false' } }] } })]));
	const flask = page.getByTestId('toolbar-test-runs');
	await shoot(page, 'test-run', { of: [page.getByTestId('toolbar-save'), page.getByTestId('editor-active-switch')], pad: { top: 10, bottom: 14, left: 12, right: 20 }, marks: [flask] });
});

test('files of a run', async ({ app, page }) => {
	await page.setViewportSize({ width: 1180, height: 760 });
	const { id } = await app.create(
		flow(
			'Order list',
			[
				node('start', 'Manual Trigger', 'manual', 0, 0),
				node('load', 'Load orders', 'jsCode', 240, 0, { jsCode: `return ${JSON.stringify(ORDERS.map((json) => ({ json })))};` }),
				node('file', 'Make CSV file', 'convertToFile', 480, 0, { operation: 'csv', binaryPropertyName: 'data', options: { fileName: 'orders.csv' } })
			],
			[wire('start', 'load'), wire('load', 'file')]
		)
	);
	const run = await app.run(id);
	await page.goto(`${APP}/executions/${run}`);
	await page.locator('.svelte-flow__node').filter({ hasText: 'Make CSV file' }).click();
	const heading = page.getByRole('heading', { name: 'Attachments' });
	await heading.scrollIntoViewIfNeeded();
	const buttons = [page.getByRole('button', { name: /^View/ }).first(), page.getByRole('button', { name: /^Download/ }).first()];
	await shoot(page, 'run-files', { of: [heading, ...buttons, page.getByText('orders.csv').first()], pad: 24, marks: buttons.map((at) => ({ at, badge: 'above' as const })) });
});
