# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: credentials.spec.ts >> predefined type
- Location: docs-pictures/credentials.spec.ts:51:1

# Error details

```
TimeoutError: locator.boundingBox: Timeout 10000ms exceeded.
Call log:
  - waiting for getByTestId('node-inspector').locator('[data-field="authentication"]').first().first()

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
          - button "Expand sidebar" [ref=e10]
        - navigation "Workspace navigation" [ref=e13]:
          - link "Overview" [ref=e14] [cursor=pointer]:
            - /url: /overview
          - link "Workflows" [ref=e16] [cursor=pointer]:
            - /url: /app/workflows
          - link "Executions" [ref=e18] [cursor=pointer]:
            - /url: /executions
          - link "Schedules" [ref=e20] [cursor=pointer]:
            - /url: /schedules
          - link "Credentials" [ref=e22] [cursor=pointer]:
            - /url: /credentials
          - link "Data tables" [ref=e24] [cursor=pointer]:
            - /url: /datastores
          - link "API" [ref=e26] [cursor=pointer]:
            - /url: /apis
          - link "Settings" [ref=e28] [cursor=pointer]:
            - /url: /settings
        - generic [ref=e30]:
          - button "Help" [ref=e31]
          - 'button "Theme: Light" [ref=e33]'
          - combobox "Language" [ref=e35]:
            - generic "English" [ref=e36]
      - main [ref=e38]:
        - region "Workflow editor" [ref=e40]:
          - generic [ref=e41]:
            - link "All workflows" [ref=e42] [cursor=pointer]:
              - /url: /app/workflows
            - heading [level=1] [ref=e44]:
              - 'button "Rename workflow: Read pages" [ref=e45]': Read pages
            - button "Export as n8n JSON" [ref=e47]
            - generic [ref=e50]:
              - button "Add step" [ref=e51]
              - button "Undo" [disabled] [ref=e54]
              - button "Redo" [disabled] [ref=e56]
              - button "Save" [disabled] [ref=e58]
              - button "Test run" [ref=e61]
              - button "Execute" [ref=e64]
              - navigation "Workflow views" [ref=e66]:
                - link "Editor" [ref=e67] [cursor=pointer]:
                  - /url: ""
                - link "Executions" [ref=e68] [cursor=pointer]:
                  - /url: /app/workflows/wf_01a2cfca-7152-7cb8-acbd-0c590e4693e8/executions
              - button "Workflow settings" [ref=e69]
              - button "History" [ref=e71]
              - button "Keyboard shortcuts" [ref=e73]
            - generic [ref=e75]:
              - generic "Activate" [ref=e76]:
                - generic [ref=e77]: Inactive
                - switch "Workflow active" [ref=e78]
              - generic [ref=e80]: All changes saved
          - paragraph [ref=e81]
          - paragraph [ref=e82]
          - generic [ref=e83]:
            - generic [ref=e85]:
              - application [ref=e86]:
                - group "HTTP Request" [active] [ref=e89]:
                  - generic [ref=e90]:
                    - generic:
                      - paragraph: HTTP Request
                      - paragraph: GET https://api.notion.com/v1/users
                    - button "HTTP Request input main" [ref=e94]
                    - button "HTTP Request output main" [ref=e96]
                    - button "Add a step after HTTP Request" [ref=e98]
                - generic "Control Panel" [ref=e101]:
                  - button "Zoom In" [ref=e102] [cursor=pointer]
                  - button "Zoom Out" [ref=e104] [cursor=pointer]
                  - button "Fit View" [ref=e106] [cursor=pointer]
                  - button "Tidy up" [ref=e108] [cursor=pointer]
                - generic [ref=e111]:
                  - button "Execute step HTTP Request" [ref=e112]
                  - button "Pin data of HTTP Request" [ref=e114]
                  - button "Rename HTTP Request" [ref=e117]
                  - button "Disable HTTP Request" [ref=e119]
                  - button "Delete HTTP Request" [ref=e121]
              - button "Execute workflow" [ref=e123]
              - generic:
                - generic:
                  - status
            - complementary [ref=e125]:
              - separator "Resize panel" [ref=e126]
              - region "HTTP Request properties" [ref=e129]:
                - generic [ref=e130]:
                  - img "Core node" [ref=e131]
                  - generic [ref=e133]:
                    - generic [ref=e134]: Node name
                    - textbox "Node name" [ref=e135]: HTTP Request
                    - paragraph [ref=e136]: Core
                - tablist "Node configuration" [ref=e137]:
                  - tab "Parameters" [selected] [ref=e138]
                  - tab "Settings" [ref=e139]
                - tabpanel "Parameters" [ref=e140]:
                  - generic [ref=e141]:
                    - generic [ref=e142]:
                      - generic [ref=e143]:
                        - generic [ref=e144]: Method*
                        - 'switch "Method: expression mode" [ref=e147]':
                          - generic [aria-hidden] [ref=e148]: Fixed
                          - generic [aria-hidden] [ref=e149]: Expression
                      - combobox "Method" [ref=e150]:
                        - generic "GET" [ref=e151]
                    - generic [ref=e152]:
                      - generic [ref=e153]:
                        - generic [ref=e154]:
                          - generic [ref=e155]: URL*
                          - button "What is this for?" [ref=e156]
                        - 'switch "URL: expression mode" [ref=e159]':
                          - generic [aria-hidden] [ref=e160]: Fixed
                          - generic [aria-hidden] [ref=e161]: Expression
                      - textbox "URL" [ref=e162]: https://api.notion.com/v1/users
                    - generic [ref=e163]:
                      - generic [ref=e164]: Authentication
                      - combobox "Authentication" [ref=e165]:
                        - generic "A service’s own credential" [ref=e166]
                    - generic [ref=e167]:
                      - generic [ref=e168]:
                        - generic [ref=e169]:
                          - generic [ref=e170]: Credential type
                          - button "What is this for?" [ref=e171]
                        - 'switch "Credential type: expression mode" [ref=e174]':
                          - generic [aria-hidden] [ref=e175]: Fixed
                          - generic [aria-hidden] [ref=e176]: Expression
                      - combobox "Credential type" [ref=e177]:
                        - generic "Notion" [ref=e178]
                    - generic [ref=e179]:
                      - paragraph [ref=e180]: Credential
                      - generic [ref=e181]:
                        - generic [ref=e182]: Notion
                        - combobox "Notion" [ref=e184]:
                          - generic "None" [ref=e185]
                    - generic [ref=e187]:
                      - generic [ref=e188]: Send query parameters
                      - switch "Send query parameters" [ref=e190]
                    - generic [ref=e192]:
                      - generic [ref=e193]: Send headers
                      - switch "Send headers" [ref=e195]
                    - generic [ref=e197]:
                      - generic [ref=e198]: Send body
                      - switch "Send body" [ref=e200]
                    - generic [ref=e201]:
                      - generic [ref=e202]:
                        - generic [ref=e203]:
                          - generic [ref=e204]: Response format
                          - button "What is this for?" [ref=e205]
                        - 'switch "Response format: expression mode" [ref=e208]':
                          - generic [aria-hidden] [ref=e209]: Fixed
                          - generic [aria-hidden] [ref=e210]: Expression
                      - combobox "Response format" [ref=e211]:
                        - generic "Autodetect" [ref=e212]
                    - generic [ref=e214]:
                      - generic [ref=e215]:
                        - generic [ref=e216]: Include response headers and status
                        - button "What is this for?" [ref=e217]
                      - switch "Include response headers and status" [ref=e219]
                    - generic [ref=e221]:
                      - generic [ref=e222]:
                        - generic [ref=e223]: Follow redirects
                        - button "What is this for?" [ref=e224]
                      - switch "Follow redirects" [ref=e226]
                    - generic [ref=e228]:
                      - generic [ref=e229]:
                        - generic [ref=e230]: Never fail on HTTP error status
                        - button "What is this for?" [ref=e231]
                      - switch "Never fail on HTTP error status" [ref=e233]
                    - generic [ref=e234]:
                      - generic [ref=e235]:
                        - generic [ref=e236]: Request timeout (seconds)
                        - 'switch "Request timeout (seconds): expression mode" [ref=e239]':
                          - generic [aria-hidden] [ref=e240]: Fixed
                          - generic [aria-hidden] [ref=e241]: Expression
                      - textbox "Request timeout (seconds)" [ref=e242]: "30"
                  - generic [ref=e243]:
                    - paragraph [ref=e244]: Calls an external HTTP API and returns its response as items.
                    - paragraph [ref=e245]: kilasflow.httpRequest@1
  - region "Notifications alt+T"
```

