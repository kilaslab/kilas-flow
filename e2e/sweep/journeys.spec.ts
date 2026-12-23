import type { Page } from '@playwright/test';
import { Person, phone, slow, test, type Fake } from './person';
import type { E2EServer } from '../helpers/server';

const search = (page: Page) => page.getByRole('combobox', { name: /Search nodes|Cari node/ });

test('j1 non-developer, Indonesian', async ({ browser, server }) => {
	const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'id-ID', timezoneId: 'Asia/Jakarta', permissions: ['clipboard-read', 'clipboard-write'] });
	const page = await context.newPage();
	const p = new Person(page, 'j1');
	await p.step('open', () => page.goto(server.baseURL + '/'));
	await p.step('settings', () => p.click(page.getByRole('link', { name: /Settings|Pengaturan/ }).first()));
	await p.step('language', () => p.click(page.getByRole('button', { name: /Bahasa Indonesia/ }).or(page.getByRole('radio', { name: /Bahasa Indonesia/ })).or(page.getByText('Bahasa Indonesia')).first()));
	await p.step('overview', () => p.click(page.getByRole('link', { name: /Overview|Ringkasan/ }).first()));
	await p.step('workflows', () => p.click(page.getByRole('link', { name: /Workflows|Alur kerja|Otomasi/ }).first()));
	await p.step('new', () => p.click(page.getByRole('button', { name: /New workflow|Alur kerja baru|Otomasi baru/ }).first()));
	await p.step('name', () => p.type('Simpan calon pelanggan'));
	await p.step('create', () => p.key('Enter'), 1500);
	await p.step('add-first', () => p.click(page.getByRole('button', { name: /Add first|langkah .* pertama/ }).first()));
	await p.step('search-formulir', () => p.type('formulir'));
	await p.step('search-form', async () => { await search(page).fill('form'); });
	await p.step('pick-form', () => p.key('Enter'), 1200);
	await p.step('scroll-panel', async () => { await page.mouse.move(700, 600); await page.mouse.wheel(0, 700); });
	await p.step('escape', () => p.key('Escape'));
	await p.step('data-tables', () => p.click(page.getByRole('link', { name: /Data tables|Tabel data|Datastore/ }).first()));
	await p.step('data-tables-2', () => page.goto(server.baseURL + '/datastores'));
	await p.step('data-new', () => p.click(page.getByRole('button', { name: /New|Baru|Buat/ }).first()));
});

async function j2start(p: Person, page: Page, server: E2EServer, fake: Fake) {
	await p.step('open', () => page.goto(server.baseURL + '/'));
	await p.step('get-started', () => p.click(page.getByRole('link', { name: 'Go to workflows' }).or(page.getByRole('button', { name: 'Go to workflows' })).first()));
	await p.step('new', () => p.click(page.getByRole('button', { name: 'New workflow' }).first()));
	await p.step('name', () => p.type('Order triage'));
	await p.step('create', () => p.click(page.getByRole('button', { name: 'Create workflow' })), 1500);
	await p.step('add-first', () => p.click(page.getByRole('button', { name: 'Add first workflow step' }).first()));
	await p.step('search-webhook', async () => { await search(page).fill('webhook'); });
	await p.step('pick-webhook', () => p.click(page.getByRole('option', { name: /^Webhook/ }).first()), 1200);
	await p.step('close-panel', () => p.key('Escape'));
	await p.step('plus', () => p.click(page.locator('.svelte-flow__node').first().getByRole('button', { name: /Add/ }).first()));
	await p.step('search-http', async () => { await search(page).fill('http'); });
	await p.step('pick-http', () => p.click(page.getByRole('option', { name: /^HTTP Request/ }).first()), 1200);
	await p.step('url', async () => { await p.click(page.getByRole('textbox', { name: /^URL/ }).first()); await p.type(`${fake.origin}/customers/42`); });
	await p.step('execute-step', () => p.click(page.getByRole('button', { name: /Execute step|Test step|Execute node/ }).first()), 2500);
	await p.step('escape2', () => p.key('Escape'));
	await p.step('execute', () => p.click(page.getByTestId('canvas-execute').first()), 2500);
}

test('j2 developer', async ({ browser, server, fake }) => {
	const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, permissions: ['clipboard-read', 'clipboard-write'] });
	const page = await context.newPage();
	await j2start(new Person(page, 'j2'), page, server, fake);
});
test('j2 phone', async ({ browser, server, fake }) => {
	const context = await phone(browser);
	const page = await context.newPage();
	await j2start(new Person(page, 'j2phone'), page, server, fake);
});
test('j2 slow', async ({ browser, server, fake }) => {
	const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
	const page = await context.newPage();
	await slow(page);
	await j2start(new Person(page, 'j2slow'), page, server, fake);
});

test('j3 AI builder', async ({ browser, server }) => {
	const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, permissions: ['clipboard-read', 'clipboard-write'] });
	const page = await context.newPage();
	const p = new Person(page, 'j3');
	await p.step('open', () => page.goto(server.baseURL + '/app/workflows'));
	await p.step('new', () => p.click(page.getByRole('button', { name: 'New workflow' }).first()));
	await p.step('name', () => p.type('Shop assistant'));
	await p.step('create', () => p.key('Enter'), 1500);
	await p.step('add-first', () => p.click(page.getByRole('button', { name: 'Add first workflow step' }).first()));
	await p.step('search-chat', async () => { await search(page).fill('chat'); });
	await p.step('pick-chat', () => p.click(page.getByRole('option', { name: /Chat Trigger|chat message/i }).first()), 1200);
	await p.step('escape', () => p.key('Escape'));
	await p.step('plus', () => p.click(page.locator('.svelte-flow__node').first().getByRole('button', { name: /Add/ }).first()));
	await p.step('search-agent', async () => { await search(page).fill('agent'); });
	await p.step('pick-agent', () => p.click(page.getByRole('option', { name: /AI Agent/ }).first()), 1200);
	await p.step('scroll', async () => { await page.mouse.move(720, 600); await page.mouse.wheel(0, 700); });
	await p.step('escape2', () => p.key('Escape'));
	await p.step('open-chat', () => p.click(page.getByTestId('workflow-chat-button').first()));
	await p.step('send', async () => { await p.type('hello'); await p.key('Enter'); }, 2500);
	await p.step('sample', () => page.goto(server.baseURL + '/app/workflows'));
});
