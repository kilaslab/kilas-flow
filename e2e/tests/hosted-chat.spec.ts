// The public Chat Trigger, end to end in a real browser: the hosted chat page
// the instance serves, the protocol the widget speaks to it, and the same
// widget embedded on another origin. The canvas Chat panel has its own suite
// (editor-chat.spec.ts); everything here goes through the trigger's public
// address, as a visitor does.
//
// Every test boots its own instance and a scripted OpenAI-compatible model
// the instance may reach (its one admitted private endpoint); a test that
// asks for `host` also gets a second loopback origin for host pages. Nothing
// reaches the internet.
import type { Locator, Page } from '@playwright/test';

import { test, expect } from '../fixtures/hosted-chat';
import {
	agentChatDocument,
	chatAddress,
	createBasicCredential,
	defaultScript,
	echoChatDocument,
	publishChat,
	republishChat,
	widgetHostPage
} from '../helpers/chat';

// The widget renders in an open shadow root, which Playwright's CSS and role
// locators pierce. A message carries data-status once rendered; the typing
// indicator, also a bot row, never does.
const botMessages = (page: Page): Locator => page.locator('.kf-message[data-role="bot"][data-status]');
const userMessages = (page: Page): Locator => page.locator('.kf-message[data-role="user"]');
const messageBox = (page: Page): Locator => page.locator('textarea.kf-input');
const sendButton = (page: Page): Locator => page.getByRole('button', { name: 'Send message' });

async function sendChat(page: Page, text: string): Promise<void> {
	await messageBox(page).fill(text);
	await sendButton(page).click();
}

// Collects what a strict page must not produce: console errors, uncaught
// exceptions, and Content-Security-Policy violations (reported to the page
// as securitypolicyviolation events, which the listener installed before any
// page script records).
async function watchForFaults(page: Page): Promise<{ faults: () => Promise<string[]> }> {
	const errors: string[] = [];
	page.on('console', (message) => {
		// The browser's own favicon probe is not the page's doing.
		if (message.type() !== 'error' || /favicon/i.test(`${message.text()} ${message.location().url}`)) return;
		errors.push(`console: ${message.text()}`);
	});
	page.on('pageerror', (error) => errors.push(`pageerror: ${error.message}`));
	await page.addInitScript(() => {
		const record = window as unknown as { __cspViolations: string[] };
		record.__cspViolations = [];
		document.addEventListener('securitypolicyviolation', (event) => {
			record.__cspViolations.push(`${event.effectiveDirective} blocked ${event.blockedURI || '(inline)'}`);
		});
	});
	return {
		faults: async () => {
			const violations = await page.evaluate(() => (window as unknown as { __cspViolations?: string[] }).__cspViolations ?? []);
			return [...errors, ...violations.map((violation) => `csp: ${violation}`)];
		}
	};
}

async function executionCount(baseURL: string, workflowId: string): Promise<number> {
	const response = await fetch(`${baseURL}/api/v1/executions?workflowId=${encodeURIComponent(workflowId)}&limit=100`);
	expect(response.status).toBe(200);
	return ((await response.json()) as { items: unknown[] }).items.length;
}

