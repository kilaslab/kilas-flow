import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createCredential } from '../helpers/seed';
import { expectSelectValue, listedOptions, pickOption } from '../helpers/styled-select';

// An import report entry that says a node arrived without its credential
// attaches one right there: a credential of the type the importer named, or
// a new one made in the editor's own form. Either lands on the node exactly
// as a pick in the node's credential picker would, and saves with the draft.

function n8nWorkflow(name: string): Record<string, unknown> {
	const telegram = (id: string, nodeName: string, x: number) => ({
		id,
		name: nodeName,
		type: 'n8n-nodes-base.telegram',
		typeVersion: 1.2,
		position: [x, 0],
		parameters: { chatId: '42', text: 'Hello' },
		credentials: { telegramApi: { id: '7', name: 'Our bot' } }
	});
	return {
		name,
		nodes: [
			{ id: 'start', name: 'Start', type: 'n8n-nodes-base.manualTrigger', typeVersion: 1, position: [0, 0], parameters: {} },
			telegram('send', 'Send', 260),
			telegram('reply', 'Reply', 520)
		],
		connections: {
			Start: { main: [[{ node: 'Send', type: 'main', index: 0 }]] },
			Send: { main: [[{ node: 'Reply', type: 'main', index: 0 }]] }
		}
	};
}

async function savedCredentials(page: Page, baseURL: string, workflowID: string): Promise<Record<string, unknown>> {
	const response = await page.request.get(`${baseURL}/api/v1/workflows/${workflowID}`);
	const saved = await response.json();
	return Object.fromEntries(
		(saved.latestVersion.document.nodes as { id: string; credentials?: unknown }[]).filter((node) => node.id !== 'start').map((node) => [node.id, node.credentials ?? null])
	);
}

