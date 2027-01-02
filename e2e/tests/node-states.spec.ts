import type { Locator, Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow, listExecutionIds, runWorkflow, waitForExecution } from '../helpers/seed';

// FEAT-ez6xtm: a disabled node looks disabled and can be switched back on, a
// node has a context menu that reuses the editor's own actions, and a node's
// note can be written in Settings and shown under it on the canvas.

const DOCUMENT = {
	schemaVersion: 1,
	name: 'Node states',
	nodes: [
		{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
		{
			id: 'noted',
			name: 'Noted Set',
			type: 'kilasflow.set',
			typeVersion: 1,
			position: { x: 240, y: 0 },
			parameters: { assignments: { output: { mode: 'expression', value: '{{ $json.a }}' } } },
			settings: { notes: 'Only fires out of hours', notesInFlow: true }
		},
		{
			id: 'off',
			name: 'Disabled Set',
			type: 'kilasflow.set',
			typeVersion: 1,
			position: { x: 480, y: 0 },
			parameters: { assignments: { output: { mode: 'expression', value: '{{ $json.a }}' } } },
			disabled: true,
			settings: { notes: 'Kept in the document, not shown', notesInFlow: false }
		}
	],
	connections: [
		{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'noted', port: 'main' } },
		{ id: 'c2', kind: 'main', source: { nodeId: 'noted', port: 'main' }, target: { nodeId: 'off', port: 'main' } }
	],
	settings: {}
};

const canvas = (page: Page) => page.locator('[data-testid="workflow-canvas"]');
const node = (page: Page, id: string) => canvas(page).locator(`.svelte-flow__node[data-id="${id}"]`);
const tile = (page: Page, id: string) => node(page, id).locator('[data-disabled]').first();
const menu = (page: Page) => page.getByRole('menu');

async function open(page: Page, baseURL: string): Promise<{ id: string }> {
	const workflow = await createWorkflow(baseURL, DOCUMENT);
	await page.goto(`${baseURL}/app/workflows/${workflow.id}`);
	await expect(canvas(page)).toBeVisible();
	await expect(node(page, 'off')).toBeVisible();
	return workflow;
}

async function stored(baseURL: string, id: string): Promise<any> {
	const body = await (await fetch(`${baseURL}/api/v1/workflows/${id}`)).json();
	return body.latestVersion.document;
}

async function save(page: Page): Promise<void> {
	const button = page.getByRole('button', { name: 'Save', exact: true });
	await button.click();
	await expect(button).toBeDisabled();
}

/** The node name's text decoration, which is what draws the strike-through. */
const decoration = (name: Locator) => name.evaluate((element) => getComputedStyle(element).textDecorationLine);

test('a disabled node is dimmed and struck through, and the note shows only where it was asked to', async ({ page, server }) => {
	await open(page, server.baseURL);

	const wrapper = node(page, 'off').locator('[data-disabled="true"]');
	await expect(wrapper).toHaveCount(1);
	expect(Number(await wrapper.evaluate((element) => getComputedStyle(element).opacity))).toBeLessThan(0.7);
	// The name carries a screen-reader cue after the visible text, so it is
	// found by what it starts with rather than matched whole.
	expect(await decoration(node(page, 'off').locator('p', { hasText: /^Disabled Set/ }))).toContain('line-through');
	await expect(node(page, 'off').locator('.sr-only')).toHaveText('(disabled)');
	// An enabled node is neither.
	expect(await decoration(node(page, 'noted').locator('p', { hasText: /^Noted Set/ }))).not.toContain('line-through');
	await expect(node(page, 'noted').locator('.sr-only')).toHaveCount(0);
	await expect(node(page, 'noted').locator('[data-disabled]')).toHaveCount(0);

	await expect(node(page, 'noted').getByText('Only fires out of hours')).toBeVisible();
	await expect(canvas(page).getByText('Kept in the document, not shown')).toHaveCount(0);
});

test('D and the toolbar button disable and enable the selected node, and the flag is saved', async ({ page, server }) => {
	const workflow = await open(page, server.baseURL);

	await node(page, 'noted').click();
	await page.keyboard.press('d');
	await expect(node(page, 'noted').locator('[data-disabled="true"]')).toHaveCount(1);

	// The toolbar offers the opposite action now.
	await page.getByRole('button', { name: 'Enable Noted Set' }).click();
	await expect(node(page, 'noted').locator('[data-disabled]')).toHaveCount(0);
	await page.getByRole('button', { name: 'Disable Noted Set' }).click();
	await expect(node(page, 'noted').locator('[data-disabled="true"]')).toHaveCount(1);

	await save(page);
	const document = await stored(server.baseURL, workflow.id);
	expect(document.nodes.find((candidate: any) => candidate.id === 'noted').disabled).toBe(true);
	expect(document.nodes.find((candidate: any) => candidate.id === 'off').disabled).toBe(true);
});

