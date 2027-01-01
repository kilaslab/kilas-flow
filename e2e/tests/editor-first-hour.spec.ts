import type { Locator, Page } from '@playwright/test';

import { apiJson } from '../fixtures/datastore';
import { expect, test } from '../fixtures';
import { createWorkflow, listExecutionIds } from '../helpers/seed';

// What a person meets in their first hour on the canvas: filling an agent's
// slots one after the other, trying a form, building with the keyboard alone,
// and reading a run without losing what was typed.

const node = (id: string, name: string, type: string, x: number, parameters: Record<string, unknown> = {}) => ({ id, name, type: `kilasflow.${type}`, typeVersion: 1, position: { x, y: 0 }, parameters });
const main = (id: string, source: string, target: string) => ({ id, kind: 'main', source: { nodeId: source, port: 'main' }, target: { nodeId: target, port: 'main' } });
const flow = (name: string, nodes: unknown[], connections: unknown[] = []) => ({ schemaVersion: 1, name, nodes, connections, settings: {} });
const canvas = (page: Page) => page.getByTestId('workflow-canvas');
const tiles = (page: Page) => canvas(page).locator('.svelte-flow__node');
const search = (page: Page) => page.getByRole('combobox', { name: 'Search nodes' });

async function open(page: Page, baseURL: string, document: Record<string, unknown>): Promise<string> {
	const workflow = await createWorkflow(baseURL, document);
	await page.goto(`${baseURL}/app/workflows/${workflow.id}`);
	await expect(canvas(page)).toBeVisible();
	return workflow.id;
}
async function pick(page: Page, query: string): Promise<void> {
	await expect(search(page)).toBeFocused();
	await page.keyboard.type(query);
	await page.keyboard.press('Enter');
	await expect(page.getByTestId('node-picker')).toHaveCount(0);
}
const box = async (locator: Locator) => (await locator.boundingBox())!;

for (const width of [1440, 1280]) {
	test(`an agent's slots are filled one after the other at ${width} px, with nothing in the way`, async ({ page, server }) => {
		await page.setViewportSize({ width, height: 800 });
		await open(page, server.baseURL, flow('Shop helper', [node('chat', 'When chat message received', 'chatTrigger', 0)]));
		await canvas(page).locator('[data-add-step="chat"]').click();
		await pick(page, 'AI Agent');
		// Plain clicks: one that lands on the toolbar of the node just added, or
		// on the panel, fails here.
		await canvas(page).getByRole('button', { name: /^Add a Chat Model to/ }).click();
		await pick(page, 'OpenAI-Compatible Chat Model');
		await canvas(page).getByRole('button', { name: /^Add a Memory to/ }).click();
		await pick(page, 'Simple Memory');
		await canvas(page).getByRole('button', { name: /^Add a Tools to/ }).click();
		await pick(page, 'Calculator');
		await expect(tiles(page)).toHaveCount(5);
		await expect(canvas(page).locator('.svelte-flow__edge')).toHaveCount(4);
	});
}

test('a step added after a wide node stands clear of it', async ({ page, server }) => {
	await open(page, server.baseURL, flow('Wide', [node('agent', 'Agent', 'agent', 0)]));
	const agent = canvas(page).locator('.svelte-flow__node[data-id="agent"]');
	await agent.click();
	await page.keyboard.press('Tab');
	await pick(page, 'No Operation');
	const added = tiles(page).filter({ hasText: 'No Operation' });
	await expect(added).toHaveClass(/selected/);
	await expect
		.poll(async () => {
			const wide = await box(agent);
			return (await box(added)).x - (wide.x + wide.width);
		})
		.toBeGreaterThan(20);
});

