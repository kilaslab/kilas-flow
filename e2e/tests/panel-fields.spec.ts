import type { Page, Route } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';
import { expectSelectValue, listedOptions, pickOption } from '../helpers/styled-select';

// The node panel's fields as somebody fills them in: what is typed is kept,
// what is suggested can be taken, and every control stays inside the panel.

const canvas = (page: Page) => page.locator('[data-testid="workflow-canvas"]');
const node = (page: Page, id: string) => canvas(page).locator(`.svelte-flow__node[data-id="${id}"]`);
const at = (id: string, name: string, type: string, x: number, parameters: Record<string, unknown> = {}) => ({ id, name, type, typeVersion: 1, position: { x, y: 0 }, parameters });
const PREPARE = at('prepare', 'Prepare', 'kilasflow.jsCode', 180, { jsCode: "return [{ json: { customer: 'Ayu', total: 12 } }]" });

async function stored(baseURL: string, id: string, nodeID: string): Promise<any> {
	const body = await (await fetch(`${baseURL}/api/v1/workflows/${id}`)).json();
	return body.latestVersion.document.nodes.find((candidate: any) => candidate.id === nodeID);
}

async function save(page: Page) {
	const button = page.getByRole('button', { name: 'Save', exact: true });
	await button.click();
	await expect(button).toBeDisabled();
}

test('typed braces suggest the step’s own fields, in a field and in a row', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Suggestions',
		nodes: [
			at('manual', 'Manual Trigger', 'kilasflow.manual', 0),
			PREPARE,
			at('render', 'Render', 'kilasflow.markdown', 360, { mode: 'markdownToHtml', markdown: 'x' }),
			at('shape', 'Shape', 'kilasflow.set', 540, { assignments: { assignments: [{ id: 'a', name: 'who', type: 'string', value: 'x' }] } })
		],
		connections: [['manual', 'prepare'], ['prepare', 'render'], ['prepare', 'shape']].map(([from, to]) => ({ id: `${from}-${to}`, kind: 'main', source: { nodeId: from, port: 'main' }, target: { nodeId: to, port: 'main' } })),
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.getByTestId('toolbar-run').click();
	await expect(node(page, 'shape').locator('[data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');

	await node(page, 'render').click();
	const render = page.getByRole('region', { name: 'Render properties' });
	await render.getByLabel('Markdown', { exact: true }).fill('');
	await render.getByLabel('Markdown', { exact: true }).click();
	// The braces close themselves with the caret between them, which is where
	// the suggestions have to look.
	await page.keyboard.type('Hi {{');
	const list = page.getByRole('listbox', { name: 'Markdown expression suggestions' });
	await expect(list.getByRole('option').first()).toContainText('$json.customer');
	await page.keyboard.type('$json.tot');
	await expect(list.getByRole('option')).toHaveCount(1);
	await page.keyboard.press('Enter');
	const markdown = render.getByRole('combobox', { name: 'Markdown', exact: true });
	await expect(markdown).toHaveValue('Hi {{ $json.total }}');
	await expect(list).toHaveCount(0);
	await expect(render.getByTestId('expression-result').locator('output')).toHaveText('Hi 12');
	// The caret is where the text can go on.
	await page.keyboard.type(' * 2');
	await expect(markdown).toHaveValue('Hi {{ $json.total * 2 }}');

	await node(page, 'shape').click();
	const shape = page.getByRole('region', { name: 'Shape properties' });
	const value = shape.getByLabel('Fields to set field value', { exact: true });
	await value.fill('');
	await value.click();
	await page.keyboard.type('{{$json.cus');
	await page.keyboard.press('Enter');
	await expect(value).toHaveValue('{{ $json.customer }}');
	await save(page);
	expect((await stored(server.baseURL, workflow.id, 'shape')).parameters.assignments.assignments[0].value).toEqual({ mode: 'expression', value: '{{ $json.customer }}' });
});

