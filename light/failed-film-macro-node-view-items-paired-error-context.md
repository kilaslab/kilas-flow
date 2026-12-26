# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: film.spec.ts >> macro >> node view, items paired
- Location: film/film.spec.ts:169:2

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
    - 'heading "Rename workflow: Morning orders" [level=1]':
      - 'button "Rename workflow: Morning orders"': Morning orders
    - button "Export as n8n JSON"
    - button "Add step"
    - button "Undo" [disabled]
    - button "Redo" [disabled]
    - button "Save" [disabled]
    - button "Test run"
    - button "Execute"
    - navigation "Workflow views":
      - link "Editor":
        - /url: /app/workflows/wf_01a2b2a5-2335-788f-8bf9-5676db54c7c2
      - link "Executions":
        - /url: /app/workflows/wf_01a2b2a5-2335-788f-8bf9-5676db54c7c2/executions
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
        - group "Every morning at 7 main to Fetch new orders main"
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
      - text: 1 item
      - group "Every morning at 7":
        - img "Succeeded, 1 item": "1"
        - paragraph: Every morning at 7
        - button "Every morning at 7 output main"
      - group "Fetch new orders":
        - img "Failed"
        - paragraph: Fetch new orders
        - paragraph: GET http://api.kopikilas.example/orders
        - button "Fetch new orders input main"
        - button "Fetch new orders output main"
      - group "Add tax":
        - paragraph: Add tax
        - button "Add tax input main"
        - button "Add tax output main"
      - group "Big order?":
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
    - status
    - alert:
      - paragraph:
        - text: "Run failed: Fetch new orders: request target is not allowed: host \"api.kopikilas.example\" is not in the allowed list"
        - link "View execution (Opens in a new tab)":
          - /url: /executions/exec_01a2b2a5-255b-7c9e-9037-2f8885359bb2
      - button "Dismiss"
