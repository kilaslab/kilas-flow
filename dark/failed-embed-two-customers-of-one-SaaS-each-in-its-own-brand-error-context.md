# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: embed.spec.ts >> two customers of one SaaS, each in its own brand
- Location: film/embed.spec.ts:173:1

# Error details

```
Error: expect(locator).toBeVisible() failed

Locator: locator('[data-kilasflow="editor"] iframe').contentFrame().getByText('Run succeeded.').first()
Expected: visible
Timeout: 90000ms
Error: element(s) not found

Call log:
  - Expect "toBeVisible" locator('[data-kilasflow="editor"] iframe').contentFrame().getByText('Run succeeded.').first() with timeout 90000ms
  - waiting for locator('[data-kilasflow="editor"] iframe').contentFrame().getByText('Run succeeded.').first()

```

```yaml
- complementary:
  - text: Acme Coffee
  - navigation:
    - link "Automations":
      - /url: /automations
    - link "Orders":
      - /url: /orders
    - link "Usage":
      - /url: /usage
  - strong: Ana Putri
  - text: admin · ana@acme.example
  - button "Sign out"
- main:
  - paragraph:
    - link "Automations":
      - /url: /automations
  - heading "Ship new orders" [level=1]
  - navigation:
    - link "Editor":
      - /url: /automations/wf_01a2b2a1-f835-7903-9e4d-e8cafb5d423f
    - link "Runs":
      - /url: /automations/wf_01a2b2a1-f835-7903-9e4d-e8cafb5d423f/runs
  - iframe
```

# Test source

