import type { Browser, Page } from '@playwright/test';
import { createWorkflow } from '../helpers/seed';
import { canvas, chain, expect, open, test, tile, write } from './canvas-lib';

const LABEL = process.env.SWEEP_LABEL ?? 'after';
const PROFILE = process.env.SWEEP_MODE === 'profile';
const QUICK = process.env.SWEEP_MODE === 'quick';
const ROUNDS = PROFILE ? 1 : QUICK ? 2 : 5;
const log: string[] = [];
const places = (page: Page) => page.evaluate(() => { const l = Array.from(document.querySelectorAll<HTMLElement>('.svelte-flow__node')).map((n) => { const m = new DOMMatrix(getComputedStyle(n).transform); return `${n.dataset.id}:${Math.round(m.e)},${Math.round(m.f)}${n.classList.contains('selected') ? '*' : ''}`; }); return `${l.length} tiles, n0..n2 ${l.filter((x) => /^n[0-2]:/.test(x)).join(' ')}, selected ${l.filter((x) => x.endsWith('*')).length}, undo ${!(document.querySelector('[data-testid="undo-toolbar"]') as HTMLButtonElement).disabled} redo ${!(document.querySelector('[data-testid="redo-toolbar"]') as HTMLButtonElement).disabled} ${(document.querySelector('.svelte-flow__viewport') as HTMLElement).style.transform}`; });
type Sample = { frame: number; task: number };
const samples: Record<string, Sample[]> = {};
const notes: Record<string, unknown> = {};

/** Worst frame and longest task from just before `act` until the page has been quiet for a while. */
async function measure(page: Page, act: () => Promise<unknown>): Promise<Sample> {
	await page.evaluate(() => {
		const w = window as any;
		w.__perf = { long: [], shift: [], event: [] };
		w.__gaps = []; w.__watching = true;
		let last = performance.now();
		const tick = (now: number) => { w.__gaps.push(now - last); last = now; if (w.__watching) requestAnimationFrame(tick); };
		requestAnimationFrame(tick);
	});
	await page.waitForTimeout(80);
	await act();
	await page.waitForTimeout(700);
	return page.evaluate(() => {
		const w = window as any; w.__watching = false;
		return { frame: Math.round(Math.max(...w.__gaps.slice(1))), task: Math.max(0, ...w.__perf.long.map((l: any) => l.ms)) };
	});
}

function summarise(profile: any) {
	const byId = new Map<number, any>(profile.nodes.map((n: any) => [n.id, n]));
	const parent = new Map<number, number>();
	for (const n of profile.nodes) for (const c of n.children ?? []) parent.set(c, n.id);
	const self = new Map<number, number>();
	profile.samples.forEach((id: number, i: number) => self.set(id, (self.get(id) ?? 0) + (profile.timeDeltas[i + 1] ?? profile.timeDeltas[i] ?? 0) / 1000));
	const name = (n: any) => `${n.callFrame.functionName || '(anon)'}@${n.callFrame.url.split('/').pop()}:${n.callFrame.lineNumber + 1}`;
	const own: Record<string, number> = {}, total: Record<string, number> = {};
	for (const [id, ms] of self) {
		const n = byId.get(id); own[name(n)] = (own[name(n)] ?? 0) + ms;
		const seen = new Set<string>();
		for (let c: number | undefined = id; c !== undefined; c = parent.get(c)) { const k = name(byId.get(c)); if (!seen.has(k)) { seen.add(k); total[k] = (total[k] ?? 0) + ms; } }
	}
	const top = (o: Record<string, number>, k: number) => Object.entries(o).sort((a, b) => b[1] - a[1]).slice(0, k).map(([n, ms]) => `${ms.toFixed(1)} ${n}`);
	return { own: top(own, 45), total: top(total, 90) };
}
function timeline(trace: any) {
	const out: Record<string, { n: number; ms: number; max: number }> = {};
	for (const e of trace.traceEvents) { if (e.ph !== 'X' || !e.dur) continue; const o = (out[e.name] ??= { n: 0, ms: 0, max: 0 }); o.n += 1; o.ms += e.dur / 1000; o.max = Math.max(o.max, e.dur / 1000); }
	return Object.entries(out).sort((a, b) => b[1].ms - a[1].ms).slice(0, 25).map(([n, o]) => `${o.ms.toFixed(1)} n=${o.n} max=${o.max.toFixed(1)} ${n}`);
}

async function op(page: Page, browser: Browser, key: string, act: () => Promise<unknown>, last = false) {
	if (PROFILE && last) {
		const cdp = await page.context().newCDPSession(page);
		await cdp.send('Profiler.enable'); await cdp.send('Profiler.setSamplingInterval', { interval: 200 });
		await cdp.send('Profiler.start');
		await act(); await page.waitForTimeout(900);
		const { profile } = await cdp.send('Profiler.stop');
		write(`profile/${LABEL}-${key}`, summarise(profile));
		write(`raw/${LABEL}-${key}`, profile);
		await cdp.detach();
		return;
	}
	if (PROFILE) {
		await browser.startTracing(page, { categories: ['devtools.timeline', 'disabled-by-default-devtools.timeline'] });
		await act(); await page.waitForTimeout(900);
		const raw = JSON.parse((await browser.stopTracing()).toString()); write(`trace/${LABEL}-${key}`, timeline(raw)); write(`rawtrace/${LABEL}-${key}`, raw.traceEvents.filter((e: any) => e.ph === 'X' && e.dur > 300));
		return;
	}
	(samples[key] ??= []).push(await measure(page, act));
	if (QUICK) { log.push(`${key}: ${JSON.stringify(samples[key].at(-1))} ${await places(page)}`); if ((samples[key].length) === 1) await page.screenshot({ path: `sweep/output/quick/${key}.jpg`, quality: 60, type: 'jpeg' }); }
}

