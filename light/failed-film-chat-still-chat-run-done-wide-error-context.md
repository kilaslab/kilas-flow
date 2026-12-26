# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: film.spec.ts >> chat still chat-run-done-wide
- Location: film/film.spec.ts:387:2

# Error details

```
Error: expect(locator).toContainText(expected) failed

Locator: getByTestId('workflow-chat-messages').locator('[data-role="assistant"]')
Expected substring: "set one aside"
Timeout: 60000ms
Error: element(s) not found

Call log:
  - Expect "toContainText" getByTestId('workflow-chat-messages').locator('[data-role="assistant"]') with timeout 60000ms
  - waiting for getByTestId('workflow-chat-messages').locator('[data-role="assistant"]')

```

```yaml
- button "Skip to content"
- complementary:
  - link "KilasFlow":
    - /url: /app/workflows
  - button "Expand sidebar"
  - navigation "Workspace navigation":
    - link "Overview":
      - /url: /overview
    - link "Workflows":
      - /url: /app/workflows
    - link "Executions":
      - /url: /executions
    - link "Schedules":
      - /url: /schedules
    - link "Credentials":
      - /url: /credentials
    - link "Data tables":
      - /url: /datastores
    - link "API":
      - /url: /apis
    - link "Settings":
      - /url: /settings
  - button "Help"
  - 'button "Theme: Light"'
  - combobox "Language": English
- main:
  - region "Workflow editor":
    - link "All workflows":
      - /url: /app/workflows
    - 'heading "Rename workflow: Kopi Kilas assistant" [level=1]':
      - 'button "Rename workflow: Kopi Kilas assistant"': Kopi Kilas assistant
    - button "Export as n8n JSON"
    - button "Add step"
    - button "Undo" [disabled]
    - button "Redo" [disabled]
    - button "Save" [disabled]
    - button "Test run"
    - button "Execute"
    - navigation "Workflow views":
      - link "Editor":
        - /url: /app/workflows/wf_01a2b2a9-08fc-757b-bcc2-2bccc9ab74a5
      - link "Executions":
        - /url: /app/workflows/wf_01a2b2a9-08fc-757b-bcc2-2bccc9ab74a5/executions
    - button "Workflow settings"
    - button "History"
    - button "Keyboard shortcuts"
    - text: Inactive
    - switch "Workflow active"
    - text: All changes saved
    - paragraph
    - paragraph
    - application:
      - img
      - img:
        - group "Customer message main to Shop assistant main"
      - img:
        - group "Chat model model to Shop assistant model"
      - img:
        - group "Conversation memory memory to Shop assistant memory"
      - img:
        - group "Check stock tool to Shop assistant tools"
      - text: 1 item 1 item 1 item 1 item
      - group "Customer message":
        - button "Open chat"
        - img "Succeeded, 1 item": "1"
        - paragraph: Customer message
        - button "Customer message output main"
      - group "Shop assistant":
        - text: Shop assistant
        - img "Failed"
        - button "Shop assistant input main"
        - button "Shop assistant output main"
        - button "Add a step after Shop assistant"
        - button "Shop assistant Chat Model attachment"
        - text: Chat Model
        - button "Shop assistant Memory attachment"
        - text: Memory
        - button "Shop assistant Tools attachment"
        - text: Tools
        - button "Shop assistant Output Parser attachment"
        - button "Add a Output Parser to Shop assistant"
        - text: Output Parser
      - group "Chat model":
        - img "Succeeded, 1 item": "1"
        - paragraph: Chat model
        - paragraph: house-model
        - button "Chat model provides model"
      - group "Conversation memory":
        - img "Succeeded, 1 item": "1"
        - paragraph: Conversation memory
        - button "Conversation memory provides memory"
      - group "Check stock":
        - img "Succeeded, 1 item": "1"
        - paragraph: Check stock
        - paragraph: GET http://api.kopikilas.example/stock
        - button "Check stock provides tool"
      - link "Svelte Flow attribution":
        - /url: https://svelteflow.dev?utm_source=attribution
        - text: Svelte Flow
      - img
      - button "Zoom In"
      - button "Zoom Out"
      - button "Fit View"
      - button "Tidy up"
    - button "Hide chat" [expanded]
    - status
    - alert:
      - paragraph:
        - text: "Run failed: Shop assistant: request target is not allowed: host \"api.kopikilas.example\" is not in the allowed list"
        - link "View execution (Opens in a new tab)":
          - /url: /executions/exec_01a2b2a9-0f10-77ba-82ee-26855027cdab
      - button "Dismiss"
    - region "Chat and logs":
      - separator "Resize the panel"
      - button "Chat"
      - button "Session 602cc…, copy the full session ID": Session 602cc…
      - button "Reset session"
      - button "Logs"
      - button "Chat and logs" [expanded]
      - region "Chat":
        - group "You":
          - group "Message actions":
            - button "Send again"
            - button "Copy to input"
          - paragraph: Is the Toraja still in stock?
        - paragraph: Shop assistant could not finish
        - paragraph: "request target is not allowed: host \"api.kopikilas.example\" is not in the allowed list"
        - button "Try again"
        - button "Show in logs"
        - link "View execution":
          - /url: /executions/exec_01a2b2a9-0f10-77ba-82ee-26855027cdab
        - text: Type a message, or press ↑ for the previous one
        - textbox "Type a message, or press ↑ for the previous one"
        - button "Send" [disabled]
        - paragraph: Enter to send · Shift+Enter for a new line
      - separator "Resize the chat"
      - list "Steps of the run":
        - listitem:
          - 'button "Succeeded: Customer message 0 ms"'
        - listitem:
          - 'button "Succeeded: Chat model 0 ms"'
        - listitem:
          - 'button "Succeeded: Conversation memory 0 ms"'
        - listitem:
          - 'button "Succeeded: Check stock 0 ms"'
        - listitem:
          - 'button "Failed: Shop assistant 0 ms"'
- region "Notifications alt+T"
```

