import { readFile, mkdir } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import type { Page } from '@playwright/test';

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

test('60 the first visit to a server without sign-in', async ({ page, server }) => {
	await page.goto(server.baseURL);
	await expect(page.locator('[data-dashboard-shell]')).toBeVisible();
	await shoot(page, '60-first-visit-without-sign-in');
});

test('61 the first visit to a new server', async ({ browser }) => {
	const server = await startServer({ signIn: 'auto' });
	try {
		for (const [name, options] of Object.entries({
			'61-owner-setup': {},
			'62-owner-setup-dark': { colorScheme: 'dark' as const },
			'63-owner-setup-phone': { viewport: { width: 390, height: 844 } },
			'64-owner-setup-indonesian': { locale: 'id-ID' },
			// As a visitor from another computer sees it.
			'65-owner-setup-code': { extraHTTPHeaders: { 'X-Forwarded-For': '203.0.113.9' } }
		})) {
			const context = await browser.newContext({ colorScheme: 'light', ...options });
			const page = await context.newPage();
			await page.goto(server.baseURL);
			await expect(page).toHaveURL(/\/setup/);
			await expect(setupHeading(page)).toBeVisible();
			await shoot(page, name);
			await context.close();
		}

		const context = await browser.newContext({ colorScheme: 'light' });
		const page = await context.newPage();
		await page.goto(server.baseURL);
		await expect(page).toHaveURL(/\/setup/);
		await page.getByLabel('Email', { exact: true }).fill('ayu@example.com');
		await page.getByLabel('Password', { exact: true }).fill('correct horse battery');
		await page.getByRole('button', { name: 'Create account', exact: true }).click();
		await expect(page).toHaveURL(/\/app\/workflows$/);
		await shoot(page, '66-owner-signed-in');
		await context.clearCookies();
		await page.goto(server.baseURL);
		await expect(page).toHaveURL(/\/login/);
		await expect(setupHeading(page)).toBeVisible();
		await shoot(page, '67-sign-in');
		await context.close();
	} finally {
		await server.close();
	}
});

test('68 a server that ran without a sign-in, after the upgrade', async ({ page }) => {
	const before = await startServer();
	await createWorkflow(before.baseURL, manualWorkflowDocument('Daily stock report'));
	await createWorkflow(before.baseURL, manualWorkflowDocument('New order to the kitchen'));
	await before.close();
	usedWithoutSignIn(before.dataDir);
	const server = await startServer({ signIn: 'auto', dataDir: before.dataDir });
	try {
		await page.goto(`${server.baseURL}/app/workflows`);
		await expect(page.getByRole('complementary', { name: 'Create the owner account' })).toBeVisible();
		await shoot(page, '68-owner-invitation');
		await page.goto(`${server.baseURL}/settings`);
		await expect(page.locator('[data-dashboard-shell]')).toBeVisible();
		await shoot(page, '69-settings-without-sign-in');
		const link = /http:\S+\/setup#[A-Z0-9-]+/.exec(await readFile(server.logPath, 'utf8'))?.[0];
		await page.goto(link ?? `${server.baseURL}/setup`);
		await expect(setupHeading(page)).toBeVisible();
		await shoot(page, '70-owner-setup-upgraded');
	} finally {
		await server.close();
	}
});
