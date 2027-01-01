import type { Page } from '@playwright/test';

import { apiJson } from '../fixtures/datastore';
import { expect, test } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// What the canvas says is said whole: an agent's slots carry their full
// names, a step's name is not cut at the first twenty letters, and a sticky
// note is typed where it is read.

const node = (id: string, name: string, type: string, x: number, y: number, parameters: Record<string, unknown> = {}) => ({
	id,
	name,
	type: `kilasflow.${type}`,
	typeVersion: 1,
	position: { x, y },
	parameters
});
const DOCUMENT = {
	schemaVersion: 1,
	name: 'Answer orders from the shop and tell the team',
	nodes: [
		node('chat', 'When chat message received', 'chatTrigger', 0, 0),
		node('agent', 'Support agent', 'agent', 300, 0, { prompt: '{{ $json.chatInput }}' }),
		node('note', 'Sticky Note', 'stickyNote', 0, 240, { content: '1. First\n2. Second', width: 240, height: 160 })
	],
	connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'chat', port: 'main' }, target: { nodeId: 'agent', port: 'main' } }],
	settings: {}
};
const tile = (page: Page, id: string) => page.locator(`[data-testid="workflow-canvas"] .svelte-flow__node[data-id="${id}"]`);

test('slot labels, step names and the workflow name are whole; the next step clears the agent', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const labels = tile(page, 'agent').locator('[data-attachment-label]');
	await expect(labels.first()).toBeVisible();

	// No label is cut, and none reaches into the next one.
	const boxes = await labels.evaluateAll((elements) =>
		elements.map((element) => {
			const text = element.firstElementChild!.getBoundingClientRect();
			return { name: element.textContent, cut: element.scrollHeight > element.clientHeight + 1 || element.scrollWidth > element.clientWidth + 1, left: text.left, right: text.right };
		})
	);
	expect(boxes.length).toBeGreaterThan(2);
	for (const [index, box] of boxes.entries()) {
		expect(box.cut, JSON.stringify(box)).toBe(false);
		if (index > 0) expect(box.left, JSON.stringify(boxes)).toBeGreaterThanOrEqual(boxes[index - 1]!.right - 0.5);
	}
	const name = tile(page, 'chat').getByText('When chat message received');
	expect(await name.evaluate((element) => element.scrollHeight <= element.clientHeight + 1 && element.scrollWidth <= element.clientWidth + 1)).toBe(true);

	// One Tidy up, not two.
	await expect(page.getByRole('button', { name: 'Tidy up' })).toHaveCount(1);

	// A step added from the agent's own port stands clear of its tile.
	await tile(page, 'agent').locator('[data-add-step]').click();
	await page.keyboard.type('no operation');
	await page.keyboard.press('Enter');
	const added = page.locator('.svelte-flow__node', { hasText: 'No Operation' }).locator('.kf-node-tile');
	await expect(added).toBeVisible();
	const from = (await tile(page, 'agent').locator('.kf-node-tile').boundingBox())!;
	const to = (await added.boundingBox())!;
	expect(to.x - (from.x + from.width)).toBeGreaterThan(40);

	// On a phone the toolbar keeps enough of the workflow's name to know it by.
	await page.setViewportSize({ width: 390, height: 844 });
	expect((await page.getByTestId('workflow-title').boundingBox())!.width).toBeGreaterThanOrEqual(90);
});

test("a node's second line is clear of the names of its slots, and no name is cut", async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Two hubs',
		nodes: [
			node('openai', 'OpenAI', 'openAi', 0, 0, { resource: 'text', operation: 'message' }),
			node('store', 'Vector Store', 'vectorStore', 400, 0, { mode: 'insert', collection: 'docs' })
		],
		connections: [],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	for (const id of ['openai', 'store']) {
		const labels = tile(page, id).locator('[data-attachment-label]');
		await expect(labels.first()).toBeVisible();
		const line = (await tile(page, id).locator('[data-node-subtitle]').boundingBox())!;
		for (const label of await labels.all()) {
			expect((await label.boundingBox())!.y, `${id}: ${await label.textContent()}`).toBeGreaterThanOrEqual(line.y + line.height);
			expect(await label.evaluate((one) => one.scrollWidth <= one.clientWidth && one.scrollHeight <= one.clientHeight + 1), `${id}: ${await label.textContent()}`).toBe(true);
		}
	}
});

test('a sticky note is typed on the note, as one undoable edit', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const note = tile(page, 'note');
	// The numbers of an ordered list are kept.
	await expect(note).toContainText('2. Second');

	await note.dblclick();
	const field = page.getByTestId('sticky-note-field');
	await expect(field).toBeFocused();
	await expect(field).toHaveValue('1. First\n2. Second');
	// Letters the canvas has shortcuts for are only letters here.
	await page.keyboard.type('\ndnp?');
	await page.keyboard.press('Backspace');
	await page.keyboard.press('Escape');
	await expect(field).toHaveCount(0);
	await expect(note).toBeFocused();
	await expect(note).toContainText('dnp');
	await expect(page.getByTestId('undo-toolbar')).toBeEnabled();

	await page.keyboard.press('ControlOrMeta+s');
	await expect
		.poll(async () => (await apiJson(server.baseURL, 'GET', `/workflows/${workflow.id}`)).latestVersion.document.nodes.find((item: { id: string }) => item.id === 'note')?.parameters?.content)
		.toBe('1. First\n2. Second\ndnp');
	await page.keyboard.press('ControlOrMeta+z');
	await expect(note).not.toContainText('dnp');
});
