# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: tests/datastore-grid.spec.ts >> a CSV file too large for one request is imported from the dialog
- Location: tests/datastore-grid.spec.ts:269:1

# Error details

```
Error: expect(locator).toContainText(expected) failed

Locator: getByRole('dialog')
Expected substring: "3000 rows imported"
Received string:    "Import rows Upload a CSV file whose first row names this table's columns. Rows are added only when every row in the file is valid. CSV file   Choose file people.csv The first row must name columns you added to this table. A file with id, createdAt or updatedAt columns can't be imported. a synchronous import takes at most 5242880 bytes; send this file with async=true, which takes up to 16777216  Cancel Upload   Close"
Timeout: 60000ms

Call log:
  - Expect "toContainText" getByRole('dialog') with timeout 60000ms
  - waiting for getByRole('dialog')
    2 × locator resolved to <div id="bits-c22" role="dialog" tabindex="-1" aria-modal="true" data-state="open" data-dialog-content="" data-slot="dialog-content" aria-labelledby="bits-c36" aria-describedby="transfer-description" class="grid grid-cols-[minmax(0,1fr)] max-h-[calc(100dvh-2rem)] max-w-[calc(100%-2rem)] gap-4 overflow-x-hidden overflow-y-auto overscroll-contain rounded-xl bg-popover p-4 text-sm text-popover-foreground shadow-(--kf-shadow-3) data-open:duration-(--kf-dur-panel) data-open:ease-(--kf-ease-out) data-clo…>…</div>
      - unexpected value "Import rows Upload a CSV file whose first row names this table's columns. Rows are added only when every row in the file is valid. CSV file   Choose file people.csv The first row must name columns you added to this table. A file with id, createdAt or updatedAt columns can't be imported.   Cancel Uploading…   Close"
    121 × locator resolved to <div id="bits-c22" role="dialog" tabindex="-1" aria-modal="true" data-state="open" data-dialog-content="" data-slot="dialog-content" aria-labelledby="bits-c36" aria-describedby="transfer-description" class="grid grid-cols-[minmax(0,1fr)] max-h-[calc(100dvh-2rem)] max-w-[calc(100%-2rem)] gap-4 overflow-x-hidden overflow-y-auto overscroll-contain rounded-xl bg-popover p-4 text-sm text-popover-foreground shadow-(--kf-shadow-3) data-open:duration-(--kf-dur-panel) data-open:ease-(--kf-ease-out) data-clo…>…</div>
        - unexpected value "Import rows Upload a CSV file whose first row names this table's columns. Rows are added only when every row in the file is valid. CSV file   Choose file people.csv The first row must name columns you added to this table. A file with id, createdAt or updatedAt columns can't be imported. a synchronous import takes at most 5242880 bytes; send this file with async=true, which takes up to 16777216  Cancel Upload   Close"

```

```yaml
- dialog "Import rows":
  - heading "Import rows" [level=2]
  - text: Upload a CSV file whose first row names this table's columns. Rows are added only when every row in the file is valid. CSV file
  - group:
    - button "CSV file Choose file"
    - text: Choose file people.csv
  - paragraph: The first row must name columns you added to this table. A file with id, createdAt or updatedAt columns can't be imported.
  - alert: a synchronous import takes at most 5242880 bytes; send this file with async=true, which takes up to 16777216
  - button "Cancel"
  - button "Upload"
  - button "Close"
```

# Test source

