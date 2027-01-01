import type { Locator, Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { addColumn, apiJson, createDatastore, getDatastore, insertRow, listRows, n8nStyleCsv, uniqueName } from '../fixtures/datastore';
import { readFocusRing } from '../helpers/focus-ring';
import { createWorkflow, httpWorkflowDocument, manualWorkflowDocument, runWorkflow, waitForExecution } from '../helpers/seed';

// FEAT-f3hx3a AC2: the dashboard's filters and file fields are the styled
// controls (bits-ui Select, and a file input drawn as a labelled button), and
// every one of them works from the keyboard alone: focus, open, arrows, Enter.
// Each filter is checked against what it drives: the list and, where the page
// keeps its filters there, the URL.

/**
 * Picks `option` in the focused select with the keyboard only: Enter opens the
 * list, Home and ArrowDown walk to the option, Enter picks it. The list
 * closes, focus is back on the trigger and the trigger shows the choice.
 */
async function pickWithKeyboard(page: Page, trigger: Locator, option: string): Promise<void> {
	await expect(trigger).toBeFocused();
	await page.keyboard.press('Enter');
	const listbox = page.getByRole('listbox');
	await expect(listbox).toBeVisible();
	await expect(trigger).toHaveAttribute('aria-expanded', 'true');
	const names = (await listbox.getByRole('option').allTextContents()).map((name) => name.trim());
	const index = names.indexOf(option);
	expect(index, `"${option}" is one of ${JSON.stringify(names)}`).toBeGreaterThanOrEqual(0);
	await page.keyboard.press('Home');
	for (let i = 0; i < index; i += 1) await page.keyboard.press('ArrowDown');
	await expect(listbox.getByRole('option', { name: option, exact: true })).toHaveAttribute('data-highlighted', '');
	await page.keyboard.press('Enter');
	await expect(listbox).toBeHidden();
	await expect(trigger).toBeFocused();
	await expect(trigger).toHaveText(option);
}

/**
 * Presses Tab until `target` has focus: at least once, so the focus is a
 * keyboard focus (and :focus-visible) even when the dialog put it there.
 */
async function tabTo(page: Page, target: Locator, most = 16): Promise<void> {
	for (let i = 0; i < most; i += 1) {
		await page.keyboard.press('Tab');
		if (await target.evaluate((element) => element === document.activeElement)) return;
	}
	await expect(target).toBeFocused();
}

/**
 * Picks `option` with the pointer: the trigger opens the list, a click picks.
 * The list is portalled to the end of the body, so the option is found on the
 * page even when the trigger is in a dialog.
 */
async function pickWithPointer(page: Page, trigger: Locator, option: string): Promise<void> {
	await trigger.click();
	await page.getByRole('option', { name: option, exact: true }).click();
	await expect(page.getByRole('listbox')).toBeHidden();
	await expect(trigger).toHaveText(option);
}

/** The query of the page, for comparing filters written to the URL. */
function query(page: Page): URLSearchParams {
	return new URL(page.url()).searchParams;
}

test('the workflow list filters are styled selects a keyboard drives, and the URL follows', async ({ page, server }) => {
	const alpha = await createWorkflow(server.baseURL, { ...manualWorkflowDocument('Alpha flow'), tags: ['Billing'] });
	await createWorkflow(server.baseURL, { ...manualWorkflowDocument('Beta flow'), tags: ['Ops'] });
	await createWorkflow(server.baseURL, manualWorkflowDocument('Gamma flow'));
	expect((await fetch(`${server.baseURL}/api/v1/workflows/${alpha.id}/activate`, { method: 'POST' })).status).toBe(200);

	await page.goto(`${server.baseURL}/app/workflows`);
	const rows = page.getByRole('list', { name: 'Workflows' }).getByRole('link');
	await expect(rows).toHaveCount(3);
	await expect(page.locator('main select, [role="dialog"] select')).toHaveCount(0);

	const state = page.getByRole('combobox', { name: 'State', exact: true });
	const tag = page.getByRole('combobox', { name: 'Tag', exact: true });
	const sort = page.getByRole('combobox', { name: 'Sort', exact: true });
	await expect(state).toHaveText('All');
	await expect(tag).toHaveText('All tags');
	await expect(sort).toHaveText('Recently updated');

	// Tab from the search box reaches each filter in order.
	await page.getByRole('searchbox', { name: 'Search' }).focus();
	await page.keyboard.press('Tab');
	await expect(state).toBeFocused();
	const ring = await readFocusRing(page);
	expect(ring?.outlineStyle, 'the focused trigger draws the focus ring').toBe('solid');

	await pickWithKeyboard(page, state, 'Active');
	await expect(rows).toHaveCount(1);
	await expect(rows.first()).toContainText('Alpha flow');
	await expect.poll(() => query(page).get('active')).toBe('active');

	// Escape closes the list and changes nothing.
	await page.keyboard.press('ArrowDown');
	await expect(page.getByRole('listbox')).toBeVisible();
	await page.keyboard.press('ArrowDown');
	await page.keyboard.press('Escape');
	await expect(page.getByRole('listbox')).toBeHidden();
	await expect(state).toHaveText('Active');
	expect(query(page).get('active')).toBe('active');

	await pickWithKeyboard(page, state, 'All');
	await expect(rows).toHaveCount(3);
	await expect.poll(() => query(page).has('active')).toBe(false);

	await page.keyboard.press('Tab');
	await expect(tag).toBeFocused();
	await pickWithKeyboard(page, tag, 'Ops');
	await expect(rows).toHaveCount(1);
	await expect(rows.first()).toContainText('Beta flow');
	await expect.poll(() => query(page).get('tag')).toBe('ops');
	await pickWithKeyboard(page, tag, 'All tags');
	await expect(rows).toHaveCount(3);

	await page.keyboard.press('Tab');
	await expect(sort).toBeFocused();
	await pickWithKeyboard(page, sort, 'Name');
	await expect.poll(() => query(page).get('sort')).toBe('name');
	await expect(rows.nth(0)).toContainText('Alpha flow');
	await expect(rows.nth(2)).toContainText('Gamma flow');

	// A linked view opens with its filters shown in the triggers.
	await page.goto(`${server.baseURL}/app/workflows?active=draft&sort=name&tag=OPS`);
	await expect(state).toHaveText('Draft');
	await expect(sort).toHaveText('Name');
	await expect(tag).toHaveText('Ops');
	await expect(rows).toHaveCount(1);

	// AC5: the times line up on the right.
	const updated = page.getByTestId('workflow-updated').first();
	await expect(updated).toHaveText(/Today, \d/);
	await expect(updated).toHaveCSS('text-align', 'right');
	await expect(updated).toHaveCSS('font-variant-numeric', 'tabular-nums');
});

test('the executions filters are styled selects a keyboard drives, and the URL follows', async ({ page, server }) => {
	const ok = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Keyboard OK'));
	// Port 9 is refused (and private), so the HTTP step fails the run.
	const broken = await createWorkflow(server.baseURL, httpWorkflowDocument('E2E Keyboard Broken', 'http://127.0.0.1:9/'));
	await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, ok.id));
	await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, broken.id));

	await page.goto(`${server.baseURL}/executions`);
	const rows = page.locator('[data-testid="open-execution"]');
	await expect(rows).toHaveCount(2);

	const status = page.getByRole('combobox', { name: 'Status', exact: true });
	const workflow = page.getByRole('combobox', { name: 'Workflow', exact: true });
	await expect(status).toHaveText('All statuses');
	await expect(workflow).toHaveValue('All workflows');

	await status.focus();
	await pickWithKeyboard(page, status, 'Failed');
	await expect(rows).toHaveCount(1);
	await expect(rows.first()).toHaveText('E2E Keyboard Broken');
	await expect.poll(() => query(page).get('status')).toBe('failed');

	await pickWithKeyboard(page, status, 'All statuses');
	await expect(rows).toHaveCount(2);
	await expect.poll(() => query(page).has('status')).toBe(false);

	// The workflow filter is typed into: one field, however many workflows.
	await page.keyboard.press('Tab');
	await expect(workflow).toBeFocused();
	await page.keyboard.type('keyboard ok');
	await expect(page.getByRole('listbox').getByRole('option')).toHaveText(['E2E Keyboard OK']);
	await page.keyboard.press('ArrowDown');
	await page.keyboard.press('Enter');
	await expect(workflow).toHaveValue('E2E Keyboard OK');
	await expect(rows).toHaveCount(1);
	await expect(rows.first()).toHaveText('E2E Keyboard OK');
	await expect.poll(() => query(page).get('workflowId')).toBe(ok.id);

	// AC5: the duration column is right-aligned tabular figures.
	const duration = page.getByTestId('execution-duration').first();
	await expect(duration).toHaveCSS('text-align', 'right');
	await expect(duration).toHaveCSS('font-variant-numeric', 'tabular-nums');

	// A shared link shows its filters in the triggers on the first paint.
	await page.goto(`${server.baseURL}/executions?status=failed&workflowId=${broken.id}`);
	await expect(status).toHaveText('Failed');
	await expect(workflow).toHaveValue('E2E Keyboard Broken');
	await expect(rows).toHaveCount(1);
});

