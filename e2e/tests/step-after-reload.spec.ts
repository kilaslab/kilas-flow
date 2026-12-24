import { expect, test } from '../fixtures';
import { createWorkflow, listExecutionIds, waitForExecution } from '../helpers/seed';

// After a reload the editor no longer knows how the last run started, and the
// server does: "Execute step" still runs on the request that run was given.
test('Execute step after a reload still has the request the workflow was run with', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Greets by name',
		nodes: [
			{ id: 'hook', name: 'Order', type: 'kilasflow.webhook', typeVersion: 1, position: { x: 0, y: 0 }, parameters: { httpMethod: 'POST', path: 'order' } },
			{ id: 'greet', name: 'Greet', type: 'kilasflow.jsCode', typeVersion: 1, position: { x: 240, y: 0 }, parameters: { jsCode: 'return [{ json: { hello: $input.first().json.body?.name ?? "nobody" } }];' } }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'hook', port: 'main' }, target: { nodeId: 'greet', port: 'main' } }],
		settings: {}
	});
	const greet = page.locator('.svelte-flow__node[data-id="greet"]');
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.getByTestId('toolbar-run').click();
	const request = page.getByRole('dialog');
	await request.getByRole('textbox', { name: 'Request (JSON)' }).fill('{"headers": {"authorization": "Bearer secret"}, "body": {"name": "Sari"}}');
	await request.getByRole('button', { name: 'Run with this request' }).click();
	await expect(greet.locator('[data-run-status="succeeded"]')).toBeVisible();

	await page.reload();
	await greet.dblclick();
	const view = page.getByTestId('node-view');
	await view.getByRole('button', { name: 'Execute step Greet' }).click();
	await expect(view.locator('[data-node-view-column="out"]')).toContainText('Sari');
	await expect(view.locator('[data-node-view-column="in"]')).not.toContainText('Bearer secret');
	if (process.env.KILASFLOW_SHOTS) await page.screenshot({ path: `${process.env.KILASFLOW_SHOTS}/step-after-reload.png` });

	const ids = await listExecutionIds(server.baseURL, workflow.id);
	expect(ids).toHaveLength(2);
	const step = await waitForExecution(server.baseURL, ids[0]);
	expect(step).toMatchObject({ status: 'succeeded', destinationNodeId: 'greet', triggerNodeId: 'hook' });
});