- region "Notifications alt+T"
```

# Test source

```ts
  74  | 				response.end('data: [DONE]\n\n');
  75  | 				return;
  76  | 			}
  77  | 			await sleep(delay.api);
  78  | 			if (path === '/orders') json(ORDERS);
  79  | 			else if (path === '/stock') json({ product: 'Toraja', size: '250 g', bags: 18, roasted: 'Monday' });
  80  | 			else json({ ok: true, queued: true });
  81  | 		});
  82  | 	});
  83  | 	shop.listen(80, '127.0.0.1');
  84  | 	await once(shop, 'listening');
  85  | });
  86  | 
  87  | test.afterAll(async () => {
  88  | 	shop.closeAllConnections();
  89  | 	shop.close();
  90  | });
  91  | 
  92  | const canvas = (page: Page) => page.locator('[data-testid="workflow-canvas"]');
  93  | const graphNode = (page: Page, id: string) => canvas(page).locator(`.svelte-flow__node[data-id="${id}"]`);
  94  | async function centre(page: Page, locator: ReturnType<Page['locator']>): Promise<{ x: number; y: number }> {
  95  | 	const box = await locator.boundingBox();
  96  | 	if (!box) throw new Error('no box');
  97  | 	return { x: box.x + box.width / 2, y: box.y + box.height / 2 };
  98  | }
  99  | 
  100 | async function openAssistant(page: Page, kf: E2EServer): Promise<void> {
  101 | 	const workflow = await createWorkflow(kf.baseURL, shopAssistant());
  102 | 	await page.goto(`${kf.baseURL}/app/workflows/${workflow.id}`);
  103 | 	await expect(graphNode(page, 'agent')).toBeVisible();
  104 | 	await page.getByTestId('workflow-chat-button').click();
  105 | 	await expect(page.getByTestId('workflow-chat-input')).toBeVisible();
  106 | 	await page.getByTestId('workflow-canvas').focus();
  107 | 	await page.keyboard.press('1');
  108 | 	await settle(page);
  109 | }
  110 | const QUESTION = 'Is the Toraja still in stock?';
  111 | 
  112 | test.describe('macro', () => {
  113 | 	test.use({ deviceScaleFactor: 2 });
  114 | 
  115 | 	test('chat typing, close', async ({ page, kf }) => {
  116 | 		await openAssistant(page, kf);
  117 | 		const input = page.getByTestId('workflow-chat-input');
  118 | 		await input.focus();
  119 | 		const rec = new Recorder(page, 'chat-type', 10);
  120 | 		await rec.begin({ x: 1100, y: 300 });
  121 | 		await rec.hold(0.35);
  122 | 		await rec.type(QUESTION, 0.075);
  123 | 		rec.mark('typed');
  124 | 		await rec.hold(0.9);
  125 | 		await rec.end();
  126 | 	});
  127 | 
  128 | 	test('node picker', async ({ page, kf }) => {
  129 | 		const workflow = await createWorkflow(kf.baseURL, ordersFlow());
  130 | 		await page.goto(`${kf.baseURL}/app/workflows/${workflow.id}`);
  131 | 		await expect(graphNode(page, 'vip')).toBeVisible();
  132 | 		await graphNode(page, 'vip').click();
  133 | 		await page.keyboard.press('Tab');
  134 | 		const picker = page.getByTestId('node-picker');
  135 | 		await expect(picker.getByRole('option').first()).toBeVisible();
  136 | 		await settle(page);
  137 | 		await still(page, 'picker-open');
  138 | 		const list = picker.getByRole('listbox');
  139 | 		await list.evaluate((element) => (element.scrollTop = 520));
  140 | 		await settle(page);
  141 | 		const box = (await list.boundingBox())!;
  142 | 		const rec = new Recorder(page, 'picker', 30);
  143 | 		await rec.begin({ x: box.x + box.width * 0.62, y: box.y + 120 });
  144 | 		rec.mark('scroll');
  145 | 		const t0 = Date.now();
  146 | 		const span = 2.6 * 1000; // page time, which the recorder slows
  147 | 		await list.evaluate(async (element, duration) => {
  148 | 			const w = window as any;
  149 | 			const start = performance.now();
  150 | 			await new Promise<void>((done) => {
  151 | 				const step = () => {
  152 | 					const u = Math.min(1, (performance.now() - start) / duration);
  153 | 					element.scrollTop = 520 + 400 * (u < 0.15 ? (u * u) / 0.3 : u - 0.075);
  154 | 					if (u < 1) requestAnimationFrame(step);
  155 | 					else done();
  156 | 				};
  157 | 				step();
  158 | 				void w;
  159 | 			});
  160 | 		}, span);
  161 | 		console.log(`picker scroll took ${Date.now() - t0} ms`);
  162 | 		await rec.hold(0.15);
  163 | 		rec.mark('search');
  164 | 		await rec.type('whatsapp', 0.07);
  165 | 		await rec.hold(1.5);
  166 | 		await rec.end();
  167 | 	});
  168 | 
  169 | 	test('node view, items paired', async ({ page, kf }) => {
  170 | 		const workflow = await createWorkflow(kf.baseURL, ordersFlow());
  171 | 		await page.goto(`${kf.baseURL}/app/workflows/${workflow.id}`);
  172 | 		await expect(graphNode(page, 'price')).toBeVisible();
  173 | 		await page.getByTestId('toolbar-run').click();
> 174 | 		await expect(graphNode(page, 'log').locator('[data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');
      |                                                                     ^ Error: expect(locator).toHaveAttribute(expected) failed
  175 | 		await graphNode(page, 'price').dblclick();
  176 | 		const view = page.getByTestId('node-view');
  177 | 		await expect(view).toBeVisible();
  178 | 		await view.locator('[data-node-view-column="in"]').getByRole('radio', { name: 'Table' }).click();
  179 | 		await view.locator('[data-node-view-column="out"]').getByRole('radio', { name: 'Table' }).click();
  180 | 		const rows = (side: 'in' | 'out') => view.locator(`[data-node-view-column="${side}"]`).getByTestId('run-table').locator('tbody tr');
  181 | 		await expect(rows('out')).toHaveCount(6);
  182 | 		await settle(page, 1500);
  183 | 		const first = await centre(page, rows('in').nth(0));
  184 | 		const last = await centre(page, rows('in').nth(4));
  185 | 		const rec = new Recorder(page, 'node-view', 34);
  186 | 		await rec.begin({ x: first.x, y: first.y - 40 });
  187 | 		await rec.hold(0.3);
  188 | 		await rec.glide(first.x + 12, last.y, 3.4);
  189 | 		await rec.hold(1.6);
  190 | 		await rec.end();
  191 | 		await still(page, 'node-view-still');
  192 | 	});
  193 | 
  194 | 	test('api monitoring', async ({ page, kf }) => {
  195 | 		await page.setViewportSize({ width: 960, height: 660 });
  196 | 		const v1 = async (method: string, path: string, body?: unknown) => {
  197 | 			const response = await fetch(`${kf.baseURL}/api/v1${path}`, {
  198 | 				method,
  199 | 				headers: body === undefined ? {} : { 'content-type': 'application/json' },
  200 | 				body: body === undefined ? undefined : JSON.stringify(body)
  201 | 			});
  202 | 			const text = await response.text();
  203 | 			if (!response.ok) throw new Error(`${method} ${path}: ${response.status} ${text}`);
  204 | 			return text ? JSON.parse(text) : undefined;
  205 | 		};
  206 | 		const doc = ordersApiDocument() as any;
  207 | 		delete doc.nodes[0].parameters.options.rateLimit;
  208 | 		// Each route asks the shop's own API first, as a real one would.
  209 | 		delay = { api: 9, model: 0, chunk: 0 };
  210 | 		doc.nodes.push(node('ask', 'Ask the shop', 'httpRequest', 160, 0, { method: 'GET', url: `${API}/shop` }));
  211 | 		doc.connections = [wire('place', 'main', 'ask'), wire('ask', 'main', 'respond')];
  212 | 		doc.nodes[1].parameters.responseBodyJSON.value = doc.nodes[1].parameters.responseBodyJSON.value.replaceAll('$json.', "$('Place order').item.json.");
  213 | 		const place = await createWorkflow(kf.baseURL, doc);
  214 | 		await v1('POST', `/workflows/${place.id}/activate`);
  215 | 		for (const [name, path, message] of [
  216 | 			['Track an order', '/orders/:orderId', '{{ JSON.stringify({ orderId: $("Track an order").item.json.params.orderId, status: "roasting" }) }}'],
  217 | 			['List beans', '/beans', '{{ JSON.stringify([{ name: "Toraja", bags: 18 }, { name: "Flores", bags: 42 }]) }}']
  218 | 		] as const) {
  219 | 			const created = await createWorkflow(kf.baseURL, {
  220 | 				schemaVersion: 1,
  221 | 				name,
  222 | 				nodes: [
  223 | 					node('in', name, 'apiEndpoint', 0, 0, { method: 'GET', version: 'v1', path, summary: name, responseMode: 'responseNode' }),
  224 | 					node('ask', 'Ask the shop', 'httpRequest', 160, 0, { method: 'GET', url: `${API}/shop` }),
  225 | 					node('out', 'Respond', 'respondToWebhook', 320, 0, { respondWith: 'json', responseCode: 200, responseBodyJSON: expr(message) })
  226 | 				],
  227 | 				connections: [wire('in', 'main', 'ask'), wire('ask', 'main', 'out')],
  228 | 				settings: {}
  229 | 			} as any);
  230 | 			await v1('POST', `/workflows/${created.id}/activate`);
  231 | 		}
  232 | 		const listed = await v1('GET', '/endpoints');
  233 | 		const token = (await v1('POST', '/endpoint-keys', { name: 'storefront' })).token as string;
  234 | 		const root = `${kf.baseURL}${listed.baseUrl}/v1`;
  235 | 		const call = async (method: string, path: string, body?: unknown, key = true) => {
  236 | 			const response = await fetch(`${root}${path}`, {
  237 | 				method,
  238 | 				headers: { ...(key ? { 'x-api-key': token } : {}), ...(body ? { 'content-type': 'application/json' } : {}) },
  239 | 				body: body ? JSON.stringify(body) : undefined
  240 | 			});
  241 | 			await response.text();
  242 | 			return response.status;
  243 | 		};
  244 | 		const seen: Record<string, number> = {};
  245 | 		const count = (status: number) => (seen[status] = (seen[status] ?? 0) + 1);
  246 | 		for (let i = 0; i < 46; i += 1) count(await call('POST', '/stores/7/orders', { sku: i % 19 === 7 ? 'x' : `BEAN-${100 + i}`, quantity: 1 + (i % 5) }));
  247 | 		for (let i = 0; i < 128; i += 1) count(await call('GET', `/orders/KK-${2000 + i}`));
  248 | 		for (let i = 0; i < 212; i += 1) count(await call('GET', '/beans'));
  249 | 		count(await call('POST', '/stores/7/orders', { sku: 'BEAN-200', quantity: 2 }, false));
  250 | 		for (const [sku, quantity] of [['TORAJA-250', 2], ['FLORES-1KG', 1], ['GAYO-500', 3]] as const) {
  251 | 			count(await call('POST', '/stores/7/orders', { sku, quantity }));
  252 | 			count(await call('GET', '/beans'));
  253 | 		}
  254 | 		console.log(`FILM api statuses ${JSON.stringify(seen)}`);
  255 | 		await sleep(2500);
  256 | 		await page.goto(`${kf.baseURL}/apis`);
  257 | 		await expect(page.getByText('/v1/stores/:storeId/orders').first()).toBeVisible();
  258 | 		await still(page, 'api-monitoring');
  259 | 		await page.setViewportSize({ width: 1200, height: 750 });
  260 | 		await still(page, 'api-monitoring-wide');
  261 | 	});
  262 | 
  263 | 	test('data table', async ({ page, kf }) => {
  264 | 		const store = await createDatastore(kf.baseURL, 'Customers');
  265 | 		await addColumn(kf.baseURL, store.id, 'company', 'string');
  266 | 		await addColumn(kf.baseURL, store.id, 'city', 'string');
  267 | 		await addColumn(kf.baseURL, store.id, 'orders', 'number');
  268 | 		const rows: Array<[string, string, number]> = [
  269 | 			['Warung Sari', 'Ubud', 42], ['Toko Makmur', 'Surabaya', 87], ['Kopi Senja', 'Bandung', 65], ['Batik Lestari', 'Solo', 91],
  270 | 			['Bengkel Jaya', 'Malang', 23], ['Laundry Bersih', 'Jakarta', 74], ['Rumah Teh', 'Bogor', 58], ['Kedai Pagi', 'Yogyakarta', 110],
  271 | 			['Roti Hangat', 'Semarang', 36], ['Dapur Ibu', 'Denpasar', 69], ['Studio Rana', 'Medan', 17], ['Toko Kelontong Asri', 'Makassar', 48]
  272 | 		];
  273 | 		for (const [company, city, orders] of rows) await insertRow(kf.baseURL, store.id, { company, city, orders });
  274 | 		await page.goto(`${kf.baseURL}/datastores/${store.id}`);
```