```ts
  118 | 		app.kill('SIGTERM');
  119 | 		await Promise.race([once(app, 'exit'), new Promise((resolveDelay) => setTimeout(resolveDelay, 5_000))]);
  120 | 		if (app.exitCode === null) app.kill('SIGKILL');
  121 | 	}
  122 | 	await running.server.close();
  123 | }
  124 | 
  125 | async function signIn(browser: Browser, appUrl: string, user: 'ana' | 'vic' | 'bima'): Promise<Page> {
  126 | 	const page = await browser.newPage({ viewport: { width: 1200, height: 750 }, deviceScaleFactor: 2 });
  127 | 	await page.addInitScript(pageKit);
  128 | 	await page.goto(`${appUrl}/login`);
  129 | 	await page.getByTestId(`login-${user}`).click();
  130 | 	await page.waitForURL(/\/automations$/);
  131 | 	return page;
  132 | }
  133 | 
  134 | const frame = (page: Page, surface: 'editor' | 'executions' | 'datastore') => page.frameLocator(`[data-kilasflow="${surface}"] iframe`);
  135 | const readOnly = (surface: FrameLocator) => surface.getByText('Read only', { exact: true }).filter({ visible: true }).first();
  136 | 
  137 | 
  138 | 
  139 | // What each customer built in its own editor: a branch, two calls to the host's API, a table row.
  140 | const WORDS = {
  141 | 	acme: { name: 'Ship new orders', ws: 'acme-ops', order: 'Order created', big: 'Over $100?', a: 'Book a courier', b: 'Print a post label', save: 'Save to orders', tell: 'Tell the customer', payload: { orderId: 'AC-4417', customer: 'Sari', total: 128 } },
  142 | 	birch: { name: 'Kirim pesanan baru', ws: 'birch-ops', order: 'Pesanan masuk', big: 'Di atas $100?', a: 'Pesan kurir', b: 'Cetak label pos', save: 'Simpan ke pesanan', tell: 'Kabari pelanggan', payload: { orderId: 'BB-2093', customer: 'Dewi', total: 34 } }
  143 | } as const;
  144 | 
  145 | function shipping(slug: 'acme' | 'birch', table: string) {
  146 | 	const w = WORDS[slug];
  147 | 	const call = (id: string, name: string, x: number, y: number, path: string) => node(id, name, 'httpRequest', x, y, { method: 'POST', url: `http://api.orderly.example${path}` });
  148 | 	const from = (field: string) => expr(`{{ $('${w.order}').item.json.payload.${field} }}`);
  149 | 	return {
  150 | 		schemaVersion: 1,
  151 | 		name: w.name,
  152 | 		settings: {},
  153 | 		metadata: { 'orderly:workspace': w.ws },
  154 | 		nodes: [
  155 | 			node('order', w.order, 'hostEvent', 0, 100, { events: ['order.created'] }),
  156 | 			node('big', w.big, 'if', 190, 100, {
  157 | 				conditions: { combinator: 'and', options: { caseSensitive: true }, conditions: [{ leftValue: expr('{{ $json.payload.total }}'), operator: { type: 'number', operation: 'gte' }, rightValue: '100' }] }
  158 | 			}),
  159 | 			call('a', w.a, 400, 0, '/couriers'),
  160 | 			call('b', w.b, 400, 200, '/labels'),
  161 | 			node('save', w.save, 'datastore', 610, 100, {
  162 | 				resource: 'row',
  163 | 				operation: 'insert',
  164 | 				dataTableId: { __rl: true, mode: 'id', value: table },
  165 | 				columns: { mappingMode: 'defineBelow', value: { orderId: from('orderId'), customer: from('customer'), total: from('total') } }
  166 | 			}),
  167 | 			call('tell', w.tell, 800, 100, '/messages')
  168 | 		],
  169 | 		connections: [wire('order', 'main', 'big'), wire('big', 'true', 'a'), wire('big', 'false', 'b'), wire('a', 'main', 'save'), wire('b', 'main', 'save'), wire('save', 'main', 'tell')]
  170 | 	};
  171 | }
  172 | 
  173 | test('two customers of one SaaS, each in its own brand', async ({ browser }) => {
  174 | 	process.env.KILASFLOW_FILM_OUTBOUND = '1';
  175 | 	let delay = 0;
  176 | 	const api = createServer((request, response) => {
  177 | 		request.resume();
  178 | 		request.on('end', async () => (await sleep(delay), response).writeHead(200, { 'content-type': 'application/json' }).end('{"ok":true}'));
  179 | 	}).listen(80, '127.0.0.1');
  180 | 	await once(api, 'listening');
  181 | 	const running = await startExample(APPS.find((app) => app.name === 'sveltekit')!);
  182 | 	try {
  183 | 		for (const [slug, user] of [['acme', 'ana'], ['birch', 'bima']] as const) {
  184 | 			const page = await signIn(browser, running.appUrl, user);
  185 | 			await expect(page.getByTestId('automation-row')).toHaveCount(1);
  186 | 			const call = async (method: string, path: string, body?: unknown) => {
  187 | 				const response = await fetch(`${running.server.baseURL}/api/v1${path}`, { method, headers: { Authorization: `Bearer ${running.keys[slug]}`, 'content-type': 'application/json' }, body: body ? JSON.stringify(body) : undefined });
  188 | 				if (!response.ok) throw new Error(`${method} ${path}: ${response.status} ${await response.text()}`);
  189 | 				return response.json();
  190 | 			};
  191 | 			const tables = await call('GET', '/datastores');
  192 | 			const table = (tables.items ?? tables).find((item: { name: string }) => item.name === 'orders').id;
  193 | 			const workflow = await call('POST', '/workflows', shipping(slug, table));
  194 | 			await call('POST', `/workflows/${workflow.id}/activate`);
  195 | 			// Execute starts the run with the order the event would carry.
  196 | 			await page.route(/\/workflows\/[^/]+\/run(-draft|\/draft)?$|\/run$/, async (route) => {
  197 | 				if (route.request().method() !== 'POST') return route.continue();
  198 | 				const body = JSON.parse(route.request().postData() || '{}');
  199 | 				await route.continue({ postData: JSON.stringify({ ...body, input: { eventId: 'evt-1', type: 'order.created', payload: WORDS[slug].payload } }) });
  200 | 			});
  201 | 			await page.goto(`${running.appUrl}/automations/${workflow.id}`);
  202 | 			const editor = frame(page, 'editor');
  203 | 			await expect(editor.locator('.svelte-flow__node').filter({ hasText: WORDS[slug].tell })).toBeVisible({ timeout: 30_000 });
  204 | 			await still(page, `embed-${slug}-idle`);
  205 | 			// The recording, at a fifth of the speed, played back at full speed.
  206 | 			const box = (await editor.getByRole('button', { name: slug === 'acme' ? /^Execute workflow$/ : /^Jalankan (otomasi|alur kerja|workflow)$/ }).boundingBox())!;
  207 | 			const run = { x: box.x + box.width / 2, y: box.y + box.height / 2 };
  208 | 			const rate = 5;
  209 | 			delay = 0.42 * 1000 * rate;
  210 | 			const rec = new Recorder(page, `embed-run-${slug}`, rate);
  211 | 			await rec.begin({ x: run.x + 210, y: run.y - 60 });
  212 | 			await rec.glide(run.x + 30, run.y + 4, 0.7);
  213 | 			rec.mark('run');
  214 | 			await page.mouse.down();
  215 | 			await page.mouse.up();
  216 | 			await rec.hold(0.15);
  217 | 			await rec.glide(run.x + 170, run.y - 20, 0.8);
> 218 | 			await expect(editor.getByText(slug === 'acme' ? 'Run succeeded.' : 'Proses berhasil.').first()).toBeVisible({ timeout: 90_000 });
      |                                                                                                    ^ Error: expect(locator).toBeVisible() failed
  219 | 			rec.mark('done');
  220 | 			await rec.hold(1.6);
  221 | 			await rec.end();
  222 | 			delay = 0;
  223 | 			await still(page, `embed-${slug}`);
  224 | 			await page.close();
  225 | 		}
  226 | 	} finally {
  227 | 		await stopExample(running);
  228 | 		api.closeAllConnections();
  229 | 		api.close();
  230 | 	}
  231 | });
  232 | 
```