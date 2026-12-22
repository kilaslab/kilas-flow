import { mkdir, writeFile } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import type { CDPSession, Page } from '@playwright/test';

export const OUT = join(dirname(fileURLToPath(import.meta.url)), 'output', process.env.FILM_THEME ?? 'dark');
const FRAMES = process.env.FILM_FRAMES ?? '/tmp/film-frames';

export const sleep = (ms: number) => new Promise<void>((done) => setTimeout(done, ms));

// The page's own clock, slowed on demand, plus a pointer (a headless browser
// draws none). Runs in the main world before the app's scripts.
export function pageKit(): void {
	const w = window as any;
	const perf = performance.now.bind(performance);
	const RealDate = Date;
	const epoch = RealDate.now() - perf();
	let rate = 1;
	let real0 = perf();
	let virt0 = real0;
	const now = () => virt0 + (perf() - real0) / rate;
	w.__filmRate = (next: number) => {
		virt0 = now();
		real0 = perf();
		rate = next;
	};
	performance.now = now;
	const st = window.setTimeout.bind(window);
	const si = window.setInterval.bind(window);
	const raf = window.requestAnimationFrame.bind(window);
	(window as any).setTimeout = (fn: any, ms = 0, ...a: any[]) => st(fn, Number(ms) * rate, ...a);
	(window as any).setInterval = (fn: any, ms = 0, ...a: any[]) => si(fn, Number(ms) * rate, ...a);
	window.requestAnimationFrame = (fn) => raf(() => fn(now()));
	class FilmDate extends RealDate {
		constructor(...args: any[]) {
			if (args.length === 0) super(epoch + now());
			else super(...(args as [any]));
		}
		static now() {
			return epoch + now();
		}
	}
	(window as any).Date = FilmDate;

	const ready = () => {
		const pointer = document.createElement('div');
		pointer.style.cssText = 'position:fixed;left:0;top:0;width:22px;height:22px;z-index:2147483647;pointer-events:none;display:none;will-change:transform';
		pointer.innerHTML =
			'<svg width="22" height="22" viewBox="0 0 22 22"><path d="M3 2 L3 17.2 L7.1 13.4 L9.8 19.6 L12.6 18.4 L9.9 12.3 L15.4 12.1 Z" fill="#111" stroke="#fff" stroke-width="1.4" stroke-linejoin="round"/></svg>';
		document.documentElement.append(pointer);
		window.addEventListener(
			'mousemove',
			(event) => {
				if (w.__filmPointerOff) return;
				pointer.style.display = 'block';
				pointer.style.transform = `translate(${event.clientX - 3}px, ${event.clientY - 2}px)`;
				if (pointer.parentNode !== document.documentElement || pointer.nextSibling) document.documentElement.append(pointer);
			},
			{ capture: true, passive: true }
		);
		document.documentElement.addEventListener('mouseleave', () => (pointer.style.display = 'none'));
	};
	if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', ready);
	else ready();
}

export async function settle(page: Page, ms = 900): Promise<void> {
	await page.evaluate(() => document.fonts.ready.then(() => undefined));
	await page.waitForTimeout(ms);
}

export async function still(page: Page, name: string): Promise<void> {
	await mkdir(OUT, { recursive: true });
	await settle(page);
	await page.screenshot({ path: join(OUT, `${name}.png`), timeout: 60_000 });
}

// The width in a JPEG's start-of-frame segment.
function jpegWidth(data: Buffer): number {
	for (let i = 2; i < data.length; ) {
		const marker = data[i + 1]!;
		if (marker >= 0xc0 && marker <= 0xc3) return data.readUInt16BE(i + 7);
		i += 2 + data.readUInt16BE(i + 2);
	}
	return 0;
}

// Records at 1/rate speed: the page's clock, its animations and the pointer
// all run `rate` times slower, and each frame is stamped with film time.
export class Recorder {
	private stamps: number[] = [];
	private start = 0;
	private running = false;
	private loop: Promise<void> = Promise.resolve();
	private marks: Record<string, number> = {};
	private at = { x: 600, y: 370 };
	constructor(
		private page: Page,
		private name: string,
		readonly rate: number
	) {}