# Test source

```ts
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
  222 | 		await Promise.all(
  223 | 			all.map(async (one) => {
> 224 | 				const box = await one.first().boundingBox();
      |                                   ^ TimeoutError: locator.boundingBox: Timeout 10000ms exceeded.
  225 | 				if (!box) throw new Error(`nothing on screen for ${one}`);
  226 | 				return box;
  227 | 			})
  228 | 		)
  229 | 	);
  230 | }
  231 | 
  232 | /** Takes one picture, in the theme of the running project. */
  233 | export async function shoot(page: Page, name: string, { of, pad = 16, marks = [], settle = 400 }: Shot = {}): Promise<void> {
  234 | 	await page.evaluate(() => document.fonts.ready.then(() => undefined));
  235 | 	await page.addStyleTag({ content: '[data-sonner-toaster],.svelte-flow__attribution{display:none!important}' });
  236 | 	await page.waitForTimeout(settle);
  237 | 	const view = page.viewportSize()!;
  238 | 	const room = typeof pad === 'number' ? { top: pad, right: pad, bottom: pad, left: pad } : { top: 16, right: 16, bottom: 16, left: 16, ...pad };
  239 | 	const around = of ? (isBox(of) ? of : await boxOf(of)) : { x: 0, y: 0, ...view };
  240 | 	const left = of ? Math.max(0, Math.floor(around.x - room.left)) : 0;
  241 | 	const top = of ? Math.max(0, Math.floor(around.y - room.top)) : 0;
  242 | 	const clip = {
  243 | 		x: left,
  244 | 		y: top,
  245 | 		width: Math.min(view.width, Math.ceil(around.x + around.width + (of ? room.right : 0))) - left,
  246 | 		height: Math.min(view.height, Math.ceil(around.y + around.height + (of ? room.bottom : 0))) - top
  247 | 	};
  248 | 	const rings = await Promise.all(
  249 | 		marks.map(async (mark, index) => {
  250 | 			const given = 'at' in mark ? mark : { at: mark };
  251 | 			const box = await boxOf(given.at);
  252 | 			const number = given.number === undefined ? (marks.length > 1 ? index + 1 : false) : given.number;
  253 | 			return { box, pad: given.pad ?? 4, badge: given.badge ?? 'left', number };
  254 | 		})
  255 | 	);
  256 | 	await page.evaluate(
  257 | 		({ rings, clip, dark }) => {
  258 | 			document.querySelector('[data-docs-marks]')?.remove();
  259 | 			const layer = document.createElement('div');
  260 | 			layer.dataset.docsMarks = '';
  261 | 			layer.style.cssText = 'position:fixed;inset:0;z-index:2147483647;pointer-events:none';
  262 | 			const colour = dark ? '#4c8dff' : '#1b62e0';
  263 | 			const halo = dark ? 'rgba(0,0,0,.55)' : 'rgba(255,255,255,.9)';
  264 | 			for (const { box, pad, badge, number } of rings) {
  265 | 				const x = Math.max(clip.x + 3, box.x - pad);
  266 | 				const y = Math.max(clip.y + 3, box.y - pad);
  267 | 				const right = Math.min(clip.x + clip.width - 3, box.x + box.width + pad);
  268 | 				const bottom = Math.min(clip.y + clip.height - 3, box.y + box.height + pad);
  269 | 				const ring = document.createElement('div');
  270 | 				ring.style.cssText = `position:absolute;box-sizing:border-box;left:${x}px;top:${y}px;width:${right - x}px;height:${bottom - y}px;border:2.5px solid ${colour};border-radius:9px;box-shadow:0 0 0 2px ${halo},inset 0 0 0 1px ${halo}`;
  271 | 				layer.append(ring);
  272 | 				if (number === false) continue;
  273 | 				const size = 22;
  274 | 				const middle = { x: (x + right) / 2 - size / 2, y: (y + bottom) / 2 - size / 2 };
  275 | 				const spot = { left: [x - size / 2, middle.y], right: [right - size / 2, middle.y], above: [middle.x, y - size / 2], below: [middle.x, bottom - size / 2] }[badge]!;
  276 | 				const dot = document.createElement('div');
  277 | 				dot.textContent = String(number);
  278 | 				const dotX = Math.min(Math.max(spot[0]!, clip.x + 3), clip.x + clip.width - size - 3);
  279 | 				const dotY = Math.min(Math.max(spot[1]!, clip.y + 3), clip.y + clip.height - size - 3);
  280 | 				dot.style.cssText = `position:absolute;left:${dotX}px;top:${dotY}px;width:${size}px;height:${size}px;border-radius:50%;background:${colour};color:#fff;font:700 13px/22px system-ui,sans-serif;text-align:center;box-shadow:0 0 0 2px ${halo}`;
  281 | 				layer.append(dot);
  282 | 			}
  283 | 			document.documentElement.append(layer);
  284 | 		},
  285 | 		{ rings, clip, dark: test.info().project.name === 'dark' }
  286 | 	);
  287 | 	const png = await page.screenshot({ clip, animations: 'disabled' });
  288 | 	await page.evaluate(() => document.querySelector('[data-docs-marks]')?.remove());
  289 | 	await mkdir(OUTPUT, { recursive: true });
  290 | 	await writeFile(join(OUTPUT, `${name}-${test.info().project.name}.webp`), await webp(page, png));
  291 | }
  292 | 
  293 | // The browser is the encoder, so the pictures need no other tool.
  294 | async function webp(page: Page, png: Buffer): Promise<Buffer> {
  295 | 	const encoder = await page.context().newPage();
  296 | 	try {
  297 | 		const data = await encoder.evaluate(async (source) => {
  298 | 			const image = await createImageBitmap(await (await fetch(source)).blob());
  299 | 			const sheet = document.createElement('canvas');
  300 | 			sheet.width = image.width;
  301 | 			sheet.height = image.height;
  302 | 			sheet.getContext('2d')!.drawImage(image, 0, 0);
  303 | 			return sheet.toDataURL('image/webp', 0.86);
  304 | 		}, `data:image/png;base64,${png.toString('base64')}`);
  305 | 		return Buffer.from(data.slice(data.indexOf(',') + 1), 'base64');
  306 | 	} finally {
  307 | 		await encoder.close();
  308 | 	}
  309 | }
  310 | 
```