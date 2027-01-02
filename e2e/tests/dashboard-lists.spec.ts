import { test, expect } from '../fixtures';
import { createWorkflow, manualWorkflowDocument, runWorkflow, waitForExecution } from '../helpers/seed';

// The dashboard's list surfaces, end to end. The executions page reads its
// listing lazily by cursor, says how much of it is loaded, and keeps
// auto-refreshing the newest page without disturbing the pages the user
// already loaded; the workflows page drains its whole listing and therefore
// counts over all of it.
//
// PAGE mirrors EXECUTIONS_PAGE_LIMIT in
// web/src/lib/dashboard/execution-list.ts: the page asks the API for 50 rows a
// page (twice the server default of 25, half the API maximum of 100), so the
// seeded history is derived from it rather than hard-coded.
const PAGE = 50;

// One link per rendered row: the workflow name that opens the run. A row of a
// retry carries a second link to the run it retries, so the rows are counted by
// the link's own name rather than by where it points.
const rowLink = '[data-testid="open-execution"]';

/** One manual workflow plus `count` queued runs of it, seeded over the API. */
async function seedRuns(baseURL: string, count: number): Promise<void> {
	const workflow = await createWorkflow(baseURL, manualWorkflowDocument('E2E Paged History'));
	for (let i = 0; i < count; i += 1) {
		await runWorkflow(baseURL, workflow.id);
	}
}

test('the executions list pages by cursor and says what it holds', async ({ page, server }) => {
	await seedRuns(server.baseURL, PAGE + 10);

	await page.goto(`${server.baseURL}/executions`);
	const links = page.locator(rowLink);

	await expect(page.getByText(`Showing the newest ${PAGE} executions. More are available.`, { exact: true })).toBeVisible();
	await expect(links).toHaveCount(PAGE);

	await page.getByRole('button', { name: 'Load more' }).click();

	await expect(page.getByText(`Showing all ${PAGE + 10} executions.`, { exact: true })).toBeVisible();
	await expect(links).toHaveCount(PAGE + 10);
	await expect(page.getByRole('button', { name: /Load more|Loading/ })).toHaveCount(0);
});

test('a run is opened from its row, retried, filtered by start date and deleted', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Row Actions'));
	const ids: string[] = [];
	for (let i = 0; i < 3; i += 1) {
		const id = await runWorkflow(server.baseURL, workflow.id);
		await waitForExecution(server.baseURL, id);
		ids.push(id);
	}

	// The narrowest desktop width: every column fits, so nothing scrolls
	// sideways.
	await page.setViewportSize({ width: 1024, height: 800 });
	await page.goto(`${server.baseURL}/executions?workflowId=${workflow.id}`);
	const links = page.locator(rowLink);
	await expect(links).toHaveCount(3);
	const frame = page.locator('[data-slot="table-container"]');
	expect(await frame.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
	// The id is one copy away, in the row's menu, instead of in every row.
	await expect(page.getByText(ids[2], { exact: true })).toHaveCount(0);
	await page.getByTestId('execution-actions').first().click();
	await expect(page.getByRole('menuitem', { name: 'Copy execution ID' })).toBeVisible();
	await page.keyboard.press('Escape');

	// The row's controls stay inside the frame at the widths the audit named.
	for (const width of [1280, 1600]) {
		await page.setViewportSize({ width, height: 900 });
		const menu = page.getByTestId('execution-actions').first();
		await expect(menu).toBeInViewport({ ratio: 1 });
		const [box, bounds] = [await menu.boundingBox(), await frame.boundingBox()];
		expect(box!.x + box!.width).toBeLessThanOrEqual(bounds!.x + bounds!.width);
	}

	// The workflow name is the keyboard's way in; the rest of the row is the
	// pointer's.
	await links.first().focus();
	await page.keyboard.press('Enter');
	await expect(page).toHaveURL(new RegExp(`/executions/${ids[2]}$`));
	await page.goBack();
	await page.getByRole('cell', { name: 'Manual' }).first().click();
	await expect(page).toHaveURL(new RegExp(`/executions/${ids[2]}$`));
	await page.goBack();

	// A retry is queued from the row's menu and names the run it retries.
	await page.getByTestId('execution-actions').first().click();
	await page.getByRole('menuitem', { name: 'Retry with current workflow' }).click();
	await expect(page.getByText('Retry queued.')).toBeVisible();
	await expect(links).toHaveCount(4);
	await expect(page.getByTestId('retry-of')).toHaveCount(1);
	await expect(page.getByTestId('retry-of')).toHaveAttribute('href', `/executions/${ids[2]}`);

	// The start-date filter is in the URL and narrows on the server: nothing
	// started tomorrow, and a range that runs backwards is refused in place.
	const day = (offset: number) => {
		const date = new Date();
		date.setDate(date.getDate() + offset);
		return `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, '0')}-${String(date.getDate()).padStart(2, '0')}`;
	};
	await page.getByLabel('Started from').fill(day(1));
	await expect(page).toHaveURL(new RegExp(`from=${day(1)}`));
	await expect(page.getByText('No executions match these filters')).toBeVisible();
	await page.getByLabel('Started until').fill(day(-1));
	await expect(page.getByText('"Started until" is earlier than "Started from".')).toBeVisible();
	await page.getByLabel('Started from').fill(day(0));
	await page.getByLabel('Started until').fill(day(0));
	await expect(links).toHaveCount(4);

	// Bulk delete says how many runs it removes before it removes them.
	await page.getByLabel('Select every loaded execution').check();
	await expect(page.getByText('4 selected')).toBeVisible();
	await page.getByTestId('delete-selected-executions').click();
	const dialog = page.getByRole('dialog');
	await expect(dialog.getByRole('heading', { name: 'Delete 4 executions?' })).toBeVisible();
	await dialog.getByRole('button', { name: 'Delete 4 executions' }).click();
	await expect(page.getByText('4 executions deleted.')).toBeVisible();
	await expect(links).toHaveCount(0);
	const remaining = await fetch(`${server.baseURL}/api/v1/executions?workflowId=${workflow.id}`).then((response) => response.json());
	expect(remaining.items).toEqual([]);
});