	private async setRate(rate: number): Promise<void> {
		for (const frame of this.page.frames()) await frame.evaluate((r) => (window as any).__filmRate?.(r), rate).catch(() => undefined);
	}

	async begin(from: { x: number; y: number }): Promise<void> {
		const dir = join(FRAMES, this.name);
		await mkdir(dir, { recursive: true });
		await mkdir(OUT, { recursive: true });
		this.at = from;
		await this.page.mouse.move(from.x, from.y);
		const cdp: CDPSession = await this.page.context().newCDPSession(this.page);
		await cdp.send('Animation.enable');
		await cdp.send('Animation.setPlaybackRate', { playbackRate: 1 / this.rate });
		await this.setRate(this.rate);
		// Device pixels, whatever this Chromium takes a clip's scale to mean.
		const view = this.page.viewportSize()!;
		const density = await this.page.evaluate(() => window.devicePixelRatio);
		let scale = 1;
		const shoot = () =>
			cdp.send('Page.captureScreenshot', { format: 'jpeg', quality: 96, optimizeForSpeed: true, clip: { x: 0, y: 0, width: view.width, height: view.height, scale } });
		let width = jpegWidth(Buffer.from((await shoot()).data, 'base64'));
		if (width < view.width * density) {
			scale = density;
			width = jpegWidth(Buffer.from((await shoot()).data, 'base64'));
		}
		console.log(`FILM ${this.name}: ${width} px wide (density ${density}, clip scale ${scale})`);
		if (width !== view.width * density) throw new Error(`recording is ${width} px wide, want ${view.width * density}`);
		this.start = Date.now();
		this.running = true;
		this.loop = (async () => {
			while (this.running) {
				const at = Date.now();
				const shot = await shoot();
				const index = String(this.stamps.length).padStart(5, '0');
				this.stamps.push((at - this.start) / this.rate / 1000);
				await writeFile(join(dir, `${index}.jpg`), Buffer.from(shot.data, 'base64'));
			}
			await cdp.send('Animation.setPlaybackRate', { playbackRate: 1 });
		})();
	}

	mark(name: string): void {
		this.marks[name] = (Date.now() - this.start) / this.rate / 1000;
	}

	// Film-time wait.
	async hold(seconds: number): Promise<void> {
		await sleep(seconds * 1000 * this.rate);
	}

	async glide(x: number, y: number, seconds: number): Promise<void> {
		const from = { ...this.at };
		const t0 = Date.now();
		const span = seconds * 1000 * this.rate;
		for (;;) {
			const u = Math.min(1, (Date.now() - t0) / span);
			const e = u * u * u * (u * (u * 6 - 15) + 10);
			await this.page.mouse.move(from.x + (x - from.x) * e, from.y + (y - from.y) * e);
			if (u >= 1) break;
			await sleep(Math.min(40, span / 60));
		}
		this.at = { x, y };
	}

	async type(text: string, perKey = 0.055): Promise<void> {
		let i = 0;
		for (const char of text) {
			await this.page.keyboard.type(char);
			i += 1;
			const wobble = 0.75 + 0.5 * Math.abs(Math.sin(i * 12.9898));
			await this.hold(perKey * wobble * (char === ' ' ? 1.5 : 1));
		}
	}

	async end(): Promise<void> {
		const total = (Date.now() - this.start) / this.rate / 1000;
		this.running = false;
		await this.loop;
		await this.setRate(1);
		const lines = this.stamps.map((t, i) => {
			const next = this.stamps[i + 1] ?? total;
			return `file '${String(i).padStart(5, '0')}.jpg'\nduration ${Math.max(0.0005, next - t).toFixed(5)}`;
		});
		await writeFile(join(FRAMES, this.name, 'list.txt'), `ffconcat version 1.0\n${lines.join('\n')}\n`);
		await writeFile(
			join(OUT, `${this.name}.json`),
			JSON.stringify({ rate: this.rate, seconds: total, frames: this.stamps.length, marks: this.marks }, null, 1)
		);
		console.log(`FILM ${this.name}: ${this.stamps.length} frames over ${total.toFixed(2)} film seconds (rate ${this.rate})`);
	}
}
