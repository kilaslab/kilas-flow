import type { Locator } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createWorkflow } from '../helpers/seed';

// FEAT-kpn0m3 AC3: no region of the inspector stacks more than two bordered
// containers inside each other. A box in a box in a box is the "card soup"
// the audit measured on the IF, Switch and Set inspectors; past two levels a
// border no longer tells the eye what belongs together.

const condition = (left: string, type: string, operation: string, right: string) => ({
	leftValue: { mode: 'expression', value: left },
	operator: { type, operation },
	rightValue: right
});

const DOCUMENT = {
	schemaVersion: 1,
	name: 'Inspector nesting',
	nodes: [
		{ id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 } },
		{
			id: 'if',
			name: 'Big order?',
			type: 'kilasflow.if',
			typeVersion: 1,
			position: { x: 240, y: -160 },
			parameters: {
				conditions: {
					combinator: 'and',
					options: { caseSensitive: true },
					conditions: [condition('{{ $json.customer }}', 'string', 'startsWith', 'Toko'), condition('{{ $json.total }}', 'number', 'gte', '100000')]
				}
			}
		},
		{
			id: 'switch',
			name: 'Route by region',
			type: 'kilasflow.switch',
			typeVersion: 1,
			position: { x: 240, y: 0 },
			parameters: {
				rules: [
					{ conditions: { combinator: 'and', conditions: [condition('{{ $json.region }}', 'string', 'equals', 'Java')] }, outputKey: 'java' },
					{ conditions: { combinator: 'and', conditions: [condition('{{ $json.region }}', 'string', 'equals', 'Bali')] }, outputKey: 'bali' }
				],
				fallbackOutput: 'extra'
			}
		},
		{
			id: 'set',
			name: 'Shape order',
			type: 'kilasflow.set',
			typeVersion: 1,
			position: { x: 240, y: 160 },
			parameters: {
				assignments: {
					customer: { mode: 'expression', value: '{{ $json.customer }}' },
					total: { mode: 'fixed', value: '100000' }
				}
			}
		}
	],
	connections: [
		{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'if', port: 'main' } },
		{ id: 'c2', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'switch', port: 'main' } },
		{ id: 'c3', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'set', port: 'main' } }
	],
	settings: {}
};

/**
 * The deepest chain of bordered boxes inside `root`, with a path for the
 * failure message. A box is bordered when any side draws a visible line.
 * Form controls (input, textarea, select, button, [role=switch]) are the
 * leaves a border exists for, so they do not count as containers.
 */
async function deepestBorderedChain(root: Locator): Promise<{ depth: number; path: string }> {
	return root.evaluate((panel) => {
		const CONTROL = 'input, textarea, select, button, [role="switch"], [role="combobox"], [role="radio"], [role="tab"], code, kbd';
		const bordered = (element: Element) => {
			const style = getComputedStyle(element);
			if (style.display === 'none' || style.visibility === 'hidden') return false;
			return (['Top', 'Right', 'Bottom', 'Left'] as const).some((side) => {
				const width = parseFloat(style.getPropertyValue(`border-${side.toLowerCase()}-width`));
				const kind = style.getPropertyValue(`border-${side.toLowerCase()}-style`);
				const colour = style.getPropertyValue(`border-${side.toLowerCase()}-color`);
				return width > 0 && kind !== 'none' && !/rgba\([^)]*,\s*0\)|transparent/.test(colour);
			});
		};
		const describe = (element: Element) => {
			const name = element.tagName.toLowerCase();
			const label = element.getAttribute('aria-label') ?? element.getAttribute('data-testid') ?? '';
			return label ? `${name}[${label}]` : name;
		};
		let best = { depth: 0, path: '' };
		const walk = (element: Element, depth: number, path: string[]) => {
			for (const child of Array.from(element.children)) {
				if (child.matches(CONTROL)) continue;
				const counts = bordered(child) && (child as HTMLElement).offsetHeight > 0;
				const nextDepth = counts ? depth + 1 : depth;
				const nextPath = counts ? [...path, describe(child)] : path;
				if (nextDepth > best.depth) best = { depth: nextDepth, path: nextPath.join(' > ') };
				walk(child, nextDepth, nextPath);
			}
		};
		walk(panel, 0, []);
		return best;
	});
}

for (const [id, name] of [
	['if', 'Big order?'],
	['switch', 'Route by region'],
	['set', 'Shape order']
] as const) {
	test(`the ${id} inspector nests at most two bordered containers`, async ({ page, server }) => {
		const workflow = await createWorkflow(server.baseURL, DOCUMENT);
		await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
		await page.locator(`[data-testid="workflow-canvas"] .svelte-flow__node[data-id="${id}"]`).click();
		const region = page.getByRole('region', { name: `${name} properties` });
		await expect(region).toBeVisible();
		await expect(region.locator('[aria-busy="true"]')).toHaveCount(0);
		const chain = await deepestBorderedChain(region);
		expect(chain.depth, chain.path).toBeLessThanOrEqual(2);
	});
}