test('a public chat’s hosted page loads its widget under a strict policy, in the trigger’s own words', async ({ page, kf }) => {
	const chat = await publishChat(
		kf.baseURL,
		echoChatDocument('Warung Sari chat', {
			initialMessages: 'Halo! Welcome to Warung Sari.\nAsk about opening hours or delivery.',
			options: { title: 'Warung Sari', subtitle: 'We usually answer within a minute.', inputPlaceholder: 'Ask about your order…' }
		})
	);
	expect(chat.path).toMatch(/^\/webhook\/[0-9a-f]{32}$/);
	const { faults } = await watchForFaults(page);

	const response = await page.goto(chat.url);
	expect(response?.status()).toBe(200);
	const policy = response?.headers()['content-security-policy'] ?? '';
	expect(policy).toContain("default-src 'none'");
	expect(policy).toMatch(/script-src 'nonce-[A-Za-z0-9_-]{22}'/);
	expect(policy).toContain("connect-src 'self'");
	expect(policy).toContain("require-trusted-types-for 'script'");
	expect(response?.headers()['cache-control']).toBe('no-store');

	// The widget mounted from the page's configuration, in the trigger's words.
	await expect(page).toHaveTitle('Warung Sari');
	await expect(page.locator('.kf-title')).toHaveText('Warung Sari');
	await expect(page.locator('.kf-subtitle')).toHaveText('We usually answer within a minute.');
	await expect(messageBox(page)).toHaveAttribute('placeholder', 'Ask about your order…');
	await expect(botMessages(page)).toHaveCount(2);
	await expect(botMessages(page).nth(0)).toContainText('Halo! Welcome to Warung Sari.');
	await expect(botMessages(page).nth(1)).toContainText('Ask about opening hours or delivery.');
	// Opening messages are shown, never sent: nothing ran yet.
	expect(await executionCount(kf.baseURL, chat.workflowId)).toBe(0);

	// A message goes to the page's own address and its reply is rendered.
	const posted = page.waitForRequest((request) => request.method() === 'POST' && request.url() === chat.url);
	await sendChat(page, 'Do you deliver to Ubud?');
	const body = (await posted).postDataJSON() as { action?: string; sessionId?: string; chatInput?: string };
	expect(body).toMatchObject({ action: 'sendMessage', chatInput: 'Do you deliver to Ubud?' });
	expect(body.sessionId).toMatch(/^[0-9a-f-]{36}$/);
	await expect(userMessages(page).last()).toContainText('Do you deliver to Ubud?');
	await expect(botMessages(page).last()).toContainText('Echo: Do you deliver to Ubud?', { timeout: 30_000 });
	await expect(botMessages(page).last()).toHaveAttribute('data-status', 'done');

	expect(await faults()).toEqual([]);
});

test('n8n’s shape of the address, the chat’s with /chat after it, serves the same chat', async ({ page, kf }) => {
	const chat = await publishChat(kf.baseURL, echoChatDocument('n8n-shaped chat', { options: { title: 'Warung Sari' } }));
	const n8nURL = `${chat.url}/chat`;
	const { faults } = await watchForFaults(page);

	const response = await page.goto(n8nURL);
	expect(response?.status()).toBe(200);
	await expect(page.locator('.kf-title')).toHaveText('Warung Sari');
	// The page posts to the address it was opened at.
	const posted = page.waitForRequest((request) => request.method() === 'POST' && request.url() === n8nURL);
	await sendChat(page, 'Hello from the n8n address');
	await posted;
	await expect(botMessages(page).last()).toContainText('Echo: Hello from the n8n address', { timeout: 30_000 });
	expect(await executionCount(kf.baseURL, chat.workflowId)).toBe(1);
	expect(await faults()).toEqual([]);
});

test('a message is answered by the agent, its markdown rendered as formatting', async ({ page, kf, model }) => {
	const chat = await publishChat(kf.baseURL, agentChatDocument('Agent chat', {}, { baseURL: model.baseURL, stream: false }));
	const { faults } = await watchForFaults(page);
	await page.goto(chat.url);

	const answered = page.waitForResponse((response) => response.request().method() === 'POST' && response.url() === chat.url);
	await sendChat(page, 'When are you open?');
	const response = await answered;
	expect(response.status()).toBe(200);
	// When the workflow finishes: the agent's item, as JSON.
	expect(await response.json()).toMatchObject({ output: defaultScript('When are you open?').join('') });

	const reply = botMessages(page).last();
	await expect(reply).toHaveAttribute('data-status', 'done', { timeout: 30_000 });
	await expect(reply).toContainText('Here is what I found for “When are you open?”');
	await expect(reply.locator('li')).toHaveText(['Open daily from 08:00 to 22:00', 'Free delivery on orders over Rp 100.000']);
	// The agent was given the visitor's words as its turn.
	expect(JSON.stringify(model.requests.at(-1))).toContain('When are you open?');
	expect(await faults()).toEqual([]);
});

