import { flow, n, scene, wire, type Hunt } from './hunt';

const open = async (h: Hunt) => {
	const id = await h.make(flow('Keys', [
		n('m', 'Manual Trigger', 'manual', 0, 0),
		n('h', 'Call API', 'httpRequest', 240, 0, { method: 'GET', url: { mode: 'expression', value: 'a{{ $json.b }}' }, sendQuery: true, queryParameters: { v: 'x' }, sendBody: true, bodyType: 'json', bodyFields: { price: 'x' } }),
		n('s', 'Shape', 'set', 480, 0, { assignments: { assignments: [{ id: '1', name: 'x', type: 'string', value: 'one\ntwo' }] } }),
		n('w', 'Wait', 'wait', 720, 0, { amount: 1, unit: 'seconds' })
	], [wire('m', 'h'), wire('h', 's'), wire('s', 'w')]));
	await h.open(id);
	return id;
};
const has = async (h: Hunt, id: string, node: string) => (await h.save(id)).nodes.some((x: any) => x.id === node);

scene('backspace-through-an-expression', async (h) => {
	const id = await open(h);
	const p = h.page;
	await h.node('h').click();
	const url = p.getByRole('region', { name: 'Call API properties' }).getByLabel('URL', { exact: true });
	await url.click();
	await p.keyboard.press('ControlOrMeta+End');
	for (let i = 0; i < 20; i += 1) await p.keyboard.press('Backspace');
	await p.waitForTimeout(300);
	await h.shot('after');
	h.check('the step is still there after holding Backspace in its URL', await has(h, id, 'h'));
	h.check('the field still has the focus', await url.evaluate((e) => e === document.activeElement).catch(() => false));
	if (!(await has(h, id, 'h'))) await p.getByTestId('undo-toolbar').click();
	await h.node('s').click();
	const value = p.getByRole('region', { name: 'Shape properties' }).locator('textarea').first();
	await value.click();
	await p.keyboard.press('ControlOrMeta+End');
	for (let i = 0; i < 9; i += 1) await p.keyboard.press('Backspace');
	await p.waitForTimeout(300);
	await h.shot('after-lines');
	h.check('the step is still there after emptying a value of two lines', await has(h, id, 's'));
});

scene('delete-key-behind-a-dialog', async (h) => {
	const id = await open(h);
	const p = h.page;
	const kept = async (what: string) => {
		const there = await has(h, id, 'h');
		h.check(`Delete ${what} leaves the step`, there);
		if (!there) { await p.keyboard.press('Escape'); await h.clear(); await p.getByTestId('undo-toolbar').click(); await p.waitForTimeout(150); }
	};
	await h.node('h').click();
	const panel = p.getByRole('region', { name: 'Call API properties' });
	await panel.getByRole('switch', { name: /Send headers/i }).first().focus();
	await p.keyboard.press('Backspace');
	await p.waitForTimeout(150);
	await kept('on a switch of the panel');
	await h.node('h').click();
	await p.keyboard.press('Enter');
	await p.getByTestId('node-view').waitFor();
	await p.getByTestId('node-view').getByRole('button').last().focus();
	await p.keyboard.press('Delete');
	await p.waitForTimeout(200);
	await h.shot('node-view');
	await kept('in the node view');
	await p.keyboard.press('Escape');
	await h.node('h').click();
	await h.node('h').focus();
	await p.keyboard.press('p');
	await p.getByRole('dialog').getByRole('button', { name: 'Cancel' }).focus();
	await p.keyboard.press('Backspace');
	await p.waitForTimeout(200);
	await h.shot('pinned');
	await p.keyboard.press('Escape');
	await kept('in the pinned data dialog');
	await h.clear();
	await h.node('h').click();
	await p.keyboard.press('Delete');
	await p.waitForTimeout(200);
	h.check('Delete on the canvas still deletes', !(await has(h, id, 'h')));
});

scene('typing-numbers', async (h) => {
	const id = await open(h);
	const p = h.page;
	for (const text of ['1.05', '10.05', '-0.5', '1234567890123456789', '1.0', '007', '{"a": 1, "b": 2}', 'true', '1e3']) {
		await h.step(text, async () => {
			await h.node('h').click();
			const panel = p.getByRole('region', { name: 'Call API properties' });
			for (const [field, key] of [['queryParameters', 'v'], ['bodyFields', 'price']]) {
				const box = panel.locator(`[data-field="${field}"]`).getByRole('textbox').nth(1);
				await box.click();
				await p.keyboard.press('ControlOrMeta+a');
				await p.keyboard.press('Delete');
				await p.keyboard.type(text, { delay: 15 });
				const stored = (await h.save(id)).nodes[1].parameters[field][key];
				h.check(`${field} ${text}`, String(typeof stored === 'object' ? JSON.stringify(stored) : stored) === (text.startsWith('{') ? '{"a":1,"b":2}' : String(text === '1.0' ? stored : text === '1e3' ? 1000 : text)), { shown: await box.inputValue(), stored });
			}
			await h.node('w').click();
			const amount = p.getByRole('region', { name: 'Wait properties' }).getByLabel('Amount', { exact: true });
			await amount.click();
			await p.keyboard.press('ControlOrMeta+a');
			await p.keyboard.type(text, { delay: 15 });
			h.log(`number field ${text}: shown ${await amount.inputValue()} stored ${JSON.stringify((await h.save(id)).nodes[3].parameters.amount)}`);
		});
	}
	await h.shot('end');
});
