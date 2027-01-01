# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: agents.spec.ts >> fallback model
- Location: docs-pictures/agents.spec.ts:82:1

# Error details

```
Error: POST /credentials: 422 {"$schema":"http://localhost:8080/api/schemas/ErrorModel.json","title":"Unprocessable Entity","status":422,"detail":"OpenAI has no field \"baseUrl\".","errors":[{"message":"OpenAI has no field \"baseUrl\".","location":"body.fields.baseUrl"}]}

```

# Test source

```ts
  21  | type Json = Record<string, unknown>;
  22  | 
  23  | export const node = (id: string, name: string, type: string, x: number, y: number, parameters: Json = {}, extra: Json = {}) => ({
  24  | 	id,
  25  | 	name,
  26  | 	type: `kilasflow.${type}`,
  27  | 	typeVersion: 1,
  28  | 	position: { x, y },
  29  | 	parameters,
  30  | 	...extra
  31  | });
  32  | export const wire = (source: string, target: string, port = 'main', into = 'main', kind = 'main') => ({
  33  | 	id: `${source}-${port}-${target}`,
  34  | 	kind,
  35  | 	source: { nodeId: source, port },
  36  | 	target: { nodeId: target, port: into }
  37  | });
  38  | export const expr = (value: string) => ({ mode: 'expression', value });
  39  | export const flow = (name: string, nodes: unknown[], connections: unknown[] = [], settings: Json = {}) => ({ schemaVersion: 1, name, nodes, connections, settings });
  40  | /** The values of a Set node. */
  41  | export const fields = (...rows: [name: string, type: string, value: unknown][]) => ({
  42  | 	assignments: { assignments: rows.map(([name, type, value], index) => ({ id: `f${index}`, name, type, value })) }
  43  | });
  44  | 
  45  | export const ORDERS = [
  46  | 	{ order: 'KK2041', customer: 'Warung Sari', item: 'Toraja 1 kg', total: 420000 },
  47  | 	{ order: 'KK2042', customer: 'Kopi Senja', item: 'Flores 250 g', total: 95000 },
  48  | 	{ order: 'KK2043', customer: 'Batik Lestari', item: 'House blend 2 kg', total: 610000 }
  49  | ];
  50  | 
  51  | /** A chat model and a small shop API in one: what the model answers is the test's. */
  52  | export interface Shop {
  53  | 	port: number;
  54  | 	url: string;
  55  | 	answer: (body: Json) => Json;
  56  | }
  57  | /** Asks for a tool first, then says `text`. */
  58  | export const callThenSay =
  59  | 	(tool: string, input: Json, text: string) =>
  60  | 	(body: Json): Json => {
  61  | 		const messages = (body.messages ?? []) as { role?: string }[];
  62  | 		return messages.at(-1)?.role === 'tool'
  63  | 			? { role: 'assistant', content: text }
  64  | 			: { role: 'assistant', content: '', tool_calls: [{ index: 0, id: 'call_1', type: 'function', function: { name: tool, arguments: JSON.stringify(input) } }] };
  65  | 	};
  66  | 
  67  | async function startShop(): Promise<{ shop: Shop; close: () => Promise<void> }> {
  68  | 	const shop: Shop = { port: 0, url: '', answer: () => ({ role: 'assistant', content: 'Yes, we deliver to Ubud every day.' }) };
  69  | 	const server: Server = createServer((request, response) => {
  70  | 		const chunks: Buffer[] = [];
  71  | 		request.on('data', (chunk: Buffer) => chunks.push(chunk));
  72  | 		request.on('end', () => {
  73  | 			const path = new URL(request.url ?? '/', 'http://shop').pathname;
  74  | 			const json = (value: unknown) => {
  75  | 				response.writeHead(200, { 'content-type': 'application/json' });
  76  | 				response.end(JSON.stringify(value));
  77  | 			};
  78  | 			if (!path.endsWith('/chat/completions')) {
  79  | 				json(path.endsWith('/orders') ? ORDERS : path.endsWith('/stock') ? { product: 'Toraja', size: '250 g', bags: 18 } : { ok: true });
  80  | 				return;
  81  | 			}
  82  | 			const body = JSON.parse(Buffer.concat(chunks).toString('utf-8') || '{}') as Json;
  83  | 			const message = shop.answer(body);
  84  | 			const finish = message.tool_calls ? 'tool_calls' : 'stop';
  85  | 			const usage = { prompt_tokens: 212, completion_tokens: 41, total_tokens: 253 };
  86  | 			if (body.stream !== true) {
  87  | 				json({ choices: [{ message, finish_reason: finish }], usage });
  88  | 				return;
  89  | 			}
  90  | 			response.writeHead(200, { 'content-type': 'text/event-stream' });
  91  | 			const frame = (payload: unknown) => response.write(`data: ${JSON.stringify(payload)}\n\n`);
  92  | 			frame({ choices: [{ index: 0, delta: message }] });
  93  | 			frame({ choices: [{ index: 0, delta: {}, finish_reason: finish }], usage });
  94  | 			response.end('data: [DONE]\n\n');
  95  | 		});
  96  | 	});
  97  | 	server.listen(0, '127.0.0.1');
  98  | 	await once(server, 'listening');
  99  | 	shop.port = (server.address() as { port: number }).port;
  100 | 	shop.url = `http://127.0.0.1:${shop.port}`;
  101 | 	return {
  102 | 		shop,
  103 | 		close: async () => {
  104 | 			server.closeAllConnections();
  105 | 			server.close();
  106 | 			await once(server, 'close').catch(() => undefined);
  107 | 		}
  108 | 	};
  109 | }
  110 | 
  111 | // ---------- The app under the camera ----------
  112 | 
  113 | /** One server with the shop as the only private address it may call. */
  114 | export class App {
  115 | 	constructor(
  116 | 		readonly server: E2EServer,
  117 | 		readonly page: Page
  118 | 	) {}
  119 | 	async api<T = any>(method: string, path: string, body?: unknown): Promise<T> {
  120 | 		const response = await this.page.request.fetch(`${APP}/api/v1${path}`, { method, data: body as Json, headers: { 'content-type': 'application/json' } });
> 121 | 		if (!response.ok()) throw new Error(`${method} ${path}: ${response.status()} ${await response.text()}`);
      |                             ^ Error: POST /credentials: 422 {"$schema":"http://localhost:8080/api/schemas/ErrorModel.json","title":"Unprocessable Entity","status":422,"detail":"OpenAI has no field \"baseUrl\".","errors":[{"message":"OpenAI has no field \"baseUrl\".","location":"body.fields.baseUrl"}]}
  122 | 		const text = await response.text();
  123 | 		return (text ? JSON.parse(text) : undefined) as T;
  124 | 	}
  125 | 	create(document: Json): Promise<{ id: string }> {
  126 | 		return this.api('POST', '/workflows', document);
  127 | 	}
  128 | 	credential(name: string, type: string, values: Json): Promise<{ id: string }> {
  129 | 		return this.api('POST', '/credentials', { name, type, fields: values });
  130 | 	}
  131 | 	async table(name: string, columns: Json[], rows: Json[] = []): Promise<{ id: string }> {
  132 | 		const table = await this.api<{ id: string }>('POST', '/datastores', { name, columns });
  133 | 		for (const values of rows) await this.api('POST', `/datastores/${table.id}/rows`, { values });
  134 | 		return table;
  135 | 	}
  136 | 	/** Saves a workflow and opens it in the editor. */
  137 | 	async open(document: Json): Promise<string> {
  138 | 		const { id } = await this.create(document);
  139 | 		await this.edit(id);
  140 | 		return id;
  141 | 	}
  142 | 	async edit(id: string): Promise<void> {
  143 | 		await this.page.goto(`${APP}/app/workflows/${id}`);
  144 | 		await expect(canvas(this.page)).toBeVisible();
  145 | 		await expect(this.page.locator('[aria-busy="true"]')).toHaveCount(0);
  146 | 	}
  147 | 	async run(id: string, until: string[] = ['succeeded', 'failed'], input?: unknown): Promise<string> {
  148 | 		const run = await this.api<{ id: string }>('POST', `/workflows/${id}/run`, input === undefined ? {} : { input });
  149 | 		await expect.poll(async () => (await this.api('GET', `/executions/${run.id}`)).status, { timeout: 30_000 }).toEqual(expect.stringMatching(until.join('|')));
  150 | 		return run.id;
  151 | 	}
  152 | }
  153 | 
  154 | export const canvas = (page: Page) => page.getByTestId('workflow-canvas');
  155 | export const tile = (page: Page, id: string) => canvas(page).locator(`.svelte-flow__node[data-id="${id}"]`);
  156 | export const panel = (page: Page) => page.getByTestId('node-inspector');
  157 | /** A field of the open node, by its key. */
  158 | export const field = (page: Page, key: string) => panel(page).locator(`[data-field="${key}"]`).first();
  159 | export const fit = async (page: Page) => {
  160 | 	await canvas(page).focus();
  161 | 	await page.keyboard.press('1');
  162 | 	await page.waitForTimeout(500);
  163 | };
  164 | 
  165 | // What a run cannot make the same twice, so a picture changes only when the
  166 | // editor does: the random part of a webhook's address.
  167 | const ROUTE = '9f2c1ae0b41d6c8e5a7f30b2d4e19c86';
  168 | 
  169 | export const test = base.extend<{ shop: Shop; serverOptions: E2EServerOptions; app: App }>({
  170 | 	serverOptions: [{}, { option: true }],
  171 | 	shop: async ({}, use) => {
  172 | 		const { shop, close } = await startShop();
  173 | 		await use(shop);
  174 | 		await close();
  175 | 	},
  176 | 	app: async ({ page, shop, serverOptions }, use, testInfo) => {
  177 | 		const server = await startServer({ stubEndpoint: `127.0.0.1:${shop.port}`, allowedOrigin: APP, pickPort: async () => PORT, ...serverOptions });
  178 | 		const theme = testInfo.project.name;
  179 | 		await page.addInitScript((value) => {
  180 | 			localStorage.setItem('kilasflow.theme', value);
  181 | 			localStorage.setItem('kilasflow.embed-theme', value);
  182 | 		}, theme);
  183 | 		await page.route(/\/api\/v1\/(workflows|endpoints)/, async (route) => {
  184 | 			if (route.request().method() !== 'GET' || (route.request().headers().accept ?? '').includes('event-stream')) return route.fallback();
  185 | 			const response = await route.fetch();
  186 | 			const body = (await response.text()).replace(/\/webhook\/[0-9a-f]{32}/g, `/webhook/${ROUTE}`);
  187 | 			await route.fulfill({ response, body });
  188 | 		});
  189 | 		const app = new App(server, page);
  190 | 		if (serverOptions.signIn === 'auto' && !testInfo.tags.includes('@new-server')) {
  191 | 			await app.api('POST', '/setup/owner', { email: 'you@example.com', password: 'correct horse battery' });
  192 | 		}
  193 | 		await use(app);
  194 | 		await server.close();
  195 | 	}
  196 | });
  197 | 
  198 | // ---------- The camera ----------
  199 | 
  200 | type Box = { x: number; y: number; width: number; height: number };
  201 | /** What to point at. With more than one, each gets a number, in order. */
  202 | export type Mark = Locator | { at: Locator | Locator[]; pad?: number; badge?: 'left' | 'right' | 'above' | 'below'; number?: number | false };
  203 | export interface Shot {
  204 | 	/** What the picture shows: the area around these, or a box. All of the window without it. */
  205 | 	of?: Locator | Locator[] | Box;
  206 | 	/** Room around `of`. */
  207 | 	pad?: number | { top?: number; right?: number; bottom?: number; left?: number };
  208 | 	marks?: Mark[];
  209 | 	/** Wait this long first, for a transition no locator can tell. */
  210 | 	settle?: number;
  211 | }
  212 | 
  213 | const isBox = (value: unknown): value is Box => typeof (value as Box)?.width === 'number';
  214 | const unite = (boxes: Box[]): Box => {
  215 | 	const x = Math.min(...boxes.map((box) => box.x));
  216 | 	const y = Math.min(...boxes.map((box) => box.y));
  217 | 	return { x, y, width: Math.max(...boxes.map((box) => box.x + box.width)) - x, height: Math.max(...boxes.map((box) => box.y + box.height)) - y };
  218 | };
  219 | async function boxOf(target: Locator | Locator[]): Promise<Box> {
  220 | 	const all = Array.isArray(target) ? target : [target];
  221 | 	return unite(
```