```ts
  178 | test('a value refused after the reader went on names its own cell and is kept there', async ({ page, server }) => {
  179 | 	const store = await createDatastore(server.baseURL, uniqueName('E2E Emails'));
  180 | 	await apiJson(server.baseURL, 'POST', `/datastores/${store.id}/columns`, { name: 'email', type: 'string', unique: true });
  181 | 	await addColumn(server.baseURL, store.id, 'city', 'string');
  182 | 	await insertRow(server.baseURL, store.id, { email: 'a@example.com', city: 'Malang' });
  183 | 	await insertRow(server.baseURL, store.id, { email: 'b@example.com', city: 'Kediri' });
  184 | 	await page.goto(`${server.baseURL}/datastores/${store.id}`);
  185 | 	await page.route('**/rows**', async (route) => {
  186 | 		if (route.request().method() !== 'GET') await new Promise((resolve) => setTimeout(resolve, 500));
  187 | 		await route.continue();
  188 | 	});
  189 | 
  190 | 	await cell(page, 'email', 2).click();
  191 | 	await page.keyboard.type('a@example.com');
  192 | 	await cell(page, 'city', 1).click();
  193 | 	const refused = page.getByTestId('datastore-cell-refused');
  194 | 	await expect(refused).toContainText('email in row 2 was not saved');
  195 | 	const city = page.getByRole('textbox', { name: 'Edit city in row 1' });
  196 | 	await expect(city).toBeFocused();
  197 | 	await expect(city).not.toHaveAttribute('aria-invalid', 'true');
  198 | 	await page.keyboard.press('Escape');
  199 | 
  200 | 	// What was typed is still there to be put right.
  201 | 	await cell(page, 'email', 2).click();
  202 | 	const email = page.getByRole('textbox', { name: 'Edit email in row 2' });
  203 | 	await expect(email).toHaveValue('a@example.com');
  204 | 	await expect(email).toHaveAttribute('aria-invalid', 'true');
  205 | 	await expect(refused).toHaveCount(0);
  206 | 	await email.fill('c@example.com');
  207 | 	await email.press('Enter');
  208 | 	await expect(cell(page, 'email', 2)).toHaveText('c@example.com');
  209 | 	await expect(refused).toHaveCount(0);
  210 | });
  211 | 
  212 | test('a save that answers after another table was opened paints nothing there', async ({ page, server }) => {
  213 | 	const first = await people(server.baseURL, 1);
  214 | 	const second = await people(server.baseURL, 1);
  215 | 	await page.goto(`${server.baseURL}/datastores/${second}`);
  216 | 	await expect(cell(page, 'name', 1)).toHaveText('Person 1');
  217 | 	await page.goto(`${server.baseURL}/datastores/${first}`);
  218 | 	await cell(page, 'name', 1).click();
  219 | 	const answered = page.waitForResponse((response) => response.url().includes(`/datastores/${first}/rows`) && response.request().method() !== 'GET');
  220 | 	await page.route('**/rows**', async (route) => {
  221 | 		if (route.request().method() !== 'GET') await new Promise((resolve) => setTimeout(resolve, 1500));
  222 | 		await route.continue();
  223 | 	});
  224 | 	await page.keyboard.type('Only in the first');
  225 | 	await page.keyboard.press('Enter');
  226 | 	await page.evaluate((path) => {
  227 | 		const link = Object.assign(document.createElement('a'), { href: path, textContent: 'go' });
  228 | 		document.body.append(link);
  229 | 		link.click();
  230 | 	}, `/datastores/${second}`);
  231 | 	await expect(cell(page, 'name', 1)).toHaveText('Person 1');
  232 | 	await answered;
  233 | 	await page.waitForTimeout(300);
  234 | 	await expect(cell(page, 'name', 1)).toHaveText('Person 1');
  235 | });
  236 | 
  237 | test('more than a hundred rows are deleted in one go', async ({ page, server }) => {
  238 | 	const id = await people(server.baseURL, 110);
  239 | 	await page.goto(`${server.baseURL}/datastores/${id}`);
  240 | 	await expect(rows(page)).toHaveCount(50);
  241 | 	for (const count of [100, 110]) {
  242 | 		await page.getByRole('button', { name: 'Load more' }).click();
  243 | 		await expect(rows(page)).toHaveCount(count);
  244 | 	}
  245 | 	await page.getByRole('table').getByRole('checkbox').first().click();
  246 | 	await page.getByRole('button', { name: 'Delete selected' }).click();
  247 | 	await page.getByRole('dialog').getByRole('button', { name: 'Delete rows' }).click();
  248 | 	await expect(page.getByRole('dialog')).toHaveCount(0);
  249 | 	await expect(toast(page, '110 rows deleted')).toBeVisible();
  250 | 	expect((await listRows(server.baseURL, id)).items).toEqual([]);
  251 | });
  252 | 
  253 | test('a value that does not fit waits in its cell when another one is opened', async ({ page, server }) => {
  254 | 	const id = await people(server.baseURL, 2);
  255 | 	await page.goto(`${server.baseURL}/datastores/${id}`);
  256 | 	await cell(page, 'points', 1).click();
  257 | 	await page.keyboard.type('many');
  258 | 	await cell(page, 'name', 2).click();
  259 | 	await expect(page.getByRole('textbox', { name: 'Edit name in row 2' })).toBeFocused();
  260 | 	await expect(page.getByTestId('datastore-cell-refused')).toContainText('points needs a number.');
  261 | 	await page.keyboard.press('Escape');
  262 | 	await cell(page, 'points', 1).click();
  263 | 	await expect(page.getByRole('textbox', { name: 'Edit points in row 1' })).toHaveValue('many');
  264 | 	await page.keyboard.press('Escape');
  265 | 	await expect(page.getByTestId('datastore-cell-refused')).toHaveCount(0);
  266 | 	await expect(cell(page, 'points', 1)).toHaveText('1');
  267 | });
  268 | 
  269 | test('a CSV file too large for one request is imported from the dialog', async ({ page, server }) => {
  270 | 	const id = await people(server.baseURL, 0);
  271 | 	await page.goto(`${server.baseURL}/datastores/${id}`);
  272 | 	await page.getByRole('button', { name: 'Import', exact: true }).click();
  273 | 	const dialog = page.getByRole('dialog');
  274 | 	const text = 'x'.repeat(2000);
  275 | 	const csv = `name,points\n${Array.from({ length: 3000 }, (_, row) => `P${row} ${text},${row}`).join('\n')}\n`;
  276 | 	await dialog.locator('input[type=file]').setInputFiles({ name: 'people.csv', mimeType: 'text/csv', buffer: Buffer.from(csv) });
  277 | 	await dialog.getByRole('button', { name: 'Upload' }).click();
> 278 | 	await expect(dialog).toContainText('3000 rows imported', { timeout: 60_000 });
      |                       ^ Error: expect(locator).toContainText(expected) failed
  279 | 	await expect(page.getByText('50 of 3000 rows')).toBeVisible();
  280 | });
  281 | 
```