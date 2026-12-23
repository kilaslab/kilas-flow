import type { Locator, Page } from '@playwright/test';
import { Person, phone, slow, test, type Fake } from './person';
import type { E2EServer } from '../helpers/server';

const search = (page: Page) => page.locator('#node-picker-search');
const option = (page: Page, name: RegExp | string) => page.getByRole('option', { name }).first();
const plus = (page: Page) => page.getByRole('button', { name: /^(Add a step after|Tambah langkah setelah)/ }).last();
const region = (page: Page) => page.locator('[data-testid="node-inspector"], aside').last();

async function pick(p: Person, page: Page, trigger: Locator, name: RegExp | string) {
	await p.click(trigger);
	await p.click(page.locator('[data-slot="select-content"]').getByRole('option', { name }).first());
}
async function add(p: Person, page: Page, name: string, query: string, re: RegExp) {
	await p.step(`${name}-plus`, () => p.click(plus(page)));
	await p.step(`${name}-search`, () => p.type(query));
	await p.step(`${name}-pick`, () => p.click(option(page, re)), 1000);
}


test('j1 table first', async ({ browser, server }) => {
	const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'id-ID', timezoneId: 'Asia/Jakarta' });
	const page = await context.newPage();
	const p = new Person(page, 'j1b');
	await p.step('open', () => page.goto(server.baseURL + '/datastores'));
	await p.step('language', () => pick(p, page, page.getByRole('combobox', { name: /Language|Bahasa/ }), /Indonesia/));
	await p.step('table', async () => { await p.click(page.getByRole('button', { name: /Tabel data baru/ }).first()); await p.type('Calon pelanggan'); await p.key('Enter'); }, 1000);
	await p.step('table-open', () => p.click(page.getByRole('link', { name: 'Calon pelanggan' })), 800);
	for (const column of ['nama', 'email', 'whatsapp']) await p.step(`column-${column}`, async () => { await p.click(page.locator('#dashboard-content').getByRole('button', { name: /Tambah kolom/ }).first()); await p.type(column); await p.key('Enter'); }, 900);
	await p.step('workflows', () => p.click(page.getByRole('link', { name: /^(Alur kerja|Otomasi)$/ }).first()));
	await p.step('create', async () => { await p.click(page.getByRole('button', { name: /Alur kerja baru|Otomasi baru/ }).first()); await p.type('Simpan calon pelanggan'); await p.key('Enter'); }, 1500);
	await p.step('form', async () => { await p.click(page.getByRole('button', { name: /langkah .* pertama/ }).first()); await p.type('form'); await p.key('Enter'); }, 1200);
	for (const label of ['Nama lengkap', 'Email', 'Nomor WhatsApp']) await p.step(`field-${label.split(' ')[0]}`, async () => { await p.click(region(page).getByRole('button', { name: /^(Add|Tambah).*(Field|kolom|isian)/i }).first()); await p.click(region(page).getByRole('textbox', { name: /Label/ }).last()); await p.type(label); });
	await p.step('table-node', async () => { await p.click(plus(page)); await p.type('data table'); await p.key('Enter'); }, 1500);
	await p.step('choose', () => pick(p, page, region(page).getByRole('combobox', { name: /Data table/ }).last(), /Calon pelanggan/), 1500);
	await p.step('activate-wants-save', () => p.click(page.getByTestId('toolbar-save')), 1200);
	await p.step('activate', () => p.click(page.getByTestId('editor-active-switch').first()), 1500);
	await p.step('form-node', () => p.click(page.locator('.svelte-flow__node').first()), 1000);
	const url = (await page.getByTestId('webhook-url').first().textContent({ timeout: 3000 }).catch(() => '')) ?? '';
	const visitor = await context.newPage();
	const v = new Person(visitor, 'j1bvisitor');
	const submit = async (n: string) => {
		await v.step(`${n}-open`, () => visitor.goto(new URL(url.trim() || '/x', server.baseURL).toString()));
		await v.step(`${n}-fill`, async () => { const boxes = visitor.locator('input:not([type=hidden])'); const values = ['Rina Wati', 'rina@example.com', '0812000111']; for (let i = 0; i < Math.min(3, await boxes.count()); i += 1) await boxes.nth(i).fill(values[i]); });
		await v.step(`${n}-submit`, () => v.click(visitor.locator('button').first()), 1500);
	};
	await submit('first');
	const look = async (n: string) => {
		await p.step(`${n}-tables`, () => p.click(page.getByRole('link', { name: /^Tabel data$/ }).first()));
		await p.step(`${n}-rows`, () => p.click(page.getByRole('link', { name: 'Calon pelanggan' })), 900);
		await p.step(`${n}-runs`, () => p.click(page.getByRole('link', { name: /^Eksekusi$/ }).first()), 900);
		await p.step(`${n}-run`, () => p.click(page.locator('tbody tr').first().getByText('Simpan calon pelanggan')), 1500);
	};
	await look('auto');
	await p.step('edit', async () => { await p.click(page.getByRole('link', { name: /^(Alur kerja|Otomasi)$/ }).first()); await p.click(page.getByRole('link', { name: /Simpan calon pelanggan/ }).first()); await p.click(page.locator('.svelte-flow__node').last()); }, 1500);
	await p.step('manual', () => pick(p, page, region(page).getByRole('combobox', { name: /Pemetaan|Mapping/i }).first(), /Manual/), 1500);
	const labels: Record<string, string> = { nama: '["Nama lengkap"]', email: '.Email', whatsapp: '["Nomor WhatsApp"]' };
	for (const column of Object.keys(labels)) await p.step(`map-${column}`, async () => { await p.click(region(page).getByRole('textbox', { name: new RegExp(column, 'i') }).last()); await p.type(`{{$json${labels[column]}`); });
	await p.step('map-save', () => p.click(page.getByTestId('toolbar-save')), 1500);
	await submit('second');
	await look('mapped');
});

