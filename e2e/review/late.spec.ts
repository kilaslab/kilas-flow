import { mkdirSync, appendFileSync } from 'node:fs';
import type { Page } from '@playwright/test';

import { test, expect } from '../fixtures';
import { createEmbedSession, createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';

// A server that keeps no event data over 1 KB for a run nobody watches: what somebody
// who opens the run late sees.
const SHOTS = 'visual/__screenshots__/linux';
mkdirSync(SHOTS, { recursive: true });
const node = (id: string, name: string, type: string, x: number, parameters: Record<string, unknown> = {}) => ({ id, name, type: 'kilasflow.' + type, typeVersion: 1, position: { x, y: 0 }, parameters });
const link = (from: string, to: string) => ({ id: from + to, kind: 'main', source: { nodeId: from, port: 'main' }, target: { nodeId: to, port: 'main' } });
const rows = (count: number) => `return Array.from({ length: ${count} }, (_, i) => ({ json: { i, text: 'row '.repeat(25) } }));`;
const flow = (name: string) => ({
	schemaVersion: 1, name, settings: {},
	nodes: [node('start', 'Start', 'manual', 0), node('rows', 'Make rows', 'jsCode', 220, { jsCode: rows(40) }), node('copy', 'Copy', 'noOp', 440), node('hold', 'Hold', 'wait', 660, { resume: 'webhook' }), node('pause', 'Pause', 'wait', 880, { resume: 'timeInterval', amount: 6, unit: 'seconds' }), node('after', 'More rows', 'jsCode', 1100, { jsCode: rows(30) }), node('end', 'End', 'noOp', 1320)],
	connections: [link('start', 'rows'), link('rows', 'copy'), link('copy', 'hold'), link('hold', 'pause'), link('pause', 'after'), link('after', 'end')]
});
const get = async (base: string, id: string) => (await fetch(`${base}/api/v1/executions/${id}`)).json();
const status = (base: string, id: string) => expect.poll(async () => (await get(base, id)).status, { timeout: 20_000 });
/** The events a reader gets who comes now, for a second. */
async function replay(base: string, id: string) {
	const stop = new AbortController();
	const timer = setTimeout(() => stop.abort(), 1000);
	let text = '';
	try {
		const answer = await fetch(`${base}/api/v1/executions/${id}/events`, { signal: stop.signal });
		for await (const part of answer.body as any) text += Buffer.from(part).toString();
	} catch { /* the second is over */ }
	clearTimeout(timer);
	return text.split('\n').filter((line) => line.startsWith('data: ')).map((line) => JSON.parse(line.slice(6)));
}
const say = (what: string) => { console.log('REVIEW ' + what); appendFileSync(`${SHOTS}/said.txt`, what + '\n'); };
async function look(page: Page, name: string, scope: any) {
	await page.waitForTimeout(700);
	await page.screenshot({ path: `${SHOTS}/${name}.png` });
	const words = await scope.locator('.svelte-flow__node').evaluateAll((nodes: Element[]) => nodes.map((n) => (n as HTMLElement).innerText.replace(/\s+/g, ' ') + ' [' + [...n.querySelectorAll('[aria-label],[title]')].map((x) => x.getAttribute('aria-label') ?? x.getAttribute('title')).join('; ') + ']'));
	const wires = await scope.locator('.svelte-flow__edgelabel-renderer, .svelte-flow__edge-labels').allInnerTexts().catch(() => []);
	say(`${name}: ${JSON.stringify(words)} wires ${JSON.stringify(wires)}`);
	expect(JSON.stringify(words).toLowerCase()).not.toContain('no items');
}

test.setTimeout(120_000);

test('the page of a run, opened late', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, flow('Late page'));
	const id = await runWorkflow(server.baseURL, workflow.id);
	await status(server.baseURL, id).toBe('waiting');
	const seen = await replay(server.baseURL, id);
	say('late reader: ' + seen.map((e: any) => `${e.id} ${e.type} ${e.nodeId ?? ''} ${e.dataOmitted ? 'left out' : e.data === undefined ? 'none' : 'data'}`).join(', '));
	expect(seen.some((e: any) => e.dataOmitted)).toBe(true);
	await page.goto(`${server.baseURL}/executions/${id}`);
	await expect(page.locator('.svelte-flow__node')).toHaveCount(7);
	await look(page, '1-run-page-waiting', page);
	await fetch(new URL((await get(server.baseURL, id)).resumeUrl, server.baseURL), { method: 'POST', body: '{}', headers: { 'content-type': 'application/json' } });
	await page.waitForTimeout(2500);
	await look(page, '2-run-page-goes-on', page);
	await waitForExecution(server.baseURL, id);
	await look(page, '3-run-page-ended', page);
});

