import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// The editor's icon and toolbar controls name the key that does the same
// thing in their tooltip, printed for the platform (⌘ on a Mac, Ctrl
// elsewhere), and carry it in aria-keyshortcuts for assistive tech. The
// accessible name stays the bare label.

async function onMac(page: Page): Promise<boolean> {
	return page.evaluate(() => /Mac|iPhone|iPad|iPod/.test(navigator.platform) || /Macintosh|Mac OS X/.test(navigator.userAgent));
}

async function zoom(page: Page): Promise<number> {
	return page.locator('.svelte-flow__viewport').evaluate((el) => new DOMMatrixReadOnly(getComputedStyle(el).transform).a);
}

test('toolbar and canvas controls show their shortcut and carry it for assistive tech', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'E2E Control Shortcuts',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{ id: 'set', name: 'Shape', type: 'kilasflow.set', typeVersion: 1, position: { x: 240, y: 0 }, parameters: {} }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'set', port: 'main' } }],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(page.locator('.svelte-flow__node').first()).toBeVisible();
	const mac = await onMac(page);
	const mod = mac ? '⌘' : 'Ctrl+';
	const modName = mac ? 'Meta' : 'Control';

	const expected: { testid: string; name: string; title: string; keys: string }[] = [
		{ testid: 'undo-toolbar', name: 'Undo', title: `Undo (${mod}Z)`, keys: `${modName}+Z` },
		{ testid: 'redo-toolbar', name: 'Redo', title: mac ? 'Redo (⌘⇧Z)' : 'Redo (Ctrl+Shift+Z)', keys: `${modName}+Shift+Z` },
		{ testid: 'tidy-up-toolbar', name: 'Tidy up', title: mac ? 'Tidy up (⇧⌥T)' : 'Tidy up (Shift+Alt+T)', keys: 'Shift+Alt+T' },
		{ testid: 'toolbar-add-step', name: 'Add step', title: 'Add step (Tab / N)', keys: 'Tab N' },
		{ testid: 'toolbar-run', name: 'Execute', title: mac ? 'Execute (⌘↵)' : 'Execute (Ctrl+Enter)', keys: `${modName}+Enter` },
		{ testid: 'zoom-in', name: 'Zoom In', title: 'Zoom In (+)', keys: '=' },
		{ testid: 'zoom-out', name: 'Zoom Out', title: 'Zoom Out (-)', keys: '-' },
		{ testid: 'fit-view', name: 'Fit View', title: 'Fit View (1)', keys: '1' },
		{ testid: 'tidy-up', name: 'Tidy up', title: mac ? 'Tidy up (⇧⌥T)' : 'Tidy up (Shift+Alt+T)', keys: 'Shift+Alt+T' }
	];
	for (const control of expected) {
		const button = page.getByTestId(control.testid);
		await expect(button, control.testid).toHaveAttribute('title', control.title);
		await expect(button, control.testid).toHaveAttribute('aria-keyshortcuts', control.keys);
		await expect(button, control.testid).toHaveAccessibleName(new RegExp(`^${control.name}`));
	}
	// The icon-only buttons keep the bare label as their name.
	for (const testid of ['undo-toolbar', 'redo-toolbar', 'tidy-up-toolbar', 'zoom-in', 'zoom-out', 'fit-view', 'tidy-up']) {
		await expect(page.getByTestId(testid)).toHaveAccessibleName(expected.find((control) => control.testid === testid)!.name);
	}
	const help = page.getByRole('button', { name: 'Keyboard shortcuts', exact: true });
	await expect(help).toHaveAttribute('title', 'Keyboard shortcuts (?)');
	await expect(help).toHaveAttribute('aria-keyshortcuts', '?');
	const save = page.getByRole('button', { name: 'Save', exact: true });
	await expect(save).toHaveAttribute('title', `Save (${mod}S)`);
	await expect(save).toHaveAttribute('aria-keyshortcuts', `${modName}+S`);

	// The drawn zoom buttons still move the viewport, and stop at its limits.
	await page.getByTestId('fit-view').click();
	await expect.poll(() => zoom(page)).toBeLessThanOrEqual(1);
	const fitted = await zoom(page);
	await page.getByTestId('zoom-in').click();
	await expect.poll(() => zoom(page)).toBeGreaterThan(fitted + 0.05);
	const zoomIn = page.getByTestId('zoom-in');
	for (let press = 0; press < 12 && (await zoomIn.isEnabled()); press++) {
		await zoomIn.click();
		// Each step animates over --kf-dur-canvas (280 ms); wait it out so the
		// button's enabled state is the settled one before the next press.
		await page.waitForTimeout(450);
	}
	await expect(zoomIn).toBeDisabled();
	await expect.poll(() => zoom(page)).toBeCloseTo(2, 1);
	await page.getByTestId('zoom-out').click();
	await expect(zoomIn).toBeEnabled();
	await expect.poll(() => zoom(page)).toBeLessThan(2);

	// The key a tooltip names does what the button does: 1 fits the view.
	await page.locator('.svelte-flow__pane').click({ position: { x: 20, y: 20 } });
	await page.keyboard.press('1');
	await expect.poll(() => zoom(page)).toBeCloseTo(fitted, 2);
});
