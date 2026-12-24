import { expect, test } from '../fixtures';
import { installAxe, scan } from '../helpers/axe';
import { createWorkflow } from '../helpers/seed';

// Google Analytics orders by a metric or by a dimension, and filters by a text,
// a list or a number. Each has fields of its own, and all of them used to be one
// box of JSON.
test('a setting with several kinds of entry is filled in as a form', async ({ page, server }) => {
	await installAxe(page);
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Weekly report',
		nodes: [
			{ id: 'start', name: 'Start', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{
				id: 'report',
				name: 'Visitors',
				type: 'kilasflow.googleAnalytics',
				typeVersion: 1,
				position: { x: 240, y: 0 },
				parameters: { additionalFields: { orderByUI: { metricOrderBy: [{ desc: true, metricName: 'totalUsers' }] }, dimensionFiltersUI: {} } }
			}
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'start', port: 'main' }, target: { nodeId: 'report', port: 'main' } }],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.locator('.svelte-flow__node[data-id="report"]').dblclick();
	const view = page.getByTestId('node-view');
	const order = view.locator('[data-row="orderByUI"]');
	await order.scrollIntoViewIfNeeded();
	if (process.env.KILASFLOW_SHOTS) await page.screenshot({ path: `${process.env.KILASFLOW_SHOTS}/kinds-of-entry.png` });
	await expect(order.getByRole('textbox', { name: 'Metric name' })).toHaveValue('totalUsers');
	await order.getByRole('button', { name: 'Add by dimension' }).press('Enter');
	await order.getByRole('textbox', { name: 'Dimension name' }).fill('city');

	const filters = view.locator('[data-row="dimensionFiltersUI"]');
	await filters.getByRole('button', { name: 'Add in list filter' }).click();
	await filters.getByRole('textbox', { name: 'Values' }).fill('Jakarta, Bandung');
	if (process.env.KILASFLOW_SHOTS) await page.screenshot({ path: `${process.env.KILASFLOW_SHOTS}/kinds-of-entry-filled.png` });
	expect(await scan(page)).toEqual([]);
	await page.keyboard.press('Escape');
	await page.keyboard.press('ControlOrMeta+s');

	const stored = async () => (await (await fetch(`${server.baseURL}/api/v1/workflows/${workflow.id}`)).json()).latestVersion.document.nodes[1].parameters.additionalFields;
	await expect.poll(async () => (await stored()).orderByUI).toEqual({ metricOrderBy: [{ desc: true, metricName: 'totalUsers' }], dimmensionOrderBy: [{ desc: false, dimensionName: 'city', orderType: 'ORDER_TYPE_UNSPECIFIED' }] });
	expect((await stored()).dimensionFiltersUI.filterExpressions.expression).toEqual({ inListFilter: [{ listName: 'date', name: 'date', values: 'Jakarta, Bandung', caseSensitive: true }] });
});
