import { flow, n, scene, wire } from './hunt';
for (const [name, runFirst, click] of [['plain', false, false], ['click', false, true], ['refused-run', true, false], ['refused-run-click', true, true]] as const)
scene(`escape-then-n-${name}`, async (h) => {
	const p = h.page;
	const id = await h.make(flow('View', [n('m', 'Manual Trigger', 'manual', 0, 0), n('x', 'Mail', 'emailSend', 240, 160, { operation: 'send' }), n('c', 'Code', 'jsCode', 240, 0, { mode: 'runOnceForAllItems', jsCode: 'return [{json:{a:1}}]' })], [wire('m', 'c'), wire('m', 'x')]));
	await h.open(id);
	await p.evaluate(() => { const w = window as any; w.seen = []; for (const t of ['keydown', 'pointerdown', 'focusin']) document.addEventListener(t, (e) => { const x = e.target as Element; w.seen.push(`${t} ${(e as KeyboardEvent).key ?? ''} on ${x.tagName}.${String(x.className).slice(0, 40)} ${x.getAttribute('data-slot') ?? ''} view=${document.querySelector('[data-testid="node-view"]')?.getAttribute('data-state')}`); }, true); });
	if (runFirst) { await p.getByTestId('toolbar-run').click(); await p.waitForTimeout(1500); }
	for (let i = 0; i < 3; i += 1) {
		await h.node('c').dblclick();
		await p.waitForTimeout(500);
		await p.evaluate(() => ((window as any).seen = []));
		await p.keyboard.press('Escape');
		if (click) await h.clear();
		await p.keyboard.press('n');
		await p.waitForTimeout(500);
		const picker = await p.getByTestId('node-picker').count();
		h.check('n opens the picker', picker === 1);
		if (!picker) { h.log((await p.evaluate(() => (window as any).seen)).join('\n')); await h.shot(`none-${i}`); }
		await p.keyboard.press('Escape');
		await p.waitForTimeout(400);
	}
});