test('j3 hosted', async ({ browser, server, fake }) => {
	const page = await (await browser.newContext({ viewport: { width: 1440, height: 900 } })).newPage();
	const p = new Person(page, 'j3b');
	await p.step('open', () => page.goto(server.baseURL + '/app/workflows'));
	await p.step('create', async () => { await p.click(page.getByRole('button', { name: 'New workflow' }).first()); await p.type('Shop assistant'); await p.key('Enter'); }, 1500);
	await p.step('chat', async () => { await p.click(page.getByRole('button', { name: 'Add first workflow step' }).first()); await p.type('chat'); await p.key('Enter'); }, 1200);
	await p.step('agent', async () => { await p.click(plus(page)); await p.type('agent'); await p.key('Enter'); }, 1200);
	const fit = () => p.click(page.getByRole('button', { name: 'Fit View' }).first());
	await p.step('model', async () => { await fit(); await p.click(page.getByRole('button', { name: 'Add a Chat Model to AI Agent' })); await p.click(option(page, /OpenAI-Compatible/)); }, 1200);
	await p.step('model-base', async () => { await p.click(region(page).getByRole('textbox', { name: /Base URL/i }).first()); await page.keyboard.press('Control+A'); await p.type(`${fake.origin}/v1`); }, 1500);
	await p.step('memory', async () => { await fit(); await page.waitForTimeout(500); await p.click(page.getByRole('button', { name: 'Add a Memory to AI Agent' })); await p.click(option(page, /Simple Memory/)); }, 1000);
	await p.step('tool', async () => { await fit(); await page.waitForTimeout(500); await p.click(page.getByRole('button', { name: 'Add a Tools to AI Agent' })); await p.type('calc'); await p.key('Enter'); }, 1000);
	await p.step('tool-describe', async () => { await p.click(region(page).getByRole('textbox', { name: 'Tool description' })); await p.type('does arithmetic'); });
	await p.step('send', async () => { await p.click(page.getByTestId('workflow-chat-button').first()); await p.type('What is 17 times 23?'); await p.key('Enter'); }, 3500);
	await p.step('send-2', async () => { await p.type('Thanks and hello again'); await p.key('Enter'); }, 3000);
	await p.step('public', async () => { await p.click(page.locator('.svelte-flow__node').filter({ hasText: 'When chat message' }).first()); await p.click(page.getByRole('switch', { name: 'Make chat public' })); await p.click(page.getByTestId('toolbar-save')); }, 1500);
	await p.step('activate', () => p.click(page.getByTestId('editor-active-switch').first()), 3000);
	p.log(`address after activation: ${await page.getByTestId('webhook-url').first().textContent({ timeout: 1500 }).catch(() => 'NONE')}`);
	await p.step('reselect', async () => { await p.click(page.locator('.svelte-flow__node').filter({ hasText: 'AI Agent' }).first()); await p.click(page.locator('.svelte-flow__node').filter({ hasText: 'When chat message' }).first()); }, 1500);
	const url = await page.getByTestId('webhook-url').first().textContent({ timeout: 3000 }).catch(() => null);
	p.log(`address after selecting again: ${url}`);
	if (url) {
		await p.step('hosted', () => page.goto(new URL(url.trim(), server.baseURL).toString()), 1500);
		await p.step('hosted-send', async () => { await p.click(page.locator('textarea.kf-input')); await p.type('What is 17 times 23?'); await p.key('Enter'); }, 3000);
	}
});

