# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: agents.spec.ts >> human review
- Location: docs-pictures/agents.spec.ts:117:1

# Error details

```
Test timeout of 60000ms exceeded.
```

```
Error: page.addStyleTag: Test timeout of 60000ms exceeded.
```

# Page snapshot

```yaml
- generic [ref=f1e2]:
  - generic [ref=f1e3]:
    - button "Skip to content" [ref=f1e4]
    - generic [ref=f1e5]:
      - complementary [ref=f1e6]:
        - generic [ref=f1e7]:
          - link "KilasFlow" [ref=f1e8] [cursor=pointer]:
            - /url: /app/workflows
            - generic [aria-hidden] [ref=f1e9]: K
          - button "Collapse sidebar" [expanded] [ref=f1e11]
        - navigation "Workspace navigation" [ref=f1e14]:
          - link "Overview" [ref=f1e15] [cursor=pointer]:
            - /url: /overview
          - link "Workflows" [ref=f1e17] [cursor=pointer]:
            - /url: /app/workflows
          - link "Executions" [ref=f1e19] [cursor=pointer]:
            - /url: /executions
          - link "Schedules" [ref=f1e21] [cursor=pointer]:
            - /url: /schedules
          - link "Credentials" [ref=f1e23] [cursor=pointer]:
            - /url: /credentials
          - link "Data tables" [ref=f1e25] [cursor=pointer]:
            - /url: /datastores
          - link "API" [ref=f1e27] [cursor=pointer]:
            - /url: /apis
          - link "Settings" [ref=f1e29] [cursor=pointer]:
            - /url: /settings
        - generic [ref=f1e31]:
          - button "Help" [ref=f1e32]
          - 'button "Theme: Light" [ref=f1e34]':
            - generic [ref=f1e36]: Theme
            - generic [ref=f1e37]: Light
          - combobox "Language" [ref=f1e38]:
            - generic "English" [ref=f1e39]
      - generic [ref=f1e40]:
        - navigation "Breadcrumb" [ref=f1e42]:
          - list [ref=f1e43]:
            - listitem [ref=f1e44]: Executions
            - listitem [aria-hidden] [ref=f1e45]: /
            - listitem "Shop assistant" [ref=f1e46]
        - main [ref=f1e47]:
          - generic [ref=f1e48]:
            - link "All executions" [ref=f1e50] [cursor=pointer]:
              - /url: /executions
            - generic [ref=f1e52]:
              - generic [ref=f1e53]:
                - generic [ref=f1e54]:
                  - heading "Shop assistant" [level=1] [ref=f1e55]
                  - generic [ref=f1e56]:
                    - generic [ref=f1e57]: Waiting
                    - generic [ref=f1e60]:
                      - generic [ref=f1e61]:
                        - term [ref=f1e62]: Started
                        - definition [ref=f1e63]: Jan 1, 12:55:47 PM
                      - generic [ref=f1e64]:
                        - term [ref=f1e65]: Duration
                        - definition [ref=f1e66]: —
                      - generic [ref=f1e67]:
                        - term [ref=f1e68]: Trigger
                        - definition [ref=f1e69]: Manual
                    - link "Open workflow" [ref=f1e70] [cursor=pointer]:
                      - /url: /app/workflows/wf_01a2cfd1-8b91-768e-bee9-45223637c36b
                    - button "exec_01a2cfd1-9214-7947-a493-88895ebca749" [ref=f1e71]
                - button "Stop" [ref=f1e75]
              - generic [ref=f1e76]:
                - heading "Waiting for a decision" [level=2] [ref=f1e77]
                - paragraph [ref=f1e78]: "The agent wants to use refund_order: {\"amount\":420000,\"order\":\"KK2041\"}"
                - paragraph [ref=f1e79]: Nothing goes on until somebody answers. The page can be answered once.
                - generic [ref=f1e80]:
                  - link "Review" [active] [ref=f1e81] [cursor=pointer]:
                    - /url: /form-waiting/JnwvdHNgJaCn1tkIduNXyg
                  - button "Stop waiting run" [ref=f1e82]
              - generic [ref=f1e84]:
                - generic [ref=f1e85]:
                  - generic [ref=f1e87]:
                    - application [ref=f1e88]:
                      - generic [ref=f1e90]:
                        - generic:
                          - generic:
                            - img:
                              - group "Manual Trigger main to AI Agent main, 1 item" [ref=f1e91]
                            - img:
                              - group "OpenAI Chat Model model to AI Agent model, 1 item" [ref=f1e94]
                            - img:
                              - group "Human Review tool to AI Agent tools, 1 item" [ref=f1e97]
                            - img:
                              - group "Refund order tool to Human Review tools, 1 item" [ref=f1e100]
                          - generic:
                            - generic [ref=f1e103]: 1 item
                            - generic [ref=f1e104]: 1 item
                            - generic [ref=f1e105]: 1 item
                            - generic [ref=f1e106]: 1 item
                          - generic:
                            - 'group "Manual Trigger: Succeeded, 1 item" [ref=f1e107] [cursor=pointer]':
                              - generic [ref=f1e108]:
                                - img "Succeeded, 1 item" [ref=f1e112]:
                                  - generic [ref=f1e114]: "1"
                                - generic:
                                  - paragraph: Manual Trigger
                                - button "Manual Trigger output main"
                            - 'group "AI Agent: Waiting" [ref=f1e115] [cursor=pointer]':
                              - generic [ref=f1e116]:
                                - generic [ref=f1e117]: AI Agent
                                - img "Waiting" [ref=f1e121]
                                - button "AI Agent input main"
                                - button "AI Agent output main"
                                - button "AI Agent model attachment"
                                - generic "Chat Model"
                                - button "AI Agent memory attachment"
                                - generic "Memory"
                                - button "AI Agent tools attachment"
                                - generic "Tools"
                                - button "AI Agent outputParser attachment"
                                - generic "Output Parser"
                            - 'group "OpenAI Chat Model: Succeeded, 1 item" [ref=f1e123] [cursor=pointer]':
                              - generic [ref=f1e124]:
                                - img "Succeeded, 1 item" [ref=f1e129]:
                                  - generic [ref=f1e131]: "1"
                                - generic:
                                  - paragraph: OpenAI Chat Model
                                - button "OpenAI Chat Model provides model"
                            - 'group "Human Review: Succeeded, 1 item" [ref=f1e132] [cursor=pointer]':
                              - generic [ref=f1e133]:
                                - generic [ref=f1e134]: Human Review
                                - img "Succeeded, 1 item" [ref=f1e138]:
                                  - generic [ref=f1e140]: "1"
                                - button "Human Review tools attachment"
                                - generic "Tools"
                                - button "Human Review provides tool"
                            - 'group "Refund order: Succeeded, 1 item" [ref=f1e141] [cursor=pointer]':
                              - generic [ref=f1e142]:
                                - img "Succeeded, 1 item" [ref=f1e146]:
                                  - generic [ref=f1e148]: "1"
                                - generic:
                                  - paragraph: Refund order
                                  - paragraph: GET ƒx
                                - button "Refund order provides tool"
                      - generic "Control Panel" [ref=f1e150]:
                        - button "Zoom In" [ref=f1e151] [cursor=pointer]
                        - button "Zoom Out" [disabled]
                        - button "Fit View" [ref=f1e154] [cursor=pointer]
                    - paragraph: Read-only replay
                  - region "AI logs" [ref=f1e157]:
                    - 'button "AI logs Calls: 2" [expanded] [ref=f1e158]':
                      - generic [ref=f1e160]: AI logs
                      - generic [ref=f1e161]: "Calls: 2"
                    - generic [ref=f1e163]:
                      - tree "Model and tool calls of AI Agent" [ref=f1e165]:
                        - 'treeitem "Model call: gpt-5-mini Step 1 2 ms Completed" [expanded] [level=1] [selected] [ref=f1e166]':
                          - generic [ref=f1e170]: "Model call:"
                          - generic "gpt-5-mini" [ref=f1e171]
                          - generic [ref=f1e172]: Step 1
                          - generic [ref=f1e173]:
                            - generic [ref=f1e174]: 2 ms
                            - generic [ref=f1e176]: Completed
                        - 'treeitem "Tool call: refund_order Waiting" [level=2] [ref=f1e177]':
                          - generic [ref=f1e180]: "Tool call:"
                          - generic "refund_order" [ref=f1e181]
                          - generic [ref=f1e182]: Waiting
                      - region "Details of gpt-5-mini" [ref=f1e185]:
                        - generic [ref=f1e186]:
                          - generic [ref=f1e187]:
                            - heading "gpt-5-mini" [level=2] [ref=f1e188]
                            - generic [ref=f1e189]:
                              - generic [ref=f1e190]:
                                - term [ref=f1e191]: Duration
                                - definition [ref=f1e192]: 2 ms
                              - generic [ref=f1e193]:
                                - term [ref=f1e194]: Tokens
                                - definition [ref=f1e195]: 253 (212 in, 41 out)
                              - generic [ref=f1e196]:
                                - term [ref=f1e197]: Finish reason
                                - definition [ref=f1e198]: tool_calls
                              - generic [ref=f1e199]:
                                - term [ref=f1e200]: Started
                                - definition [ref=f1e201]: Jan 1, 12:55:47 PM · Item 1
                          - generic [ref=f1e202]:
                            - heading "Messages" [level=3] [ref=f1e203]
                            - generic [ref=f1e204]:
                              - paragraph [ref=f1e205]: System
                              - generic [ref=f1e206]: You answer questions for a small coffee roaster. Check the stock before you promise anything.
                            - generic [ref=f1e208]:
                              - paragraph [ref=f1e209]: User
                              - generic [ref=f1e210]: The bag from order KK2041 arrived torn. I want my money back.
                          - generic [ref=f1e212]:
                            - heading "Response" [level=3] [ref=f1e213]
                            - generic [ref=f1e214]:
                              - paragraph [ref=f1e215]: Assistant
                              - generic [ref=f1e217]:
                                - paragraph [ref=f1e218]: Asked for tools
                                - list [ref=f1e219]:
                                  - listitem [ref=f1e220]:
                                    - paragraph [ref=f1e221]: refund_order
                                    - generic [ref=f1e222]: "{ \"amount\": 420000, \"order\": \"KK2041\" }"
                - complementary "Node data" [ref=f1e224]:
                  - separator "Resize panel" [ref=f1e225]
                  - paragraph [ref=f1e226]: Select a node on the canvas to inspect the data it received and produced.
  - region "Notifications alt+T"
```

# Test source

```ts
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
  255 | 				const box = await one.first().boundingBox();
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
> 266 | 	await page.addStyleTag({ content: '[data-sonner-toaster],.svelte-flow__attribution{display:none!important}' });
      |             ^ Error: page.addStyleTag: Test timeout of 60000ms exceeded.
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