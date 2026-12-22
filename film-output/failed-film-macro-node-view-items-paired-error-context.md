# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: film.spec.ts >> macro >> node view, items paired
- Location: film/film.spec.ts:215:2

# Error details

```
Error: expect(locator).toHaveAttribute(expected) failed

Locator: locator('[data-testid="workflow-canvas"]').locator('.svelte-flow__node[data-id="log"]').locator('[data-run-status]')
Expected: "succeeded"
Timeout: 60000ms
Error: element(s) not found

Call log:
  - Expect "toHaveAttribute" locator('[data-testid="workflow-canvas"]').locator('.svelte-flow__node[data-id="log"]').locator('[data-run-status]') with timeout 60000ms
  - waiting for locator('[data-testid="workflow-canvas"]').locator('.svelte-flow__node[data-id="log"]').locator('[data-run-status]')

```

```yaml
- complementary:
  - link "KilasFlow":
    - /url: /app/workflows
  - button "Collapse sidebar" [expanded]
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
  - 'button "Theme: Dark"': Theme Dark
  - combobox "Language": English
- main:
  - region "Workflow editor":
    - link "All workflows":
      - /url: /app/workflows
    - 'button "Rename workflow: Morning orders"': Morning orders
    - button "Export as n8n JSON"
    - button "Add step"
    - button "Undo" [disabled]
    - button "Redo" [disabled]
    - button "Tidy up"
    - button "Save" [disabled]
    - button "Test run"
    - button "Execute"
    - navigation "Workflow views":
      - link "Editor":
        - /url: /app/workflows/wf_01a29b13-8e8c-737a-87ca-63e1b463bc07
      - link "Executions":
        - /url: /app/workflows/wf_01a29b13-8e8c-737a-87ca-63e1b463bc07/executions
    - button "Workflow settings"
    - button "History"
    - button "Keyboard shortcuts"
    - text: Inactive
    - switch "Workflow active"
    - text: All changes saved
    - alert:
      - text: "Run failed: execute node \"Big order?\": condition left value \"={{ $json.total }}\" is not a number"
      - link "View execution":
        - /url: /executions/exec_01a29b13-8ff7-7a7a-ac32-b52a4a80e13f
    - paragraph
    - application:
      - img
      - img:
        - group "Every morning main to Fetch new orders main"
      - img:
        - group "Fetch new orders main to Add tax main"
      - img:
        - group "Add tax main to Big order? main"
      - img:
        - group "Big order? true to Book a courier main"
      - img:
        - group "Big order? false to Send to post office main"
      - img:
        - group "Book a courier main to Bring together input1"
      - img:
        - group "Send to post office main to Bring together input2"
      - img:
        - group "Bring together main to Tell the team main"
      - text: 1 item 6 items 6 items
      - group "Every morning":
        - img "Succeeded, 1 item": "1"
        - paragraph: Every morning
        - button "Every morning output main"
      - group "Fetch new orders":
        - img "Succeeded, 6 items": "6"
        - paragraph: Fetch new orders
        - paragraph: GET http://api.kopikilas.example/orders
        - button "Fetch new orders input main"
        - button "Fetch new orders output main"
      - group "Add tax":
        - img "Succeeded, 6 items": "6"
        - paragraph: Add tax
        - button "Add tax input main"
        - button "Add tax output main"
      - group "Big order?":
        - img "Failed"
        - paragraph: Big order?
        - button "Big order? input main"
        - button "Big order? output true"
        - text: "true"
        - button "Big order? output false"
        - text: "false"
      - group "Book a courier":
        - paragraph: Book a courier
        - paragraph: POST http://api.kopikilas.example/couriers
        - button "Book a courier input main"
        - button "Book a courier output main"
      - group "Send to post office":
        - paragraph: Send to post office
        - paragraph: POST http://api.kopikilas.example/parcels
        - button "Send to post office input main"
        - button "Send to post office output main"
      - group "Bring together":
        - paragraph: Bring together
        - paragraph: append
        - button "Bring together input Input 1"
        - button "Bring together input Input 2"
        - button "Bring together output main"
      - group "Tell the team":
        - paragraph: Tell the team
        - paragraph: POST http://api.kopikilas.example/notify
        - button "Tell the team input main"
        - button "Tell the team output main"
        - button "Add a step after Tell the team"
      - link "Svelte Flow attribution":
        - /url: https://svelteflow.dev?utm_source=attribution
        - text: Svelte Flow
      - img
      - button "Zoom In"
      - button "Zoom Out"
      - button "Fit View"
      - button "Tidy up"
    - button "Execute workflow"
- region "Notifications alt+T"
```

