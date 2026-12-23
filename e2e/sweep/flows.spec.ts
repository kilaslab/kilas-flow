import type { Page } from '@playwright/test';
import { pickOption } from '../helpers/styled-select';
import { frames, perf, prepare, settle, shot, tabOrder, write } from './lib';
import { test } from './world';

const focus = (page: Page) => page.evaluate(() => { const e = document.activeElement as HTMLElement | null; return e ? `${e.tagName.toLowerCase()}#${e.id}[${(e.getAttribute('aria-label') ?? e.textContent ?? '').trim().slice(0, 50)}]` : 'none'; });
const scroll = (page: Page) => page.evaluate(() => Math.round(scrollY));

function recorder(page: Page, area: string) {
	const log: any[] = [];
	return {
		log,
		async step(name: string, act: () => Promise<unknown>, options: { full?: boolean; png?: boolean; wait?: number } = {}) {
			await perf(page).catch(() => undefined);
			const before = await scroll(page).catch(() => 0);
			const t = Date.now();
			let result: unknown;
			let error: string | undefined;
			try { result = await act(); } catch (cause) { error = String(cause).split('\n').slice(0, 3).join(' | ').slice(0, 300); }
			const ms = Date.now() - t;
			await page.waitForTimeout(options.wait ?? 350);
			const p = await perf(page).catch(() => ({ long: [], shift: [], event: [] }));
			log.push({ name, ms, error, result, focus: await focus(page).catch(() => ''), scroll: `${before}->${await scroll(page).catch(() => 0)}`, toast: await page.locator('[data-sonner-toast]').allTextContents().catch(() => []), alerts: await page.locator('[role="alert"]').allTextContents().catch(() => []), shift: +p.shift.reduce((a: number, s: any) => a + s.value, 0).toFixed(4), who: p.shift.slice(0, 3), long: p.long, slow: p.event.filter((e: any) => e.ms > 100).slice(0, 5) });
			await shot(page, `${area}/${String(log.length).padStart(2, '0')}-${name}`, options).catch(() => undefined);
		},
		save: () => write(`${area}/log`, log)
	};
}
const open = async (page: Page, url: string) => { await page.goto(url); await settle(page); };
const button = (page: Page, name: string | RegExp) => page.getByRole('button', { name, exact: typeof name === 'string' });
/** Everything the list shows between an action and its end, sampled each frame: is it replaced by a skeleton? */
const watchSkeleton = (page: Page) => page.evaluate(() => { const w = window as any; w.__sk = 0; w.__skOn = true; const tick = () => { if (document.querySelector('.kf-skeleton')) w.__sk += 1; if (w.__skOn) requestAnimationFrame(tick); }; tick(); });
const skeletonFrames = (page: Page) => page.evaluate(() => { const w = window as any; w.__skOn = false; return w.__sk as number; });
const slowApi = (page: Page, pattern: string, ms: number) => page.route(pattern, async (route) => { await new Promise((r) => setTimeout(r, ms)); await route.continue().catch(() => undefined); });

test('workflows big', async ({ page, big }) => {
	const errors = await prepare(page);
	const r = recorder(page, 'wf-big');
	await open(page, `${big.base}/app/workflows`);
	const search = page.getByRole('searchbox', { name: 'Search' });
	await r.step('type-search', async () => { await search.pressSequentially('invoices', { delay: 40 }); return page.url(); });
	await r.step('no-match', async () => { await search.fill('zzzz'); });
	await r.step('clear-filters', () => button(page, 'Clear search and filters').click());
	await r.step('scroll', () => frames(page, async () => { for (let i = 0; i < 12; i += 1) { await page.mouse.wheel(0, 200); await page.waitForTimeout(40); } }));
	await r.step('next-page-bottom', async () => { await button(page, 'Next').last().click(); return page.url(); });
	await r.step('open-row', async () => { await page.locator('main ul li a').nth(3).click(); await page.waitForURL(/workflows\/wf_/); });
	await r.step('back', async () => { await page.goBack(); await page.locator('main ul li a').first().waitFor(); return page.url(); });
	await r.step('state-draft', () => pickOption(page, page.getByLabel('State'), 'Draft'));
	await r.step('state-open', () => page.getByLabel('Sort').click());
	await page.keyboard.press('Escape');
	await r.step('reload', async () => { await page.reload(); await page.locator('main ul li a').first().waitFor(); return page.url(); });
	r.log.push({ errors });
	r.save();
});

