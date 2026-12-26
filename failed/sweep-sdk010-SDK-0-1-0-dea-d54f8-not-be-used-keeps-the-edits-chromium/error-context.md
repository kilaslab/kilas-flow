# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: sweep/sdk010.spec.ts >> SDK 0.1.0, dead sessions: a steady pace; a renewal that cannot be used keeps the edits
- Location: sweep/sdk010.spec.ts:71:1

# Error details

```
TimeoutError: locator.click: Timeout 30000ms exceeded.
Call log:
  - waiting for locator('iframe').contentFrame().locator('.svelte-flow__node[data-id="manual"]')

```

# Page snapshot

```yaml
- iframe [ref=f2e3]:
  - /baseURI: chrome-error://chromewebdata/
```

# Test source

```ts
  1   | import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
  2   | import { join } from 'node:path';
  3   | import type { Page } from '@playwright/test';
  4   | import { addColumn, apiJson, createDatastore, uniqueName } from '../fixtures/datastore';
  5   | import { expect, test } from '../fixtures';
  6   | import { createWorkflow } from '../helpers/seed';
  7   | const __here = new URL('.', import.meta.url).pathname;
  8   | 
  9   | // The published SDK 0.1.0 in a host's page, answering as its guide shows.
  10  | const sdk = readFileSync(join(__here, 'sdk010-browser.js'), 'utf8');
  11  | const step = { id: 'manual', name: 'Manual Trigger', type: 'kilasflow.manual', typeVersion: 1, position: { x: 0, y: 0 }, parameters: {} };
  12  | 
  13  | async function host(page: Page, server: { baseURL: string }, stub: { url(path: string): string; origin: string }, options: { ttl: number; skewMs?: number; failMints?: number[]; dead?: boolean }) {
  14  | 	const { id } = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'Old host', nodes: [step], connections: [], settings: {} });
  15  | 	const log = { mints: 0, events: [] as any[] };
  16  | 	await page.route('**/old-sdk.js', (route) => route.fulfill({ contentType: 'text/javascript', body: sdk }));
  17  | 	await page.route('**/mint', async (route) => {
  18  | 		log.mints += 1;
  19  | 		if (options.failMints?.includes(log.mints)) return route.fulfill({ status: 503, body: 'away' });
  20  | 		const answer = await fetch(`${server.baseURL}/api/v1/embed-sessions`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ workflowId: id, scopes: ['workflow:read', 'workflow:write', 'workflow:run'], origin: stub.origin, ttlSeconds: options.ttl }) });
  21  | 		const session = (await answer.json()) as any;
  22  | 		if (options.skewMs) session.expiresAt = new Date(Date.parse(session.expiresAt) + options.skewMs).toISOString();
  23  | 		if (options.dead) session.token = 'dead' + log.mints;
  24  | 		await route.fulfill({ json: session });
  25  | 	});
  26  | 	await page.route('**/old-host', (route) => route.fulfill({ contentType: 'text/html', body: `<!doctype html><body style="margin:0"><div id=c style="height:100vh"></div><script type=module>
  27  | 		import { mountWorkflowEditor } from '/old-sdk.js';
  28  | 		window.events = []; window.failed = 0;
  29  | 		const mint = () => fetch('/mint').then((r) => { if (!r.ok) throw new Error('away'); return r.json(); });
  30  | 		window.mint = mint;
  31  | 		window.editor = mountWorkflowEditor({ container: document.getElementById('c'), baseUrl: ${JSON.stringify(server.baseURL)}, session: await mint(), onEvent: async (event) => {
  32  | 			window.events.push(event);
  33  | 			if (event.type === 'session-expiring' || event.type === 'unauthorized') { try { window.editor.setSession(await mint()); } catch { window.failed++; } }
  34  | 		}});
  35  | 	</script>` }));
  36  | 	await page.goto(stub.url('/old-host'));
  37  | 	const frame = page.frameLocator('iframe');
  38  | 	return { id, log, frame, node: frame.locator('.svelte-flow__node[data-id="manual"]'), events: () => page.evaluate(() => (window as any).events.map((e: any) => e.type + (e.code ? ':' + e.code : ''))) };
  39  | }
  40  | const note = (name: string, value: unknown) => { mkdirSync(join(__here, 'output'), { recursive: true }); writeFileSync(join(__here, 'output', `${name}.json`), JSON.stringify(value, null, 1)); console.log(name, JSON.stringify(value)); };
  41  | 
  42  | for (const [name, skewMs, ttl] of [['30s', 0, 30], ['ahead', -3_600_000, 25], ['behind', 3_600_000, 25]] as const)
  43  | 	test(`SDK 0.1.0, sessions of ${ttl} s, clock ${name}: edits are kept and saved`, async ({ page, server, stub }) => {
  44  | 		const h = await host(page, server, stub, { ttl, skewMs });
  45  | 		await h.node.click({ timeout: 30_000 });
  46  | 		await h.node.press('ArrowRight');
  47  | 		await page.waitForTimeout(65_000);
  48  | 		const mints = h.log.mints;
  49  | 		await expect(h.node).toBeVisible();
  50  | 		let saved: any = await page.evaluate(() => (window as any).editor.save());
  51  | 		const first = saved;
  52  | 		if (!saved.ok) { await page.waitForTimeout(2_000); saved = await page.evaluate(() => (window as any).editor.save()); }
  53  | 		note(`sdk010-${name}`, { mints, first, saved, events: await h.events() });
  54  | 		expect(saved).toMatchObject({ ok: true, saved: true, dirty: false });
  55  | 		expect(mints).toBeLessThanOrEqual(7);
  56  | 		const stored = await apiJson(server.baseURL, 'GET', `/workflows/${h.id}`);
  57  | 		expect(stored.latestVersion.document.nodes[0].position.x).toBeGreaterThan(0);
  58  | 	});
  59  | 
  60  | test('SDK 0.1.0, a host that is away for a while is asked again and the edits go in', async ({ page, server, stub }) => {
  61  | 	const h = await host(page, server, stub, { ttl: 8, failMints: [2, 3] });
  62  | 	await h.node.click({ timeout: 30_000 });
  63  | 	await h.node.press('ArrowRight');
  64  | 	await page.waitForTimeout(12_000);
  65  | 	const answers: any[] = [];
  66  | 	for (let i = 0; i < 12; i++) { const a = await page.evaluate(() => (window as any).editor.save()); answers.push(a); if ((a as any).ok) break; await page.waitForTimeout(2_000); }
  67  | 	note('sdk010-away', { mints: h.log.mints, answers, events: await h.events() });
  68  | 	expect(answers.at(-1)).toMatchObject({ ok: true, saved: true });
  69  | });
  70  | 
  71  | test('SDK 0.1.0, dead sessions: a steady pace; a renewal that cannot be used keeps the edits', async ({ page, server, stub }) => {
  72  | 	const h = await host(page, server, stub, { ttl: 900, dead: true });
  73  | 	await page.waitForTimeout(32_000);
  74  | 	note('sdk010-dead', { mints: h.log.mints, events: await h.events() });
  75  | 	expect(h.log.mints).toBeLessThanOrEqual(6);
  76  | 	const g = await host(page, server, stub, { ttl: 900 });
> 77  | 	await g.node.click({ timeout: 30_000 });
      |               ^ TimeoutError: locator.click: Timeout 30000ms exceeded.
  78  | 	await g.node.press('ArrowRight');
  79  | 	await page.evaluate(async () => (window as any).editor.setSession({ ...(await (window as any).mint()), scopes: [] }));
  80  | 	await expect.poll(g.events).toContain('error:session-refused');
  81  | 	expect(await page.evaluate(() => (window as any).editor.save())).toMatchObject({ ok: true, saved: true });
  82  | });
  83  | 
  84  | test('SDK 0.1.0, a laptop asleep for eight hours in the middle of a run', async ({ page, server, stub }) => {
  85  | 	await page.clock.install();
  86  | 	const h = await host(page, server, stub, { ttl: 15 });
  87  | 	await h.node.click({ timeout: 30_000 });
  88  | 	await h.node.press('ArrowRight');
  89  | 	const run = page.evaluate(() => (window as any).editor.run().catch((e: Error) => e.message));
  90  | 	await page.clock.fastForward('08:00:00');
  91  | 	note('sdk010-asleep', { run: await run, mints: h.log.mints, events: await h.events() });
  92  | 	expect(await run).toMatchObject({ ok: true, status: 'succeeded' });
  93  | });
  94  | 
  95  | test('a CSV of 50 MB says that it is too large, and one of 15 MB is imported', async ({ page, server }) => {
  96  | 	const store = await createDatastore(server.baseURL, uniqueName('Big'));
  97  | 	await addColumn(server.baseURL, store.id, 'name', 'string');
  98  | 	for (const mb of [50, 15]) writeFileSync(`/tmp/${mb}.csv`, 'name\n' + ('x'.repeat(1999) + '\n').repeat(mb * 500));
  99  | 	await page.goto(`${server.baseURL}/datastores/${store.id}`);
  100 | 	await page.getByRole('button', { name: 'Import', exact: true }).click();
  101 | 	const dialog = page.getByRole('dialog');
  102 | 	await dialog.locator('input[type=file]').setInputFiles('/tmp/50.csv');
  103 | 	await dialog.getByRole('button', { name: 'Upload' }).click();
  104 | 	await expect(dialog.getByRole('button', { name: 'Upload' })).toBeEnabled({ timeout: 60_000 });
  105 | 	note('csv50', await dialog.innerText());
  106 | 	await expect(dialog).toContainText('too large');
  107 | 	await dialog.locator('input[type=file]').setInputFiles('/tmp/15.csv');
  108 | 	await dialog.getByRole('button', { name: 'Upload' }).click();
  109 | 	await expect(dialog).toContainText('7500 rows imported', { timeout: 60_000 });
  110 | });
  111 | 
```