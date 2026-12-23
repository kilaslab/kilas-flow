import { readFile } from 'node:fs/promises';
import type { Page } from '@playwright/test';
import { installAxe, scan } from '../helpers/axe';
import { usedWithoutSignIn } from '../helpers/owner';
import { createWorkflow, manualWorkflowDocument } from '../helpers/seed';
import { startServer } from '../helpers/server';
import { audit, expect, prepare, settle, shot, tabOrder, test, write } from './lib';

const LOOKS = [
	{ tag: 'light-en', theme: 'light', locale: 'en', width: 1440, height: 900 },
	{ tag: 'dark-id', theme: 'dark', locale: 'id', width: 1440, height: 900 },
	{ tag: 'phone-light-id', theme: 'light', locale: 'id', width: 390, height: 844 },
	{ tag: 'phone-dark-en', theme: 'dark', locale: 'en', width: 360, height: 640 }
] as const;
const out: Record<string, any> = {};
async function look(page: Page, name: string) {
	await settle(page);
	await shot(page, name, { png: true, fullPage: false });
	out[name] = { axe: (await scan(page)).map((v: any) => `${v.impact} ${v.rule}: ${v.nodes.slice(0, 4).join(' || ')}`), audit: await audit(page), lang: await page.evaluate(() => document.documentElement.lang), title: await page.title(), focus: await page.evaluate(() => document.activeElement?.id || document.activeElement?.tagName) };
}



for (const l of LOOKS) {
	test(`owner ${l.tag}`, async ({ browser }) => {
		const server = await startServer({ signIn: 'auto' });
		const context = await browser.newContext({ viewport: { width: l.width, height: l.height }, extraHTTPHeaders: l.tag.startsWith('phone') ? { 'X-Forwarded-For': '203.0.113.9' } : {} });
		const page = await context.newPage();
		await installAxe(page);
		const errors = await prepare(page, l);
		await page.goto(server.baseURL);
		await page.locator('#setup-email').waitFor();
		await look(page, `${l.tag}/1-setup`);
		out[`${l.tag}/tabs`] = await tabOrder(page, 7);
		await page.locator('main button[type=submit]').click();
		await look(page, `${l.tag}/2-setup-empty`);
		await page.locator('#setup-email').fill('not-an-address');
		await page.locator('#setup-password').fill('correct horse battery');
		if (await page.locator('#setup-code').count()) await page.locator('#setup-code').fill('AAAA-AAAA-AAAA-AAAA');
		await page.locator('main button[type=submit]').click(); await page.waitForTimeout(600);
		await look(page, `${l.tag}/3-setup-wrong`);
		await page.locator('#setup-email').fill('ayu@example.com');
		if (await page.locator('#setup-code').count()) {
			await page.locator('main button[type=submit]').click(); await page.waitForTimeout(600);
			await look(page, `${l.tag}/4-setup-wrong-code`);
			const code = /\/setup#([A-Z0-9-]+)/.exec(await readFile(server.logPath, 'utf8'))![1];
			await page.locator('#setup-code').fill(code);
		}
		await page.locator('main button[type=submit]').click();
		await expect(page).toHaveURL(/\/app\/workflows$/, { timeout: 20000 });
		await look(page, `${l.tag}/5-in`);
		await page.goto(`${server.baseURL}/settings`); await look(page, `${l.tag}/6-settings`);
		await context.clearCookies();
		await page.goto(`${server.baseURL}/executions?status=error`);
		await page.locator('#login-email').waitFor();
		await look(page, `${l.tag}/7-login`);
		out[`${l.tag}/login-url`] = page.url();
		await page.locator('main button[type=submit]').click(); await look(page, `${l.tag}/8-login-empty`);
		await page.locator('#login-email').fill('ayu@example.com'); await page.locator('#login-password').fill('wrong password');
		await page.keyboard.press('Enter'); await page.waitForTimeout(800); await look(page, `${l.tag}/9-login-wrong`);
		await page.locator('#login-password').fill('correct horse battery'); await page.keyboard.press('Enter');
		await page.waitForTimeout(1500); out[`${l.tag}/after-login`] = page.url();
		// The session ends while the editor is open.
		const w = await page.evaluate(async (doc) => { const r = await fetch('/api/v1/workflows', { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify(doc) }); return { status: r.status, body: await r.json() }; }, manualWorkflowDocument('Daily stock report'));
		out[`${l.tag}/created`] = w.status;
		if (w.body?.id) {
			await page.goto(`${server.baseURL}/app/workflows/${w.body.id}`); await settle(page);
			await context.clearCookies();
			await page.keyboard.press('ControlOrMeta+s'); await page.waitForTimeout(1200);
			out[`${l.tag}/editor-signed-out`] = page.url(); await look(page, `${l.tag}/10-editor-signed-out`);
		}
		out[`${l.tag}/errors`] = errors;
		write(`${l.tag}/facts`, out);
		await context.close(); await server.close();
	});
	test(`upgraded ${l.tag}`, async ({ browser }) => {
		const before = await startServer();
		await createWorkflow(before.baseURL, manualWorkflowDocument('Daily stock report'));
		await before.close(); usedWithoutSignIn(before.dataDir);
		const server = await startServer({ signIn: 'auto', dataDir: before.dataDir });
		const page = await (await browser.newContext({ viewport: { width: l.width, height: l.height } })).newPage();
		await installAxe(page); await prepare(page, l);
		await page.goto(`${server.baseURL}/app/workflows`); await settle(page);
		await look(page, `${l.tag}/20-invite`);
		await page.goto(`${server.baseURL}/setup`); await page.locator('#setup-email').waitFor(); await look(page, `${l.tag}/21-setup-upgraded`);
		write(`${l.tag}/facts-upgraded`, out);
		await server.close();
	});
}
