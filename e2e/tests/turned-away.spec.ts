import { createServer } from 'node:http';
import { once } from 'node:events';
import { mkdir, writeFile } from 'node:fs/promises';

import { expect, test, type Page } from '@playwright/test';

import { createWorkflow } from '../helpers/seed';
import { startServer } from '../helpers/server';

// Lab only: a run by hand that finds no memory in the middle, as the editor shows it.
const OUT = 'lab-output';
const node = (id: string, type: string, x: number, parameters: Record<string, unknown> = {}) => ({ id, name: id, type: `kilasflow.${type}`, typeVersion: 1, position: { x, y: 0 }, parameters });
const chain = (name: string, ...nodes: ReturnType<typeof node>[]) => ({
	schemaVersion: 1, name, settings: {}, nodes,
	connections: nodes.slice(1).map((target, index) => ({ id: `c${index}`, kind: 'main', source: { nodeId: nodes[index].id, port: 'main' }, target: { nodeId: target.id, port: 'main' } }))
});
const megabytes = (count: number, id: string, x: number) => [
	node(`list_${id}`, 'jsCode', x, { jsCode: `return Array.from({length:${count}},(_, i)=>({json:{i}}))` }),
	node(id, 'set', x + 260, { assignments: { t: { mode: 'expression', value: "{{ $json.i + 'y'.repeat(1000000) }}" } } })
];

test('a run that waits for memory', async ({ page }) => {
	await mkdir(OUT, { recursive: true });
	test.setTimeout(150_000);
	const seen: unknown[] = [];
	const gates = [Promise.withResolvers<void>(), Promise.withResolvers<void>()];
	const hits: string[] = [];
	const stub = createServer((request, response) => {
		hits.push(request.url!);
		void gates[Number(request.url!.slice(1))].promise.then(() => response.end('{}'));
	});
	stub.listen(0, '127.0.0.1');
	await once(stub, 'listening');
	const endpoint = `127.0.0.1:${(stub.address() as { port: number }).port}`;
	process.env.KILASFLOW_EXECUTION_RUN_MEMORY_MB = '200';
	const server = await startServer({ stubEndpoint: endpoint });
	const api = async (method: string, path: string, body?: unknown) => (await fetch(`${server.baseURL}/api/v1${path}`, { method, headers: { 'content-type': 'application/json' }, body: body ? JSON.stringify(body) : undefined })).json();
	const note = async (page: Page, what: string) => {
		const nodes = await page.locator('[data-run-status]').evaluateAll((all) => all.map((one) => `${one.closest('[data-id]')?.getAttribute('data-id')}: ${one.getAttribute('data-run-status')}`));
		const status = await page.getByRole('status').allTextContents();
		const alerts = await page.getByRole('alert').allTextContents();
		seen.push({ what, nodes, status, alerts, text: (await page.locator('body').innerText()).split('\n').filter((line) => /memor|queue|running|fail|succe/i.test(line)) });
		await page.screenshot({ path: `${OUT}/${String(seen.length).padStart(2, '0')}-${what.replaceAll(' ', '-')}.png` });
		await writeFile(`${OUT}/seen.json`, JSON.stringify(seen, null, 1));
	};
	try {
		const hog = await createWorkflow(server.baseURL, chain('Hog', node('m', 'manual', 0), ...megabytes(37, 'a', 260), node('cut0', 'limit', 780, { maxItems: 1 }), node('h0', 'httpRequest', 1040, { method: 'GET', url: `http://${endpoint}/0` }),
			...megabytes(37, 'b', 1300), node('cut1', 'limit', 1820, { maxItems: 1 }), node('h1', 'httpRequest', 2080, { method: 'GET', url: `http://${endpoint}/1` })) as never);
		const watched = await createWorkflow(server.baseURL, chain('Watched', node('m', 'manual', 0), ...megabytes(22, 'first', 260), node('none', 'limit', 780, { maxItems: 1 }), node('slim', 'set', 1040, { assignments: { ok: 'yes' } }),
			node('think', 'jsCode', 1300, { jsCode: 'const until = Date.now() + 9000; while (Date.now() < until) {} return [{json:{}}]' }), ...megabytes(40, 'second', 1560), node('end', 'limit', 2080, { maxItems: 1 })) as never);
		await api('POST', `/workflows/${hog.id}/run`, {});
		await expect.poll(() => hits, { timeout: 60_000 }).toContain('/0');
		await page.goto(`${server.baseURL}/app/workflows/${watched.id}`);
		await expect(page.locator('[data-id="think"]').first()).toBeVisible();
		await page.getByRole('button', { name: 'Execute workflow', exact: true }).click();
		await expect(page.locator('[data-id="think"] [data-run-status="running"], [data-id="think"][data-run-status="running"]').first()).toBeAttached({ timeout: 60_000 });
		await note(page, 'first try');
		gates[0].resolve();
		await expect.poll(() => hits, { timeout: 15_000 }).toContain('/1');
		const [run] = (await api('GET', `/executions?workflowId=${watched.id}&limit=1`)).items;
		await expect.poll(async () => (await api('GET', `/executions/${run.id}?data=false`)).status, { timeout: 30_000 }).toBe('queued');
		await page.waitForTimeout(2500);
		await note(page, 'back in the queue');
		const second = await page.context().newPage();
		const asked: string[] = [];
		const began = Date.now();
		second.on('request', (request) => { if (request.url().includes(run.id)) asked.push(`${Date.now() - began} ${request.url().split(run.id)[1]}`); });
		await second.goto(`${server.baseURL}/executions/${run.id}`);
		await second.waitForTimeout(3000);
		const shown = await second.evaluate(async () => {
			const states: string[] = [];
			for (let i = 0; i < 200; i += 1) {
				const state = document.querySelector('[data-testid="waiting-memory"]') ? 'text' : 'none';
				if (states.at(-1)?.split(' ')[1] !== state) states.push(`${i * 10} ${state}`);
				await new Promise((resolve) => setTimeout(resolve, 10));
			}
			return states;
		});
		const stream = await second.evaluate((id) => new Promise<string[]>((resolve) => {
			const got: string[] = [];
			const source = new EventSource(`/api/v1/executions/${id}/events`);
			source.addEventListener('execution.started', (event) => got.push((event as MessageEvent).data));
			setTimeout(() => { source.close(); resolve(got); }, 1500);
		}), run.id);
		seen.push({ shown, count: asked.length, asked: asked.slice(0, 40), stream });
		await note(second, 'run page opened meanwhile');
		await second.reload();
		await second.waitForTimeout(3000);
		await note(second, 'run page after a reload');
		const third = await page.context().newPage();
		await third.goto(`${server.baseURL}/app/workflows/${watched.id}`);
		await third.waitForTimeout(3000);
		await note(third, 'editor opened anew');
		const list = await page.context().newPage();
		await list.goto(`${server.baseURL}/executions`);
		await list.waitForTimeout(2000);
		await note(list, 'list of runs');
		gates[1].resolve();
		await expect.poll(async () => (await api('GET', `/executions/${run.id}?data=false`)).nodeRuns?.length ?? 0, { timeout: 60_000 }).toBeGreaterThan(2);
		await page.waitForTimeout(1500);
		await note(page, 'second try');
		await note(second, 'run page second try');
		await expect.poll(async () => (await api('GET', `/executions/${run.id}?data=false`)).status, { timeout: 60_000 }).toBe('succeeded');
		await page.waitForTimeout(3000);
		await note(page, 'done');
		await note(second, 'run page done');
		await note(third, 'editor opened anew done');
	} finally {
		gates.forEach((gate) => gate.resolve());
		await server.close();
		stub.close();
	}
});

