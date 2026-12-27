import { mkdirSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { test as base, type Locator, type Page } from '@playwright/test';

import { startServer, type E2EServer } from '../helpers/server';
import { startStub, type StubServer } from '../helpers/stub';

export { expect } from '@playwright/test';

export const OUT = join(dirname(fileURLToPath(import.meta.url)), 'output');

// One server and one stub per worker. Seed what a test needs through
// helpers/seed.ts and fixtures/datastore.ts.
export const test = base.extend<object, { stub: StubServer; server: E2EServer }>({
	stub: [
		async ({}, use) => {
			const stub = await startStub();
			await use(stub);
			await stub.close();
		},
		{ scope: 'worker' }
	],
	server: [
		async ({ stub }, use) => {
			const server = await startServer({ stubEndpoint: `127.0.0.1:${stub.port}`, allowedOrigin: stub.origin });
			await use(server);
			await server.close();
		},
		{ scope: 'worker' }
	]
});

export interface Look {
	theme?: 'dark' | 'light';
	locale?: 'en' | 'id';
	width?: number;
	height?: number;
}

/** Sets theme, language and window size before the app starts, and records console errors, long tasks and layout shifts. */
export async function prepare(page: Page, look: Look = {}): Promise<string[]> {
	const errors: string[] = [];
	page.on('console', (message) => {
		if (message.type() === 'error' || message.type() === 'warning') errors.push(`${message.type()}: ${message.text().slice(0, 300)}`);
	});
	page.on('pageerror', (error) => errors.push(`pageerror: ${String(error).slice(0, 300)}`));
	if (look.width) await page.setViewportSize({ width: look.width, height: look.height ?? 900 });
	await page.addInitScript(
		({ theme, locale }) => {
			try {
				localStorage.setItem('kilasflow.theme', theme);
				localStorage.setItem('kilasflow.locale', locale);
			} catch {
				/* sandboxed frame */
			}
			const w = window as any;
			w.__perf = { long: [], shift: [], event: [] };
			const watch = (type: string, take: (entry: any) => void, extra = {}) => {
				try {
					new PerformanceObserver((list) => list.getEntries().forEach(take)).observe({ type, buffered: true, ...extra } as any);
				} catch {
					/* unsupported */
				}
			};
			watch('longtask', (e) => w.__perf.long.push({ at: Math.round(e.startTime), ms: Math.round(e.duration) }));
			watch('layout-shift', (e) =>
				w.__perf.shift.push({
					at: Math.round(e.startTime),
					value: +e.value.toFixed(4),
					input: e.hadRecentInput,
					who: (e.sources ?? []).slice(0, 3).map((s: any) => (s.node ? `${s.node.nodeName} ${(s.node.getAttribute?.('class') ?? '').slice(0, 60)} ${Math.round(s.previousRect.y)}->${Math.round(s.currentRect.y)}` : ''))
				})
			);
			watch('event', (e) => w.__perf.event.push({ type: e.name, at: Math.round(e.startTime), ms: Math.round(e.duration), target: e.target?.nodeName }), { durationThreshold: 40 });
		},
		{ theme: look.theme ?? 'dark', locale: look.locale ?? 'en' }
	);
	return errors;
}

/** Long tasks, layout shifts and slow input events since the last call. */
export function perf(page: Page): Promise<{ long: any[]; shift: any[]; event: any[] }> {
	return page.evaluate(() => {
		const w = window as any;
		const now = w.__perf ?? { long: [], shift: [], event: [] };
		w.__perf = { long: [], shift: [], event: [] };
		return now;
	});
}

/** Frame times while `action` runs, from requestAnimationFrame: count, worst and how many took over 34 ms. */
export async function frames(page: Page, action: () => Promise<unknown>): Promise<{ count: number; worst: number; over34: number; over100: number; ms: number }> {
	await page.evaluate(() => {
		const w = window as any;
		w.__frames = [];
		w.__framesOn = true;
		let last = performance.now();
		const tick = (now: number) => {
			w.__frames.push(now - last);
			last = now;
			if (w.__framesOn) requestAnimationFrame(tick);
		};
		requestAnimationFrame(tick);
	});
	await action();
	return page.evaluate(() => {
		const w = window as any;
		w.__framesOn = false;
		const f = w.__frames.slice(1) as number[];
		return { count: f.length, worst: Math.round(Math.max(0, ...f)), over34: f.filter((x) => x > 34).length, over100: f.filter((x) => x > 100).length, ms: Math.round(f.reduce((a, b) => a + b, 0)) };
	});
}

function save(name: string, data: string | Buffer): string {
	const file = join(OUT, name);
	mkdirSync(dirname(file), { recursive: true });
	writeFileSync(file, data);
	return file;
}

/** A JPEG for looking (small). Pass png: true for a report picture. */
export async function shot(target: Page | Locator, name: string, options: { png?: boolean; fullPage?: boolean } = {}): Promise<void> {
	const path = join(OUT, `${name}.${options.png ? 'png' : 'jpg'}`);
	mkdirSync(dirname(path), { recursive: true });
	const common = { path, animations: 'disabled' as const, ...(options.png ? { type: 'png' as const } : { type: 'jpeg' as const, quality: 70 }) };
	if ('goto' in target) await target.screenshot({ ...common, fullPage: options.fullPage });
	else await target.screenshot(common);
}

export function write(name: string, value: unknown): void {
	save(`${name}.json`, JSON.stringify(value, null, 1));
}

/**
 * Mechanical problems of what is on screen inside `scope` (a CSS selector,
 * default the whole body): text cut off with no way to read it, elements
 * wider than their box, controls with no name, tiny targets, controls lying
 * over each other, inputs with no label, text under its contrast minimum.
 */
export function audit(page: Page, scope = 'body'): Promise<Record<string, string[]>> {
	return page.evaluate((selector) => {
		const root = document.querySelector(selector) ?? document.body;
		const out: Record<string, string[]> = { pageOverflow: [], cut: [], unnamed: [], small: [], covered: [], outside: [], contrast: [] };
		const push = (kind: string, text: string) => out[kind].length < 40 && out[kind].push(text);
		const describe = (element: Element) =>
			`${element.tagName.toLowerCase()}[${(element.getAttribute('aria-label') ?? element.getAttribute('data-testid') ?? (element.textContent ?? '').trim().replace(/\s+/g, ' ')).slice(0, 50)}]`;
		if (document.documentElement.scrollWidth > innerWidth + 1) push('pageOverflow', `page is ${document.documentElement.scrollWidth}px wide in ${innerWidth}px`);
		const seen = (element: Element) => {
			const box = element.getBoundingClientRect();
			if (box.width < 1 || box.height < 1) return null;
			const style = getComputedStyle(element);
			if (style.visibility === 'hidden' || Number(style.opacity) === 0) return null;
			return box;
		};
		const srOnly = (element: Element) => element.closest('.sr-only') !== null;
		const canvas = document.createElement('canvas');
		canvas.width = canvas.height = 1;
		const context = canvas.getContext('2d', { willReadFrequently: true })!;
		const rgba = (colour: string) => {
			context.clearRect(0, 0, 1, 1);
			context.fillStyle = '#000';
			context.fillStyle = colour;
			context.fillRect(0, 0, 1, 1);
			const [r, g, b, a] = context.getImageData(0, 0, 1, 1).data;
			return [r, g, b, a / 255];
		};
		const lum = ([r, g, b]: number[]) => {
			const lin = (c: number) => ((c /= 255) <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4);
			return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
		};
		for (const element of Array.from(root.querySelectorAll('*'))) {
			if (srOnly(element)) continue;
			const box = seen(element);
			if (!box) continue;
			const style = getComputedStyle(element);
			const own = Array.from(element.childNodes).some((child) => child.nodeType === 3 && (child.textContent ?? '').trim() !== '');
			if (own && element.closest('svg') === null) {
				const clipX = element.scrollWidth > element.clientWidth + 1 && style.overflowX !== 'visible' && style.overflowX !== 'auto' && style.overflowX !== 'scroll';
				const clipY = element.scrollHeight > element.clientHeight + 2 && ['hidden', 'clip'].includes(style.overflowY);
				if ((clipX || clipY) && !element.closest('[title], [data-slot="tooltip-trigger"]')) push('cut', `${describe(element)} ${element.scrollWidth}>${element.clientWidth}`);
				let bg = [255, 255, 255, 1];
				const stack: number[][] = [];
				for (let n: Element | null = element; n; n = n.parentElement) {
					const c = rgba(getComputedStyle(n).backgroundColor);
					if (c[3] > 0) stack.push(c);
					if (c[3] >= 0.99) break;
				}
				for (const c of stack.reverse()) bg = [0, 1, 2].map((i) => bg[i] * (1 - c[3]) + c[i] * c[3]).concat(1);
				const fg = rgba(style.color);
				const text = [0, 1, 2].map((i) => bg[i] * (1 - fg[3]) + fg[i] * fg[3]);
				const [hi, lo] = [lum(text), lum(bg)].sort((a, b) => b - a);
				const ratio = (hi + 0.05) / (lo + 0.05);
				if (ratio < 4.4 && parseFloat(style.fontSize) < 18.6 && !element.closest('[aria-disabled="true"], :disabled, [data-disabled]')) push('contrast', `${describe(element)} ${ratio.toFixed(2)}`);
			}
			const control = element.matches('button, a[href], input, select, textarea, [role="button"], [role="tab"], [role="switch"], [role="checkbox"], [role="combobox"], [role="menuitem"]');
			if (!control || element.closest('[aria-hidden="true"]')) continue;
			const labelled =
				element.getAttribute('aria-label') ||
				element.getAttribute('aria-labelledby') ||
				element.getAttribute('title') ||
				(element as HTMLInputElement).labels?.length ||
				(element.textContent ?? '').trim() ||
				element.querySelector('img[alt]:not([alt=""]), [aria-label]');
			if (!labelled) push('unnamed', `${describe(element)} ${(element as HTMLInputElement).type ?? ''} id=${element.id} placeholder=${element.getAttribute('placeholder') ?? ''}`);
			if ((box.width < 20 || box.height < 20) && !element.matches('a[href]') && !element.closest('.svelte-flow__viewport')) push('small', `${describe(element)} ${Math.round(box.width)}x${Math.round(box.height)}`);
			if (box.right > innerWidth + 1 && !element.closest('.svelte-flow')) {
				let scrolls = false;
				for (let n = element.parentElement; n; n = n.parentElement) if (['auto', 'scroll'].includes(getComputedStyle(n).overflowX) && n.scrollWidth > n.clientWidth) scrolls = true;
				if (!scrolls) push('outside', `${describe(element)} right=${Math.round(box.right)} of ${innerWidth}`);
			}
			const x = box.x + box.width / 2;
			const y = box.y + box.height / 2;
			if (x > 0 && y > 0 && x < innerWidth && y < innerHeight) {
				const top = document.elementFromPoint(x, y);
				if (top && top !== element && !element.contains(top) && !top.contains(element) && !(element as HTMLInputElement).labels?.length && root.contains(top)) push('covered', `${describe(element)} under ${describe(top)}`);
			}
		}
		for (const key of Object.keys(out)) if (out[key].length === 0) delete out[key];
		return out;
	}, scope);
}

/** Tabs `steps` times from where focus is; what gets focus each time, and whether a ring shows. */
export async function tabOrder(page: Page, steps: number): Promise<string[]> {
	const order: string[] = [];
	for (let i = 0; i < steps; i += 1) {
		await page.keyboard.press('Tab');
		order.push(
			await page.evaluate(() => {
				const e = document.activeElement;
				if (!e || e === document.body) return 'BODY';
				const s = getComputedStyle(e);
				const b = e.getBoundingClientRect();
				const ring = s.outlineStyle !== 'none' && parseFloat(s.outlineWidth) > 0 ? 'outline' : s.boxShadow !== 'none' ? 'shadow' : 'NO RING';
				return `${e.tagName.toLowerCase()}[${(e.getAttribute('aria-label') ?? (e as HTMLInputElement).labels?.[0]?.textContent ?? e.textContent ?? '').trim().replace(/\s+/g, ' ').slice(0, 40)}] ${ring} @${Math.round(b.x)},${Math.round(b.y)}`;
			})
		);
	}
	return order;
}

export async function settle(page: Page): Promise<void> {
	await page.waitForLoadState('networkidle', { timeout: 8_000 }).catch(() => undefined);
	await page.evaluate(() => document.fonts.ready);
	await page.waitForTimeout(250);
}
