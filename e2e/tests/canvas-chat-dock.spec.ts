import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { chatAgentWorkflowDocument, startScriptedModel } from '../helpers/scripted-model';
import { operatorKey, startServer } from '../helpers/server';
import { askingChatWorkflowDocument, blockedChatWorkflowDocument, chatWorkflowDocument, createWorkflow, respondToChatWorkflowDocument } from '../helpers/seed';

// The dock under the canvas (FEAT-rwitwa): the Chat Trigger's test chat on
// the left, the run it started on the right. editor-chat.spec.ts keeps what a
// chat message does (the request, the markdown, a refusal, saving first);
// this spec is the dock around it — how it opens, the session, the message
// actions, ↑ recall, the logs, and the layout it remembers.
//
// Most cases use chatWorkflowDocument, whose Reply node echoes the message:
// every reply is the message itself, which is what the assertions read.

type RunBody = { triggerNodeId?: string; input?: { action?: string; sessionId?: string; chatInput?: string } };

/** Every run the page asks for, in order: a chat message is one. */
function recordRuns(page: Page, workflowId: string): RunBody[] {
	const runs: RunBody[] = [];
	page.on('request', (request) => {
		if (request.method() === 'POST' && request.url().includes(`/workflows/${workflowId}/run`)) runs.push(request.postDataJSON() as RunBody);
	});
	return runs;
}

function messages(page: Page) {
	return page.getByTestId('workflow-chat-messages');
}

/**
 * Waits for the reply in flight to finish. A run's replies are counted once it
 * is over: until then a Respond to Chat message may already show (as a live
 * bubble) while the run goes on, and a message sent meanwhile is not sent.
 */
async function settled(page: Page): Promise<void> {
	await expect(messages(page).getByTestId('workflow-chat-pending')).toHaveCount(0, { timeout: 30_000 });
}

/** Sends `text` from the input and waits for the `replies`th reply. */
async function send(page: Page, text: string, replies: number): Promise<void> {
	const input = page.getByTestId('workflow-chat-input');
	await input.fill(text);
	await input.press('Enter');
	await expect(messages(page).locator('[data-role="assistant"]')).toHaveCount(replies, { timeout: 30_000 });
	await expect(messages(page).locator('[data-role="assistant"]').last()).toContainText(text);
}