test('a small workflow is built, run and saved with the keyboard alone', async ({ page, server }) => {
	const id = await open(page, server.baseURL, flow('By keyboard', []));
	// The first step is a trigger, as it is with the mouse. Tab is still the
	// page's own on one that was just opened; N adds a step from the start.
	await page.keyboard.press('n');
	await expect(page.getByRole('heading', { name: 'Choose a trigger' })).toBeVisible();
	await page.keyboard.press('Escape');
	await expect(page.getByTestId('node-picker')).toHaveCount(0);
	await page.keyboard.press('n');
	await pick(page, 'manual');
	await page.keyboard.press('n');
	await pick(page, 'HTTP Request');
	// From the new step the first Tab goes into its panel.
	const panel = page.getByTestId('node-inspector');
	await expect(panel).toBeFocused();
	await expect(panel.getByRole('tabpanel')).toBeVisible();
	await page.keyboard.press('Tab');
	await expect.poll(() => panel.getByRole('tabpanel').evaluate((element) => element.contains(document.activeElement))).toBe(true);
	const url = panel.getByRole('textbox', { name: 'URL', exact: true });
	for (let i = 0; i < 20 && !(await url.evaluate((element) => element === document.activeElement)); i += 1) await page.keyboard.press('Tab');
	await expect(url).toBeFocused();
	await page.keyboard.type(`${server.baseURL}/healthz`);

	// The + of a port opens the picker with the caret in its search, and
	// Escape gives the focus back to the +.
	const plus = canvas(page).getByRole('button', { name: 'Add a step after HTTP Request' });
	await plus.focus();
	await page.keyboard.press('Enter');
	await expect(search(page)).toBeFocused();
	await page.keyboard.press('Escape');
	await expect(page.getByTestId('node-picker')).toHaveCount(0);
	await expect(plus).toBeFocused();
	// Escape closes it from anywhere in the editor, not from its search only.
	await page.keyboard.press('Enter');
	await expect(search(page)).toBeFocused();
	await page.getByRole('button', { name: 'Zoom In' }).focus();
	await page.keyboard.press('Escape');
	await expect(page.getByTestId('node-picker')).toHaveCount(0);
	await plus.focus();
	await page.keyboard.press('Enter');
	await pick(page, 'No Operation');
	await expect(tiles(page)).toHaveCount(3);
	await expect(canvas(page).locator('.svelte-flow__edge')).toHaveCount(2);

	await page.keyboard.press('ControlOrMeta+s');
	await expect(page.getByTestId('toolbar-save')).toBeDisabled();
	await page.keyboard.press('ControlOrMeta+Enter');
	await expect.poll(() => listExecutionIds(server.baseURL, id)).toHaveLength(1);
	await expect(page.getByTestId('canvas-problems')).toHaveCount(0);
});

