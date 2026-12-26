import { expect, test } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// A line that drops: a run that goes on is not called failed.

const step = (id: string, name: string, type: string, x: number, parameters: Record<string, unknown> = {}) => ({ id, name, type: `kilasflow.${type}`, typeVersion: 1, position: { x, y: 0 }, parameters });
const document = () => ({
	schemaVersion: 1,
	name: 'Save and line',
	nodes: [step('manual', 'Manual Trigger', 'manual', 0), step('slow', 'Slow', 'jsCode', 240, { mode: 'runOnceForAllItems', jsCode: 'await new Promise((resolve) => setTimeout(resolve, 2500)); return items' })],
	connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'slow', port: 'main' } }],
	settings: {}
});
test('looks at a run that get no answer do not end it', async ({ page, server }) => {
	const { id } = await createWorkflow(server.baseURL, document());
	await page.goto(`${server.baseURL}/app/workflows/${id}`);
	let refused = 0;
	await page.route(/\/api\/v1\/executions\/exec_[^/?]+(\?|$)/, async (route) => {
		refused += 1;
		if (refused === 1) return route.abort('internetdisconnected');
		if (refused === 2) return route.fulfill({ status: 502, contentType: 'text/html', body: 'Bad gateway' });
		return route.continue();
	});
	await page.getByTestId('toolbar-run').click();
	const notes = page.getByTestId('canvas-notes');
	await expect(notes).toContainText('No answer from the server');
	await expect(notes).toContainText('Run succeeded', { timeout: 15_000 });
	expect(refused).toBeGreaterThan(2);
	await expect(page.getByTestId('workflow-canvas').locator('.svelte-flow__node[data-id="slow"] [data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');
});