test('the node context menu offers the editor’s actions and is a keyboard-reachable menu', async ({ page, server }) => {
	await open(page, server.baseURL);

	await node(page, 'noted').click({ button: 'right' });
	await expect(menu(page)).toBeVisible();
	await expect(menu(page)).toHaveAccessibleName('Actions for Noted Set');
	const items = menu(page).getByRole('menuitem');
	await expect(items).toHaveText(
		['Open', 'Rename', 'Duplicate', 'Disable', 'Pin data', 'Edit pinned data', 'Execute step', 'Execute previous nodes', 'Copy', 'Delete'].map((label) => new RegExp(`^${label}`))
	);
	// The first item has focus, and the arrows move it.
	await expect(items.first()).toBeFocused();
	await page.keyboard.press('ArrowDown');
	await expect(items.nth(1)).toBeFocused();
	await page.keyboard.press('End');
	await expect(items.last()).toBeFocused();
	await page.keyboard.press('ArrowDown');
	await expect(items.first()).toBeFocused();

	// Escape closes it and focus goes back to the node.
	await page.keyboard.press('Escape');
	await expect(menu(page)).toHaveCount(0);
	await expect(node(page, 'noted')).toBeFocused();

	// So does a press anywhere else.
	await node(page, 'noted').click({ button: 'right' });
	await expect(menu(page)).toBeVisible();
	await canvas(page).click({ position: { x: 400, y: 300 } });
	await expect(menu(page)).toHaveCount(0);

	// And panning the canvas, which would leave the menu behind its node.
	await node(page, 'noted').click({ button: 'right' });
	await expect(menu(page)).toBeVisible();
	await canvas(page).hover({ position: { x: 400, y: 300 } });
	await page.mouse.wheel(0, 120);
	await expect(menu(page)).toHaveCount(0);
});

test('Disable, Pin, Duplicate and Delete from the context menu act on the node, and an enabled-again node reads Disable', async ({ page, server }) => {
	await open(page, server.baseURL);

	await node(page, 'noted').click({ button: 'right' });
	await menu(page).getByRole('menuitem', { name: /^Disable/ }).click();
	await expect(menu(page)).toHaveCount(0);
	await expect(node(page, 'noted').locator('[data-disabled="true"]')).toHaveCount(1);

	// The disabled node's menu now offers the opposite.
	await node(page, 'noted').click({ button: 'right' });
	await expect(menu(page).getByRole('menuitem', { name: /^Enable/ })).toBeVisible();
	await page.keyboard.press('Escape');

	// Pin does what the P key does. Nothing has run, so there is no output to
	// pin: the node is not pinned empty, the pinned-data editor opens instead
	// and says why, and leaving it pins nothing (FEAT-70j6dn).
	await node(page, 'manual').click({ button: 'right' });
	await menu(page).getByRole('menuitem', { name: /^Pin data/ }).click();
	await expect(menu(page)).toHaveCount(0);
	const pinEditor = page.getByTestId('pinned-data-dialog');
	await expect(pinEditor).toBeVisible();
	await expect(pinEditor.getByTestId('pinned-data-note')).toContainText('no output from a run yet');
	await pinEditor.getByRole('button', { name: 'Cancel' }).click();
	await expect(pinEditor).toHaveCount(0);
	await expect(node(page, 'manual').locator('[data-pinned="true"]')).toHaveCount(0);
	// The P key follows the same rule, and saving the editor is what pins.
	await node(page, 'manual').click();
	await page.keyboard.press('p');
	await expect(pinEditor).toBeVisible();
	await pinEditor.getByTestId('pinned-data-save').click();
	await expect(pinEditor).toHaveCount(0);
	await expect(node(page, 'manual').locator('[data-pinned="true"]')).toHaveCount(1);
	await node(page, 'manual').click({ button: 'right' });
	await menu(page).getByRole('menuitem', { name: /^Unpin data/ }).click();
	await expect(node(page, 'manual').locator('[data-pinned="true"]')).toHaveCount(0);

	const nodes = canvas(page).locator('.svelte-flow__node');
	await expect(nodes).toHaveCount(3);
	await node(page, 'noted').click({ button: 'right' });
	await menu(page).getByRole('menuitem', { name: /^Duplicate/ }).click();
	await expect(nodes).toHaveCount(4);

	await node(page, 'off').click({ button: 'right' });
	await menu(page).getByRole('menuitem', { name: /^Delete/ }).click();
	await expect(nodes).toHaveCount(3);
	await expect(node(page, 'off')).toHaveCount(0);
});

test('the menu of a node the opening inspector cuts off stays open, and the node comes into view once it closes', async ({ page, server }) => {
	await open(page, server.baseURL);

	// How far the last node reaches past the canvas's edge, less the 16 px the
	// editor keeps clear when it brings a node into view. Three nodes fitted in
	// this window put it at 822..890; the 360 px rail leaves the canvas 872.
	const overflow = async () => {
		const [tile, area] = [(await node(page, 'off').boundingBox())!, (await canvas(page).boundingBox())!];
		return tile.x + tile.width - (area.x + area.width - 16);
	};
	expect(await overflow()).toBeLessThanOrEqual(0);

	await node(page, 'off').click({ button: 'right' });
	const inspector = page.getByTestId('node-inspector');
	await expect(inspector).toBeVisible();
	await inspector.evaluate((element) => Promise.all(element.getAnimations().map((animation) => animation.finished)));
	// The right click selected the node and the inspector took its column. The
	// canvas holds still under the menu: panning to the node closed it.
	expect(await overflow()).toBeGreaterThan(0);
	await expect(menu(page)).toHaveAccessibleName('Actions for Disabled Set');
	// The menu was asked for at the node's centre, which would run it under
	// the rail: it is kept inside the canvas the rail leaves.
	const [box, area] = [(await menu(page).boundingBox())!, (await canvas(page).boundingBox())!];
	expect(box.x + box.width).toBeLessThanOrEqual(area.x + area.width);

	await page.keyboard.press('Escape');
	await expect(menu(page)).toHaveCount(0);
	await expect(node(page, 'off')).toBeFocused();
	await expect.poll(overflow).toBeLessThanOrEqual(0);
});

