import { APP, expect, expr, field, flow, node, panel, shoot, snug, test, tile, wire } from './kit';

// guides/data-tables.

const COLUMNS = [
	{ name: 'email', type: 'string' },
	{ name: 'status', type: 'options', options: ['open', 'paid'], default: 'open' },
	{ name: 'total', type: 'decimal' }
];
const ROWS = [
	{ email: 'sari@example.com', status: 'paid', total: '42.00' },
	{ email: 'budi@example.com', status: 'open', total: '9.50' },
	{ email: 'rina@example.com', status: 'open', total: '61.00' }
];

test('tables', async ({ app, page }) => {
	await page.setViewportSize({ width: 1040, height: 760 });
	await page.goto(`${APP}/datastores`);
	const create = page.getByRole('button', { name: 'New data table' }).first();
	await shoot(page, 'data-tables', { of: { x: 0, y: 0, width: 1040, height: 320 }, pad: 0, marks: [page.getByRole('link', { name: 'Data tables' }).first(), create] });
	const table = await app.table('orders', COLUMNS, ROWS);
	await page.goto(`${APP}/datastores/${table.id}`);
	await expect(page.getByText('rina@example.com')).toBeVisible();
	const main = page.locator('#dashboard-content');
	await shoot(page, 'data-table', { of: [main.getByRole('heading', { name: 'orders' }).first(), main.getByRole('button', { name: 'Add column' }), main.getByText('rina@example.com')], pad: { top: 12, left: 16, right: 16, bottom: 18 }, marks: [main.getByRole('button', { name: 'Add column' }), main.getByRole('button', { name: 'Add row' }), main.getByRole('button', { name: 'Create REST API' })] });
	await main.getByRole('button', { name: 'Add column' }).click();
	const dialog = page.getByRole('dialog');
	await page.locator('#column-name').fill('paid_on');
	await page.locator('#column-type').click();
	await page.waitForTimeout(300);
	await shoot(page, 'data-column', { of: [dialog, page.getByRole('listbox')], pad: 0 });
});

test('the node', async ({ app, page }) => {
	const table = await app.table('orders', COLUMNS, ROWS);
	await app.open(
		flow(
			'Save orders',
			[
				node('hook', 'New order', 'webhook', 0, 0, { path: 'orders', httpMethod: 'POST' }),
				node('save', 'Save order', 'datastore', 240, 0, {
					resource: 'row',
					operation: 'insert',
					dataTableId: { __rl: true, mode: 'list', value: table.id },
					columns: { mappingMode: 'defineBelow', value: { email: expr('{{ $json.body.email }}'), status: 'open', total: expr('{{ $json.body.total }}') }, matchingColumns: [] }
				})
			],
			[wire('hook', 'save')]
		)
	);
	await tile(page, 'save').click();
	await expect(field(page, 'columns')).toContainText('email');
	await shoot(page, 'node-data-table', { of: await snug(panel(page), { until: field(page, 'columns') }), pad: 0, marks: [field(page, 'operation'), field(page, 'dataTableId'), field(page, 'columns')] });
});
