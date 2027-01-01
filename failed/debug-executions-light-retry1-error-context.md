# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: debug.spec.ts >> executions
- Location: docs-pictures/debug.spec.ts:70:1

# Error details

```
TimeoutError: locator.boundingBox: Timeout 10000ms exceeded.
Call log:
  - waiting for getByTestId('execution-detail').getByRole('button', { name: 'Debug in editor' }).first()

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
                - /url: /app/workflows/wf_01a2cfd4-564c-729b-b768-544205581ab2
              - link "Executions" [ref=e47] [cursor=pointer]:
                - /url: /app/workflows/wf_01a2cfd4-564c-729b-b768-544205581ab2/executions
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
                  - link "Jan 1, 12:58:49 PM Failed in 5 ms" [ref=e63] [cursor=pointer]:
                    - /url: ""
                    - generic [ref=e64]: Jan 1, 12:58:49 PM
                    - generic [ref=e65]: Failed in 5 ms
                - listitem [ref=e68]:
                  - link "Jan 1, 12:58:49 PM Succeeded in 6 ms" [ref=e69] [cursor=pointer]:
                    - /url: /app/workflows/wf_01a2cfd4-564c-729b-b768-544205581ab2/executions?execution=exec_01a2cfd4-56d2-7c5b-a7f3-946f5ab56bea
                    - generic [ref=e70]: Jan 1, 12:58:49 PM
                    - generic [ref=e71]: Succeeded in 6 ms
                - listitem [ref=e74]:
                  - link "Jan 1, 12:58:49 PM Succeeded in 15 ms" [ref=e75] [cursor=pointer]:
                    - /url: /app/workflows/wf_01a2cfd4-564c-729b-b768-544205581ab2/executions?execution=exec_01a2cfd4-5654-778a-b7be-281003f89bc7
                    - generic [ref=e76]: Jan 1, 12:58:49 PM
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
                        - definition [ref=e92]: Jan 1, 12:58:49 PM
                      - generic [ref=e93]:
                        - term [ref=e94]: Duration
                        - definition [ref=e95]: 5 ms
                      - generic [ref=e96]:
                        - term [ref=e97]: Trigger
                        - definition [ref=e98]: Manual
                    - link "Open on its own page" [ref=e99] [cursor=pointer]:
                      - /url: /executions/exec_01a2cfd4-574b-74cf-b88d-e3186627508f
                    - button "exec_01a2cfd4-574b-74cf-b88d-e3186627508f" [ref=e100]
                - generic [ref=e103]:
                  - link "Debug in editor" [ref=e104] [cursor=pointer]:
                    - /url: /app/workflows/wf_01a2cfd4-564c-729b-b768-544205581ab2?debug=exec_01a2cfd4-574b-74cf-b88d-e3186627508f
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
                                  - paragraph: GET https://api.kopikilas.example/orders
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
                                  - paragraph: POST https://api.kopikilas.example/notify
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
                        - paragraph [ref=e231]: Jan 1, 12:58:49 PM · 0 ms
  - region "Notifications alt+T"
  - generic [ref=e232]: Morning orders · Executions · KilasFlow
```

# Test source

