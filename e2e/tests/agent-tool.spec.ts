import { test, expect } from '../fixtures';
import { agentTeamDocument, startAgentTeamStub } from '../helpers/agent-team';
import { startServer } from '../helpers/server';
import { createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';

// AI Agent Tool: an agent that another agent calls. Its inputs are on the
// canvas like an agent's, and a run shows its calls inside the one that
// started them.

test('a specialist has inputs of its own, and its calls are nested in the run’s logs', async ({ page }) => {
	const stub = await startAgentTeamStub();
	const server = await startServer({ stubEndpoint: `127.0.0.1:${stub.port}` });
	try {
		const workflow = await createWorkflow(server.baseURL, agentTeamDocument('A team of two', stub.port));
		await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
		const canvas = page.locator('[data-testid="workflow-canvas"]');
		await expect(canvas.locator('.svelte-flow__node')).toHaveCount(6);
		// Every wire is drawn: none was dropped for a port the canvas lacks.
		await expect(canvas.locator('.svelte-flow__edge')).toHaveCount(5);
		await canvas.locator('.svelte-flow__node[data-id="researcher"]').click();
		await expect(page.getByRole('region', { name: 'Researcher properties' })).toContainText('Task');

		const id = await runWorkflow(server.baseURL, workflow.id);
		const record = await waitForExecution(server.baseURL, id);
		expect(record.status).toBe('succeeded');
		const agentRun = record.nodeRuns.find((run: any) => run.nodeId === 'agent');
		expect(agentRun.output[0][0].json.output).toContain('5 days left');
		expect(agentRun.output[0][0].json.usage.totalTokens).toBe(200);

		await page.goto(`${server.baseURL}/executions/${id}`);
		const rows = page.getByTestId('ai-logs-panel').getByRole('tree', { name: 'Model and tool calls of Shop assistant' }).getByRole('treeitem');
		await expect(rows).toHaveCount(6);
		for (const [index, [text, level]] of [
			['lead', '1'],
			['researcher', '2'],
			['researcher', '3'],
			['calculator', '4'],
			['researcher', '3'],
			['lead', '1']
		].entries()) {
			await expect(rows.nth(index)).toContainText(text);
			await expect(rows.nth(index)).toHaveAttribute('aria-level', level);
		}
	} finally {
		await server.close();
		await stub.close();
	}
});
