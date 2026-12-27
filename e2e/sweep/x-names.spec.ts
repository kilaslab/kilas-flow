import { flow, n, scene, wire } from './hunt';

const ROW = { 'No. HP': '0812', 'First name': 'Ani', 'Say "hi" [1]': 'quoted', "it's": 'one', 'a[0]': 'two', '0': 'zero', 'Tempat, Tanggal Lahir': 'Solo', order: { 'Qty.': 3, id: 7 }, plain: 'p' };
scene('names', async (h) => {
	const p = h.page;
	const id = await h.make(flow('Names', [n('m', 'Manual Trigger', 'manual', 0, 0), n('c', 'Rows', 'jsCode', 240, 0, { mode: 'runOnceForAllItems', jsCode: `return [{ json: ${JSON.stringify(ROW)} }]` }), n('r', 'Render', 'markdown', 480, 0, { mode: 'markdownToHtml', markdown: { mode: 'expression', value: '{{ $json.plain }}' }, destinationKey: 'data' })], [wire('m', 'c'), wire('c', 'r')]));
	await h.open(id);
	await p.getByTestId('toolbar-run').click();
	await p.waitForTimeout(2500);
	await h.node('r').click();
	const panel = p.getByRole('region', { name: 'Render properties' });
	const box = panel.getByRole('combobox', { name: 'Markdown', exact: true });
	const options = panel.getByRole('listbox', { name: /suggestions/i }).getByRole('option');
	const out = panel.getByTestId('expression-result').locator('output');
	for (const typed of ['$json.', '$json.no', '$json.first', '$json.say', '$json.it', '$json.a[', '$json.a', '$json.0', '$json.tempat', '$json.order', '$json.order.q', '$json.order.id', '$json.pl', '$json["No', '$'])
		await h.step(`type ${typed}`, async () => {
			await box.fill('');
			await box.pressSequentially(`{{ ${typed}`);
			await p.waitForTimeout(400);
			const shown = (await options.allInnerTexts()).map((t) => t.split('\n')[0]);
			h.log(`${typed} offers ${JSON.stringify(shown)}`);
			await h.shot(`offer-${typed}`);
			for (let i = 0; i < Math.min(shown.length, 8); i++) {
				await box.fill('');
				await box.pressSequentially(`{{ ${typed}`);
				await options.nth(i).click();
				await p.waitForTimeout(900);
				h.log(`    ${shown[i]} -> ${await box.inputValue()} = ${await out.innerText().catch(() => 'none')}`);
			}
		});
	// The other way in: a field dragged or clicked from the input side.
	await h.shot('whole');
});
