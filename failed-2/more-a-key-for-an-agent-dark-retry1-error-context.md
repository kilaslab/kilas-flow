# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: more.spec.ts >> a key for an agent
- Location: docs-pictures/more.spec.ts:132:1

# Error details

```
TimeoutError: locator.scrollIntoViewIfNeeded: Timeout 10000ms exceeded.
Call log:
  - waiting for getByRole('button', { name: 'Connect an AI agent' })

```

# Page snapshot

```yaml
- generic [ref=e2]:
  - generic [ref=e3]:
    - button "Skip to content" [ref=e4]
    - generic [ref=e5]:
      - complementary [ref=e6]:
        - generic [ref=e7]:
          - link "KilasFlow" [ref=e8] [cursor=pointer]:
            - /url: /app/workflows
            - generic [aria-hidden] [ref=e9]: K
          - button "Collapse sidebar" [expanded] [ref=e11]
        - navigation "Workspace navigation" [ref=e14]:
          - link "Overview" [ref=e15] [cursor=pointer]:
            - /url: /overview
          - link "Workflows" [ref=e17] [cursor=pointer]:
            - /url: /app/workflows
          - link "Executions" [ref=e19] [cursor=pointer]:
            - /url: /executions
          - link "Schedules" [ref=e21] [cursor=pointer]:
            - /url: /schedules
          - link "Credentials" [ref=e23] [cursor=pointer]:
            - /url: /credentials
          - link "Data tables" [ref=e25] [cursor=pointer]:
            - /url: /datastores
          - link "API" [ref=e27] [cursor=pointer]:
            - /url: /apis
          - link "Settings" [ref=e29] [cursor=pointer]:
            - /url: ""
        - generic [ref=e31]:
          - button "Help" [ref=e32]
          - 'button "Theme: Dark" [ref=e34]':
            - generic [ref=e36]: Theme
            - generic [ref=e37]: Dark
          - combobox "Language" [ref=e38]:
            - generic "English" [ref=e39]
      - generic [ref=e40]:
        - navigation "Breadcrumb" [ref=e42]:
          - list [ref=e43]:
            - listitem [ref=e44]: Settings
        - main [ref=e45]:
          - generic [ref=e46]:
            - generic [ref=e48]:
              - heading "Settings" [level=1] [ref=e49]
              - paragraph [ref=e50]: Account, API keys for server-to-server calls, variables your workflows share, and this instance.
            - generic [ref=e51]:
              - region "Account" [ref=e52]:
                - heading "Account" [level=2] [ref=e53]
                - paragraph [ref=e54]: Nobody signs in on this server, so there is no account to show. Anyone who can reach it can use everything on it.
              - region "Language" [ref=e55]:
                - heading "Language" [level=2] [ref=e56]
                - paragraph [ref=e57]: The language of these pages, in this browser. Your workflows and data stay as they are.
                - combobox "Language" [ref=e58]:
                  - generic "English" [ref=e59]
              - region "API keys" [ref=e60]:
                - generic [ref=e61]:
                  - generic [ref=e62]:
                    - heading "API keys" [level=2] [ref=e63]
                    - paragraph [ref=e64]: Keys authenticate server-to-server calls. A key's secret is shown once and never again.
                    - note [ref=e65]: This server asks nobody to sign in, so the API accepts calls without a key. Keys you create now count once it does.
                  - button "New API key" [ref=e67]
                - generic [ref=e70]:
                  - heading "No API keys yet" [level=2] [ref=e73]
                  - paragraph [ref=e74]: "Create one now so it is ready: keys count once this server asks for a sign-in."
              - region "Variables" [ref=e75]:
                - heading "Variables" [level=2] [ref=e76]
                - paragraph [ref=e77]: Key/value pairs every workflow in this workspace reads as $vars.KEY. A run reads them when it starts.
                - note [ref=e78]: Values are stored as plain text and shown to anyone who can open this page. Put secrets in a credential instead.
                - generic [ref=e79]:
                  - generic [ref=e80]:
                    - generic [ref=e81]: Key
                    - textbox "Key" [ref=e82]:
                      - /placeholder: API_BASE
                  - generic [ref=e83]:
                    - generic [ref=e84]: Value
                    - textbox "Value" [ref=e85]
                  - button "Add variable" [ref=e86]
                - generic [ref=e89]:
                  - heading "No variables yet" [level=2] [ref=e92]
                  - paragraph [ref=e93]: Add a base URL, an environment name or any other value your workflows share.
              - region "Node packs, embedding and tenants" [ref=e94]:
                - heading "Node packs, embedding and tenants" [level=2] [ref=e95]
                - paragraph [ref=e96]: These are set by whoever operates this instance, outside the dashboard. Node packs and embedding are read from the server configuration when it starts, and tenants are managed through the operator API.
                - list [ref=e97]:
                  - listitem [ref=e98]:
                    - link "Node packs (opens in a new tab)" [ref=e99] [cursor=pointer]:
                      - /url: https://kilaslab.github.io/kilas-flow/reference/node-packs/
                      - text: Node packs
                      - generic [ref=e101]: (opens in a new tab)
                  - listitem [ref=e102]:
                    - link "Embedding the editor (opens in a new tab)" [ref=e103] [cursor=pointer]:
                      - /url: https://kilaslab.github.io/kilas-flow/guides/embedding/
                      - text: Embedding the editor
                      - generic [ref=e105]: (opens in a new tab)
                  - listitem [ref=e106]:
                    - link "Tenants (opens in a new tab)" [ref=e107] [cursor=pointer]:
                      - /url: https://kilaslab.github.io/kilas-flow/operate/tenants/
                      - text: Tenants
                      - generic [ref=e109]: (opens in a new tab)
              - region "About this instance" [ref=e110]:
                - heading "About this instance" [level=2] [ref=e111]
                - generic [ref=e112]:
                  - generic [ref=e113]:
                    - term [ref=e114]: Status
                    - definition [ref=e115]: ok
                  - generic [ref=e116]:
                    - term [ref=e117]: Version
                    - definition [ref=e118]: f5ca092
  - region "Notifications alt+T"
```