# Test source

```ts
  293 | 				kf.baseURL,
  294 | 				agentChatDocument('Kopi Kilas assistant', { mode: 'webhook', options: { allowedOrigins: host.origin, responseMode: 'streaming' } }, { baseURL: model.baseURL, stream: true })
  295 | 			);
  296 | 			const url = host.serve(
  297 | 				'/',
  298 | 				widgetHostPage({
  299 | 					instance: kf.baseURL,
  300 | 					title: 'Kopi Kilas',
  301 | 					body: SHOP_PAGE,
  302 | 					chat: {
  303 | 						webhookUrl: chat.url,
  304 | 						mode: 'window',
  305 | 						theme: 'light',
  306 | 						enableStreaming: true,
  307 | 						initialMessages: ['Hi! Questions about beans or your subscription?'],
  308 | 						i18n: { title: 'Kopi Kilas', subtitle: 'We reply in a few seconds' }
  309 | 					}
  310 | 				})
  311 | 			);
  312 | 			await page.emulateMedia({ colorScheme: 'light' });
  313 | 			await page.goto(url);
  314 | 			await page.getByRole('button', { name: 'Open chat' }).click();
  315 | 			await page.locator('textarea.kf-input').focus();
  316 | 			await settle(page, 1200);
  317 | 			const rec = new Recorder(page, 'widget', 10);
  318 | 			model.chunkDelayMs = 0.05 * 1000 * 10;
  319 | 			await rec.begin({ x: 640, y: 640 });
  320 | 			await rec.hold(0.25);
  321 | 			await rec.type('Can I skip next month?', 0.06);
  322 | 			await rec.hold(0.25);
  323 | 			rec.mark('send');
  324 | 			await page.keyboard.press('Enter');
  325 | 			await expect(page.locator('.kf-message[data-role="bot"][data-status="done"]').last()).toContainText('until then', { timeout: 120_000 });
  326 | 			rec.mark('answered');
  327 | 			await rec.hold(1.6);
  328 | 			await rec.end();
  329 | 		} finally {
  330 | 			await kf.close();
  331 | 			await model.close();
  332 | 			await host.close();
  333 | 		}
  334 | 	});
  335 | });
  336 | 
  337 | const SHOP_PAGE = `
  338 | <style>
  339 | 	body { margin: 0; font-family: 'Inter', system-ui, -apple-system, 'Segoe UI', sans-serif; color: #1f2937; background: #fafaf9; }
  340 | 	header { display: flex; align-items: center; justify-content: space-between; padding: 20px 64px; border-bottom: 1px solid #e7e5e4; background: #fff; }
  341 | 	header strong { font-size: 20px; }
  342 | 	nav a { margin-left: 28px; color: #57534e; text-decoration: none; }
  343 | 	.hero { padding: 88px 64px 56px; max-width: 760px; }
  344 | 	.hero h1 { font-size: 48px; line-height: 1.1; margin: 0 0 20px; }
  345 | 	.hero p { font-size: 19px; line-height: 1.6; color: #57534e; margin: 0 0 28px; }
  346 | 	.hero a { display: inline-block; padding: 14px 22px; border-radius: 10px; background: #0f766e; color: #fff; text-decoration: none; font-weight: 600; }
  347 | 	.cards { display: grid; grid-template-columns: repeat(3, minmax(0, 260px)); gap: 20px; padding: 0 64px; }
  348 | 	.card { background: #fff; border: 1px solid #e7e5e4; border-radius: 14px; padding: 20px; }
  349 | 	.card h2 { font-size: 17px; margin: 0 0 8px; }
  350 | 	.card p { margin: 0; color: #57534e; line-height: 1.5; }
  351 | </style>
  352 | <header><strong>Kopi Kilas</strong><nav><a href="#">Beans</a><a href="#">Subscriptions</a><a href="#">Wholesale</a></nav></header>
  353 | <section class="hero"><h1>Fresh-roasted beans, at your door every month.</h1>
  354 | <p>Single-origin coffee from Bali, Flores and Toraja, roasted to order and shipped within two days.</p><a href="#">Start a subscription</a></section>
  355 | <section class="cards"><div class="card"><h2>Roasted to order</h2><p>Every bag is roasted the week it ships.</p></div>
  356 | <div class="card"><h2>Pause any time</h2><p>Skip a month or change beans from your account.</p></div>
  357 | <div class="card"><h2>Free shipping</h2><p>On every subscription across Indonesia.</p></div></section>`;
  358 | 
  359 | test('chat run, wide', async ({ page, kf }) => {
  360 | 	await page.setViewportSize({ width: 960, height: 660 });
  361 | 	await openAssistant(page, kf);
  362 | 	await page.getByTestId('workflow-chat-input').fill(QUESTION);
  363 | 	await settle(page);
  364 | 	const rate = 5;
  365 | 	delay = { api: 0.55 * 1000 * rate, model: 0.6 * 1000 * rate, chunk: 0.045 * 1000 * rate };
  366 | 	const send = await centre(page, page.getByTestId('workflow-chat-send'));
  367 | 	const rec = new Recorder(page, 'chat-run', rate);
  368 | 	await rec.begin({ x: send.x - 160, y: send.y - 90 });
  369 | 	await rec.glide(send.x, send.y, 0.5);
  370 | 	rec.mark('send');
  371 | 	await page.mouse.down();
  372 | 	await page.mouse.up();
  373 | 	await rec.hold(0.2);
  374 | 	await rec.glide(send.x + 60, send.y - 150, 0.6);
  375 | 	await expect(page.getByTestId('workflow-chat-messages').locator('[data-role="assistant"]')).toContainText('set one aside', { timeout: 120_000 });
  376 | 	rec.mark('answered');
  377 | 	await rec.hold(2);
  378 | 	await rec.end();
  379 | 	await still(page, 'chat-run-done');
  380 | 	await page.setViewportSize({ width: 1200, height: 750 });
  381 | 	await page.getByTestId('workflow-canvas').focus();
  382 | 	await page.keyboard.press('1');
  383 | 	await still(page, 'chat-run-done-wide');
  384 | });
  385 | 
  386 | for (const [name, width, height] of [['chat-run-done', 960, 660], ['chat-run-done-wide', 1200, 750]] as const)
  387 | 	test(`chat still ${name}`, async ({ page, kf }) => {
  388 | 		await page.setViewportSize({ width, height });
  389 | 		delay = { api: 120, model: 700, chunk: 25 };
  390 | 		await openAssistant(page, kf);
  391 | 		await page.getByTestId('workflow-chat-input').fill(QUESTION);
  392 | 		await page.getByTestId('workflow-chat-send').click();
> 393 | 		await expect(page.getByTestId('workflow-chat-messages').locator('[data-role="assistant"]')).toContainText('set one aside', { timeout: 60_000 });
      |                                                                                               ^ Error: expect(locator).toContainText(expected) failed
  394 | 		await page.waitForTimeout(1200);
  395 | 		const close = page.getByRole('button', { name: /dismiss|close/i }).filter({ visible: true });
  396 | 		console.log(`FILM closers ${JSON.stringify(await close.evaluateAll((all) => all.map((one) => one.getAttribute('aria-label') ?? one.textContent)))}`);
  397 | 		await page.getByTestId('workflow-canvas').getByRole('button', { name: /^(Dismiss|Close)/ }).first().click({ timeout: 3000 }).catch(() => close.first().click({ timeout: 3000 }));
  398 | 		await page.getByTestId('workflow-canvas').focus();
  399 | 		await page.keyboard.press('1');
  400 | 		await page.mouse.move(width - 4, 80);
  401 | 		await still(page, name);
  402 | 	});
  403 | 
  404 | test('orders run, wide', async ({ page, kf }) => {
  405 | 	const workflow = await createWorkflow(kf.baseURL, ordersFlow());
  406 | 	await page.goto(`${kf.baseURL}/app/workflows/${workflow.id}`);
  407 | 	await expect(graphNode(page, 'log')).toBeVisible();
  408 | 	await page.getByTestId('workflow-canvas').focus();
  409 | 	await page.keyboard.press('1');
  410 | 	await settle(page, 1200);
  411 | 	await still(page, 'orders-idle');
  412 | 	const rate = 5;
  413 | 	delay = { api: 0.21 * 1000 * rate, model: 0, chunk: 0 };
  414 | 	const run = await centre(page, page.getByTestId('toolbar-run'));
  415 | 	const rec = new Recorder(page, 'orders-run', rate);
  416 | 	await rec.begin({ x: run.x - 140, y: run.y + 130 });
  417 | 	await rec.glide(run.x, run.y, 0.55);
  418 | 	rec.mark('run');
  419 | 	await page.mouse.down();
  420 | 	await page.mouse.up();
  421 | 	await rec.hold(0.15);
  422 | 	await rec.glide(run.x - 40, run.y + 210, 0.8);
  423 | 	await expect(graphNode(page, 'log').locator('[data-run-status]')).toHaveAttribute('data-run-status', 'succeeded', { timeout: 120_000 });
  424 | 	rec.mark('done');
  425 | 	await rec.hold(2.2);
  426 | 	await rec.end();
  427 | 	await still(page, 'orders-done');
  428 | 	const state = await fetch(`${kf.baseURL}/api/v1/workflows/${workflow.id}`);
  429 | 	console.log(`FILM orders ${state.status}`);
  430 | });
  431 | 
  432 | test('api reference', async ({ page }) => {
  433 | 	const { publishOrdersApi } = await import('../fixtures/api-endpoints');
  434 | 	const api = await publishOrdersApi({ publicDocs: true });
  435 | 	try {
  436 | 		await page.goto(`${api.server.baseURL.replace('127.0.0.1', 'flows.kopikilas.example')}${api.baseUrl}/docs`);
  437 | 		await expect(page.getByText('Place an order').first()).toBeVisible();
  438 | 		await page.getByText('Place an order').first().click();
  439 | 		await settle(page, 2000);
  440 | 		await still(page, 'api-reference');
  441 | 	} finally {
  442 | 		await api.server.close();
  443 | 	}
  444 | });
  445 | 
```