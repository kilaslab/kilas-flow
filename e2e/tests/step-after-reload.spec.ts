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

// The last run is the editor's to build on only where its trigger leads.
test('Execute step runs a step the last trigger does not lead to', async ({ page, server }) => {
	const step = (id: string, y: number) => ({ id, name: id, type: 'kilasflow.jsCode', typeVersion: 1, position: { x: 240, y }, parameters: { jsCode: `return [{ json: { ran: '${id}' } }];` } });
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Two starts',
		nodes: [
			{ id: 'manual', name: 'Manual', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 }, parameters: {} },
			{ id: 'hook', name: 'Order', type: 'kilasflow.webhook', typeVersion: 1, position: { x: 0, y: 240 }, parameters: { httpMethod: 'POST', path: 'order' } },
			step('first', 0),
			step('second', 240)
		],
		connections: [
			{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'first', port: 'main' } },
			{ id: 'c2', kind: 'main', source: { nodeId: 'hook', port: 'main' }, target: { nodeId: 'second', port: 'main' } }
		],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	for (const id of ['first', 'second', 'first']) {
		await page.locator(`.svelte-flow__node[data-id="${id}"]`).dblclick();
		const view = page.getByTestId('node-view');
		await view.getByRole('button', { name: `Execute step ${id}` }).click();
		await expect(view.locator('[data-node-view-column="out"]')).toContainText(id);
		await page.keyboard.press('Escape');
		await expect(view).toBeHidden();
	}
	const ids = await listExecutionIds(server.baseURL, workflow.id);
	expect(ids).toHaveLength(3);
	for (const id of ids) expect((await waitForExecution(server.baseURL, id)).status).toBe('succeeded');
});