test('a form is tried by answering its questions, and as JSON for whoever wants it', async ({ page, server }) => {
	const id = await open(
		page,
		server.baseURL,
		flow('Contact form', [
			node('form', 'Contact form', 'formTrigger', 0, {
				path: 'contact',
				formTitle: 'Contact us',
				formFields: { values: [{ fieldLabel: 'Full name', requiredField: true, placeholder: 'Rina' }, { fieldLabel: 'Email', fieldType: 'email' }, { fieldLabel: 'Topic', fieldType: 'dropdown', fieldOptions: { values: [{ option: 'Price' }, { option: 'Help' }] } }] }
			}),
			node('done', 'Done', 'noOp', 280)
		], [main('c1', 'form', 'done')])
	);
	await page.getByTestId('canvas-execute').click();
	const dialog = page.getByTestId('sample-input-dialog');
	const name = dialog.getByLabel('Full name');
	await expect(name).toHaveValue('Rina');
	await expect(dialog.getByLabel('Email')).toHaveValue('name@example.com');
	await expect(dialog.getByRole('combobox', { name: 'Topic' })).toHaveText('Price');
	// A required answer is asked for, not run without.
	await name.fill('');
	await dialog.getByTestId('sample-input-run').click();
	await expect(dialog.getByText('Full name is required')).toBeVisible();
	await expect(name).toBeFocused();
	await name.fill('Budi');
	await dialog.getByRole('button', { name: 'Edit as JSON' }).click();
	await expect(dialog.getByLabel('Submission (JSON)')).toContainText('"Full name": "Budi"');
	await dialog.getByRole('button', { name: 'Back to the form' }).click();
	await expect(name).toHaveValue('Budi');
	await dialog.getByTestId('sample-input-run').click();
	await expect(dialog).toHaveCount(0);
	await expect(page.getByTestId('canvas-notes')).toContainText('Run succeeded');

	const [runID] = await listExecutionIds(server.baseURL, id);
	const run = (await apiJson(server.baseURL, 'GET', `/executions/${runID}`)) as unknown;
	expect(JSON.stringify(run)).toContain('"Full name":"Budi"');

	// Switched on, the form itself is one click away.
	await page.getByTestId('editor-active-switch').click();
	await expect(page.getByTestId('editor-active-switch')).toBeChecked();
	// The button takes no press in the half second after a run ended.
	await expect(async () => {
		if (!(await dialog.isVisible())) await page.getByTestId('canvas-execute').click();
		await expect(name).toHaveValue('Budi', { timeout: 1_000 });
	}).toPass();
	await expect(dialog.getByRole('link', { name: /Open the form/ })).toHaveAttribute('href', /\/webhook\//);
});

test('a run opens in a tab of its own, and a step run from its toolbar keeps the focus', async ({ page, server }) => {
	await open(page, server.baseURL, flow('Unsaved', [node('manual', 'Manual Trigger', 'manual', 0), node('wait', 'Pause', 'wait', 280, { resume: 'timeInterval', amount: 1, unit: 'seconds' })], [main('c1', 'manual', 'wait')]));
	const pause = canvas(page).locator('.svelte-flow__node[data-id="wait"]');
	await pause.click();
	await page.keyboard.press('ArrowRight');
	await expect(page.locator('[data-workflow-editor] header')).toContainText('Unsaved changes');
	const runStep = page.locator('[data-run-step="wait"]');
	await runStep.click();
	await expect(runStep).toHaveAttribute('aria-disabled', 'true');
	await expect(runStep).toBeFocused();
	await expect(page.getByTestId('canvas-notes')).toContainText('Run succeeded');
	await expect(runStep).toBeFocused();
	const opened = page.context().waitForEvent('page');
	await page.getByRole('link', { name: /View execution/ }).click();
	await expect.poll(async () => (await opened).url()).toMatch(/\/executions\/exec_/);
	await expect(page.getByTestId('unsaved-leave-dialog')).toHaveCount(0);
	await expect(tiles(page)).toHaveCount(2);
});

test('on a phone the switch and the name stay in sight, and a toast leaves the run button free', async ({ page, server }) => {
	await page.setViewportSize({ width: 390, height: 844 });
	await open(page, server.baseURL, flow('A chat flow with a rather long name', [node('chat', 'When chat message received', 'chatTrigger', 0)]));
	const onScreen = async (locator: Locator) => {
		const at = await box(locator);
		return at.x >= 0 && at.x + at.width <= 390;
	};
	expect(await onScreen(page.getByTestId('editor-active-switch'))).toBe(true);
	expect((await box(page.getByTestId('workflow-title'))).width).toBeGreaterThan(90);
	expect(await onScreen(page.getByTestId('toolbar-save'))).toBe(true);
	await page.getByTestId('toolbar-add-step').click();
	await page.keyboard.press('Escape');
	await page.getByTestId('workflow-title').click();
	await page.keyboard.type('Renamed');
	await page.keyboard.press('Enter');
	await page.keyboard.press('ControlOrMeta+s');
	const toast = page.locator('[data-sonner-toast]').first();
	await expect(toast).toBeVisible();
	const chat = page.getByTestId('workflow-chat-button');
	await expect.poll(async () => (await box(toast)).y + (await box(toast)).height <= (await box(chat)).y).toBe(true);
	await chat.click();
	await expect(chat).toHaveAttribute('aria-expanded', 'true');
});

test('on a slow line a new workflow lands on the editor’s outline while its code still loads', async ({ page, server }) => {
	await page.goto(`${server.baseURL}/app/workflows`);
	await page.getByRole('button', { name: 'New workflow' }).first().click();
	await page.getByLabel('Workflow name').fill('On a slow line');
	await page.route(/\.js(\?|$)/, async (route) => {
		await new Promise((done) => setTimeout(done, 1_000));
		await route.continue();
	});
	await page.keyboard.press('Enter');
	await expect(page.getByTestId('editor-skeleton')).toBeVisible();
	await expect(canvas(page)).toBeVisible({ timeout: 20_000 });
	await expect(page.getByTestId('workflow-title')).toHaveText('On a slow line');
});

/** Holds every save's answer, as a slow server does, until `answer` is called; `refuse` answers with an error. */
async function holdSaves(page: Page, id: string) {
	let settle: (refused: boolean) => void = () => {};
	const held = new Promise<boolean>((resolve) => (settle = resolve));
	let saves = 0;
	await page.route(`**/api/v1/workflows/${id}`, async (route) => {
		if (route.request().method() !== 'PUT') return route.fallback();
		saves += 1;
		if (await held) await route.fulfill({ status: 503, contentType: 'application/problem+json', body: JSON.stringify({ title: 'Service Unavailable', status: 503, detail: 'not now' }) });
		else await route.continue();
	});
	return { count: () => saves, answer: () => settle(false), refuse: () => settle(true) };
}

test('Execute pressed while Save is still on its way runs once the save has answered', async ({ page, server }) => {
	const id = await open(page, server.baseURL, flow('Save, then run', []));
	await page.keyboard.press('n');
	await pick(page, 'manual');
	const saves = await holdSaves(page, id);
	await page.keyboard.press('ControlOrMeta+s');
	await expect.poll(saves.count).toBe(1);
	await page.keyboard.press('ControlOrMeta+Enter');
	saves.answer();

	await expect.poll(() => listExecutionIds(server.baseURL, id)).toHaveLength(1);
	expect(saves.count(), 'the run waited for that save and asked for no other').toBe(1);
});

test('Execute that waited for a save the server refused neither runs nor sends it again', async ({ page, server }) => {
	const id = await open(page, server.baseURL, flow('Refused save', []));
	await page.keyboard.press('n');
	await pick(page, 'manual');
	const saves = await holdSaves(page, id);
	await page.keyboard.press('ControlOrMeta+s');
	await expect.poll(saves.count).toBe(1);
	await page.keyboard.press('ControlOrMeta+Enter');
	saves.refuse();

	// The step is still there to save, and the page says what went wrong.
	await expect(page.getByText('not now').first()).toBeVisible();
	await expect(page.getByTestId('toolbar-save')).toBeEnabled();
	await page.waitForTimeout(500);
	expect(saves.count()).toBe(1);
	expect(await listExecutionIds(server.baseURL, id)).toHaveLength(0);
});

test('edits left behind on purpose are not saved by an Execute that was waiting', async ({ page, server }) => {
	const id = await open(page, server.baseURL, flow('Left behind', []));
	await page.keyboard.press('n');
	await pick(page, 'manual');
	const saves = await holdSaves(page, id);
	await page.keyboard.press('ControlOrMeta+s');
	await expect.poll(saves.count).toBe(1);
	await page.keyboard.press('ControlOrMeta+Enter');
	await page.keyboard.press('n');
	await pick(page, 'No Operation');
	await page.getByRole('link', { name: 'Executions', exact: true }).first().click();
	await page.getByRole('button', { name: 'Leave without saving' }).click();
	await expect(canvas(page)).toHaveCount(0);
	const answered = page.waitForResponse((response) => response.request().method() === 'PUT');
	saves.answer();
	await answered;

	await page.waitForTimeout(500);
	expect(saves.count(), 'only the save that was asked for').toBe(1);
	expect(await listExecutionIds(server.baseURL, id)).toHaveLength(0);
});

// Its own test: the one above holds a save in flight, which already keeps
// autosave waiting, so it cannot show the autosave timer behind the dialog.
test('the leave dialog keeps autosave waiting, so Leave without saving saves nothing', async ({ page, server }) => {
	const id = await open(page, server.baseURL, flow('Leave unsaved', []));
	let saves = 0;
	await page.route(`**/api/v1/workflows/${id}`, (route) => {
		if (route.request().method() === 'PUT') saves += 1;
		return route.fallback();
	});
	await page.keyboard.press('n');
	await pick(page, 'manual');
	await page.getByRole('link', { name: 'Executions', exact: true }).first().click();
	const leave = page.getByRole('button', { name: 'Leave without saving' });
	await expect(leave).toBeVisible();
	// Longer than the autosave pause, with the dialog asking.
	await page.waitForTimeout(2500);
	expect(saves, 'nothing saved while the dialog asks').toBe(0);
	await leave.click();
	await expect(canvas(page)).toHaveCount(0);
	await page.waitForTimeout(2000);
	expect(saves, 'nothing saved on the way out').toBe(0);
});
