import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import type { Page } from '@playwright/test';
import { addColumn, apiJson, createDatastore, uniqueName } from '../fixtures/datastore';
import { expect, test } from '../fixtures';
import { createWorkflow } from '../helpers/seed';
const __here = new URL('.', import.meta.url).pathname;

// The published SDK 0.1.0 in a host's page, answering as its guide shows.
const sdk = readFileSync(join(__here, 'sdk010-browser.js'), 'utf8');
const step = { id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 }, parameters: {} };

async function host(page: Page, server: { baseURL: string }, stub: { url(path: string): string; origin: string }, options: { ttl: number; skewMs?: number; failMints?: number[]; dead?: boolean }) {
	const { id } = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'Old host', nodes: [step], connections: [], settings: {} });
	const log = { mints: 0, events: [] as any[] };
	await page.route('**/old-sdk.js', (route) => route.fulfill({ contentType: 'text/javascript', body: sdk }));
	await page.route('**/mint', async (route) => {
		log.mints += 1;
		if (options.failMints?.includes(log.mints)) return route.fulfill({ status: 503, body: 'away' });
		const answer = await fetch(`${server.baseURL}/api/v1/embed-sessions`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ workflowId: id, scopes: ['workflow:read', 'workflow:write', 'workflow:run'], origin: stub.origin, ttlSeconds: options.ttl }) });
		const session = (await answer.json()) as any;
		if (options.skewMs) session.expiresAt = new Date(Date.parse(session.expiresAt) + options.skewMs).toISOString();
		if (options.dead) session.token = 'dead' + log.mints;
		await route.fulfill({ json: session });
	});
	await page.route('**/old-host', (route) => route.fulfill({ contentType: 'text/html', body: `<!doctype html><body style="margin:0"><div id=c style="height:100vh"></div><script type=module>
		import { mountWorkflowEditor } from '/old-sdk.js';
		window.events = []; window.failed = 0;
		const mint = () => fetch('/mint').then((r) => { if (!r.ok) throw new Error('away'); return r.json(); });
		window.mint = mint;
		window.editor = mountWorkflowEditor({ container: document.getElementById('c'), baseUrl: ${JSON.stringify(server.baseURL)}, session: await mint(), onEvent: async (event) => {
			window.events.push(event);
			if (event.type === 'session-expiring' || event.type === 'unauthorized') { try { window.editor.setSession(await mint()); } catch { window.failed++; } }
		}});
	</script>` }));
	await page.goto(stub.url('/old-host'));
	const frame = page.frameLocator('iframe');
	return { id, log, frame, node: frame.locator('.svelte-flow__node[data-id="manual"]'), events: () => page.evaluate(() => (window as any).events.map((e: any) => e.type + (e.code ? ':' + e.code : ''))) };
}
const note = (name: string, value: unknown) => { mkdirSync(join(__here, 'output'), { recursive: true }); writeFileSync(join(__here, 'output', `${name}.json`), JSON.stringify(value, null, 1)); console.log(name, JSON.stringify(value)); };

for (const [name, skewMs, ttl] of [['30s', 0, 30], ['ahead', -3_600_000, 25], ['behind', 3_600_000, 25]] as const)
	test(`SDK 0.1.0, sessions of ${ttl} s, clock ${name}: edits are kept and saved`, async ({ page, server, stub }) => {
		const h = await host(page, server, stub, { ttl, skewMs });
		await h.node.click({ timeout: 30_000 });
		await h.node.press('ArrowRight');
		await page.waitForTimeout(65_000);
		const mints = h.log.mints;
		await expect(h.node).toBeVisible();
		let saved: any = await page.evaluate(() => (window as any).editor.save());
		const first = saved;
		if (!saved.ok) { await page.waitForTimeout(2_000); saved = await page.evaluate(() => (window as any).editor.save()); }
		note(`sdk010-${name}`, { mints, first, saved, events: await h.events() });
		expect(saved).toMatchObject({ ok: true, saved: true, dirty: false });
		expect(mints).toBeLessThanOrEqual(7);
		const stored = await apiJson(server.baseURL, 'GET', `/workflows/${h.id}`);
		expect(stored.latestVersion.document.nodes[0].position.x).toBeGreaterThan(0);
	});

test('SDK 0.1.0, a host that is away for a while is asked again and the edits go in', async ({ page, server, stub }) => {
	const h = await host(page, server, stub, { ttl: 8, failMints: [2, 3] });
	await h.node.click({ timeout: 30_000 });
	await h.node.press('ArrowRight');
	await page.waitForTimeout(12_000);
	const answers: any[] = [];
	for (let i = 0; i < 12; i++) { const a = await page.evaluate(() => (window as any).editor.save()); answers.push(a); if ((a as any).ok) break; await page.waitForTimeout(2_000); }
	note('sdk010-away', { mints: h.log.mints, answers, events: await h.events() });
	expect(answers.at(-1)).toMatchObject({ ok: true, saved: true });
});

test('SDK 0.1.0, dead sessions: a steady pace; a renewal that cannot be used keeps the edits', async ({ page, server, stub }) => {
	const h = await host(page, server, stub, { ttl: 900, dead: true });
	await page.waitForTimeout(32_000);
	note('sdk010-dead', { mints: h.log.mints, events: await h.events() });
	expect(h.log.mints).toBeLessThanOrEqual(6);
	const g = await host(page, server, stub, { ttl: 900 });
	await g.node.click({ timeout: 30_000 });
	await g.node.press('ArrowRight');
	await page.evaluate(async () => (window as any).editor.setSession({ ...(await (window as any).mint()), scopes: [] }));
	await expect.poll(g.events).toContain('error:session-refused');
	expect(await page.evaluate(() => (window as any).editor.save())).toMatchObject({ ok: true, saved: true });
});

test('SDK 0.1.0, a laptop asleep for eight hours in the middle of a run', async ({ page, server, stub }) => {
	await page.clock.install();
	const h = await host(page, server, stub, { ttl: 15 });
	await h.node.click({ timeout: 30_000 });
	await h.node.press('ArrowRight');
	const run = page.evaluate(() => (window as any).editor.run().catch((e: Error) => e.message));
	await page.clock.fastForward('08:00:00');
	note('sdk010-asleep', { run: await run, mints: h.log.mints, events: await h.events() });
	expect(await run).toMatchObject({ ok: true, status: 'succeeded' });
});

test('a CSV of 50 MB says that it is too large, and one of 15 MB is imported', async ({ page, server }) => {
	const store = await createDatastore(server.baseURL, uniqueName('Big'));
	await addColumn(server.baseURL, store.id, 'name', 'string');
	for (const mb of [50, 15]) writeFileSync(`/tmp/${mb}.csv`, 'name\n' + ('x'.repeat(1999) + '\n').repeat(mb * 500));
	await page.goto(`${server.baseURL}/datastores/${store.id}`);
	await page.getByRole('button', { name: 'Import', exact: true }).click();
	const dialog = page.getByRole('dialog');
	await dialog.locator('input[type=file]').setInputFiles('/tmp/50.csv');
	await dialog.getByRole('button', { name: 'Upload' }).click();
	await expect(dialog.getByRole('button', { name: 'Upload' })).toBeEnabled({ timeout: 60_000 });
	note('csv50', await dialog.innerText());
	await expect(dialog).toContainText('too large');
	await dialog.locator('input[type=file]').setInputFiles('/tmp/15.csv');
	await dialog.getByRole('button', { name: 'Upload' }).click();
	await expect(dialog).toContainText('7500 rows imported', { timeout: 60_000 });
});
