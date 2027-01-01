# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: debug.spec.ts >> executions
- Location: docs-pictures/debug.spec.ts:69:1

# Error details

```
TimeoutError: locator.boundingBox: Timeout 10000ms exceeded.
Call log:
  - waiting for getByTestId('open-workflow-runs').first()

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
        - generic [ref=e39]:
          - generic [ref=e40]:
            - link "All workflows" [ref=e41] [cursor=pointer]:
              - /url: /app/workflows
            - heading "Morning orders" [level=1] [ref=e43]
            - navigation "Workflow views" [ref=e45]:
              - link "Editor" [ref=e46] [cursor=pointer]:
                - /url: /app/workflows/wf_01a2cfcb-930c-7662-8772-175d4a1ef283
              - link "Executions" [ref=e47] [cursor=pointer]:
                - /url: /app/workflows/wf_01a2cfcb-930c-7662-8772-175d4a1ef283/executions
          - generic [ref=e48]:
            - complementary [ref=e49]:
              - generic [ref=e50]:
                - generic [ref=e51]:
                  - generic [ref=e52]: Show
                  - combobox "Show" [ref=e53]:
                    - generic "All statuses" [ref=e54]
                - generic "Auto-refresh" [ref=e55] [cursor=pointer]:
                  - checkbox "Auto-refresh" [checked] [ref=e56]
                - button "Refresh runs" [ref=e58]
              - list "Runs of this workflow" [ref=e61]:
                - listitem [ref=e62]:
                  - link "Jan 1, 12:49:15 PM Failed in 5 ms" [ref=e63] [cursor=pointer]:
                    - /url: ""
                    - generic [ref=e64]: Jan 1, 12:49:15 PM
                    - generic [ref=e65]: Failed in 5 ms
                - listitem [ref=e68]:
                  - link "Jan 1, 12:49:15 PM Succeeded in 6 ms" [ref=e69] [cursor=pointer]:
                    - /url: /app/workflows/wf_01a2cfcb-930c-7662-8772-175d4a1ef283/executions?execution=exec_01a2cfcb-9393-77d3-aea3-f40878348119
                    - generic [ref=e70]: Jan 1, 12:49:15 PM
                    - generic [ref=e71]: Succeeded in 6 ms
                - listitem [ref=e74]:
                  - link "Jan 1, 12:49:14 PM Succeeded in 15 ms" [ref=e75] [cursor=pointer]:
                    - /url: /app/workflows/wf_01a2cfcb-930c-7662-8772-175d4a1ef283/executions?execution=exec_01a2cfcb-9316-7041-9f11-ea4e939fa285
                    - generic [ref=e76]: Jan 1, 12:49:14 PM
                    - generic [ref=e77]: Succeeded in 15 ms
            - generic [ref=e81]:
              - generic [ref=e82]:
                - generic [ref=e83]:
                  - heading "Execution" [level=2] [ref=e84]
                  - generic [ref=e85]:
                    - generic [ref=e86]: Failed
                    - generic [ref=e89]:
                      - generic [ref=e90]:
                        - term [ref=e91]: Started
                        - definition [ref=e92]: Jan 1, 12:49:15 PM
                      - generic [ref=e93]:
                        - term [ref=e94]: Duration
                        - definition [ref=e95]: 6 ms
                      - generic [ref=e96]:
                        - term [ref=e97]: Trigger
                        - definition [ref=e98]: Manual
                    - link "Open on its own page" [ref=e99] [cursor=pointer]:
                      - /url: /executions/exec_01a2cfcb-940d-7d95-b4be-af177da4ecdd
                    - button "exec_01a2cfcb-940d-7d95-b4be-af177da4ecdd" [ref=e100]
                - generic [ref=e103]:
                  - link "Debug in editor" [ref=e104] [cursor=pointer]:
                    - /url: /app/workflows/wf_01a2cfcb-930c-7662-8772-175d4a1ef283?debug=exec_01a2cfcb-940d-7d95-b4be-af177da4ecdd
                  - button "Retry" [ref=e105]
                  - button "Delete" [ref=e106]
              - generic [ref=e107]:
                - alert [ref=e108]:
                  - heading "Execution error" [level=2] [ref=e109]
                  - generic [ref=e110]:
                    - paragraph [ref=e111]: "Write message: parameter \"Fields to set → text\": cannot read toUpperCase() of undefined"
                    - group [ref=e112]:
                      - generic "Technical detail" [ref=e113] [cursor=pointer]
                  - button "Copy error" [ref=e114]
                - generic [ref=e115]:
                  - generic [ref=e118]:
                    - application [ref=e119]:
                      - generic [ref=e121]:
                        - generic:
                          - generic:
                            - img:
                              - group "Every morning main to Fetch orders main, 1 item"
                            - img:
                              - group "Fetch orders main to Write message main, 3 items"
                            - img:
                              - group "Write message main to Tell the team main"
                          - generic:
                            - generic [ref=e122]: 1 item
                            - generic [ref=e123]: 3 items
                          - generic:
                            - 'group "Every morning: Succeeded, 1 item" [ref=e124] [cursor=pointer]':
                              - generic [ref=e125]:
                                - img "Succeeded, 1 item" [ref=e129]:
                                  - generic [ref=e131]: "1"
                                - generic:
                                  - paragraph: Every morning
                                - button "Every morning output main"
                            - 'group "Fetch orders: Succeeded, 3 items" [ref=e132] [cursor=pointer]':
                              - generic [ref=e133]:
                                - img "Succeeded, 3 items" [ref=e137]:
                                  - generic [ref=e139]: "3"
                                - generic:
                                  - paragraph: Fetch orders
                                  - paragraph: GET http://127.0.0.1:42905/orders
                                - button "Fetch orders input main"
                                - button "Fetch orders output main"
                            - 'group "Write message: Failed" [active] [ref=e140] [cursor=pointer]':
                              - generic [ref=e141]:
                                - img "Failed" [ref=e145]
                                - generic:
                                  - paragraph: Write message
                                - button "Write message input main"
                                - button "Write message output main"
                            - 'group "Tell the team: Not reached" [ref=e147] [cursor=pointer]':
                              - generic [ref=e148]:
                                - generic:
                                  - paragraph: Tell the team
                                  - paragraph: POST http://127.0.0.1:42905/notify
                                - button "Tell the team input main"
                                - button "Tell the team output main"
                      - generic "Control Panel" [ref=e153]:
                        - button "Zoom In" [ref=e154] [cursor=pointer]
                        - button "Zoom Out" [ref=e157] [cursor=pointer]
                        - button "Fit View" [ref=e160] [cursor=pointer]
                    - paragraph: Read-only replay
                  - complementary "Node data" [ref=e163]:
                    - separator "Resize panel" [ref=e164]
                    - generic [ref=e165]:
                      - generic [ref=e166]:
                        - paragraph [ref=e167]: Node
                        - heading "Write message" [level=2] [ref=e168]
                        - paragraph [ref=e169]:
                          - generic [ref=e170]: Failed
                      - generic [ref=e172]:
                        - generic [ref=e173]:
                          - heading "Error" [level=3] [ref=e174]
                          - generic [ref=e175]:
                            - paragraph [ref=e176]: "parameter \"Fields to set → text\": cannot read toUpperCase() of undefined"
                            - group [ref=e177]:
                              - generic "Technical detail" [ref=e178] [cursor=pointer]
                        - region "Input" [ref=e179]:
                          - generic [ref=e180]:
                            - heading "Input" [level=3] [ref=e181]
                            - generic [ref=e182]: 3 items
                            - generic [ref=e183]:
                              - generic [ref=e184]:
                                - generic [ref=e186]: Search Input
                                - textbox "Search Input" [ref=e187]:
                                  - /placeholder: Search
                              - radiogroup "Display as" [ref=e188]:
                                - radio "Schema" [checked] [ref=e189]
                                - radio "Table" [ref=e190]
                                - radio "JSON" [ref=e191]
                          - list "Schema" [ref=e193]:
                            - listitem [ref=e194]:
                              - generic "customer" [ref=e195]:
                                - img "string" [ref=e196]
                                - generic [ref=e199]: Warung Sari
                            - listitem [ref=e200]:
                              - generic "item" [ref=e201]:
                                - img "string" [ref=e202]
                                - generic [ref=e205]: Toraja 1 kg
                            - listitem [ref=e206]:
                              - generic "order" [ref=e207]:
                                - img "string" [ref=e208]
                                - generic [ref=e211]: KK2041
                            - listitem [ref=e212]:
                              - generic "total" [ref=e213]:
                                - img "number" [ref=e214]
                                - generic [ref=e217]: "420000"
                        - region "Output" [ref=e218]:
                          - generic [ref=e219]:
                            - heading "Output" [level=3] [ref=e220]
                            - generic [ref=e221]: 0 items
                            - radiogroup "Display as" [ref=e223]:
                              - radio "Schema" [ref=e224]
                              - radio "Table" [checked] [ref=e225]
                              - radio "JSON" [ref=e226]
                          - generic [ref=e228]:
                            - paragraph [ref=e229]: No items
                            - paragraph [ref=e230]: The node ran but returned no items.
                        - paragraph [ref=e231]: Jan 1, 12:49:15 PM · 0 ms
  - region "Notifications alt+T"
  - generic [ref=e232]: Workflow · Executions · KilasFlow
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