test('the suggestions are shown whole in a low window', async ({ page, server }) => {
	await page.setViewportSize({ width: 1280, height: 560 });
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Low window',
		nodes: [at('manual', 'Manual Trigger', 'kilasflow.manual', 0), at('render', 'Render', 'kilasflow.markdown', 180, { mode: 'markdownToHtml', markdown: 'x' })],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'render', port: 'main' } }],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	// After a run the panel also has its "Last run" part, which takes room from the fields.
	await page.getByTestId('toolbar-run').click();
	await expect(node(page, 'render').locator('[data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');
	await node(page, 'render').click();
	const panel = page.getByRole('region', { name: 'Render properties' });
	await panel.getByLabel('Markdown', { exact: true }).fill('');
	await panel.getByLabel('Markdown', { exact: true }).click();
	await page.keyboard.type('{{');

	const list = page.getByRole('listbox', { name: 'Markdown expression suggestions' });
	await expect(list.getByRole('option')).toHaveCount(8);
	await expect(list).toBeInViewport({ ratio: 1 });
	const box = (await list.boundingBox())!;
	expect(box.height).toBeGreaterThan(150);
	// Nothing lies over its edges or cuts them off.
	for (const y of [box.y + 6, box.y + box.height - 6]) {
		expect(await list.evaluate((element, [x, top]) => element.contains(document.elementFromPoint(x, top)), [box.x + 20, y] as const)).toBe(true);
	}
	// It goes over the box where there is no room under it, never on top of it.
	const field = (await panel.getByRole('combobox', { name: 'Markdown', exact: true }).boundingBox())!;
	expect(box.y >= field.y + field.height || box.y + box.height <= field.y).toBe(true);

	await list.getByRole('option').nth(1).click();
	await expect(list).toHaveCount(0);
	await expect(panel.getByRole('combobox', { name: 'Markdown', exact: true })).not.toHaveValue('{{  }}');
});

test('JSON is kept as it is typed, finished or not', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'JSON field',
		nodes: [at('manual', 'Manual Trigger', 'kilasflow.manual', 0), at('token', 'Token', 'kilasflow.jwt', 180, { claims: {} })],
		connections: [],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await node(page, 'token').click();
	const panel = page.getByRole('region', { name: 'Token properties' });
	const claims = panel.getByRole('textbox', { name: 'Claims', exact: true });

	// Saved from the keyboard, with the caret still in the field.
	// Key by key: laid out again on each one, the caret would run away.
	await claims.fill('');
	await claims.pressSequentially('{"sub": 7}');
	await expect(claims).toHaveValue('{"sub": 7}');
	await page.keyboard.press('ControlOrMeta+s');
	await expect.poll(async () => (await stored(server.baseURL, workflow.id, 'token')).parameters.claims).toEqual({ sub: 7 });
	await expect(claims).toHaveValue('{"sub": 7}');
	await expect(claims).toBeFocused();

	// Left half-written, it is still there to finish, and says what it lacks.
	await claims.fill('{"sub": 7, "scope": ');
	await node(page, 'manual').click();
	await node(page, 'token').click();
	await expect(claims).toHaveValue('{"sub": 7, "scope": ');
	await expect(panel.getByRole('alert')).toHaveText('This is not valid JSON yet.');

	// A text on its own is JSON too, and stays as it was typed.
	await claims.fill('"hello"');
	await panel.getByRole('textbox', { name: 'Node name' }).focus();
	await expect(claims).toHaveValue('"hello"');
	await expect(claims).not.toHaveAttribute('aria-invalid', 'true');
	await expect(panel.getByRole('alert')).toHaveCount(0);
});

// The editor saves by itself once the typing pauses, so the panel speaks up
// only about a change no save has taken.
test('the panel says that a change is still unsaved, and saves it', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'Hint', nodes: [at('manual', 'Manual Trigger', 'kilasflow.manual', 0), at('render', 'Render', 'kilasflow.markdown', 180, { mode: 'markdownToHtml', markdown: 'x' })], connections: [], settings: {} });
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await node(page, 'render').click();
	const panel = page.getByRole('region', { name: 'Render properties' });
	const hint = page.getByTestId('panel-save-hint');
	await expect(panel).toBeVisible();
	await expect(hint).toHaveCount(0);
	const refuse = (route: Route) => (route.request().method() === 'PUT' ? route.abort() : route.fallback());
	await page.route(`**/api/v1/workflows/${workflow.id}`, refuse);
	await panel.getByLabel('Markdown', { exact: true }).fill('# Hi');
	await expect(hint).toContainText('Unsaved changes');
	await page.unroute(`**/api/v1/workflows/${workflow.id}`, refuse);
	await hint.getByRole('button', { name: 'Save workflow' }).click();
	await expect(hint).toHaveCount(0);
	expect((await stored(server.baseURL, workflow.id, 'render')).parameters.markdown).toBe('# Hi');
	// The button went with the hint: focus is on the panel, not nowhere.
	expect(await page.evaluate(() => document.activeElement?.contains(document.querySelector('[aria-label="Render properties"]')))).toBe(true);
	expect(await page.evaluate(() => document.activeElement === document.body)).toBe(false);
});

