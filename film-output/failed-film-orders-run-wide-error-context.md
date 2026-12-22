# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: film.spec.ts >> orders run, wide
- Location: film/film.spec.ts:459:1

# Error details

```
Error: expect(locator).toHaveAttribute(expected) failed

Locator: locator('[data-testid="workflow-canvas"]').locator('.svelte-flow__node[data-id="log"]').locator('[data-run-status]')
Expected: "succeeded"
Timeout: 120000ms
Error: element(s) not found

Call log:
  - Expect "toHaveAttribute" locator('[data-testid="workflow-canvas"]').locator('.svelte-flow__node[data-id="log"]').locator('[data-run-status]') with timeout 120000ms
  - waiting for locator('[data-testid="workflow-canvas"]').locator('.svelte-flow__node[data-id="log"]').locator('[data-run-status]')

```

```yaml
- complementary:
  - link "KilasFlow":
    - /url: /app/workflows
  - button "Collapse sidebar" [expanded]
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
  - 'button "Theme: Dark"': Theme Dark
  - combobox "Language": English
- main:
  - region "Workflow editor":
    - link "All workflows":
      - /url: /app/workflows
    - 'button "Rename workflow: Morning orders"': Morning orders
    - button "Export as n8n JSON"
    - button "Add step"
    - button "Undo" [disabled]
    - button "Redo" [disabled]
    - button "Tidy up"
    - button "Save" [disabled]
    - button "Test run"
    - button "Execute"
    - navigation "Workflow views":
      - link "Editor":
        - /url: /app/workflows/wf_01a29b17-5055-7220-a8cc-8d37d2711637
      - link "Executions":
        - /url: /app/workflows/wf_01a29b17-5055-7220-a8cc-8d37d2711637/executions
    - button "Workflow settings"
    - button "History"
    - button "Keyboard shortcuts"
    - text: Inactive
    - switch "Workflow active"
    - text: All changes saved
    - alert:
      - text: "Run failed: execute node \"Big order?\": condition left value \"={{ $json.total }}\" is not a number"
      - link "View execution":
        - /url: /executions/exec_01a29b17-67fb-7efd-b219-f1815d419d83
    - paragraph
    - application:
      - img
      - img:
        - group "Every morning main to Fetch new orders main"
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
      - text: 1 item 6 items 6 items
      - group "Every morning":
        - img "Succeeded, 1 item": "1"
        - paragraph: Every morning
        - button "Every morning output main"
      - group "Fetch new orders":
        - img "Succeeded, 6 items": "6"
        - paragraph: Fetch new orders
        - paragraph: GET http://api.kopikilas.example/orders
        - button "Fetch new orders input main"
        - button "Fetch new orders output main"
      - group "Add tax":
        - img "Succeeded, 6 items": "6"
        - paragraph: Add tax
        - button "Add tax input main"
        - button "Add tax output main"
      - group "Big order?":
        - img "Failed"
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
- region "Notifications alt+T"
```

```
Error: cdpSession.send: Target page, context or browser has been closed
```

# Test source