test('Open chat on the canvas and on the Chat Trigger opens the dock with the cursor in the input', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, chatWorkflowDocument('E2E Dock Open'));
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);

	const dock = page.getByTestId('logs-dock');
	const open = page.getByTestId('workflow-chat-button');
	const input = page.getByTestId('workflow-chat-input');
	// A chat workflow always has the dock's strip; it starts collapsed.
	await expect(dock).toHaveAttribute('data-open', 'false');
	await expect(open).toHaveAttribute('aria-expanded', 'false');
	await expect(page.getByTestId('workflow-chat-panel')).toHaveCount(0);

	// Its name is the text it shows (WCAG 2.5.3); aria-expanded says the state.
	await expect(open).toHaveAccessibleName('Open chat');
	await open.click();
	await expect(dock).toHaveAttribute('data-open', 'true');
	await expect(input).toBeFocused();
	await expect(open).toHaveText('Hide chat');
	await expect(open).toHaveAccessibleName('Hide chat');
	await expect(open).toHaveAttribute('aria-expanded', 'true');

	await open.click();
	await expect(dock).toHaveAttribute('data-open', 'false');
	await expect(input).toHaveCount(0);
	await expect(open).toHaveText('Open chat');

	// Escape in the chat collapses the dock and gives focus back to the
	// button that opened it.
	await open.click();
	await expect(input).toBeFocused();
	await page.keyboard.press('Escape');
	await expect(dock).toHaveAttribute('data-open', 'false');
	await expect(open).toBeFocused();

	// The trigger's own button: out of sight until the node is hovered.
	const trigger = page.locator('[data-testid="workflow-canvas"] .svelte-flowStep_node').filter({ hasText: 'When chat message received' }).first();
	const nodeButton = trigger.getByTestId('canvas-node-open-chat');
	await page.mouse.move(1, 1);
	await expect(nodeButton).toHaveCSS('opacity', '0');
	// Hidden, it takes no pointer: the canvas beside the node is canvas.
	await expect(nodeButton).toHaveCSS('pointer-events', 'none');
	await trigger.hover();
	await expect(nodeButton).toHaveCSS('opacity', '1');
	await nodeButton.click();
	await expect(dock).toHaveAttribute('data-open', 'true');
	await expect(input).toBeFocused();
	await expect(trigger).not.toHaveClass(/\bselected\b/);
	// Escape gives focus back to the node's own button.
	await page.keyboard.press('Escape');
	await expect(dock).toHaveAttribute('data-open', 'false');
	await expect(nodeButton).toBeFocused();

	// The pill is a pointer control: Tab on a focused node opens the node
	// picker, so it stays out of the tab order and only takes focus back from
	// Escape, as above. From the keyboard the chat is the canvas's Open chat
	// button, a tab stop of its own, whose Enter opens it with the cursor in
	// the input and whose Escape comes back to it.
	await expect(nodeButton).toHaveAttribute('tabindex', '-1');
	expect(await open.getAttribute('tabindex')).toBeNull();
	await open.focus();
	await page.keyboard.press('Enter');
	await expect(dock).toHaveAttribute('data-open', 'true');
	await expect(input).toBeFocused();
	await page.keyboard.press('Escape');
	await expect(dock).toHaveAttribute('data-open', 'false');
	await expect(open).toBeFocused();
});

test('a disabled Chat Trigger offers no chat, on the canvas or on the node', async ({ page, server }) => {
	const document = chatWorkflowDocument('E2E Dock Disabled') as { nodes: Record<string, unknown>[] };
	document.nodes[0].disabled = true;
	const workflow = await createWorkflow(server.baseURL, document);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(page.locator('[data-testid="workflow-canvas"] .svelte-flowStep_node').first()).toBeVisible();
	await expect(page.getByTestId('workflow-chat-button')).toHaveCount(0);
	await expect(page.getByTestId('canvas-node-open-chat')).toHaveCount(0);
});

test('beside an executable trigger, Execute stays the filled button and Open chat sits next to it', async ({ page, server }) => {
	const document = chatWorkflowDocument('E2E Dock Two Triggers') as { nodes: Record<string, unknown>[] };
	document.nodes.push({ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 200 } });
	const workflow = await createWorkflow(server.baseURL, document);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);

	const execute = page.getByTestId('canvas-execute');
	const open = page.getByTestId('workflow-chat-button');
	await expect(execute).toBeVisible();
	await expect(open).toHaveText('Open chat');
	const filled = await execute.evaluate((el) => getComputedStyle(el).backgroundColor);
	expect(await open.evaluate((el) => getComputedStyle(el).backgroundColor)).not.toBe(filled);
});

