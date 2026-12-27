import { flow, n, scene, wire } from './hunt';

const ROWS = [
	{ Nama: 'Ani', 'No. HP': '0812-1111', Kota: 'Solo' },
	{ Nama: 'Budi', 'No. HP': '0813-2222', Kota: 'Bogor' },
	{ Nama: 'Ani', 'No. HP': '0812-1111', Kota: 'Solo' },
	{ Nama: 'Citra', 'No. HP': '0857-3333', Kota: 'Medan' },
	{ Nama: 'Dewi', 'No. HP': '0878-4444', Kota: 'Malang' }
];
const CASES: [string, unknown][] = [['ekspresi', { mode: 'expression', value: '{{ $json["No. HP"] }}' }], ['salah ketik', 'No HP']];
scene('dedupe', async (h) => {
	const p = h.page;
	for (const locale of ['id', 'en']) {
		await p.addInitScript((value) => localStorage.setItem('kilasflow.locale', value), locale);
		for (const [name, field] of CASES) {
			const id = await h.make(flow(`Bersihkan daftar pelanggan (${name})`, [n('m', 'Manual Trigger', 'manual', 0, 0), n('c', 'Daftar pelanggan', 'jsCode', 220, 0, { mode: 'runOnceForAllItems', jsCode: `return ${JSON.stringify(ROWS)}.map((json) => ({ json }))` }), n('r', 'Remove Duplicates', 'removeDuplicates', 440, 0, { compare: 'selectedFields', fieldsToCompare: field }), n('s', 'Kirim pesan', 'noOp', 660, 0)], [wire('m', 'c'), wire('c', 'r'), wire('r', 's')]));
			await h.open(id);
			await p.waitForTimeout(800);
			await p.getByTestId('toolbar-run').click();
			await p.waitForTimeout(2500);
			await h.shot(`${locale}-${name}-run`);
			await h.step('open the step', async () => { await h.node('r').click({ timeout: 3000 }); });
			await p.waitForTimeout(700);
			await h.shot(`${locale}-${name}-panel`);
			h.log(await p.locator('body').innerText());
		}
	}
});