test('the execution page retries on either revision, links the run it retries and deletes', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Detail Actions'));
	const original = await runWorkflow(server.baseURL, workflow.id);
	await waitForExecution(server.baseURL, original);

	await page.goto(`${server.baseURL}/executions/${original}`);
	await page.getByTestId('retry-execution').click();
	await page.getByRole('menuitem', { name: 'Retry with original workflow' }).click();

	// The retry is a run of its own, opened as soon as it is queued.
	await expect(page).not.toHaveURL(new RegExp(`/executions/${original}$`));
	await expect(page.getByTestId('retry-of').getByRole('link')).toHaveAttribute('href', `/executions/${original}`);
	const retry = page.url().split('/').pop()!;
	await waitForExecution(server.baseURL, retry);
	await page.reload();

	await page.getByTestId('delete-execution').click();
	await page.getByRole('dialog').getByRole('button', { name: 'Delete execution' }).click();
	await expect(page).toHaveURL(/\/executions$/);
	const gone = await fetch(`${server.baseURL}/api/v1/executions/${retry}`);
	expect(gone.status).toBe(404);
});

test('the editor links to its own workflow\'s executions', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Editor Link'));
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(page.getByTestId('open-executions')).toHaveAttribute('href', `/app/workflows/${workflow.id}/executions`);
	// Editor | Executions read as two views of the workflow, one click each way.
	const tabs = page.getByRole('navigation', { name: 'Workflow views' });
	await expect(tabs.getByRole('link', { name: 'Editor' })).toHaveAttribute('aria-current', 'page');
	await tabs.getByRole('link', { name: 'Executions' }).click();
	await expect(page).toHaveURL(new RegExp(`/app/workflows/${workflow.id}/executions`));
	const back = page.getByRole('navigation', { name: 'Workflow views' });
	await expect(back.getByRole('link', { name: 'Executions' })).toHaveAttribute('aria-current', 'page');
	await back.getByRole('link', { name: 'Editor' }).click();
	await expect(page).toHaveURL(new RegExp(`/app/workflows/${workflow.id}$`));
});

