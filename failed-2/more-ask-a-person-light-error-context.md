# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: more.spec.ts >> ask a person
- Location: docs-pictures/more.spec.ts:97:1

# Error details

```
TimeoutError: locator.boundingBox: Timeout 10000ms exceeded.
Call log:
  - waiting for getByTestId('waiting-question').first()

```

# Page snapshot

```yaml
- generic [ref=f1e2]:
  - generic [ref=f1e3]:
    - button "Skip to content" [ref=f1e4]
    - generic [ref=f1e6]:
      - generic [ref=f1e7]:
        - button "Open workspace navigation" [ref=f1e8]
        - navigation "Breadcrumb" [ref=f1e9]:
          - list [ref=f1e10]:
            - listitem [ref=f1e11]: Executions
            - listitem [aria-hidden] [ref=f1e12]: /
            - listitem "Approve large orders" [ref=f1e13]
      - main [ref=f1e14]:
        - generic [ref=f1e15]:
          - link "All executions" [ref=f1e17] [cursor=pointer]:
            - /url: /executions
          - generic [ref=f1e19]:
            - generic [ref=f1e20]:
              - generic [ref=f1e21]:
                - heading "Approve large orders" [level=1] [ref=f1e22]
                - generic [ref=f1e23]:
                  - generic [ref=f1e24]: Waiting
                  - generic [ref=f1e27]:
                    - generic [ref=f1e28]:
                      - term [ref=f1e29]: Started
                      - definition [ref=f1e30]: Jan 1, 01:09:44 PM
                    - generic [ref=f1e31]:
                      - term [ref=f1e32]: Duration
                      - definition [ref=f1e33]: —
                    - generic [ref=f1e34]:
                      - term [ref=f1e35]: Trigger
                      - definition [ref=f1e36]: Manual
                  - link "Open workflow" [ref=f1e37] [cursor=pointer]:
                    - /url: /app/workflows/wf_01a2cfde-56f1-7f1d-822f-148be75ad6e9
                  - button "exec_01a2cfde-56f5-7871-90ab-0b5c52405ca2" [ref=f1e38]
              - button "Stop" [ref=f1e42]
            - generic [ref=f1e43]:
              - heading "Waiting — resumes on its own" [level=2] [ref=f1e44]
              - paragraph [ref=f1e45]: "This is a webhook wait, not an approval: it resumes when a call reaches its resume URL. There is no decision to record. Stopping it cancels the wait."
              - button "Stop waiting run" [ref=f1e46]
            - generic [ref=f1e48]:
              - generic [ref=f1e51]:
                - application [ref=f1e52]:
                  - generic [ref=f1e54]:
                    - generic:
                      - generic:
                        - img:
                          - group "Manual Trigger main to Ask the manager main, 1 item"
                      - generic: 1 item
                      - generic:
                        - 'group "Manual Trigger: Succeeded, 1 item" [ref=f1e56] [cursor=pointer]':
                          - generic [ref=f1e57]:
                            - img "Succeeded, 1 item" [ref=f1e61]:
                              - generic [ref=f1e63]: "1"
                            - generic:
                              - paragraph: Manual Trigger
                            - button "Manual Trigger output main"
                        - 'group "Ask the manager: Waiting" [ref=f1e64] [cursor=pointer]':
                          - generic [ref=f1e65]:
                            - img "Waiting" [ref=f1e69]
                            - generic:
                              - paragraph: Ask the manager
                              - paragraph: form
                            - button "Ask the manager input main"
                            - button "Ask the manager output main"
                  - link "Svelte Flow attribution" [ref=f1e72] [cursor=pointer]:
                    - /url: https://svelteflow.dev/?utm_source=attribution
                    - text: Svelte Flow
                  - generic "Control Panel" [ref=f1e74]:
                    - button "Zoom In" [ref=f1e75] [cursor=pointer]
                    - button "Zoom Out" [ref=f1e78] [cursor=pointer]
                    - button "Fit View" [ref=f1e81] [cursor=pointer]
                - paragraph: Read-only replay
              - complementary "Node data" [ref=f1e84]:
                - separator "Resize panel" [ref=f1e85]
                - paragraph [ref=f1e86]: Select a node on the canvas to inspect the data it received and produced.
  - region "Notifications alt+T"
```

