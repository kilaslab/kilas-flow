import { readFile } from 'node:fs/promises';

import type { Page } from '@playwright/test';

import { contrast, parseCssColor } from '../../web/src/lib/design-system/color';
import { expect, test } from '../fixtures';
import { deliver, mintWebhookWorkflows } from '../fixtures/live-backend';
import { usedWithoutSignIn } from '../helpers/owner';
import { manualWorkflowDocument } from '../helpers/seed';
import { startServer, type E2EServer } from '../helpers/server';

// Who owns a server: a new one asks its first visitor to create the owner
// account and answers nothing else until then; one that people used without a
// sign-in goes on working and invites them to. The Go tests hold the races, the
// databases and the API; these hold what a person meets in a browser.

const EMAIL = 'ayu@example.com';
const PASSWORD = 'correct horse battery';

/** The link the server printed for creating its owner. */
async function setupLink(server: E2EServer): Promise<string> {
	const link = /http:\S+\/setup#[A-Z0-9-]+/.exec(await readFile(server.logPath, 'utf8'))?.[0];
	if (!link) throw new Error('the server printed no setup link');
	return link;
}

async function fillAccount(page: Page): Promise<void> {
	await page.getByLabel('Email', { exact: true }).fill(EMAIL);
	await page.getByLabel('Password', { exact: true }).fill(PASSWORD);
}

const create = (page: Page) => page.getByRole('button', { name: 'Create account', exact: true });

/** No request may carry the code anywhere but in the body that uses it. */
function watchForTheCode(page: Page, code: string): string[] {
	const leaks: string[] = [];
	page.on('request', (request) => {
		if (request.url().includes(code)) leaks.push(request.url());
		if (Object.values(request.headers()).some((value) => value.includes(code))) leaks.push(`a header of ${request.url()}`);
	});
	return leaks;
}

test('a new server asks its first visitor for the owner account, and everybody after them to sign in', async ({ page, browser }) => {
	const server = await startServer({ signIn: 'auto' });
	try {
		expect((await fetch(`${server.baseURL}/api/v1/workflows`)).status).toBe(401);

		await page.goto(server.baseURL);
		await expect(page.getByRole('heading', { name: 'Create the owner account' })).toBeVisible();
		// Only this computer can reach the server, so it asks for no code.
		await expect(page.getByLabel('Setup code')).toHaveCount(0);

		await page.getByLabel('Email', { exact: true }).fill(EMAIL);
		await page.getByLabel('Password', { exact: true }).fill('short');
		await create(page).click();
		await expect(page.getByText('Use at least 8 characters.')).toBeVisible();

		await page.getByLabel('Password', { exact: true }).fill(PASSWORD);
		await create(page).click();
		await expect(page).toHaveURL(/\/app\/workflows$/);
		await page.goto(`${server.baseURL}/settings`);
		await expect(page.getByText(EMAIL).first()).toBeVisible();

		const other = await browser.newContext();
		const visitor = await other.newPage();
		await visitor.goto(`${server.baseURL}/setup`);
		await expect(visitor).toHaveURL(/\/login/);
		await fillAccount(visitor);
		await visitor.getByRole('button', { name: 'Sign in', exact: true }).click();
		await expect(visitor).toHaveURL(/\/app\/workflows$/);
		await other.close();
	} finally {
		await server.close();
	}
});