test('auto-refresh keeps working while more pages exist', async ({ page, server }) => {
	await seedRuns(server.baseURL, PAGE + 10);

	await page.goto(`${server.baseURL}/executions`);
	const links = page.locator(rowLink);

	// count() does not auto-wait: without the visibility check first it reads 0
	// while the skeleton is still up. The count is then read rather than
	// assumed, so this fails for the right reason on a tree that loads only one
	// server page.
	await expect(links.first()).toBeVisible();
	const initial = await links.count();
	expect(initial).toBeGreaterThan(0);

	// One more run over the API: the poll must pick it up even though the list
	// still has a cursor (the tenant holds more runs than one page).
	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Poll Target'));
	await runWorkflow(server.baseURL, workflow.id);

	await expect(links).toHaveCount(initial + 1, { timeout: 20_000 });
	await expect(page.getByRole('button', { name: 'Load more' })).toBeVisible();
});

test('auto-refresh does not cut a list that was loaded to its end', async ({ page, server }) => {
	await seedRuns(server.baseURL, PAGE + 10);

	await page.goto(`${server.baseURL}/executions`);
	const links = page.locator(rowLink);

	// The list is loaded to its end only when the page says so: the loop runs
	// until the completion line is on screen, which is the one string the page
	// renders only while it holds every row. The absence of the button is not
	// that signal — it is also absent before the first page has painted
	// (isVisible()/count() do not auto-wait) and after a "Load more" failed,
	// where the page swaps it for a retry notice. The first ended the loop with
	// nothing loaded, the second with 50 of 60 rows — the flake the delta
	// review caught — and both then failed on the count below.
	const more = page.getByRole('button', { name: 'Load more' });
	const pager = page.getByRole('button', { name: /Load more|Loading/ });
	const retryMore = page.getByRole('button', { name: 'Try again' });
	const complete = page.getByText(`Showing all ${PAGE + 10} executions.`, { exact: true });

	// The first page must be on screen before the loop starts, so a pre-paint
	// read can never be mistaken for the end of the list.
	await expect(more).toBeVisible();
	await expect(async () => {
		if (await more.isVisible()) await more.click();
		// A page that failed leaves its own retry affordance behind. Pressing
		// it is the page's recovery, not a loosened assertion: a second page
		// that truly cannot be fetched keeps this loop red until toPass gives
		// up, and the count below is still read from the rendered rows.
		if (await retryMore.isVisible()) await retryMore.click();
		await expect(complete).toBeVisible({ timeout: 1_000 });
	}).toPass({ timeout: 30_000 });

	const total = await links.count();
	expect(total).toBe(PAGE + 10);

	// With the list loaded to its end a poll must not shrink it back to the
	// first server page: the new run joins the top and the older rows stay.
	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Complete Target'));
	await runWorkflow(server.baseURL, workflow.id);

	await expect(links).toHaveCount(total + 1, { timeout: 20_000 });
	await expect(pager).toHaveCount(0);
});

test('auto-refresh pauses while the tab is hidden and resumes when it is shown', async ({ page, server }) => {
	await seedRuns(server.baseURL, 3);

	await page.goto(`${server.baseURL}/executions`);
	const links = page.locator(rowLink);
	await expect(links).toHaveCount(3);

	// Headless Chromium cannot background a tab, so the page's own view of
	// visibility is stubbed: the same document.hidden read and the same
	// visibilitychange event the browser would send.
	const setHidden = (hidden: boolean) =>
		page.evaluate((value: boolean) => {
			Object.defineProperty(document, 'hidden', { configurable: true, get: () => value });
			document.dispatchEvent(new Event('visibilitychange'));
		}, hidden);

	await setHidden(true);

	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Hidden Target'));
	await runWorkflow(server.baseURL, workflow.id);

	// Proving a timer did NOT fire can only be done by letting its 5 s interval
	// pass: a deliberate exception to this suite's no-fixed-sleep convention.
	await page.waitForTimeout(6_500);
	await expect(links).toHaveCount(3);

	// Showing the tab again must re-arm the poll: on a tree that read
	// document.hidden non-reactively, polling is dead for good by now.
	await setHidden(false);
	await expect(links).toHaveCount(4, { timeout: 20_000 });
});

