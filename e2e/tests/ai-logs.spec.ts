import { createServer, type Server } from 'node:http';
import { once } from 'node:events';

import { test, expect } from '../fixtures';
import { startServer } from '../helpers/server';
import { createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';

// The AI logs panel (FEAT-ky75b5): the calls an agent made, kept on its node
// run and shown under the canvas on the execution page and in the editor.
//
// A spec of its own: the closest one, workflow-tool-inputs.spec.ts, scripts a
// model the same way but keeps that server private to its file and asserts on
// the Workflow Tool's mapper; nothing in it opens an execution's logs.

/**
 * An OpenAI-compatible endpoint that asks for the calculator once and then
 * answers. It reads the turn from the request, so every run gets both turns.
 */
async function startProvider(): Promise<{ port: number; close: () => Promise<void> }> {
	const server: Server = createServer((request, response) => {
		const chunks: Buffer[] = [];
		request.on('data', (chunk: Buffer) => chunks.push(chunk));
		request.on('end', () => {
			const body = JSON.parse(Buffer.concat(chunks).toString('utf-8') || '{}');
			const answered = (body.messages ?? []).some((message: any) => message.role === 'tool');
			response.writeHead(200, { 'content-type': 'application/json' });
			if (!answered) {
				response.end(
					JSON.stringify({
						choices: [
							{
								message: { role: 'assistant', tool_calls: [{ id: 'call_1', type: 'function', function: { name: 'calculator', arguments: '{"expression":"17 * 23"}' } }] },
								finish_reason: 'tool_calls'
							}
						],
						usage: { prompt_tokens: 20, completion_tokens: 7, total_tokens: 27 }
					})
				);
				return;
			}
			response.end(
				JSON.stringify({
					choices: [{ message: { role: 'assistant', content: '17 times 23 is 391.' }, finish_reason: 'stop' }],
					usage: { prompt_tokens: 31, completion_tokens: 9, total_tokens: 40 }
				})
			);
		});
	});
	server.listen(0, '127.0.0.1');
	await once(server, 'listening');
	const address = server.address();
	if (!address || typeof address === 'string') throw new Error('unable to reserve a port for the scripted model');
	return {
		port: address.port,
		close: async () => {
			server.close();
			await once(server, 'close');
		}
	};
}

// Longer than the log keeps of one text field, so the truncation marker shows.
const longPrompt = `What is 17 * 23? ${'Show your working. '.repeat(600)}`;

test('an agent’s model and tool calls are kept with its run and shown as a tree, live and on replay', async ({ page }) => {
	const provider = await startProvider();
	const server = await startServer({ stubEndpoint: `127.0.0.1:${provider.port}` });
	try {
		const workflow = await createWorkflow(server.baseURL, {
			schemaVersion: 1,
			name: 'Agent With Logs',
			nodes: [
				{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
				{
					id: 'model',
					name: 'Scripted Model',
					type: 'kilasflow.chatModel',
					typeVersion: 1,
					position: { x: 160, y: 240 },
					parameters: { model: 'scripted', baseUrl: `http://127.0.0.1:${provider.port}`, stream: false }
				},
				{ id: 'agent', name: 'Agent', type: 'kilasflow.agent', typeVersion: 1, position: { x: 320, y: 0 }, parameters: { systemMessage: 'Be exact.', prompt: longPrompt } },
				{ id: 'calc', name: 'Sums', type: 'kilasflow.calculatorTool', typeVersion: 1, position: { x: 420, y: 240 }, parameters: { toolName: 'calculator', toolDescription: 'does arithmetic' } }
			],
			connections: [
				{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'agent', port: 'main' } },
				{ id: 'c2', kind: 'ai_languageModel', source: { nodeId: 'model', port: 'model' }, target: { nodeId: 'agent', port: 'model' } },
				{ id: 'c3', kind: 'ai_tool', source: { nodeId: 'calc', port: 'tool' }, target: { nodeId: 'agent', port: 'tools' } }
			],
			settings: {}
		});

		// The record: the calls are on the agent's own node run, in order, the
		// tool under the model call that asked for it.
		const record = await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, workflow.id));
		expect(record.status).toBe('succeeded');
		const agentRun = record.nodeRuns.find((run: any) => run.nodeId === 'agent');
		const entries = agentRun.aiLog.entries;
		expect(entries.map((entry: any) => `${entry.kind}:${entry.name}:${entry.status}`)).toEqual(['model:scripted:completed', 'tool:calculator:completed', 'model:scripted:completed']);
		expect(entries[1].parentId).toBe(entries[0].id);
		expect(entries[0].usage).toEqual({ promptTokens: 20, completionTokens: 7, totalTokens: 27 });
		expect(entries[0].finishReason).toBe('tool_calls');
		expect(typeof entries[0].durationMs).toBe('number');
		expect(entries[0].messages[1].truncated.content).toBeGreaterThan(8192);
		expect(entries[1].output).toBe('{"result":391}');
		expect(record.nodeRuns.find((run: any) => run.nodeId === 'model').aiLog).toBeUndefined();

		// Replay: the panel under the canvas lists the calls as a tree.
		await page.goto(`${server.baseURL}/executions/${record.id}`);
		const panel = page.getByTestId('ai-logs-panel');
		await expect(panel.getByRole('button', { name: /AI logs/ })).toHaveAttribute('aria-expanded', 'true');
		const tree = panel.getByRole('tree', { name: 'Model and tool calls of Agent' });
		const rows = tree.getByRole('treeitem');
		await expect(rows).toHaveCount(3);
		await expect(rows.nth(0)).toContainText('scripted');
		await expect(rows.nth(0)).toContainText('27 tokens');
		await expect(rows.nth(0)).toHaveAttribute('aria-level', '1');
		await expect(rows.nth(0)).toHaveAttribute('aria-expanded', 'true');
		await expect(rows.nth(1)).toContainText('calculator');
		await expect(rows.nth(1)).toHaveAttribute('aria-level', '2');
		// Durations are text on every row.
		for (const index of [0, 1, 2]) await expect(rows.nth(index)).toContainText(/\d+(\.\d+)? (ms|s)/);

		// The first call is shown without a click: its messages, cut to fit
		// the log and saying so with both sizes, and its response.
		const detail = panel.getByTestId('ai-call-detail');
		await expect(detail.getByRole('heading', { name: 'Messages' })).toBeVisible();
		await expect(detail).toContainText('Be exact.');
		await expect(detail.getByTestId('ai-call-truncated').first()).toContainText("Cut to fit the log: the first 8.2 kB of 11 kB is shown.");
		await expect(detail.getByRole('button', { name: 'Show all' }).first()).toHaveAttribute('aria-expanded', 'false');
		await expect(detail).toContainText('Asked for tools');
		await expect(detail).toContainText('27 (20 in, 7 out)');
		await expect(detail).toContainText('tool_calls');

		// The arrow keys walk the tree and the detail follows.
		await rows.nth(0).focus();
		await page.keyboard.press('ArrowDown');
		await expect(rows.nth(1)).toBeFocused();
		await expect(rows.nth(1)).toHaveAttribute('aria-selected', 'true');
		await expect(detail.getByRole('heading', { name: 'Output' })).toBeVisible();
		await expect(detail).toContainText('{"result":391}');
		await expect(detail).toContainText('Sums');
		await page.keyboard.press('ArrowLeft');
		await expect(rows.nth(0)).toBeFocused();
		await page.keyboard.press('ArrowLeft');
		await expect(rows.nth(0)).toHaveAttribute('aria-expanded', 'false');
		await expect(rows).toHaveCount(2);
		await page.keyboard.press('ArrowRight');
		await expect(rows).toHaveCount(3);
		await page.keyboard.press('End');
		await expect(rows.nth(2)).toBeFocused();
		await expect(detail).toContainText('17 times 23 is 391.');
		await expect(detail).toContainText('3 earlier messages were sent too.');

		// The chat model sub-node shows the calls made through it, not the
		// descriptor it handed the agent.
		const canvas = page.locator('[data-testid="execution-canvas"]');
		await canvas.locator('.svelte-flow__node').filter({ hasText: 'Scripted Model' }).first().click();
		const inspector = page.getByRole('complementary', { name: 'Node data' });
		const calls = inspector.getByTestId('sub-node-calls');
		await expect(calls.getByRole('heading', { name: 'Calls to this model' })).toBeVisible();
		await expect(calls.getByRole('treeitem')).toHaveCount(2);
		await expect(inspector.getByText('"$ai"')).toBeHidden();
		await canvas.locator('.svelte-flow__node').filter({ hasText: 'Sums' }).first().click();
		await expect(inspector.getByTestId('sub-node-calls').getByRole('treeitem')).toHaveCount(1);

		// Live: a run from the editor opens the panel with the same tree.
		await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
		const editorPanel = page.getByTestId('ai-logs-panel');
		await expect(editorPanel.getByRole('button', { name: /AI logs/ })).toHaveAttribute('aria-expanded', 'false');
		await page.getByTestId('toolbar-run').click();
		await expect(editorPanel.getByRole('treeitem')).toHaveCount(3);
		await expect(editorPanel.getByRole('button', { name: /AI logs/ })).toContainText('Calls: 3');
		await expect(editorPanel.getByTestId('ai-call-detail')).toContainText('Be exact.');
	} finally {
		await server.close();
		await provider.close();
	}
});
