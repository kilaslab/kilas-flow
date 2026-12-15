import { test, expect } from '../fixtures';

// An imported Python Code node (FEAT-s99vdp, TPL-9).
//
// The importer works out what to use instead of the Python and stores it with
// the node, but the panel's "Suggested replacement" showed the property's
// description, "What this server suggests instead…", so the suggestion itself
// was only ever in the import report.

test("an imported Python Code node shows the importer's suggestion in its panel", async ({ page, server }) => {
	const response = await fetch(`${server.baseURL}/api/v1/workflows/import`, {
		method: 'POST',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({
			format: 'n8n',
			workflow: {
				name: 'Python step',
				nodes: [
					{ id: 'start', name: 'Start', type: 'n8n-nodes-base.manualTrigger', typeVersion: 1, position: [0, 0], parameters: {} },
					{
						id: 'py',
						name: 'Python step',
						type: 'n8n-nodes-base.code',
						typeVersion: 2,
						position: [260, 0],
						parameters: { language: 'python', pythonCode: 'return _input.all()' }
					}
				],
				connections: { Start: { main: [[{ node: 'Python step', type: 'main', index: 0 }]] } }
			}
		})
	});
	expect(response.status).toBe(201);
	const imported = await response.json();

	await page.setViewportSize({ width: 1440, height: 900 });
	await page.goto(`${server.baseURL}/app/workflows/${imported.workflow.id}`);
	await page.locator('[data-testid="workflow-canvas"] .svelte-flow__node').filter({ hasText: 'Python step' }).first().click();

	const notice = page.locator('[data-notice="replacement"]').first();
	await expect(notice).toBeVisible();
	await expect(notice).toContainText('Go Code node');
	await expect(notice).not.toContainText('worked out from the source');
});