test('workflows small', async ({ page, small }) => {
	await prepare(page);
	const r = recorder(page, 'wf');
	await open(page, `${small.base}/app/workflows`);
	r.log.push({ tabs: await tabOrder(page, 26) });
	const row = page.locator('main ul li').nth(3);
	await r.step('row-hover', () => row.hover());
	await r.step('row-menu', () => row.getByRole('button', { name: /Actions for/ }).click(), { png: true });
	await r.step('rename-dialog', () => page.getByRole('menuitem', { name: 'Rename' }).click());
	await r.step('rename-save', async () => { await page.getByRole('dialog').getByLabel('Name').fill('Renamed by the sweep'); await page.keyboard.press('Enter'); await page.getByRole('dialog').waitFor({ state: 'hidden' }); });
	await r.step('activate-ok', () => page.getByTestId('workflow-active-switch').first().click());
	await r.step('activate-draft-fails', async () => { const manual = page.locator('main ul li', { hasText: 'Renamed by the sweep' }); await manual.getByTestId('workflow-active-switch').click(); });
	await r.step('delete-dialog', async () => { await page.locator('main ul li').nth(5).getByRole('button', { name: /Actions for/ }).click(); await page.getByRole('menuitem', { name: 'Delete' }).click(); });
	await r.step('delete', async () => { await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click(); await page.getByRole('dialog').waitFor({ state: 'hidden' }); });
	await r.step('select-two', async () => { await page.locator('main ul li input[type=checkbox]').nth(1).check(); await page.locator('main ul li input[type=checkbox]').nth(2).check(); }, { png: true });
	await r.step('bulk-activate', () => button(page, 'Activate').click());
	await r.step('bulk-delete-dialog', async () => { if (await button(page, 'Clear').count() === 0) await page.locator('main ul li input[type=checkbox]').nth(1).check(); await page.locator('main').getByRole('button', { name: 'Delete', exact: true }).click(); });
	await page.keyboard.press('Escape');
	await r.step('new-dialog', () => button(page, /New workflow/).first().click());
	await r.step('new-empty-submit', () => page.keyboard.press('Enter'));
	await page.keyboard.press('Escape');
	await r.step('import-dialog', () => button(page, /Import/).first().click());
	await page.keyboard.press('Escape');
	await r.step('duplicate', async () => { await page.locator('main ul li').nth(4).getByRole('button', { name: /Actions for/ }).click(); await page.getByRole('menuitem', { name: 'Duplicate' }).click(); await page.waitForTimeout(1200); return page.url(); });
	r.save();
});

