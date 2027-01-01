import { canvas, callThenSay, expect, expr, field, fit, flow, node, panel, shoot, snug, test, tile, wire, type App, type Shop } from './kit';

// guides/ai-agents and concepts/chat-trigger.

const PROMPT = 'You answer questions for a small coffee roaster. Check the stock before you promise anything.';
const QUESTION = 'Is the Toraja still in stock?';
const ANSWER = 'Yes, there are **18 bags** of Toraja 250 g. Order before 3 pm and it ships today.';

async function assistant(app: App, shop: Shop, agent: Record<string, unknown> = {}) {
	const { id } = await app.credential('OpenAI', 'openAiApi', { apiKey: 'sk-sample', url: `${shop.url}/v1` });
	shop.answer = callThenSay('check_stock', {}, ANSWER);
	const model = (key: string, name: string, x: number) =>
		node(key, name, 'lmChatOpenAi', x, 230, { model: { __rl: true, mode: 'list', value: 'gpt-5-mini' } }, { credentials: { openAiApi: id } });
	return {
		model,
		document: flow(
			'Shop assistant',
			[
				node('chat', 'When chat message received', 'chatTrigger', 0, 0),
				node('agent', 'AI Agent', 'agent', 340, 0, { systemMessage: PROMPT, prompt: expr('{{ $json.chatInput }}'), ...agent }),
				model('model', 'OpenAI Chat Model', 180),
				node('memory', 'Simple Memory', 'memoryBuffer', 400, 230, { sessionIdType: 'fromInput', sessionKey: expr('{{ $json.sessionId }}') }),
				node('stock', 'Check stock', 'httpTool', 620, 230, { toolName: 'check_stock', toolDescription: 'Says how many bags of each coffee are in stock', method: 'GET', url: `${shop.url}/stock` })
			],
			[
				wire('chat', 'agent'),
				wire('model', 'agent', 'model', 'model', 'ai_languageModel'),
				wire('memory', 'agent', 'memory', 'memory', 'ai_memory'),
				wire('stock', 'agent', 'tool', 'tools', 'ai_tool')
			]
		)
	};
}

test('agent parts', async ({ app, page }) => {
	await app.open(flow('Shop assistant', [node('chat', 'When chat message received', 'chatTrigger', 0, 0), node('agent', 'AI Agent', 'agent', 340, 0, { systemMessage: PROMPT })], [wire('chat', 'agent')]));
	await fit(page);
	const slot = (name: string) => canvas(page).getByRole('button', { name: `Add a ${name} to AI Agent` });
	await shoot(page, 'agent-slots', {
		of: [tile(page, 'chat'), tile(page, 'agent'), slot('Tools')],
		pad: { top: 40, bottom: 44, left: 40, right: 70 },
		marks: [slot('Chat Model'), slot('Memory'), slot('Tools')].map((at) => ({ at, badge: 'under' as const, pad: 5 }))
	});
});

test('agent workflow', async ({ app, page, shop }) => {
	await page.setViewportSize({ width: 1200, height: 860 });
	const { document } = await assistant(app, shop);
	await app.open(document);
	await fit(page);
	await shoot(page, 'agent-canvas', { of: ['chat', 'agent', 'model', 'stock'].map((id) => tile(page, id)), pad: { top: 40, bottom: 30, left: 40, right: 60 } });
	await tile(page, 'agent').click();
	await shoot(page, 'node-ai-agent', { of: await snug(panel(page)), pad: 0, marks: [field(page, 'prompt'), field(page, 'systemMessage')] });
	const options = field(page, 'options');
	await options.scrollIntoViewIfNeeded();
	await options.getByRole('button', { name: /Add option/ }).or(options.getByRole('combobox')).first().click();
	await shoot(page, 'agent-options', { of: [page.getByRole('listbox'), options], pad: { top: 12, bottom: 16, left: 20, right: 12 } });
	await page.keyboard.press('Escape');
	await tile(page, 'stock').click();
	await shoot(page, 'node-http-request-tool', { of: await snug(panel(page)), pad: 0, marks: [field(page, 'toolName'), field(page, 'toolDescription')] });
	await page.route('**/load-options', (route) => route.fulfill({ json: { options: [{ label: 'gpt-5-mini', value: 'gpt-5-mini' }] } }));
	await tile(page, 'model').click();
	await shoot(page, 'node-openai-chat-model', { of: await snug(panel(page)), pad: 0, marks: [page.getByTestId('credential-select').first(), field(page, 'model')] });
});

test('agent chat', async ({ app, page, shop }) => {
	await page.setViewportSize({ width: 1040, height: 760 });
	const { document } = await assistant(app, shop);
	await app.open(document);
	await fit(page);
	await page.getByTestId('workflow-chat-button').click();
	await page.getByTestId('workflow-chat-input').fill(QUESTION);
	await page.getByTestId('workflow-chat-send').click();
	await expect(page.getByTestId('workflow-chat-messages')).toContainText('18 bags', { timeout: 30_000 });
	await expect(page.getByTestId('canvas-notes')).toContainText('Run succeeded');
	const logs = page.getByTestId('ai-logs-panel').locator('xpath=ancestor::*[@data-layout][1]');
	await shoot(page, 'agent-chat', {
		of: canvas(page).locator('xpath=ancestor::*[@data-workflow-editor][1]'),
		pad: 0,
		marks: [{ at: page.getByTestId('workflow-chat-button') }, { at: page.getByTestId('workflow-chat-input') }, { at: logs, pad: -3, badge: 'above' }],
		settle: 900
	});
});

