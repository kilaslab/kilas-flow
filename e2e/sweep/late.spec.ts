import { installAxe, scan } from '../helpers/axe';
import { createWorkflow, manualWorkflowDocument } from '../helpers/seed';
import { audit, prepare, settle, shot, test, write } from './lib';
const LOOKS = [ { tag: 'light-en', theme: 'light', locale: 'en', width: 1440 }, { tag: 'dark-id', theme: 'dark', locale: 'id', width: 1440 }, { tag: 'phone-id', theme: 'light', locale: 'id', width: 390, height: 844 }, { tag: 'phone-en', theme: 'dark', locale: 'en', width: 360, height: 700 } ] as const;
const at = (id: string, name: string, type: string, x: number, parameters: any = {}) => ({ id, name, type: `kilasflow.${type}`, typeVersion: 1, position: { x, y: 0 }, parameters });
const modes = [{ mode: 'everyMinute' }, { mode: 'everyHour', minute: 5 }, { mode: 'everyDay', hour: 9, minute: 0 }, { mode: 'everyWeek', weekday: '1', hour: 9, minute: 0 }, { mode: 'everyMonth', dayOfMonth: 1, hour: 9, minute: 0 }, { mode: 'everyX', value: 5, unit: 'minutes' }, { mode: 'custom', cronExpression: '0 9 * * 1-5' }];
for (const l of LOOKS) {
	test(`refused publish ${l.tag}`, async ({ page, server }) => {
		await installAxe(page); await prepare(page, l);
		const w = await createWorkflow(server.baseURL, manualWorkflowDocument('Order bot'));
		await page.route('**/versions/*/publish', (route) => route.fulfill({ status: 502, contentType: 'application/problem+json', body: JSON.stringify({ title: 'Bad Gateway', status: 502, detail: 'node "Telegram Trigger": telegram refused the webhook: Unauthorized. Check the bot token in the credential, and that this server has a public HTTPS address' }) }));
		await page.goto(`${server.baseURL}/app/workflows/${w.id}`); await settle(page);
		await page.getByRole('button', { name: /^(History|Riwayat)/ }).first().click(); await page.waitForTimeout(700);
		await shot(page, `${l.tag}/version-1`, { png: true });
		const panel = page.getByRole('dialog').last();
		await panel.getByText(/^(Revision|Revisi) 1/).first().click(); await page.waitForTimeout(400);
		await shot(page, `${l.tag}/version-2`, { png: true });
		await page.getByRole('button', { name: /^(Publish|Terbitkan)/ }).first().click(); await page.waitForTimeout(400);
		await shot(page, `${l.tag}/version-3`, { png: true });
		await page.getByRole('button', { name: /^(Publish|Terbitkan)/ }).last().click(); await page.waitForTimeout(900);
		await shot(page, `${l.tag}/version-4-refused`, { png: true });
		write(`${l.tag}/version`, { axe: await scan(page), audit: await audit(page) });
	});
	test(`poll times ${l.tag}`, async ({ page, server }) => {
		await installAxe(page); await prepare(page, { ...l, height: l.width < 500 ? 844 : 1800 });
		const w = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'Feed', settings: {}, connections: [], nodes: [at('rss', 'Feed', 'rssFeedReadTrigger', 0, { feedUrl: 'https://example.com/feed.xml' }), at('all', 'All times', 'rssFeedReadTrigger', 300, { feedUrl: 'https://example.com/feed.xml', pollTimes: { item: modes } })] });
		await page.goto(`${server.baseURL}/app/workflows/${w.id}`); await settle(page);
		await page.locator('.svelte-flow__node[data-id="rss"] .kf-node-tile').click(); await page.waitForTimeout(500);
		await shot(page, `${l.tag}/poll-1-empty`, { png: true });
		await page.getByRole('button', { name: /poll time|waktu/i }).last().click(); await page.waitForTimeout(400);
		await shot(page, `${l.tag}/poll-2-added`, { png: true });
		await page.keyboard.press('Escape'); await page.keyboard.press('Escape');
		await page.goto(`${server.baseURL}/app/workflows/${w.id}`).catch(() => undefined); await settle(page);
		await page.locator('.svelte-flow__node[data-id="all"] .kf-node-tile').click(); await page.waitForTimeout(500);
		await shot(page.getByTestId('node-inspector').or(page.getByRole('dialog')).last(), `${l.tag}/poll-3-all`, { png: true });
		await shot(page, `${l.tag}/poll-4-page`, { png: true });
		write(`${l.tag}/poll`, { axe: await scan(page), audit: await audit(page), text: await page.getByTestId('node-inspector').innerText().catch(() => '') });
	});
}