test('executions', async ({ page, big }) => {
	const errors = await prepare(page);
	const r = recorder(page, 'ex');
	await open(page, `${big.base}/executions`);
	await r.step('refresh', async () => { await watchSkeleton(page); await button(page, 'Refresh').click(); await settle(page); return { skeletonFrames: await skeletonFrames(page) }; });
	await slowApi(page, '**/api/v1/executions?**', 700);
	await r.step('filter-failed-slow', async () => { await watchSkeleton(page); await pickOption(page, page.getByLabel('Status'), 'Failed'); await page.waitForTimeout(300); return page.url(); }, { wait: 50 });
	await page.waitForTimeout(1200);
	await r.step('filter-done', async () => ({ skeletonFrames: await skeletonFrames(page) }), { png: true });
	await page.unrouteAll({ behavior: 'ignoreErrors' });
	await r.step('filter-workflow-open', () => page.getByLabel('Workflow', { exact: true }).click());
	await page.keyboard.press('Escape');
	await r.step('load-more', async () => { await page.getByRole('button', { name: 'Load more' }).click(); await settle(page); return page.locator('main tbody tr').count(); });
	await r.step('open-and-back', async () => { await page.locator('main tbody tr').nth(35).getByTestId('open-execution').click(); await page.waitForURL(/executions\/exec/); await settle(page); await page.goBack(); await settle(page); return { url: page.url(), rows: await page.locator('main tbody tr').count() }; });
	await r.step('select', async () => { await page.locator('main tbody input[type=checkbox]').nth(1).check(); await page.locator('main tbody input[type=checkbox]').nth(2).check(); }, { png: true });
	await r.step('delete-dialog', () => page.getByTestId('delete-selected-executions').click());
	await r.step('delete', async () => { await page.getByRole('dialog').getByRole('button', { name: /^Delete/ }).click(); await page.getByRole('dialog').waitFor({ state: 'hidden' }); });
	await r.step('retry-menu', () => page.getByTestId('execution-actions').first().click(), { png: true });
	await r.step('retry', async () => { await watchSkeleton(page); await page.getByRole('menuitem', { name: /original/ }).click(); await page.waitForTimeout(600); return { skeletonFrames: await skeletonFrames(page) }; });
	await r.step('dates', async () => { await page.locator('#execution-from').fill('2026-12-20'); await page.locator('#execution-to').fill('2026-12-19'); });
	await r.step('date-focus', () => page.locator('#execution-from').click());
	await r.step('custom-bad', async () => { await page.locator('#execution-custom-data').fill('nokey'); await page.keyboard.press('Enter'); });
	await r.step('clear', () => button(page, 'Clear filters').first().click());
	await r.step('empty-filter', async () => { await page.locator('#execution-custom-data').fill('customer=nobody'); await page.keyboard.press('Enter'); await settle(page); });
	r.log.push({ errors });
	r.save();
});

test('executions live', async ({ page, small }) => {
	await prepare(page);
	const r = recorder(page, 'live');
	await open(page, `${small.base}/executions`);
	await page.mouse.wheel(0, 300);
	const run = () => fetch(`${small.base}/api/v1/workflows/${small.runs.okWorkflow}/run`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: '{}' });
	await r.step('new-runs-arrive', async () => { for (let i = 0; i < 6; i += 1) { await run(); await page.waitForTimeout(1500); } }, { wait: 3000 });
	await r.step('poll-idle-requests', async () => { let n = 0; page.on('request', (q) => { if (q.url().includes('/executions?')) n += 1; }); await page.waitForTimeout(12_000); return n; });
	await r.step('server-away', async () => { await page.route('**/api/v1/**', (route) => route.abort()); await page.waitForTimeout(12_000); });
	await r.step('server-away-refresh', () => button(page, 'Refresh').click());
	await r.step('back-again', async () => { await page.unrouteAll({ behavior: 'ignoreErrors' }); await page.waitForTimeout(8000); });
	r.save();
});

