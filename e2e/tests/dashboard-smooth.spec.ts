import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { apiJson } from '../fixtures/datastore';
import { createWorkflow, httpWorkflowDocument, manualWorkflowDocument, runWorkflow, waitForExecution } from '../helpers/seed';

// The dashboard under the conditions of a real day: long values, a phone, a
// slow server and one that goes away. Each test pins something that was wrong.

const rows = (page: Page) => page.locator('[data-testid="open-execution"]');

/** How far the page is wider than its window. */
const overflow = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth - innerWidth);

test('a one-time key is copied from a dialog that keeps its buttons, and a long value keeps the page in the window', async ({ page, server }) => {
	await apiJson(server.baseURL, 'POST', '/variables', { key: 'LONG', value: 'a value that goes on '.repeat(40) }, 201);
	for (const size of [{ width: 1280, height: 800 }, { width: 390, height: 844 }]) {
		await page.setViewportSize(size);
		await page.goto(`${server.baseURL}/settings`);
		await expect(page.getByText('LONG', { exact: true })).toBeVisible();
		expect(await overflow(page), `settings at ${size.width}`).toBeLessThanOrEqual(0);

		await page.getByRole('button', { name: 'New API key' }).click();
		const dialog = page.getByRole('dialog');
		await dialog.getByLabel('Label').fill(`Key ${size.width}`);
		await page.keyboard.press('Enter');
		for (const name of ['Copy', 'Done']) await expect(dialog.getByRole('button', { name, exact: true })).toBeInViewport({ ratio: 1 });
		const [box, copy] = [(await dialog.boundingBox())!, (await dialog.getByRole('button', { name: 'Copy', exact: true }).boundingBox())!];
		expect(copy.x + copy.width).toBeLessThanOrEqual(box.x + box.width);
		await dialog.getByRole('button', { name: 'Done' }).click();
	}
});

test('the executions list keeps its rows while it reads, and comes back by itself after the server was away', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Steady'));
	for (let i = 0; i < 3; i += 1) await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, workflow.id));
	await page.goto(`${server.baseURL}/executions`);
	await expect(rows(page)).toHaveCount(3);

	// A slow filter dims the rows; it does not trade them for grey blocks.
	const list = (url: URL) => url.pathname === '/api/v1/executions';
	await page.route(list, async (route) => {
		await new Promise((resolve) => setTimeout(resolve, 800));
		await route.continue();
	});
	await page.getByRole('combobox', { name: 'Status', exact: true }).click();
	await page.getByRole('option', { name: 'Failed' }).click();
	await expect(page.locator('[aria-busy="true"]').locator(rows(page))).toHaveCount(3);
	await expect(page.locator('main .kf-skeleton')).toHaveCount(0);
	await expect(page.getByText('No executions match these filters')).toBeVisible();
	await page.unroute(list);
	await page.getByRole('button', { name: 'Clear filters' }).first().click();
	await expect(rows(page)).toHaveCount(3);

	// Refresh against a server that is away keeps the rows and says so once.
	await page.route(list, (route) => route.abort());
	await page.getByRole('button', { name: 'Refresh', exact: true }).click();
	await expect(page.getByTestId('executions-stale')).toHaveText('Not updating: The server could not be reached. Check your connection and try again.');
	await expect(rows(page)).toHaveCount(3);
	await page.unroute(list);
	await runWorkflow(server.baseURL, workflow.id);
	await expect(rows(page)).toHaveCount(4, { timeout: 15_000 });
	await expect(page.getByTestId('executions-stale')).toHaveCount(0);

	// The same for a list that never loaded.
	await page.route(list, (route) => route.abort());
	await page.reload();
	await expect(page.getByText('Executions could not be loaded')).toBeVisible();
	await page.unroute(list);
	await expect(rows(page)).toHaveCount(4, { timeout: 15_000 });
});