test('an existing credential is attached from the import report and saved on the nodes', async ({ page, server }) => {
	const bot = await createCredential(server.baseURL, { name: 'E2E support bot', type: 'telegramApi', fields: { accessToken: '123:abc' } });
	await createCredential(server.baseURL, { name: 'E2E other bot', type: 'telegramApi', fields: { accessToken: '456:def' } });
	await createCredential(server.baseURL, { name: 'E2E bearer', type: 'httpBearerAuth', fields: { token: 'xyz' } });

	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto(`${server.baseURL}/app/workflows`);
	await page.getByRole('button', { name: 'Import n8n' }).first().click();
	await page.locator('#import-paste').fill(JSON.stringify(n8nWorkflow('Attach from report')));
	await page.getByRole('button', { name: 'Import workflow' }).evaluate((button: HTMLElement) => button.click());
	const dialog = page.getByRole('dialog');
	await expect(dialog.locator('[data-diagnostic]').filter({ hasText: 'telegramApi' })).toHaveCount(1);
	await dialog.getByRole('button', { name: 'Open in the editor', exact: true }).click();
	await page.waitForURL(/\/app\/workflows\/[^/?#]+$/);
	const workflowID = new URL(page.url()).pathname.split('/').pop()!;
	await expect(page.locator('[data-testid="workflow-canvas"] .svelte-flow__node')).toHaveCount(3);

	await page.getByRole('button', { name: /^Import report/ }).click();
	const drawer = page.getByRole('dialog', { name: 'Import report' });
	const entry = drawer.locator('[data-diagnostic]').filter({ hasText: 'telegramApi' });
	await expect(entry).toHaveCount(1);
	await expect(entry.locator('[data-diagnostic-nodes]')).toContainText('2 nodes:');
	await expect(entry).not.toHaveAttribute('data-resolved', 'true');

	await entry.getByRole('button', { name: 'Attach a credential to Send, Reply' }).click();
	const picker = entry.getByRole('combobox', { name: 'Credential to attach', exact: true });
	await expect(picker).toBeFocused();
	await expectSelectValue(picker, '');
	// Only the type the importer named, then the editor's own "new" entry.
	expect(await listedOptions(page, picker)).toEqual(['Choose a credential…', 'E2E other bot', 'E2E support bot', 'New Telegram credential…']);
	// The list opens above the report drawer, not beneath it.
	await picker.click();
	const option = page.locator('[data-slot="select-content"]').getByRole('option', { name: 'E2E support bot', exact: true });
	await expect(option).toBeVisible();
	expect(await option.evaluate((element) => document.elementFromPoint(element.getBoundingClientRect().x + 4, element.getBoundingClientRect().y + 4)?.closest('[role="option"]') === element)).toBe(true);
	await page.keyboard.press('Escape');
	await pickOption(page, picker, 'E2E support bot');

	await expect(entry).toHaveAttribute('data-resolved', 'true');
	await expect(entry.locator('[data-credential-resolved]')).toContainText('E2E support bot is attached.');
	await expect(entry.getByRole('button', { name: 'Change' })).toBeFocused();

	// Attached as the node's own picker would have it.
	await drawer.getByRole('button', { name: 'Show Reply on the canvas' }).click();
	await expect(drawer).toBeHidden();
	const panel = page.getByRole('region', { name: 'Reply properties' });
	const nodePicker = panel.getByRole('combobox', { name: 'Telegram', exact: true });
	await expectSelectValue(nodePicker, bot.id);
	await expect(nodePicker).toHaveText('E2E support bot');

	await page.getByRole('button', { name: 'Save', exact: true }).click();
	await expect.poll(() => savedCredentials(page, server.baseURL, workflowID)).toEqual({ send: { telegramApi: bot.id }, reply: { telegramApi: bot.id } });
});

test('a new credential made from the import report is attached with the editor\'s own form', async ({ page, server }) => {
	const response = await fetch(`${server.baseURL}/api/v1/workflows/import`, {
		method: 'POST',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({ format: 'n8n', workflow: n8nWorkflow('Create from report') })
	});
	expect(response.status).toBe(201);
	const imported = await response.json();

	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto(`${server.baseURL}/app/workflows/${imported.workflow.id}`);
	await expect(page.locator('[data-testid="workflow-canvas"] .svelte-flow__node')).toHaveCount(3);
	await page.getByRole('button', { name: /^Import report/ }).click();
	const drawer = page.getByRole('dialog', { name: 'Import report' });
	const entry = drawer.locator('[data-diagnostic]').filter({ hasText: 'telegramApi' });

	await entry.getByRole('button', { name: 'Attach a credential to Send, Reply' }).click();
	await expect(entry).toContainText('No Telegram credential yet.');
	await entry.getByTestId('attach-credential-create').click();

	const form = page.getByRole('dialog').filter({ has: page.getByRole('button', { name: 'Save credential' }) });
	const type = form.getByRole('combobox', { name: 'Type', exact: true });
	await expect(type).toBeDisabled();
	await expect(type).toHaveAttribute('data-value', 'telegramApi');
	await form.getByRole('textbox', { name: 'Name', exact: true }).fill('E2E made from report');
	await form.getByLabel('Access token').fill('789:ghi');
	await form.getByRole('button', { name: 'Save credential' }).click();
	await expect(form).toBeHidden();

	await expect(entry).toHaveAttribute('data-resolved', 'true');
	await expect(entry.locator('[data-credential-resolved]')).toContainText('E2E made from report is attached.');

	await page.keyboard.press('Escape');
	await expect(drawer).toBeHidden();
	await page.getByRole('button', { name: 'Save', exact: true }).click();
	const credentials = await (await page.request.get(`${server.baseURL}/api/v1/credentials`)).json();
	const made = (credentials as { id: string; name: string }[]).find((credential) => credential.name === 'E2E made from report');
	expect(made).toBeTruthy();
	await expect
		.poll(() => savedCredentials(page, server.baseURL, imported.workflow.id))
		.toEqual({ send: { telegramApi: made!.id }, reply: { telegramApi: made!.id } });
});
