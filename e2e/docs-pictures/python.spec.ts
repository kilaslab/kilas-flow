import { APP, expect, flow, node, ORDERS, panel, shoot, snug, test, tile, wire } from './kit';

// guides/code-python, and the settings of the node for reference/nodes.

const SOLD = [...ORDERS, { ...ORDERS[1], order: 'KK2044', customer: 'Warung Sari' }];
const TOTALS = [
	'from collections import defaultdict',
	'',
	'totals = defaultdict(float)',
	'for item in _items:',
	'    totals[item["json"]["customer"]] += item["json"]["total"]',
	'',
	'print(len(totals), "customers")',
	'return [{"json": {"customer": name, "total": total}} for name, total in totals.items()]'
].join('\n');
const totals = () =>
	flow(
		'Orders',
		[
			node('start', 'Manual Trigger', 'manual', 0, 0),
			node('load', 'Load orders', 'jsCode', 240, 0, { jsCode: `return ${JSON.stringify(SOLD.map((json) => ({ json })))};` }),
			node('one', 'Total per customer', 'pyCode', 480, 0, { mode: 'runOnceForAllItems', pythonCode: TOTALS })
		],
		[wire('start', 'load'), wire('load', 'one')]
	);

test.describe('python on', () => {
	test.use({ serverOptions: { python: true } });

	test('python settings', async ({ app, page }) => {
		await app.open(totals());
		await tile(page, 'one').click();
		await expect(panel(page).getByTestId('trial-badge')).toBeVisible();
		await expect(panel(page).locator('[data-node-unavailable]')).toHaveCount(0);
		await shoot(page, 'node-code-python', { of: await snug(panel(page), { most: 620 }), pad: 0 });
	});

	test('python run', async ({ app, page }) => {
		await page.setViewportSize({ width: 1200, height: 620 });
		const run = await app.run(await app.open(totals()), ['succeeded']);
		await page.goto(`${APP}/executions/${run}`);
		await page.locator('[data-testid="execution-canvas"] .svelte-flow__node').filter({ hasText: 'Total per customer' }).first().click();
		await page.getByRole('complementary', { name: 'Node data' }).getByRole('tab', { name: 'Console' }).click();
		await expect(page.getByText(/customers$/).first()).toBeVisible();
		await shoot(page, 'python-run');
	});
});

test('python off', async ({ app, page }) => {
	await app.open(totals());
	await page.getByRole('button', { name: 'Add step' }).click();
	await page.locator('#node-picker-search').fill('python');
	const note = page.getByTestId('node-picker-trial-off');
	await expect(note).toContainText('code.python_enabled');
	await shoot(page, 'python-off', { of: page.getByTestId('node-picker'), pad: 0 });
});
