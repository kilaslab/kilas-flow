import { test, expect } from '../fixtures';
import { reviewedAgentDocument, startReviewedAgentStub } from '../helpers/reviewed-agent';
import { startServer } from '../helpers/server';
import { createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';

// Human Review: an agent's tool runs only after a person has said yes. The
// person goes from the run to the page and back, and the agent goes on with
// what they answered.

test('a person allows or refuses an agent’s tool from the run', async ({ page }) => {
	const stub = await startReviewedAgentStub();
	const server = await startServer({ stubEndpoint: `127.0.0.1:${stub.port}` });
	try {
		const workflow = await createWorkflow(server.baseURL, reviewedAgentDocument('Refunds with a yes', stub.port));

		for (const { button, note, ends, refunds } of [
			{ button: 'Reject', note: 'Offer a new kettle first', ends: 'I have not refunded order 1042', refunds: 0 },
			{ button: 'Approve', note: '', ends: 'Order 1042 is refunded', refunds: 1 }
		]) {
			const id = await runWorkflow(server.baseURL, workflow.id);
			await page.goto(`${server.baseURL}/executions/${id}`);

			// The run says what it asks, and the log which call waits.
			const card = page.getByTestId('waiting-question');
			await expect(card).toContainText('refund_order');
			await expect(card).toContainText('250000');
			const tree = page.getByTestId('ai-logs-panel').getByRole('tree', { name: 'Model and tool calls of Shop assistant' });
			await expect(tree.getByRole('treeitem')).toHaveCount(2);
			await expect(tree.getByRole('treeitem').nth(1)).toContainText('refund_order');
			expect(stub.refunds()).toBe(0);

			const [review] = await Promise.all([page.waitForEvent('popup'), card.getByRole('link', { name: 'Review' }).click()]);
			await expect(review.locator('body')).toContainText('250000');
			if (note) await review.getByLabel('Reason, if you say no (optional)').fill(note);
			await review.getByRole('button', { name: button }).click();
			await expect(review.getByRole('button', { name: button })).toHaveCount(0);
			await review.close();

			const record = await waitForExecution(server.baseURL, id);
			expect(record.status).toBe('succeeded');
			expect(stub.refunds()).toBe(refunds);
			const agentRuns = record.nodeRuns.filter((run: any) => run.nodeId === 'agent');
			expect(agentRuns).toHaveLength(1);
			expect(JSON.stringify(agentRuns[0].output)).toContain(ends);
			expect(agentRuns[0].aiLog.entries.map((entry: any) => `${entry.kind}:${entry.status}`)).toEqual(['model:completed', 'tool:completed', 'model:completed']);
			if (note) expect(agentRuns[0].aiLog.entries[1].output).toContain(note);

			// The page the person came from has gone on by itself.
			await expect(card).toHaveCount(0);
			await expect(tree.getByRole('treeitem')).toHaveCount(3);
		}
	} finally {
		await server.close();
		await stub.close();
	}
});

test('the editor shows the question of a run it started', async ({ page }) => {
	const stub = await startReviewedAgentStub();
	const server = await startServer({ stubEndpoint: `127.0.0.1:${stub.port}` });
	try {
		const workflow = await createWorkflow(server.baseURL, reviewedAgentDocument('Refunds in the editor', stub.port));
		await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
		await expect(page.locator('[data-testid="workflow-canvas"] .svelte-flow__node')).toHaveCount(6);
		await page.getByTestId('toolbar-run').click();
		const asking = page.getByTestId('logs-dock').getByTestId('run-question');
		await expect(asking).toContainText('Waiting for a decision');
		await expect(asking).toContainText('250000');
		const [review] = await Promise.all([page.waitForEvent('popup'), asking.getByRole('link', { name: 'Review' }).click()]);
		await review.getByRole('button', { name: 'Approve' }).click();
		// Answered, the run goes on and the question leaves the editor.
		await expect(asking).toHaveCount(0);
		await expect.poll(() => stub.refunds()).toBe(1);
	} finally {
		await server.close();
		await stub.close();
	}
});