test('auto-refresh keeps running after a poll that finds nothing new', async ({ page, server }) => {
	await seedRuns(server.baseURL, 3);

	await page.goto(`${server.baseURL}/executions`);
	const links = page.locator(rowLink);
	await expect(links).toHaveCount(3);

	// Two full poll intervals with nothing new. The chain survives a quiet poll
	// only because refreshHead's `finally` bumps `pollTurn`, which the poll
	// `effect` reads: with that read gone the effect arms one timer, the empty
	// poll changes nothing else the effect depends on, and auto-refresh stops
	// for good. Proving the chain re-armed can only be done by letting the real
	// 5 s intervals elapse — the same deliberate exception to this suite's
	// no-fixed-sleep convention the hidden-tab test above makes.
	await page.waitForTimeout(12_000);
	await expect(links).toHaveCount(3);

	// A run created after those idle polls must still reach the top: only a
	// re-armed poll can pick it up, so this fails when the chain is broken.
	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Idle Poll Target'));
	await runWorkflow(server.baseURL, workflow.id);

	await expect(links).toHaveCount(4, { timeout: 8_000 });
});

test('the workflows heading counts the workspace and the list header counts the search', async ({ page, server }) => {
	for (const name of ['Alpha flow', 'Beta flow', 'Gamma flow']) {
		await createWorkflow(server.baseURL, manualWorkflowDocument(name));
	}

	await page.goto(`${server.baseURL}/app/workflows`);

	// The heading states the workspace total, and must keep stating it while a
	// search narrows the list: printing the filtered count under "in this
	// workspace" made a search look like the workspace itself had shrunk.
	await expect(page.getByText('3 in this workspace', { exact: true })).toBeVisible();

	await page.getByRole('searchbox', { name: 'Search' }).fill('Alpha');

	await expect(page.getByText('3 in this workspace', { exact: true })).toBeVisible();
	// The list header is where the narrowed count belongs, as shown-of-total.
	// Three workflows fit one page, so the bottom pager does not render and
	// this string is unique on the page.
	await expect(page.getByText('1 of 3 workflows · page 1 of 1', { exact: true })).toBeVisible();
});

// The empty workflow list is the first screen of a new instance (FEAT-p01rcw):
// it offers the bundled samples, and "Use this" makes one the user's own draft
// and opens it in the editor.
test('an empty workspace offers the bundled samples and opens the one that is used', async ({ page, server }) => {
	await page.goto(`${server.baseURL}/app/workflows`);

	await expect(page.getByRole('heading', { name: 'Or start from a sample' })).toBeVisible();
	for (const title of ['Run it by hand', 'Answer an HTTP call', 'Chat with a local model']) {
		await expect(page.getByRole('button', { name: `Use this ${title}` })).toBeVisible();
	}

	await page.getByRole('button', { name: 'Use this Answer an HTTP call' }).click();

	await page.waitForURL(/\/app\/workflows\/[^/?]+$/);
	await expect(page.getByRole('button', { name: 'Greeting webhook' })).toBeVisible();

	// The samples belong to the empty state only: a workspace that holds a
	// workflow lists it and offers none.
	await page.goto(`${server.baseURL}/app/workflows`);
	await expect(page.getByText('1 in this workspace', { exact: true })).toBeVisible();
	await expect(page.getByRole('heading', { name: 'Or start from a sample' })).toHaveCount(0);
});

// Import from a URL reads the export in the browser and sends it through the
// same import request as a file or a paste, so the address is stubbed here the
// way a raw file host answers: the JSON, readable cross-origin.
test('the import dialog fetches an n8n export from a URL', async ({ page, server }) => {
	const exported = {
		name: 'Fetched flow',
		nodes: [
			{ id: '1', name: 'Start', type: 'n8n-nodes-base.manualTrigger', typeVersion: 1, position: [0, 0], parameters: {} }
		],
		connections: {}
	};
	await page.route('https://exports.example.test/flow.json', (route) =>
		route.fulfill({ json: exported, headers: { 'access-control-allow-origin': '*' } })
	);
	await page.route('https://exports.example.test/missing.json', (route) =>
		route.fulfill({ status: 404, body: 'not found', headers: { 'access-control-allow-origin': '*' } })
	);

	await page.goto(`${server.baseURL}/app/workflows`);
	await page.getByRole('button', { name: 'Import n8n' }).first().click();
	const dialog = page.getByRole('dialog');
	const address = dialog.getByLabel('Or fetch it from a URL');

	await address.fill('https://exports.example.test/missing.json');
	await dialog.getByRole('button', { name: 'Import workflow' }).click();
	await expect(dialog.getByRole('alert')).toHaveText('The address answered 404. Check the link and retry.');

	await address.fill('https://exports.example.test/flow.json');
	await dialog.getByRole('button', { name: 'Import workflow' }).click();
	await expect(dialog.getByRole('heading', { name: 'Imported Fetched flow' })).toBeVisible();
});

