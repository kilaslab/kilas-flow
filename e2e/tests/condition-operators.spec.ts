import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';
import { expectSelectValue, listedOptions, pickOption } from '../helpers/styled-select';

// FEAT-mxmjt7 UXE-19: a condition row's operator list is its type's own, and
// an operation only some types have (an array's length, a date's "on or
// after") is kept through a save rather than read back as "equals".

const DOCUMENT = {
	schemaVersion: 1,
	name: 'Condition Operators',
	nodes: [
		{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
		{ id: 'if', name: 'Check', type: 'kilasflow.if', typeVersion: 1, position: { x: 240, y: 0 }, parameters: {} }
	],
	connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'if', port: 'main' } }],
	settings: {}
};

test('the operator list follows the row’s type, and a length check survives a save', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.locator('[data-testid="workflow-canvas"] .svelte-flow__node[aria-label^="Check"]').click();

	const panel = page.getByRole('region', { name: 'Check properties' });
	await panel.getByRole('button', { name: 'Add condition' }).click();
	const type = panel.getByLabel('Conditions type 1', { exact: true });
	const operator = panel.getByLabel('Conditions operator 1', { exact: true });

	// A new row is a string row: text operators, no numbers or dates.
	await expectSelectValue(operator, 'equals');
	let offered = await listedOptions(page, operator);
	expect(offered).toContain('starts with');
	expect(offered).not.toContain('larger than');
	expect(offered).not.toContain('is true');

	// Number keeps "equals" and offers the comparisons, not the text checks.
	await pickOption(page, type, 'Number');
	await expectSelectValue(operator, 'equals');
	offered = await listedOptions(page, operator);
	expect(offered).toContain('larger than');
	expect(offered).not.toContain('starts with');

	// A list asks "larger than" of its length, so the question carries over.
	await pickOption(page, operator, 'larger than');
	await pickOption(page, type, 'Array');
	await expectSelectValue(operator, 'lengthGt');
	expect(await listedOptions(page, operator)).not.toContain('starts with');
	await panel.getByLabel('Conditions right value 1', { exact: true }).fill('2');

	await page.getByRole('button', { name: 'Save', exact: true }).click();
	await expect
		.poll(async () => {
			const response = await page.request.get(`${server.baseURL}/api/v1/workflows/${workflow.id}`);
			const saved = await response.json();
			const node = saved.latestVersion.document.nodes.find((entry: { id: string }) => entry.id === 'if');
			return node?.parameters?.conditions?.conditions?.[0]?.operator;
		})
		.toEqual({ type: 'array', operation: 'lengthGt' });

	await page.reload();
	await page.locator('[data-testid="workflow-canvas"] .svelte-flow__node[aria-label^="Check"]').click();
	const reloaded = page.getByRole('region', { name: 'Check properties' });
	await expectSelectValue(reloaded.getByLabel('Conditions operator 1', { exact: true }), 'lengthGt');
	await expectSelectValue(reloaded.getByLabel('Conditions type 1', { exact: true }), 'array');
});

// A row's left value is a parameter: typing `{{` makes it an expression, saved
// as the marker the engine resolves per item. Saved as text, the If node
// compared the literal "{{ $json.total }}" with 100 and took the false branch.
test('typing {{ into a condition’s left value saves an expression, and a reload shows its template', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.locator('[data-testid="workflow-canvas"] .svelte-flow__node[aria-label^="Check"]').click();

	const panel = page.getByRole('region', { name: 'Check properties' });
	await panel.getByRole('button', { name: 'Add condition' }).click();
	const left = panel.getByLabel('Conditions left value 1', { exact: true });
	const leftMode = panel.getByRole('switch', { name: 'Conditions left value 1: expression mode' });
	await expect(leftMode).toHaveAttribute('aria-checked', 'false');

	// `{{` opens the expression with its braces closed and the caret inside.
	await left.pressSequentially('{{');
	await expect(leftMode).toHaveAttribute('aria-checked', 'true');
	await expect(left).toHaveValue('{{  }}');
	await left.pressSequentially('$json.total');
	await expect(left).toHaveValue('{{ $json.total }}');

	await pickOption(page, panel.getByLabel('Conditions type 1', { exact: true }), 'Number');
	await pickOption(page, panel.getByLabel('Conditions operator 1', { exact: true }), 'larger than');
	await panel.getByLabel('Conditions right value 1', { exact: true }).fill('100');

	await page.getByRole('button', { name: 'Save', exact: true }).click();
	await expect
		.poll(async () => {
			const response = await page.request.get(`${server.baseURL}/api/v1/workflows/${workflow.id}`);
			const saved = await response.json();
			const node = saved.latestVersion.document.nodes.find((entry: { id: string }) => entry.id === 'if');
			const row = node?.parameters?.conditions?.conditions?.[0];
			return row && { leftValue: row.leftValue, rightValue: row.rightValue };
		})
		.toEqual({ leftValue: { mode: 'expression', value: '{{ $json.total }}' }, rightValue: '100' });

	await page.reload();
	await page.locator('[data-testid="workflow-canvas"] .svelte-flow__node[aria-label^="Check"]').click();
	const reloaded = page.getByRole('region', { name: 'Check properties' });
	await expect(reloaded.getByLabel('Conditions left value 1', { exact: true })).toHaveValue('{{ $json.total }}');
	await expect(reloaded.getByRole('switch', { name: 'Conditions left value 1: expression mode' })).toHaveAttribute('aria-checked', 'true');
	await expect(reloaded.getByRole('switch', { name: 'Conditions right value 1: expression mode' })).toHaveAttribute('aria-checked', 'false');
});

test('braces that were saved as plain text are pointed out, and one click makes them an expression', async ({ page, server }) => {
	const stored = async () => (await (await fetch(`${server.baseURL}/api/v1/workflows/${workflow.id}`)).json()).latestVersion.document.nodes[1].parameters.conditions.conditions[0];
	const workflow = await createWorkflow(server.baseURL, {
		schemaVersion: 1,
		name: 'Written by an agent',
		nodes: [
			{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
			{
				id: 'check',
				name: 'Check',
				type: 'kilasflow.if',
				typeVersion: 1,
				position: { x: 260, y: 0 },
				parameters: { conditions: { combinator: 'and', conditions: [{ leftValue: '{{ $json.tier }}', operator: { type: 'string', operation: 'equals' }, rightValue: 'gold' }], options: { caseSensitive: true } } }
			}
		],
		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'check', port: 'main' } }],
		settings: {}
	});
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await page.locator('[data-testid="workflow-canvas"] .svelte-flow__node[data-id="check"]').click();
	const panel = page.getByRole('region', { name: 'Check properties' });
	const notice = panel.locator('[data-braces-as-text]');
	await expect(notice).toHaveCount(1);
	await notice.getByRole('button', { name: 'Make it an expression' }).click();
	await expect(notice).toHaveCount(0);
	await expect(panel.getByLabel('Conditions left value 1', { exact: true })).toHaveValue('{{ $json.tier }}');
	await page.getByRole('button', { name: 'Save', exact: true }).click();
	await expect.poll(async () => (await stored()).leftValue).toEqual({ mode: 'expression', value: '{{ $json.tier }}' });
});
