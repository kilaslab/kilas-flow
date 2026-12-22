import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// DIAGNOSTIC ONLY, reverted before review.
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
for (const mode of ['old', 'new']) for (const what of ['inspector', 'picker']) for (const profile of [false, true]) {
	test(`diag ${what} ${mode} ${profile ? 'profiled' : 'plain'}`, async ({ page, server }) => {
		test.slow();
		await page.addInitScript((mode) => localStorage.setItem('kf-diag', mode), mode);
		const workflow = await createWorkflow(server.baseURL, largeWorkflow(300));
		for (let i = 0; i < (profile ? 1 : 3); i += 1) {
			await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
			await expect(page.locator(`${CANVAS} .svelte-flow__node`)).toHaveCount(300);
			await page.waitForTimeout(1500);
			const cdp = await page.context().newCDPSession(page);
			if (profile) { await cdp.send('Profiler.enable'); await cdp.send('Profiler.setSamplingInterval', { interval: 200 }); await cdp.send('Profiler.start'); }
			await sample(page);
			if (what === 'inspector') await page.locator(`${CANVAS} .svelte-flow__node[data-id="n99"]`).click();
			else await page.getByTestId('toolbar-add-step').click();
			await page.waitForTimeout(700);
			if (profile) {
				const { profile: p } = (await cdp.send('Profiler.stop')) as any;
				const nodes = new Map<number, any>(p.nodes.map((n: any) => [n.id, n]));
				const parent = new Map<number, number>();
				for (const n of p.nodes) for (const c of n.children ?? []) parent.set(c, n.id);
				const self = new Map<string, number>(); const total = new Map<string, number>();
				p.samples.forEach((id: number, k: number) => {
					const dt = (p.timeDeltas[k] ?? 0) / 1000; const seen = new Set<string>();
					const key = (n: any) => `${n.callFrame.functionName || '(anon)'}:${n.callFrame.url.split('/').pop()}:${n.callFrame.lineNumber}`;
					const leaf = nodes.get(id); self.set(key(leaf), (self.get(key(leaf)) ?? 0) + dt);
					for (let c: number | undefined = id; c !== undefined; c = parent.get(c)) { const k2 = key(nodes.get(c)); if (!seen.has(k2)) { seen.add(k2); total.set(k2, (total.get(k2) ?? 0) + dt); } }
				});
				const top = (m: Map<string, number>, n: number) => [...m].filter(([k]) => !k.startsWith('(idle)') && !k.startsWith('(root)')).sort((a, b) => b[1] - a[1]).slice(0, n).map(([k, v]) => `${v.toFixed(1)} ${k}`).join('\n    ');
				console.log(`[diag] ${what} ${mode} self:\n    ${top(self, 25)}\n  total:\n    ${top(total, 70)}`);
			}
			const out = await page.evaluate(() => { const s = (window as any).__d; s.running = false; const d: string[] = []; let long = 0; for (let i = 1; i < s.frames.length; i += 1) { if (s.frames[i] < s.pressedAt) continue; const t = s.frames[i] - s.frames[i - 1]; if (t > 33.4) long += 1; if (t > 20) d.push(`+${Math.round(s.frames[i] - s.pressedAt)}:${Math.round(t)}`); } return `${long} long; ${d.join(' ')}\n    ${s.loaf.join('\n    ')}`; });
			console.log(`[diag] ${what} ${mode}${profile ? ' (profiled)' : ''}: ${out}`);
		}
	});
}
