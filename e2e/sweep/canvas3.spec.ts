import type { Page } from '@playwright/test';

import { createWorkflow } from '../helpers/seed';
import { frames, prepare, settle, shot, test, write } from './lib';

const node = (id: string, name: string, type: string, x: number, y: number, parameters: Record<string, unknown> = {}, settings?: Record<string, unknown>) => ({ id, name, type: `kilasflow.${type}`, typeVersion: 1, position: { x, y }, parameters, ...(settings ? { settings } : {}) });
const wire = (source: string, port: string, target: string, input = 'main') => ({ id: `${source}-${port}-${target}-${input}`, kind: 'main', source: { nodeId: source, port }, target: { nodeId: target, port: input } });
const flow = (name: string, nodes: unknown[], connections: unknown[]) => ({ schemaVersion: 1, name, nodes, connections, settings: {} });
const NAMES = ['New order', 'Refund request', 'Address change', 'Late delivery', 'Invoice copy', 'Bulk quote', 'Complaint', 'Everything else'];
const rules = (count: number) => ({ rules: Array.from({ length: count }, (_, i) => ({ outputKey: NAMES[i], conditions: [{ field: 'kind', operator: 'equals', value: `k${i}` }] })) });

/** A Switch with `count` outputs, a step on every other one, in the pitch the editor and n8n use. */
function fan(count: number, pitch: number) {
	const nodes: unknown[] = [node('start', 'Manual Trigger', 'manual', 0, 0), node('switch', `Sort by topic`, 'switch', 200, 0, rules(count))];
	const wires: unknown[] = [wire('start', 'main', 'switch')];
	for (let i = 0; i < count; i += 1) {
		if (count > 4 && i % 3 === 2) continue;
		nodes.push(node(`s${i}`, NAMES[i], 'noOp', 460, (i - (count - 1) / 2) * pitch));
		wires.push(wire('switch', String(i), `s${i}`));
	}
	return flow(`Switch with ${count}`, nodes, wires);
}
const MERGE = flow(
	'Merge with six',
	[node('start', 'Manual Trigger', 'manual', 0, 300), ...Array.from({ length: 6 }, (_, i) => node(`s${i}`, NAMES[i], 'noOp', 200, i * 120)), node('merge', 'Collect', 'merge', 440, 300, { mode: 'append', numberInputs: 6 }), node('end', 'Done', 'noOp', 620, 300)],
	[...Array.from({ length: 6 }, (_, i) => wire('start', 'main', `s${i}`)), ...Array.from({ length: 6 }, (_, i) => wire(`s${i}`, 'main', 'merge', `input${i + 1}`)), wire('merge', 'main', 'end')]
);
/** Rows of steps as a dense import has them: another tile right under the Switch. */
const DENSE = flow(
	'Dense import',
	[
		node('start', 'Manual Trigger', 'manual', 0, 0),
		node('switch', 'Sort by topic', 'switch', 200, 0, rules(6)),
		...Array.from({ length: 6 }, (_, i) => node(`s${i}`, NAMES[i], 'noOp', 440, -250 + i * 110)),
		node('below', 'Clean up', 'set', 200, 130, { assignments: { v: 'x' } }),
		node('above', 'Second trigger', 'webhook', 200, -140, { path: 'dense-import', httpMethod: 'POST' })
	],
	[wire('start', 'main', 'switch'), ...Array.from({ length: 6 }, (_, i) => wire('switch', String(i), `s${i}`))]
);
const PHONE = flow(
	'Orders to the team',
	[node('start', 'Manual Trigger', 'manual', 0, 0), node('shape', 'Shape order', 'set', 152, 0, { assignments: { v: 'x' } }), node('if', 'Paid?', 'if', 304, 0, { conditions: [{ field: 'v', operator: 'equals', value: 'x' }] }), node('push', 'Push to ledger', 'noOp', 480, 0)],
	[wire('start', 'main', 'shape'), wire('shape', 'main', 'if'), wire('if', 'true', 'push')]
);
const canvasOf = (page: Page) => page.getByTestId('workflow-canvas');

