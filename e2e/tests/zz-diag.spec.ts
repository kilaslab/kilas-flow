import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// DIAGNOSTIC ONLY, reverted before review.
test.use({ trace: 'off', video: 'off', screenshot: 'off' });
const CANVAS = '[data-testid="workflow-canvas"]';
function largeWorkflow(count: number): Record<string, unknown> {
	const nodes = Array.from({ length: count }, (_, index) => ({ id: `n${index}`, name: index === 0 ? 'Manual Trigger' : `Step ${index}`, type: index === 0 ? 'kilasflow.manual' : 'kilasflow.noOp', typeVersion: 1, position: { x: 200 * (index % 20), y: 140 * Math.floor(index / 20) }, parameters: {} }));
	const connections = nodes.slice(1).map((node, index) => ({ id: `c${index}`, kind: 'main', source: { nodeId: nodes[index].id, port: 'main' }, target: { nodeId: node.id, port: 'main' } }));
	return { schemaVersion: 1, name: 'diag', nodes, connections, settings: {} };
}
async function sample(page: Page) {
	await page.evaluate(() => {
		const state = { frames: [] as number[], pressedAt: 0, running: true, loaf: [] as string[] };
		(window as any).__d = state;
		document.addEventListener('pointerdown', () => (state.pressedAt ||= performance.now()), { capture: true, once: true });
		const loop = (t: number) => { state.frames.push(t); if (state.running) requestAnimationFrame(loop); };
		requestAnimationFrame(loop);
		new PerformanceObserver((list) => {
			for (const e of list.getEntries() as any[]) {
				const end = e.startTime + e.duration;
				state.loaf.push(`+${Math.round(e.startTime - state.pressedAt)} ${Math.round(e.duration)}ms render=${e.renderStart ? Math.round((e.styleAndLayoutStart || end) - e.renderStart) : 0} layout=${e.styleAndLayoutStart ? Math.round(end - e.styleAndLayoutStart) : 0} :: ` + e.scripts.map((x: any) => `${Math.round(x.duration)}ms ${x.invoker} ${x.sourceFunctionName} fsl=${Math.round(x.forcedStyleAndLayoutDuration)}`).join(' | '));
			}
		}).observe({ type: 'long-animation-frame', buffered: false });
	});
}

const P = '[data-testid="node-picker"]';
const VARIANTS: [string, string, string, string][] = [
	// name, what, rows flag, css
	['inspector old', 'inspector', 'old', ''],
	['inspector new', 'inspector', 'new', ''],
	['picker old', 'picker', 'old', ''],
	['picker new', 'picker', 'new', ''],
	['picker late', 'picker', 'late', ''],
	['picker never', 'picker', 'never', ''],
	['picker late noshadow', 'picker', 'late', `${P}{box-shadow:none!important}`],
	['picker old cv', 'picker', 'old', `${P} [role=group]{content-visibility:auto;contain-intrinsic-size:auto 400px}`],
	['picker late nofade', 'picker', 'late', `${P}{--tw-enter-opacity:1!important}`],
	['picker late canvaslayer', 'picker', 'late', `[data-testid="workflow-canvas"]{will-change:transform}`],
	['picker late panellayer', 'picker', 'late', `${P}{will-change:transform,opacity}`]
];
for (const [name, what, rows, css] of VARIANTS) {
	test(`diag ${name}`, async ({ page, server }) => {
		test.slow();
		await page.addInitScript((rows) => localStorage.setItem('kf-diag', rows), rows);
		const workflow = await createWorkflow(server.baseURL, largeWorkflow(300));
		for (let i = 0; i < 4; i += 1) {
			await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
			await expect(page.locator(`${CANVAS} .svelte-flow__node`)).toHaveCount(300);
			if (css) await page.addStyleTag({ content: css });
			await page.waitForTimeout(1500);
			const traced = i === 3;
			const cdp = await page.context().newCDPSession(page);
			const events: any[] = [];
			if (traced) {
				cdp.on('Tracing.dataCollected', (e: any) => events.push(...e.value));
				await cdp.send('Tracing.start', { transferMode: 'ReportEvents', traceConfig: { includedCategories: ['devtools.timeline', 'disabled-by-default-devtools.timeline', 'cc', 'viz', 'blink.user_timing'] } } as any);
			}
			await sample(page);
			if (what === 'inspector') await page.locator(`${CANVAS} .svelte-flow__node[data-id="n99"]`).click();
			else await page.getByTestId('toolbar-add-step').click();
			await page.waitForTimeout(700);
			if (traced) {
				const done = new Promise((resolve) => cdp.once('Tracing.tracingComplete', resolve));
				await cdp.send('Tracing.end');
				await done;
				const sum = new Map<string, { n: number; t: number; max: number }>();
				for (const e of events) if (e.ph === 'X' && e.dur) { const k = `${e.pid % 1000}/${e.tid % 1000} ${e.name}`; const v = sum.get(k) ?? { n: 0, t: 0, max: 0 }; v.n += 1; v.t += e.dur / 1000; v.max = Math.max(v.max, e.dur / 1000); sum.set(k, v); }
				console.log(`[trace] ${name}:\n    ` + [...sum].sort((a, b) => b[1].t - a[1].t).slice(0, 26).map(([k, v]) => `${v.t.toFixed(1)}ms n=${v.n} max=${v.max.toFixed(1)} ${k}`).join('\n    '));
			}
			const out = await page.evaluate(() => { const s = (window as any).__d; s.running = false; const d: string[] = []; let long = 0; for (let i = 1; i < s.frames.length; i += 1) { if (s.frames[i] < s.pressedAt) continue; const t = s.frames[i] - s.frames[i - 1]; if (t > 33.4) long += 1; if (t > 20) d.push(`+${Math.round(s.frames[i] - s.pressedAt)}:${t.toFixed(1)}`); } return `${long} long; ${d.join(' ')} ${s.loaf.join(' ## ')}`; });
			console.log(`[diag] ${name}${traced ? ' (traced)' : ''}: ${out}`);
		}
	});
}
