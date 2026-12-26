// Pictures of a 256 MB server at work, printed as base64 lines. Test branch only.
import { createRequire } from 'node:module';
const { chromium } = createRequire(new URL('../e2e/package.json', import.meta.url))('@playwright/test');
const base = 'http://127.0.0.1:8790', wait = (ms) => new Promise((r) => setTimeout(r, ms));
const call = async (method, path, body) => {
	const r = await fetch(base + path, { method, body: body && JSON.stringify(body), headers: { 'content-type': 'application/json' } });
	return r.json();
};
const ex = (value) => ({ mode: 'expression', value });
async function make(name, rows) {
	const steps = [
		['Start', 'manual', {}],
		['Make rows', 'jsCode', { jsCode: `return Array.from({length: ${rows}}, (_, i) => ({json: {i, name: 'customer ' + i, mail: 'c' + i + '@example.com', city: 'Bandung', note: 'x'.repeat(100)}}))` }],
		...[1, 2, 3].map((i) => [`Add field ${i}`, 'set', { include: 'all', assignments: { ['c' + i]: ex('{{ $json.i }}') } }])
	];
	const nodes = steps.map(([label, type, parameters], i) => ({ id: 'n' + i, name: label, type: 'kilasflow.' + type, typeVersion: 1, position: { x: i * 240, y: 0 }, parameters }));
	const connections = nodes.slice(1).map((n, i) => ({ id: 'c' + i, kind: 'main', source: { nodeId: nodes[i].id, port: 'main' }, target: { nodeId: n.id, port: 'main' } }));
	const w = await call('POST', '/api/v1/workflows', { name, schemaVersion: 1, settings: {}, nodes, connections });
	return w.id ?? w.workflow.id;
}
const list = async (w) => { const r = await call('GET', `/api/v1/executions?workflowId=${w}&limit=100`); return r.items ?? r; };
for (let i = 0; i < 100; i++) { try { await call('GET', '/api/v1/ready'); break; } catch { await wait(100); } }

const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1280, height: 760 }, deviceScaleFactor: 1.5, locale: 'id-ID', timezoneId: 'Asia/Jakarta' });
const shot = async (name, path) => {
	await page.goto(base + path);
	await wait(2500);
	const data = (await page.screenshot({ type: 'jpeg', quality: 72 })).toString('base64');
	console.log(`PICTURE ${name} ${path} ${data.length}`);
	for (let i = 0; i < data.length; i += 4000) console.log('DATA ' + data.slice(i, i + 4000));
	console.log('END');
};
const large = await make('Import customers', 12000), huge = await make('Import everything', 60000);
await Promise.all(Array.from({ length: 30 }, () => call('POST', `/api/v1/workflows/${large}/run`, {})));
while ((await list(large)).filter((e) => e.status === 'succeeded').length < 20) await wait(300);
await shot('during', '/executions');
await shot('editor', `/app/workflows/${large}`);
while ((await list(large)).some((e) => ['queued', 'running'].includes(e.status))) await wait(1000);
await shot('after', '/executions');
await call('POST', `/api/v1/workflows/${huge}/run`, {});
while ((await list(huge)).some((e) => ['queued', 'running'].includes(e.status))) await wait(500);
const refused = (await list(huge))[0];
console.log('refused run', refused.status, JSON.stringify((await list(large)).reduce((a, e) => ({ ...a, [e.status]: (a[e.status] ?? 0) + 1 }), {})));
await shot('refused', `/executions/${refused.id}`);
await browser.close();