/** What of the canvas's floating parts goes past the canvas's own edge. */
const outside = (page: Page) =>
	page.evaluate(() => {
		const area = document.querySelector('[data-testid="workflow-canvas"]')!.getBoundingClientRect();
		const parts: Record<string, unknown>[] = [];
		for (const element of document.querySelectorAll('.svelte-flow__node-toolbar > *, [data-import-diagnostic], .kf-run-badge, [data-invalid-mark], .kf-node-tile, [data-add-step], [data-node-name]')) {
			const box = element.getBoundingClientRect();
			if (box.width === 0) continue;
			const over = { left: Math.round(area.left - box.left), top: Math.round(area.top - box.top), right: Math.round(box.right - area.right), bottom: Math.round(box.bottom - area.bottom) };
			if (Math.max(...Object.values(over)) > 0) parts.push({ what: element.className.toString().slice(0, 60) + (element.getAttribute('data-node-name') !== null ? ` ${element.textContent}` : ''), over, size: [Math.round(box.width), Math.round(box.height)] });
		}
		return { area: [area.left, area.top, area.width, area.height].map(Math.round), parts };
	});

for (const theme of ['dark', 'light'] as const)
	test(`fans ${theme}`, async ({ page, server }) => {
		await prepare(page, { theme, width: 1440, height: 900 });
		const out: Record<string, unknown> = {};
		for (const [name, document] of Object.entries({ four: fan(4, 120), six: fan(6, 110), eight: fan(8, 110), merge: MERGE, dense: DENSE })) {
			const saved = await createWorkflow(server.baseURL, { ...document, name: `${document.name} ${theme}` });
			await page.goto(`${server.baseURL}/app/workflows/${saved.id}`);
			await canvasOf(page).locator('.svelte-flow__node').first().waitFor();
			await settle(page);
			await shot(canvasOf(page), `${theme}-${name}`, { png: true });
			out[name] = await page.evaluate(() => [...document.querySelectorAll('.svelte-flow__node[data-id="switch"], .svelte-flow__node[data-id="merge"]')].map((e) => (e as HTMLElement).offsetHeight));
			if (name === 'four' || name === 'eight' || name === 'dense') {
				await page.getByRole('button', { name: 'Tidy up' }).click();
				await page.waitForTimeout(600);
				await shot(canvasOf(page), `${theme}-${name}-tidy`, { png: true });
			}
			if (name === 'four' || name === 'eight') {
				await page.goto(`${server.baseURL}/app/workflows/${saved.id}`);
				await canvasOf(page).locator('.svelte-flow__node').first().waitFor();
				await page.keyboard.press('ControlOrMeta+Enter');
				await page.waitForTimeout(2500);
				await shot(canvasOf(page), `${theme}-${name}-run`, { png: true });
				const list = await (await fetch(`${server.baseURL}/api/v1/executions`)).json();
				const id = (list.items ?? list.executions ?? list)[0]?.id;
				if (id) {
					await page.goto(`${server.baseURL}/executions/${id}`);
					await page.getByTestId('execution-canvas').locator('.svelte-flow__node').first().waitFor();
					await settle(page);
					await shot(page.getByTestId('execution-canvas'), `${theme}-${name}-replay`, { png: true });
				}
			}
		}
		write(`fans-${theme}`, out);
	});