test('a node cut off by the inspector comes into view when its menu is left for the inspector, or reopened and closed', async ({ page, server }) => {
	await open(page, server.baseURL);
	const overflow = async () => {
		const [tile, area] = [(await node(page, 'off').boundingBox())!, (await canvas(page).boundingBox())!];
		return tile.x + tile.width - (area.x + area.width - 16);
	};
	const inspector = page.getByTestId('node-inspector');

	await node(page, 'off').click({ button: 'right' });
	await expect(menu(page)).toBeVisible();
	await expect(inspector).toBeVisible();
	expect(await overflow()).toBeGreaterThan(0);
	await inspector.getByRole('tab').first().click();
	await expect(menu(page)).toHaveCount(0);
	await expect.poll(overflow).toBeLessThanOrEqual(0);

	// A second right click on the node closes the first menu with a press on
	// the canvas and changes no selection: the pan is still owed.
	await page.reload();
	await expect(node(page, 'off')).toBeVisible();
	await node(page, 'off').click({ button: 'right' });
	await expect(inspector).toBeVisible();
	await node(page, 'off').click({ button: 'right', position: { x: 6, y: 6 } });
	await expect(menu(page)).toBeVisible();
	expect(await overflow()).toBeGreaterThan(0);
	await page.keyboard.press('Escape');
	await expect.poll(overflow).toBeLessThanOrEqual(0);
});

test('a menu opened inside a multi-selection acts on all of it, and on its own for a node outside it', async ({ page, server }) => {
	const workflow = await open(page, server.baseURL);

	await node(page, 'noted').click();
	await page.keyboard.press('ControlOrMeta+a');
	await node(page, 'noted').click({ button: 'right' });
	await expect(menu(page)).toHaveAccessibleName('Actions for 3 selected nodes');
	// Open and Rename name one node; Disable reads for what the D key would do
	// (one of the three is enabled, so it disables).
	await expect(menu(page).getByRole('menuitem')).toHaveText(['Duplicate', 'Disable', 'Pin data', 'Copy', 'Delete'].map((label) => new RegExp(`^${label}`)));
	await menu(page).getByRole('menuitem', { name: /^Disable/ }).click();
	await expect(canvas(page).locator('[data-disabled="true"]')).toHaveCount(3);

	// A node outside the selection is acted on alone.
	await canvas(page).click({ position: { x: 400, y: 500 } });
	await node(page, 'manual').click({ button: 'right' });
	await expect(menu(page)).toHaveAccessibleName('Actions for Manual Trigger');
	await menu(page).getByRole('menuitem', { name: /^Enable/ }).click();
	await expect(canvas(page).locator('[data-disabled="true"]')).toHaveCount(2);

	await save(page);
	const document = await stored(server.baseURL, workflow.id);
	expect(document.nodes.filter((candidate: any) => candidate.disabled === true).map((candidate: any) => candidate.id).sort()).toEqual(['noted', 'off']);
});

test('Shift+F10 on a focused node opens its menu', async ({ page, server }) => {
	await open(page, server.baseURL);

	await node(page, 'noted').focus();
	await page.keyboard.press('Shift+F10');
	await expect(menu(page)).toBeVisible();
	await expect(menu(page).getByRole('menuitem').first()).toBeFocused();
	// Choosing with the keyboard works: Enter on Open opens the inspector.
	await page.keyboard.press('Enter');
	await expect(menu(page)).toHaveCount(0);
	await expect(page.getByRole('region', { name: /Noted Set/ }).first()).toBeVisible();
});

test('Settings edits the disabled flag, the note and whether it shows in the flow, and all of it is saved', async ({ page, server }) => {
	const workflow = await open(page, server.baseURL);

	await node(page, 'off').click();
	await page.getByRole('tab', { name: 'Settings' }).click();
	const disabled = page.getByRole('switch', { name: 'Disabled', exact: true });
	await expect(disabled).toHaveAttribute('aria-checked', 'true');
	await disabled.click();
	await expect(disabled).toHaveAttribute('aria-checked', 'false');
	await expect(node(page, 'off').locator('[data-disabled]')).toHaveCount(0);

	// Typing a note and turning the flag on draws it under the node.
	const notes = page.getByRole('textbox', { name: 'Notes' });
	await expect(notes).toHaveValue('Kept in the document, not shown');
	await notes.fill('Check the date format first');
	await expect(canvas(page).getByText('Check the date format first')).toHaveCount(0);
	const inFlow = page.getByRole('switch', { name: 'Display note in flow' });
	await inFlow.click();
	await expect(inFlow).toHaveAttribute('aria-checked', 'true');
	await expect(node(page, 'off').getByText('Check the date format first')).toBeVisible();

	await save(page);
	const document = await stored(server.baseURL, workflow.id);
	const saved = document.nodes.find((candidate: any) => candidate.id === 'off');
	expect(saved.disabled).toBeUndefined();
	expect(saved.settings).toEqual({ notes: 'Check the date format first', notesInFlow: true });

	// Clearing the note takes the keys out rather than saving empty ones.
	await notes.fill('');
	await inFlow.click();
	await expect(inFlow).toHaveAttribute('aria-checked', 'false');
	await save(page);
	const cleared = (await stored(server.baseURL, workflow.id)).nodes.find((candidate: any) => candidate.id === 'off');
	expect(cleared.settings).toBeUndefined();
});