test('the session chip copies the whole session id, and Reset session starts another', async ({ page, server }) => {
	await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
	const workflow = await createWorkflow(server.baseURL, chatWorkflowDocument('E2E Dock Session'));
	const runs = recordRuns(page, workflow.id);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.getByTestId('workflow-chat-button').click();

	const chip = page.getByTestId('workflow-chat-session');
	const first = await chip.getAttribute('title');
	expect(first).toMatch(/^[0-9a-f-]{36}$/);
	await expect(chip).toHaveText(`Session ${first!.slice(0, 5)}…`);
	await expect(chip).toHaveAccessibleName(`Session ${first!.slice(0, 5)}…, copy the full session ID`);
	await chip.click();
	// The app's toast confirms (FEAT-3ykb4v); the chip keeps its label and
	// only shows a tick, for a moment.
	await expect(chip.getByTestId('workflow-chat-session-copied')).toBeVisible();
	await expect(chip).toHaveText(`Session ${first!.slice(0, 5)}…`);
	await expect(page.locator('[data-sonner-toast]').filter({ hasText: 'Copied to clipboard' })).toBeVisible();
	expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(first);
	await expect(chip.getByTestId('workflow-chat-session-copied')).toHaveCount(0);

	await send(page, 'before the reset', 1);
	expect(runs.at(-1)?.input?.sessionId).toBe(first);

	await page.getByTestId('workflow-chat-new').click();
	await expect(messages(page).locator('[data-role]')).toHaveCount(0);
	await expect(page.getByTestId('workflow-chat-input')).toBeFocused();
	const second = await chip.getAttribute('title');
	expect(second).toMatch(/^[0-9a-f-]{36}$/);
	expect(second).not.toBe(first);

	await send(page, 'after the reset', 1);
	expect(runs.at(-1)?.input?.sessionId).toBe(second);
});

/** What this tab keeps between page loads, as one string. */
function keptInTab(page: Page): Promise<string> {
	return page.evaluate(() => JSON.stringify({ ...sessionStorage, ...localStorage }));
}

test('a reload brings the conversation back in the same session, each workflow its own, until Reset session', async ({ page, server }) => {
	const first = await createWorkflow(server.baseURL, chatWorkflowDocument('E2E Dock Reload'));
	const second = await createWorkflow(server.baseURL, chatWorkflowDocument('E2E Dock Reload Other'));
	const runs = recordRuns(page, first.id);
	const open = async (id: string) => {
		await page.goto(`${server.baseURL}/app/workflows/${id}`);
		if ((await page.getByTestId('logs-dock').getAttribute('data-open')) !== 'true') await page.getByTestId('workflow-chat-button').click();
	};
	const chip = page.getByTestId('workflow-chat-session');
	const rows = messages(page).locator('[data-role]');

	await open(first.id);
	const session = await chip.getAttribute('title');
	await send(page, 'remember the blue shirt', 1);
	// The ids of the session and its run, and not a word of the message.
	expect(await keptInTab(page)).toContain(session!);
	expect(await keptInTab(page)).not.toContain('blue shirt');

	await page.reload();
	await expect(rows).toHaveCount(2);
	await expect(rows.nth(0)).toContainText('remember the blue shirt');
	await expect(rows.nth(1)).toContainText('remember the blue shirt');
	await expect(chip).toHaveAttribute('title', session!);
	await send(page, 'after the reload', 2);
	expect(runs).toHaveLength(2);
	expect(runs[1].input?.sessionId).toBe(session);

	await open(second.id);
	await expect(rows).toHaveCount(0);
	await expect(chip).not.toHaveAttribute('title', session!);
	await open(first.id);
	await expect(rows).toHaveCount(4);

	await page.getByTestId('workflow-chat-new').click();
	await expect(rows).toHaveCount(0);
	await page.reload();
	await expect(chip).toBeVisible();
	await expect(rows).toHaveCount(0);
	await expect(chip).not.toHaveAttribute('title', session!);
});