test('the editor, run there, left and opened again', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, flow('Late editor'));
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const canvas = page.getByTestId('workflow-canvas');
	await expect(canvas.locator('.svelte-flow__node')).toHaveCount(7);
	const [answer] = await Promise.all([page.waitForResponse((r) => /\/run(-draft)?$/.test(new URL(r.url()).pathname) && r.request().method() === 'POST'), page.getByTestId('toolbar-run').click()]);
	const started = await answer.json();
	const id = started.id ?? started.executionId;
	await status(server.baseURL, id).toBe('waiting');
	await look(page, '4-editor-waiting', canvas);
	await page.goto('about:blank');
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(canvas.locator('.svelte-flow__node')).toHaveCount(7);
	await look(page, '5-editor-opened-again', canvas);
	await fetch(new URL((await get(server.baseURL, id)).resumeUrl, server.baseURL), { method: 'POST', body: '{}', headers: { 'content-type': 'application/json' } });
	await waitForExecution(server.baseURL, id);
	await look(page, '6-editor-after', canvas);
});

test('the connection drops while steps finish, and comes back', async ({ page, server, context }) => {
	const workflow = await createWorkflow(server.baseURL, flow('Dropped'));
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	const canvas = page.getByTestId('workflow-canvas');
	await expect(canvas.locator('.svelte-flow__node')).toHaveCount(7);
	const [answer] = await Promise.all([page.waitForResponse((r) => /\/run(-draft)?$/.test(new URL(r.url()).pathname) && r.request().method() === 'POST'), page.getByTestId('toolbar-run').click()]);
	const started = await answer.json();
	const id = started.id ?? started.executionId;
	await status(server.baseURL, id).toBe('waiting');
	await context.setOffline(true);
	await fetch(new URL((await get(server.baseURL, id)).resumeUrl, server.baseURL), { method: 'POST', body: '{}', headers: { 'content-type': 'application/json' } });
	await waitForExecution(server.baseURL, id);
	await context.setOffline(false);
	await page.waitForTimeout(6000);
	await look(page, '7-editor-back-online', canvas);
});

test('the embedded editor and the embedded run, opened late', async ({ page, server, stub }) => {
	const workflow = await createWorkflow(server.baseURL, flow('Late embed'));
	const session = await createEmbedSession(server.baseURL, { workflowId: workflow.id, origin: stub.origin });
	const id = await runWorkflow(server.baseURL, workflow.id);
	await status(server.baseURL, id).toBe('waiting');
	const open = (more: Record<string, string>) => page.goto(`${stub.url('/host')}?${new URLSearchParams({ server: server.baseURL, workflow: workflow.id, token: session.token, scopes: session.scopes.join(','), ...more })}`);
	await open({ execution: id });
	const frame = page.frameLocator('#e2e-frame');
	await expect(frame.locator('.svelte-flow__node')).toHaveCount(7, { timeout: 30_000 });
	await look(page, '8-embed-run-waiting', frame);
	await fetch(new URL((await get(server.baseURL, id)).resumeUrl, server.baseURL), { method: 'POST', body: '{}', headers: { 'content-type': 'application/json' } });
	await page.waitForTimeout(2500);
	await look(page, '9-embed-run-goes-on', frame);
	await waitForExecution(server.baseURL, id);
	await look(page, '10-embed-run-ended', frame);
});
