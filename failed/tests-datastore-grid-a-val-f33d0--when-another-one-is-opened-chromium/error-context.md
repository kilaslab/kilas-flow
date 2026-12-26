# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: tests/datastore-grid.spec.ts >> a value that does not fit waits in its cell when another one is opened
- Location: tests/datastore-grid.spec.ts:253:1

# Error details

```
Error: expect(locator).toContainText(expected) failed

Locator: getByTestId('datastore-cell-refused')
Expected substring: "points needs a number."
Timeout: 10000ms
Error: element(s) not found

Call log:
  - Expect "toContainText" getByTestId('datastore-cell-refused') with timeout 10000ms
  - waiting for getByTestId('datastore-cell-refused')

```

```yaml
- button "Skip to content"
- complementary:
  - link "KilasFlow":
    - /url: /app/workflows
  - button "Collapse sidebar" [expanded]
  - navigation "Workspace navigation":
    - link "Overview":
      - /url: /overview
    - link "Workflows":
      - /url: /app/workflows
    - link "Executions":
      - /url: /executions
    - link "Schedules":
      - /url: /schedules
    - link "Credentials":
      - /url: /credentials
    - link "Data tables":
      - /url: /datastores
    - link "API":
      - /url: /apis
    - link "Settings":
      - /url: /settings
  - button "Help"
  - 'button "Theme: Dark"': Theme Dark
  - combobox "Language": English
- navigation "Breadcrumb":
  - list:
    - listitem: Data tables
    - listitem "E2E People 9ce455dd"
- main:
  - link "Data tables":
    - /url: /datastores
  - heading "E2E People 9ce455dd" [level=1]
  - paragraph: 5 columns
  - button "Import"
  - button "Export"
  - button "Create REST API"
  - button "Add row"
  - button "Add column"
  - text: Search rows
  - searchbox "Search rows"
  - button "Filter"
  - status: 2 of 2 rows
  - table "Rows in E2E People 9ce455dd":
    - caption: Rows in E2E People 9ce455dd
    - rowgroup:
      - row "Select all rows on this page Sort by id ascending Sort by name ascending · string Actions for column name Sort by points ascending · number Actions for column points Sort by active ascending · boolean Actions for column active Sort by plan ascending · options Actions for column plan Sort by joined ascending · datetime Actions for column joined Sort by createdAt ascending Sort by updatedAt ascending":
        - columnheader "Select all rows on this page":
          - checkbox "Select all rows on this page"
        - columnheader "Sort by id ascending":
          - button "Sort by id ascending": id
        - columnheader "Sort by name ascending · string Actions for column name":
          - button "Sort by name ascending": name
          - text: · string
          - button "Actions for column name"
        - columnheader "Sort by points ascending · number Actions for column points":
          - button "Sort by points ascending": points
          - text: · number
          - button "Actions for column points"
        - columnheader "Sort by active ascending · boolean Actions for column active":
          - button "Sort by active ascending": active
          - text: · boolean
          - button "Actions for column active"
        - columnheader "Sort by plan ascending · options Actions for column plan":
          - button "Sort by plan ascending": plan
          - text: · options
          - button "Actions for column plan"
        - columnheader "Sort by joined ascending · datetime Actions for column joined":
          - button "Sort by joined ascending": joined
          - text: · datetime
          - button "Actions for column joined"
        - columnheader "Sort by createdAt ascending":
          - button "Sort by createdAt ascending": createdAt
        - columnheader "Sort by updatedAt ascending":
          - button "Sort by updatedAt ascending": updatedAt
    - rowgroup:
      - 'row "Select row 1 id 1 Edit name in row 1: Person 1 Edit points in row 1: 1 Edit active in row 1: false Edit plan in row 1: free Edit joined in row 1: Jan 5, 09:30:00 AM createdAt Dec 26, 05:34:24 PM updatedAt Dec 26, 05:34:24 PM"':
        - cell "Select row 1":
          - checkbox "Select row 1"
        - cell "id 1":
          - button "id 1" [disabled]: "1"
        - 'cell "Edit name in row 1: Person 1"':
          - 'button "Edit name in row 1: Person 1"': Person 1
        - 'cell "Edit points in row 1: 1"':
          - 'button "Edit points in row 1: 1"': "1"
        - 'cell "Edit active in row 1: false"':
          - 'button "Edit active in row 1: false"': "false"
        - 'cell "Edit plan in row 1: free"':
          - 'button "Edit plan in row 1: free"': free
        - 'cell "Edit joined in row 1: Jan 5, 09:30:00 AM"':
          - 'button "Edit joined in row 1: Jan 5, 09:30:00 AM"': Jan 5, 09:30:00 AM
        - cell "createdAt Dec 26, 05:34:24 PM":
          - button "createdAt Dec 26, 05:34:24 PM" [disabled]: Dec 26, 05:34:24 PM
        - cell "updatedAt Dec 26, 05:34:24 PM":
          - button "updatedAt Dec 26, 05:34:24 PM" [disabled]: Dec 26, 05:34:24 PM
      - 'row "Select row 2 id 2 Person 2 Edit points in row 2: 2 Edit active in row 2: false Edit plan in row 2: free Edit joined in row 2: Jan 5, 09:30:00 AM createdAt Dec 26, 05:34:24 PM updatedAt Dec 26, 05:34:24 PM"':
        - cell "Select row 2":
          - checkbox "Select row 2"
        - cell "id 2":
          - button "id 2" [disabled]: "2"
        - cell "Person 2":
          - textbox "Edit name in row 2": Person 2
        - 'cell "Edit points in row 2: 2"':
          - 'button "Edit points in row 2: 2"': "2"
        - 'cell "Edit active in row 2: false"':
          - 'button "Edit active in row 2: false"': "false"
        - 'cell "Edit plan in row 2: free"':
          - 'button "Edit plan in row 2: free"': free
        - 'cell "Edit joined in row 2: Jan 5, 09:30:00 AM"':
          - 'button "Edit joined in row 2: Jan 5, 09:30:00 AM"': Jan 5, 09:30:00 AM
        - cell "createdAt Dec 26, 05:34:24 PM":
          - button "createdAt Dec 26, 05:34:24 PM" [disabled]: Dec 26, 05:34:24 PM
        - cell "updatedAt Dec 26, 05:34:24 PM":
          - button "updatedAt Dec 26, 05:34:24 PM" [disabled]: Dec 26, 05:34:24 PM
- region "Notifications alt+T"
```

