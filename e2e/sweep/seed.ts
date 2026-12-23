import { addColumn, apiJson, createDatastore, importCsv } from '../fixtures/datastore';
import { waitForExecution } from '../helpers/seed';

type Json = Record<string, any>;

const n = (id: string, name: string, type: string, x: number, parameters: Json = {}, y = 0) => ({ id, name, type, typeVersion: 1, position: { x, y }, parameters });
const c = (id: string, source: string, target: string) => ({ id, kind: 'main', source: { nodeId: source, port: 'main' }, target: { nodeId: target, port: 'main' } });
const js = (jsCode: string) => ({ mode: 'runOnceForAllItems', jsCode });
const doc = (name: string, nodes: any[], tags: string[] = []): Json => ({
	schemaVersion: 1, name, tags, nodes,
	connections: nodes.slice(1).map((node, i) => c(`c${i}`, nodes[i].id, node.id)), settings: {}
});
const manual = n('manual', 'Manual Trigger', 'kilasflow.manual', 0);

const VERBS = ['Sync', 'Send', 'Check', 'Archive', 'Enrich', 'Import', 'Notify about', 'Score', 'Export', 'Clean up'];
const THINGS = ['orders', 'invoices', 'new leads', 'stock levels', 'support tickets', 'refunds', 'subscribers', 'daily report', 'payments', 'reviews'];
const FROM = ['from Shopify', 'to Google Sheets', 'in the warehouse', 'for the Jakarta team', 'every morning', 'from the website form', 'to the CRM'];
export const nameOf = (i: number) => `${VERBS[i % 10]} ${THINGS[Math.floor(i / 10) % 10]} ${FROM[i % 7]}`;
export const LONG_NAME = 'Send every new order from the Shopify store in Surabaya to the warehouse group on WhatsApp, then write a row in the finance sheet and tell the owner when the total is over ten million rupiah';

export async function each(count: number, parallel: number, work: (i: number) => Promise<unknown>): Promise<void> {
	let next = 0;
	await Promise.all(Array.from({ length: parallel }, async () => {
		while (next < count) { const i = next; next += 1; await work(i); }
	}));
}

const post = (base: string, path: string, body?: unknown, want = 200) => apiJson(base, 'POST', path, body, want);

export async function seedWorkflows(base: string, count: number): Promise<string[]> {
	const ids: string[] = [];
	await each(count, 8, async (i) => {
		const nodes = i % 4 === 0 ? [n('hook', 'Webhook', 'kilasflow.webhook', 0, { path: `hook-${i}` }), n('noop', 'Done', 'kilasflow.noOp', 260)] : [manual, n('noop', 'Done', 'kilasflow.noOp', 260)];
		const tags = i % 5 === 0 ? ['sales'] : i % 7 === 0 ? ['finance', 'jakarta', 'weekly'] : [];
		const w = await post(base, '/workflows', doc(i === 3 ? LONG_NAME : nameOf(i), nodes, tags), 201);
		ids[i] = w.id;
		if (i % 4 === 0) await post(base, `/workflows/${w.id}/activate`).catch(() => undefined);
	});
	return ids;
}

export interface Runs { ok: string; failed: string; waiting: string; running: string; cancelled: string; big: string; custom: string; okWorkflow: string }

export async function seedRuns(base: string, bulk: number): Promise<Runs> {
	const make = async (d: Json) => (await post(base, '/workflows', d, 201)).id as string;
	const run = async (id: string) => (await post(base, `/workflows/${id}/run`, {}, 202)).id as string;
	const ok = await make(doc('Daily order summary', [manual, n('load', 'Load orders', 'kilasflow.jsCode', 260, js("return [{json:{order:1042,total:18.5}},{json:{order:1043,total:7}}];")), n('sum', 'Sum totals', 'kilasflow.jsCode', 520, js('return [{json:{total:25.5}}];'))]));
	const failing = await make(doc('Nightly order sync', [manual, n('load', 'Load orders', 'kilasflow.jsCode', 260, js("return [{json:{order:1042}}];")), n('push', 'Push to ledger', 'kilasflow.jsCode', 520, js("throw new Error('Ledger rejected order 1042: total is missing a currency');")), n('done', 'Mark synced', 'kilasflow.noOp', 780)]));
	const wait = await make(doc('Ask the owner before refunding', [manual, n('wait', 'Wait a day', 'kilasflow.wait', 260, { resume: 'timeInterval', amount: 1, unit: 'days' }), n('done', 'Refund', 'kilasflow.noOp', 520)]));
	const slow = await make(doc('Slow nightly report', [manual, n('wait', 'Slow step', 'kilasflow.jsCode', 260, js('const end = Date.now() + 25000; while (Date.now() < end) {} return [{json:{ok:true}}];')), n('done', 'Done', 'kilasflow.noOp', 520)]));
	const big = await make(doc('Import the whole catalogue', [manual, n('load', 'Load 2,000 products', 'kilasflow.jsCode', 260, js("return Array.from({length:2000},(_,i)=>({json:{id:i,name:'Product '+i,description:'A long description of a product that goes on '.repeat(6),tags:['a','b','c'],price:{amount:i*1000,currency:'IDR'}}}));")), n('done', 'Done', 'kilasflow.noOp', 520)]));
	const custom = await make(doc('Tag runs with the customer', [manual, n('tag', 'Tag', 'kilasflow.executionData', 260, { dataToSave: { values: [{ key: 'customer', value: 'Warung Sari Rasa' }, { key: 'orderId', value: 'INV-2026-000132' }, { key: 'city', value: 'Surabaya' }, { key: 'plan', value: 'yearly' }] } })]));
	const runs = { okWorkflow: ok } as Runs;
	if (bulk > 0) await each(bulk, 12, async (i) => { await run(i % 9 === 0 ? failing : ok); });
	for (const [key, id] of [['ok', ok], ['failed', failing], ['big', big], ['custom', custom]] as const) { runs[key] = await run(id); await waitForExecution(base, runs[key]); }
	runs.cancelled = await run(wait);
	await new Promise((r) => setTimeout(r, 700));
	await post(base, `/executions/${runs.cancelled}/cancel`, undefined, 202).catch(() => undefined);
	runs.waiting = await run(wait);
	runs.running = await run(slow);
	await post(base, `/executions/${runs.ok}/retry`, {}, 202).catch(() => undefined);
	await new Promise((r) => setTimeout(r, 700));
	return runs;
}