// FEAT-4bvcrb and FEAT-ktasef: the run-state language on the replay and, live,
// on the editor canvas. One workflow serves both: a step that puts out three
// items, a step that fails, and a step the run never reaches.
const code = (id: string, name: string, x: number, jsCode: string) => ({ id, name, type: 'kilasflow.jsCode', typeVersion: 1, position: { x, y: 0 }, parameters: { mode: 'runOnceForAllItems', jsCode } });
const FAILING_DOCUMENT = {
	schemaVersion: 1,
	name: 'Run states',
	nodes: [
		{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
		code('prepare', 'Prepare', 240, 'return [1, 2, 3].map((n) => ({ json: { n } }))'),
		code('call', 'Call API', 480, "throw new Error('request failed with status 500')"),
		code('after', 'After', 720, 'return items')
	],
	connections: [
		{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'prepare', port: 'main' } },
		{ id: 'c2', kind: 'main', source: { nodeId: 'prepare', port: 'main' }, target: { nodeId: 'call', port: 'main' } },
		{ id: 'c3', kind: 'main', source: { nodeId: 'call', port: 'main' }, target: { nodeId: 'after', port: 'main' } }
	],
	settings: {}
};

const runState = (scope: Locator, id: string) => scope.locator(`.svelte-flow__node[data-id="${id}"] [data-run-status]`);

/** The colours a run state paints a node with: its border, its ring and its badge. */
function statePaint(wrapper: Locator): Promise<string[]> {
	return wrapper.evaluate((element) => {
		const tile = element.querySelector('.kf-node-tile')!;
		const badge = element.querySelector('.kf-run-badge');
		return [getComputedStyle(tile).borderTopColor, getComputedStyle(tile, '::after').outlineColor, badge ? getComputedStyle(badge).backgroundColor : ''].filter(Boolean);
	});
}

/** The hue of a computed colour, or null for a grey: the canvas tokens are declared in oklch and computed in it. */
function hueOf(color: string): number | null {
	const match = /^oklch\(([\d.]+) ([\d.]+) ([\d.]+)/.exec(color);
	if (!match) throw new Error(`not an oklch colour: ${color}`);
	return Number(match[2]) < 0.03 ? null : Number(match[3]);
}

test('a failed run opens on its failed step, however late the node catalogue comes', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, FAILING_DOCUMENT);
	const execution = await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, workflow.id));
	let documentRead = () => {};
	const afterDocument = new Promise<void>((resolve) => (documentRead = resolve));
	await page.route('**/api/v1/executions/*/document', async (route) => {
		await route.fulfill({ response: await route.fetch() });
		documentRead();
	});
	await page.route('**/api/v1/node-types', async (route) => {
		await afterDocument;
		await expect(page.getByRole('heading', { name: FAILING_DOCUMENT.name })).toBeVisible();
		await route.continue();
	});

	await page.goto(`${server.baseURL}/executions/${execution.id}`);
	await expect(runState(page.getByTestId('execution-canvas'), 'call')).toHaveAttribute('data-run-state', 'error');
	const step = page.getByRole('complementary', { name: 'Node data' });
	await expect(step.getByRole('heading', { name: 'Call API' })).toBeVisible();

	// A reader can still put the step away.
	await page.getByTestId('execution-canvas').locator('.svelte-flow__pane').click({ position: { x: 20, y: 200 } });
	await expect(step.getByRole('heading')).toHaveCount(0);
});

test('a failed replay draws success, error and not-reached three ways, none of them in the accent', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, FAILING_DOCUMENT);
	const execution = await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, workflow.id));
	expect(execution.status).toBe('failed');

	await page.goto(`${server.baseURL}/executions/${execution.id}`);
	const replay = page.locator('[data-testid="execution-canvas"]');
	await expect(runState(replay, 'prepare')).toHaveAttribute('data-run-state', 'success');
	await expect(runState(replay, 'call')).toHaveAttribute('data-run-state', 'error');
	await expect(runState(replay, 'after')).toHaveAttribute('data-run-state', 'skipped');

	// Each state says what it is, not only shows it.
	await expect(runState(replay, 'prepare').getByRole('img', { name: 'Succeeded, 3 items' })).toBeVisible();
	await expect(runState(replay, 'prepare').locator('.kf-run-badge-count')).toHaveText('3');
	await expect(runState(replay, 'call').getByRole('img', { name: 'Failed' })).toBeVisible();
	await expect(runState(replay, 'after').locator('.kf-run-badge')).toHaveCount(0);
	await expect(replay.locator('.svelte-flow__edge-label')).toHaveText(['1 item', '3 items']);

	// Three treatments, told apart by shape: a check pill, a square × on a
	// thick outline, and a dimmed tile with no badge.
	const shape = (id: string) =>
		runState(replay, id).evaluate((element) => {
			const tile = element.querySelector('.kf-node-tile')!;
			const badge = element.querySelector('.kf-run-badge');
			return [getComputedStyle(tile, '::after').content === 'none' ? 'no ring' : 'ring', getComputedStyle(tile).opacity, badge ? getComputedStyle(badge).borderTopLeftRadius : 'no badge'].join(' / ');
		});
	const shapes = [await shape('prepare'), await shape('call'), await shape('after')];
	expect(new Set(shapes).size, shapes.join(' | ')).toBe(3);

	// None of it in the turmeric accent (hue 90 to 100): success, error and
	// the neutral not-reached each speak in a hue of their own.
	for (const id of ['prepare', 'call', 'after']) {
		for (const color of await statePaint(runState(replay, id))) {
			const hue = hueOf(color);
			if (hue !== null) expect(hue < 85 || hue > 105, `${id} paints ${color}`).toBe(true);
		}
	}
	// A status no longer repaints a port: reached or not, every port, the
	// trigger's included, keeps the one neutral port colour.
	const ports = await replay.locator('.svelte-flow__node .kf-port').evaluateAll((elements) => [...new Set(elements.map((element) => getComputedStyle(element).borderTopColor))]);
	expect(ports).toHaveLength(1);
});

