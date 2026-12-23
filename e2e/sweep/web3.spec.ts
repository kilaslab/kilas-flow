import { createEmbedSession, createWorkflow, listExecutionIds, runWorkflow, waitForExecution } from '../helpers/seed';
import { installAxe, scan } from '../helpers/axe';
import { addColumn, createDatastore, insertRow } from '../fixtures/datastore';
import { expect, prepare, settle, shot, test, write } from './lib';

const at = (id: string, name: string, type: string, x: number, y = 0, parameters: any = {}) => ({ id, name, type: `kilasflow.${type}`, typeVersion: 1, position: { x, y }, parameters });
const wire = (id: string, from: string, to: string, port = 'main') => ({ id, kind: 'main', source: { nodeId: from, port }, target: { nodeId: to, port: 'main' } });
const rule = (name: string) => ({ outputKey: name, conditions: { combinator: 'and', conditions: [{ leftValue: { mode: 'expression', value: '{{ $json.grade }}' }, operator: { type: 'string', operation: 'equals' }, rightValue: name }] } });
const SWITCH = {
	schemaVersion: 1, name: 'By grade', settings: {},
	nodes: [at('m', 'Manual Trigger', 'manual', 0), at('route', 'By grade', 'switch', 240, 0, { rules: { values: [rule('gold'), rule('silver'), rule('bronze')] }, fallbackOutput: 'extra' }), at('a', 'Gold', 'noOp', 560, -240), at('b', 'Silver', 'noOp', 560, -80), at('c', 'Bronze', 'noOp', 560, 80), at('d', 'The rest', 'noOp', 560, 240)],
	connections: [wire('w', 'm', 'route'), wire('w0', 'route', 'a', '0'), wire('w1', 'route', 'b', '1'), wire('w2', 'route', 'c', '2'), wire('w3', 'route', 'd', '3')]
};
const tile = (page: any, id: string) => page.locator(`.svelte-flow__node[data-id="${id}"] .kf-node-tile`);
const ALL = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa', 'best-practice'];
const brief = (v: any[]) => v.filter((x) => x.rule !== 'region').map((x) => `${x.rule}: ${x.nodes.join(' || ')}`);