test('a streaming chat shows the agent’s reply as it is written', async ({ page, kf, model }) => {
	// A pause between the model's chunks long enough to look at the bubble
	// between two of them.
	model.chunkDelayMs = 900;
	const chat = await publishChat(
		kf.baseURL,
		agentChatDocument('Streaming chat', { options: { responseMode: 'streaming' } }, { baseURL: model.baseURL, stream: true })
	);
	await page.goto(chat.url);

	const answered = page.waitForResponse((response) => response.request().method() === 'POST' && response.url() === chat.url);
	await sendChat(page, 'Plan my visit');
	const response = await answered;
	let finished = false;
	void response.finished().then(() => {
		finished = true;
	});

	// The first words are on screen while the answer is still arriving.
	const reply = botMessages(page).last();
	await expect(reply).toHaveAttribute('data-status', 'streaming', { timeout: 30_000 });
	await expect(reply).toContainText('Here is what I found for “Plan my visit”');
	const partial = (await reply.textContent()) ?? '';
	expect(partial).not.toContain('Free delivery');
	expect(finished, 'the answer was still open when its first words showed').toBe(false);

	// Then the whole reply, finished and rendered.
	await expect(reply).toHaveAttribute('data-status', 'done', { timeout: 30_000 });
	await expect(reply.locator('li')).toHaveText(['Open daily from 08:00 to 22:00', 'Free delivery on orders over Rp 100.000']);

	// On the wire: newline-delimited chunks, the agent's text in several items
	// between one begin and one end.
	const chunks = (await response.text())
		.split('\n')
		.filter((line) => line.trim() !== '')
		.map((line) => JSON.parse(line) as { type: string; content?: string; metadata?: { nodeId?: string } });
	expect(chunks[0]?.type).toBe('begin');
	expect(chunks.at(-1)?.type).toBe('end');
	const items = chunks.filter((chunk) => chunk.type === 'item');
	expect(items.length).toBeGreaterThan(1);
	expect(items.map((chunk) => chunk.content).join('')).toBe(defaultScript('Plan my visit').join(''));
	expect(new Set(chunks.map((chunk) => chunk.metadata?.nodeId))).toEqual(new Set(['0']));
});

test('a chat that starts with a welcome screen shows its button first', async ({ page, kf }) => {
	const chat = await publishChat(
		kf.baseURL,
		echoChatDocument('Welcome chat', {
			// Neither the server's default label ('Start chatting') nor the
			// widget's ('Start a conversation'): the button shows the trigger's.
			options: { showWelcomeScreen: true, title: 'Warung Sari', subtitle: 'Questions about your order?', getStarted: 'Ask Warung Sari' }
		})
	);
	const { faults } = await watchForFaults(page);
	await page.goto(chat.url);

	const start = page.getByRole('button', { name: 'Ask Warung Sari' });
	await expect(start).toBeVisible();
	await expect(start).toHaveText('Ask Warung Sari');
	await expect(page.locator('.kf-root')).toHaveAttribute('data-view', 'welcome');
	await expect(page.locator('.kf-welcome-title')).toHaveText('Warung Sari');
	await expect(page.locator('.kf-welcome-subtitle')).toHaveText('Questions about your order?');
	await expect(messageBox(page)).toBeHidden();

	await start.click();
	await expect(page.locator('.kf-welcome')).toBeHidden();
	await expect(page.locator('.kf-root')).toHaveAttribute('data-view', 'chat');
	await expect(messageBox(page)).toBeFocused();
	await sendChat(page, 'Hello');
	await expect(botMessages(page).last()).toContainText('Echo: Hello', { timeout: 30_000 });
	expect(await faults()).toEqual([]);
});

