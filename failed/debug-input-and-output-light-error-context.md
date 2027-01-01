# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: debug.spec.ts >> input and output
- Location: docs-pictures/debug.spec.ts:42:1

# Error details

```
TimeoutError: locator.boundingBox: Timeout 10000ms exceeded.
Call log:
  - waiting for getByTestId('node-view').getByTestId('expression-result').first().first()

```

# Page snapshot

```yaml
- generic:
  - generic:
    - generic:
      - button "Skip to content"
      - generic:
        - complementary:
          - generic:
            - link "KilasFlow":
              - /url: /app/workflows
              - generic [aria-hidden]: K
            - button "Expand sidebar"
          - generic:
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
          - generic:
            - button "Help"
            - 'button "Theme: Light"'
            - combobox "Language":
              - generic "English"
        - generic:
          - main:
            - generic:
              - region "Workflow editor":
                - generic:
                  - link "All workflows":
                    - /url: /app/workflows
                  - 'heading "Rename workflow: Morning orders" [level=1]':
                    - 'button "Rename workflow: Morning orders"': Morning orders
                  - generic:
                    - button "Export as n8n JSON"
                  - generic:
                    - button "Add step"
                    - button "Undo" [disabled]
                    - button "Redo" [disabled]
                    - button "Save" [disabled]
                    - button "Test run"
                    - button "Execute"
                    - navigation "Workflow views":
                      - link "Editor":
                        - /url: ""
                      - link "Executions":
                        - /url: /app/workflows/wf_01a2cfca-f4b3-7227-9502-da68fdf0411b/executions
                    - button "Workflow settings"
                    - button "History"
                    - button "Keyboard shortcuts"
                  - generic:
                    - generic "Activate":
                      - generic: Inactive
                      - switch "Workflow active"
                    - generic: All changes saved
                - paragraph
                - paragraph
                - generic:
                  - generic:
                    - generic:
                      - application:
                        - generic:
                          - generic:
                            - generic:
                              - generic:
                                - img:
                                  - group "Every morning main to Fetch orders main"
                                - img:
                                  - group "Fetch orders main to Write message main"
                                - img:
                                  - group "Write message main to Tell the team main"
                              - generic:
                                - generic [ref=e1]: 1 item
                                - generic [ref=e2]: 3 items
                                - generic [ref=e3]: 3 items
                              - generic:
                                - group "Every morning" [ref=e4]:
                                  - generic [ref=e5]:
                                    - img "Succeeded, 1 item" [ref=e9]:
                                      - generic [ref=e11]: "1"
                                    - generic:
                                      - paragraph: Every morning
                                    - button "Every morning output main" [ref=e12]
                                - group "Fetch orders" [ref=e14]:
                                  - generic [ref=e15]:
                                    - img "Succeeded, 3 items" [ref=e19]:
                                      - generic [ref=e21]: "3"
                                    - generic:
                                      - paragraph: Fetch orders
                                      - paragraph: GET http://127.0.0.1:33787/orders
                                    - button "Fetch orders input main" [ref=e22]
                                    - button "Fetch orders output main" [ref=e24]
                                - group "Write message" [ref=e26]:
                                  - generic [ref=e27]:
                                    - img "Succeeded, 3 items" [ref=e31]:
                                      - generic [ref=e33]: "3"
                                    - generic:
                                      - paragraph: Write message
                                    - button "Write message input main" [ref=e34]
                                    - button "Write message output main" [ref=e36]
                                - group "Tell the team" [ref=e38]:
                                  - generic [ref=e39]:
                                    - img "Succeeded, 3 items" [ref=e43]:
                                      - generic [ref=e45]: "3"
                                    - generic:
                                      - paragraph: Tell the team
                                      - paragraph: POST http://127.0.0.1:33787/notify
                                    - button "Tell the team input main" [ref=e46]
                                    - button "Tell the team output main" [ref=e48]
                                    - button "Add a step after Tell the team" [ref=e50]
                        - generic "Control Panel":
                          - button "Zoom In"
                          - button "Zoom Out"
                          - button "Fit View"
                          - button "Tidy up"
                        - generic:
                          - generic:
                            - button "Execute step Write message"
                            - button "Pin data of Write message"
                            - button "Rename Write message"
                            - button "Disable Write message"
                            - button "Delete Write message"
                      - button "Execute workflow" [ref=e52]
                      - generic:
                        - generic:
                          - status:
                            - generic [ref=e54]:
                              - paragraph [ref=e56]:
                                - text: Run succeeded.
                                - link "View execution (Opens in a new tab)" [ref=e57] [cursor=pointer]:
                                  - /url: /executions/exec_01a2cfca-f703-776c-993d-9b88a6f2e41e
                                  - text: View execution
                                  - generic [ref=e59]: (Opens in a new tab)
                              - button "Dismiss" [ref=e60]
    - region "Notifications alt+T"
  - dialog "Write message" [ref=e63]:
    - banner [ref=e64]:
      - heading "Write message" [level=2] [ref=e65]
      - generic [ref=e66]:
        - button "Execute step Write message" [ref=e67]: Execute step
        - button "Close node view" [ref=e69]
    - generic [ref=e71]:
      - region "Input" [ref=e72]:
        - generic [ref=e73]:
          - generic [ref=e74]:
            - heading "Input" [level=3] [ref=e75]
            - generic [ref=e76]: 3 items
            - generic [ref=e77]:
              - generic [ref=e78]:
                - generic [ref=e80]: Search Input
                - textbox "Search Input" [ref=e81]:
                  - /placeholder: Search
              - radiogroup "Display as" [ref=e82]:
                - radio "Schema" [ref=e83]
                - radio "Table" [checked] [ref=e84]
                - radio "JSON" [ref=e85]
          - table [ref=e87]:
            - rowgroup [ref=e88]:
              - row [ref=e89]:
                - columnheader "#" [ref=e90]
                - columnheader "customer" [ref=e91]
                - columnheader "item" [ref=e92]
                - columnheader "order" [ref=e93]
                - columnheader "total" [ref=e94]
            - rowgroup [ref=e95]:
              - row [ref=e96]:
                - cell "1" [ref=e97]
                - cell "Warung Sari" [ref=e98]
                - cell "Toraja 1 kg" [ref=e99]
                - cell "KK2041" [ref=e100]
                - cell "420000" [ref=e101]
              - row [ref=e102]:
                - cell "2" [ref=e103]
                - cell "Kopi Senja" [ref=e104]
                - cell "Flores 250 g" [ref=e105]
                - cell "KK2042" [ref=e106]
                - cell "95000" [ref=e107]
              - row [ref=e108]:
                - cell "3" [ref=e109]
                - cell "Batik Lestari" [ref=e110]
                - cell "House blend 2 kg" [ref=e111]
                - cell "KK2043" [ref=e112]
                - cell "610000" [ref=e113]
      - region "Parameters" [ref=e114]:
        - region "Write message properties" [ref=e116]:
          - generic [ref=e117]:
            - img "Core node" [ref=e118]
            - generic [ref=e120]:
              - generic [ref=e121]: Node name
              - textbox "Node name" [ref=e122]: Write message
              - paragraph [ref=e123]: Set
          - tablist "Node configuration" [ref=e124]:
            - tab "Parameters" [selected] [ref=e125]
            - tab "Settings" [ref=e126]
          - tabpanel "Parameters" [ref=e127]:
            - generic [ref=e128]:
              - generic [ref=e129]:
                - generic [ref=e130]:
                  - generic [ref=e131]:
                    - generic [ref=e132]: Mode
                    - button "What is this for?" [ref=e133]
                  - 'switch "Mode: expression mode" [ref=e136]':
                    - generic [aria-hidden] [ref=e137]: Fixed
                    - generic [aria-hidden] [ref=e138]: Expression
                - combobox "Mode" [ref=e139]:
                  - generic "Manual mapping" [ref=e140]
              - group "Fields to set" [ref=e141]:
                - generic [ref=e142]:
                  - generic [ref=e143]:
                    - generic [ref=e144]: Fields to set*
                    - button "What is this for?" [ref=e145]
                  - 'switch "Fields to set: expression mode" [ref=e148]':
                    - generic [aria-hidden] [ref=e149]: Fixed
                    - generic [aria-hidden] [ref=e150]: Expression
                - generic [ref=e151]:
                  - generic [ref=e152]:
                    - generic [ref=e153]:
                      - textbox "Fields to set field name" [ref=e154]:
                        - /placeholder: fieldName
                        - text: text
                      - combobox "Fields to set field type" [ref=e155]:
                        - generic "String" [ref=e156]
                    - generic [ref=e157]:
                      - generic [ref=e158]: value
                      - generic [ref=e159]:
                        - textbox "Fields to set field value" [ref=e160]: "{{ $json.customer }} ordered {{ $json.item }}"
                        - generic [aria-hidden]:
                          - generic: "{{ $json.customer }} ordered {{ $json.item }}"
                      - 'switch "Fields to set text: expression mode" [checked] [ref=e161]':
                        - generic [aria-hidden] [ref=e162]: Fixed
                        - generic [aria-hidden] [ref=e163]: Expression
                      - button "Remove text" [ref=e164]
                  - button "Add field" [ref=e166]
              - generic [ref=e168]:
                - generic [ref=e169]:
                  - generic [ref=e170]:
                    - generic [ref=e171]: Input fields to include
                    - button "What is this for?" [ref=e172]
                  - 'switch "Input fields to include: expression mode" [ref=e175]':
                    - generic [aria-hidden] [ref=e176]: Fixed
                    - generic [aria-hidden] [ref=e177]: Expression
                - combobox "Input fields to include" [ref=e178]:
                  - generic "No input fields" [ref=e179]
              - generic [ref=e181]:
                - generic [ref=e182]:
                  - generic [ref=e183]: Duplicate item
                  - button "What is this for?" [ref=e184]
                - switch "Duplicate item" [ref=e186]
              - group "Options" [ref=e187]:
                - combobox "Add Options" [ref=e192]:
                  - generic "+ Add option" [ref=e193]
            - generic [ref=e194]:
              - paragraph [ref=e195]: Adds or replaces fields on every incoming item.
              - paragraph [ref=e196]: kilasflow.set@1
        - paragraph [ref=e197]: Drag a field from Input into a parameter to use its value.
      - region "Output" [ref=e199]:
        - generic [ref=e201]:
          - generic [ref=e202]:
            - heading "Output" [level=3] [ref=e203]
            - generic [ref=e204]: 3 items
            - generic [ref=e205]:
              - generic [ref=e206]:
                - generic [ref=e208]: Search Output
                - textbox "Search Output" [ref=e209]:
                  - /placeholder: Search
              - radiogroup "Display as" [ref=e210]:
                - radio "Schema" [ref=e211]
                - radio "Table" [checked] [active] [ref=e212]
                - radio "JSON" [ref=e213]
          - table [ref=e215]:
            - rowgroup [ref=e216]:
              - row [ref=e217]:
                - columnheader "#" [ref=e218]
                - columnheader "text" [ref=e219]
            - rowgroup [ref=e220]:
              - row [ref=e221]:
                - cell "1" [ref=e222]
                - cell "Warung Sari ordered Toraja 1 kg" [ref=e223]
              - row [ref=e224]:
                - cell "2" [ref=e225]
                - cell "Kopi Senja ordered Flores 250 g" [ref=e226]
              - row [ref=e227]:
                - cell "3" [ref=e228]
                - cell "Batik Lestari ordered House blend 2 kg" [ref=e229]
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