```ts
  13  | // draws none). Runs in the main world before the app's scripts.
  14  | export function pageKit(): void {
  15  | 	const w = window as any;
  16  | 	const perf = performance.now.bind(performance);
  17  | 	const RealDate = Date;
  18  | 	const epoch = RealDate.now() - perf();
  19  | 	let rate = 1;
  20  | 	let real0 = perf();
  21  | 	let virt0 = real0;
  22  | 	const now = () => virt0 + (perf() - real0) / rate;
  23  | 	w.__filmRate = (next: number) => {
  24  | 		virt0 = now();
  25  | 		real0 = perf();
  26  | 		rate = next;
  27  | 	};
  28  | 	performance.now = now;
  29  | 	const st = window.setTimeout.bind(window);
  30  | 	const si = window.setInterval.bind(window);
  31  | 	const raf = window.requestAnimationFrame.bind(window);
  32  | 	(window as any).setTimeout = (fn: any, ms = 0, ...a: any[]) => st(fn, Number(ms) * rate, ...a);
  33  | 	(window as any).setInterval = (fn: any, ms = 0, ...a: any[]) => si(fn, Number(ms) * rate, ...a);
  34  | 	window.requestAnimationFrame = (fn) => raf(() => fn(now()));
  35  | 	class FilmDate extends RealDate {
  36  | 		constructor(...args: any[]) {
  37  | 			if (args.length === 0) super(epoch + now());
  38  | 			else super(...(args as [any]));
  39  | 		}
  40  | 		static now() {
  41  | 			return epoch + now();
  42  | 		}
  43  | 	}
  44  | 	(window as any).Date = FilmDate;
  45  | 
  46  | 	const ready = () => {
  47  | 		const pointer = document.createElement('div');
  48  | 		pointer.style.cssText = 'position:fixed;left:0;top:0;width:22px;height:22px;z-index:2147483647;pointer-events:none;display:none;will-change:transform';
  49  | 		pointer.innerHTML =
  50  | 			'<svg width="22" height="22" viewBox="0 0 22 22"><path d="M3 2 L3 17.2 L7.1 13.4 L9.8 19.6 L12.6 18.4 L9.9 12.3 L15.4 12.1 Z" fill="#111" stroke="#fff" stroke-width="1.4" stroke-linejoin="round"/></svg>';
  51  | 		document.documentElement.append(pointer);
  52  | 		window.addEventListener(
  53  | 			'mousemove',
  54  | 			(event) => {
  55  | 				if (w.__filmPointerOff) return;
  56  | 				pointer.style.display = 'block';
  57  | 				pointer.style.transform = `translate(${event.clientX - 3}px, ${event.clientY - 2}px)`;
  58  | 				if (pointer.parentNode !== document.documentElement || pointer.nextSibling) document.documentElement.append(pointer);
  59  | 			},
  60  | 			{ capture: true, passive: true }
  61  | 		);
  62  | 		document.documentElement.addEventListener('mouseleave', () => (pointer.style.display = 'none'));
  63  | 	};
  64  | 	if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', ready);
  65  | 	else ready();
  66  | }
  67  | 
  68  | export async function settle(page: Page, ms = 900): Promise<void> {
  69  | 	await page.evaluate(() => document.fonts.ready.then(() => undefined));
  70  | 	await page.waitForTimeout(ms);
  71  | }
  72  | 
  73  | export async function still(page: Page, name: string): Promise<void> {
  74  | 	await mkdir(OUT, { recursive: true });
  75  | 	await settle(page);
  76  | 	await page.screenshot({ path: join(OUT, `${name}.png`), timeout: 60_000 });
  77  | }
  78  | 
  79  | // Records at 1/rate speed: the page's clock, its animations and the pointer
  80  | // all run `rate` times slower, and each frame is stamped with film time.
  81  | export class Recorder {
  82  | 	private stamps: number[] = [];
  83  | 	private start = 0;
  84  | 	private running = false;
  85  | 	private loop: Promise<void> = Promise.resolve();
  86  | 	private marks: Record<string, number> = {};
  87  | 	private at = { x: 720, y: 450 };
  88  | 	constructor(
  89  | 		private page: Page,
  90  | 		private name: string,
  91  | 		readonly rate: number
  92  | 	) {}
  93  | 
  94  | 	private async setRate(rate: number): Promise<void> {
  95  | 		for (const frame of this.page.frames()) await frame.evaluate((r) => (window as any).__filmRate?.(r), rate).catch(() => undefined);
  96  | 	}
  97  | 
  98  | 	async begin(from: { x: number; y: number }): Promise<void> {
  99  | 		const dir = join(FRAMES, this.name);
  100 | 		await mkdir(dir, { recursive: true });
  101 | 		await mkdir(OUT, { recursive: true });
  102 | 		this.at = from;
  103 | 		await this.page.mouse.move(from.x, from.y);
  104 | 		const cdp: CDPSession = await this.page.context().newCDPSession(this.page);
  105 | 		await cdp.send('Animation.enable');
  106 | 		await cdp.send('Animation.setPlaybackRate', { playbackRate: 1 / this.rate });
  107 | 		await this.setRate(this.rate);
  108 | 		this.start = Date.now();
  109 | 		this.running = true;
  110 | 		this.loop = (async () => {
  111 | 			while (this.running) {
  112 | 				const at = Date.now();
> 113 | 				const shot = await cdp.send('Page.captureScreenshot', { format: 'jpeg', quality: 96, optimizeForSpeed: true });
      |                            ^ Error: cdpSession.send: Target page, context or browser has been closed
  114 | 				const index = String(this.stamps.length).padStart(5, '0');
  115 | 				this.stamps.push((at - this.start) / this.rate / 1000);
  116 | 				await writeFile(join(dir, `${index}.jpg`), Buffer.from(shot.data, 'base64'));
  117 | 			}
  118 | 			await cdp.send('Animation.setPlaybackRate', { playbackRate: 1 });
  119 | 		})();
  120 | 	}
  121 | 
  122 | 	mark(name: string): void {
  123 | 		this.marks[name] = (Date.now() - this.start) / this.rate / 1000;
  124 | 	}
  125 | 
  126 | 	// Film-time wait.
  127 | 	async hold(seconds: number): Promise<void> {
  128 | 		await sleep(seconds * 1000 * this.rate);
  129 | 	}
  130 | 
  131 | 	async glide(x: number, y: number, seconds: number): Promise<void> {
  132 | 		const from = { ...this.at };
  133 | 		const t0 = Date.now();
  134 | 		const span = seconds * 1000 * this.rate;
  135 | 		for (;;) {
  136 | 			const u = Math.min(1, (Date.now() - t0) / span);
  137 | 			const e = u * u * u * (u * (u * 6 - 15) + 10);
  138 | 			await this.page.mouse.move(from.x + (x - from.x) * e, from.y + (y - from.y) * e);
  139 | 			if (u >= 1) break;
  140 | 			await sleep(Math.min(40, span / 60));
  141 | 		}
  142 | 		this.at = { x, y };
  143 | 	}
  144 | 
  145 | 	async type(text: string, perKey = 0.055): Promise<void> {
  146 | 		let i = 0;
  147 | 		for (const char of text) {
  148 | 			await this.page.keyboard.type(char);
  149 | 			i += 1;
  150 | 			const wobble = 0.75 + 0.5 * Math.abs(Math.sin(i * 12.9898));
  151 | 			await this.hold(perKey * wobble * (char === ' ' ? 1.5 : 1));
  152 | 		}
  153 | 	}
  154 | 
  155 | 	async end(): Promise<void> {
  156 | 		const total = (Date.now() - this.start) / this.rate / 1000;
  157 | 		this.running = false;
  158 | 		await this.loop;
  159 | 		await this.setRate(1);
  160 | 		const lines = this.stamps.map((t, i) => {
  161 | 			const next = this.stamps[i + 1] ?? total;
  162 | 			return `file '${String(i).padStart(5, '0')}.jpg'\nduration ${Math.max(0.0005, next - t).toFixed(5)}`;
  163 | 		});
  164 | 		await writeFile(join(FRAMES, this.name, 'list.txt'), `ffconcat version 1.0\n${lines.join('\n')}\n`);
  165 | 		await writeFile(
  166 | 			join(OUT, `${this.name}.json`),
  167 | 			JSON.stringify({ rate: this.rate, seconds: total, frames: this.stamps.length, marks: this.marks }, null, 1)
  168 | 		);
  169 | 		console.log(`FILM ${this.name}: ${this.stamps.length} frames over ${total.toFixed(2)} film seconds (rate ${this.rate})`);
  170 | 	}
  171 | }
  172 | 
```