test('a returning visitor sees the conversation the trigger’s memory kept', async ({ page, kf, model }) => {
	model.script = (text) => [`Nice to meet you. You said: ${text}`];
	const chat = await publishChat(
		kf.baseURL,
		agentChatDocument(
			'Remembering chat',
			{ initialMessages: 'Hi! I remember our conversations.', options: { loadPreviousSession: 'memory' } },
			{ baseURL: model.baseURL, stream: false },
			{ memory: true }
		)
	);
	await page.goto(chat.url);
	await sendChat(page, 'My name is Rina');
	await expect(botMessages(page).last()).toContainText('Nice to meet you. You said: My name is Rina', { timeout: 30_000 });
	// The session is kept only because the chat shows earlier messages.
	const stored = await page.evaluate(() =>
		Object.keys(localStorage).filter((key) => key.startsWith('kilasflow-chat:session:'))
	);
	expect(stored).toHaveLength(1);

	const isLoad = (body: string | null) => {
		try {
			return (JSON.parse(body ?? '') as { action?: string }).action === 'loadPreviousSession';
		} catch {
			return false;
		}
	};
	const loaded = page.waitForResponse(
		(response) => response.request().method() === 'POST' && response.url() === chat.url && isLoad(response.request().postData())
	);
	await page.reload();
	const history = await loaded;
	expect(history.status()).toBe(200);
	const data = ((await history.json()) as { data: Array<{ id: string[]; kwargs: { content: string } }> }).data;
	expect(data.map((message) => `${message.id.at(-1)}: ${message.kwargs.content}`)).toEqual([
		'HumanMessage: My name is Rina',
		'AIMessage: Nice to meet you. You said: My name is Rina'
	]);

	// The opening message, then the conversation so far, ready to go on.
	await expect(userMessages(page)).toHaveCount(1);
	await expect(userMessages(page).first()).toContainText('My name is Rina');
	await expect(botMessages(page)).toHaveCount(2);
	await expect(botMessages(page).nth(0)).toContainText('Hi! I remember our conversations.');
	await expect(botMessages(page).nth(1)).toContainText('Nice to meet you. You said: My name is Rina');
	await expect(page.locator('.kf-typing')).toBeHidden();
});

test('a private chat has no address, and an embedded chat has no page but takes messages', async ({ kf, request }) => {
	// Public first, to learn the route; then made private and activated again.
	const document = echoChatDocument('Toggled chat', {});
	const toggled = await publishChat(kf.baseURL, document);
	expect((await request.get(toggled.url)).status()).toBe(200);
	await republishChat(kf.baseURL, toggled.workflowId, echoChatDocument('Toggled chat', { public: false }));
	expect((await request.get(toggled.url)).status()).toBe(404);
	const privatePost = await request.post(toggled.url, { data: { action: 'sendMessage', sessionId: 's-1', chatInput: 'hi' } });
	expect(privatePost.status()).toBe(404);
	// Nothing is bound, so the API lists no address for it either.
	await expect(chatAddress(kf.baseURL, toggled.workflowId)).rejects.toThrow(/has no address/);

	const embedded = await publishChat(kf.baseURL, echoChatDocument('Embedded chat', { mode: 'webhook' }));
	const page = await request.get(embedded.url);
	expect(page.status()).toBe(404);
	expect(page.headers()['content-type']).toContain('application/problem+json');
	const posted = await request.post(embedded.url, { data: { action: 'sendMessage', sessionId: 's-2', chatInput: 'hello' } });
	expect(posted.status()).toBe(200);
	expect(await posted.json()).toMatchObject({ output: 'Echo: hello' });
	// The protocol is checked before anything runs.
	const malformed = await request.post(embedded.url, { data: { action: 'sendMessage', sessionId: 'not a valid id!' } });
	expect(malformed.status()).toBe(400);
});

