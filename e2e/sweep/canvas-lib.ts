import { createServer } from 'node:http';
import { once } from 'node:events';

import { test as base, type Page } from '@playwright/test';

import { agentChatDocument, startScriptedModel, type ScriptedModel } from '../helpers/chat';
import { startServer, type E2EServer } from '../helpers/server';
import { audit, frames, perf, prepare, settle, shot, write, type Look } from './lib';

export { expect } from '@playwright/test';
export { agentChatDocument, audit, frames, perf, prepare, settle, shot, write };

export interface Slow { origin: string; close: () => Promise<void> }
async function startSlow(): Promise<Slow & { endpoint: string }> {
	const server = createServer((request, response) => {
		const url = new URL(request.url ?? '/', 'http://x');
		setTimeout(() => {
			response.writeHead(Number(url.searchParams.get('status') ?? 200), { 'content-type': 'application/json' });
			response.end(JSON.stringify({ ok: true, rows: Array.from({ length: Number(url.searchParams.get('rows') ?? 1) }, (_, i) => ({ i, text: 'row '.repeat(12) })) }));
		}, Number(url.searchParams.get('ms') ?? 0));
	});
	server.listen(0, '127.0.0.1');
	await once(server, 'listening');
	const address = server.address() as { port: number };
	return { origin: `http://127.0.0.1:${address.port}`, endpoint: `127.0.0.1:${address.port}`, close: async () => { server.closeAllConnections(); server.close(); } };
}

export const test = base.extend<object, { model: ScriptedModel; slow: Slow; server: E2EServer }>({
	model: [async ({}, use) => { const m = await startScriptedModel(); await use(m); await m.close(); }, { scope: 'worker' }],
	slow: [async ({}, use) => { const s = await startSlow(); await use(s); await s.close(); }, { scope: 'worker' }],
	server: [async ({ model, slow }, use) => {
		const s = await startServer({ stubEndpoint: `${model.endpoint},${(slow as any).endpoint}` });
		await use(s);
		await s.close();
	}, { scope: 'worker' }]
});

export const node = (id: string, name: string, type: string, x: number, y: number, parameters: Record<string, unknown> = {}, extra: Record<string, unknown> = {}) => ({ id, name, type: type.includes('.') ? type : `kilasflow.${type}`, typeVersion: 1, position: { x, y }, parameters, ...extra });
export const main = (id: string, source: string, target: string, sourcePort = 'main', targetPort = 'main') => ({ id, kind: 'main', source: { nodeId: source, port: sourcePort }, target: { nodeId: target, port: targetPort } });
export const doc = (name: string, nodes: unknown[], connections: unknown[] = []) => ({ schemaVersion: 1, name, nodes, connections, settings: {} });

export const agentDoc = (name: string, baseUrl: string, stream = true) => doc(name, [
	node('chat', 'When chat message received', 'chatTrigger', 0, 0),
	node('agent', 'Support agent', 'agent', 300, 0, { systemMessage: 'You answer order questions for a small shop.', prompt: { mode: 'expression', value: '{{ $json.chatInput }}' } }),
	node('model', 'Chat model', 'chatModel', 200, 220, { model: 'scripted', baseUrl, stream }),
	node('memory', 'Conversation memory', 'memoryBuffer', 340, 220, { sessionIdType: 'fromInput', sessionKey: { mode: 'expression', value: '{{ $json.sessionId }}' } }),
	node('calc', 'Calculator', 'calculatorTool', 480, 220, { toolName: 'calculator', toolDescription: 'does arithmetic' }),
	node('vip', 'Is the customer a VIP member?', 'if', 640, 0, { conditions: { combinator: 'and', conditions: [{ leftValue: { mode: 'expression', value: '{{ $json.output }}' }, operator: { type: 'string', operation: 'contains' }, rightValue: 'vip' }] } }),
	node('desk', 'Tell the VIP desk about it', 'set', 900, -120, { assignments: { text: 'vip' } }),
	node('log', 'Log to the order table', 'set', 900, 120, { assignments: { text: 'log' } }),
	node('reply', 'Format reply', 'set', 1160, 0, { assignments: { output: { mode: 'expression', value: '{{ "Done: " + $json.text }}' } } })
], [
	main('c1', 'chat', 'agent'),
	{ id: 'c2', kind: 'ai_languageModel', source: { nodeId: 'model', port: 'model' }, target: { nodeId: 'agent', port: 'model' } },
	{ id: 'c3', kind: 'ai_memory', source: { nodeId: 'memory', port: 'memory' }, target: { nodeId: 'agent', port: 'memory' } },
	{ id: 'c4', kind: 'ai_tool', source: { nodeId: 'calc', port: 'tool' }, target: { nodeId: 'agent', port: 'tools' } },
	main('c5', 'agent', 'vip'), main('c6', 'vip', 'desk', 'true'), main('c7', 'vip', 'log', 'false'), main('c8', 'desk', 'reply'), main('c9', 'log', 'reply')
]);

