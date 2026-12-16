import { test, expect } from '../fixtures';
import { createWorkflow, httpWorkflowDocument, manualWorkflowDocument, runWorkflow, waitForExecution } from '../helpers/seed';

// A workflow's Executions tab: the workflow's runs in a list on the left,
// newest first, and the run picked there on the right, as n8n shows a
// workflow's executions. The run on screen lives in the URL (?execution=).

const card = '[data-testid="workflow-run"]';

/** A manual workflow with `count` finished runs, oldest first. */
async function workflowWithRuns(baseURL: string, name: string, count: number): Promise<{ id: string; runs: string[] }> {
	const workflow = await createWorkflow(baseURL, manualWorkflowDocument(name));
	const runs: string[] = [];
	for (let i = 0; i < count; i += 1) {
		const run = await runWorkflow(baseURL, workflow.id);
		await waitForExecution(baseURL, run);
		runs.push(run);
	}
	return { id: workflow.id, runs };
}

function runsURL(workflowId: string, executionId?: string): RegExp {
	const base = `/app/workflows/${workflowId}/executions`;
	return new RegExp(executionId ? `${base}\\?execution=${executionId}$` : `${base}(\\?|$)`);
}

test('the Executions tab lists the workflow\'s runs beside the one picked', async ({ page, server }) => {
	const { id, runs } = await workflowWithRuns(server.baseURL, 'E2E Runs View', 2);
	const [older, newer] = runs;

	await page.goto(`${server.baseURL}/app/workflows/${id}`);
	await page.getByRole('navigation', { name: 'Workflow views' }).getByRole('link', { name: 'Executions' }).click();

	// The newest run opens on its own and is written into the URL.
	await expect(page).toHaveURL(runsURL(id, newer));
	const cards = page.locator(card);
	await expect(cards).toHaveCount(2);
	await expect(cards.nth(0)).toHaveAttribute('data-run-id', newer);
	await expect(cards.nth(0)).toHaveAttribute('aria-current', 'true');
	await expect(cards.nth(0)).toContainText('Succeeded in');
	await expect(page.getByTestId('execution-detail')).toContainText(newer);
	await expect(page.getByRole('navigation', { name: 'Workflow views' }).getByRole('link', { name: 'Executions' })).toHaveAttribute('aria-current', 'page');

	// Picking the older run moves the pane, the URL and the highlight.
	await cards.nth(1).click();
	await expect(page).toHaveURL(runsURL(id, older));
	await expect(cards.nth(1)).toHaveAttribute('aria-current', 'true');
	await expect(cards.nth(0)).not.toHaveAttribute('aria-current', 'true');
	await expect(page.getByTestId('execution-detail')).toContainText(older);
	await expect(page.getByTestId('open-execution-page')).toHaveAttribute('href', `/executions/${older}`);
	// The pane shows the run's canvas, as the execution page does.
	await expect(page.getByTestId('execution-detail').locator('.svelte-flow__node').first()).toBeVisible();

	// A reload opens the same run.
	await page.reload();
	await expect(page.getByTestId('execution-detail')).toContainText(older);
	await expect(page.locator(card).nth(1)).toHaveAttribute('aria-current', 'true');

	// And the Editor tab goes back to the canvas.
	await page.getByRole('navigation', { name: 'Workflow views' }).getByRole('link', { name: 'Editor' }).click();
	await expect(page).toHaveURL(new RegExp(`/app/workflows/${id}$`));
});

test('a new run joins the list without taking the pane from the run being read', async ({ page, server }) => {
	const { id, runs } = await workflowWithRuns(server.baseURL, 'E2E Runs Poll', 1);
	const [first] = runs;

	await page.goto(`${server.baseURL}/app/workflows/${id}/executions`);
	await expect(page).toHaveURL(runsURL(id, first));
	await expect(page.locator(card)).toHaveCount(1);

	const second = await runWorkflow(server.baseURL, id);
	await waitForExecution(server.baseURL, second);

	// Auto-refresh polls every few seconds; the new run lands on top.
	await expect(page.locator(card)).toHaveCount(2, { timeout: 20_000 });
	await expect(page.locator(card).nth(0)).toHaveAttribute('data-run-id', second);
	await expect(page).toHaveURL(runsURL(id, first));
	await expect(page.locator(card).nth(1)).toHaveAttribute('aria-current', 'true');
	await expect(page.getByTestId('execution-detail')).toContainText(first);
});