test('a chat behind basic auth asks for credentials and works with them', async ({ browser, page, kf }) => {
	const credentialId = await createBasicCredential(kf.baseURL, 'warung', 'kopi-tubruk-42');
	const chat = await publishChat(
		kf.baseURL,
		echoChatDocument('Members chat', { authentication: 'basicAuth', options: { title: 'Members' } }, { httpBasicAuth: credentialId })
	);

	const refused = await page.goto(chat.url);
	expect(refused?.status()).toBe(401);
	// The realm names this chat's route, so a browser does not offer the
	// password of one chat to another.
	expect(refused?.headers()['www-authenticate']).toBe(`Basic realm="chat ${chat.path.split('/').at(-1)}"`);
	await expect(page.locator('.kf-title')).toHaveCount(0);

	const member = await browser.newContext({ httpCredentials: { username: 'warung', password: 'kopi-tubruk-42' } });
	try {
		const memberPage = await member.newPage();
		const admitted = await memberPage.goto(chat.url);
		expect(admitted?.status()).toBe(200);
		await expect(memberPage.locator('.kf-title')).toHaveText('Members');
		// The widget posts with the page's own credentials (same-origin), which
		// carry the browser's basic-auth answer.
		await sendChat(memberPage, 'Is my table booked?');
		await expect(botMessages(memberPage).last()).toContainText('Echo: Is my table booked?', { timeout: 30_000 });
	} finally {
		await member.close();
	}

	const wrong = await browser.newContext({ httpCredentials: { username: 'warung', password: 'wrong' } });
	try {
		expect((await (await wrong.newPage()).goto(chat.url))?.status()).toBe(401);
	} finally {
		await wrong.close();
	}
});

test('the widget embedded on an allowed origin chats across origins', async ({ page, kf, host }) => {
	const chat = await publishChat(kf.baseURL, echoChatDocument('Shop chat', { mode: 'webhook', options: { allowedOrigins: host.origin } }));
	const pageURL = host.serve(
		'/shop',
		widgetHostPage({ instance: kf.baseURL, chat: { webhookUrl: chat.url, mode: 'window', i18n: { title: 'Ask the shop' } } })
	);
	const { faults } = await watchForFaults(page);
	await page.goto(pageURL);
	await expect.poll(() => page.evaluate(() => (window as unknown as { __chatMounted?: boolean }).__chatMounted === true)).toBe(true);

	// Window mode: a button, then a panel.
	const toggle = page.getByRole('button', { name: 'Open chat' });
	await expect(toggle).toBeVisible();
	await expect(page.locator('.kf-panel')).toBeHidden();
	await toggle.click();
	await expect(page.locator('.kf-panel')).toBeVisible();
	await expect(page.locator('.kf-title')).toHaveText('Ask the shop');

	const answered = page.waitForResponse((response) => response.request().method() === 'POST' && response.url() === chat.url);
	await sendChat(page, 'Is the blue kettle in stock?');
	const response = await answered;
	expect(response.headers()['access-control-allow-origin']).toBe(host.origin);
	await expect(botMessages(page).last()).toContainText('Echo: Is the blue kettle in stock?', { timeout: 30_000 });
	expect(await page.evaluate(() => (window as unknown as { __chatEvents: Array<{ type: string }> }).__chatEvents.map((event) => event.type))).toEqual([
		'open',
		'send',
		'reply'
	]);
	expect(await faults()).toEqual([]);
});

