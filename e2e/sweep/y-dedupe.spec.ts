import { flow, n, scene, wire } from './hunt';

const ROWS = [
	{ Nama: 'Ani', 'No. HP': '0812-1111', Kota: 'Solo' },
	{ Nama: 'Budi', 'No. HP': '0813-2222', Kota: 'Bogor' },
	{ Nama: 'Ani', 'No. HP': '0812-1111', Kota: 'Solo' },
	{ Nama: 'Citra', 'No. HP': '0857-3333', Kota: 'Medan' },
	{ Nama: 'Dewi', 'No. HP': '0878-4444', Kota: 'Malang' }
];
scene('dedupe', async (h) => {
	const p = h.page;
	const id = await h.make(flow('Bersihkan daftar pelanggan', [n('m', 'Manual Trigger', 'manual', 0, 0), n('c', 'Daftar pelanggan', 'jsCode', 220, 0, { mode: 'runOnceForAllItems', jsCode: `return ${JSON.stringify(ROWS)}.map((json) => ({ json }))` }), n('r', 'Remove Duplicates', 'removeDuplicates', 440, 0, { compare: 'selectedFields', fieldsToCompare: 'No. HP' }), n('s', 'Kirim pesan', 'noOp', 660, 0)], [wire('m', 'c'), wire('c', 'r'), wire('r', 's')]));
	await h.open(id);
	await p.getByTestId('toolbar-run').click();
	await p.waitForTimeout(2500);
	await h.step('close the notice', async () => { await p.getByRole('button', { name: /close|dismiss/i }).first().click({ timeout: 1500 }); });
	await h.node('r').click();
	await p.waitForTimeout(700);
	await h.shot('panel');
	const panel = p.getByRole('region', { name: 'Remove Duplicates properties' });
	h.log(await panel.innerText());
});