const execute = (page: Page) => page.getByTestId('toolbar-run').click();

async function openDocument(page: Page, baseURL: string, document: Record<string, unknown>): Promise<void> {
	const workflow = await createWorkflow(baseURL, document);
	await page.goto(`${baseURL}/app/workflows/${workflow.id}`);
	await expect(canvas(page)).toBeVisible();
	await expect(canvas(page).locator('.svelte-flow__node').first()).toBeVisible();
}

test('Execute draws the run on the editor canvas, and a node opens with its data from that run', async ({ page, server }) => {
	await openDocument(page, server.baseURL, FAILING_DOCUMENT);
	// Nothing has run: no node says anything about a run.
	await expect(canvas(page).locator('[data-run-state]')).toHaveCount(0);

	await execute(page);
	await expect(runState(canvas(page), 'call')).toHaveAttribute('data-run-state', 'error');
	await expect(runState(canvas(page), 'prepare')).toHaveAttribute('data-run-state', 'success');
	await expect(runState(canvas(page), 'prepare').getByRole('img', { name: 'Succeeded, 3 items' })).toBeVisible();
	await expect(runState(canvas(page), 'call').getByRole('img', { name: 'Failed' })).toBeVisible();
	// The node the run never reached stays as it was.
	await expect(node(page, 'after').locator('[data-run-state]')).toHaveCount(0);
	// The wires carry what the run sent down them.
	await expect(canvas(page).locator('[data-edge-items="c2"]')).toHaveText('3 items');
	await expect(canvas(page).locator('[data-edge-items="c3"]')).toHaveCount(0);
	// The end of the run is announced once, in the status strip, by node name.
	await expect(page.getByRole('alert').filter({ hasText: 'Call API' })).toHaveCount(1);

	// Clicking a node shows what it took in and put out in that run.
	await node(page, 'prepare').click();
	const lastRun = page.getByRole('region', { name: 'Last run of Prepare' });
	await expect(lastRun).toBeVisible();
	// Output opens as a table and Input as a schema; JSON is one click away,
	// and the choice carries to the next node's panes.
	const outPane = lastRun.locator('[data-run-pane="out"]');
	await expect(outPane.getByTestId('run-pane-count')).toHaveText('3 items');
	await expect(outPane.getByRole('columnheader', { name: 'n', exact: true })).toBeVisible();
	await expect(lastRun.locator('[data-run-pane="in"] [data-run-body="schema"]')).toBeVisible();
	// The trigger's item is `{}`: the pane says so rather than drawing an empty box.
	await expect(lastRun.locator('[data-run-pane="in"]').getByTestId('run-only-empty')).toHaveText('1 item, each with no fields.');
	await outPane.getByRole('radio', { name: 'JSON' }).click();
	await expect(lastRun.locator('[data-run-payload="out"]')).toContainText('"n": 3');
	await expect(lastRun.locator('[data-run-payload="out"]')).not.toContainText('pairedItem');
	// Below 1024 px the inspector is a dialog over the canvas, and the run's
	// data is there too, under the properties (FEAT-p1k6ve). Checked while
	// Prepare is still selected, then back to the wide layout: at 900 px the
	// sidebar covers part of the canvas, so clicking another node there is not
	// what this test is about.
	const wide = page.viewportSize();
	await page.setViewportSize({ width: 900, height: 800 });
	const dialog = page.getByRole('dialog', { name: 'Prepare properties' });
	await expect(dialog).toBeVisible();
	const narrowRun = dialog.getByRole('region', { name: 'Last run of Prepare' });
	await expect(narrowRun).toBeVisible();
	await expect(narrowRun.locator('[data-run-payload="out"]')).toContainText('"n": 3');
	if (wide) await page.setViewportSize(wide);
	await expect(dialog).toHaveCount(0);
	await node(page, 'call').click();
	await expect(page.getByRole('region', { name: 'Last run of Call API' })).toContainText('request failed with status 500');
	// A node with no run in it has no such section.
	await node(page, 'after').click();
	await expect(page.getByTestId('node-last-run')).toHaveCount(0);
});