test('the next person to sign in on the tab gets a chat of their own, and the first one theirs back', async ({ page }) => {
	const operator = operatorKey();
	const server = await startServer({ operatorKey: operator });
	const password = 'correct horse battery';
	const post = async (path: string, data: object, headers: Record<string, string> = { origin: server.baseURL }) => {
		const got = await page.request.post(`${server.baseURL}/api/v1${path}`, { headers, data });
		expect(got.ok(), await got.text()).toBe(true);
		return got;
	};
	// The page shares its cookies, and the tab keeps its sessionStorage.
	const signInAs = (email: string) => post('/auth/login', { email, password });
	try {
		const authorization = { authorization: `Bearer ${operator}` };
		await post('/tenants', { id: 'acme', name: 'Acme' }, authorization);
		for (const email of ['ayu@example.com', 'budi@example.com']) await post('/tenants/acme/users', { email, name: email, password }, authorization);
		await signInAs('ayu@example.com');
		const workflow = await (await post('/workflows', chatWorkflowDocument('E2E Dock Two People'))).json();
		const editor = `${server.baseURL}/app/workflows/${workflow.id}`;
		const chip = page.getByTestId('workflow-chat-session');
		const rows = messages(page).locator('[data-role]');

		await page.goto(editor);
		await page.getByTestId('workflow-chat-button').click();
		const session = await chip.getAttribute('title');
		await send(page, 'my name is Ayu', 1);

		await signInAs('budi@example.com');
		await page.reload();
		await expect(chip).toBeVisible();
		await expect(chip).not.toHaveAttribute('title', session!);
		await expect(rows).toHaveCount(0);
		await send(page, 'hello from Budi', 1);

		await signInAs('ayu@example.com');
		await page.reload();
		await expect(chip).toHaveAttribute('title', session!);
		await expect(rows).toHaveCount(2);
		await expect(rows.nth(0)).toContainText('my name is Ayu');
	} finally {
		await server.close();
	}
});

test('↑ recalls what was sent, Send again and Copy to input reuse a message, Copy copies a reply', async ({ page, server }) => {
	await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
	const workflow = await createWorkflow(server.baseURL, chatWorkflowDocument('E2E Dock Actions'));
	const runs = recordRuns(page, workflow.id);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.getByTestId('workflow-chat-button').click();
	const input = page.getByTestId('workflow-chat-input');
	await expect(input).toHaveAttribute('placeholder', 'Type a message, or press ↑ for the previous one');

	await send(page, 'one', 1);
	await send(page, 'two', 2);

	await expect(input).toHaveValue('');
	await input.press('ArrowUp');
	await expect(input).toHaveValue('two');
	await input.press('ArrowUp');
	await expect(input).toHaveValue('one');
	await input.press('ArrowUp');
	await expect(input).toHaveValue('one');
	await input.press('ArrowDown');
	await expect(input).toHaveValue('two');
	await input.press('ArrowDown');
	await expect(input).toHaveValue('');

	// A draft survives a trip through the history; ↑ recalls only from the
	// very start, so the key still moves the caret inside a draft.
	await input.fill('half typed');
	await input.press('ArrowUp');
	await expect(input).toHaveValue('half typed');
	await input.evaluate((element: HTMLTextAreaElement) => element.setSelectionRange(0, 0));
	await input.press('ArrowUp');
	await expect(input).toHaveValue('two');
	await input.press('ArrowDown');
	await expect(input).toHaveValue('half typed');

	const users = messages(page).locator('[data-role="user"]');
	const replies = messages(page).locator('[data-role="assistant"]');

	// Send again: the same text as a new message; the draft stays put.
	await users.first().hover();
	await users.first().getByTestId('workflow-chat-repost').click();
	await expect(replies).toHaveCount(3, { timeout: 30_000 });
	await expect(users).toHaveCount(3);
	expect(runs.map((run) => run.input?.chatInput)).toEqual(['one', 'two', 'one']);
	await expect(input).toHaveValue('half typed');

	// Copy to input: the text, ready to edit, with the cursor in it.
	await users.nth(1).hover();
	await users.nth(1).getByTestId('workflow-chat-copy-to-input').click();
	await expect(input).toHaveValue('two');
	await expect(input).toBeFocused();

	// Copy: a reply to the clipboard, confirmed by the app's toast
	// (FEAT-3ykb4v), with no inline "Copied" line in the reply.
	const reply = replies.nth(1);
	await reply.hover();
	await reply.getByTestId('workflow-chat-copy').click();
	await expect(page.locator('[data-sonner-toast]').filter({ hasText: 'Copied to clipboard' })).toBeVisible();
	expect(await page.evaluate(() => navigator.clipboard.readText())).toBe('two');
	await expect(reply.getByText('Copied', { exact: true })).toHaveCount(0);
});