test('j3 keys', async ({ browser, server, fake }) => {
	const page = await (await browser.newContext({ viewport: { width: 1440, height: 900 } })).newPage();
	const p = new Person(page, 'j3keysb');
	const focused = () => page.evaluate(() => { const e = document.activeElement as HTMLElement | null; return !e || e === document.body ? 'BODY' : `${e.tagName.toLowerCase()}[${(e.getAttribute('aria-label') ?? (e as HTMLInputElement).labels?.[0]?.textContent ?? e.textContent ?? '').trim().replace(/\s+/g, ' ').slice(0, 50)}]`; });
	const tabTo = async (re: RegExp, max = 60, key = 'Tab') => {
		const path: string[] = [];
		for (let i = 0; i < max; i += 1) { await p.key(key); const at = await focused(); path.push(at); if (re.test(at)) { p.log(`   ${key} x${i + 1} -> ${at}`); return; } }
		p.log(`   NOT REACHED ${re} in ${max}: ${path.join(' > ').slice(0, 1200)}`);
		throw new Error(`not reached ${re}`);
	};
	await p.step('open', () => page.goto(server.baseURL + '/app/workflows'));
	await p.step('create', async () => { await tabTo(/New workflow/); await p.key('Enter'); await page.waitForTimeout(400); await p.type('Keyboard only'); await p.key('Enter'); }, 1500);
	await p.step('chat', async () => { await p.key('Tab'); await page.waitForTimeout(500); await p.type('chat message'); await p.key('Enter'); }, 1200);
	await p.step('agent', async () => { await p.key('Tab'); await page.waitForTimeout(500); await p.type('ai agent'); await p.key('Enter'); }, 1200);
	await p.step('slot-enter', async () => { await tabTo(/Add a Chat Model/, 80); await p.key('Enter'); }, 900);
	p.log(`   focus when the picker is open from the slot: ${await focused()}`);
	await p.step('slot-pick', async () => { if (!/Search/.test(await focused())) await tabTo(/Search/, 80); await p.type('compat'); await p.key('Enter'); }, 1200);
	p.log(`   focus after the model: ${await focused()}`);
	await p.step('model-base', async () => { await tabTo(/Base URL$|^input\[Base URL/, 60); await page.keyboard.press('Control+A'); await p.type(`${fake.origin}/v1`); }, 1000);
	await p.step('save', () => p.key('Control+s'), 1200);
	await p.step('run', () => p.key('Control+Enter'), 1000);
	p.log(`   focus after the run key: ${await focused()}`);
	await p.step('say', async () => { if (/textarea|chat|message/i.test(await focused())) { await p.type('hello'); await p.key('Enter'); } }, 3000);
});