// FEAT-70j6dn: pin a node's output from the last run, edit it as JSON, and run
// one step of the unsaved canvas without a revision being created for it.
const STEP_DOCUMENT = {
	schemaVersion: 1,
	name: 'Step runs',
	nodes: [
		{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
		code('prepare', 'Prepare', 240, 'return [1, 2, 3].map((n) => ({ json: { n } }))'),
		code('shape', 'Shape', 480, 'return items.map((item) => ({ json: { doubled: item.json.n * 2 } }))'),
		code('after', 'After', 720, 'return items')
	],
	connections: [
		{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'prepare', port: 'main' } },
		{ id: 'c2', kind: 'main', source: { nodeId: 'prepare', port: 'main' }, target: { nodeId: 'shape', port: 'main' } },
		{ id: 'c3', kind: 'main', source: { nodeId: 'shape', port: 'main' }, target: { nodeId: 'after', port: 'main' } }
	],
	settings: {}
};

/** Replaces the text of the pinned-data editor, as a paste over a select-all. */
async function typePinnedData(page: Page, text: string): Promise<void> {
	const editor = page.getByTestId('pinned-data-dialog').getByRole('textbox', { name: 'Items (JSON)' });
	await editor.click();
	await page.keyboard.press('ControlOrMeta+A');
	await editor.evaluate((element, pasted) => {
		const data = new DataTransfer();
		data.setData('text/plain', pasted);
		element.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
	}, text);
}

test('a step runs alone on the last run’s data, P pins that data, and autosave keeps the edited pin the step runs with', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, STEP_DOCUMENT);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(node(page, 'after')).toBeVisible();
	const revision = async () => (await (await fetch(`${server.baseURL}/api/v1/workflows/${workflow.id}`)).json()).latestVersion.id;
	const saved = await revision();

	await execute(page);
	await expect(runState(canvas(page), 'after')).toHaveAttribute('data-run-state', 'success');

	// Execute step runs Shape and nothing after it, and feeds what is above it
	// from the run just made instead of executing it again.
	await node(page, 'shape').click();
	await page.getByRole('button', { name: 'Execute step Shape' }).click();
	await expect(runState(canvas(page), 'shape')).toHaveAttribute('data-run-status', 'succeeded');
	await expect(runState(canvas(page), 'prepare')).toHaveAttribute('data-run-status', 'reused');
	await expect(canvas(page).locator('[data-run-caption="prepare"]')).toHaveText('from the last run');
	await expect(node(page, 'after').locator('[data-run-state]')).toHaveCount(0);

	// P pins what Prepare put out, not an empty output.
	await node(page, 'prepare').click();
	await page.keyboard.press('p');
	await expect(page.getByTestId('pinned-data-dialog')).toHaveCount(0);
	await expect(node(page, 'prepare').locator('[data-pinned="true"]')).toHaveCount(1);
	await page.getByRole('button', { name: 'Edit pinned data of Prepare' }).click();
	const pinEditor = page.getByTestId('pinned-data-dialog');
	await expect(pinEditor.getByRole('textbox', { name: 'Items (JSON)' })).toContainText('"n": 3');

	// Text that is not a list of items is refused with the reason, and the pin stays.
	await typePinnedData(page, '[{"n": 21}, 5]');
	await pinEditor.getByTestId('pinned-data-save').click();
	await expect(pinEditor.getByTestId('pinned-data-error')).toContainText('Item 2 is not an object');
	await typePinnedData(page, '[{"n": 21}');
	await pinEditor.getByTestId('pinned-data-save').click();
	await expect(pinEditor.getByTestId('pinned-data-error')).toContainText('not valid JSON');
	await typePinnedData(page, '[{"n": 21}]');
	await pinEditor.getByTestId('pinned-data-save').click();
	await expect(pinEditor).toHaveCount(0);

	// Autosave keeps the edited pin once the edits pause: a new revision holds it.
	await expect.poll(revision).not.toBe(saved);
	await expect.poll(async () => JSON.stringify((await stored(server.baseURL, workflow.id)).pinData ?? null)).toContain('"n":21');
	await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeDisabled();

	// The step runs with the edited pin replayed in place of Prepare.
	await node(page, 'shape').click();
	await page.getByRole('button', { name: 'Execute step Shape' }).click();
	await expect(runState(canvas(page), 'shape')).toHaveAttribute('data-run-status', 'succeeded');
	const shapeRun = page.getByRole('region', { name: 'Last run of Shape' });
	await shapeRun.locator('[data-run-pane="out"]').getByRole('radio', { name: 'JSON' }).click();
	await expect(shapeRun.locator('[data-run-payload="out"]')).toContainText('"doubled": 42');
	const [latest] = await listExecutionIds(server.baseURL, workflow.id);
	const record = await waitForExecution(server.baseURL, latest);
	expect(record.destinationNodeId).toBe('shape');

	// The execution page replays that run, pin included.
	await page.goto(`${server.baseURL}/executions/${latest}`);
	await expect(page.locator('.svelte-flow__node[data-id="prepare"] [data-pinned="true"]')).toHaveCount(1);
});

