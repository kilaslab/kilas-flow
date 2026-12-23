import { createWorkflow } from '../helpers/seed';
import { canvas, chain, open, test, write } from './canvas-lib';

const VARIANTS: Record<string, string> = {
	plain: '',
	nofilter: '.svelte-flow__node.selected .kf-node-tile{filter:none!important}',
	notransition: '.kf-node-tile,.svelte-flow__node,.svelte-flow__edge *{transition:none!important}',
	neither: '.svelte-flow__node.selected .kf-node-tile{filter:none!important} .kf-node-tile{transition:none!important}',
	noshadow: '.svelte-flow__node.selected .kf-node-tile{filter:none!important} .kf-node-tile{transition:none!important;box-shadow:none!important}'
};
test('select all, by what is styled', async ({ page, server, browser }) => {
	const w = await createWorkflow(server.baseURL, chain('Chain 300', 300));
	await open(page, server, w.id);
	await page.waitForTimeout(800);
	await page.keyboard.press('1'); await page.waitForTimeout(600);
	const out: Record<string, unknown> = {};
	for (const [name, css] of Object.entries(VARIANTS)) {
		await page.evaluate((text) => { let s = document.getElementById('lab-css'); if (!s) { s = document.createElement('style'); s.id = 'lab-css'; document.head.append(s); } s.textContent = text; }, css);
		await page.waitForTimeout(300);
		const all: string[] = [];
		for (let i = 0; i < 6; i += 1) {
			await page.keyboard.press('Escape'); await canvas(page).click({ position: { x: 5, y: 5 } }); await page.waitForTimeout(400);
			await page.evaluate(() => { const w = window as any; w.__perf.long = []; w.__gaps = []; w.__watching = true; let last = performance.now(); const tick = (now: number) => { w.__gaps.push(now - last); last = now; if (w.__watching) requestAnimationFrame(tick); }; requestAnimationFrame(tick); });
			await page.waitForTimeout(80);
			await page.keyboard.press('Control+a'); await page.waitForTimeout(700);
			all.push(await page.evaluate(() => { const w = window as any; w.__watching = false; return `${Math.round(Math.max(...w.__gaps.slice(1)))}/${Math.max(0, ...w.__perf.long.map((l: any) => l.ms))}/${w.__gaps.filter((g: number) => g > 34).length}`; }));
		}
		await canvas(page).click({ position: { x: 5, y: 5 } }); await page.waitForTimeout(400);
		await browser.startTracing(page, { categories: ['devtools.timeline', 'disabled-by-default-devtools.timeline', ...(name === 'neither' ? ['disabled-by-default-devtools.timeline.invalidationTracking'] : [])] });
		await page.keyboard.press('Control+a'); await page.waitForTimeout(700);
		const trace = JSON.parse((await browser.stopTracing()).toString());
		const sum: Record<string, { n: number; ms: number; max: number; el: number }> = {}; const why: Record<string, number> = {};
		for (const e of trace.traceEvents) {
			if (e.name.includes('InvalidationTracking')) { const d = e.args?.data ?? {}; const k = `${e.name} ${d.reason ?? ''} ${d.extraData ?? ''} ${d.changedClass ?? d.changedAttribute ?? d.changedPseudo ?? ''} ${(d.selectors ?? []).map((s: any) => s.selector ?? s).join('|').slice(0, 160)}`; why[k] = (why[k] ?? 0) + 1; }
			if (e.ph !== 'X' || !e.dur) continue;
			const o = (sum[e.name] ??= { n: 0, ms: 0, max: 0, el: 0 }); o.n += 1; o.ms += e.dur / 1000; o.max = Math.max(o.max, e.dur / 1000); o.el += e.args?.elementCount ?? 0;
		}
		out[name] = { all, trace: Object.entries(sum).sort((a, b) => b[1].ms - a[1].ms).slice(0, 14).map(([n, o]) => `${o.ms.toFixed(1)} n=${o.n} max=${o.max.toFixed(1)} el=${o.el} ${n}`), why: Object.entries(why).sort((a, b) => b[1] - a[1]).slice(0, 25) };
	}
	write('select', out);
});