export async function seedCredentials(base: string): Promise<void> {
	const add = (name: string, type: string, fields: Json, allowedDomains?: string[]) => post(base, '/credentials', { name, type, fields, ...(allowedDomains ? { allowedDomains } : {}) }, 201);
	await add('CRM API token', 'httpBearerAuth', { token: 'demo' }, ['crm.example.com', 'api.crm.example.com']);
	await add('Support inbox', 'httpBasicAuth', { user: 'support', password: 'demo' });
	await add('OpenAI', 'openAiApi', { apiKey: 'demo' });
	await add('Google Sheets for the finance team', 'googleSheetsOAuth2Api', { clientId: 'demo', clientSecret: 'demo' });
	await add('The shared account that every branch of the Surabaya store uses for the finance spreadsheet and report', 'httpHeaderAuth', { name: 'X-Key', value: 'demo' });
	for (let i = 0; i < 6; i += 1) await add(`Partner API ${i + 1}`, 'httpHeaderAuth', { name: 'X-Key', value: 'demo' });
}

const csvCell = (v: unknown) => `"${String(v).replaceAll('"', '""')}"`;

/** Orders: one column of each common type, 5,000 rows. Wide: 40 columns. */
export async function seedTables(base: string, rows = 5000): Promise<{ orders: string; wide: string; empty: string; types: string }> {
	const orders = await createDatastore(base, 'Orders');
	for (const [name, type] of [['customer', 'string'], ['total', 'number'], ['paid', 'boolean'], ['ordered_at', 'datetime'], ['note', 'string'], ['email', 'string']] as const) await addColumn(base, orders.id, name, type);
	const names = ['Warung Sari', 'Toko Makmur', 'Kopi Senja', 'Batik Lestari', 'Bengkel Jaya'];
	const line = (i: number) => [names[i % 5], i * 1250, i % 3 === 0, new Date(Date.UTC(2026, 10, 1) + i * 600_000).toISOString(), i % 11 === 0 ? 'Please call before you deliver, the shop is closed between twelve and two and the back door is on the other street' : '', `buyer${i}@example.com`].map(csvCell).join(',');
	await importCsv(base, orders.id, `customer,total,paid,ordered_at,note,email\n${Array.from({ length: rows }, (_, i) => line(i)).join('\n')}\n`);
	const wide = await createDatastore(base, 'Survey answers (40 columns)');
	for (let i = 1; i <= 40; i += 1) await addColumn(base, wide.id, `question_${i}`, i % 4 === 0 ? 'number' : 'string');
	const head = Array.from({ length: 40 }, (_, i) => `question_${i + 1}`).join(',');
	await importCsv(base, wide.id, `${head}\n${Array.from({ length: 200 }, (_, r) => Array.from({ length: 40 }, (_, i) => ((i + 1) % 4 === 0 ? r + i : csvCell(`Answer ${r}-${i}`))).join(',')).join('\n')}\n`);
	const types = await createDatastore(base, 'Every type');
	const add = (body: Json) => post(base, `/datastores/${types.id}/columns`, body);
	await add({ name: 'title', type: 'string', required: true, default: 'Untitled' });
	await add({ name: 'sku', type: 'string', unique: true });
	await add({ name: 'amount', type: 'decimal' });
	await add({ name: 'count', type: 'integer' });
	await add({ name: 'born', type: 'dateOnly' });
	await add({ name: 'seen', type: 'date' });
	await add({ name: 'status', type: 'options', options: ['new', 'open', 'done'] });
	await add({ name: 'payload', type: 'json' });
	await add({ name: 'order_ref', type: 'reference', references: orders.id });
	await add({ name: 'invoice', type: 'file' });
	for (let i = 1; i <= 6; i += 1) await post(base, `/datastores/${types.id}/rows`, { values: { title: `Item ${i}`, sku: `SKU-${i}`, amount: '12.50', count: i, born: '2001-05-12', seen: '2026-12-01T09:30:00Z', status: 'open', payload: { lines: [{ sku: 'A', qty: i }], address: { city: 'Bandung' } }, order_ref: i } }, 201);
	await post(base, `/datastores/${types.id}/rows`, { values: { title: 'Only a title' } }, 201);
	const empty = await createDatastore(base, 'Empty table');
	return { orders: orders.id, wide: wide.id, empty: empty.id, types: types.id };
}