// The Help menu (FEAT-p01rcw): the documentation, what's new read from the
// CHANGELOG.md the build was made with, and the version the server reports.
test('the Help menu links the documentation, shows what is new and names the running version', async ({ page, server }) => {
	await page.goto(`${server.baseURL}/app/workflows`);
	const health = (await (await page.request.get(`${server.baseURL}/api/v1/health`)).json()) as { version: string };

	await page.getByRole('button', { name: 'Help' }).click();
	await expect(page.getByRole('menuitem', { name: 'Documentation' })).toHaveAttribute('href', 'https://kilaslab.github.io/kilas-flow');
	await expect(page.getByRole('menuitem', { name: 'API reference' })).toHaveAttribute('href', '/docs');
	await expect(page.getByText(`Version ${health.version}`, { exact: true })).toBeVisible();

	await page.getByRole('menuitem', { name: "What's new" }).click();
	const dialog = page.getByRole('dialog', { name: "What's new" });
	// The newest section is whatever the CHANGELOG holds now: an [Unreleased]
	// with only fixes has no Added heading, so any Keep a Changelog heading does.
	await expect(dialog.getByRole('heading', { name: /^(Added|Changed|Deprecated|Removed|Fixed|Security)$/ }).first()).toBeVisible();
	await expect(dialog.getByRole('listitem').first()).not.toBeEmpty();
	await expect(dialog.getByRole('link', { name: 'Full changelog' }).first()).toHaveAttribute('href', /CHANGELOG\.md$/);
});

// FEAT-tjcr13: a refused form says so under the field it is about, in words,
// and forgets it when the field is edited. It sits beside the list specs
// because these are the dialogs those lists open; no spec covered the schedule
// form before.
test('the schedule form puts each refusal under its field and clears it on edit', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Scheduled'));

	await page.goto(`${server.baseURL}/schedules`);
	await page.getByRole('button', { name: 'New schedule' }).click();
	const dialog = page.getByRole('dialog');
	const cron = dialog.getByLabel('Cron expression');
	const picker = dialog.getByRole('combobox', { name: 'Workflow', exact: true });

	// The rule is on screen before anything is submitted, and it is the
	// parser's rule: five fields, or six with seconds first. The zone has its
	// own field (FEAT-3t112f), and a form with nothing to schedule says so
	// before it is submitted.
	await expect(cron).toHaveAccessibleDescription(/Five fields: minute, hour, day of month, month, day of week\. Seconds can go first as a sixth\./);
	await expect(dialog.getByRole('combobox', { name: 'Time zone', exact: true })).toHaveValue('UTC');
	await expect(picker).toHaveValue('');
	await expect(picker).toHaveAccessibleDescription(/No workflow is activated yet/);

	// The audit's input. The only workflow is not activated, so it cannot be
	// chosen: two fields are refused at once, and focus lands on the first.
	await cron.fill('every day at 9');
	await dialog.getByRole('button', { name: 'Save schedule' }).click();
	await expect(cron).toHaveAttribute('aria-invalid', 'true');
	await expect(cron).toHaveAccessibleDescription(/^A cron expression needs 5 fields, or 6 with seconds first\. This one has 4\./);
	await expect(picker).toHaveAttribute('aria-invalid', 'true');
	await expect(picker).toHaveAccessibleDescription(/^Choose the workflow this schedule runs\./);
	await expect(picker).toBeFocused();
	// A field's error is read with the field, so nothing is also a live region.
	await expect(dialog.getByRole('alert')).toHaveCount(0);
	await expect(dialog).not.toContainText('422');

	// Editing a field forgets that field's error and leaves the other alone.
	await cron.fill('0 9 * * 1-5');
	await expect(cron).not.toHaveAttribute('aria-invalid', 'true');
	await expect(picker).toHaveAttribute('aria-invalid', 'true');
	await dialog.getByRole('button', { name: 'Cancel' }).click();

	// What only the server can know comes back located on the same field. The
	// workflow is activated first so the form has nothing of its own to refuse.
	const activated = await fetch(`${server.baseURL}/api/v1/workflows/${workflow.id}/activate`, { method: 'POST' });
	expect(activated.status).toBe(200);
	await page.reload();
	await page.getByRole('button', { name: 'New schedule' }).click();
	// The one activated workflow is the only thing to schedule, so it is chosen.
	await expect(picker).toHaveValue('E2E Scheduled');
	await cron.fill('0 99 * * *');
	await dialog.getByRole('button', { name: 'Save schedule' }).click();
	await expect(cron).toHaveAccessibleDescription(/^Cron expression is not valid: end of range \(99\) above maximum \(23\)/);
	await expect(cron).toBeFocused();
	await expect(dialog).not.toContainText('422');
	await expect(dialog.getByRole('alert')).toHaveCount(0);

	await cron.fill('0 9 * * 1-5');
	await expect(dialog.locator('[data-field-error]')).toHaveCount(0);
	await dialog.getByRole('button', { name: 'Save schedule' }).click();
	await expect(dialog).toBeHidden();
	await expect(page.getByRole('list', { name: 'Schedules' }).getByText('At 09:00, Monday to Friday · UTC')).toBeVisible();
});