```ts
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
  229 | 	marks?: Mark[];
  230 | 	/** Wait this long first, for a transition no locator can tell. */
  231 | 	settle?: number;
  232 | }
  233 | 
  234 | // Where the words of a field's name end, so its number covers none of them.
  235 | const nameEnd = (target: Locator) =>
  236 | 	target.first().evaluate((one) => {
  237 | 		const name = one.matches('[data-field]') ? one.querySelector('label, [id^="property-label-"]') : null;
  238 | 		if (!name) return null;
  239 | 		const words = document.createRange();
  240 | 		words.selectNodeContents(name);
  241 | 		const { right, top, height } = words.getBoundingClientRect();
  242 | 		return { x: right, y: top + height / 2 };
  243 | 	});
  244 | const isBox = (value: unknown): value is Box => typeof (value as Box)?.width === 'number';
  245 | const unite = (boxes: Box[]): Box => {
  246 | 	const x = Math.min(...boxes.map((box) => box.x));
  247 | 	const y = Math.min(...boxes.map((box) => box.y));
  248 | 	return { x, y, width: Math.max(...boxes.map((box) => box.x + box.width)) - x, height: Math.max(...boxes.map((box) => box.y + box.height)) - y };
  249 | };
  250 | async function boxOf(target: Locator | Locator[]): Promise<Box> {
  251 | 	const all = Array.isArray(target) ? target : [target];
  252 | 	return unite(
  253 | 		await Promise.all(
  254 | 			all.map(async (one) => {
> 255 | 				const box = await one.first().boundingBox();
      |                                   ^ TimeoutError: locator.boundingBox: Timeout 10000ms exceeded.
  256 | 				if (!box) throw new Error(`nothing on screen for ${one}`);
  257 | 				return box;
  258 | 			})
  259 | 		)
  260 | 	);
  261 | }
  262 | 
  263 | /** Takes one picture, in the theme of the running project. */
  264 | export async function shoot(page: Page, name: string, { of, pad = 16, marks = [], settle = 400 }: Shot = {}): Promise<void> {
  265 | 	await page.evaluate(() => document.fonts.ready.then(() => undefined));
  266 | 	await page.addStyleTag({ content: '[data-sonner-toaster],.svelte-flow__attribution{display:none!important}' });
  267 | 	await page.waitForTimeout(settle);
  268 | 	const view = page.viewportSize()!;
  269 | 	const room = typeof pad === 'number' ? { top: pad, right: pad, bottom: pad, left: pad } : { top: 16, right: 16, bottom: 16, left: 16, ...pad };
  270 | 	const around = of ? (isBox(of) ? of : await boxOf(of)) : { x: 0, y: 0, ...view };
  271 | 	const left = of ? Math.max(0, Math.floor(around.x - room.left)) : 0;
  272 | 	const top = of ? Math.max(0, Math.floor(around.y - room.top)) : 0;
  273 | 	const clip = {
  274 | 		x: left,
  275 | 		y: top,
  276 | 		width: Math.min(view.width, Math.ceil(around.x + around.width + (of ? room.right : 0))) - left,
  277 | 		height: Math.min(view.height, Math.ceil(around.y + around.height + (of ? room.bottom : 0))) - top
  278 | 	};
  279 | 	const rings = await Promise.all(
  280 | 		marks.map(async (mark, index) => {
  281 | 			const given = 'at' in mark ? mark : { at: mark };
  282 | 			const box = await boxOf(given.at);
  283 | 			const number = given.number === undefined ? (marks.length > 1 ? index + 1 : false) : given.number;
  284 | 			const name = Array.isArray(given.at) || given.badge ? null : await nameEnd(given.at);
  285 | 			return { box, pad: given.pad ?? 4, badge: given.badge ?? (name ? 'label' : 'corner'), name, number };
  286 | 		})
  287 | 	);
  288 | 	await page.evaluate(
  289 | 		({ rings, clip, dark }) => {
  290 | 			document.querySelector('[data-docs-marks]')?.remove();
  291 | 			const layer = document.createElement('div');
  292 | 			layer.dataset.docsMarks = '';
  293 | 			layer.style.cssText = 'position:fixed;inset:0;z-index:2147483647;pointer-events:none';
  294 | 			const colour = dark ? '#4c8dff' : '#1b62e0';
  295 | 			const halo = dark ? 'rgba(0,0,0,.55)' : 'rgba(255,255,255,.9)';
  296 | 			for (const { box, pad, badge, name, number } of rings) {
  297 | 				const x = Math.max(clip.x + 3, box.x - pad);
  298 | 				const y = Math.max(clip.y + 3, box.y - pad);
  299 | 				const right = Math.min(clip.x + clip.width - 3, box.x + box.width + pad);
  300 | 				const bottom = Math.min(clip.y + clip.height - 3, box.y + box.height + pad);
  301 | 				const ring = document.createElement('div');
  302 | 				ring.style.cssText = `position:absolute;box-sizing:border-box;left:${x}px;top:${y}px;width:${right - x}px;height:${bottom - y}px;border:2.5px solid ${colour};border-radius:9px;box-shadow:0 0 0 2px ${halo},inset 0 0 0 1px ${halo}`;
  303 | 				layer.append(ring);
  304 | 				if (number === false) continue;
  305 | 				const size = 22;
  306 | 				const centre = (x + right) / 2 - size / 2;
  307 | 				const spot = {
  308 | 					corner: [right - size / 2, y - size / 2],
  309 | 					label: name ? [name.x + 6, name.y - size / 2] : [x, y],
  310 | 					above: [centre, y - size / 2],
  311 | 					under: [centre, bottom + 3]
  312 | 				}[badge]!;
  313 | 				const dot = document.createElement('div');
  314 | 				dot.textContent = String(number);
  315 | 				const dotX = Math.min(Math.max(spot[0]!, clip.x + 3), clip.x + clip.width - size - 3);
  316 | 				const dotY = Math.min(Math.max(spot[1]!, clip.y + 3), clip.y + clip.height - size - 3);
  317 | 				dot.style.cssText = `position:absolute;left:${dotX}px;top:${dotY}px;width:${size}px;height:${size}px;border-radius:50%;background:${colour};color:#fff;font:700 13px/22px system-ui,sans-serif;text-align:center;box-shadow:0 0 0 2px ${halo}`;
  318 | 				layer.append(dot);
  319 | 			}
  320 | 			document.documentElement.append(layer);
  321 | 		},
  322 | 		{ rings, clip, dark: test.info().project.name === 'dark' }
  323 | 	);
  324 | 	const png = await page.screenshot({ clip, animations: 'disabled' });
  325 | 	await page.evaluate(() => document.querySelector('[data-docs-marks]')?.remove());
  326 | 	await mkdir(OUTPUT, { recursive: true });
  327 | 	await writeFile(join(OUTPUT, `${name}-${test.info().project.name}.webp`), await webp(page, png));
  328 | }
  329 | 
  330 | // The browser is the encoder, so the pictures need no other tool.
  331 | async function webp(page: Page, png: Buffer): Promise<Buffer> {
  332 | 	const encoder = await page.context().newPage();
  333 | 	try {
  334 | 		const data = await encoder.evaluate(async (source) => {
  335 | 			const image = await createImageBitmap(await (await fetch(source)).blob());
  336 | 			const sheet = document.createElement('canvas');
  337 | 			sheet.width = image.width;
  338 | 			sheet.height = image.height;
  339 | 			sheet.getContext('2d')!.drawImage(image, 0, 0);
  340 | 			return sheet.toDataURL('image/webp', 0.86);
  341 | 		}, `data:image/png;base64,${png.toString('base64')}`);
  342 | 		return Buffer.from(data.slice(data.indexOf(',') + 1), 'base64');
  343 | 	} finally {
  344 | 		await encoder.close();
  345 | 	}
  346 | }
  347 | 
```