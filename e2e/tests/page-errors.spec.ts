// What a person sees when a page cannot be opened: an address that leads
// nowhere, and a click while the server is away (a restart, an upgrade). The
// second used to end on a blank "500 Internal Error" that stayed after the
// server was back.
import { test, expect } from '@playwright/test';

import { startServer } from '../helpers/server';

test('an unknown address names the problem and leads back', async ({ page }) => {
	const server = await startServer();
	try {
		await page.goto(`${server.baseURL}/no/such/page`);
		await expect(page.getByRole('heading', { name: 'This page does not exist' })).toBeVisible();
		await expect(page).toHaveTitle('This page does not exist · KilasFlow');
		await page.getByRole('link', { name: 'Back to workflows' }).click();
		await expect(page.getByRole('heading', { name: 'Workflows', exact: true })).toBeVisible();
	} finally {
		await server.close();
	}
});

test('a click while the server restarts keeps the navigation and opens the page once it is back', async ({ page }) => {
	const first = await startServer();
	await page.goto(`${first.baseURL}/overview`);
	await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible();
	await first.close();

	const navigation = page.getByRole('navigation').first();
	await navigation.getByRole('link', { name: 'Credentials' }).click();
	await expect(page.getByRole('heading', { name: 'The server is not answering' })).toBeVisible();
	await expect(navigation.getByRole('link', { name: 'Schedules' })).toBeVisible();
	await page.getByRole('button', { name: 'Try again' }).click();
	await expect(page.getByText('Still no answer. We keep checking.')).toBeVisible();

	const second = await startServer({ pickPort: async () => first.port });
	try {
		// Nobody presses anything: the page that was asked for opens.
		await expect(page.getByRole('heading', { name: 'Credentials', exact: true })).toBeVisible({ timeout: 30_000 });
		await expect(page).toHaveURL(/\/credentials$/);
	} finally {
		await second.close();
	}
});

test('a file that keeps failing on a healthy server is tried once more, not for ever', async ({ page }) => {
	const server = await startServer();
	try {
		await page.goto(`${server.baseURL}/overview`);
		await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible();
		let loads = 0;
		page.on('request', (request) => {
			if (request.isNavigationRequest()) loads += 1;
		});
		// The page's own file, which is the first the app asks for now, and nothing else.
		let broken = '';
		await page.route('**/_app/immutable/nodes/*.js', (route) => {
			broken ||= route.request().url();
			return route.request().url() === broken ? route.abort() : route.continue();
		});
		await page.getByRole('navigation').first().getByRole('link', { name: 'Schedules' }).click();
		await expect(page.getByRole('heading', { name: 'This page could not be opened' })).toBeVisible({ timeout: 20_000 });
		await page.waitForTimeout(5_000);
		expect(loads).toBeLessThanOrEqual(1);
		await page.unrouteAll({ behavior: 'ignoreErrors' });
		await page.getByRole('button', { name: 'Try again' }).click();
		await expect(page.getByRole('heading', { name: 'Schedules', exact: true })).toBeVisible();
	} finally {
		await server.close();
	}
});
