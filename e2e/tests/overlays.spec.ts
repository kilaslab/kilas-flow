import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';

// FEAT-3ykb4v: one toast system mounted once at the root and announced
// through a live region; copy buttons confirm through it; dialogs take a
// width step and never scroll sideways; overlays sit on the elevation tokens.

const FAILING = {
	schemaVersion: 1,
	name: 'Failing sync',
	nodes: [
		{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
		{
			id: 'boom',
			name: 'Push to ledger',
			type: 'kilasflow.jsCode',
			typeVersion: 1,
			position: { x: 240, y: 0 },
			parameters: { mode: 'runOnceForAllItems', jsCode: "throw new Error('ledger said no');" }
		}
	],
	connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'boom', port: 'main' } }],
	settings: {}
};

test('a copy confirms in the one root toast region, which announces politely', async ({ page, server, context }) => {
	await context.grantPermissions(['clipboard-read', 'clipboard-write']);
	const workflow = await createWorkflow(server.baseURL, FAILING);
	const executionId = await runWorkflow(server.baseURL, workflow.id);
	await waitForExecution(server.baseURL, executionId);

	await page.goto(`${server.baseURL}/executions/${executionId}`);
	await page.getByRole('button', { name: 'Copy error' }).click();
	const toast = page.locator('[data-sonner-toast]').filter({ hasText: 'Copied to clipboard' });
	await expect(toast).toBeVisible();
	expect(await page.evaluate(() => navigator.clipboard.readText())).toContain('ledger said no');
	// Only one toaster, and its region is a polite live region.
	await expect(page.locator('section[aria-live]')).toHaveCount(1);
	await expect(page.locator('section[aria-live]')).toHaveAttribute('aria-live', 'polite');
	// No inline "Copied." line next to the button any more.
	await expect(page.getByText('Copied.', { exact: true })).toHaveCount(0);
	// The toast sits on the overlay surface with the level-2 shadow.
	const look = await toast.evaluate((element) => {
		const style = getComputedStyle(element);
		return { shadow: style.boxShadow, background: style.backgroundColor };
	});
	expect(look.shadow).not.toBe('none');
	expect(look.background).not.toBe('rgba(0, 0, 0, 0)');

	// The editor mounts no second toaster of its own.
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(page.locator('[data-testid="workflow-canvas"]')).toBeVisible();
	await expect(page.locator('section[aria-live]')).toHaveCount(1);
});

// FEAT-3ykb4v criterion 3: the five dialogs the ticket names each sit on one
// width step (sm 400, md 560, lg 720) and never scroll sideways.
const DIALOGS: { name: string; widest: number; open: (page: Page, baseURL: string, workflowID: string) => Promise<void> }[] = [
	{
		name: 'new credential',
		widest: 560,
		open: async (page, baseURL) => {
			await page.goto(`${baseURL}/credentials`);
			await page.getByRole('button', { name: 'New credential' }).first().click();
		}
	},
	{
		name: 'import',
		widest: 560,
		open: async (page, baseURL) => {
			await page.goto(`${baseURL}/app/workflows`);
			await page.getByRole('button', { name: 'Import n8n' }).first().click();
		}
	},
	{
		name: 'export',
		widest: 720,
		open: async (page, baseURL, workflowID) => {
			await page.goto(`${baseURL}/app/workflows/${workflowID}`);
			await page.getByRole('button', { name: 'Export as n8n JSON' }).click();
		}
	},
	{
		name: 'data table create',
		widest: 400,
		open: async (page, baseURL) => {
			await page.goto(`${baseURL}/datastores`);
			await page.getByRole('button', { name: 'New data table' }).first().click();
		}
	},
	{
		name: 'schedule create',
		widest: 560,
		open: async (page, baseURL) => {
			await page.goto(`${baseURL}/schedules`);
			await page.getByRole('button', { name: 'New schedule' }).first().click();
		}
	}
];

for (const viewport of [
	{ width: 1440, height: 900 },
	{ width: 1280, height: 800 }
]) {
	test(`dialogs take a width step and never scroll sideways at ${viewport.width}×${viewport.height}`, async ({ page, server }) => {
		await page.setViewportSize(viewport);
		const workflow = await createWorkflow(server.baseURL, FAILING);
		for (const dialog of DIALOGS) {
			await dialog.open(page, server.baseURL, workflow.id);
			const element = page.getByRole('dialog');
			await expect(element, dialog.name).toBeVisible();
			const box = await element.evaluate((node) => ({
				width: node.getBoundingClientRect().width,
				scrollWidth: node.scrollWidth,
				clientWidth: node.clientWidth,
				shadow: getComputedStyle(node).boxShadow
			}));
			expect(box.width, `${dialog.name}: width`).toBeLessThanOrEqual(dialog.widest + 1);
			expect(box.scrollWidth, `${dialog.name}: sideways scroll`).toBeLessThanOrEqual(box.clientWidth);
			expect(box.shadow, `${dialog.name}: shadow`).not.toBe('none');
			await page.keyboard.press('Escape');
			await expect(element).toBeHidden();
		}
	});
}

test('a double click on a button that opens a dialog leaves it open', async ({ page, server }) => {
	await page.goto(`${server.baseURL}/app/workflows`);
	await page.getByRole('button', { name: 'New workflow' }).first().dblclick({ delay: 40 });
	const dialog = page.getByRole('dialog');
	await expect(dialog.getByRole('textbox').first()).toBeFocused();
	// Longer than a double click later, a press beside it closes it as before.
	await page.waitForTimeout(600);
	await expect(dialog).toBeVisible();
	await page.mouse.click(8, 8);
	await expect(dialog).toHaveCount(0);
});