test('a workflow\'s Executions status filter is a styled select a keyboard drives', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, httpWorkflowDocument('E2E Keyboard Runs', 'http://127.0.0.1:9/'));
	const failed = await runWorkflow(server.baseURL, workflow.id);
	expect((await waitForExecution(server.baseURL, failed)).status).toBe('failed');

	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}/executions`);
	const cards = page.locator('[data-testid="workflow-run"]');
	await expect(cards).toHaveCount(1);

	const filter = page.getByRole('combobox', { name: 'Show', exact: true });
	await expect(filter).toHaveAttribute('data-testid', 'workflow-runs-status');
	await filter.focus();
	await pickWithKeyboard(page, filter, 'Succeeded');
	await expect(page.getByTestId('workflow-runs-empty')).toContainText('No run of this workflow has that status.');
	await expect(cards).toHaveCount(0);

	await pickWithKeyboard(page, filter, 'Failed');
	await expect(cards).toHaveCount(1);
});

test('the n8n import dialog opens its file picker from the keyboard and maps a called workflow by keyboard', async ({ page, server }) => {
	await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Enrichment'));
	const exported = {
		name: 'Composed from a file',
		nodes: [
			{ id: 'a', name: 'Manual', type: 'n8n-nodes-base.manualTrigger', typeVersion: 1, position: [0, 0], parameters: {} },
			{
				id: 'b',
				name: 'Enrich each',
				type: 'n8n-nodes-base.executeWorkflow',
				typeVersion: 1.2,
				position: [220, 0],
				parameters: {
					workflowId: { __rl: true, mode: 'list', value: 'aBcD1234', cachedResultName: 'Enrichment' },
					mode: 'each',
					options: { waitForSubWorkflow: false }
				}
			}
		],
		connections: { Manual: { main: [[{ node: 'Enrich each', type: 'main', index: 0 }]] } }
	};

	await page.goto(`${server.baseURL}/app/workflows`);
	await page.getByRole('button', { name: 'Import n8n' }).first().click();
	const dialog = page.getByRole('dialog');
	const input = dialog.locator('#import-file');
	await expect(input).toHaveAttribute('type', 'file');
	await expect(dialog.getByTestId('import-file-picker')).toContainText('No file chosen');

	// Tab reaches the hidden input itself; its frame draws the ring.
	await tabTo(page, input);
	const ring = await readFocusRing(page);
	expect(ring?.outlineStyle, 'the file picker frame draws the focus ring').toBe('solid');
	expect(ring?.clippedBy ?? null).toBeNull();

	const chooser = page.waitForEvent('filechooser');
	await page.keyboard.press('Enter');
	await (await chooser).setFiles({ name: 'composed.json', mimeType: 'application/json', buffer: Buffer.from(JSON.stringify(exported)) });
	await expect(dialog.getByTestId('import-file-picker')).toContainText('composed.json');
	await expect(dialog.getByText('Pasting is disabled while a file is chosen')).toBeVisible();

	// The preview lists the called workflow with a styled picker.
	const map = dialog.getByRole('combobox', { name: 'n8n workflow aBcD1234', exact: true });
	await expect(map).toHaveText('Not mapped (imports blocked)');
	await map.focus();
	await pickWithKeyboard(page, map, 'E2E Enrichment');
	await expect(dialog.getByText('Mapped: the call imports pointing at this workflow.')).toBeVisible();
});

test('the CSV import opens its file picker from the keyboard', async ({ page, server }) => {
	const name = uniqueName('E2E Keyboard CSV');
	const store = await createDatastore(server.baseURL, name);
	await addColumn(server.baseURL, store.id, 'email', 'string');
	await addColumn(server.baseURL, store.id, 'score', 'number');

	await page.goto(`${server.baseURL}/datastores/${store.id}`);
	await expect(page.getByRole('heading', { name })).toBeVisible();
	await page.getByRole('button', { name: 'Import' }).click();
	const dialog = page.getByRole('dialog');
	await expect(dialog).toContainText('Import rows');

	const input = dialog.locator('#transfer-file');
	await tabTo(page, input);
	const chooser = page.waitForEvent('filechooser');
	await page.keyboard.press('Space');
	await (await chooser).setFiles({ name: 'rows.csv', mimeType: 'text/csv', buffer: Buffer.from(n8nStyleCsv()) });
	await expect(dialog).toContainText('rows.csv');

	await dialog.getByRole('button', { name: 'Upload' }).click();
	await expect(dialog).toContainText('2 rows');
});

test('the datastore list right-aligns its column counts in tabular figures', async ({ page, server }) => {
	const name = uniqueName('E2E Counts');
	const store = await createDatastore(server.baseURL, name);
	await addColumn(server.baseURL, store.id, 'email', 'string');

	await page.goto(`${server.baseURL}/datastores`);
	const count = page.getByRole('main').getByRole('listitem').filter({ hasText: name }).getByTestId('datastore-column-count');
	await expect(count).toHaveText('1 column');
	await expect(count).toHaveCSS('text-align', 'right');
	await expect(count).toHaveCSS('font-variant-numeric', 'tabular-nums');
});

test('the data table grid\'s row form, filter and column dialog are styled selects', async ({ page, server }) => {
	const target = await createDatastore(server.baseURL, uniqueName('E2E Styled Target'));
	const name = uniqueName('E2E Styled Grid');
	const store = await createDatastore(server.baseURL, name);
	await addColumn(server.baseURL, store.id, 'email', 'string');
	await apiJson(server.baseURL, 'POST', `/datastores/${store.id}/columns`, { name: 'tier', type: 'options', options: ['gold', 'silver'] });
	await insertRow(server.baseURL, store.id, { email: 'ada@example.com', tier: 'gold' });
	await insertRow(server.baseURL, store.id, { email: 'bo@example.com', tier: 'silver' });

	await page.goto(`${server.baseURL}/datastores/${store.id}`);
	await expect(page.getByRole('heading', { name })).toBeVisible();
	const grid = page.getByRole('table');
	await expect(grid).toContainText('ada@example.com');
	await expect(grid).toContainText('bo@example.com');

	// The row form's options field starts on its empty "Choose a value".
	await page.locator('#dashboard-content').getByRole('button', { name: 'Add row' }).click();
	const rowDialog = page.getByRole('dialog');
	await expect(rowDialog.locator('select')).toHaveCount(0);
	const tier = rowDialog.locator('#row-field-tier');
	await expect(tier).toHaveAttribute('role', 'combobox');
	await expect(tier).toHaveAttribute('data-value', '');
	await expect(tier).toHaveText('Choose a value');
	await pickWithPointer(page, tier, 'silver');
	await expect(tier).toHaveAttribute('data-value', 'silver');
	await rowDialog.locator('#row-field-email').fill('cy@example.com');
	await rowDialog.getByRole('button', { name: 'Add row', exact: true }).click();
	await expect(rowDialog).toBeHidden();
	await expect(grid).toContainText('cy@example.com');
	const added = (await listRows(server.baseURL, store.id)).items as Array<{ email: string; tier: string }>;
	expect(added.find((row) => row.email === 'cy@example.com')?.tier).toBe('silver');

	// The filter's column, operator and match are styled selects too.
	await page.getByRole('button', { name: 'Filter', exact: true }).click();
	const panel = page.getByRole('form', { name: 'Row filters' });
	await expect(panel.locator('select')).toHaveCount(0);
	await pickWithPointer(page, panel.getByRole('combobox', { name: 'Column of condition 1', exact: true }), 'tier');
	const operator = panel.getByRole('combobox', { name: 'Operator of condition 1', exact: true });
	await expect(operator).toHaveText('is');
	await pickWithPointer(page, operator, 'is not');
	await panel.getByRole('textbox', { name: 'Value of condition 1', exact: true }).fill('gold');
	await panel.getByRole('button', { name: 'Apply', exact: true }).click();
	await expect(grid).not.toContainText('ada@example.com');
	await expect(grid).toContainText('bo@example.com');
	await expect(grid).toContainText('cy@example.com');

	// A second condition shows the match select; "any" widens the result.
	await panel.getByRole('button', { name: 'Add condition', exact: true }).click();
	const match = panel.getByRole('combobox', { name: 'Rows matching', exact: true });
	await expect(match).toHaveText('all conditions');
	await pickWithPointer(page, panel.getByRole('combobox', { name: 'Column of condition 2', exact: true }), 'email');
	await panel.getByRole('textbox', { name: 'Value of condition 2', exact: true }).fill('ada@example.com');
	await pickWithPointer(page, match, 'any condition');
	await panel.getByRole('button', { name: 'Apply', exact: true }).click();
	await expect(grid).toContainText('ada@example.com');
	await expect(grid).toContainText('bo@example.com');

	// The column dialog's Type and "Points into" are styled selects.
	await page.locator('#dashboard-content').getByRole('button', { name: 'Add column' }).click();
	const columnDialog = page.getByRole('dialog');
	await expect(columnDialog.locator('select')).toHaveCount(0);
	await columnDialog.locator('#column-name').fill('parent');
	await pickWithPointer(page, columnDialog.getByRole('combobox', { name: 'Type', exact: true }), 'Row of another table (reference)');
	const references = columnDialog.getByRole('combobox', { name: 'Points into', exact: true });
	await expect(references).toHaveAttribute('data-value', '');
	await expect(references).toHaveText('Choose a data table');
	await pickWithPointer(page, references, target.name);
	await expect(references).toHaveAttribute('data-value', target.id);
	await columnDialog.getByRole('button', { name: 'Add column', exact: true }).click();
	await expect(columnDialog).toBeHidden();
	await expect
		.poll(async () => {
			const columns = (await getDatastore(server.baseURL, store.id)).columns as Array<{ name: string; type: string; references?: string }>;
			return columns.find((column) => column.name === 'parent') ?? null;
		})
		.toMatchObject({ type: 'reference', references: target.id });
});