test('execution detail', async ({ page, small }) => {
	await prepare(page);
	const r = recorder(page, 'detail');
	await open(page, `${small.base}/executions/${small.runs.failed}`);
	await r.step('node-click', async () => { await page.locator('.svelte-flow__node').nth(2).click(); await settle(page); }, { png: true });
	await r.step('node-click-full', async () => undefined, { full: true, ...( { fullPage: true } as any) });
	await r.step('wheel-over-canvas', async () => { const box = await page.locator('.svelte-flow').boundingBox(); await page.mouse.move(box!.x + 200, box!.y + 60); for (let i = 0; i < 6; i += 1) { await page.mouse.wheel(0, 150); await page.waitForTimeout(40); } return scroll(page); });
	await r.step('retry-menu', () => page.getByTestId('retry-execution').click());
	await page.keyboard.press('Escape');
	await r.step('delete-dialog', () => page.getByTestId('delete-execution').click());
	await page.keyboard.press('Escape');
	await r.step('delete-esc', async () => undefined);
	await r.step('retry', async () => { await page.getByTestId('retry-execution').click(); await page.getByRole('menuitem', { name: /original/ }).click(); await page.waitForTimeout(1500); return page.url(); });
	await r.step('debug', async () => { await page.getByTestId('debug-in-editor').click(); await page.waitForTimeout(2500); return page.url(); });
	await open(page, `${small.base}/executions/${small.runs.big}`);
	await r.step('big-node', async () => { await page.locator('.svelte-flow__node').nth(1).click(); await settle(page); });
	await r.step('big-scroll', () => frames(page, async () => { await page.mouse.move(700, 700); for (let i = 0; i < 15; i += 1) { await page.mouse.wheel(0, 300); await page.waitForTimeout(40); } }));
	await open(page, `${small.base}/executions/exec_nope`);
	await r.step('not-found', async () => undefined);
	r.save();
});

test('grid', async ({ page, small }) => {
	const errors = await prepare(page);
	const r = recorder(page, 'grid');
	await open(page, `${small.base}/datastores/${small.tables.orders}`);
	r.log.push({ tabs: await tabOrder(page, 30) });
	await open(page, `${small.base}/datastores/${small.tables.orders}`);
	await r.step('load-more', async () => { for (let i = 0; i < 3; i += 1) { await button(page, 'Load more').click(); await settle(page); } return page.locator('main tbody tr').count(); });
	const cell = page.locator('main tbody tr').nth(50).locator('td').nth(2);
	await r.step('cell-edit', () => cell.getByRole('button').click(), { png: true });
	await r.step('cell-save', async () => { await watchSkeleton(page); await page.keyboard.press('Control+A'); await page.keyboard.type('Edited name'); await page.keyboard.press('Enter'); await settle(page); return { skeletonFrames: await skeletonFrames(page), rows: await page.locator('main tbody tr').count() }; });
	await open(page, `${small.base}/datastores/${small.tables.orders}`);
	await r.step('sort', async () => { await watchSkeleton(page); await page.locator('main thead button').filter({ hasText: 'total' }).first().click(); await settle(page); return { skeletonFrames: await skeletonFrames(page) }; }, { png: true });
	await r.step('search', async () => { await page.getByPlaceholder(/Search/i).first().pressSequentially('Kopi', { delay: 60 }); await settle(page); });
	await r.step('search-none', async () => { await page.getByPlaceholder(/Search/i).first().fill('nothing like this'); await page.waitForTimeout(700); });
	await page.getByPlaceholder(/Search/i).first().fill('');
	await r.step('filter-panel', async () => { await button(page, /^Filter/).click(); await page.waitForTimeout(300); await button(page, /Add condition|Add filter/).click().catch(() => undefined); });
	await r.step('add-row', () => button(page, /Add row/).click());
	await page.keyboard.press('Escape');
	await r.step('add-column', () => button(page, /Add column/).click());
	await r.step('add-column-empty', () => page.keyboard.press('Enter'));
	await page.keyboard.press('Escape');
	await r.step('import', () => button(page, /Import/).click());
	await page.keyboard.press('Escape');
	await r.step('export', () => button(page, /Export/).click());
	await page.keyboard.press('Escape');
	await r.step('create-api', () => button(page, /REST API/).click());
	await page.keyboard.press('Escape');
	await r.step('select-row', () => page.getByRole('checkbox', { name: /Select row/ }).first().click());
	await r.step('bool-edit', async () => { await page.locator('main tbody tr').nth(3).locator('td').nth(4).getByRole('button').click(); });
	await page.keyboard.press('Escape');
	await r.step('date-edit', async () => { await page.locator('main tbody tr').nth(3).locator('td').nth(5).getByRole('button').click(); });
	await page.keyboard.press('Escape');
	await r.step('column-menu', () => page.getByRole('button', { name: /^Actions for column/ }).nth(1).click());
	await r.step('column-rename', () => page.getByRole('menuitem', { name: 'Rename column' }).click());
	await page.keyboard.press('Escape');
	await open(page, `${small.base}/datastores/${small.tables.types}`);
	await r.step('types-add-row', () => button(page, /Add row/).click());
	await page.keyboard.press('Escape');
	await r.step('types-options-edit', async () => { await page.locator('main tbody tr').first().locator('td').nth(8).getByRole('button').first().click(); });
	await page.keyboard.press('Escape');
	await page.keyboard.press('Escape');
	await r.step('types-json-edit', async () => { await page.locator('main tbody tr').first().locator('td').nth(9).getByRole('button').first().click(); });
	await page.keyboard.press('Escape');
	await open(page, `${small.base}/datastores/${small.tables.wide}`);
	await r.step('wide-scroll', () => frames(page, async () => { await page.mouse.move(700, 500); for (let i = 0; i < 20; i += 1) { await page.mouse.wheel(250, 0); await page.waitForTimeout(30); } }), { png: true });
	r.log.push({ errors });
	r.save();
});