test('a refused message offers Try again, which sends it once more', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, blockedChatWorkflowDocument('E2E Dock Retry'));
	const runs = recordRuns(page, workflow.id);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.getByTestId('workflow-chat-button').click();
	await page.getByTestId('workflow-chat-input').fill('hello');
	await page.keyboard.press('Enter');

	const errors = messages(page).locator('[data-role="error"]');
	await expect(errors).toHaveCount(1);
	await expect(errors.first().getByRole('button', { name: /Call CRM/ }).first()).toBeVisible();
	await errors.first().getByTestId('workflow-chat-retry').click();
	await expect(errors).toHaveCount(2);
	await expect(messages(page).locator('[data-role="user"]')).toHaveCount(2);
	expect(runs.map((run) => run.input?.chatInput)).toEqual(['hello', 'hello']);
});

test('the logs list the run’s steps in order, a step selects its node, and an earlier message’s run can be shown', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, chatWorkflowDocument('E2E Dock Logs'));
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.getByTestId('workflow-chat-button').click();
	const dock = page.getByTestId('logs-dock');
	await expect(dock).toContainText('Send a message or execute the workflow to see each step of the run here.');

	await send(page, 'first message', 1);
	const steps = dock.getByTestId('chat-logs-overview').locator('li');
	await expect(steps).toHaveCount(2);
	await expect(steps.nth(0)).toContainText('When chat message received');
	await expect(steps.nth(0)).toHaveAttribute('data-status', 'succeeded');
	await expect(steps.nth(1)).toContainText('Reply');
	await expect(steps.nth(1)).toHaveAttribute('data-status', 'succeeded');
	await expect(steps.nth(1)).toContainText(/\d+(\.\d+)? (ms|s)/);

	const reply = steps.nth(1).getByRole('button');
	await reply.click();
	await expect(page.getByRole('region', { name: 'Reply properties' })).toBeVisible();
	await expect(reply).toHaveAttribute('aria-current', 'true');

	// An earlier message's run, then back to the latest: the list says which
	// run it is, and that is the run the reply links to.
	await send(page, 'second message', 2);
	const replies = messages(page).locator('[data-role="assistant"]');
	const runOf = async (index: number) => ((await replies.nth(index).getByRole('link', { name: 'View execution' }).getAttribute('href')) ?? '').split('/').at(-1);
	const firstRun = await runOf(0);
	const latestRun = await runOf(1);
	expect(firstRun).toBeTruthy();
	expect(firstRun).not.toBe(latestRun);
	const overview = dock.getByTestId('chat-logs-overview');
	await expect(overview).toHaveAttribute('data-execution-id', latestRun!);

	const showFirst = replies.first().getByTestId('workflow-chat-show-run');
	await expect(showFirst).toHaveAttribute('aria-pressed', 'false');
	await showFirst.click();
	await expect(showFirst).toHaveAttribute('aria-pressed', 'true');
	await expect(dock).toContainText('An earlier message’s run');
	await expect(overview).toHaveAttribute('data-execution-id', firstRun!);
	await expect(steps).toHaveCount(2);
	await dock.getByRole('button', { name: 'Show the latest run' }).click();
	await expect(showFirst).toHaveAttribute('aria-pressed', 'false');
	await expect(dock).not.toContainText('An earlier message’s run');
	await expect(overview).toHaveAttribute('data-execution-id', latestRun!);

	// A run that starts takes the logs from a picked one.
	await showFirst.click();
	await expect(overview).toHaveAttribute('data-execution-id', firstRun!);
	await send(page, 'third message', 3);
	await expect(showFirst).toHaveAttribute('aria-pressed', 'false');
	await expect(overview).toHaveAttribute('data-execution-id', (await runOf(2))!);
});