test('the widget embedded on an origin the chat does not allow is refused, by the browser and by the chat', async ({ page, request, kf, host }) => {
	const chat = await publishChat(
		kf.baseURL,
		echoChatDocument('Shop chat', {
			mode: 'webhook',
			options: { allowedOrigins: 'https://shop.example', allowFileUploads: true, allowedFilesMimeTypes: 'text/plain' }
		})
	);
	const pageURL = host.serve('/elsewhere', widgetHostPage({ instance: kf.baseURL, chat: { webhookUrl: chat.url, mode: 'window' } }));
	await page.goto(pageURL);
	await page.getByRole('button', { name: 'Open chat' }).click();
	await sendChat(page, 'Hello from a site the chat does not know');

	// The preflight names no allowed origin, so the browser never sends the
	// message: the visitor sees an error with Retry, and nothing ran.
	const error = page.locator('.kf-message[data-role="bot"][data-status="error"]');
	await expect(error).toContainText('The chat could not be reached', { timeout: 30_000 });
	await expect(error.getByRole('button', { name: 'Retry' })).toBeVisible();
	const events = await page.evaluate(
		() => (window as unknown as { __chatEvents: Array<{ type: string; error?: { kind: string } }> }).__chatEvents
	);
	expect(events.map((event) => event.type)).toEqual(['open', 'send', 'error']);
	expect(events.at(-1)?.error?.kind).toBe('network');
	expect(await executionCount(kf.baseURL, chat.workflowId)).toBe(0);

	// A message with a file is a multipart form post, which a browser sends
	// from any site with no preflight to stop it: here a real form on the
	// host page, submitted as a navigation, which every browser sends with
	// the page's Origin and no CORS check at all. The chat refuses it itself,
	// from the Origin the browser names, and nothing runs.
	const refused = page.waitForResponse((response) => response.request().method() === 'POST' && response.url() === chat.url);
	await page.evaluate((url) => {
		const form = document.createElement('form');
		form.method = 'POST';
		form.action = url;
		form.enctype = 'multipart/form-data';
		const fields: Record<string, string> = {
			action: 'sendMessage',
			sessionId: 'cross-site-1',
			chatInput: 'Run this from a site the chat does not know'
		};
		for (const [name, value] of Object.entries(fields)) {
			const input = document.createElement('input');
			input.type = 'hidden';
			input.name = name;
			input.value = value;
			form.append(input);
		}
		const files = document.createElement('input');
		files.type = 'file';
		files.name = 'files';
		const transfer = new DataTransfer();
		transfer.items.add(new File(['hello'], 'note.txt', { type: 'text/plain' }));
		files.files = transfer.files;
		form.append(files);
		document.body.append(form);
		// After this evaluation has answered, so the navigation the submit
		// starts cannot take its execution context away first.
		setTimeout(() => form.submit(), 0);
	}, chat.url);
	const refusal = await refused;
	expect(refusal.status()).toBe(403);
	expect(refusal.request().isNavigationRequest()).toBe(true);
	const sent = await refusal.request().allHeaders();
	expect(sent['origin']).toBe(host.origin);
	expect(sent['content-type']).toMatch(/^multipart\/form-data; boundary=/);
	expect(await executionCount(kf.baseURL, chat.workflowId)).toBe(0);
	// The same post from the allowed site's origin, as a server can send it,
	// is taken: the refusal is the origin's, not the post's.
	const allowed = await request.post(chat.url, {
		headers: { Origin: 'https://shop.example' },
		multipart: {
			action: 'sendMessage',
			sessionId: 'cross-site-2',
			chatInput: 'From the shop',
			files: { name: 'note.txt', mimeType: 'text/plain', buffer: Buffer.from('hello') }
		}
	});
	expect(allowed.status()).toBe(200);
	expect(await allowed.json()).toMatchObject({ output: 'Echo: From the shop' });
	expect(await executionCount(kf.baseURL, chat.workflowId)).toBe(1);
});

test('the hosted page always takes its own messages, whichever sites its allowed origins name', async ({ page, kf }) => {
	const chat = await publishChat(
		kf.baseURL,
		echoChatDocument('Listed chat', { options: { title: 'Warung Sari', allowedOrigins: 'https://shop.example' } })
	);
	const { faults } = await watchForFaults(page);
	await page.goto(chat.url);
	await expect(page.locator('.kf-title')).toHaveText('Warung Sari');

	const answered = page.waitForResponse((response) => response.request().method() === 'POST' && response.url() === chat.url);
	await sendChat(page, 'Do you open on Sunday?');
	const response = await answered;
	expect(response.status()).toBe(200);
	// The page's own post names its origin, the instance's, which the list
	// does not need to.
	expect(await response.request().headerValue('origin')).toBe(new URL(kf.baseURL).origin);
	await expect(botMessages(page).last()).toContainText('Echo: Do you open on Sunday?', { timeout: 30_000 });
	expect(await faults()).toEqual([]);
});