# Test source

```ts
  182 | /**
  183 |  * A panel or a dialog down to its last setting, so without the empty space and
  184 |  * the node's description below it. `until` ends it earlier, after that element.
  185 |  * `most` ends it between two lines, when it is longer than that many pixels.
  186 |  */
  187 | export async function snug(target: Locator, { until, most }: { until?: Locator; most?: number } = {}): Promise<Box> {
  188 | 	await still(target.page());
  189 | 	const box = await boxOf(target);
  190 | 	if (until) {
  191 | 		const end = await boxOf(until);
  192 | 		return { ...box, height: Math.min(box.height, end.y + end.height + 12 - box.y) };
  193 | 	}
  194 | 	const height = await target.first().evaluate((root, most) => {
  195 | 		const top = root.getBoundingClientRect().top;
  196 | 		const about = root.querySelector('[data-testid="panel-about"]');
  197 | 		const end = about ? about.getBoundingClientRect().top - top - 2 : Infinity;
  198 | 		const lines = [...root.querySelectorAll('*')]
  199 | 			.filter((one) => (!one.children.length && one.textContent?.trim()) || one.matches('input, textarea, button, svg'))
  200 | 			.map((one) => one.getBoundingClientRect())
  201 | 			.filter((one) => one.width && one.height)
  202 | 			.map((one) => ({ top: one.top - top, bottom: one.bottom - top }));
  203 | 		const whole = Math.min(end, Math.max(...lines.map((one) => one.bottom)) + 14);
  204 | 		if (!most || whole <= most) return whole;
  205 | 		const gaps = lines.map((one) => one.bottom + 6).filter((at) => at <= most && !lines.some((one) => one.top < at + 4 && one.bottom > at - 4));
  206 | 		return gaps.length ? Math.max(...gaps) : most;
  207 | 	}, most);
  208 | 	return { ...box, height: Math.min(box.height, height) };
  209 | }
  210 | 
  211 | // What a run cannot make the same twice, so a picture changes only when the
  212 | // editor does: the random part of a webhook's address, and the shop's port.
  213 | const SHOP = 'https://api.kopikilas.example';
  214 | const ROUTE = '9f2c1ae0b41d6c8e5a7f30b2d4e19c86';
  215 | 
  216 | export const test = base.extend<{ shop: Shop; serverOptions: E2EServerOptions; app: App }>({
  217 | 	serverOptions: [{}, { option: true }],
  218 | 	shop: async ({}, use) => {
  219 | 		const { shop, close } = await startShop();
  220 | 		await use(shop);
  221 | 		await close();
  222 | 	},
  223 | 	app: async ({ page, shop, serverOptions }, use, testInfo) => {
  224 | 		const server = await startServer({ stubEndpoint: `127.0.0.1:${shop.port}`, allowedOrigin: APP, pickPort: async () => PORT, ...serverOptions });
  225 | 		const theme = testInfo.project.name;
  226 | 		await page.addInitScript((value) => {
  227 | 			localStorage.setItem('kilasflow.theme', value);
  228 | 			localStorage.setItem('kilasflow.embed-theme', value);
  229 | 		}, theme);
  230 | 		await page.route(/\/api\/v1\/(workflows|endpoints|executions)/, async (route) => {
  231 | 			const request = route.request();
  232 | 			if ((request.headers().accept ?? '').includes('event-stream')) return route.fallback();
  233 | 			const response = await route.fetch({ postData: request.postData()?.replaceAll(SHOP, shop.url) });
  234 | 			const body = (await response.text()).replace(/\/webhook\/[0-9a-f]{32}/g, `/webhook/${ROUTE}`).replaceAll(shop.url, SHOP);
  235 | 			await route.fulfill({ response, body });
  236 | 		});
  237 | 		const app = new App(server, page);
  238 | 		if (serverOptions.signIn === 'auto' && !testInfo.tags.includes('@new-server')) {
  239 | 			await app.api('POST', '/setup/owner', { email: 'you@example.com', password: 'correct horse battery' });
  240 | 		}
  241 | 		await use(app);
  242 | 		await server.close();
  243 | 	}
  244 | });
  245 | 
  246 | // ---------- The camera ----------
  247 | 
  248 | type Box = { x: number; y: number; width: number; height: number };
  249 | /** What to point at. With more than one, each gets a number, in order. */
  250 | export type Mark = Locator | { at: Locator | Locator[]; pad?: number; badge?: 'corner' | 'label' | 'above' | 'under'; number?: number | false };
  251 | export interface Shot {
  252 | 	/** What the picture shows: the area around these, or a box. All of the window without it. */
  253 | 	of?: Locator | Locator[] | Box;
  254 | 	/** Room around `of`. */
  255 | 	pad?: number | { top?: number; right?: number; bottom?: number; left?: number };
  256 | 	marks?: Mark[];
  257 | 	/** Wait this long first, for a transition no locator can tell. */
  258 | 	settle?: number;
  259 | }
  260 | 
  261 | // Where the words of a field's name end, so its number covers none of them.
  262 | const nameEnd = (target: Locator) =>
  263 | 	target.first().evaluate((one) => {
  264 | 		const name = one.matches('[data-field]') ? one.querySelector('label, [id^="property-label-"]') : null;
  265 | 		if (!name) return null;
  266 | 		const words = document.createRange();
  267 | 		words.selectNodeContents(name);
  268 | 		const { right, top, height } = words.getBoundingClientRect();
  269 | 		return { x: right, y: top + height / 2 };
  270 | 	});
  271 | const isBox = (value: unknown): value is Box => typeof (value as Box)?.width === 'number';
  272 | const unite = (boxes: Box[]): Box => {
  273 | 	const x = Math.min(...boxes.map((box) => box.x));
  274 | 	const y = Math.min(...boxes.map((box) => box.y));
  275 | 	return { x, y, width: Math.max(...boxes.map((box) => box.x + box.width)) - x, height: Math.max(...boxes.map((box) => box.y + box.height)) - y };
  276 | };
  277 | async function boxOf(target: Locator | Locator[]): Promise<Box> {
  278 | 	const all = Array.isArray(target) ? target : [target];
  279 | 	return unite(
  280 | 		await Promise.all(
  281 | 			all.map(async (one) => {
> 282 | 				const box = await one.first().boundingBox();
      |                                   ^ TimeoutError: locator.boundingBox: Timeout 10000ms exceeded.
  283 | 				if (!box) throw new Error(`nothing on screen for ${one}`);
  284 | 				return box;
  285 | 			})
  286 | 		)
  287 | 	);
  288 | }
  289 | 
  290 | /** Takes one picture, in the theme of the running project. */
  291 | export async function shoot(page: Page, name: string, { of, pad = 16, marks = [], settle = 400 }: Shot = {}): Promise<void> {
  292 | 	await page.evaluate(() => document.fonts.ready.then(() => undefined));
  293 | 	await page.evaluate(() => {
  294 | 		for (const one of document.querySelectorAll<HTMLElement>('[data-sonner-toaster],.svelte-flow__attribution')) one.style.display = 'none';
  295 | 	});
  296 | 	await still(page, settle);
  297 | 	const view = page.viewportSize()!;
  298 | 	const room = typeof pad === 'number' ? { top: pad, right: pad, bottom: pad, left: pad } : { top: 16, right: 16, bottom: 16, left: 16, ...pad };
  299 | 	const around = of ? (isBox(of) ? of : await boxOf(of)) : { x: 0, y: 0, ...view };
  300 | 	const left = of ? Math.max(0, Math.floor(around.x - room.left)) : 0;
  301 | 	const top = of ? Math.max(0, Math.floor(around.y - room.top)) : 0;
  302 | 	const clip = {
  303 | 		x: left,
  304 | 		y: top,
  305 | 		width: Math.min(view.width, Math.ceil(around.x + around.width + (of ? room.right : 0))) - left,
  306 | 		height: Math.min(view.height, Math.ceil(around.y + around.height + (of ? room.bottom : 0))) - top
  307 | 	};
  308 | 	const rings = await Promise.all(
  309 | 		marks.map(async (mark, index) => {
  310 | 			const given = 'at' in mark ? mark : { at: mark };
  311 | 			const box = await boxOf(given.at);
  312 | 			const number = given.number === undefined ? (marks.length > 1 ? index + 1 : false) : given.number;
  313 | 			const name = Array.isArray(given.at) || given.badge ? null : await nameEnd(given.at);
  314 | 			return { box, pad: given.pad ?? 4, badge: given.badge ?? (name ? 'label' : 'corner'), name, number };
  315 | 		})
  316 | 	);
  317 | 	await page.evaluate(
  318 | 		({ rings, clip, dark }) => {
  319 | 			document.querySelector('[data-docs-marks]')?.remove();
  320 | 			const layer = document.createElement('div');
  321 | 			layer.dataset.docsMarks = '';
  322 | 			layer.style.cssText = 'position:fixed;inset:0;z-index:2147483647;pointer-events:none';
  323 | 			const colour = dark ? '#4c8dff' : '#1b62e0';
  324 | 			const halo = dark ? 'rgba(0,0,0,.55)' : 'rgba(255,255,255,.9)';
  325 | 			for (const { box, pad, badge, name, number } of rings) {
  326 | 				const x = Math.max(clip.x + 3, box.x - pad);
  327 | 				const y = Math.max(clip.y + 3, box.y - pad);
  328 | 				const right = Math.min(clip.x + clip.width - 3, box.x + box.width + pad);
  329 | 				const bottom = Math.min(clip.y + clip.height - 3, box.y + box.height + pad);
  330 | 				const ring = document.createElement('div');
  331 | 				ring.style.cssText = `position:absolute;box-sizing:border-box;left:${x}px;top:${y}px;width:${right - x}px;height:${bottom - y}px;border:2.5px solid ${colour};border-radius:9px;box-shadow:0 0 0 2px ${halo},inset 0 0 0 1px ${halo}`;
  332 | 				layer.append(ring);
  333 | 				if (number === false) continue;
  334 | 				const size = 22;
  335 | 				const centre = (x + right) / 2 - size / 2;
  336 | 				const spot = {
  337 | 					corner: [right - size / 2, y - size / 2],
  338 | 					label: name ? [name.x + 6, name.y - size / 2] : [x, y],
  339 | 					above: [centre, y - size / 2],
  340 | 					under: [centre, bottom + 3]
  341 | 				}[badge]!;
  342 | 				const dot = document.createElement('div');
  343 | 				dot.textContent = String(number);
  344 | 				const dotX = Math.min(Math.max(spot[0]!, clip.x + 3), clip.x + clip.width - size - 3);
  345 | 				const dotY = Math.min(Math.max(spot[1]!, clip.y + 3), clip.y + clip.height - size - 3);
  346 | 				dot.style.cssText = `position:absolute;left:${dotX}px;top:${dotY}px;width:${size}px;height:${size}px;border-radius:50%;background:${colour};color:#fff;font:700 13px/22px system-ui,sans-serif;text-align:center;box-shadow:0 0 0 2px ${halo}`;
  347 | 				layer.append(dot);
  348 | 			}
  349 | 			document.documentElement.append(layer);
  350 | 		},
  351 | 		{ rings, clip, dark: test.info().project.name === 'dark' }
  352 | 	);
  353 | 	const png = await page.screenshot({ clip, animations: 'disabled' });
  354 | 	await page.evaluate(() => document.querySelector('[data-docs-marks]')?.remove());
  355 | 	await mkdir(OUTPUT, { recursive: true });
  356 | 	await writeFile(join(OUTPUT, `${name}-${test.info().project.name}.webp`), await webp(page, png));
  357 | }
  358 | 
  359 | // The browser is the encoder, so the pictures need no other tool.
  360 | async function webp(page: Page, png: Buffer): Promise<Buffer> {
  361 | 	const encoder = await page.context().newPage();
  362 | 	try {
  363 | 		const data = await encoder.evaluate(async (source) => {
  364 | 			const image = await createImageBitmap(await (await fetch(source)).blob());
  365 | 			const sheet = document.createElement('canvas');
  366 | 			sheet.width = image.width;
  367 | 			sheet.height = image.height;
  368 | 			sheet.getContext('2d')!.drawImage(image, 0, 0);
  369 | 			return sheet.toDataURL('image/webp', 0.86);
  370 | 		}, `data:image/png;base64,${png.toString('base64')}`);
  371 | 		return Buffer.from(data.slice(data.indexOf(',') + 1), 'base64');
  372 | 	} finally {
  373 | 		await encoder.close();
  374 | 	}
  375 | }
  376 | 
```