// FEAT-3t112f: the picker is searched, not scrolled, and offers only what can
// be scheduled; the expression is read back in words with its next runs, both
// from the server's parser; and the zone is a field that writes the TZ= prefix.
test('the schedule form searches activated workflows and previews the cron in its zone', async ({ page, server }) => {
	for (const name of ['E2E Daily Report', 'E2E Nightly Sync']) {
		const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument(name));
		expect((await fetch(`${server.baseURL}/api/v1/workflows/${workflow.id}/activate`, { method: 'POST' })).status).toBe(200);
	}
	await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Draft'));

	await page.goto(`${server.baseURL}/schedules`);
	await page.getByRole('button', { name: 'New schedule' }).click();
	const dialog = page.getByRole('dialog');
	const picker = dialog.getByRole('combobox', { name: 'Workflow', exact: true });
	const zone = dialog.getByRole('combobox', { name: 'Time zone', exact: true });
	const cron = dialog.getByLabel('Cron expression');
	const preview = dialog.locator('[data-schedule-preview]');

	// Two activated workflows: nothing is chosen for the reader. A workflow
	// that is not activated is listed, named as such, and cannot be chosen.
	await expect(picker).toHaveValue('');
	await picker.fill('draft');
	const draft = page.getByRole('option', { name: 'E2E Draft (not activated)' });
	await expect(draft).toBeVisible();
	await expect(draft).toBeDisabled();
	await picker.fill('night');
	await expect(page.getByRole('listbox').getByRole('option')).toHaveCount(1);
	await picker.press('ArrowDown');
	await picker.press('Enter');
	await expect(picker).toHaveValue('E2E Nightly Sync');

	// The server's reading: the sentence, and three runs labelled with the zone.
	await cron.fill('0 9 * * 1-5');
	await expect(preview).toContainText('At 09:00, Monday to Friday');
	const runs = preview.getByRole('listitem');
	await expect(runs).toHaveCount(3);
	await expect(runs.first()).toContainText(/09:00.*UTC$/);

	await zone.fill('jakarta');
	await page.getByRole('option', { name: 'Asia/Jakarta' }).click();
	await expect(zone).toHaveValue('Asia/Jakarta');
	await expect(runs.first()).toContainText(/09:00.*GMT\+7$/);

	// A refusal is the parser's own sentence, shown while typing.
	await cron.fill('0 99 * * 1-5');
	await expect(preview).toContainText('end of range (99) above maximum (23)');
	await expect(preview).not.toContainText('422');

	// A pasted prefix moves to the zone field, so the zone lives in one place.
	await cron.fill('TZ=Asia/Tokyo 0 9 * * 1-5');
	await expect(cron).toHaveValue('0 9 * * 1-5');
	await expect(zone).toHaveValue('Asia/Tokyo');
	await zone.fill('jakarta');
	await page.getByRole('option', { name: 'Asia/Jakarta' }).click();

	await dialog.getByRole('button', { name: 'Save schedule' }).click();
	await expect(dialog).toBeHidden();
	const row = page.getByRole('list', { name: 'Schedules' }).getByRole('listitem').filter({ hasText: 'E2E Nightly Sync' });
	// The row says the schedule in words, in its zone, with the cron on hover.
	await expect(row).toContainText(/At 09:00, Monday to Friday\s+·\s+Asia\/Jakarta/);
	// The list says whose clock its times are on.
	await expect(row).toContainText(/Next \w{3}, .*(GMT|UTC|[A-Z]{2,5})/);

	// Editing takes the stored expression apart again.
	await row.getByRole('button', { name: 'Edit' }).click();
	await expect(cron).toHaveValue('0 9 * * 1-5');
	await expect(zone).toHaveValue('Asia/Jakarta');
	await expect(picker).toBeDisabled();
	await expect(picker).toHaveValue('E2E Nightly Sync');
});

