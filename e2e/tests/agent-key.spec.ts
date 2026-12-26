import type { Page } from '@playwright/test';

import { expect, test } from '../fixtures';
import { startServer } from '../helpers/server';

// Settings makes the key an AI agent connects with. The Go tests hold what each
// scope allows; this holds that the boxes make the key they say, that the
// server answers it, and that the command shown leaves the key out.

const keys = (page: Page) => page.getByRole('list', { name: 'API keys' }).getByRole('listitem');

test('a key for an AI agent is made in Settings, with the command to connect it', async ({ page }) => {
	const server = await startServer({ signIn: 'auto' });
	const tools = async (token: string) => {
		const answer = await fetch(`${server.baseURL}/mcp`, {
			method: 'POST',
			headers: {
				'content-type': 'application/json',
				accept: 'application/json, text/event-stream',
				authorization: `Bearer ${token}`
			},
			body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'tools/list', params: {} })
		});
		return { status: answer.status, body: await answer.text() };
	};
	try {
		await page.goto(server.baseURL);
		await page.getByLabel('Email', { exact: true }).fill('ayu@example.com');
		await page.getByLabel('Password', { exact: true }).fill('correct horse battery');
		await page.getByRole('button', { name: 'Create account', exact: true }).click();
		await expect(page).toHaveURL(/\/app\/workflows$/);

		// A phone, where the dialog has the least room.
		await page.setViewportSize({ width: 375, height: 740 });
		await page.goto(`${server.baseURL}/settings`);
		const connect = page.getByRole('button', { name: 'Connect an AI agent' });
		await connect.focus();
		await page.keyboard.press('Enter');
		const dialog = page.getByRole('dialog');
		await expect(dialog.getByRole('checkbox', { name: 'Read your workflows and their runs' })).toBeDisabled();
		await expect(dialog.getByRole('checkbox', { name: 'Make and change workflows' })).toBeChecked();
		await expect(dialog.getByRole('checkbox', { name: 'Run workflows' })).toBeChecked();
		await expect(dialog.getByRole('checkbox', { name: 'Switch on the workflows it makes itself' })).not.toBeChecked();
		await dialog.getByLabel('Label').press('Enter');

		await expect(dialog.getByRole('button', { name: 'Copy', exact: true })).toBeFocused();
		const token = (await dialog.locator('#minted-key').textContent()) ?? '';
		const command = dialog.locator('pre');
		await expect(command).toContainText(`claude mcp add --scope user --transport http kilasflow ${server.baseURL}/mcp`);
		await dialog.getByLabel('Agent', { exact: true }).click();
		await page.getByRole('option', { name: 'Codex' }).click();
		await expect(command).toContainText(`codex mcp add kilasflow --url ${server.baseURL}/mcp`);
		await expect(command).not.toContainText(token);
		expect(await dialog.evaluate((element) => element.scrollWidth - element.clientWidth)).toBeLessThanOrEqual(0);
		await expect(dialog.getByRole('link', { name: /How to turn it on/ })).toBeVisible();

		const answer = await tools(token);
		expect(answer.status).toBe(200);
		expect(answer.body).toContain('workflow_create');

		await dialog.getByRole('button', { name: 'Done' }).click();
		await expect(dialog).toHaveCount(0);
		await expect(connect).toBeFocused();
		await expect(keys(page).filter({ hasText: 'AI agent' })).toContainText('reads workflows, changes them, runs them');

		// The other button makes a full key until somebody chooses.
		await page.getByRole('button', { name: 'New API key' }).click();
		await dialog.getByLabel('Label').fill('Reports');
		await expect(dialog.getByRole('radio', { name: 'Everything in this workspace' })).toBeChecked();
		await expect(dialog.getByRole('checkbox')).toHaveCount(0);
		await dialog.getByRole('radio', { name: 'Only what I choose' }).check();
		await dialog.getByRole('checkbox', { name: 'Change the rows in your data tables' }).check();
		await expect(dialog.getByRole('checkbox', { name: 'Read your data tables' })).toBeChecked();
		await dialog.getByRole('button', { name: 'Create key' }).click();
		await expect(dialog.locator('#minted-key')).toBeVisible();
		await expect(dialog.locator('pre')).toHaveCount(0);
		await dialog.getByRole('button', { name: 'Done' }).click();
		await expect(keys(page).filter({ hasText: 'Reports' })).toContainText('reads workflows, reads data tables, changes their rows');
	} finally {
		await server.close();
	}
});

test('a server that asks nobody to sign in offers to connect no agent', async ({ page, server }) => {
	await page.goto(`${server.baseURL}/settings`);
	await expect(page.getByRole('button', { name: 'New API key' })).toBeVisible();
	await expect(page.getByText('This server asks nobody to sign in', { exact: false })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Connect an AI agent' })).toHaveCount(0);
});