# Test source

```ts
  120 | 	if (!box) throw new Error('no box');
  121 | 	return { x: box.x + box.width / 2, y: box.y + box.height / 2 };
  122 | }
  123 | 
  124 | function shopAssistant() {
  125 | 	return {
  126 | 		schemaVersion: 1,
  127 | 		name: 'Kopi Kilas assistant',
  128 | 		nodes: [
  129 | 			node('chat', 'Customer message', 'chatTrigger', 0, 0),
  130 | 			node('agent', 'Shop assistant', 'agent', 320, 0, {
  131 | 				systemMessage: 'You answer questions for a small coffee roaster. Check the stock before you promise anything.',
  132 | 				prompt: '{{ $json.chatInput }}'
  133 | 			}),
  134 | 			node('model', 'Chat model', 'chatModel', 180, 240, { model: 'house-model', baseUrl: API, stream: true }),
  135 | 			node('memory', 'Conversation memory', 'memoryBuffer', 350, 240),
  136 | 			node('stock', 'Check stock', 'httpTool', 520, 240, { toolName: 'check_stock', toolDescription: 'Looks up what is in stock', method: 'GET', url: `${API}/stock` })
  137 | 		],
  138 | 		connections: [
  139 | 			wire('chat', 'main', 'agent'),
  140 | 			wire('model', 'model', 'agent', 'model', 'ai_languageModel'),
  141 | 			wire('memory', 'memory', 'agent', 'memory', 'ai_memory'),
  142 | 			wire('stock', 'tool', 'agent', 'tools', 'ai_tool')
  143 | 		],
  144 | 		settings: {}
  145 | 	};
  146 | }
  147 | 
  148 | async function openAssistant(page: Page, kf: E2EServer): Promise<void> {
  149 | 	const workflow = await createWorkflow(kf.baseURL, shopAssistant());
  150 | 	await page.goto(`${kf.baseURL}/app/workflows/${workflow.id}`);
  151 | 	await expect(graphNode(page, 'agent')).toBeVisible();
  152 | 	await page.getByTestId('workflow-chat-button').click();
  153 | 	await expect(page.getByTestId('workflow-chat-input')).toBeVisible();
  154 | 	await page.getByTestId('workflow-canvas').focus();
  155 | 	await page.keyboard.press('1');
  156 | 	await settle(page);
  157 | }
  158 | const QUESTION = 'Is the Toraja still in stock?';
  159 | 
  160 | test.describe('macro', () => {
  161 | 	test.use({ deviceScaleFactor: 3 });
  162 | 
  163 | 	test('chat typing, close', async ({ page, kf }) => {
  164 | 		await openAssistant(page, kf);
  165 | 		const input = page.getByTestId('workflow-chat-input');
  166 | 		await input.focus();
  167 | 		const rec = new Recorder(page, 'chat-type', 10);
  168 | 		await rec.begin({ x: 1100, y: 300 });
  169 | 		await rec.hold(0.35);
  170 | 		await rec.type(QUESTION, 0.075);
  171 | 		rec.mark('typed');
  172 | 		await rec.hold(0.9);
  173 | 		await rec.end();
  174 | 	});
  175 | 
  176 | 	test('node picker', async ({ page, kf }) => {
  177 | 		const workflow = await createWorkflow(kf.baseURL, ordersFlow(false));
  178 | 		await page.goto(`${kf.baseURL}/app/workflows/${workflow.id}`);
  179 | 		await expect(graphNode(page, 'vip')).toBeVisible();
  180 | 		await graphNode(page, 'vip').click();
  181 | 		await page.keyboard.press('Tab');
  182 | 		const picker = page.getByTestId('node-picker');
  183 | 		await expect(picker.getByRole('option').first()).toBeVisible();
  184 | 		await settle(page);
  185 | 		await still(page, 'picker-open');
  186 | 		const list = picker.getByRole('listbox');
  187 | 		const box = (await list.boundingBox())!;
  188 | 		const rec = new Recorder(page, 'picker', 10);
  189 | 		await rec.begin({ x: box.x + box.width * 0.62, y: box.y + 120 });
  190 | 		rec.mark('scroll');
  191 | 		const t0 = Date.now();
  192 | 		const span = 2.6 * 1000 * 10;
  193 | 		await list.evaluate(async (element, duration) => {
  194 | 			const w = window as any;
  195 | 			const start = performance.now();
  196 | 			await new Promise<void>((done) => {
  197 | 				const step = () => {
  198 | 					const u = Math.min(1, (performance.now() - start) / duration);
  199 | 					element.scrollTop = 900 * (u < 0.15 ? (u * u) / 0.3 : u - 0.075);
  200 | 					if (u < 1) requestAnimationFrame(step);
  201 | 					else done();
  202 | 				};
  203 | 				step();
  204 | 				void w;
  205 | 			});
  206 | 		}, span / 10);
  207 | 		console.log(`picker scroll took ${Date.now() - t0} ms`);
  208 | 		await rec.hold(0.15);
  209 | 		rec.mark('search');
  210 | 		await rec.type('whatsapp', 0.07);
  211 | 		await rec.hold(0.7);
  212 | 		await rec.end();
  213 | 	});
  214 | 
  215 | 	test('node view, items paired', async ({ page, kf }) => {
  216 | 		const workflow = await createWorkflow(kf.baseURL, ordersFlow(false));
  217 | 		await page.goto(`${kf.baseURL}/app/workflows/${workflow.id}`);
  218 | 		await expect(graphNode(page, 'price')).toBeVisible();
  219 | 		await page.getByTestId('toolbar-run').click();
> 220 | 		await expect(graphNode(page, 'log').locator('[data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');
      |                                                                     ^ Error: expect(locator).toHaveAttribute(expected) failed
  221 | 		await graphNode(page, 'price').dblclick();
  222 | 		const view = page.getByTestId('node-view');
  223 | 		await expect(view).toBeVisible();
  224 | 		await view.locator('[data-node-view-column="in"]').getByRole('radio', { name: 'Table' }).click();
  225 | 		await view.locator('[data-node-view-column="out"]').getByRole('radio', { name: 'Table' }).click();
  226 | 		const rows = (side: 'in' | 'out') => view.locator(`[data-node-view-column="${side}"]`).getByTestId('run-table').locator('tbody tr');
  227 | 		await expect(rows('out')).toHaveCount(6);
  228 | 		await settle(page, 1500);
  229 | 		const first = await centre(page, rows('in').nth(0));
  230 | 		const last = await centre(page, rows('in').nth(4));
  231 | 		const rec = new Recorder(page, 'node-view', 9);
  232 | 		await rec.begin({ x: first.x, y: first.y - 40 });
  233 | 		await rec.hold(0.3);
  234 | 		await rec.glide(first.x + 12, last.y, 3.4);
  235 | 		await rec.hold(1.6);
  236 | 		await rec.end();
  237 | 		await still(page, 'node-view-still');
  238 | 	});
  239 | 
  240 | 	test('api monitoring', async ({ page, kf }) => {
  241 | 		const v1 = async (method: string, path: string, body?: unknown) => {
  242 | 			const response = await fetch(`${kf.baseURL}/api/v1${path}`, {
  243 | 				method,
  244 | 				headers: body === undefined ? {} : { 'content-type': 'application/json' },
  245 | 				body: body === undefined ? undefined : JSON.stringify(body)
  246 | 			});
  247 | 			const text = await response.text();
  248 | 			if (!response.ok) throw new Error(`${method} ${path}: ${response.status} ${text}`);
  249 | 			return text ? JSON.parse(text) : undefined;
  250 | 		};
  251 | 		const doc = ordersApiDocument() as any;
  252 | 		delete doc.nodes[0].parameters.options.rateLimit;
  253 | 		const place = await createWorkflow(kf.baseURL, doc);
  254 | 		await v1('POST', `/workflows/${place.id}/activate`);
  255 | 		for (const [name, path, message] of [
  256 | 			['Track an order', '/orders/:orderId', '{{ JSON.stringify({ orderId: $json.params.orderId, status: "roasting" }) }}'],
  257 | 			['List beans', '/beans', '{{ JSON.stringify([{ name: "Toraja", bags: 18 }, { name: "Flores", bags: 42 }]) }}']
  258 | 		] as const) {
  259 | 			const created = await createWorkflow(kf.baseURL, {
  260 | 				schemaVersion: 1,
  261 | 				name,
  262 | 				nodes: [
  263 | 					node('in', name, 'apiEndpoint', 0, 0, { method: 'GET', version: 'v1', path, summary: name, responseMode: 'responseNode' }),
  264 | 					node('out', 'Respond', 'respondToWebhook', 320, 0, { respondWith: 'json', responseCode: 200, responseBodyJSON: expr(message) })
  265 | 				],
  266 | 				connections: [wire('in', 'main', 'out')],
  267 | 				settings: {}
  268 | 			} as any);
  269 | 			await v1('POST', `/workflows/${created.id}/activate`);
  270 | 		}
  271 | 		const listed = await v1('GET', '/endpoints');
  272 | 		const token = (await v1('POST', '/endpoint-keys', { name: 'storefront' })).token as string;
  273 | 		const root = `${kf.baseURL}${listed.baseUrl}/v1`;
  274 | 		const call = async (method: string, path: string, body?: unknown, key = true) => {
  275 | 			const response = await fetch(`${root}${path}`, {
  276 | 				method,
  277 | 				headers: { ...(key ? { 'x-api-key': token } : {}), ...(body ? { 'content-type': 'application/json' } : {}) },
  278 | 				body: body ? JSON.stringify(body) : undefined
  279 | 			});
  280 | 			await response.text();
  281 | 			return response.status;
  282 | 		};
  283 | 		const seen: Record<string, number> = {};
  284 | 		const count = (status: number) => (seen[status] = (seen[status] ?? 0) + 1);
  285 | 		for (let i = 0; i < 46; i += 1) count(await call('POST', '/stores/7/orders', { sku: i % 19 === 7 ? 'x' : `BEAN-${100 + i}`, quantity: 1 + (i % 5) }));
  286 | 		for (let i = 0; i < 128; i += 1) count(await call('GET', `/orders/KK-${2000 + i}`));
  287 | 		for (let i = 0; i < 212; i += 1) count(await call('GET', '/beans'));
  288 | 		count(await call('POST', '/stores/7/orders', { sku: 'BEAN-200', quantity: 2 }, false));
  289 | 		for (const [sku, quantity] of [['TORAJA-250', 2], ['FLORES-1KG', 1], ['GAYO-500', 3]] as const) {
  290 | 			count(await call('POST', '/stores/7/orders', { sku, quantity }));
  291 | 			count(await call('GET', '/beans'));
  292 | 		}
  293 | 		console.log(`FILM api statuses ${JSON.stringify(seen)}`);
  294 | 		await sleep(2500);
  295 | 		await page.goto(`${kf.baseURL}/apis`);
  296 | 		await expect(page.getByText('/v1/stores/:storeId/orders').first()).toBeVisible();
  297 | 		await still(page, 'api-monitoring');
  298 | 	});
  299 | 
  300 | 	test('data table', async ({ page, kf }) => {
  301 | 		const store = await createDatastore(kf.baseURL, 'Customers');
  302 | 		await addColumn(kf.baseURL, store.id, 'company', 'string');
  303 | 		await addColumn(kf.baseURL, store.id, 'city', 'string');
  304 | 		await addColumn(kf.baseURL, store.id, 'orders', 'number');
  305 | 		const rows: Array<[string, string, number]> = [
  306 | 			['Warung Sari', 'Ubud', 42], ['Toko Makmur', 'Surabaya', 87], ['Kopi Senja', 'Bandung', 65], ['Batik Lestari', 'Solo', 91],
  307 | 			['Bengkel Jaya', 'Malang', 23], ['Laundry Bersih', 'Jakarta', 74], ['Rumah Teh', 'Bogor', 58], ['Kedai Pagi', 'Yogyakarta', 110],
  308 | 			['Roti Hangat', 'Semarang', 36], ['Dapur Ibu', 'Denpasar', 69], ['Studio Rana', 'Medan', 17], ['Toko Kelontong Asri', 'Makassar', 48]
  309 | 		];
  310 | 		for (const [company, city, orders] of rows) await insertRow(kf.baseURL, store.id, { company, city, orders });
  311 | 		await page.goto(`${kf.baseURL}/datastores/${store.id}`);
  312 | 		await expect(page.getByRole('heading', { name: 'Customers' })).toBeVisible();
  313 | 		const header = page.getByRole('button', { name: /sort.*orders/i });
  314 | 		await header.click();
  315 | 		await header.click();
  316 | 		await still(page, 'data-table');
  317 | 	});
  318 | 
  319 | 	test('chat widget on a shop page', async ({ page }) => {
  320 | 		const model = await startScriptedModel();
```