test('a running node spins and its wire marches, a timer wait says when it resumes, and both end as counts', async ({ page, server }) => {
	await openDocument(page, server.baseURL, {
		...FAILING_DOCUMENT,
		name: 'Run states: slow and waiting',
		nodes: [
			FAILING_DOCUMENT.nodes[0],
			code('prepare', 'Prepare', 240, 'const end = Date.now() + 2500; while (Date.now() < end) {} return [1, 2].map((n) => ({ json: { n } }))'),
			{ id: 'call', name: 'Pause', type: 'kilasflow.wait', typeVersion: 1, position: { x: 480, y: 0 }, parameters: { resume: 'timeInterval', amount: 3, unit: 'seconds' } },
			code('after', 'After', 720, 'return items')
		]
	});
	await execute(page);

	// Running: the state, its name, and the dash on the wire that leaves it.
	await expect(runState(canvas(page), 'prepare')).toHaveAttribute('data-run-state', 'running');
	await expect(runState(canvas(page), 'prepare').getByRole('img', { name: 'Running' })).toBeVisible();
	await expect(canvas(page).locator('.svelte-flow__edge[data-id="c2"] .kf-edge-running')).toHaveCount(1);
	await expect(canvas(page).locator('.svelte-flow__edge[data-id="c3"] .kf-edge-running')).toHaveCount(0);

	// Waiting is its own state, and a timer says when it resumes.
	await expect(runState(canvas(page), 'call')).toHaveAttribute('data-run-state', 'waiting');
	await expect(canvas(page).locator('[data-run-caption="call"]')).toHaveText(/^Resumes at /);
	await expect(runState(canvas(page), 'call').getByRole('img', { name: /^Waiting, Resumes at / })).toBeVisible();
	await expect(runState(canvas(page), 'prepare')).toHaveAttribute('data-run-state', 'success');
	await expect(canvas(page).locator('.kf-edge-running')).toHaveCount(0);

	// The wait ends on its own and the run finishes behind it.
	await expect(runState(canvas(page), 'after')).toHaveAttribute('data-run-state', 'success', { timeout: 30_000 });
	await expect(runState(canvas(page), 'call')).toHaveAttribute('data-run-state', 'success');
	await expect(canvas(page).locator('[data-run-caption="call"]')).toHaveCount(0);
	await expect(canvas(page).locator('[data-edge-items="c3"]')).toHaveText('2 items');
});

test('a loop body counts its runs and its wires sum the iterations', async ({ page, server }) => {
	const step = (id: string, name: string, type: string, x: number, parameters: Record<string, unknown> = {}) => ({ id, name, type, typeVersion: 1, position: { x, y: 0 }, parameters });
	await openDocument(page, server.baseURL, {
		schemaVersion: 1,
		name: 'Run states: loop',
		nodes: [
			FAILING_DOCUMENT.nodes[0],
			code('emit', 'Emit', 200, 'return [1, 2, 3, 4, 5].map((n) => ({ json: { n } }))'),
			step('loop', 'Loop', 'kilasflow.loop', 400, { batchSize: 2 }),
			step('body', 'Body', 'kilasflow.noOp', 600),
			step('done', 'Done', 'kilasflow.noOp', 800)
		],
		connections: [
			{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'emit', port: 'main' } },
			{ id: 'c2', kind: 'main', source: { nodeId: 'emit', port: 'main' }, target: { nodeId: 'loop', port: 'main' } },
			{ id: 'c3', kind: 'main', source: { nodeId: 'loop', port: 'loop' }, target: { nodeId: 'body', port: 'main' } },
			{ id: 'c4', kind: 'main', source: { nodeId: 'body', port: 'main' }, target: { nodeId: 'loop', port: 'main' } },
			{ id: 'c5', kind: 'main', source: { nodeId: 'loop', port: 'done' }, target: { nodeId: 'done', port: 'main' } }
		],
		settings: {}
	});
	await execute(page);

	// Five items in batches of two: the body ran three times.
	await expect(canvas(page).locator('[data-run-caption="body"]')).toHaveText('3 runs');
	await expect(runState(canvas(page), 'body').getByRole('img', { name: 'Succeeded, 5 items, 3 runs' })).toBeVisible();
	// Cumulative, not the last iteration's one item.
	await expect(canvas(page).locator('[data-edge-items="c3"]')).toHaveText('5 items');
	await expect(canvas(page).locator('[data-edge-items="c4"]')).toHaveText('5 items');
	await expect(runState(canvas(page), 'done')).toHaveAttribute('data-run-state', 'success');
	// The loop hands each item out on `loop` and again on `done`: it counts
	// them once (FEAT-p1k6ve), not ten.
	await expect(runState(canvas(page), 'loop').locator('[data-run-badge="success"]')).toHaveText('5');

	// Each iteration stays reachable from the inspector. The trace holds a
	// fourth, pruned row for the body, which the selector leaves out, so it
	// agrees with the badge's 3 runs; the default is the last run.
	await node(page, 'body').click();
	const lastRun = page.getByRole('region', { name: 'Last run of Body' });
	await expect(lastRun.getByText('Run 3 of 3')).toBeVisible();
	await lastRun.getByRole('button', { name: 'Previous run' }).click();
	await expect(lastRun.getByText('Run 2 of 3')).toBeVisible();

	// Switching the body off after the run leaves its badge, and those of
	// everything it feeds, from before the edit; what came before it keeps
	// its own. Switching it back on makes the run current again.
	await node(page, 'body').click();
	await page.keyboard.press('d');
	await expect(runState(canvas(page), 'body')).toHaveAttribute('data-run-stale', 'true');
	await expect(runState(canvas(page), 'done')).toHaveAttribute('data-run-stale', 'true');
	await expect(runState(canvas(page), 'emit')).not.toHaveAttribute('data-run-stale', 'true');
	await expect(canvas(page).locator('[data-edge-items="c3"]')).toHaveAttribute('data-run-stale', 'true');
	await expect(canvas(page).locator('[data-edge-items="c2"]')).not.toHaveAttribute('data-run-stale', 'true');
	await expect(runState(canvas(page), 'body').getByRole('img', { name: /from before your last edit$/ })).toBeVisible();
	await page.keyboard.press('d');
	await expect(canvas(page).locator('[data-run-stale="true"]')).toHaveCount(0);
});