// FEAT-a3dwj2: the Overview is the server's counts for the workspace. A new
// install has nothing to count and is led to its first workflow instead of
// being shown a board of zeroes.
test('the Overview leads an empty workspace to its first workflow and counts a used one', async ({ page, server }) => {
	await page.goto(`${server.baseURL}/overview`);
	await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible();
	await expect(page.getByRole('heading', { name: 'Nothing to summarise yet' })).toBeVisible();
	await expect(page.locator('[data-overview-figures]')).toHaveCount(0);
	await page.getByRole('link', { name: 'Go to workflows' }).click();
	await expect(page).toHaveURL(/\/app\/workflows$/);
	await expect(page.getByRole('heading', { name: 'Or start from a sample' })).toBeVisible();

	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Counted'));
	await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Counted Draft'));
	expect((await fetch(`${server.baseURL}/api/v1/workflows/${workflow.id}/activate`, { method: 'POST' })).status).toBe(200);
	await runWorkflow(server.baseURL, workflow.id);
	await runWorkflow(server.baseURL, workflow.id);
	await expect
		.poll(async () => ((await (await fetch(`${server.baseURL}/api/v1/overview`)).json()) as { executions: { succeeded: number } }).executions.succeeded)
		.toBe(2);

	// Reached from the sidebar, where it is the current section.
	await page.getByRole('navigation', { name: 'Workspace navigation' }).getByRole('link', { name: 'Overview' }).click();
	await expect(page.getByRole('navigation', { name: 'Workspace navigation' }).getByRole('link', { name: 'Overview' })).toHaveAttribute('aria-current', 'page');

	// Every figure is text beside its label, and a link to the list it counts.
	const runs = page.locator('[data-overview-figures="executions"]');
	await expect(runs.getByRole('link', { name: '2 Succeeded' })).toHaveAttribute('href', '/executions?status=succeeded');
	await expect(runs.getByRole('link', { name: '0 Failed' })).toBeVisible();
	const workspace = page.locator('[data-overview-figures="workspace"]');
	await expect(workspace.getByRole('link', { name: /^2 Workflows.*1 of them active$/ })).toHaveAttribute('href', '/app/workflows');
	await expect(workspace.getByRole('link', { name: /^0 Credentials$/ })).toBeVisible();
	await expect(page.getByText('No execution has failed in the last 24 hours.')).toBeVisible();
});

