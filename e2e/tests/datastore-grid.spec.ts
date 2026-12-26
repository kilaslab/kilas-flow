import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { addColumn, apiJson, createDatastore, insertRow, listRows, uniqueName } from '../fixtures/datastore';

/**
 * Working in a data table (FEAT-g4r9dt): a cell is edited where it is, the
 * reader keeps their place, and every change says so.
 */

/** A table of people: enough rows for two pages, one column of each kind that edits its own way. */
async function people(baseURL: string, count: number): Promise<string> {
	const store = await createDatastore(baseURL, uniqueName('E2E People'));
	await addColumn(baseURL, store.id, 'name', 'string');
	await addColumn(baseURL, store.id, 'points', 'number');
	await addColumn(baseURL, store.id, 'active', 'boolean');
	await apiJson(baseURL, 'POST', `/datastores/${store.id}/columns`, { name: 'plan', type: 'options', options: ['free', 'pro'] });
	await addColumn(baseURL, store.id, 'joined', 'date');
	for (let index = 1; index <= count; index += 1) {
		await insertRow(baseURL, store.id, { name: `Person ${index}`, points: index, active: false, plan: 'free', joined: '2026-01-05T09:30:00.000Z' });
	}
	return store.id;
}

const cell = (page: Page, column: string, row: number) => page.getByRole('button', { name: new RegExp(`^Edit ${column} in row ${row}: `) });
const rows = (page: Page) => page.getByRole('table').locator('tbody tr');
const toast = (page: Page, text: string) => page.locator('[data-sonner-toast]').filter({ hasText: text });

test('a cell is edited by keyboard in place, and the reader keeps their rows', async ({ page, server }) => {
	const id = await people(server.baseURL, 60);
	await page.goto(`${server.baseURL}/datastores/${id}`);
	await expect(rows(page)).toHaveCount(50);
	await page.getByRole('button', { name: 'Load more' }).click();
	await expect(rows(page)).toHaveCount(60);

	await cell(page, 'name', 57).scrollIntoViewIfNeeded();
	const place = await page.evaluate(() => scrollY);
	await cell(page, 'name', 57).focus();
	await page.keyboard.press('Enter');
	const field = page.getByRole('textbox', { name: 'Edit name in row 57' });
	await expect(field).toBeFocused();
	// The old value is selected: typing replaces it.
	await page.keyboard.type('Ada');
	await page.keyboard.press('Enter');
	await expect(cell(page, 'name', 57)).toHaveText('Ada');
	await expect(cell(page, 'name', 57)).toBeFocused();
	await expect(rows(page)).toHaveCount(60);
	expect(await page.evaluate(() => scrollY)).toBe(place);

	// Escape gives the old value back, and looking at a cell is not a write.
	const writes: string[] = [];
	page.on('request', (request) => { if (request.method() !== 'GET') writes.push(request.url()); });
	await page.keyboard.press('Enter');
	await page.keyboard.type('Nobody');
	await page.keyboard.press('Escape');
	await expect(cell(page, 'name', 57)).toBeFocused();
	await expect(cell(page, 'name', 57)).toHaveText('Ada');
	await cell(page, 'points', 57).click();
	await cell(page, 'points', 56).click();
	await expect(page.getByRole('textbox', { name: 'Edit points in row 56' })).toBeFocused();
	await page.keyboard.press('Enter');
	expect(writes).toEqual([]);
});

test('a yes or no and an option are picked from a list, a time is edited in the reader’s clock', async ({ page, server }) => {
	const id = await people(server.baseURL, 2);
	await page.goto(`${server.baseURL}/datastores/${id}`);

	await cell(page, 'active', 1).click();
	await page.getByRole('menuitemradio', { name: 'true' }).click();
	await expect(cell(page, 'active', 1)).toHaveText('true');
	await expect(cell(page, 'active', 1)).toBeFocused();

	await cell(page, 'plan', 1).focus();
	await page.keyboard.press('Enter');
	await expect(page.getByRole('menuitemradio', { name: 'free' })).toHaveAttribute('aria-checked', 'true');
	await page.keyboard.press('p');
	await page.keyboard.press('Enter');
	await expect(cell(page, 'plan', 1)).toHaveText('pro');
	await cell(page, 'plan', 1).click();
	await page.keyboard.press('Escape');
	await expect(cell(page, 'plan', 1)).toHaveText('pro');
	await expect(cell(page, 'plan', 1)).toBeFocused();

	await cell(page, 'joined', 1).click();
	const time = page.getByLabel('Edit joined in row 1');
	await expect(time).toHaveAttribute('type', 'datetime-local');
	await time.fill('2026-02-03T10:15');
	await time.press('Enter');
	await expect(cell(page, 'joined', 1)).toBeFocused();

	const stored = (await listRows(server.baseURL, id)).items.find((row: { id: number }) => row.id === 1);
	const instant = await page.evaluate(() => new Date('2026-02-03T10:15').toISOString());
	expect(stored).toMatchObject({ active: true, plan: 'pro' });
	expect(new Date(stored.joined).toISOString()).toBe(instant);
});