test('the dock’s height, chat width and open state are remembered across a reload', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, chatWorkflowDocument('E2E Dock Layout'));
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.getByTestId('workflow-chat-button').click();
	const dock = page.getByTestId('logs-dock');

	// The top edge, from the keyboard: a separator that says its height.
	const height = page.getByTestId('logs-dock-resize');
	await expect(height).toHaveAttribute('aria-valuenow', '320');
	await height.focus();
	await page.keyboard.press('ArrowUp');
	await page.keyboard.press('ArrowUp');
	await expect(height).toHaveAttribute('aria-valuenow', '352');
	expect(Math.round((await dock.boundingBox())!.height)).toBe(352);

	// And with the pointer: dragging it up makes the dock taller.
	const edge = (await height.boundingBox())!;
	await page.mouse.move(edge.x + edge.width / 2, edge.y + edge.height / 2);
	await page.mouse.down();
	await page.mouse.move(edge.x + edge.width / 2, edge.y + edge.height / 2 - 40, { steps: 4 });
	await page.mouse.up();
	await expect(height).toHaveAttribute('aria-valuenow', '392');

	// The line between the columns, from the keyboard.
	const split = page.getByTestId('logs-dock-split');
	await expect(split).toHaveAttribute('aria-valuenow', '380');
	await split.focus();
	await page.keyboard.press('ArrowRight');
	await page.keyboard.press('ArrowRight');
	await expect(split).toHaveAttribute('aria-valuenow', '412');
	expect(Math.abs((await page.getByTestId('workflow-chat-panel').boundingBox())!.width - 411)).toBeLessThanOrEqual(2);

	await page.reload();
	await expect(dock).toHaveAttribute('data-open', 'true');
	await expect(page.getByTestId('logs-dock-resize')).toHaveAttribute('aria-valuenow', '392');
	await expect(page.getByTestId('logs-dock-split')).toHaveAttribute('aria-valuenow', '412');

	// A column's header collapses the dock, and that is remembered too.
	await dock.getByRole('button', { name: 'Logs', exact: true }).click();
	await expect(dock).toHaveAttribute('data-open', 'false');
	await page.reload();
	await expect(page.getByTestId('logs-dock')).toHaveAttribute('data-open', 'false');
	await page.getByTestId('logs-dock-toggle').click();
	await expect(page.getByTestId('logs-dock')).toHaveAttribute('data-open', 'true');
	await expect(page.getByTestId('logs-dock-resize')).toHaveAttribute('aria-valuenow', '392');
});

test('on a narrow window the dock shows one column at a time, and the conversation survives the switch', async ({ page, server }) => {
	await page.setViewportSize({ width: 900, height: 760 });
	const workflow = await createWorkflow(server.baseURL, chatWorkflowDocument('E2E Dock Narrow'));
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.getByTestId('workflow-chat-button').click();
	const dock = page.getByTestId('logs-dock');
	await send(page, 'small screen', 1);

	const chatTab = dock.getByRole('button', { name: 'Chat', exact: true });
	const logsTab = dock.getByRole('button', { name: 'Logs', exact: true });
	await expect(chatTab).toHaveAttribute('aria-pressed', 'true');
	await expect(dock.getByTestId('chat-logs-overview')).toHaveCount(0);
	await expect(dock.getByTestId('logs-dock-split')).toHaveCount(0);

	await logsTab.click();
	await expect(logsTab).toHaveAttribute('aria-pressed', 'true');
	await expect(dock.getByTestId('workflow-chat-panel')).toHaveCount(0);
	await expect(dock.getByTestId('chat-logs-overview').locator('li')).toHaveCount(2);

	// With the logs shown, the canvas button offers the chat and switches
	// to it rather than collapsing the dock.
	const open = page.getByTestId('workflow-chat-button');
	await expect(open).toHaveText('Open chat');
	await expect(open).toHaveAttribute('aria-expanded', 'false');
	await open.click();
	await expect(dock).toHaveAttribute('data-open', 'true');
	await expect(chatTab).toHaveAttribute('aria-pressed', 'true');
	await expect(page.getByTestId('workflow-chat-input')).toBeFocused();
	await expect(open).toHaveText('Hide chat');
	await logsTab.click();

	await chatTab.click();
	await expect(messages(page).locator('[data-role="assistant"]')).toHaveCount(1);
	await expect(messages(page)).toContainText('small screen');

	// Picking a reply's run switches to the logs, the column it shows in.
	await messages(page).locator('[data-role="assistant"]').first().getByTestId('workflow-chat-show-run').click();
	await expect(logsTab).toHaveAttribute('aria-pressed', 'true');
	await expect(dock.getByRole('button', { name: 'Show the latest run' })).toBeVisible();
});

