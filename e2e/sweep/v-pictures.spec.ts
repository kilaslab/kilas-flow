import { startServer } from '../helpers/server';
import { apiJson } from '../fixtures/datastore';
import { flow, Hunt, n, scene, wire } from './hunt';

// Pictures for the report, the same on both branches: 1280 wide.
const small = (h: Hunt) => h.page.setViewportSize({ width: 1280, height: 800 });

scene('pic-number', async (h) => {
	const p = h.page;
	await small(h);
	const id = await h.make(flow('Price check', [n('m', 'Manual Trigger', 'manual', 0, 0), n('h', 'Get price', 'httpRequest', 240, 0, { method: 'GET', url: 'https://example.com/price', sendQuery: true, queryParameters: { rate: '' } })], [wire('m', 'h')]));
	await h.open(id);
	await h.node('h').click();
	const box = p.getByRole('region', { name: 'Get price properties' }).getByRole('textbox', { name: 'Query parameters field value', exact: true });
	await box.click();
	await box.pressSequentially('1.05', { delay: 60 });
	await p.keyboard.press('ControlOrMeta+s');
	await p.waitForTimeout(700);
	h.log(`shows ${await box.inputValue()} stored ${JSON.stringify((await h.stored(id)).nodes[1].parameters.queryParameters)}`);
	await box.evaluate((e) => e.scrollIntoView({ block: 'center' }));
	await h.shot('number');
});

scene('pic-copy', async (h) => {
	const p = h.page;
	await small(h);
	const id = await h.make(flow('Orders', [n('m', 'Manual Trigger', 'manual', 0, 0), n('s', 'Shape', 'set', 240, 0, { assignments: { assignments: [{ id: '1', name: 'total', type: 'number', value: '10' }] } }), n('t', 'Send', 'httpRequest', 480, 0, { method: 'GET', url: { mode: 'expression', value: "https://example.com/?total={{ $('Shape').item.json.total }}" } })], [wire('m', 's'), wire('s', 't')]));
	await h.open(id);
	await h.node('s').click();
	await h.node('t').click({ modifiers: ['ControlOrMeta'] });
	await p.waitForTimeout(200);
	await p.keyboard.press('ControlOrMeta+d');
	await p.waitForTimeout(600);
	const doc = await h.save(id);
	h.log(JSON.stringify(doc.nodes.map((x: any) => [x.id, x.name, x.parameters.url])));
	const copy = doc.nodes.find((x: any) => x.id !== 't' && x.type.endsWith('httpRequest'));
	await h.clear();
	if (copy) await h.node(copy.id).click();
	await p.waitForTimeout(500);
	await h.shot('copy');
});

scene('pic-network', async (h) => {
	const p = h.page;
	await small(h);
	const id = await h.make(flow('Daily report', [n('m', 'Manual Trigger', 'manual', 0, 0), n('j', 'Build report', 'jsCode', 240, 0, { mode: 'runOnceForAllItems', jsCode: 'await new Promise((resolve) => setTimeout(resolve, 9000)); return items' })], [wire('m', 'j')]));
	await h.open(id);
	let off = false;
	await p.route(/\/api\/v1\/executions\/exec_[^/?]+(\?|$)/, async (route) => (off ? route.abort('internetdisconnected') : route.continue()));
	await p.getByTestId('toolbar-run').click();
	await p.waitForTimeout(1500);
	off = true;
	await p.waitForTimeout(2500);
	await h.shot('drop');
	h.log((await p.getByTestId('canvas-notes').innerText().catch(() => '')).replace(/\s+/g, ' '));
	off = false;
	await p.waitForTimeout(8000);
	await h.shot('later');
	h.log((await p.getByTestId('canvas-notes').innerText().catch(() => '')).replace(/\s+/g, ' '));
});

scene('pic-merge', async (h) => {
	const p = h.page;
	await small(h);
	const id = await h.make(flow('Join customers', [n('m', 'Manual Trigger', 'manual', 0, 0), n('a', 'Orders', 'set', 220, -90), n('b', 'Customers', 'set', 220, 90), n('g', 'Merge', 'merge', 460, 0, { mode: 'combineByFields', joinMode: 'keepNonMatches', fieldsToMatch: 'email' }), n('q', 'Merge by position', 'merge', 460, 200, { mode: 'combineByPosition' })], [wire('m', 'a'), wire('m', 'b'), wire('a', 'g', 'main', 'input1'), wire('b', 'g', 'main', 'input2')]));
	await h.open(id);
	await h.node('g').click();
	await p.waitForTimeout(500);
	await h.shot('merge-fields');
	h.log((await p.getByTestId('node-inspector').innerText()).replace(/\s+/g, ' ').slice(0, 900));
	await h.node('q').click();
	await p.waitForTimeout(500);
	await h.shot('merge-position');
	h.log((await p.getByTestId('node-inspector').innerText()).replace(/\s+/g, ' ').slice(0, 900));
});

scene('pic-row-limit', async (h) => {
	const p = h.page;
	await small(h);
	const server = await startServer({ stubEndpoint: '127.0.0.1:5432' });
	const api = (m: string, path: string, b?: unknown, w = 200) => apiJson(server.baseURL, m, path, b, w);
	const c = await api('POST', '/credentials', { name: 'Shop database', type: 'postgres', fields: { host: '127.0.0.1', port: '5432', database: 'kilasflow', user: 'kilas', password: 'hunter2', sslMode: 'disable', ssl: 'disable', sslmode: 'disable' } }, 201);
	h.log(JSON.stringify(c.fields));
	const id = (await api('POST', '/workflows', flow('Export orders', [n('m', 'Manual Trigger', 'manual', 0, 0), { ...n('q', 'Read orders', 'postgres', 240, 0, { operation: 'executeQuery', query: 'SELECT n AS id, n * 1000 AS total FROM generate_series(1, 12000) AS n' }, 2), credentials: { postgres: { id: c.id, name: c.name } } } as any], [wire('m', 'q')]), 201)).id;
	await p.goto(`${server.baseURL}/app/workflows/${id}`);
	await p.getByTestId('toolbar-run').click();
	await p.waitForTimeout(4000);
	await h.shot('row-limit');
	h.log((await p.locator('body').innerText()).replace(/\s+/g, ' ').slice(0, 900));
	await h.node('q').click();
	await p.waitForTimeout(700);
	await h.shot('row-limit-panel');
	await server.close();
});