test('a refused value stays in its cell with the reason', async ({ page, server }) => {
	const id = await people(server.baseURL, 1);
	await page.goto(`${server.baseURL}/datastores/${id}`);
	await cell(page, 'points', 1).click();
	const field = page.getByRole('textbox', { name: 'Edit points in row 1' });
	await field.fill('many');
	await field.press('Enter');
	await expect(field).toHaveAttribute('aria-invalid', 'true');
	await expect(field).toHaveAccessibleDescription('points needs a number.');
	await field.press('Escape');
	await expect(cell(page, 'points', 1)).toHaveText('1');
	await expect(page.getByText('points needs a number.')).toHaveCount(0);
});

test('a sort and a search keep the table on screen, and a search that finds nothing offers the way back', async ({ page, server }) => {
	const id = await people(server.baseURL, 3);
	await page.goto(`${server.baseURL}/datastores/${id}`);
	await expect(rows(page)).toHaveCount(3);
	const reads = (url: URL) => url.pathname === `/api/v1/datastores/${id}/rows`;
	await page.route(reads, async (route) => {
		await new Promise((resolve) => setTimeout(resolve, 600));
		await route.continue();
	});
	await page.getByRole('button', { name: 'Sort by points ascending' }).click();
	await expect(page.locator('[aria-busy="true"]').locator(rows(page))).toHaveCount(3);
	await expect(page.locator('main .kf-skeleton')).toHaveCount(0);
	await expect(page.getByRole('columnheader', { name: /points/ })).toHaveAttribute('aria-sort', 'ascending');
	await expect(page.locator('main [aria-busy="true"]')).toHaveCount(0);
	await page.unroute(reads);

	await page.getByLabel('Search rows').fill('nobody at all');
	await expect(page.getByRole('heading', { name: 'No rows match' })).toBeVisible();
	await expect(page.getByRole('columnheader', { name: /points/ })).toBeVisible();
	await page.getByRole('button', { name: 'Clear search and filters' }).click();
	await expect(rows(page)).toHaveCount(3);
	await expect(page.getByLabel('Search rows')).toHaveValue('');
	await expect(page.getByLabel('Search rows')).toBeFocused();
});

test('a column is renamed and deleted from its menu, rows are added and deleted, and each says so', async ({ page, server }) => {
	const id = await people(server.baseURL, 2);
	await page.goto(`${server.baseURL}/datastores/${id}`);

	await page.getByRole('button', { name: 'Actions for column points' }).click();
	await page.getByRole('menuitem', { name: 'Rename column' }).click();
	const dialog = page.getByRole('dialog');
	const name = dialog.getByLabel('Name');
	await expect(name).toHaveValue('points');
	await name.fill('plan');
	await page.keyboard.press('Enter');
	await expect(name).toHaveAccessibleDescription(/^This table already has a column named “plan”/);
	await expect(name).toBeFocused();
	await name.fill('score');
	await page.keyboard.press('Enter');
	await expect(dialog).toHaveCount(0);
	await expect(toast(page, 'Column renamed to score')).toBeVisible();
	await expect(cell(page, 'score', 1)).toHaveText('1');

	await page.getByRole('button', { name: 'Actions for column joined' }).click();
	await page.getByRole('menuitem', { name: 'Delete column' }).click();
	await dialog.getByRole('button', { name: 'Delete column' }).click();
	await expect(toast(page, 'Column joined deleted')).toBeVisible();
	await expect(page.getByRole('columnheader', { name: /joined/ })).toHaveCount(0);

	await page.getByRole('button', { name: 'Add row' }).click();
	await dialog.getByLabel('name').fill('Grace');
	await dialog.getByRole('button', { name: 'Add row' }).click();
	await expect(toast(page, 'Row added')).toBeVisible();
	await expect(cell(page, 'name', 3)).toHaveText('Grace');
	await expect(page.getByText('3 of 3 rows')).toBeVisible();

	await page.getByRole('checkbox', { name: 'Select row 1', exact: true }).click();
	await page.getByRole('button', { name: 'Delete selected' }).click();
	await dialog.getByRole('button', { name: 'Delete rows' }).click();
	await expect(toast(page, '1 row deleted')).toBeVisible();
	await expect(rows(page)).toHaveCount(2);
	await expect(page.getByText('2 of 2 rows')).toBeVisible();
	await expect(page.getByLabel('Search rows')).toBeFocused();
});