for (const width of [360, 390])
	test(`phone ${width}`, async ({ page, server }) => {
		await prepare(page, { theme: 'dark', width, height: 800 });
		const saved = await createWorkflow(server.baseURL, { ...PHONE, name: `Orders ${width}` });
		const out: Record<string, unknown> = {};
		await page.goto(`${server.baseURL}/app/workflows/${saved.id}`);
		await canvasOf(page).locator('.svelte-flow__node').first().waitFor();
		await settle(page);
		await shot(page, `phone-${width}-open`, { png: true });
		out.open = await outside(page);
		for (const id of ['start', 'shape', 'if', 'push']) {
			await canvasOf(page).locator(`.svelte-flow__node[data-id="${id}"]`).click();
			await page.waitForTimeout(500);
			if (id === 'start') await shot(page, `phone-${width}-dialog`);
			await page.getByRole('dialog').getByRole('button', { name: /close/i }).first().click();
			await page.waitForTimeout(500);
			await shot(page, `phone-${width}-${id}`, { png: true });
			out[id] = await outside(page);
		}
		for (const id of ['start', 'push']) {
			// Panned up, as a thumb does it, with the step at an edge.
			await canvasOf(page).locator(`.svelte-flow__node[data-id="${id}"]`).click();
			await page.getByRole('dialog').getByRole('button', { name: /close/i }).first().click();
			const area = (await canvasOf(page).boundingBox())!;
			const tile = (await canvasOf(page).locator(`.svelte-flow__node[data-id="${id}"]`).boundingBox())!;
			await page.mouse.move(area.x + area.width / 2, area.y + area.height * 0.75);
			await page.mouse.wheel(0, tile.y - area.y - 6);
			await page.waitForTimeout(400);
			await shot(page, `phone-${width}-${id}-panned`, { png: true });
			out[`${id}-panned`] = await outside(page);
		}
		write(`phone-${width}`, out);
	});

/** 300 steps in rows, as an import has them. */
function large(count = 300) {
	const nodes = Array.from({ length: count }, (_, i) => (i === 0 ? node('n0', 'Manual Trigger', 'manual', 0, 0) : node(`n${i}`, `Step ${i}`, 'noOp', (i % 25) * 152, Math.floor(i / 25) * 160)));
	return flow('Large', nodes, Array.from({ length: count - 1 }, (_, i) => wire(`n${i}`, 'main', `n${i + 1}`)));
}
test('keyboard on 300', async ({ page, server }) => {
	test.setTimeout(400_000);
	await prepare(page, { theme: 'dark', width: 1440, height: 900 });
	const saved = await createWorkflow(server.baseURL, large());
	await page.goto(`${server.baseURL}/app/workflows/${saved.id}`);
	await canvasOf(page).locator('.svelte-flow__node').first().waitFor();
	await settle(page);
	await page.keyboard.press('0');
	await page.waitForTimeout(800);
	await shot(page, 'large-zoomed');
	const pan = await frames(page, async () => {
		const area = (await canvasOf(page).boundingBox())!;
		await page.mouse.move(area.x + area.width / 2, area.y + area.height / 2);
		for (let i = 0; i < 40; i += 1) {
			await page.mouse.wheel(i % 20 < 10 ? 60 : -60, i % 20 < 10 ? 20 : -20);
			await page.waitForTimeout(16);
		}
	});
	const mounted = await canvasOf(page).locator('.svelte-flow__node').count();
	await page.getByTestId('toolbar-add-step').focus();
	const reached: string[] = [];
	const slow: number[] = [];
	let entered = false;
	for (let i = 0; i < 1000; i += 1) {
		const at = Date.now();
		await page.keyboard.press('Tab');
		if (entered) await page.waitForFunction(() => document.activeElement !== document.body, null, { polling: 'raf' }).catch(() => undefined);
		const now = await page.evaluate(() => {
			const element = document.activeElement as HTMLElement | null;
			const item = element?.closest('.svelte-flow__node, .svelte-flow__edge') as HTMLElement | null;
			return item ? `${item.classList.contains('svelte-flow__edge') ? 'edge' : element === item ? 'node' : 'in'} ${item.dataset.id}` : `other ${element?.getAttribute('aria-label') ?? element?.textContent?.trim().slice(0, 30)}`;
		});
		slow.push(Date.now() - at);
		reached.push(now);
		if (!now.startsWith('other')) entered = true;
		else if (entered) break;
		if (i === 60 || i === 130) await shot(page, `large-tab-${i}`);
	}
	slow.sort((a, b) => a - b);
	write('large', { pan, mounted, stops: reached.length, nodes: new Set(reached.filter((r) => r.startsWith('node'))).size, median: slow[slow.length >> 1], worst: slow.at(-1), last: reached.slice(-3), reached: reached.slice(0, 60) });
});
