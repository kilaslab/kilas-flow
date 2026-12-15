import type { Locator, Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';

// FEAT-kpn0m3 AC4: the node inspector, the run panel's Data | Console switch
// and the version history draw their tabs the same way: 28px tall, 13px at
// weight 500, and a 2px --kf-selection underline under the selected tab.

type TabLook = { height: number; fontSize: string; fontWeight: string; underline: string; underlineColor: string };

async function look(tab: Locator): Promise<TabLook> {
	return tab.evaluate((el) => {
		const style = getComputedStyle(el);
		return {
			height: Math.round(el.getBoundingClientRect().height),
			fontSize: style.fontSize,
			fontWeight: style.fontWeight,
			underline: style.borderBottomWidth,
			underlineColor: style.borderBottomColor
		};
	});
}

/** --kf-selection resolved to a colour the way the browser draws it. */
async function selectionColour(page: Page): Promise<string> {
	return page.evaluate(() => {
		const probe = document.createElement('div');
		probe.style.borderBottom = '2px solid var(--kf-selection)';
		document.body.append(probe);
		const colour = getComputedStyle(probe).borderBottomColor;
		probe.remove();
		return colour;
	});
}

function expectPanelTabs(selected: TabLook, other: TabLook, selection: string) {
	for (const tab of [selected, other]) {
		expect(tab.height, JSON.stringify(tab)).toBe(28);
		expect(tab.fontSize, JSON.stringify(tab)).toBe('13px');
		expect(tab.fontWeight, JSON.stringify(tab)).toBe('500');
	}
	expect(selected.underline).toBe('2px');
	expect(selected.underlineColor).toBe(selection);
	// The other tab keeps the same border width, drawn transparent, so
	// selecting it moves nothing.
	expect(other.underline).toBe('2px');
	expect(other.underlineColor).toBe('rgba(0, 0, 0, 0)');
}

const document = {
	schemaVersion: 1,
	name: 'Panel tabs',
	nodes: [
		{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
		{
			id: 'code',
			name: 'Shape',
			type: 'kilasflow.jsCode',
			typeVersion: 1,
			position: { x: 240, y: 0 },
			parameters: { mode: 'runOnceForAllItems', jsCode: "console.log('shaping');\nreturn [{ json: { ok: true } }];" }
		}
	],
	connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'code', port: 'main' } }],
	settings: {}
};

test('the inspector, the run panel and the version history share one tab style', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, document);
	const execution = await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, workflow.id));
	expect(execution.status).toBe('succeeded');

	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const selection = await selectionColour(page);

	// The node inspector: Parameters | Settings.
	await page.locator('[data-testid="workflow-canvas"] .svelte-flow__node[data-id="code"]').click();
	const inspector = page.getByRole('region', { name: 'Shape properties' });
	expectPanelTabs(await look(inspector.getByRole('tab', { name: 'Parameters' })), await look(inspector.getByRole('tab', { name: 'Settings' })), selection);

	// The version history: Versions | Publish timeline.
	await page.getByRole('button', { name: 'History' }).click();
	const history = page.locator('[data-history-panel]');
	await expect(history).toBeVisible();
	const versions = history.getByRole('tab', { name: 'Versions' });
	await expect(versions).toHaveAttribute('aria-selected', 'true');
	expectPanelTabs(await look(versions), await look(history.getByRole('tab', { name: 'Publish timeline' })), selection);
	// The keyboard still moves between them, as bits-ui handles it.
	await versions.focus();
	await page.keyboard.press('ArrowRight');
	await expect(history.getByRole('tab', { name: 'Publish timeline' })).toHaveAttribute('aria-selected', 'true');
	await page.keyboard.press('Escape');

	// The run panel on the execution page: Node data | Console, a Code node's.
	await page.goto(`${server.baseURL}/executions/${execution.id}`);
	const canvas = page.locator('[data-testid="execution-canvas"]');
	await expect(canvas).toBeVisible();
	await canvas.locator('.svelte-flow__node').filter({ hasText: 'Shape' }).first().click();
	const runPanel = page.getByRole('complementary', { name: 'Node data' });
	expectPanelTabs(await look(runPanel.getByRole('tab', { name: 'Node data' })), await look(runPanel.getByRole('tab', { name: 'Console' })), selection);
});
