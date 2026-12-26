import { flow, n, scene, wire } from './hunt';

const DOC = (name: string) => flow(name, [n('m', 'Manual Trigger', 'manual', 0, 0), n('h', 'Call API', 'httpRequest', 240, 0, { method: 'GET', url: 'https://example.com/a' }), n('z', 'Last', 'noOp', 480, 0)], [wire('m', 'h'), wire('h', 'z')]);

scene('arrow-keys-many-times', async (h) => {
	const p = h.page;
	const id = await h.make(DOC('Arrows'));
	await h.open(id);
	let bad = 0;
	for (let i = 0; i < 15; i += 1) {
		const id2 = ['m', 'h', 'z'][i % 3];
		await p.locator('.svelte-flow__controls-fitview').click();
		await p.waitForTimeout(500);
		const at = await h.centre(h.node(id2).locator('.kf-node-tile'));
		if (i % 2) await h.drag(at, { x: at.x + 6, y: at.y + (i % 4 === 1 ? 40 : -40) });
		const before = (await h.save(id)).nodes.find((x: any) => x.id === id2).position;
		await h.node(id2).click();
		await h.node(id2).focus();
		for (let k = 0; k < 4; k += 1) await p.keyboard.press('Shift+ArrowDown');
		await p.waitForTimeout(700);
		const after = (await h.save(id)).nodes.find((x: any) => x.id === id2).position;
		if (after.y === before.y) { bad += 1; h.log(`round ${i} ${id2}: did not move ${JSON.stringify([before, after])} focus on ${await p.evaluate(() => document.activeElement?.outerHTML.slice(0, 200))}`); await h.shot(`still-${i}`); }
		await h.clear();
		await p.waitForTimeout(400);
	}
	h.check('fifteen moves with the arrow keys', bad === 0, `${bad} did nothing`);
});

scene('variables', async (h) => {
	const p = h.page;
	await p.goto(`${h.base}/settings`);
	const key = p.getByLabel('Key', { exact: true });
	const value = p.getByLabel('Value', { exact: true });
	const add = p.getByRole('button', { name: 'Add variable' });
	for (const [k, v] of [['NAMA', 'satu'], ['1X', 'x'], ['a b', 'x'], ['EMOJI', '🚀 “kutip” \\ {{ $json.x }}'], ['NAMA', 'dua'], ['KOSONG', '']]) {
		await key.fill(k);
		await value.fill(v);
		await add.dblclick();
		await p.waitForTimeout(500);
		h.log(`${k}=${v}: ${JSON.stringify(await h.api('GET', '/variables').catch(String))} | said ${(await p.getByRole('alert').allInnerTexts()).join(' ; ')}`);
	}
	await key.scrollIntoViewIfNeeded();
	await h.shot('variables');
	await p.setViewportSize({ width: 375, height: 740 });
	await p.waitForTimeout(300);
	await h.shot('phone');
	h.check('no sideways scroll on a phone', await p.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
});

