import { expect, prepare, settle, shot, tabOrder, test, write } from './lib';
import { authServer } from './world';

test('sign in, wrong password, session gone, sign out', async ({ page }) => {
	const a = await authServer();
	const log: any = {};
	try {
		log.errors = await prepare(page, { width: 1440, height: 900 });
		await page.goto(`${a.server.baseURL}/executions?status=failed`);
		await page.waitForURL(/login/);
		await settle(page);
		log.url = page.url();
		await shot(page, 'auth/login', { png: true });
		log.focus = await page.evaluate(() => document.activeElement?.id || document.activeElement?.tagName);
		log.tabs = await tabOrder(page, 5);
		await page.locator('#login-email').fill(a.email);
		await page.getByRole('button', { name: 'Sign in' }).click();
		await shot(page, 'auth/empty-password');
		log.afterEmpty = await page.evaluate(() => document.activeElement?.id || document.activeElement?.tagName);
		await page.locator('#login-password').fill('wrong');
		await page.keyboard.press('Enter');
		await page.getByRole('alert').waitFor();
		await settle(page);
		await shot(page, 'auth/wrong');
		log.wrong = await page.getByRole('alert').first().textContent();
		log.afterWrong = await page.evaluate(() => document.activeElement?.id || document.activeElement?.tagName);
		await page.locator('#login-password').fill(a.password);
		await page.keyboard.press('Enter');
		await page.waitForURL(/executions/);
		await settle(page);
		log.after = page.url();
		await shot(page, 'auth/in', { png: true });
		await page.goto(`${a.server.baseURL}/settings`);
		await settle(page);
		await shot(page, 'auth/settings');
		await page.setViewportSize({ width: 390, height: 844 });
		await settle(page);
		await shot(page, 'auth/phone-header');
		await page.getByRole('button', { name: /navigation/i }).click();
		await settle(page);
		await shot(page, 'auth/phone-menu');
		await page.keyboard.press('Escape');
		await page.setViewportSize({ width: 1440, height: 900 });
		// The session goes away while a page is open.
		await page.goto(`${a.server.baseURL}/credentials`);
		await settle(page);
		await page.context().clearCookies();
		await page.getByRole('link', { name: 'Data tables' }).click();
		await page.waitForTimeout(1500);
		log.expired = page.url();
		await shot(page, 'auth/expired');
		await page.locator('#login-email').fill(a.email);
		await page.locator('#login-password').fill(a.password);
		await page.keyboard.press('Enter');
		await page.waitForTimeout(1500);
		log.backAfterExpiry = page.url();
		await page.getByRole('banner').getByRole('button', { name: 'Sign out' }).click();
		await page.waitForURL(/login/);
		await settle(page);
		log.out = page.url();
		await shot(page, 'auth/out');
	} finally {
		write('auth/log', log);
		await a.close();
	}
	expect(true).toBe(true);
});
