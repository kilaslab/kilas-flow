import { readFileSync } from 'node:fs';

import { expect, test } from '../fixtures';

/**
 * An n8n export with several workflows, moved through the dialog: the file the
 * CLI examples import too, a caller that comes before the workflow it calls.
 */
const exported = JSON.parse(readFileSync(new URL('../../scripts/cli-examples/testdata/export.json', import.meta.url), 'utf8')) as { name: string }[];

test('a file with every workflow of an n8n is shown first and then imported connected', async ({ page, request, server }) => {
	await page.goto(`${server.baseURL}/app/workflows`);
	await page.getByRole('button', { name: 'Import n8n' }).first().click();
	const dialog = page.getByRole('dialog');
	await page.locator('#import-file').setInputFiles([
		{ name: 'export.json', mimeType: 'application/json', buffer: Buffer.from(JSON.stringify(exported)) },
		{ name: 'cut.json', mimeType: 'application/json', buffer: Buffer.from('{"name":') }
	]);

	const report = dialog.getByTestId('import-several');
	await expect(report).toContainText('Orders from n8n');
	await expect(report).toContainText('cut.json');
	const before = (await (await request.get(`${server.baseURL}/api/v1/workflows`)).json()) as { name: string }[];
	expect(before.filter((one) => exported.some((other) => other.name === one.name))).toHaveLength(0);

	await dialog.getByRole('button', { name: 'Import 2 workflows' }).click();
	await expect(dialog.getByRole('heading', { name: 'Imported 2 workflows' })).toBeVisible();
	await dialog.getByRole('link', { name: 'Orders from n8n' }).click();
	await expect(page).toHaveURL(/\/app\/workflows\/wf_/);

	// Both at once, in either order: the caller waits for the one it calls.
	await page.goto(`${server.baseURL}/app/workflows`);
	for (const { name } of exported) await page.getByRole('checkbox', { name: `Select ${name}` }).click();
	await page.getByRole('button', { name: 'Activate', exact: true }).click();
	await expect(page.getByText('Activated 2 workflows')).toBeVisible();
});