test('an agent’s reply shows its tool step in the chat, and its steps and calls in the logs', async ({ page }) => {
	const model = await startScriptedModel();
	const server = await startServer({ stubEndpoint: `127.0.0.1:${model.port}` });
	try {
		const workflow = await createWorkflow(server.baseURL, chatAgentWorkflowDocument('E2E Dock Agent', model.port));
		await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
		await page.getByTestId('workflow-chat-button').click();
		await page.getByTestId('workflow-chat-input').fill('What is 17 * 23?');
		await page.keyboard.press('Enter');

		const reply = messages(page).locator('[data-role="assistant"]').last();
		await expect(reply).toContainText('17 times 23 is 391.', { timeout: 30_000 });
		await expect(reply.getByTestId('workflow-chat-tools')).toContainText('calculator');

		const dock = page.getByTestId('logs-dock');
		const steps = dock.getByTestId('chat-logs-overview').locator('li');
		await expect(steps.first()).toContainText('When chat message received');
		await expect(steps.filter({ hasText: 'Shop assistant' })).toHaveAttribute('data-status', 'succeeded');
		await expect(dock.getByTestId('ai-logs-panel').getByRole('treeitem')).toHaveCount(3);
		await expect(dock).toContainText('Calls: 3');
	} finally {
		await server.close();
		await model.close();
	}
});

test('a chat answered by Respond to Chat nodes shows each message as its own reply, in order, not the last node', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, respondToChatWorkflowDocument('E2E Dock Respond to Chat'));
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.getByTestId('workflow-chat-button').click();

	const input = page.getByTestId('workflow-chat-input');
	await input.fill('order 42');
	await input.press('Enter');

	const replies = messages(page).locator('[data-role="assistant"]');
	// The message is in, so the reply is under way before waiting for its end.
	await expect(messages(page).locator('[data-role="user"]')).toHaveCount(1);
	await settled(page);
	await expect(replies).toHaveCount(2, { timeout: 30_000 });
	await expect(replies.nth(0)).toContainText('Looking up order 42…');
	await expect(replies.nth(1)).toContainText('Found order 42.');
	await expect(messages(page)).not.toContainText('last node: order 42');
	await expect(messages(page).locator('[data-role="error"]')).toHaveCount(0);
	// One run, one meta line: under the last thing it said.
	await expect(messages(page).getByTestId('workflow-chat-show-run')).toHaveCount(1);
	await expect(replies.nth(1).getByTestId('workflow-chat-show-run')).toHaveCount(1);
});

