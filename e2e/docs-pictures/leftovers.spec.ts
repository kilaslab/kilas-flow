import { APP, canvas, expect, expr, fields, fit, flow, node, panel, shoot, snug, test, tile, wire, type App } from './kit';

// Pictures for a report, before and after. Not for the docs.
const start = node('start', 'Manual Trigger', 'manual', 0, 0);
const code = (rows: unknown[]) => node('data', 'Data', 'jsCode', 220, 0, { jsCode: `return ${JSON.stringify(rows.map((json) => ({ json })))};` });
const run = async (app: App, document: ReturnType<typeof flow>) => {
	await app.open(document);
	await app.page.getByTestId('toolbar-run').click();
	await expect(app.page.getByTestId('canvas-notes')).toContainText('Run succeeded');
};
const output = async (app: App, id: string, name: string) => {
	await app.page.setViewportSize({ width: 1100, height: 520 });
	await tile(app.page, id).dblclick();
	const view = app.page.getByTestId('node-view');
	for (const side of ['in', 'out']) await view.locator(`[data-node-view-column="${side}"]`).getByRole('radio', { name: 'Table' }).click().catch(() => undefined);
	await shoot(app.page, name, { of: view, pad: 0 });
};

test('lo empty', async ({ app, page, shop }) => {
	await run(app, flow('New mail to Telegram', [start, node('mail', 'Look for new mail', 'httpRequest', 220, 0, { method: 'GET', url: `${shop.url}/new-mail` }), node('send', 'Send message', 'httpRequest', 440, 0, { method: 'POST', url: `${shop.url}/send` })], [wire('start', 'mail'), wire('mail', 'send')]));
	await page.setViewportSize({ width: 900, height: 420 });
	await fit(page, 1);
	await shoot(page, 'lo-empty', { of: canvas(page), pad: 0 });
});

test('lo sum', async ({ app }) => {
	const sum = node('sum', 'Total of the CSV', 'summarize', 440, 0, { fieldsToSummarize: [{ aggregation: 'sum', field: 'amount' }] });
	await run(app, flow('Sales report', [start, code([{ customer: 'Warung Sari', amount: '420000' }, { customer: 'Kopi Senja', amount: '95000' }, { customer: 'Batik Lestari', amount: '610000' }]), sum], [wire('start', 'data'), wire('data', 'sum')]));
	await output(app, 'sum', 'lo-sum');
});

test('lo null', async ({ app }) => {
	const text = node('text', 'Write greeting', 'set', 440, 0, { mode: 'manual', include: 'none', ...fields(['text', 'string', expr('Hello {{ $json.name }}!')]) });
	await run(app, flow('Greeting', [start, code([{ name: 'Sari' }, { name: null }]), text], [wire('start', 'data'), wire('data', 'text')]));
	await output(app, 'text', 'lo-null');
});

test('lo sort', async ({ app }) => {
	const sort = node('sort', 'Sort by name', 'sort', 440, 0, { type: 'simple', sortFieldsUI: 'name' });
	await run(app, flow('Names', [start, code([{ name: 'budi' }, { name: 'Zaki' }, { name: 'Sari' }, { name: 'andi' }]), sort], [wire('start', 'data'), wire('data', 'sort')]));
	await output(app, 'sort', 'lo-sort');
});

test('lo braces', async ({ app, page }) => {
	await app.open(
		flow(
			'Gold customers',
			[start, code([{ tier: 'gold' }]), node('if', 'Is gold?', 'if', 440, 0, { conditions: { combinator: 'and', conditions: [{ leftValue: '{{ $json.tier }}', rightValue: 'gold', operator: { type: 'string', operation: 'equals' } }] } })],
			[wire('start', 'data'), wire('data', 'if')]
		)
	);
	await tile(page, 'if').click();
	await shoot(page, 'lo-braces', { of: await snug(panel(page), { most: 560 }), pad: 0 });
});

test('lo weeks', async ({ app, page }) => {
	const { id } = await app.create(flow('Pay the suppliers', [node('weekly', 'Every 2 weeks', 'schedule', 0, 0, { rule: { interval: [{ field: 'weeks', weeksInterval: 2, triggerAtDay: [1], triggerAtHour: 9 }] } }), node('pay', 'Pay', 'noOp', 220, 0)], [wire('weekly', 'pay')]));
	await app.api('POST', `/workflows/${id}/activate`);
	await page.setViewportSize({ width: 1200, height: 420 });
	await page.goto(`${APP}/app/schedules`);
	await expect(page.getByText('Pay the suppliers').first()).toBeVisible();
	await shoot(page, 'lo-weeks');
});

test('lo old', async ({ app, page, shop }) => {
	await app.open(flow('Saved before 0.2.0', [start, node('mail', 'Look for new mail', 'httpRequest', 220, 0, { method: 'GET', url: `${shop.url}/new-mail` }, { settings: { resultsBefore020: true } })], [wire('start', 'mail')]));
	await tile(page, 'mail').click();
	await panel(page).getByRole('tab', { name: 'Settings' }).click();
	await shoot(page, 'lo-old', { of: await snug(panel(page), { most: 620 }), pad: 0 });
});