test('a run refused by validation names each blocking node once, badges it, and opens it', async ({ page, server }) => {
	await openDocument(page, server.baseURL, {
		schemaVersion: 1,
		name: 'Run states: refused',
		nodes: [
			FAILING_DOCUMENT.nodes[0],
			{ id: 'call', name: 'Call CRM', type: 'kilasflow.httpRequest', typeVersion: 1, position: { x: 240, y: 0 }, parameters: {} }
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'call', port: 'main' } }],
		settings: {}
	});
	await execute(page);

	// One line per fault, in one place: the node by its name with the reason,
	// never the bare refusal.
	const problems = page.getByTestId('canvas-problems');
	await expect(problems).toContainText('This workflow can’t run yet. Fix these first:');
	const list = page.getByRole('list', { name: 'Workflow validation issues' });
	await expect(list.getByRole('listitem')).toHaveText(['Call CRM: URL is required']);
	await expect(page.getByText('URL is required')).toHaveCount(1);
	const listed = list.getByRole('button', { name: /Call CRM/ });
	// The reasons are the answer: the bare refusal is not repeated under them.
	await expect(page.getByText('workflow validation failed')).toHaveCount(0);
	// The offending node is badged, and no node pretends to have run.
	await expect(node(page, 'call').locator('[data-invalid="true"]')).toHaveCount(1);
	await expect(canvas(page).locator('[data-run-state]')).toHaveCount(0);

	// The line opens the node, and leaves the keyboard in its panel.
	await listed.click();
	const panel = page.getByRole('region', { name: 'Call CRM properties' });
	await expect(panel).toBeVisible();
	await expect(page.getByTestId('node-inspector')).toBeFocused();
	// Closed with its cross it stays away, until the run is asked for again.
	await problems.getByRole('button', { name: 'Dismiss' }).click();
	await expect(problems).toHaveCount(0);
	await execute(page);
	await expect(problems).toBeVisible();
});

test('a run on a 200-node canvas redraws only the nodes its events are about', async ({ page, server }) => {
	const COUNT = 200;
	const steps = Array.from({ length: COUNT }, (_, index) => ({ id: `n${index}`, name: `Step ${index}`, type: 'kilasflow.noOp', typeVersion: 1, position: { x: 200 * ((index % 20) + 1), y: 140 * Math.floor(index / 20) }, parameters: {} }));
	await openDocument(page, server.baseURL, {
		schemaVersion: 1,
		name: 'Run states: 200 nodes',
		nodes: [FAILING_DOCUMENT.nodes[0], ...steps],
		connections: steps.map((step, index) => ({ id: `e${index}`, kind: 'main', source: { nodeId: index === 0 ? 'manual' : `n${index - 1}`, port: 'main' }, target: { nodeId: step.id, port: 'main' } })),
		settings: {}
	});
	await expect(canvas(page).locator('.svelte-flow__node')).toHaveCount(COUNT + 1);

	// Count, per node, the animation frames in which anything inside it was
	// touched. The feed delivers about two events per node (started,
	// completed), folded once per frame; a canvas that re-rendered every node
	// on each fold would touch every node in every one of those frames.
	await page.evaluate(() => {
		const touched = new Map<string, number>();
		let frames = 0;
		let pending = new Set<string>();
		const flush = () => {
			if (pending.size > 0) {
				frames += 1;
				for (const id of pending) touched.set(id, (touched.get(id) ?? 0) + 1);
				pending = new Set();
			}
			requestAnimationFrame(flush);
		};
		requestAnimationFrame(flush);
		new MutationObserver((records) => {
			for (const record of records) {
				const target = record.target instanceof Element ? record.target : record.target.parentElement;
				const id = target?.closest('.svelte-flow__node')?.getAttribute('data-id');
				if (id) pending.add(id);
			}
		}).observe(document.querySelector('[data-testid="workflow-canvas"]')!, { subtree: true, childList: true, attributes: true, characterData: true });
		(window as unknown as { __runRedraws: () => { frames: number; perNode: number[] } }).__runRedraws = () => ({ frames, perNode: [...touched.values()] });
	});

	await execute(page);
	await expect(runState(canvas(page), `n${COUNT - 1}`)).toHaveAttribute('data-run-state', 'success', { timeout: 60_000 });
	await expect(canvas(page).locator('[data-run-state="success"]')).toHaveCount(COUNT + 1);

	const { frames, perNode } = await page.evaluate(() => (window as unknown as { __runRedraws: () => { frames: number; perNode: number[] } }).__runRedraws());
	const worst = Math.max(...perNode);
	const total = perNode.reduce((sum, count) => sum + count, 0);
	// A node is touched when it starts, when it finishes, and when the trace
	// replaces the feed at the end: a handful of frames, however long the run.
	expect(worst, `${frames} frames redrew something; the busiest node was touched in ${worst}`).toBeLessThanOrEqual(6);
	expect(total).toBeLessThanOrEqual((COUNT + 1) * 4);
});