test('fallback model', async ({ app, page, shop }) => {
	const { document, model } = await assistant(app, shop, { needsFallback: true });
	document.nodes.push(model('second', 'Second model', -20));
	document.connections.push(wire('second', 'agent', 'model', 'fallbackModel', 'ai_languageModel'));
	await app.open(document);
	await fit(page);
	await shoot(page, 'agent-fallback', { of: ['chat', 'agent', 'model', 'second', 'memory', 'stock'].map((id) => tile(page, id)), pad: 30 });
});

test('agent team', async ({ app, page, shop }) => {
	const { model } = await assistant(app, shop);
	await app.open(
		flow(
			'Shop team',
			[
				node('chat', 'When chat message received', 'chatTrigger', 0, 0),
				node('agent', 'Shop assistant', 'agent', 320, 0, { systemMessage: 'You talk to the customer. Ask the specialists for facts.' }),
				model('model', 'OpenAI Chat Model', 180),
				node('orders', 'Order specialist', 'agentTool', 400, 230, { toolName: 'order_specialist', toolDescription: 'Looks up orders and returns. Give it the order number.' }),
				node('coffee', 'Coffee specialist', 'agentTool', 700, 230, { toolName: 'coffee_specialist', toolDescription: 'Knows every coffee, how it tastes and how to brew it.' })
			],
			[
				wire('chat', 'agent'),
				wire('model', 'agent', 'model', 'model', 'ai_languageModel'),
				wire('orders', 'agent', 'tool', 'tools', 'ai_tool'),
				wire('coffee', 'agent', 'tool', 'tools', 'ai_tool')
			]
		)
	);
	await fit(page);
	await shoot(page, 'agent-team', { of: ['chat', 'agent', 'model', 'orders', 'coffee'].map((id) => tile(page, id)), pad: 40 });
});

test('human review', async ({ app, page, shop }) => {
	const { document } = await assistant(app, shop);
	shop.answer = callThenSay('refund_order', { order: 'KK2041', amount: 420000 }, 'Order KK2041 is refunded.');
	const tool = node('stock', 'Refund order', 'httpTool', 620, 430, {
		toolName: 'refund_order',
		toolDescription: 'Refunds an order',
		method: 'GET',
		url: expr(`${shop.url}/refund?order={{ $fromAI('order') }}&amount={{ $fromAI('amount', 'how much', 'number') }}`)
	});
	document.nodes = [
		node('start', 'Manual Trigger', 'manual', 0, 0),
		...document.nodes.filter((one) => one.id !== 'stock' && one.id !== 'chat' && one.id !== 'memory').map((one) => (one.id === 'agent' ? { ...one, parameters: { systemMessage: PROMPT, prompt: 'The bag from order KK2041 arrived torn. I want my money back.' } } : one)),
		node('review', 'Human Review', 'humanReview', 620, 230, { channel: 'page' }),
		tool
	];
	document.connections = [
		wire('start', 'agent'),
		wire('model', 'agent', 'model', 'model', 'ai_languageModel'),
		wire('review', 'agent', 'tool', 'tools', 'ai_tool'),
		wire('stock', 'review', 'tool', 'tools', 'ai_tool')
	];
	const id = await app.open(document);
	await fit(page);
	await shoot(page, 'human-review-canvas', { of: ['start', 'agent', 'model', 'review', 'stock'].map((one) => tile(page, one)), pad: 40, marks: [{ at: tile(page, 'review'), pad: 2 }] });
	const run = await app.run(id, ['waiting']);
	await page.setViewportSize({ width: 820, height: 760 });
	await page.goto(`/executions/${run}`.replace(/^/, 'http://localhost:8080'));
	const question = page.getByTestId('waiting-question');
	await expect(question).toContainText('420000');
	const review = question.getByRole('link', { name: 'Review' });
	await shoot(page, 'human-review-waiting', { of: question, pad: 20, marks: [review] });
	const [answer] = await Promise.all([page.waitForEvent('popup'), review.click()]);
	await answer.getByRole('button', { name: 'Approve' }).waitFor();
	await shoot(answer, 'human-review-page', { of: answer.getByRole('main'), pad: 0 });
});

test('public chat', async ({ app, page, shop }) => {
	const { document } = await assistant(app, shop);
	document.nodes[0]!.parameters = {
		public: true,
		initialMessages: 'Hi! Ask me about our coffee or your order.',
		options: { title: 'Kopi Kilas', subtitle: 'We answer in a few seconds', inputPlaceholder: 'Type your question' }
	};
	const id = await app.open(document);
	await app.api('POST', `/workflows/${id}/activate`);
	await app.edit(id);
	await tile(page, 'chat').click();
	const address = page.getByTestId('webhook-address').first();
	await expect(address).toContainText('Live');
	await shoot(page, 'node-when-chat-message-received', { of: await snug(panel(page)), pad: 0, marks: [field(page, 'public'), address.getByRole('button', { name: 'Copy URL' })] });
	const [{ url }] = await (await page.request.get(`http://localhost:8080/api/v1/workflows/${id}/webhooks`)).json();
	await page.setViewportSize({ width: 720, height: 620 });
	await page.emulateMedia({ colorScheme: test.info().project.name as 'light' | 'dark' });
	await page.goto(`http://localhost:8080${url}`);
	await page.locator('textarea.kf-input').fill(QUESTION);
	await page.getByRole('button', { name: 'Send message' }).click();
	await expect(page.locator('.kf-message[data-role="bot"][data-status="done"]').last()).toContainText('18 bags', { timeout: 30_000 });
	await shoot(page, 'chat-hosted');
});