# Test source

```ts
  36  | 	await page.route(`${APP}/**`, async (route) => {
  37  | 		if (!route.request().url().includes('/api/v1/')) return route.fallback();
  38  | 		if ((route.request().headers().accept ?? '').includes('event-stream')) return route.fallback();
  39  | 		const response = await route.fetch();
  40  | 		await route.fulfill({ response, body: (await response.text()).replaceAll(baseUrl, '/endpoints/k7m2q9x4tb') });
  41  | 	});
  42  | 	await page.setViewportSize({ width: 1040, height: 760 });
  43  | 	await app.edit(id);
  44  | 	await tile(page, 'call').click();
  45  | 	await shoot(page, 'endpoint-settings', { of: await snug(panel(page), field(page, 'path')), pad: 0, marks: [panel(page).getByRole('button', { name: /^Copy/ }).first(), field(page, 'method'), field(page, 'path')] });
  46  | 	await page.goto(`${APP}/apis`);
  47  | 	await expect(page.getByTestId('api-routes')).toContainText('/v1/hello/:name');
  48  | 	await shoot(page, 'apis', { of: { x: 0, y: 0, width: 1040, height: 620 }, pad: 0, marks: [page.getByRole('link', { name: 'API', exact: true }).first()] });
  49  | });
  50  | 
  51  | test('form', async ({ app, page }) => {
  52  | 	const id = await app.open(
  53  | 		flow('Contact form', [
  54  | 			node('form', 'Contact form', 'formTrigger', 0, 0, {
  55  | 				formTitle: 'Contact us',
  56  | 				formDescription: 'We answer within one working day.',
  57  | 				path: 'contact',
  58  | 				formFields: {
  59  | 					values: [
  60  | 						{ fieldLabel: 'Name', fieldType: 'text', requiredField: true },
  61  | 						{ fieldLabel: 'Email', fieldType: 'email', requiredField: true },
  62  | 						{ fieldLabel: 'Request', fieldType: 'textarea', requiredField: true, placeholder: 'Tell us briefly' }
  63  | 					]
  64  | 				}
  65  | 			})
  66  | 		])
  67  | 	);
  68  | 	await app.api('POST', `/workflows/${id}/activate`);
  69  | 	const [{ url }] = await (await page.request.get(`${APP}/api/v1/workflows/${id}/webhooks`)).json();
  70  | 	await page.setViewportSize({ width: 720, height: 700 });
  71  | 	await page.emulateMedia({ colorScheme: test.info().project.name as 'light' | 'dark' });
  72  | 	await page.goto(`${APP}${url}`);
  73  | 	await page.getByLabel(/Name/).fill('Sari');
  74  | 	await page.getByLabel(/Email/).fill('sari@example.com');
  75  | 	await shoot(page, 'form-page', { of: page.locator('form'), pad: { top: 110, left: 32, right: 32, bottom: 24 } });
  76  | });
  77  | 
  78  | const QUESTION = {
  79  | 	formTitle: 'Order A-7 needs a yes',
  80  | 	formDescription: 'Ada ordered for 1800. Go ahead?',
  81  | 	formFields: {
  82  | 		values: [
  83  | 			{ fieldLabel: 'Decision', fieldType: 'radio', requiredField: true, fieldOptions: { values: [{ option: 'Approve' }, { option: 'Reject' }] } },
  84  | 			{ fieldLabel: 'Reason', fieldType: 'textarea' }
  85  | 		]
  86  | 	}
  87  | };
  88  | 
  89  | test('ask a person', async ({ app, page }) => {
  90  | 	await page.setViewportSize({ width: 1200, height: 900 });
  91  | 	const { id: mail } = await app.credential('Shop mail', 'smtp', { host: 'mail.kopikilas.example', port: 465, user: 'hello@kopikilas.example', password: 'sample' });
  92  | 	await app.open(
  93  | 		flow(
  94  | 			'Approve large orders',
  95  | 			[
  96  | 				node('hook', 'Webhook', 'webhook', 0, 0, { path: 'orders', httpMethod: 'POST' }),
  97  | 				node(
  98  | 					'ask',
  99  | 					'Ask the manager',
  100 | 					'emailSend',
  101 | 					240,
  102 | 					0,
  103 | 					{
  104 | 						operation: 'sendAndWait',
  105 | 						fromEmail: 'hello@kopikilas.example',
  106 | 						toEmail: 'manager@kopikilas.example',
  107 | 						subject: expr('Order {{ $json.body.id }} needs a yes'),
  108 | 						message: expr('{{ $json.body.customer }} ordered for {{ $json.body.total }}. Go ahead?'),
  109 | 						responseType: 'customForm',
  110 | 						formFields: QUESTION.formFields
  111 | 					},
  112 | 					{ credentials: { smtp: mail } }
  113 | 				)
  114 | 			],
  115 | 			[wire('hook', 'ask')]
  116 | 		)
  117 | 	);
  118 | 	await tile(page, 'ask').click();
  119 | 	await shoot(page, 'ask-settings', { of: await snug(panel(page)), pad: 0, marks: [field(page, 'operation'), field(page, 'responseType')] });
  120 | 	const { id } = await app.create(flow('Approve large orders', [node('start', 'Manual Trigger', 'manual', 0, 0), node('ask', 'Ask the manager', 'wait', 240, 0, { resume: 'form', ...QUESTION })], [wire('start', 'ask')]));
  121 | 	const run = await app.run(id, ['waiting']);
  122 | 	await page.setViewportSize({ width: 1040, height: 760 });
  123 | 	await page.goto(`${APP}/executions/${run}`);
  124 | 	const link = page.getByTestId('waiting-question').getByRole('link', { name: 'Review' });
  125 | 	await shoot(page, 'ask-waiting', { of: page.getByTestId('waiting-question'), pad: 16, marks: [link] });
  126 | 	const [answer] = await Promise.all([page.waitForEvent('popup'), link.click()]);
  127 | 	await answer.setViewportSize({ width: 720, height: 700 });
  128 | 	await answer.emulateMedia({ colorScheme: test.info().project.name as 'light' | 'dark' });
  129 | 	await shoot(answer, 'ask-page', { of: answer.locator('form'), pad: { top: 110, left: 32, right: 32, bottom: 24 } });
  130 | });
  131 | 
  132 | test('a key for an agent', async ({ app, page }) => {
  133 | 	await page.setViewportSize({ width: 1040, height: 860 });
  134 | 	await page.goto(`${APP}/settings`);
  135 | 	const connect = page.getByRole('button', { name: 'Connect an AI agent' });
> 136 | 	await connect.scrollIntoViewIfNeeded();
      |                ^ TimeoutError: locator.scrollIntoViewIfNeeded: Timeout 10000ms exceeded.
  137 | 	await connect.click();
  138 | 	const dialog = page.getByRole('dialog');
  139 | 	await shoot(page, 'agent-key', { of: dialog, pad: 0, marks: [dialog.getByRole('button', { name: 'Create key' })] });
  140 | 	void app;
  141 | });
  142 | 
  143 | test('transaction', async ({ app, page }) => {
  144 | 	const query = (id: string, name: string, x: number, y: number, text: string) => node(id, name, 'postgres', x, y, { operation: 'executeQuery', query: text }, { typeVersion: 2 });
  145 | 	const exists = { combinator: 'and', conditions: [{ leftValue: expr('{{ $json.id }}'), operator: { type: 'number', operation: 'exists' }, rightValue: '' }] };
  146 | 	await page.setViewportSize({ width: 1240, height: 640 });
  147 | 	await app.open(
  148 | 		flow(
  149 | 			'Take an order',
  150 | 			[
  151 | 				node('api', 'API Endpoint', 'apiEndpoint', 0, 0, { method: 'POST', version: 'v1', path: '/orders', responseMode: 'responseNode', authentication: 'none' }),
  152 | 				node('tx', 'Database Transaction', 'databaseTransaction', 240, 0, { database: 'postgres' }, { settings: { onError: 'continueErrorOutput' } }),
  153 | 				query('take', 'Take from stock', 480, 220, 'UPDATE products SET stock = stock - 1 WHERE id = $1 AND stock > 0 RETURNING id'),
  154 | 				node('left', 'Any left?', 'if', 700, 220, { conditions: exists }),
  155 | 				query('write', 'Write the order', 940, 140, 'INSERT INTO orders (product_id, email) VALUES ($1, $2) RETURNING id'),
  156 | 				node('stop', 'Sold out', 'stopAndError', 940, 320, { errorMessage: 'sold out' }),
  157 | 				node('yes', 'Respond with 201', 'respondToWebhook', 520, -60, { respondWith: 'json', responseCode: 201 }),
  158 | 				node('no', 'Respond with 409', 'respondToWebhook', 760, 20, { respondWith: 'json', responseCode: 409 })
  159 | 			],
  160 | 			[wire('api', 'tx'), wire('tx', 'take', 'loop'), wire('take', 'left'), wire('left', 'write', 'true'), wire('left', 'stop', 'false'), wire('write', 'tx'), wire('tx', 'yes', 'done'), wire('tx', 'no', 'error', 'main')]
  161 | 		)
  162 | 	);
  163 | 	await fit(page);
  164 | 	await shoot(page, 'transaction-canvas', { of: ['api', 'tx', 'take', 'left', 'write', 'stop', 'yes', 'no'].map((id) => tile(page, id)), pad: 30 });
  165 | 	void canvas;
  166 | });
  167 | 
  168 | test('chat widget', async ({ app, page, shop }) => {
  169 | 	const site = shop.url;
  170 | 	const { id } = await app.create(
  171 | 		flow('Website chat', [
  172 | 			node('chat', 'When chat message received', 'chatTrigger', 0, 0, { public: true, mode: 'webhook', options: { allowedOrigins: site } }),
  173 | 			node('answer', 'Answer', 'set', 240, 0, { include: 'none', assignments: { assignments: [{ id: 'a', name: 'output', type: 'string', value: 'Yes, every day before noon.' }] } })
  174 | 		], [wire('chat', 'answer')])
  175 | 	);
  176 | 	await app.api('POST', `/workflows/${id}/activate`);
  177 | 	const [{ url }] = await (await page.request.get(`${APP}/api/v1/workflows/${id}/webhooks`)).json();
  178 | 	const dark = test.info().project.name === 'dark';
  179 | 	shop.page = `<!doctype html><meta name="color-scheme" content="${dark ? 'dark' : 'light'}"><title>Kopi Kilas</title>
  180 | <style>body{margin:0;padding:56px 48px;font:17px/1.6 system-ui,sans-serif;background:${dark ? '#17130f' : '#f6efe6'};color:${dark ? '#f1e7da' : '#3a2a1d'}}h1{font-size:44px;line-height:1.1;margin:0 0 12px;max-width:9em}p{max-width:22em;margin:0}</style>
  181 | <h1>Coffee from Toraja, roasted on Tuesdays</h1><p>Order before noon and it leaves the same day.</p>
  182 | <script type="module" src="${APP}/chat-widget/v1/element.js"></script>
  183 | <kilasflow-chat webhook-url="${APP}${url}" title="Support" subtitle="We usually answer within a minute."></kilasflow-chat>`;
  184 | 	await page.setViewportSize({ width: 960, height: 640 });
  185 | 	await page.emulateMedia({ colorScheme: dark ? 'dark' : 'light' });
  186 | 	await page.goto(`${site}/site`);
  187 | 	await page.getByRole('button', { name: /chat/i }).first().click();
  188 | 	await page.locator('textarea.kf-input').fill('Do you deliver to Ubud?');
  189 | 	await page.getByRole('button', { name: 'Send message' }).click();
  190 | 	await expect(page.getByText('Yes, every day before noon.')).toBeVisible({ timeout: 20_000 });
  191 | 	await shoot(page, 'chat-widget');
  192 | });
  193 | 
```