const branched = () => {
	const d: any = chain('Branched 300', 300);
	d.connections = [];
	for (let i = 1; i < 300; i += 1) d.connections.push({ id: `c${i}`, kind: 'main', source: { nodeId: i <= 13 ? 'n0' : `n${i - 13}`, port: 'main' }, target: { nodeId: `n${i}`, port: 'main' } });
	return d;
};
for (const view of ['whole', 'close', 'branched'] as const) {
	if (PROFILE && view.startsWith('branched')) continue;
	const near = view.endsWith('close');
	test(`speed ${view}`, async ({ page, server, browser }) => {
		const w = await createWorkflow(server.baseURL, view.startsWith('branched') ? branched() : chain('Chain 300', 300));
		const errors = await open(page, server, w.id);
		await page.waitForTimeout(800);
		if (near) {
			for (let i = 0; i < 5; i += 1) { await page.getByTestId('workflow-canvas').locator('.svelte-flow__controls-zoomin, [aria-label="Zoom in"]').first().click(); await page.waitForTimeout(250); }
		} else { await page.keyboard.press('1'); await page.waitForTimeout(600); }
		notes[`${view} tiles`] = await page.locator('.svelte-flow__node').count();
		page.on('pageerror', (e) => { if (log.length < 80) log.push(`ERROR ${String(e.stack).slice(0, 700)}`); });
		const undo = () => page.keyboard.press('Control+z');
		const redo = () => page.keyboard.press('Control+Shift+z');
		const free = () => page.evaluate(() => { const c = document.querySelector('[data-testid="workflow-canvas"]')!.getBoundingClientRect(); const cx = c.x + c.width / 2 - 80, cy = c.y + c.height / 2; return Array.from(document.querySelectorAll<HTMLElement>('.svelte-flow__node')).map((n) => { const b = n.querySelector('.kf-node-tile')!.getBoundingClientRect(); const x = b.x + b.width / 2, y = b.y + b.height / 2; return { id: n.dataset.id!, d: Math.hypot(x - cx, y - cy), free: document.elementFromPoint(x, y)?.closest('.svelte-flow__node') === n }; }).filter((n) => n.free).sort((a, b) => a.d - b.d)[0].id; });
		const still = async () => { let last = ''; for (let i = 0; i < 25; i += 1) { const now = await page.evaluate(() => (document.querySelector('.svelte-flow__viewport') as HTMLElement).style.transform); if (now === last) break; last = now; await page.waitForTimeout(400); } };
		const grab = async (dx: number, steps: number) => { const b = (await tile(page, await free()).locator('.kf-node-tile').boundingBox())!; const x = b.x + b.width / 2, y = b.y + b.height / 2; await page.mouse.move(x, y); await page.mouse.down(); for (let i = 1; i <= steps; i += 1) { await page.mouse.move(x + (dx * i) / steps, y + i); await page.waitForTimeout(12); } await page.waitForTimeout(120); };
		const clear = async () => { await page.keyboard.press('Escape'); await page.keyboard.press('Escape'); await canvas(page).click({ position: { x: 5, y: 5 } }); await page.waitForTimeout(250); };
		const count = PROFILE ? 2 : ROUNDS;
		for (let r = 0; r < count; r += 1) {
			const last = r === count - 1;
			const run = (key: string, act: () => Promise<unknown>) => op(page, browser, `${view} ${key}`, act, last);
			await run('select all', () => page.keyboard.press('Control+a'));
			await grab(30, 6);
			await run('drop all', () => page.mouse.up());
			await run('undo all', undo);
			await run('redo all', redo);
			await undo(); await page.waitForTimeout(300);
			await clear();
			const before = await page.evaluate(() => (document.querySelector('.svelte-flow__viewport') as HTMLElement).style.transform);
			await still();
			await run('tidy', () => page.getByTestId('tidy-up').click());
			await run('undo tidy', undo);
			await run('redo tidy', redo);
			await undo(); await still();
			notes[`${view} view`] = [before, await page.evaluate(() => (document.querySelector('.svelte-flow__viewport') as HTMLElement).style.transform)];
			if (!near) { await page.keyboard.press('1'); await still(); }
			else { await page.keyboard.press('1'); await still(); for (let i = 0; i < 5; i += 1) { await page.locator('.svelte-flow__controls-zoomin, [aria-label="Zoom in"]').first().click(); await page.waitForTimeout(250); } }
		}
		notes[`${view} errors`] = [...new Set(errors)].map((e) => `${errors.filter((x) => x === e).length}x ${e}`);
		if (QUICK) write(`quick-${view}`, log);
		const median = (l: number[]) => [...l].sort((a, b) => a - b)[Math.floor(l.length / 2)];
		const table = Object.fromEntries(Object.entries(samples).filter(([k]) => k.startsWith(`${view} `)).map(([k, l]) => [k, { frame: median(l.map((s) => s.frame)), worst: Math.max(...l.map((s) => s.frame)), task: median(l.map((s) => s.task)), all: l.map((s) => s.frame).join(' ') }]));
		write(`${LABEL}-${view}`, { table, notes });
		expect(1).toBe(1);
	});
}
