# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: more.spec.ts >> transaction
- Location: docs-pictures/more.spec.ts:143:1

# Error details

```
Error: POST /workflows: 422 {"$schema":"http://localhost:8080/api/schemas/ErrorModel.json","title":"Unprocessable Entity","status":422,"detail":"validation failed","errors":[{"message":"unexpected property","location":"body.nodes[1].onError"}]}

```

# Test source

```ts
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
  56  | 	/** The shop's website, at /site. */
  57  | 	page: string;
  58  | }
  59  | /** Asks for a tool first, then says `text`. */
  60  | export const callThenSay =
  61  | 	(tool: string, input: Json, text: string) =>
  62  | 	(body: Json): Json => {
  63  | 		const messages = (body.messages ?? []) as { role?: string }[];
  64  | 		return messages.at(-1)?.role === 'tool'
  65  | 			? { role: 'assistant', content: text }
  66  | 			: { role: 'assistant', content: '', tool_calls: [{ index: 0, id: 'call_1', type: 'function', function: { name: tool, arguments: JSON.stringify(input) } }] };
  67  | 	};
  68  | 
  69  | async function startShop(): Promise<{ shop: Shop; close: () => Promise<void> }> {
  70  | 	const shop: Shop = { port: 0, url: '', page: '', answer: () => ({ role: 'assistant', content: 'Yes, we deliver to Ubud every day.' }) };
  71  | 	const server: Server = createServer((request, response) => {
  72  | 		const chunks: Buffer[] = [];
  73  | 		request.on('data', (chunk: Buffer) => chunks.push(chunk));
  74  | 		request.on('end', () => {
  75  | 			const path = new URL(request.url ?? '/', 'http://shop').pathname;
  76  | 			const json = (value: unknown) => {
  77  | 				response.writeHead(200, { 'content-type': 'application/json' });
  78  | 				response.end(JSON.stringify(value));
  79  | 			};
  80  | 			if (path === '/site') {
  81  | 				response.writeHead(200, { 'content-type': 'text/html' });
  82  | 				response.end(shop.page);
  83  | 				return;
  84  | 			}
  85  | 			if (!path.endsWith('/chat/completions')) {
  86  | 				json(path.endsWith('/orders') ? ORDERS : path.endsWith('/stock') ? { product: 'Toraja', size: '250 g', bags: 18 } : { ok: true });
  87  | 				return;
  88  | 			}
  89  | 			const body = JSON.parse(Buffer.concat(chunks).toString('utf-8') || '{}') as Json;
  90  | 			const message = shop.answer(body);
  91  | 			const finish = message.tool_calls ? 'tool_calls' : 'stop';
  92  | 			const usage = { prompt_tokens: 212, completion_tokens: 41, total_tokens: 253 };
  93  | 			if (body.stream !== true) {
  94  | 				json({ choices: [{ message, finish_reason: finish }], usage });
  95  | 				return;
  96  | 			}
  97  | 			response.writeHead(200, { 'content-type': 'text/event-stream' });
  98  | 			const frame = (payload: unknown) => response.write(`data: ${JSON.stringify(payload)}\n\n`);
  99  | 			frame({ choices: [{ index: 0, delta: message }] });
  100 | 			frame({ choices: [{ index: 0, delta: {}, finish_reason: finish }], usage });
  101 | 			response.end('data: [DONE]\n\n');
  102 | 		});
  103 | 	});
  104 | 	server.listen(0, '127.0.0.1');
  105 | 	await once(server, 'listening');
  106 | 	shop.port = (server.address() as { port: number }).port;
  107 | 	shop.url = `http://127.0.0.1:${shop.port}`;
  108 | 	return {
  109 | 		shop,
  110 | 		close: async () => {
  111 | 			server.closeAllConnections();
  112 | 			server.close();
  113 | 			await once(server, 'close').catch(() => undefined);
  114 | 		}
  115 | 	};
  116 | }
  117 | 
  118 | // ---------- The app under the camera ----------
  119 | 
  120 | /** One server with the shop as the only private address it may call. */
  121 | export class App {
  122 | 	constructor(
  123 | 		readonly server: E2EServer,
  124 | 		readonly page: Page
  125 | 	) {}
  126 | 	async api<T = any>(method: string, path: string, body?: unknown): Promise<T> {
  127 | 		const response = await this.page.request.fetch(`${APP}/api/v1${path}`, { method, data: body as Json, headers: { 'content-type': 'application/json' } });
> 128 | 		if (!response.ok()) throw new Error(`${method} ${path}: ${response.status()} ${await response.text()}`);
      |                             ^ Error: POST /workflows: 422 {"$schema":"http://localhost:8080/api/schemas/ErrorModel.json","title":"Unprocessable Entity","status":422,"detail":"validation failed","errors":[{"message":"unexpected property","location":"body.nodes[1].onError"}]}
  129 | 		const text = await response.text();
  130 | 		return (text ? JSON.parse(text) : undefined) as T;
  131 | 	}
  132 | 	create(document: Json): Promise<{ id: string }> {
  133 | 		return this.api('POST', '/workflows', document);
  134 | 	}
  135 | 	credential(name: string, type: string, values: Json): Promise<{ id: string }> {
  136 | 		return this.api('POST', '/credentials', { name, type, fields: values });
  137 | 	}
  138 | 	async table(name: string, columns: Json[], rows: Json[] = []): Promise<{ id: string }> {
  139 | 		const table = await this.api<{ id: string }>('POST', '/datastores', { name, columns });
  140 | 		for (const values of rows) await this.api('POST', `/datastores/${table.id}/rows`, { values });
  141 | 		return table;
  142 | 	}
  143 | 	/** Saves a workflow and opens it in the editor. */
  144 | 	async open(document: Json): Promise<string> {
  145 | 		const { id } = await this.create(document);
  146 | 		await this.edit(id);
  147 | 		return id;
  148 | 	}
  149 | 	async edit(id: string): Promise<void> {
  150 | 		await this.page.goto(`${APP}/app/workflows/${id}`);
  151 | 		await expect(canvas(this.page)).toBeVisible();
  152 | 		await expect(this.page.locator('[aria-busy="true"]')).toHaveCount(0);
  153 | 	}
  154 | 	async run(id: string, until: string[] = ['succeeded', 'failed'], input?: unknown): Promise<string> {
  155 | 		const run = await this.api<{ id: string }>('POST', `/workflows/${id}/run`, input === undefined ? {} : { input });
  156 | 		await expect.poll(async () => (await this.api('GET', `/executions/${run.id}`)).status, { timeout: 30_000 }).toEqual(expect.stringMatching(until.join('|')));
  157 | 		return run.id;
  158 | 	}
  159 | }
  160 | 
  161 | export const canvas = (page: Page) => page.getByTestId('workflow-canvas');
  162 | export const tile = (page: Page, id: string) => canvas(page).locator(`.svelte-flow__node[data-id="${id}"]`);
  163 | export const panel = (page: Page) => page.getByTestId('node-inspector');
  164 | /** A field of the open node, by its key. */
  165 | export const field = (page: Page, key: string) => panel(page).locator(`[data-field="${key}"]`).first();
  166 | export const fit = async (page: Page) => {
  167 | 	await canvas(page).focus();
  168 | 	await page.keyboard.press('1');
  169 | 	await page.waitForTimeout(500);
  170 | };
  171 | 
  172 | /** A panel or a dialog without the empty space below its last line, or only down to `until`. */
  173 | export async function snug(target: Locator, until?: Locator): Promise<Box> {
  174 | 	const box = await boxOf(target);
  175 | 	const last = until
  176 | 		? await boxOf(until).then((end) => end.y + end.height)
  177 | 		: await target.first().evaluate((root) => {
  178 | 				const ends = [...root.querySelectorAll('*')].filter((one) => !one.children.length).map((one) => one.getBoundingClientRect());
  179 | 				return Math.max(...ends.filter((end) => end.width && end.height).map((end) => end.bottom));
  180 | 			});
  181 | 	return { ...box, height: Math.min(box.height, last + 12 - box.y) };
  182 | }
  183 | 
  184 | // What a run cannot make the same twice, so a picture changes only when the
  185 | // editor does: the random part of a webhook's address, and the shop's port.
  186 | const SHOP = 'https://api.kopikilas.example';
  187 | const ROUTE = '9f2c1ae0b41d6c8e5a7f30b2d4e19c86';
  188 | 
  189 | export const test = base.extend<{ shop: Shop; serverOptions: E2EServerOptions; app: App }>({
  190 | 	serverOptions: [{}, { option: true }],
  191 | 	shop: async ({}, use) => {
  192 | 		const { shop, close } = await startShop();
  193 | 		await use(shop);
  194 | 		await close();
  195 | 	},
  196 | 	app: async ({ page, shop, serverOptions }, use, testInfo) => {
  197 | 		const server = await startServer({ stubEndpoint: `127.0.0.1:${shop.port}`, allowedOrigin: APP, pickPort: async () => PORT, ...serverOptions });
  198 | 		const theme = testInfo.project.name;
  199 | 		await page.addInitScript((value) => {
  200 | 			localStorage.setItem('kilasflow.theme', value);
  201 | 			localStorage.setItem('kilasflow.embed-theme', value);
  202 | 		}, theme);
  203 | 		await page.route(/\/api\/v1\/(workflows|endpoints|executions)/, async (route) => {
  204 | 			const request = route.request();
  205 | 			if ((request.headers().accept ?? '').includes('event-stream')) return route.fallback();
  206 | 			const response = await route.fetch({ postData: request.postData()?.replaceAll(SHOP, shop.url) });
  207 | 			const body = (await response.text()).replace(/\/webhook\/[0-9a-f]{32}/g, `/webhook/${ROUTE}`).replaceAll(shop.url, SHOP);
  208 | 			await route.fulfill({ response, body });
  209 | 		});
  210 | 		const app = new App(server, page);
  211 | 		if (serverOptions.signIn === 'auto' && !testInfo.tags.includes('@new-server')) {
  212 | 			await app.api('POST', '/setup/owner', { email: 'you@example.com', password: 'correct horse battery' });
  213 | 		}
  214 | 		await use(app);
  215 | 		await server.close();
  216 | 	}
  217 | });
  218 | 
  219 | // ---------- The camera ----------
  220 | 
  221 | type Box = { x: number; y: number; width: number; height: number };
  222 | /** What to point at. With more than one, each gets a number, in order. */
  223 | export type Mark = Locator | { at: Locator | Locator[]; pad?: number; badge?: 'corner' | 'label' | 'above' | 'under'; number?: number | false };
  224 | export interface Shot {
  225 | 	/** What the picture shows: the area around these, or a box. All of the window without it. */
  226 | 	of?: Locator | Locator[] | Box;
  227 | 	/** Room around `of`. */
  228 | 	pad?: number | { top?: number; right?: number; bottom?: number; left?: number };
```