test('a session that ends while a workflow is being edited keeps the edits', async ({ page, context }) => {
	const server = await startServer({ signIn: 'auto' });
	try {
		await page.goto(server.baseURL);
		await fillAccount(page);
		await create(page).click();
		await expect(page).toHaveURL(/\/app\/workflows$/);
		const made = await page.request.post(`${server.baseURL}/api/v1/workflows`, { data: manualWorkflowDocument('Daily stock report') });
		expect(made.status()).toBe(201);
		const { id } = (await made.json()) as { id: string };
		await page.goto(`${server.baseURL}/app/workflows/${id}`);
		const node = page.getByTestId('workflow-canvas').locator('.svelte-flow__node').first();
		await node.click();
		await page.keyboard.press('ArrowRight');
		const header = page.locator('[data-workflow-editor] header');
		await expect(header).toContainText('Unsaved changes');

		await context.clearCookies();
		await page.getByTestId('toolbar-save').click();
		const notice = page.locator('[data-sonner-toast]').filter({ hasText: 'You were signed out' });
		// What says that nothing is lost can be read, in the dark theme too.
		const [text, back] = await notice.evaluate((toast) => [getComputedStyle(toast.querySelector('[data-description]')!).color, getComputedStyle(toast).backgroundColor]);
		expect(contrast(parseCssColor(text), parseCssColor(back))).toBeGreaterThanOrEqual(4.5);
		const opened = context.waitForEvent('page');
		await notice.getByRole('button', { name: 'Sign in' }).click();
		const signIn = await opened;
		await fillAccount(signIn);
		await signIn.getByRole('button', { name: 'Sign in', exact: true }).click();
		await expect(signIn).toHaveURL(/\/app\/workflows$/);
		await signIn.close();

		await expect(header).toContainText('Unsaved changes');
		await page.getByTestId('toolbar-save').click();
		await expect(header).toContainText('All changes saved');
	} finally {
		await server.close();
	}
});

test('a server that was used without a sign-in keeps working and invites its owner', async ({ page }) => {
	const before = await startServer();
	const [hook] = await mintWebhookWorkflows(before.baseURL, 1, 'E2E Kept Workflow');
	await before.close();
	usedWithoutSignIn(before.dataDir);

	const server = await startServer({ signIn: 'auto', dataDir: before.dataDir });
	try {
		await page.goto(`${server.baseURL}/app/workflows`);
		await expect(page.getByRole('link', { name: 'E2E Kept Workflow 1' }).first()).toBeVisible();
		const invitation = page.getByRole('complementary', { name: 'Create the owner account' });
		await expect(invitation).toBeVisible();
		await invitation.getByRole('link', { name: 'Create the owner account' }).click();

		await expect(page.getByText('What changes when you create it')).toBeVisible();
		// The server was in use, so its owner is not whoever comes first.
		await fillAccount(page);
		await create(page).click();
		await expect(page.getByText("Enter the setup code from the server's log.")).toBeVisible();
		await page.getByLabel('Setup code').fill('AAAA-AAAA-AAAA-AAAA');
		await create(page).click();
		await expect(page.getByText("That is not this server's setup code")).toBeVisible();

		const link = await setupLink(server);
		const code = link.split('#')[1];
		const leaks = watchForTheCode(page, code);
		await page.goto(link);
		await expect(page.getByLabel('Setup code')).toHaveValue(code);
		await expect(page).toHaveURL(`${server.baseURL}/setup`);
		await fillAccount(page);
		await create(page).click();
		await expect(page).toHaveURL(/\/app\/workflows$/);
		await expect(page.getByRole('link', { name: 'E2E Kept Workflow 1' }).first()).toBeVisible();
		await expect(invitation).toHaveCount(0);
		expect(leaks).toEqual([]);
		expect(await readFile(server.logPath, 'utf8').then((log) => log.split(code).length - 1)).toBe(1);

		// A client without a key is refused from now on, and the published
		// webhook answers as it did.
		expect((await fetch(`${server.baseURL}/api/v1/workflows`)).status).toBe(401);
		expect((await deliver(server.baseURL, hook.url, { json: { text: 'still here' } })).status).toBe(200);
	} finally {
		await server.close();
	}
});

test('a server with sign-in switched off invites nobody', async ({ page, server }) => {
	await page.goto(`${server.baseURL}/app/workflows`);
	await expect(page.getByRole('heading', { name: 'Workflows', exact: true })).toBeVisible();
	await expect(page.getByRole('complementary', { name: 'Create the owner account' })).toHaveCount(0);
	await page.goto(`${server.baseURL}/setup`);
	await expect(page).toHaveURL(/\/app\/workflows$/);
});