test('a condition fits the panel, and a new row is ready to type in', async ({ page, server }) => {
	const expression = (value: string) => ({ mode: 'expression', value });
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Rows',
		nodes: [
			at('if', 'Is paid', 'kilasflow.if', 0, { conditions: { combinator: 'and', conditions: [{ leftValue: expression('{{ $json.customer.email.toLowerCase() }}'), operator: { type: 'string', operation: 'contains' }, rightValue: 'example.com' }] } }),
			at('http', 'Call API', 'kilasflow.httpRequest', 0, { url: 'https://api.test', sendHeaders: true, headers: { Accept: 'text/csv' } })
		].map((entry, index) => ({ ...entry, position: { x: index * 200, y: 0 } })),
		connections: [],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await node(page, 'if').click();
	const conditions = page.getByRole('region', { name: 'Is paid properties' });
	await expect(conditions.getByRole('button', { name: 'Remove condition 1' })).toBeVisible();
	const body = conditions.locator('#node-tabpanel');
	expect(await body.evaluate((element) => element.scrollWidth - element.clientWidth)).toBe(0);

	await conditions.getByRole('button', { name: 'Add condition' }).click();
	await page.keyboard.type('paid');
	await expect(conditions.getByLabel('Conditions left value 2', { exact: true })).toHaveValue('paid');

	await node(page, 'http').click();
	const http = page.getByRole('region', { name: 'Call API properties' });
	const headers = http.getByRole('group', { name: 'Headers', exact: true });
	await headers.getByRole('button', { name: 'Add field' }).click();
	await page.keyboard.type('X-Shop');
	await page.keyboard.press('Tab');
	await expect(headers.getByLabel('Headers field name', { exact: true }).last()).toHaveValue('X-Shop');

	// To Expression and back is no change, where it used to leave the text
	// "[object Object]" in their place.
	const mode = http.getByRole('switch', { name: 'Headers: expression mode', exact: true });
	await mode.click();
	await expect(http.getByRole('combobox', { name: 'Headers', exact: true })).toHaveValue(/"Accept": "text\/csv"/);
	await mode.click();
	await save(page);
	expect((await stored(server.baseURL, workflow.id, 'http')).parameters.headers).toEqual({ Accept: 'text/csv', 'X-Shop': '' });
});

test('HTTP Request asks once how it signs in', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'One question',
		nodes: [at('http', 'Call API', 'kilasflow.httpRequest', 0, { url: 'https://api.test' })],
		connections: [],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await node(page, 'http').click();
	const panel = page.getByRole('region', { name: 'Call API properties' });
	const way = panel.getByRole('combobox', { name: 'Authentication', exact: true });
	await expect(way).toHaveCount(1);
	await expect(way).toHaveText('None');
	await expect(panel.getByText('Generic auth type')).toHaveCount(0);
	expect(await listedOptions(page, way)).toEqual(expect.arrayContaining(['None', 'HTTP Basic Auth', 'HTTP Header Auth', 'A service’s own credential']));

	await pickOption(page, way, 'HTTP Header Auth');
	await expect(panel.getByRole('combobox', { name: 'HTTP Header Auth', exact: true })).toBeVisible();
	await pickOption(page, way, 'A service’s own credential');
	await expect(panel.getByRole('combobox', { name: 'HTTP Header Auth', exact: true })).toHaveCount(0);
	await expect(panel.getByRole('combobox', { name: 'Credential type', exact: true })).toBeVisible();
	await save(page);
	expect((await stored(server.baseURL, workflow.id, 'http')).parameters.authentication).toBe('predefinedCredentialType');

	await pickOption(page, way, 'None');
	await expectSelectValue(way, '');
	await save(page);
	expect((await stored(server.baseURL, workflow.id, 'http')).parameters.authentication).toBe('none');
});

test('an operation follows its resource', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Resource and operation',
		nodes: [at('chat', 'Tell', 'pack.telegram', 0, { resource: 'message', operation: 'sendMessage' })],
		connections: [],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await node(page, 'chat').click();
	const panel = page.getByRole('region', { name: 'Tell properties' });
	const resource = panel.locator('[data-field="resource"]').getByRole('combobox');
	const operation = panel.locator('[data-field="operation"]').getByRole('combobox');
	await expectSelectValue(operation, 'sendMessage');

	// Message's own operation means nothing to a file.
	await pickOption(page, resource, 'File');
	await expect(operation).not.toHaveAttribute('data-value', 'sendMessage');
	const picked = await operation.textContent();
	expect(await listedOptions(page, operation)).toContain(picked?.trim());
});
