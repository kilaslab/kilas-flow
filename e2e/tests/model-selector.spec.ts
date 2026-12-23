import { test, expect } from '../fixtures';
import { modelChoiceDocument, startModelChoiceStub } from '../helpers/model-choice';
import { startServer } from '../helpers/server';
import { createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';

// Model Selector: a node between several chat models and the agent, whose
// rules choose one for each item.

test('each item is answered by the model its rule names', async ({ page }) => {
	const stub = await startModelChoiceStub();
	const server = await startServer({ stubEndpoint: `127.0.0.1:${stub.port}` });
	try {
		const workflow = await createWorkflow(server.baseURL, modelChoiceDocument('Two models', stub.port));
		await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
		const canvas = page.locator('[data-testid="workflow-canvas"]');
		await expect(canvas.locator('.svelte-flow__node')).toHaveCount(7);
		// Every wire is drawn: none was dropped for a port the canvas lacks.
		await expect(canvas.locator('.svelte-flow__edge')).toHaveCount(6);

		const id = await runWorkflow(server.baseURL, workflow.id);
		const record = await waitForExecution(server.baseURL, id);
		expect(record.status).toBe('succeeded');
		expect(stub.asked).toEqual(['small', 'strong']);
		const agentRun = record.nodeRuns.find((run: any) => run.nodeId === 'agent');
		expect(agentRun.output[0].map((item: any) => item.json.output)).toEqual(['Answered by small.', 'Answered by strong.']);

		// The node's own form: its rules, and one more input when it is told to
		// choose from three.
		await canvas.locator('.svelte-flow__node[data-id="selector"]').click();
		const panel = page.getByRole('region', { name: 'Model Selector properties' });
		await expect(panel).toContainText('Rule 1');
		await expect(panel).toContainText('Rule 2');
		await panel.getByRole('textbox', { name: 'Number of models' }).fill('3');
		await expect(canvas.locator('.svelte-flow__node[data-id="selector"] .svelte-flow__handle.target[data-handleid="model3"]')).toHaveCount(1);
	} finally {
		await server.close();
		await stub.close();
	}
});