test('a value refused after the reader went on names its own cell and is kept there', async ({ page, server }) => {
	const store = await createDatastore(server.baseURL, uniqueName('E2E Emails'));
	await apiJson(server.baseURL, 'POST', `/datastores/${store.id}/columns`, { name: 'email', type: 'string', unique: true });
	await addColumn(server.baseURL, store.id, 'city', 'string');
	await insertRow(server.baseURL, store.id, { email: 'a@example.com', city: 'Malang' });
	await insertRow(server.baseURL, store.id, { email: 'b@example.com', city: 'Kediri' });
	await page.goto(`${server.baseURL}/datastores/${store.id}`);
	await page.route('**/rows**', async (route) => {
		if (route.request().method() !== 'GET') await new Promise((resolve) => setTimeout(resolve, 500));
		await route.continue();
	});

	await cell(page, 'email', 2).click();
	await page.keyboard.type('a@example.com');
	await cell(page, 'city', 1).click();
	const refused = page.getByTestId('datastore-cell-refused');
	await expect(refused).toContainText('email in row 2 was not saved');
	const city = page.getByRole('textbox', { name: 'Edit city in row 1' });
	await expect(city).toBeFocused();
	await expect(city).not.toHaveAttribute('aria-invalid', 'true');
	await page.keyboard.press('Escape');

	// What was typed is still there to be put right.
	await cell(page, 'email', 2).click();
	const email = page.getByRole('textbox', { name: 'Edit email in row 2' });
	await expect(email).toHaveValue('a@example.com');
	await expect(email).toHaveAttribute('aria-invalid', 'true');
	await expect(refused).toHaveCount(0);
	await email.fill('c@example.com');
	await email.press('Enter');
	await expect(cell(page, 'email', 2)).toHaveText('c@example.com');
	await expect(refused).toHaveCount(0);
});

test('a save that answers after another table was opened paints nothing there', async ({ page, server }) => {
	const first = await people(server.baseURL, 1);
	const second = await people(server.baseURL, 1);
	await page.goto(`${server.baseURL}/datastores/${second}`);
	await expect(cell(page, 'name', 1)).toHaveText('Person 1');
	await page.goto(`${server.baseURL}/datastores/${first}`);
	await cell(page, 'name', 1).click();
	const answered = page.waitForResponse((response) => response.url().includes(`/datastores/${first}/rows`) && response.request().method() !== 'GET');
	await page.route('**/rows**', async (route) => {
		if (route.request().method() !== 'GET') await new Promise((resolve) => setTimeout(resolve, 1500));
		await route.continue();
	});
	await page.keyboard.type('Only in the first');
	await page.keyboard.press('Enter');
	await page.evaluate((path) => {
		const link = Object.assign(document.createElement('a'), { href: path, textContent: 'go' });
		document.body.append(link);
		link.click();
	}, `/datastores/${second}`);
	await expect(cell(page, 'name', 1)).toHaveText('Person 1');
	await answered;
	await page.waitForTimeout(300);
	await expect(cell(page, 'name', 1)).toHaveText('Person 1');
});

test('more than a hundred rows are deleted in one go', async ({ page, server }) => {
	const id = await people(server.baseURL, 110);
	await page.goto(`${server.baseURL}/datastores/${id}`);
	await expect(rows(page)).toHaveCount(50);
	for (const count of [100, 110]) {
		await page.getByRole('button', { name: 'Load more' }).click();
		await expect(rows(page)).toHaveCount(count);
	}
	await page.getByRole('table').getByRole('checkbox').first().click();
	await page.getByRole('button', { name: 'Delete selected' }).click();
	await page.getByRole('dialog').getByRole('button', { name: 'Delete rows' }).click();
	await expect(page.getByRole('dialog')).toHaveCount(0);
	await expect(toast(page, '110 rows deleted')).toBeVisible();
	expect((await listRows(server.baseURL, id)).items).toEqual([]);
});

test('a value that does not fit waits in its cell when another one is opened', async ({ page, server }) => {
	const id = await people(server.baseURL, 2);
	await page.goto(`${server.baseURL}/datastores/${id}`);
	await cell(page, 'points', 1).click();
	await page.keyboard.type('many');
	await cell(page, 'name', 2).click();
	await expect(page.getByRole('textbox', { name: 'Edit name in row 2' })).toBeFocused();
	await expect(page.getByTestId('datastore-cell-refused')).toContainText('points needs a number.');
	await page.keyboard.press('Escape');
	await cell(page, 'points', 1).click();
	await expect(page.getByRole('textbox', { name: 'Edit points in row 1' })).toHaveValue('many');
	await page.keyboard.press('Escape');
	await expect(page.getByTestId('datastore-cell-refused')).toHaveCount(0);
	await expect(cell(page, 'points', 1)).toHaveText('1');
});

test('a CSV file too large for one request is imported from the dialog', async ({ page, server }) => {
	const id = await people(server.baseURL, 0);
	await page.goto(`${server.baseURL}/datastores/${id}`);
	await page.getByRole('button', { name: 'Import', exact: true }).click();
	const dialog = page.getByRole('dialog');
	const text = 'x'.repeat(2000);
	const csv = `name,points\n${Array.from({ length: 3000 }, (_, row) => `P${row} ${text},${row}`).join('\n')}\n`;
	await dialog.locator('input[type=file]').setInputFiles({ name: 'people.csv', mimeType: 'text/csv', buffer: Buffer.from(csv) });
	await dialog.getByRole('button', { name: 'Upload' }).click();
	await expect(dialog).toContainText('3000 rows imported', { timeout: 60_000 });
	await expect(page.getByText('50 of 3000 rows')).toBeVisible();
});
