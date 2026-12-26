import { flow, n, scene, wire } from './hunt';

scene('everyday', async (h) => {
	const p = h.page;
	h.log(`browser ${p.context().browser()?.browserType().name()} ${p.context().browser()?.version()}`);
	const id = await h.make(flow('Everyday', [n('m', 'Manual Trigger', 'manual', 0, 0), n('mail', 'Mail', 'emailSend', 240, 0, { operation: 'send', emailFormat: 'text', subject: { mode: 'expression', value: "Hi {{ $json.name }}, order {{ $('Manual Trigger').item.json.orders[0].id }} is on its way to {{ $json.address.city }}" }, text: { mode: 'expression', value: Array.from({ length: 30 }, (_, i) => `${i} {{ $json.items[${i}].name }}`).join('\n') } }), n('c', 'Code', 'jsCode', 480, 0, { mode: 'runOnceForAllItems', jsCode: 'return [{json:{a:1}}]' })], [wire('m', 'c')]));
	await h.open(id);
	await h.shot('canvas');
	await h.step('expression', async () => {
		await h.node('mail').click();
		const panel = p.getByRole('region', { name: 'Mail properties' });
		const subject = panel.locator('[data-field="subject"]').locator('input, textarea').first();
		await subject.click();
		await h.shot('expression', panel);
		await p.keyboard.press('ControlOrMeta+a');
		await p.keyboard.type('Dear {{ $json.name }}!', { delay: 20 });
		h.check('typed', (await subject.inputValue()) === 'Dear {{ $json.name }}!', await subject.inputValue());
		await p.keyboard.press('ControlOrMeta+z');
		h.log(`undo gives ${await subject.inputValue()}`);
		const text = panel.locator('[data-field="text"]').locator('input, textarea').first();
		await text.evaluate((e) => (e.scrollTop = 100));
		await p.waitForTimeout(100);
		await h.shot('scrolled', text);
	});
	await h.step('drag, wire, undo', async () => {
		await h.clear();
		const at = await h.centre(h.node('mail').locator('.kf-node-tile'));
		await h.drag(at, { x: at.x, y: at.y + 120 });
		await h.drag(await h.centre(h.node('m').locator('.svelte-flow__handle-right')), await h.centre(h.node('mail').locator('.kf-node-tile')));
		await p.waitForTimeout(200);
		const d = await h.save(id);
		h.check('moved and wired', d.nodes[1].position.y > 60 && d.connections.length === 2, [d.nodes[1].position, d.connections.length]);
		await p.keyboard.press('ControlOrMeta+z');
		await p.waitForTimeout(150);
		h.check('undo', (await h.save(id)).connections.length === 1);
	});
	await h.step('run and node view', async () => {
		await p.getByTestId('toolbar-run').click();
		await p.waitForTimeout(2500);
		h.log(`${await p.getByTestId('canvas-notes').textContent().catch(() => '')}`);
		await h.node('c').dblclick();
		await p.waitForTimeout(500);
		await h.shot('view');
		await p.keyboard.press('Escape');
	});
	await h.step('picker, copy, paste', async () => {
		await h.clear();
		await p.keyboard.press('n');
		await p.waitForTimeout(500);
		await h.shot('picker');
		await p.keyboard.type('set');
		await p.waitForTimeout(150);
		await p.keyboard.press('Enter');
		await p.waitForTimeout(400);
		await p.keyboard.press('ControlOrMeta+d');
		await p.waitForTimeout(300);
		h.log(`steps ${(await h.save(id)).nodes.map((x: any) => x.name)}`);
		await h.shot('end');
	});
	for (const path of ['/executions', '/credentials', '/datastores', '/settings', '/schedules'])
		await h.step(path, async () => { await p.goto(`${h.base}${path}`); await p.waitForTimeout(600); await h.shot(path.slice(1)); });
});

scene('view-closed-by-escape', async (h) => {
	const p = h.page;
	const id = await h.make(flow('View', [n('m', 'Manual Trigger', 'manual', 0, 0), n('c', 'Code', 'jsCode', 240, 0, { mode: 'runOnceForAllItems', jsCode: 'return [{json:{a:1}}]' })], [wire('m', 'c')]));
	await h.open(id);
	const state = () => p.evaluate(() => ({ view: document.querySelectorAll('[data-testid="node-view"]').length, viewState: document.querySelector('[data-testid="node-view"]')?.getAttribute('data-state'), overlay: document.querySelectorAll('[data-slot="dialog-overlay"]').length, inspector: document.querySelector('[role="region"][aria-label$="properties"]')?.textContent?.length ?? -1, picker: document.querySelectorAll('[data-testid="node-picker"]').length, focus: document.activeElement?.outerHTML.slice(0, 120) }));
	for (let i = 0; i < 4; i += 1) {
		await h.node('c').dblclick();
		await p.waitForTimeout(500);
		h.log(`open ${JSON.stringify(await state())}`);
		await p.keyboard.press('Escape');
		for (const ms of [30, 150, 300, 600]) { await p.waitForTimeout(ms); h.log(`  +${ms} ${JSON.stringify(await state())}`); }
		if (i % 2) await h.clear();
		await p.keyboard.press('n');
		await p.waitForTimeout(400);
		h.log(`after n ${JSON.stringify(await state())}`);
		await h.shot(`n-${i}`);
		h.check('n opens the picker', (await state()).picker === 1);
		await p.keyboard.press('Escape');
		await p.waitForTimeout(300);
	}
	// At once, as somebody quick does it.
	await h.node('c').dblclick();
	await p.waitForTimeout(400);
	await p.keyboard.press('Escape');
	await p.keyboard.press('n');
	await p.waitForTimeout(500);
	h.check('n right after Escape', (await state()).picker === 1, await state());
	await h.shot('quick');
	await p.keyboard.type('set');
	await p.waitForTimeout(150);
	await p.keyboard.press('Enter');
	await p.waitForTimeout(400);
	h.log(`steps ${(await h.save(id)).nodes.map((x: any) => x.name)}`);
});
