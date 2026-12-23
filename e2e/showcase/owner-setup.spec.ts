import { readFile, mkdir } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import type { BrowserContextOptions, Page } from '@playwright/test';

import { expect, test } from '../fixtures';
import { usedWithoutSignIn } from '../helpers/owner';
import { createWorkflow, manualWorkflowDocument } from '../helpers/seed';
import { startServer } from '../helpers/server';

// The first visit to a new server, and the invitation on one that ran without
// a sign-in before it was upgraded.

const OUTPUT = join(dirname(fileURLToPath(import.meta.url)), 'output');

async function shoot(page: Page, name: string): Promise<void> {
	await mkdir(OUTPUT, { recursive: true });
	await page.evaluate(() => document.fonts.ready);
	await page.waitForTimeout(600);
	await page.screenshot({ path: join(OUTPUT, `${name}.png`) });
}

const setupHeading = (page: Page) => page.getByRole('heading', { level: 1 });

test('71 the first visit to a server without sign-in', async ({ page, server }) => {
	await page.goto(server.baseURL);
	await expect(page.locator('[data-dashboard-shell]')).toBeVisible();
	await shoot(page, '71-first-visit-without-sign-in');
});

test('72 the first visit to a new server', async ({ browser }) => {
	const server = await startServer({ signIn: 'auto' });
	try {
		// The theme and the language are what this browser chose before: the app
		// reads neither from the operating system.
		const visits: Record<string, BrowserContextOptions & { stored?: Record<string, string> }> = {
			'72-owner-setup': {},
			'73-owner-setup-light': { stored: { 'kilasflow.theme': 'light' } },
			'74-owner-setup-phone': { viewport: { width: 390, height: 844 } },
			'75-owner-setup-indonesian': { stored: { 'kilasflow.locale': 'id' } },
			// As a visitor from another computer sees it.
			'76-owner-setup-code': { extraHTTPHeaders: { 'X-Forwarded-For': '203.0.113.9' } }
		};
		for (const [name, { stored = {}, ...options }] of Object.entries(visits)) {
			const context = await browser.newContext(options);
			await context.addInitScript((entries) => {
				for (const [key, value] of Object.entries(entries)) localStorage.setItem(key, value);
			}, stored);
			const page = await context.newPage();
			await page.goto(server.baseURL);
			await expect(page).toHaveURL(/\/setup/);
			await expect(setupHeading(page)).toBeVisible();
			await shoot(page, name);
			await context.close();
		}

		const context = await browser.newContext();
		const page = await context.newPage();
		await page.goto(server.baseURL);
		await expect(page).toHaveURL(/\/setup/);
		await page.getByLabel('Email', { exact: true }).fill('ayu@example.com');
		await page.getByLabel('Password', { exact: true }).fill('correct horse battery');
		await page.getByRole('button', { name: 'Create account', exact: true }).click();
		await expect(page).toHaveURL(/\/app\/workflows$/);
		await shoot(page, '77-owner-signed-in');
		// Off the app first: without the cookie its own way to the sign-in page
		// could cut the navigation below.
		await page.goto('about:blank');
		await context.clearCookies();
		await page.goto(server.baseURL);
		await expect(page).toHaveURL(/\/login/);
		await expect(setupHeading(page)).toBeVisible();
		await shoot(page, '78-sign-in');
		await context.close();
	} finally {
		await server.close();
	}
});

test('79 a server that ran without a sign-in, after the upgrade', async ({ page }) => {
	const before = await startServer();
	await createWorkflow(before.baseURL, manualWorkflowDocument('Daily stock report'));
	await createWorkflow(before.baseURL, manualWorkflowDocument('New order to the kitchen'));
	await before.close();
	usedWithoutSignIn(before.dataDir);
	const server = await startServer({ signIn: 'auto', dataDir: before.dataDir });
	try {
		await page.goto(`${server.baseURL}/app/workflows`);
		await expect(page.getByRole('complementary', { name: 'Create the owner account' })).toBeVisible();
		await shoot(page, '79-owner-invitation');
		await page.goto(`${server.baseURL}/settings`);
		await expect(page.locator('[data-dashboard-shell]')).toBeVisible();
		await shoot(page, '80-settings-without-sign-in');
		const link = /http:\S+\/setup#[A-Z0-9-]+/.exec(await readFile(server.logPath, 'utf8'))?.[0];
		await page.goto(link ?? `${server.baseURL}/setup`);
		await expect(setupHeading(page)).toBeVisible();
		await shoot(page, '81-owner-setup-upgraded');
	} finally {
		await server.close();
	}
});
