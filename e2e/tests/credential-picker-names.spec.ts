import { test, expect } from '../fixtures';
import { createCredential, createWorkflow } from '../helpers/seed';

// Two credentials may share a name, and a name may be long. The node's picker
// has to let the author tell same-name ones apart, and keep a long one inside
// the panel instead of widening it.
test('the credential picker tells same-name credentials apart and keeps long names inside the panel', async ({ page, server }) => {
	const fields = { name: 'X-Api-Key', value: 'v' };
	await createCredential(server.baseURL, { name: 'Partner key', type: 'httpHeaderAuth', fields, allowedDomains: ['api.partner.test'] });
	const staging = await createCredential(server.baseURL, { name: 'Partner key', type: 'httpHeaderAuth', fields, allowedDomains: ['staging.partner.test'] });
	// 120 characters: the longest name the server accepts, and still far wider
	// than the panel.
	const longName = `Header for the ${'very '.repeat(17)}long integration key`;
	expect(longName).toHaveLength(120);
	const long = await createCredential(server.baseURL, { name: longName, type: 'httpHeaderAuth', fields });

	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'E2E Credential Picker Names',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'http', name: 'Call API', type: 'kilasflow.httpRequest', typeVersion: 1, position: { x: 240, y: 0 }, parameters: { method: 'GET', url: 'https://example.com' } }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'http', port: 'main' } }],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.locator('.svelte-flow__node').filter({ hasText: 'Call API' }).first().click();

	const panel = page.getByRole('region', { name: 'Call API properties' });
	await panel.getByTestId('credential-auth-type').selectOption({ label: 'HTTP Header Auth' });
	const picker = panel.getByLabel('HTTP Header Auth', { exact: true });

	// Each same-name credential carries the host it may be sent to; the one
	// with a unique name is left as it is.
	// The list is ordered by name and then id, so the two same-name entries
	// may come in either order.
	await expect(picker.locator('option')).toHaveCount(5);
	const offered = await picker.locator('option').allTextContents();
	expect([...offered].sort()).toEqual(
		['None', 'Partner key · api.partner.test', 'Partner key · staging.partner.test', longName, 'New HTTP Header Auth credential…'].sort()
	);
	await picker.selectOption({ label: 'Partner key · staging.partner.test' });
	await expect(picker).toHaveValue(staging.id);
	await expect(picker).toHaveAttribute('title', 'Partner key · staging.partner.test');

	// The long one is cut off inside the picker, which stays within the panel,
	// and the panel itself does not scroll sideways.
	await picker.selectOption({ label: longName });
	await expect(picker).toHaveValue(long.id);
	await expect(picker).toHaveAttribute('title', longName);
	const block = panel.locator('[data-credential-block]');
	const blockBox = await block.boundingBox();
	const pickerBox = await picker.boundingBox();
	expect(blockBox).not.toBeNull();
	expect(pickerBox).not.toBeNull();
	expect(pickerBox!.x + pickerBox!.width).toBeLessThanOrEqual(blockBox!.x + blockBox!.width + 0.5);
	const overflow = await block.evaluate((element) => {
		const scroller = element.closest('[role="tabpanel"]') as HTMLElement;
		return { block: element.scrollWidth - element.clientWidth, panel: scroller.scrollWidth - scroller.clientWidth };
	});
	expect(overflow).toEqual({ block: 0, panel: 0 });
});