for (const look of [{ theme: 'dark', locale: 'en' }, { theme: 'light', locale: 'id' }] as const) {
	const tag = `${look.theme}-${look.locale}`;
	test(`switch ${tag}`, async ({ page, server }) => {
		await installAxe(page); await prepare(page, look);
		const w = await createWorkflow(server.baseURL, SWITCH);
		await page.goto(`${server.baseURL}/app/workflows/${w.id}`); await settle(page);
		await tile(page, 'route').click(); await page.waitForTimeout(500);
		await shot(page, `${tag}/switch-1`, { png: true });
		const panel = page.getByTestId('node-inspector');
		await panel.locator('[data-row] button').first().click(); await page.waitForTimeout(700);
		await shot(page, `${tag}/switch-2-removed`, { png: true });
		await panel.getByRole('button', { name: /^(Add|Tambah)/ }).last().click(); await page.waitForTimeout(700);
		await shot(page, `${tag}/switch-3-added`, { png: true });
		write(`${tag}/axe-switch`, brief(await scan(page, { tags: ALL })));
	});
	test(`run, node view, panel, dialogs ${tag}`, async ({ page, server }) => {
		await installAxe(page); await prepare(page, look);
		const w = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'If and run', settings: {}, nodes: [at('m', 'Manual Trigger', 'manual', 0), at('s', 'Shape', 'set', 220, 0, { assignments: { assignments: [{ id: 'a', name: 'n', type: 'number', value: 12345 }] } }), at('if', 'Is paid', 'if', 460, 0, { conditions: { combinator: 'and', conditions: [{ leftValue: '1', operator: { type: 'string', operation: 'equals' }, rightValue: '1' }] } })], connections: [wire('1', 'm', 's'), wire('2', 's', 'if')] });
		await page.goto(`${server.baseURL}/app/workflows/${w.id}`); await settle(page);
		await page.getByTestId('canvas-execute').click(); await page.waitForTimeout(2500);
		await tile(page, 'if').click(); await page.waitForTimeout(600);
		await shot(page, `${tag}/if-panel`, { png: true });
		write(`${tag}/axe-if`, brief(await scan(page, { tags: ALL })));
		await tile(page, 's').click(); await page.waitForTimeout(400);
		await shot(page, `${tag}/set-lastrun`, { png: true });
		await tile(page, 's').dblclick(); await page.getByTestId('node-view').waitFor(); await page.waitForTimeout(500);
		await page.getByTestId('node-view').locator('input[aria-label]').first().fill('total'); await page.waitForTimeout(300);
		await shot(page, `${tag}/nodeview-unsaved`, { png: true });
		write(`${tag}/axe-nodeview`, brief(await scan(page, { tags: ALL })));
		await page.getByTestId('node-view').getByTestId('panel-save-hint').getByRole('button').click(); await page.waitForTimeout(800);
		write(`${tag}/focus-after-save`, await page.evaluate(() => `${document.activeElement?.tagName} ${document.activeElement?.getAttribute('data-testid')} hint=${document.querySelectorAll('[data-testid="panel-save-hint"]').length}`));
		await page.goto(`${server.baseURL}/app/workflows`); await settle(page);
		await page.getByRole('button', { name: /If and run/ }).last().click(); await page.waitForTimeout(300);
		await page.getByRole('menuitem').last().click(); await page.waitForTimeout(500);
		await shot(page, `${tag}/delete`, { png: true });
		write(`${tag}/axe-delete`, brief(await scan(page, { tags: ALL })));
		await page.goto(`${server.baseURL}/credentials`); await settle(page);
		await page.locator('main').getByRole('button').filter({ hasText: /New credential|Kredensial baru|credential|kredensial/i }).first().click(); await page.waitForTimeout(400);
		await page.getByRole('dialog').getByRole('combobox').first().click(); await page.waitForTimeout(500);
		await shot(page, `${tag}/cred-types`, { png: true });
		write(`${tag}/axe-cred`, brief(await scan(page, { tags: ALL })));
		write(`${tag}/cred-scroll`, await page.evaluate(() => { const l = document.querySelector('[role=listbox]') as HTMLElement; const v = l?.firstElementChild?.getAttribute('role') === 'presentation' ? l.firstElementChild : l?.querySelector('[role=presentation]'); return { list: [l?.clientHeight, l?.scrollHeight], view: [v?.clientHeight, v?.scrollHeight, v && getComputedStyle(v).overflowY] }; }));
		for (let i = 0; i < 25; i += 1) await page.keyboard.press('ArrowDown');
		await page.waitForTimeout(300); await shot(page, `${tag}/cred-types-down`, { png: true });
	});
	test(`phone ${tag}`, async ({ page, server, stub }) => {
		await installAxe(page); await prepare(page, { ...look, width: 390, height: 844 });
		const w = await createWorkflow(server.baseURL, SWITCH);
		await page.goto(`${server.baseURL}/app/workflows/${w.id}`); await settle(page);
		await shot(page, `${tag}/phone-1`, { png: true });
		await page.getByTestId('toolbar-add-step').focus();
		await tile(page, 'a').dblclick(); await page.waitForTimeout(500);
		const name = page.getByRole('dialog').locator('input').first(); await name.fill('Emas'); await name.press('Enter'); await page.waitForTimeout(400);
		await shot(page, `${tag}/phone-2-panel`, { png: true });
		await page.getByRole('dialog').getByRole('button').first().click(); await page.waitForTimeout(400);
		await shot(page, `${tag}/phone-3-dirty`, { png: true });
		const session = await (await fetch(`${server.baseURL}/api/v1/embed-sessions`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ workflowId: w.id, scopes: ['workflow:read', 'workflow:write', 'workflow:run', 'workflow:publish', 'workflow:activate'], origin: stub.origin }) })).json();
		const query = new URLSearchParams({ server: server.baseURL, workflow: w.id, token: session.token, scopes: session.scopes.join(','), locale: look.locale });
		await page.goto(`${stub.url('/host')}?${query}`); await page.waitForTimeout(3500);
		await shot(page, `${tag}/phone-embed`, { png: true });
		const frame = page.frameLocator('#e2e-frame');
		write(`${tag}/phone-embed`, await frame.getByTestId('editor-active-switch').evaluate((e) => { const b = e.getBoundingClientRect(); return { right: b.right, left: b.left, width: innerWidth }; }).catch(String));
		await page.setViewportSize({ width: 1280, height: 800 }); await page.waitForTimeout(500);
		await frame.locator('.svelte-flow__node[data-id="a"] .kf-node-tile').click().catch(() => undefined); await page.waitForTimeout(400);
		await frame.getByTestId('node-inspector').locator('input').first().fill('Emas').catch(() => undefined); await page.keyboard.press('Enter'); await page.waitForTimeout(400);
		await shot(page, `${tag}/embed-unsaved`, { png: true });
	});
	test(`history and grid ${tag}`, async ({ page, server, stub }) => {
		await installAxe(page); await prepare(page, look);
		const w = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'History', settings: {}, nodes: [at('m', 'Manual Trigger', 'manual', 0), at('s', 'Shape', 'set', 220, 0, { assignments: { assignments: [{ id: 'a', name: 'n', type: 'number', value: 5 }] } })], connections: [wire('1', 'm', 's')] });
		const run = await runWorkflow(server.baseURL, w.id); await waitForExecution(server.baseURL, run);
		await page.goto(`${server.baseURL}/app/workflows/${w.id}/executions`); await settle(page); await shot(page, `${tag}/history`, { png: true });
		await page.goto(`${server.baseURL}/executions/${run}`); await settle(page); await shot(page, `${tag}/execution`, { png: true });
		write(`${tag}/axe-execution`, brief(await scan(page, { tags: ALL })));
		const session = await createEmbedSession(server.baseURL, { workflowId: w.id, origin: stub.origin });
		const query = new URLSearchParams({ server: server.baseURL, workflow: w.id, token: session.token, scopes: session.scopes.join(','), surface: 'executions', locale: look.locale });
		await page.goto(`${stub.url('/host')}?${query}`); await page.waitForTimeout(3000); await shot(page, `${tag}/embed-history`, { png: true });
		await page.frameLocator('#e2e-frame').getByTestId('embed-open-execution').first().click(); await page.waitForTimeout(1500); await shot(page, `${tag}/embed-execution`, { png: true });
		write(`${tag}/texts`, await page.frames().at(-1)!.evaluate(() => document.body.innerText.slice(0, 1500)));
		const store = await createDatastore(server.baseURL, `Emails ${tag}`);
		await fetch(`${server.baseURL}/api/v1/datastores/${store.id}/columns`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ name: 'email', type: 'string', unique: true }) });
		await addColumn(server.baseURL, store.id, 'city', 'string');
		await insertRow(server.baseURL, store.id, { email: 'a@example.com', city: 'Malang' }); await insertRow(server.baseURL, store.id, { email: 'b@example.com', city: 'Kediri' });
		await page.goto(`${server.baseURL}/datastores/${store.id}`); await settle(page);
		await page.locator('[data-cell="2:email"]').click(); await page.keyboard.type('a@example.com'); await page.locator('[data-cell="1:city"]').click(); await page.waitForTimeout(900);
		await shot(page, `${tag}/grid-refused`, { png: true });
		await page.goto(`${server.baseURL}/docs`); await page.waitForTimeout(4000); await shot(page, `${tag}/apidocs`, { png: true });
		write(`${tag}/axe-docs`, brief(await scan(page, { tags: ALL })));
	});
}