test('back from a run lands on the same rows, at the same place', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Return'));
	for (let i = 0; i < 60; i += 1) await runWorkflow(server.baseURL, workflow.id);
	await page.goto(`${server.baseURL}/executions?workflowId=${workflow.id}`);
	await page.getByRole('button', { name: 'Load more' }).click();
	await expect(rows(page)).toHaveCount(60);

	for (const back of ['browser', 'link'] as const) {
		const row = rows(page).nth(55);
		await row.scrollIntoViewIfNeeded();
		const place = await page.evaluate(() => scrollY);
		expect(place).toBeGreaterThan(500);
		await row.click();
		await expect(page.getByRole('heading', { level: 1, name: 'E2E Return' })).toBeVisible();
		if (back === 'browser') await page.goBack();
		else await page.getByRole('link', { name: 'All executions' }).click();
		await expect(page).toHaveURL(new RegExp(`workflowId=${workflow.id}`));
		await expect(rows(page)).toHaveCount(60);
		await expect.poll(() => page.evaluate(() => scrollY)).toBe(place);
	}
});

test('a run opens with its workflow as the title and its whole canvas in the window', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, httpWorkflowDocument('E2E Fold', 'http://127.0.0.1:9/'));
	const id = await runWorkflow(server.baseURL, workflow.id);
	await waitForExecution(server.baseURL, id);
	for (const size of [{ width: 1440, height: 900 }, { width: 1280, height: 800 }]) {
		await page.setViewportSize(size);
		await page.goto(`${server.baseURL}/executions/${id}`);
		await expect(page.getByRole('heading', { level: 1, name: 'E2E Fold' })).toBeVisible();
		await expect(page.getByRole('navigation', { name: 'Breadcrumb' })).toContainText('E2E Fold');
		await expect(page.locator('.svelte-flow__node').first()).toBeVisible();
		await expect(page.getByTestId('execution-canvas')).toBeInViewport({ ratio: 1 });
		expect(await page.evaluate(() => document.documentElement.scrollHeight - innerHeight), `page scroll at ${size.width}`).toBeLessThanOrEqual(0);
	}
});

test('a workflow is switched on in place, with a word and with focus kept', async ({ page, server }) => {
	const first = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Older'));
	await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Newer'));
	await page.goto(`${server.baseURL}/app/workflows`);
	const names = page.getByRole('list', { name: 'Workflows' }).getByRole('link');
	await expect(names.nth(1)).toContainText('E2E Older');
	const toggle = page.getByRole('switch', { name: 'Active: E2E Older' });
	await toggle.focus();
	await page.keyboard.press('Space');
	await expect(page.getByText('“E2E Older” is active')).toBeVisible();
	await expect(toggle).toBeChecked();
	await expect(toggle).toBeFocused();
	await expect(names.nth(1)).toContainText('E2E Older');
	expect((await apiJson(server.baseURL, 'GET', `/workflows/${first.id}`)).active).toBe(true);
});

test.describe('in Jakarta, in Indonesian', () => {
	test.use({ timezoneId: 'Asia/Jakarta' });

	test('dates and the list summary are Indonesian, and a new schedule starts in the reader’s zone', async ({ page, server }) => {
		await page.addInitScript(() => localStorage.setItem('kilasflow.locale', 'id'));
		const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E Bahasa'));
		await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, workflow.id));
		expect((await fetch(`${server.baseURL}/api/v1/workflows/${workflow.id}/activate`, { method: 'POST' })).status).toBe(200);
		await page.goto(`${server.baseURL}/executions`);
		await expect(page.getByText('Menampilkan satu-satunya eksekusi.')).toBeVisible();
		await expect(page.getByRole('cell', { name: /^Hari ini, \d{2}\.\d{2}$/ })).toBeVisible();

		await page.goto(`${server.baseURL}/schedules`);
		await page.locator('main').getByRole('button').first().click();
		await expect(page.locator('#schedule-timezone')).toHaveValue('Asia/Jakarta');
	});
});