test('a Respond to Chat node that waits asks in the dock, and the next message answers it and the run goes on', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, askingChatWorkflowDocument('E2E Dock Ask'));
	const runs = recordRuns(page, workflow.id);
	const replies: { url: string; body: unknown }[] = [];
	page.on('request', (request) => {
		if (request.method() === 'POST' && request.url().endsWith('/chat-reply')) replies.push({ url: request.url(), body: request.postDataJSON() });
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.getByTestId('workflow-chat-button').click();

	const input = page.getByTestId('workflow-chat-input');
	await input.fill('a shirt');
	await input.press('Enter');

	const answers = messages(page).locator('[data-role="assistant"]');
	await expect(messages(page).locator('[data-role="user"]')).toHaveCount(1);
	await settled(page);
	await expect(answers).toHaveCount(1, { timeout: 30_000 });
	await expect(answers.nth(0)).toContainText('Which size?');
	await expect(page.getByTestId('workflow-chat-waiting')).toBeVisible();
	await expect(input).toHaveAttribute('placeholder', 'Answer the question…');

	await input.fill('Large');
	await input.press('Enter');
	// The answer's run may show "You picked Large." live before it is over;
	// counting then, and sending the next message, would race its end.
	await expect(page.getByTestId('workflow-chat-waiting')).toHaveCount(0);
	await settled(page);
	await expect(answers).toHaveCount(2, { timeout: 30_000 });
	await expect(answers.nth(1)).toContainText('You picked Large.');
	await expect(page.getByTestId('workflow-chat-waiting')).toHaveCount(0);
	await expect(messages(page).locator('[data-role="error"]')).toHaveCount(0);

	// One run, started by the first message and resumed by the second.
	expect(runs).toHaveLength(1);
	expect(replies).toHaveLength(1);
	const sessionId = runs[0].input?.sessionId;
	expect(replies[0].body).toEqual({ sessionId, chatInput: 'Large' });

	// The run is over, so the next message starts a new one.
	await input.fill('a hat');
	await input.press('Enter');
	await expect(messages(page).locator('[data-role="user"]')).toHaveCount(3);
	await settled(page);
	await expect(answers).toHaveCount(3, { timeout: 30_000 });
	await expect(answers.nth(2)).toContainText('Which size?');
	expect(runs).toHaveLength(2);
});

test('a question nobody answers within its limit stops asking, and the next message starts a new run', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, askingChatWorkflowDocument('E2E Dock Ask Limit', 5));
	const runs = recordRuns(page, workflow.id);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.getByTestId('workflow-chat-button').click();

	const input = page.getByTestId('workflow-chat-input');
	await input.fill('a shirt');
	await input.press('Enter');
	const answers = messages(page).locator('[data-role="assistant"]');
	await expect(answers).toHaveCount(1, { timeout: 30_000 });
	await expect(page.getByTestId('workflow-chat-waiting')).toBeVisible();

	// The limit passes: nothing is asked any more, and nothing failed.
	await expect(page.getByTestId('workflow-chat-waiting')).toHaveCount(0, { timeout: 15_000 });
	await expect(messages(page).locator('[data-role="error"]')).toHaveCount(0);

	await input.fill('Large');
	await input.press('Enter');
	await expect(answers).toHaveCount(2, { timeout: 30_000 });
	await expect(answers.nth(1)).toContainText('Which size?');
	await expect(messages(page).locator('[data-role="error"]')).toHaveCount(0);
	expect(runs).toHaveLength(2);
});

test('a workflow that was all in view stays so while the chat is open, and goes back after', async ({ page, server }) => {
	const chat = chatWorkflowDocument('E2E Dock View');
	const lowStep = { id: 'low', name: 'Low step', type: 'kilasflow.noOp', typeVersion: 1, position: { x: 260, y: 340 }, parameters: {} };
	const workflow = await createWorkflow(server.baseURL, { ...chat, nodes: [...(chat.nodes as object[]), lowStep] });
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const low = page.locator('.svelte-flowStep_node[data-id="low"]');
	await expect(low).toBeInViewport({ ratio: 1 });
	const before = (await low.boundingBox())!;

	const open = page.getByTestId('workflow-chat-button');
	await open.click();
	const bottom = async (testId: string) => {
		const box = (await page.getByTestId(testId).boundingBox())!;
		return box.y + box.height;
	};
	await expect.poll(async () => (await low.boundingBox())!.y + (await low.boundingBox())!.height <= (await bottom('workflow-canvas'))).toBe(true);

	await open.click();
	await expect.poll(async () => Math.abs((await low.boundingBox())!.y - before.y) < 2).toBe(true);
});