/** n steps in rows of twenty behind one manual trigger. */
export const chain = (name: string, n: number) => {
	const nodes: any[] = [node('n0', 'Manual Trigger', 'manual', 0, 0)];
	const links: any[] = [];
	for (let i = 1; i < n; i += 1) {
		nodes.push(node(`n${i}`, `Step ${i}`, 'set', (i % 20) * 200, Math.floor(i / 20) * 180, { assignments: { [`v${i}`]: String(i) } }));
		links.push(main(`c${i}`, `n${i - 1}`, `n${i}`));
	}
	return doc(name, nodes, links);
};

export const flow = (slowOrigin: string, name = 'Nightly order sync') => doc(name, [
	node('manual', 'Manual Trigger', 'manual', 0, 0),
	node('load', 'Load orders', 'httpRequest', 280, 0, { method: 'GET', url: `${slowOrigin}/?ms=700` }),
	node('shape', 'Shape them', 'set', 560, 0, { assignments: { total: '18' } }),
	node('done', 'Done', 'noOp', 840, 0)
], [main('f1', 'manual', 'load'), main('f2', 'load', 'shape'), main('f3', 'shape', 'done')]);

export const canvas = (page: Page) => page.getByTestId('workflow-canvas');
export const tile = (page: Page, id: string) => canvas(page).locator(`.svelte-flow__node[data-id="${id}"]`);

export async function open(page: Page, server: E2EServer, id: string, look: Look = {}, path = ''): Promise<string[]> {
	const errors = await prepare(page, { width: 1440, height: 900, ...look });
	await page.goto(`${server.baseURL}/app/workflows/${id}${path}`);
	await page.waitForSelector(path ? '[data-testid="workflow-runs"]' : '[data-testid="workflow-canvas"]');
	await settle(page);
	return errors;
}

/** What has focus, short. */
export const focus = (page: Page) => page.evaluate(() => {
	const e = document.activeElement as HTMLElement | null;
	if (!e || e === document.body) return 'BODY';
	return `${e.tagName.toLowerCase()}[${(e.getAttribute('aria-label') ?? e.getAttribute('data-testid') ?? e.id ?? '').slice(0, 60)}|${(e.textContent ?? '').trim().slice(0, 30)}]`;
});

/** Named steps: a failing one is written down, the rest go on. */
export class Notes {
	out: Record<string, unknown> = {};
	constructor(private page: Page, private name: string) {}
	async step(key: string, run: () => Promise<unknown>): Promise<void> {
		try {
			this.out[key] = (await run()) ?? 'ok';
		} catch (error) {
			this.out[key] = `FAILED ${String(error).slice(0, 400)}`;
			await shot(this.page, `${this.name}/FAILED-${key.replaceAll(/\W+/g, '-')}`).catch(() => undefined);
		}
	}
	async shot(key: string, png = false) { await shot(this.page, `${this.name}/${key}`, { png }); }
	save(errors: string[] = []) { write(`${this.name}/notes`, { ...this.out, errors }); }
}

export const positions = (page: Page) => page.evaluate(() => Object.fromEntries(Array.from(document.querySelectorAll<HTMLElement>('.svelte-flow__node')).map((n) => { const m = new DOMMatrix(getComputedStyle(n).transform); return [n.dataset.id, `${Math.round(m.e)},${Math.round(m.f)}`]; })));
export const canvasTop = (page: Page) => page.evaluate(() => Math.round(document.querySelector('[data-testid="workflow-canvas"]')!.getBoundingClientRect().top));
export const viewport = (page: Page) => page.evaluate(() => (document.querySelector('.svelte-flow__viewport') as HTMLElement).style.transform);