test('deleting the run on screen moves to the next older one', async ({ page, server }) => {
	const { id, runs } = await workflowWithRuns(server.baseURL, 'E2E Runs Delete', 2);
	const [older, newer] = runs;

	await page.goto(`${server.baseURL}/app/workflows/${id}/executions?execution=${newer}`);
	await expect(page.getByTestId('execution-detail')).toContainText(newer);
	await page.getByTestId('delete-execution').click();
	await page.getByRole('dialog').getByRole('button', { name: 'Delete execution' }).click();

	await expect(page).toHaveURL(runsURL(id, older));
	await expect(page.locator(card)).toHaveCount(1);
	await expect(page.locator(card).nth(0)).toHaveAttribute('data-run-id', older);
	await expect(page.getByTestId('execution-detail')).toContainText(older);
	const gone = await fetch(`${server.baseURL}/api/v1/executions/${newer}`);
	expect(gone.status).toBe(404);
});

test('a retry from the pane opens the new run in the list', async ({ page, server }) => {
	const { id, runs } = await workflowWithRuns(server.baseURL, 'E2E Runs Retry', 1);
	const [original] = runs;

	await page.goto(`${server.baseURL}/app/workflows/${id}/executions`);
	await expect(page.getByTestId('execution-detail')).toContainText(original);
	await expect(page).toHaveURL(runsURL(id, original));
	await page.getByTestId('retry-execution').click();
	await page.getByRole('menuitem', { name: 'Retry with original workflow' }).click();

	await expect(page).not.toHaveURL(runsURL(id, original));
	const retry = new URL(page.url()).searchParams.get('execution')!;
	expect(retry).toBeTruthy();
	await expect(page.locator(card)).toHaveCount(2);
	await expect(page.locator(card).nth(0)).toHaveAttribute('data-run-id', retry);
	await expect(page.locator(card).nth(0)).toHaveAttribute('aria-current', 'true');
	await expect(page.getByTestId('retry-of').getByRole('link')).toHaveAttribute('href', `/executions/${original}`);
	await expect(page.locator(card).nth(0)).toContainText('Retry');
	// The retry's card updates in place once the run finishes, without a reload.
	await waitForExecution(server.baseURL, retry);
	await expect(page.locator(card).nth(0)).toContainText(/Succeeded in .*Retry/, { timeout: 20_000 });
});

test('the status filter narrows the list and the pane follows it', async ({ page, server }) => {
	// Port 9 is refused (and private), so the HTTP step fails the run.
	const workflow = await createWorkflow(server.baseURL, httpWorkflowDocument('E2E Runs Filter', 'http://127.0.0.1:9/'));
	const failed = await runWorkflow(server.baseURL, workflow.id);
	expect((await waitForExecution(server.baseURL, failed)).status).toBe('failed');

	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}/executions`);
	await expect(page).toHaveURL(runsURL(workflow.id, failed));
	await expect(page.locator(card).nth(0)).toContainText('Failed in');

	const filter = page.getByTestId('workflow-runs-status');
	// Wide enough to show "All statuses" whole, beside Auto-refresh or above it.
	expect((await filter.boundingBox())!.width).toBeGreaterThanOrEqual(112);
	// A styled select (FEAT-f3hx3a): the trigger opens the list, an option
	// picks. dashboard-styled-controls.spec.ts drives it from the keyboard.
	await filter.click();
	await page.getByRole('option', { name: 'Succeeded', exact: true }).click();
	await expect(filter).toHaveText('Succeeded');
	await expect(page.getByTestId('workflow-runs-empty')).toContainText('No run of this workflow has that status.');
	await expect(page.locator(card)).toHaveCount(0);
	// The failed run is not in the filtered list, so the pane lets it go.
	await expect(page).toHaveURL(runsURL(workflow.id));
	await expect(page.getByTestId('execution-detail')).toHaveCount(0);

	await filter.click();
	await page.getByRole('option', { name: 'Failed', exact: true }).click();
	await expect(page.locator(card)).toHaveCount(1);
	await expect(page).toHaveURL(runsURL(workflow.id, failed));
	await expect(page.getByTestId('execution-detail')).toContainText(failed);
});

test('a workflow with no runs says so and points at the editor', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Runs Empty'));

	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}/executions`);
	const empty = page.getByTestId('workflow-runs-empty');
	await expect(empty).toContainText('No executions yet');
	await expect(empty.getByRole('link', { name: 'Open editor' })).toHaveAttribute('href', `/app/workflows/${workflow.id}`);
	await expect(page.getByTestId('execution-detail')).toHaveCount(0);
});

test('the workspace list filtered to one workflow links its Executions view', async ({ page, server }) => {
	const { id } = await workflowWithRuns(server.baseURL, 'E2E Runs Link', 1);

	await page.goto(`${server.baseURL}/executions?workflowId=${id}`);
	await expect(page.getByTestId('open-workflow-runs')).toHaveAttribute('href', `/app/workflows/${id}/executions`);
});