test('lists and settings', async ({ page, small }) => {
	await prepare(page);
	const r = recorder(page, 'lists');
	await open(page, `${small.base}/schedules`);
	await r.step('schedule-new', async () => { await button(page, 'New schedule').click(); await page.waitForTimeout(700); });
	await r.step('schedule-empty', async () => { await page.getByRole('dialog').getByRole('button', { name: 'Save' }).click(); });
	await r.step('schedule-save', async () => { const d = page.getByRole('dialog'); await d.getByRole('combobox', { name: 'Workflow', exact: true }).click(); await page.getByRole('option').first().click(); await d.getByRole('button', { name: 'Save' }).click(); await d.waitFor({ state: 'hidden' }); });
	await r.step('schedule-tz', async () => { await button(page, /^Edit /).first().click(); await page.waitForTimeout(600); await page.getByRole('dialog').getByRole('combobox', { name: 'Time zone', exact: true }).click(); });
	await open(page, `${small.base}/credentials`);
	await r.step('cred-new', () => button(page, 'New credential').click());
	await r.step('cred-types', () => page.getByRole('dialog').getByRole('combobox').first().click());
	await open(page, `${small.base}/credentials`);
	await r.step('cred-edit', () => page.locator('main ul li').first().getByRole('button', { name: /^Edit/ }).click());
	await open(page, `${small.base}/credentials`);
	await r.step('cred-delete', async () => { await page.locator('main ul li').nth(1).getByRole('button', { name: /Actions/ }).click(); await page.getByRole('menuitem').last().click(); });
	await r.step('cred-delete-500', async () => { await page.route('**/api/v1/credentials/*', (route) => route.request().method() === 'DELETE' ? route.fulfill({ status: 500, contentType: 'application/problem+json', body: JSON.stringify({ title: 'Internal Server Error', status: 500, detail: 'unexpected error occurred' }) }) : route.continue()); await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click(); });
	await page.unrouteAll({ behavior: 'ignoreErrors' });
	await open(page, `${small.base}/datastores`);
	await r.step('table-new', () => button(page, 'New data table').click());
	await r.step('table-create', async () => { await page.keyboard.type('Customers'); await page.keyboard.press('Enter'); await page.getByRole('dialog').waitFor({ state: 'hidden' }); return page.url(); });
	await open(page, `${small.base}/apis`);
	await r.step('api-pick-route', () => page.getByTestId('api-routes').getByRole('button').first().click());
	await r.step('api-1h', async () => { await button(page, /hour/).first().click(); });
	await r.step('ekey-new', () => button(page, 'New endpoint key').click());
	await r.step('ekey-empty', async () => { await page.getByRole('dialog').getByRole('button', { name: /Create/ }).click(); });
	await r.step('ekey-create', async () => { await page.keyboard.type('partner'); await page.getByRole('dialog').getByRole('button', { name: /Create/ }).click(); await page.waitForTimeout(600); });
	await r.step('ekey-copy', async () => { await page.getByRole('dialog').getByRole('button', { name: /Copy/ }).click(); });
	await open(page, `${small.base}/settings`);
	await r.step('key-new', () => button(page, 'New API key').click());
	await r.step('key-create', async () => { await page.keyboard.type('My key'); await page.keyboard.press('Enter'); await page.waitForTimeout(500); });
	await page.keyboard.press('Escape');
	await r.step('key-closed', async () => undefined);
	await r.step('var-bad', async () => { await page.locator('#variable-new-key').fill('1 bad'); await page.keyboard.press('Enter'); });
	await r.step('var-add', async () => { await page.locator('#variable-new-key').fill('GOOD'); await page.locator('#variable-new-value').fill('1'); await page.keyboard.press('Enter'); });
	r.save();
});

