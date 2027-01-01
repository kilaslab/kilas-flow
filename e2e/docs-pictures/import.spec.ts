import { APP, expect, shoot, snug, test } from './kit';

// guides/n8n-migration.

const at = (id: string, name: string, type: string, x: number, parameters: Record<string, unknown> = {}, extra: Record<string, unknown> = {}) => ({ id, name, type: `n8n-nodes-base.${type}`, typeVersion: 1, position: [x, 0], parameters, ...extra });
const next = (name: string) => ({ main: [[{ node: name, type: 'main', index: 0 }]] });
const EXPORT = {
	name: 'Overdue tickets',
	nodes: [
		at('a', 'Every hour', 'manualTrigger', 0),
		at('b', 'Find overdue', 'helpdeskSearch', 240, { query: 'status:open age>2d' }),
		at('c', 'Tell the team', 'telegram', 480, { chatId: '-100200300', text: 'A ticket is overdue' }, { typeVersion: 1.2, credentials: { telegramApi: { id: '7', name: 'Shop bot' } } })
	],
	connections: { 'Every hour': next('Find overdue'), 'Find overdue': next('Tell the team') }
};

test('import', async ({ app, page }) => {
	await page.setViewportSize({ width: 1040, height: 760 });
	await app.credential('Shop bot', 'telegramApi', { accessToken: '123:sample' });
	await page.goto(`${APP}/app/workflows`);
	const open = page.getByRole('button', { name: 'Import n8n' }).first();
	await shoot(page, 'import-button', { of: { x: 190, y: 0, width: 850, height: 130 }, pad: 0, marks: [open] });
	await open.click();
	const dialog = page.getByRole('dialog');
	await page.locator('#import-paste').fill(JSON.stringify(EXPORT, null, 2));
	await page.waitForTimeout(600);
	await shoot(page, 'import-dialog', { of: dialog, pad: 0, marks: [dialog.getByText('Choose file').first(), page.locator('#import-paste')] });

	const { workflow } = await app.api('POST', '/workflows/import', { format: 'n8n', workflow: EXPORT });
	await app.edit(workflow.id);
	const report = page.getByRole('button', { name: /^Import report/ });
	await shoot(page, 'import-report-button', { of: [report, page.getByTestId('toolbar-save')], pad: { top: 10, bottom: 14, left: 60, right: 30 }, marks: [report] });
	await report.click();
	const drawer = page.getByRole('dialog', { name: 'Import report' });
	const attach = drawer.getByRole('button', { name: /^Attach a credential/ }).first();
	await attach.scrollIntoViewIfNeeded();
	await shoot(page, 'import-report', { of: await snug(drawer), pad: 0, marks: [attach] });
	await page.keyboard.press('Escape');
	await page.setViewportSize({ width: 1200, height: 760 });
	await page.getByTestId('workflow-canvas').locator('.svelte-flow__node').filter({ hasText: 'Find overdue' }).first().click();
	const replace = page.getByTestId('replace-node');
	await expect(replace).toBeVisible();
	await shoot(page, 'import-replace', { of: await snug(page.getByTestId('node-inspector')), pad: 0, marks: [replace] });
});
