import type { Locator, Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// The editor toolbar has at most one filled button: Save, and only while
// the draft has changes to store. Every other control is outlined, and
// every icon-only one names itself and carries a tooltip.

function toolbar(page: Page): Locator {
	return page.locator('[data-workflow-editor] > header');
}

/** Labels of the toolbar buttons painted with the accent fill the canvas Execute uses. */
async function filled(page: Page): Promise<string[]> {
	const accent = await page.getByTestId('canvas-execute').evaluate((el) => getComputedStyle(el).backgroundColor);
	return toolbar(page)
		.locator('button, a')
		.evaluateAll(
			(elements, fill) =>
				elements
					.filter((el) => getComputedStyle(el).backgroundColor === fill)
					.map((el) => el.getAttribute('aria-label') ?? el.textContent?.trim() ?? ''),
			accent
		);
}

test('Save is the toolbar’s one filled button, only while there is something to save', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'E2E Toolbar Primary',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'set', name: 'Shape', type: 'kilasflow.set', typeVersion: 1, position: { x: 240, y: 0 }, parameters: {} }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'set', port: 'main' } }],
		settings: {}
	});
	// Transitions would let a read land mid-fade; the end colours are under test.
	await page.addInitScript(() => {
		addEventListener('DOMContentLoaded', () => {
			const style = document.createElement('style');
			style.textContent = '*,*::before,*::after{transition:none!important}';
			document.head.append(style);
		});
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const shape = page.locator('.svelte-flow__node').filter({ hasText: 'Shape' }).first();
	await expect(shape).toBeVisible();

	const save = page.getByRole('button', { name: 'Save', exact: true });
	await expect(save).toBeDisabled();
	await expect(save).not.toHaveAttribute('data-filled');
	expect(await filled(page)).toEqual([]);

	// Every icon-only control names itself and shows a tooltip.
	const iconOnly = await toolbar(page)
		.locator('button, a')
		.evaluateAll((elements) =>
			elements
				// A switch is named by its own label and the word beside it.
				.filter((el) => el.getAttribute('role') !== 'switch' && (el as HTMLElement).innerText.trim() === '')
				.map((el) => ({ label: el.getAttribute('aria-label') ?? '', title: el.getAttribute('title') ?? '', html: el.outerHTML.slice(0, 120) }))
		);
	expect(iconOnly.length).toBeGreaterThan(4);
	for (const control of iconOnly) {
		expect(control.label, control.html).not.toBe('');
		expect(control.title, control.html).not.toBe('');
	}

	// An unsaved change makes Save the primary action.
	await shape.click();
	await page.keyboard.press('Delete');
	await expect(shape).toHaveCount(0);
	await expect(save).toBeEnabled();
	await expect(save).toHaveAttribute('data-filled', '');
	await expect(save).toHaveText('Save');
	expect(await filled(page)).toEqual(['Save']);

	// Stored, it steps back again.
	await save.click();
	await expect(save).toBeDisabled();
	await expect(save).not.toHaveAttribute('data-filled');
	expect(await filled(page)).toEqual([]);

	// Undo brings the change back, and with it the filled Save.
	await page.getByTestId('undo-toolbar').click();
	await expect(shape).toBeVisible();
	await expect(save).toHaveAttribute('data-filled', '');
	expect(await filled(page)).toEqual(['Save']);
});

test('on a narrow screen Save keeps its name with the label hidden', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'E2E Toolbar Primary Narrow',
		nodes: [{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } }],
		connections: [],
		settings: {}
	});
	await page.setViewportSize({ width: 390, height: 800 });
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const save = page.getByRole('button', { name: 'Save', exact: true });
	await expect(save).toBeVisible();
	await expect(save.getByText('Save')).toBeHidden();
	await expect(save).toHaveAttribute('title', /^Save \(/);
});
