import { expect, test } from '../fixtures';
import { createWorkflow, listExecutionIds } from '../helpers/seed';

// A webhook is built on what its sender really sends: the editor waits for one
// request, the step is run with it while the next one is still empty, and the
// run is there for that step, after a reload too.
test('one real request becomes the data the next step is built on, over a reload', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Orders',
		nodes: [
			{ id: 'hook', name: 'New order', type: 'kilasflow.webhook', typeVersion: 1, position: { x: 0, y: 0 }, parameters: { httpMethod: 'POST', path: 'orders' } },
			{ id: 'note', name: 'Note it', type: 'kilasflow.set', typeVersion: 1, position: { x: 260, y: 0 }, parameters: {} }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'hook', port: 'main' }, target: { nodeId: 'note', port: 'main' } }],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const step = (id: string) => page.locator(`.svelte-flow__node[data-id="${id}"]`);
	const view = page.getByTestId('node-view');

	await step('hook').dblclick();
	await view.getByTestId('node-view-run-step').click();
	await page.getByTestId('listen-start').click();
	const address = await page.getByTestId('listen-url').innerText();
	const answer = await fetch(address, { method: 'POST', headers: { 'content-type': 'application/json', authorization: 'Bearer hidden' }, body: JSON.stringify({ customer: 'Sari' }) });
	expect(answer.status).toBe(200);
	await expect(page.getByTestId('sample-input-arrived')).toBeVisible();
	expect(await listExecutionIds(server.baseURL, workflow.id)).toHaveLength(0);

	await page.getByRole('button', { name: 'Run with this request' }).click();
	await expect(view.locator('[data-node-view-column="out"]')).toContainText('Sari');
	await expect(view).not.toContainText('Bearer hidden');

	await page.reload();
	await expect(step('hook').locator('[data-run-status="succeeded"]')).toBeVisible();
	await step('note').dblclick();
	await expect(view.locator('[data-node-view-column="in"]')).toContainText('Sari');
	expect(await listExecutionIds(server.baseURL, workflow.id)).toHaveLength(1);
});
