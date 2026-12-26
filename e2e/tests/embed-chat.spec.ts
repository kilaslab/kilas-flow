import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { askingChatWorkflowDocument, createEmbedSession, createWorkflow } from '../helpers/seed';

// The Chat panel inside the embedded editor. canvas-chat-dock.spec.ts covers
// the panel itself; this is what an embed session changes: the question a
// Respond to Chat node asks is answered under the host's token, by the user
// the host named when it minted it, and by nobody else.

type HostEvent = { type: string; executionId?: string; status?: string; code?: string };

const hostEvents = (page: Page) => page.evaluate(() => (window as unknown as { __e2eEvents: HostEvent[] }).__e2eEvents);

async function openEditor(page: Page, options: { serverURL: string; hostURL: string; workflowId: string; session: { token: string; scopes: string[] } }) {
	const query = new URLSearchParams({
		server: options.serverURL,
		workflow: options.workflowId,
		token: options.session.token,
		scopes: options.session.scopes.join(',')
	});
	await page.goto(`${options.hostURL}?${query.toString()}`);
	const frame = page.frameLocator('#e2e-frame');
	await frame.getByTestId('workflow-chat-button').click({ timeout: 30_000 });
	const input = frame.getByTestId('workflow-chat-input');
	const messages = frame.getByTestId('workflow-chat-messages');
	return {
		frame,
		input,
		answers: messages.locator('[data-role="assistant"]'),
		errors: messages.locator('[data-role="error"]'),
		waiting: frame.getByTestId('workflow-chat-waiting'),
		say: async (text: string) => {
			await input.fill(text);
			await input.press('Enter');
		}
	};
}

test('the embedded chat answers a question a run asks, with a token the host refreshed meanwhile', async ({ page, server, stub }) => {
	const workflow = await createWorkflow(server.baseURL, askingChatWorkflowDocument('E2E Embed Ask'));
	const mint = () => createEmbedSession(server.baseURL, { workflowId: workflow.id, origin: stub.origin, actor: { id: 'user-ada' } });
	const first = await mint();
	const replies: { token?: string; body: unknown }[] = [];
	page.on('request', (request) => {
		if (request.method() === 'POST' && request.url().endsWith('/chat-reply')) replies.push({ token: request.headers()['x-kilasflow-embed'], body: request.postDataJSON() });
	});
	const chat = await openEditor(page, { serverURL: server.baseURL, hostURL: stub.url('/host'), workflowId: workflow.id, session: first });

	await chat.say('a shirt');
	await expect(chat.answers).toHaveCount(1, { timeout: 30_000 });
	await expect(chat.answers.first()).toContainText('Which size?');
	await expect(chat.waiting).toBeVisible();
	// The run is paused, not over: the host is not told it finished.
	expect((await hostEvents(page)).map((event) => event.type)).not.toContain('kilasflow:execution-finished');

	// What the SDK's setSession posts. The editor is not reloaded, so the
	// question is still on screen.
	const second = await mint();
	await page.evaluate(
		({ session, workflowId, origin }) => {
			const frame = document.getElementById('e2e-frame') as HTMLIFrameElement;
			frame.contentWindow!.postMessage({ type: 'kilasflow:embed-session', token: session.token, workflowId, scopes: session.scopes, branding: {} }, origin);
		},
		{ session: second, workflowId: workflow.id, origin: new URL(server.baseURL).origin }
	);
	await expect(chat.waiting).toBeVisible();

	await chat.say('Large');
	await expect(chat.answers).toHaveCount(2, { timeout: 30_000 });
	await expect(chat.answers.nth(1)).toContainText('You picked Large.');
	await expect(chat.errors).toHaveCount(0);
	// A reply leads to its logs in the frame, never to a page of the dashboard.
	await expect(chat.frame.getByTestId('workflow-chat-show-run').last()).toBeVisible();
	await expect(chat.frame.getByTestId('workflow-chat-messages').getByRole('link')).toHaveCount(0);
	expect(replies).toHaveLength(1);
	expect(replies[0].body).toMatchObject({ chatInput: 'Large' });
	expect(replies[0].token).toBe(second.token);

	// One run for the host: started once, finished once.
	await expect
		.poll(async () => (await hostEvents(page)).filter((event) => event.type === 'kilasflow:execution-finished').map((event) => event.status))
		.toEqual(['succeeded']);
	expect((await hostEvents(page)).filter((event) => event.type === 'kilasflow:execution-started')).toHaveLength(1);
});

test('an answer after the limit of its question starts a new run, and the host hears of no failure', async ({ page, server, stub }) => {
	const workflow = await createWorkflow(server.baseURL, askingChatWorkflowDocument('E2E Embed Ask Limit', 5));
	const session = await createEmbedSession(server.baseURL, { workflowId: workflow.id, origin: stub.origin, actor: { id: 'user-ada' } });
	const chat = await openEditor(page, { serverURL: server.baseURL, hostURL: stub.url('/host'), workflowId: workflow.id, session });

	await chat.say('a shirt');
	await expect(chat.answers).toHaveCount(1, { timeout: 30_000 });
	await expect(chat.waiting).toBeVisible();
	await expect(chat.waiting).toHaveCount(0, { timeout: 15_000 });

	const refused = page.waitForResponse((response) => response.url().endsWith('/chat-reply'));
	await chat.say('Large');
	expect((await refused).status()).toBe(409);
	await expect(chat.answers).toHaveCount(2, { timeout: 30_000 });
	await expect(chat.answers.nth(1)).toContainText('Which size?');
	const events = await hostEvents(page);
	expect(events.filter((event) => event.type === 'kilasflow:execution-started')).toHaveLength(2);
	expect(events.filter((event) => event.type === 'kilasflow:error')).toEqual([]);
});

test('Reset session tells the host that the waiting run ended', async ({ page, server, stub }) => {
	const workflow = await createWorkflow(server.baseURL, askingChatWorkflowDocument('E2E Embed Reset'));
	const session = await createEmbedSession(server.baseURL, { workflowId: workflow.id, origin: stub.origin, actor: { id: 'user-ada' } });
	const chat = await openEditor(page, { serverURL: server.baseURL, hostURL: stub.url('/host'), workflowId: workflow.id, session });

	await chat.say('a shirt');
	await expect(chat.waiting).toBeVisible({ timeout: 30_000 });
	await chat.frame.getByTestId('workflow-chat-new').click();
	await expect(chat.waiting).toHaveCount(0);
	await expect
		.poll(async () => (await hostEvents(page)).filter((event) => event.type === 'kilasflow:execution-finished').map((event) => event.status))
		.toEqual(['cancelled']);
});

test('with no actor in the session the question is refused, and the chat says what the host has to do', async ({ page, server, stub }) => {
	const workflow = await createWorkflow(server.baseURL, askingChatWorkflowDocument('E2E Embed Anonymous'));
	const session = await createEmbedSession(server.baseURL, { workflowId: workflow.id, origin: stub.origin });
	const chat = await openEditor(page, { serverURL: server.baseURL, hostURL: stub.url('/host'), workflowId: workflow.id, session });

	await chat.say('a shirt');
	await expect(chat.errors).toHaveCount(1, { timeout: 30_000 });
	await expect(chat.errors.first()).toContainText('names no actor');
	await expect(chat.waiting).toHaveCount(0);
});