// FEAT-a3dwj2: system, light or dark from the sidebar, by keyboard, remembered
// by the browser and on the page before its first paint.
test('the theme choice applies at once and is already there on the next load', async ({ page, server }) => {
	const theme = () => page.evaluate(() => document.documentElement.getAttribute('data-theme'));
	const pageBackground = () => page.evaluate(() => getComputedStyle(document.body).backgroundColor);

	await page.goto(`${server.baseURL}/app/workflows`);
	// A browser that never chose is on the dark default, with no attribute.
	expect(await theme()).toBeNull();
	const dark = await pageBackground();

	const trigger = page.locator('aside').getByRole('button', { name: 'Theme: Dark' });
	await trigger.focus();
	await page.keyboard.press('Enter');
	const options = page.getByRole('menuitemradio');
	await expect(options).toHaveText(['System', 'Light', 'Dark']);
	await expect(page.getByRole('menuitemradio', { name: 'Dark' })).toHaveAttribute('aria-checked', 'true');
	// The menu moves focus to an item of its own once it has opened. Focusing
	// Light before that has happened loses the race: the menu then takes focus
	// back and Enter picks its item (System) instead.
	await expect(page.locator('[role="menuitemradio"]:focus')).toHaveCount(1);
	const light = page.getByRole('menuitemradio', { name: 'Light' });
	await light.focus();
	await expect(light).toBeFocused();
	await page.keyboard.press('Enter');

	await expect.poll(theme).toBe('light');
	expect(await pageBackground()).not.toBe(dark);
	await expect(page.locator('aside').getByRole('button', { name: 'Theme: Light' })).toBeVisible();

	// The next load: the attribute is on <html> before any module has run.
	await page.addInitScript(() => {
		document.addEventListener('readystatechange', () => {
			if (document.readyState === 'interactive') {
				(window as unknown as { __themeAtParse: string | null }).__themeAtParse = document.documentElement.getAttribute('data-theme');
			}
		});
	});
	await page.reload();
	expect(await page.evaluate(() => (window as unknown as { __themeAtParse: string | null }).__themeAtParse)).toBe('light');
	await expect(page.locator('aside').getByRole('button', { name: 'Theme: Light' })).toBeVisible();

	// System follows the viewer, and keeps following while the page is open.
	await page.emulateMedia({ colorScheme: 'dark' });
	await page.locator('aside').getByRole('button', { name: 'Theme: Light' }).click();
	await page.getByRole('menuitemradio', { name: 'System' }).click();
	await expect.poll(theme).toBe('dark');
	await page.emulateMedia({ colorScheme: 'light' });
	await expect.poll(theme).toBe('light');
});

// A page for something that is not there offers the way back to its list: a
// retry cannot bring it back (FEAT-tjcr13). The workflow editor already did.
for (const missing of [
	{ path: '/app/workflows/wf_doesnotexist', heading: 'This workflow does not exist', back: 'Back to workflows', list: '/app/workflows' },
	{ path: '/app/workflows/wf_doesnotexist/executions', heading: 'This workflow does not exist', back: 'Back to workflows', list: '/app/workflows' },
	{ path: '/executions/exec_doesnotexist', heading: 'This execution does not exist', back: 'Back to executions', list: '/executions' },
	{ path: '/datastores/ds_doesnotexist', heading: 'This data table does not exist', back: 'Back to data tables', list: '/datastores' }
]) {
	test(`${missing.path} offers the way back instead of a retry`, async ({ page, server }) => {
		await page.goto(`${server.baseURL}${missing.path}`);
		await expect(page.getByRole('heading', { name: missing.heading })).toBeVisible();
		await expect(page.getByRole('button', { name: 'Try again' })).toHaveCount(0);
		await expect(page.locator('#dashboard-content')).not.toContainText('404');
		await page.getByRole('link', { name: missing.back }).click();
		await expect(page).toHaveURL(`${server.baseURL}${missing.list}`);
	});
}

test('a workflow renamed and switched on in the list opens as it is now', async ({ page, server }) => {
	await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Opened Before'));
	await page.goto(`${server.baseURL}/app/workflows`);
	const row = (name: string) => page.getByRole('link', { name });
	await row('E2E Opened Before').click();
	await expect(page.getByTestId('workflow-title')).toHaveText('E2E Opened Before');
	await page.getByRole('link', { name: 'All workflows' }).click();

	await page.getByRole('button', { name: 'Actions for E2E Opened Before' }).click();
	await page.getByRole('menuitem', { name: 'Rename' }).click();
	await page.getByRole('dialog').getByLabel('Workflow name').fill('E2E Renamed Since');
	await page.getByRole('dialog').getByRole('button', { name: 'Rename' }).click();
	await expect(row('E2E Renamed Since')).toBeVisible();
	await page.getByTestId('workflow-active-switch').click();
	await expect(page.getByTestId('workflow-active-switch')).toHaveAttribute('aria-checked', 'true');

	await row('E2E Renamed Since').click();
	await expect(page.getByTestId('workflow-title')).toHaveText('E2E Renamed Since');
	await expect(page.getByTestId('editor-active-switch')).toHaveAttribute('aria-checked', 'true');
	// And the next save is based on the newest revision, not refused as somebody else's change.
	await page.getByTestId('toolbar-add-step').click();
	await page.keyboard.type('No Operation');
	await page.keyboard.press('Enter');
	await page.keyboard.press('ControlOrMeta+s');
	await expect(page.getByTestId('toolbar-save')).toBeDisabled();
	await expect(page.getByRole('button', { name: 'Reload theirs' })).toHaveCount(0);
});