# Test source

```ts
  160 | 	await expect(page.getByRole('columnheader', { name: /joined/ })).toHaveCount(0);
  161 | 
  162 | 	await page.getByRole('button', { name: 'Add row' }).click();
  163 | 	await dialog.getByLabel('name').fill('Grace');
  164 | 	await dialog.getByRole('button', { name: 'Add row' }).click();
  165 | 	await expect(toast(page, 'Row added')).toBeVisible();
  166 | 	await expect(cell(page, 'name', 3)).toHaveText('Grace');
  167 | 	await expect(page.getByText('3 of 3 rows')).toBeVisible();
  168 | 
  169 | 	await page.getByRole('checkbox', { name: 'Select row 1', exact: true }).click();
  170 | 	await page.getByRole('button', { name: 'Delete selected' }).click();
  171 | 	await dialog.getByRole('button', { name: 'Delete rows' }).click();
  172 | 	await expect(toast(page, '1 row deleted')).toBeVisible();
  173 | 	await expect(rows(page)).toHaveCount(2);
  174 | 	await expect(page.getByText('2 of 2 rows')).toBeVisible();
  175 | 	await expect(page.getByLabel('Search rows')).toBeFocused();
  176 | });
  177 | 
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
> 260 | 	await expect(page.getByTestId('datastore-cell-refused')).toContainText('points needs a number.');
      |                                                           ^ Error: expect(locator).toContainText(expected) failed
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
  278 | 	await expect(dialog).toContainText('3000 rows imported', { timeout: 60_000 });
  279 | 	await expect(page.getByText('50 of 3000 rows')).toBeVisible();
  280 | });
  281 | 
```