test('shell', async ({ page, small }) => {
	await prepare(page);
	const r = recorder(page, 'shell');
	await open(page, `${small.base}/overview`);
	await r.step('collapse', () => button(page, 'Collapse sidebar').click(), { png: true });
	await r.step('collapsed-hover', () => page.locator('aside a').nth(4).hover(), { wait: 900 });
	await r.step('expand', () => button(page, 'Expand sidebar').click());
	await r.step('help', () => page.locator('aside').getByRole('button', { name: 'Help' }).click());
	await r.step('whats-new', () => page.getByRole('menuitem', { name: "What's new" }).click(), { png: true });
	await page.keyboard.press('Escape');
	await r.step('theme', () => page.locator('aside').getByRole('button', { name: /Theme/ }).click());
	await r.step('theme-light', () => page.getByRole('menuitemradio', { name: 'Light' }).click());
	await r.step('locale', () => page.locator('aside').getByRole('combobox').click());
	await r.step('locale-id', async () => { await page.getByRole('option', { name: /Indonesia/ }).click(); await settle(page); });
	for (const path of ['/app/workflows', '/executions', '/schedules', '/credentials', '/datastores', '/apis', '/settings']) await r.step(`nav-${path.replaceAll('/', '')}`, async () => { await page.locator(`aside a[href="${path}"]`).last().click(); await page.waitForLoadState('networkidle'); });
	await page.setViewportSize({ width: 390, height: 844 });
	await settle(page);
	await r.step('phone-menu', () => page.locator('header button').first().click());
	await r.step('phone-nav', async () => { await page.getByRole('dialog').locator('a[href="/executions"]').click(); await settle(page); });
	r.save();
});

test('errors', async ({ page, small }) => {
	await prepare(page);
	const r = recorder(page, 'err');
	const pages = ['/overview', '/app/workflows', '/executions', '/schedules', '/credentials', '/datastores', `/datastores/${small.tables.orders}`, '/apis', '/settings', `/executions/${small.runs.ok}`];
	const fail = (route: any) => route.fulfill({ status: 500, contentType: 'application/problem+json', body: JSON.stringify({ title: 'Internal Server Error', status: 500, detail: 'unexpected error occurred' }) });
	for (const path of pages) {
		await page.unrouteAll({ behavior: 'ignoreErrors' });
		await page.route('**/api/v1/**', (route) => /health|ready/.test(route.request().url()) ? route.continue() : fail(route));
		await r.step(`500${path.replaceAll('/', '-').slice(0, 20)}`, async () => { await page.goto(small.base + path); await settle(page); }, { wait: 4000 });
	}
	for (const path of pages) {
		await page.unrouteAll({ behavior: 'ignoreErrors' });
		await slowApi(page, '**/api/v1/**', 2500);
		await r.step(`slow${path.replaceAll('/', '-').slice(0, 20)}`, async () => { await page.goto(small.base + path, { waitUntil: 'commit' }); await page.waitForTimeout(1500); }, { wait: 10 });
	}
	r.save();
});
