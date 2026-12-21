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

for (const viewport of [
	{ width: 1440, height: 900 },
	{ width: 1280, height: 800 }
]) {
	test(`dialogs take a width step and never scroll sideways at ${viewport.width}×${viewport.height}`, async ({ page, server }) => {
		await page.setViewportSize(viewport);
		await page.goto(`${server.baseURL}/credentials`);
		await page.getByRole('button', { name: 'New credential' }).first().click();
		const dialog = page.getByRole('dialog');
		await expect(dialog).toBeVisible();
		const box = await dialog.evaluate((element) => ({
			width: element.getBoundingClientRect().width,
			scrollWidth: element.scrollWidth,
			clientWidth: element.clientWidth,
			shadow: getComputedStyle(element).boxShadow
		}));
		// md: 35rem.
		expect(box.width).toBeLessThanOrEqual(560);
		expect(box.scrollWidth).toBeLessThanOrEqual(box.clientWidth);
		expect(box.shadow).not.toBe('none');
	});
}