test('a run taken over after a restart', async ({ page }) => {
	await mkdir(OUT, { recursive: true });
	process.env.KILASFLOW_EXECUTION_RUN_MEMORY_MB = '200';
	let server = await startServer();
	const { baseURL, port, dataDir } = server;
	const api = async (method: string, path: string, body?: unknown) => (await fetch(`${baseURL}/api/v1${path}`, { method, headers: { 'content-type': 'application/json' }, body: body ? JSON.stringify(body) : undefined })).json();
	const seen: unknown[] = [];
	const asked: string[] = [];
	const note = async (what: string) => {
		const nodes = await page.locator('[data-run-status]').evaluateAll((all) => all.map((one) => `${one.closest('[data-id]')?.getAttribute('data-id')}: ${one.getAttribute('data-run-status')}`));
		seen.push({ what, nodes, asked: asked.length, text: (await page.locator('body').innerText()).split('\n').filter((line) => /memor|queue|running|fail|succe/i.test(line)) });
		await page.screenshot({ path: `${OUT}/restart-${seen.length}.png` });
		await writeFile(`${OUT}/restart.json`, JSON.stringify(seen, null, 1));
	};
	try {
		const flow = await createWorkflow(baseURL, chain('Taken over', node('m', 'manual', 0), node('before', 'set', 260, { assignments: { ok: 'yes' } }),
			node('think', 'jsCode', 520, { jsCode: 'const until = Date.now() + 8000; while (Date.now() < until) {} return [{json:{}}]' }), node('end', 'limit', 780, { maxItems: 1 })) as never);
		const run = await api('POST', `/workflows/${flow.id}/run`, {});
		page.on('request', (request) => { if (request.url().includes(run.id)) asked.push(request.url()); });
		await page.goto(`${baseURL}/executions/${run.id}`);
		await expect(page.locator('[data-id="think"] [data-run-status="running"], [data-id="think"][data-run-status="running"]').first()).toBeAttached({ timeout: 30_000 });
		await page.waitForTimeout(1000);
		await note('before the restart');
		process.kill(server.pid, 'SIGKILL');
		await page.waitForTimeout(1000);
		server = await startServer({ dataDir, pickPort: async () => port });
		await note('server is back');
		const from = Date.now();
		const history: string[] = [];
		for (let last = ''; Date.now() - from < 110_000; await page.waitForTimeout(500)) {
			const { status, nodeRuns, error } = await api('GET', `/executions/${run.id}?data=false`);
			const shown = (await page.locator('[data-run-status]').evaluateAll((all) => all.map((one) => one.getAttribute('data-run-status')))).join(',');
			const line = `${status} ${nodeRuns?.find((one: any) => one.error)?.error ?? ''} ${nodeRuns?.length} | ${shown}`;
			if (line !== last) history.push(`${JSON.stringify(error ?? '')} ${Math.round((Date.now() - from) / 1000)}s, ${asked.length} requests: ${line}`);
			last = line;
			if (status === 'succeeded' || status === 'failed') break;
		}
		await page.waitForTimeout(2000);
		seen.push({ history });
		await note('over');
	} finally {
		await server.close();
	}
});
