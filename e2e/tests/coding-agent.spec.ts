import { readFile } from 'node:fs/promises';

import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { codingAgentDocument, connectedCodingAgentDocument, scriptedCodingAgent } from '../helpers/coding-agent';
import { createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';
import { startServer, type E2EServer } from '../helpers/server';
import { expectSelectValue, listedOptions, pickOption } from '../helpers/styled-select';

// The Coding Agent node on the built binary, in the browser: its fields follow
// the permission, a run shows what the agent did and changed, and a server that
// never switched it on says so. internal/codingagent has the runs themselves.

test.skip(process.platform !== 'linux', 'the kernel confines an agent on Linux only');

const agentNode = (page: Page) => page.locator('[data-testid="workflow-canvas"] .svelte-flow__node[data-id="agent"]');

test.describe('switched on', () => {
	let server: E2EServer;
	test.beforeEach(async () => {
		server = await startServer({ codingAgent: await scriptedCodingAgent() });
	});
	test.afterEach(async () => {
		await server.close();
	});

	test('the fields follow the permission and the agent', async ({ page }) => {
		const workflow = await createWorkflow(server.baseURL, await codingAgentDocument(server.baseURL, 'Coding agent fields'));
		await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
		await agentNode(page).click();
		const panel = page.getByRole('region', { name: 'Fix the cart properties' });
		await expect(panel).toBeVisible();
		await expect(panel.getByText('The agent acts on what it reads')).toBeVisible();

		const permission = panel.getByRole('combobox', { name: 'Permission', exact: true });
		await expectSelectValue(permission, 'edit');
		expect(await listedOptions(page, permission)).toEqual(['Read files', 'Edit files', 'Edit files and run listed commands', 'Edit files and run any command']);
		const commands = panel.getByRole('textbox', { name: 'Allowed commands' });
		await expect(commands).toHaveCount(0);
		await pickOption(page, permission, 'Edit files and run listed commands');
		await commands.fill('npm test');

		await expect(panel.getByRole('combobox', { name: 'Model provider' })).toHaveCount(0);
		await pickOption(page, panel.getByRole('combobox', { name: 'Agent', exact: true }), 'OpenCode');
		await expect(panel.getByRole('combobox', { name: 'Model provider' })).toBeVisible();
	});

	test('a run shows the answer, the files and what the agent did', async ({ page }) => {
		const workflow = await createWorkflow(server.baseURL, await codingAgentDocument(server.baseURL, 'Coding agent run'));
		const id = await runWorkflow(server.baseURL, workflow.id);
		const record = await waitForExecution(server.baseURL, id);
		expect(record.status).toBe('succeeded');
		await page.goto(`${server.baseURL}/executions/${id}`);
		await page.locator('[data-testid="execution-canvas"] .svelte-flow__node').filter({ hasText: 'Fix the cart' }).first().click();
		const inspector = page.getByRole('complementary', { name: 'Node data' });
		await expect(inspector).toContainText('the 14 cart tests pass');
		await expect(inspector).toContainText('src/cart.js');
		await inspector.getByRole('tab', { name: 'Console' }).click();
		const console = inspector.getByRole('tabpanel', { name: 'Console' });
		await expect(console).toContainText('Claude Code started with claude-sonnet-5-6');
		await expect(console).toContainText('npm test');
	});

	test('a chat talks to it, one conversation per session', async () => {
		const example = JSON.parse(await readFile(new URL('../../examples/workflows/coding-agent-chat.json', import.meta.url), 'utf8'));
		const plain = (await codingAgentDocument(server.baseURL, 'unused')) as { nodes: { credentials?: Record<string, string> }[] };
		const [chat, agent] = example.nodes;
		chat.parameters = { ...chat.parameters, public: true };
		agent.credentials = plain.nodes[1].credentials;
		delete agent.parameters.options.repositoryUrl;
		// Every field an item may word, worded by an expression.
		const said = (value: string) => ({ mode: 'expression', value });
		agent.parameters.folder = said('{{ "chat-" + "shop" }}');
		agent.parameters.model = said('{{ "sonnet" }}');
		agent.parameters.options.instructions = said('{{ "Answer " + $json.sessionId }}');
		agent.parameters.options.maxTurns = said('{{ 5 + 5 }}');
		agent.parameters.options.maxBudgetUsd = said('{{ 0.5 }}');
		agent.parameters.options.runTimeoutSeconds = said('{{ "60" }}');
		const workflow = await createWorkflow(server.baseURL, example);
		const activated = await fetch(`${server.baseURL}/api/v1/workflows/${workflow.id}/activate`, { method: 'POST' });
		expect(activated.ok, await activated.clone().text()).toBe(true);
		const listed = await fetch(`${server.baseURL}/api/v1/workflows/${workflow.id}/webhooks`);
		const route = /\/webhook\/[\w-]+/.exec(await listed.text())?.[0];
		expect(route).toBeTruthy();
		const say = async (sessionId: string, chatInput: string) => {
			const answer = await fetch(`${server.baseURL}${route}`, {
				method: 'POST',
				headers: { 'content-type': 'application/json' },
				body: JSON.stringify({ action: 'sendMessage', sessionId, chatInput })
			});
			const text = await answer.text();
			expect(answer.status, text).toBe(200);
			return JSON.parse(text) as { text: string; sessionId: string };
		};
		const first = await say('one', 'Echo first');
		expect(first.text).toBe('You asked: Echo first');
		const second = await say('one', 'Echo second');
		expect(second.text).toBe('You asked: Echo second');
		expect(second.sessionId).toBe(first.sessionId);
		expect((await say('two', 'Echo hello')).sessionId).not.toBe(first.sessionId);
	});

	test('what is connected to it reaches the agent, and its tool calls are logged', async ({ page }) => {
		const workflow = await createWorkflow(server.baseURL, await connectedCodingAgentDocument(server.baseURL, 'Coding agent connected'));
		const first = await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, workflow.id));
		expect(first.status, JSON.stringify(first)).toBe('succeeded');
		const id = await runWorkflow(server.baseURL, workflow.id);
		const second = await waitForExecution(server.baseURL, id);
		expect(second.status).toBe('succeeded');
		// The memory's conversation went on in the agent's own session.
		const session = /cas_[0-9a-f]{32}/;
		expect(session.exec(JSON.stringify(second))?.[0]).toBe(session.exec(JSON.stringify(first))?.[0]);

		await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
		await expect(page.locator('[data-testid="workflow-canvas"] .svelte-flow__node')).toHaveCount(5);
		await page.goto(`${server.baseURL}/executions/${id}`);
		const panel = page.getByTestId('ai-logs-panel');
		await expect(panel).toBeVisible();
		await expect(panel).toContainText('Calculator');

		// The replay names its four ports as the editor does, none over another.
		const labels = page.getByTestId('execution-canvas').locator('[data-attachment-label]');
		await expect(labels).toHaveText(['Memory', 'Tools', 'Skills', 'Output Parser']);
		const boxes = (await Promise.all((await labels.all()).map((label) => label.boundingBox()))).map((box) => {
			if (!box) throw new Error('a port label is not drawn');
			return box;
		});
		boxes.forEach((one, index) => {
			for (const other of boxes.slice(index + 1)) {
				const apart =
					one.x + one.width <= other.x || other.x + other.width <= one.x || one.y + one.height <= other.y || other.y + other.height <= one.y;
				expect(apart, `${JSON.stringify(one)} is over ${JSON.stringify(other)}`).toBe(true);
			}
		});
	});
});

test('a server that never switched it on does not offer it and refuses a run', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, await codingAgentDocument(server.baseURL, 'Coding agent off'));
	const record = await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, workflow.id));
	expect(record.status).toBe('failed');
	expect(JSON.stringify(record)).toContain('its operator switches it on with codingagent.mode');

	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.getByRole('button', { name: 'Add step' }).click();
	const picker = page.getByTestId('node-picker');
	await picker.locator('#node-picker-search').fill('coding agent');
	await expect(picker.getByRole('option', { name: /Coding Agent/ })).toHaveCount(0);
});
