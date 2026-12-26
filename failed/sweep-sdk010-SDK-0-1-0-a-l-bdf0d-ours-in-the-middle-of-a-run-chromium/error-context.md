# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: sweep/sdk010.spec.ts >> SDK 0.1.0, a laptop asleep for eight hours in the middle of a run
- Location: sweep/sdk010.spec.ts:75:1

# Error details

```
Error: expect(received).toMatchObject(expected)

Matcher error: received value must be a non-null object

Received has type:  string
Received has value: "The editor did not answer the run command within 15000ms."
```

# Page snapshot

```yaml
- iframe [active] [ref=e3]:
  - /baseURI: http://127.0.0.1:20661/embed/wf_01a2b3a4-d675-7bf2-b4d8-0731b328149e
  - generic [ref=f1e2]:
    - main [ref=f1e4]:
      - region "Workflow editor" [ref=f1e5]:
        - generic [ref=f1e6]:
          - generic [ref=f1e7]:
            - button "Add step" [ref=f1e8]
            - button "Undo" [ref=f1e11]
            - button "Redo" [disabled] [ref=f1e13]
            - button "Save" [disabled] [ref=f1e15]
            - button "Test run" [ref=f1e18]
            - button "History" [ref=f1e21]
            - button "Keyboard shortcuts" [ref=f1e23]
          - generic [ref=f1e25]: All changes saved
        - paragraph [ref=f1e27]
        - paragraph [ref=f1e28]
        - generic [ref=f1e29]:
          - generic [ref=f1e31]:
            - application [ref=f1e32]:
              - group "Manual Trigger" [active] [ref=f1e35]:
                - generic [ref=f1e36]:
                  - img "Succeeded, 1 item" [ref=f1e40]:
                    - generic [ref=f1e42]: "1"
                  - generic:
                    - paragraph: Manual Trigger
                  - button "Manual Trigger output main" [ref=f1e43]
                  - button "Add a step after Manual Trigger" [ref=f1e45]
              - link "Svelte Flow attribution" [ref=f1e48] [cursor=pointer]:
                - /url: https://svelteflow.dev/?utm_source=attribution
                - text: Svelte Flow
              - generic [ref=f1e49]: Moved right
              - generic "Control Panel" [ref=f1e50]:
                - button "Zoom In" [ref=f1e51] [cursor=pointer]
                - button "Zoom Out" [ref=f1e53] [cursor=pointer]
                - button "Fit View" [ref=f1e55] [cursor=pointer]
                - button "Tidy up" [ref=f1e57] [cursor=pointer]
              - generic [ref=f1e60]:
                - button "Execute step Manual Trigger" [ref=f1e61]
                - button "Pin data of Manual Trigger" [ref=f1e63]
                - button "Rename Manual Trigger" [ref=f1e66]
                - button "Disable Manual Trigger" [ref=f1e68]
                - button "Delete Manual Trigger" [ref=f1e70]
            - button "Execute workflow" [ref=f1e72]
            - generic:
              - generic:
                - status:
                  - generic [ref=f1e74]:
                    - paragraph [ref=f1e76]: Run succeeded.
                    - button "Dismiss" [ref=f1e77]
          - complementary [ref=f1e79]:
            - separator "Resize panel" [ref=f1e80]
            - generic [ref=f1e81]:
              - region "Manual Trigger properties" [ref=f1e83]:
                - generic [ref=f1e84]:
                  - img "Triggers node" [ref=f1e85]
                  - generic [ref=f1e87]:
                    - generic [ref=f1e88]: Node name
                    - textbox "Node name" [ref=f1e89]: Manual Trigger
                    - paragraph [ref=f1e90]: Triggers
                - tablist "Node configuration" [ref=f1e91]:
                  - tab "Parameters" [ref=f1e92]
                  - tab "Settings" [selected] [ref=f1e93]
                - tabpanel "Settings" [ref=f1e94]:
                  - generic [ref=f1e95]:
                    - generic [ref=f1e96]:
                      - paragraph [ref=f1e97]: Node state
                      - generic [ref=f1e98]:
                        - generic [ref=f1e99]: Disabled
                        - switch "Disabled" [ref=f1e100]
                      - paragraph [ref=f1e101]: "A disabled node is skipped: a run passes its input items through without executing it."
                      - generic [ref=f1e102]: Notes
                      - textbox "Notes" [ref=f1e103]
                      - paragraph [ref=f1e104]: Documentation for this node. It is saved with the workflow.
                      - generic [ref=f1e105]:
                        - generic [ref=f1e106]: Display note in flow
                        - switch "Display note in flow" [ref=f1e107]
                      - paragraph [ref=f1e108]: Shows the note under the node on the canvas.
                    - generic [ref=f1e109]:
                      - generic [ref=f1e110]:
                        - generic [ref=f1e111]:
                          - generic [ref=f1e112]: On error
                          - button "What is this for?" [ref=f1e113]
                        - 'switch "On error: expression mode" [ref=f1e116]':
                          - generic [aria-hidden] [ref=f1e117]: Fixed
                          - generic [aria-hidden] [ref=f1e118]: Expression
                      - combobox "On error" [ref=f1e119]:
                        - generic "Stop workflow" [ref=f1e120]
                    - generic [ref=f1e122]:
                      - generic [ref=f1e123]: Retry on fail
                      - switch "Retry on fail" [ref=f1e125]
                    - generic [ref=f1e126]:
                      - generic [ref=f1e127]:
                        - generic [ref=f1e128]: Timeout (seconds)
                        - 'switch "Timeout (seconds): expression mode" [ref=f1e131]':
                          - generic [aria-hidden] [ref=f1e132]: Fixed
                          - generic [aria-hidden] [ref=f1e133]: Expression
                      - textbox "Timeout (seconds)" [ref=f1e134]: "0"
                    - generic [ref=f1e136]:
                      - generic [ref=f1e137]:
                        - generic [ref=f1e138]: Always output data
                        - button "What is this for?" [ref=f1e139]
                      - switch "Always output data" [ref=f1e141]
                  - paragraph [ref=f1e143]: Starts the workflow when you run it by hand.
              - region "Last run of Manual Trigger" [ref=f1e144]:
                - heading [level=2] [ref=f1e145]:
                  - button "Last run Succeeded" [expanded] [ref=f1e146]:
                    - generic [ref=f1e148]: Last run
                    - generic [ref=f1e149]: Succeeded
                - generic [ref=f1e152]:
                  - region "Input" [ref=f1e153]:
                    - generic [ref=f1e154]:
                      - heading "Input" [level=3] [ref=f1e155]
                      - generic [ref=f1e156]: 0 items
                      - radiogroup "Display as" [ref=f1e158]:
                        - radio "Schema" [checked] [ref=f1e159]
                        - radio "Table" [ref=f1e160]
                        - radio "JSON" [ref=f1e161]
                    - generic [ref=f1e163]:
                      - paragraph [ref=f1e164]: No items
                      - paragraph [ref=f1e165]: Nothing reached this node on this run.
                  - region "Output" [ref=f1e166]:
                    - generic [ref=f1e167]:
                      - heading "Output" [level=3] [ref=f1e168]
                      - generic [ref=f1e169]: 1 item
                      - generic [ref=f1e170]:
                        - generic [ref=f1e171]:
                          - generic [ref=f1e173]: Search Output
                          - textbox "Search Output" [ref=f1e174]:
                            - /placeholder: Search
                        - radiogroup "Display as" [ref=f1e175]:
                          - radio "Schema" [checked] [ref=f1e176]
                          - radio "Table" [ref=f1e177]
                          - radio "JSON" [ref=f1e178]
                    - paragraph [ref=f1e180]: 1 item, each with no fields.
                  - paragraph [ref=f1e181]: Dec 26, 06:37:34 PM · 1 ms
    - region "Notifications alt+T"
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
  16  | 	await page.route('**/mint', async (route) => {
  17  | 		log.mints += 1;
  18  | 		if (options.failMints?.includes(log.mints)) return route.fulfill({ status: 503, body: 'away' });
  19  | 		const answer = await fetch(`${server.baseURL}/api/v1/embed-sessions`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ workflowId: id, scopes: ['workflow:read', 'workflow:write', 'workflow:run'], origin: stub.origin, ttlSeconds: options.ttl }) });
  20  | 		const session = (await answer.json()) as any;
  21  | 		if (options.skewMs) session.expiresAt = new Date(Date.parse(session.expiresAt) + options.skewMs).toISOString();
  22  | 		if (options.dead) session.token = 'dead' + log.mints;
  23  | 		await route.fulfill({ json: session });
  24  | 	});
  25  | 	page.on('console', (message) => console.log('page:', message.text()));
  26  | 	page.on('pageerror', (error) => console.log('pageerror:', error.message));
  27  | 	await page.goto(`${stub.url('/old-host')}?server=${encodeURIComponent(server.baseURL)}`);
  28  | 	const frame = page.frameLocator('iframe');
  29  | 	return { id, log, frame, node: frame.locator('.svelte-flow__node[data-id="manual"]'), events: () => page.evaluate(() => (window as any).events.map((e: any) => e.type + (e.code ? ':' + e.code : ''))) };
  30  | }
  31  | const note = (name: string, value: unknown) => { mkdirSync(join(__here, 'output'), { recursive: true }); writeFileSync(join(__here, 'output', `${name}.json`), JSON.stringify(value, null, 1)); console.log(name, JSON.stringify(value)); };
  32  | 
  33  | for (const [name, skewMs, ttl] of [['30s', 0, 30], ['ahead', -3_600_000, 25], ['behind', 3_600_000, 25]] as const)
  34  | 	test(`SDK 0.1.0, sessions of ${ttl} s, clock ${name}: edits are kept and saved`, async ({ page, server, stub }) => {
  35  | 		const h = await host(page, server, stub, { ttl, skewMs });
  36  | 		await h.node.click({ timeout: 30_000 });
  37  | 		await h.node.press('ArrowRight');
  38  | 		await page.waitForTimeout(65_000);
  39  | 		const mints = h.log.mints;
  40  | 		await expect(h.node).toBeVisible();
  41  | 		let saved: any = await page.evaluate(() => (window as any).editor.save());
  42  | 		const first = saved;
  43  | 		if (!saved.ok) { await page.waitForTimeout(2_000); saved = await page.evaluate(() => (window as any).editor.save()); }
  44  | 		note(`sdk010-${name}`, { mints, first, saved, events: await h.events() });
  45  | 		expect(saved).toMatchObject({ ok: true, saved: true, dirty: false });
  46  | 		expect(mints).toBeLessThanOrEqual(7);
  47  | 		const stored = await apiJson(server.baseURL, 'GET', `/workflows/${h.id}`);
  48  | 		expect(stored.latestVersion.document.nodes[0].position.x).toBeGreaterThan(0);
  49  | 	});
  50  | 
  51  | test('SDK 0.1.0, a host that is away for a while is asked again and the edits go in', async ({ page, server, stub }) => {
  52  | 	const h = await host(page, server, stub, { ttl: 8, failMints: [2, 3] });
  53  | 	await h.node.click({ timeout: 30_000 });
  54  | 	await h.node.press('ArrowRight');
  55  | 	await page.waitForTimeout(12_000);
  56  | 	const answers: any[] = [];
  57  | 	for (let i = 0; i < 12; i++) { const a = await page.evaluate(() => (window as any).editor.save()); answers.push(a); if ((a as any).ok) break; await page.waitForTimeout(2_000); }
  58  | 	note('sdk010-away', { mints: h.log.mints, answers, events: await h.events() });
  59  | 	expect(answers.at(-1)).toMatchObject({ ok: true, saved: true });
  60  | });
  61  | 
  62  | test('SDK 0.1.0, dead sessions: a steady pace; a renewal that cannot be used keeps the edits', async ({ page, server, stub }) => {
  63  | 	const h = await host(page, server, stub, { ttl: 900, dead: true });
  64  | 	await page.waitForTimeout(32_000);
  65  | 	note('sdk010-dead', { mints: h.log.mints, events: await h.events() });
  66  | 	expect(h.log.mints).toBeLessThanOrEqual(6);
  67  | 	const g = await host(page, server, stub, { ttl: 900 });
  68  | 	await g.node.click({ timeout: 30_000 });
  69  | 	await g.node.press('ArrowRight');
  70  | 	await page.evaluate(async () => (window as any).editor.setSession({ ...(await (window as any).mint()), scopes: [] }));
  71  | 	await expect.poll(g.events).toContain('error:session-refused');
  72  | 	expect(await page.evaluate(() => (window as any).editor.save())).toMatchObject({ ok: true, saved: true });
  73  | });
  74  | 
  75  | test('SDK 0.1.0, a laptop asleep for eight hours in the middle of a run', async ({ page, server, stub }) => {
  76  | 	await page.clock.install();
  77  | 	const h = await host(page, server, stub, { ttl: 15 });
  78  | 	await h.node.click({ timeout: 30_000 });
  79  | 	await h.node.press('ArrowRight');
  80  | 	const run = page.evaluate(() => (window as any).editor.run().catch((e: Error) => e.message));
  81  | 	await page.clock.fastForward('08:00:00');
  82  | 	note('sdk010-asleep', { run: await run, mints: h.log.mints, events: await h.events() });
> 83  | 	expect(await run).toMatchObject({ ok: true, status: 'succeeded' });
      |                    ^ Error: expect(received).toMatchObject(expected)
  84  | });
  85  | 
  86  | test('a CSV of 50 MB says that it is too large, and one of 15 MB is imported', async ({ page, server }) => {
  87  | 	const store = await createDatastore(server.baseURL, uniqueName('Big'));
  88  | 	await addColumn(server.baseURL, store.id, 'name', 'string');
  89  | 	for (const mb of [50, 15]) writeFileSync(`/tmp/${mb}.csv`, 'name\n' + ('x'.repeat(1999) + '\n').repeat(mb * 500));
  90  | 	await page.goto(`${server.baseURL}/datastores/${store.id}`);
  91  | 	await page.getByRole('button', { name: 'Import', exact: true }).click();
  92  | 	const dialog = page.getByRole('dialog');
  93  | 	await dialog.locator('input[type=file]').setInputFiles('/tmp/50.csv');
  94  | 	await dialog.getByRole('button', { name: 'Upload' }).click();
  95  | 	await expect(dialog.getByRole('button', { name: 'Upload' })).toBeEnabled({ timeout: 60_000 });
  96  | 	note('csv50', await dialog.innerText());
  97  | 	await expect(dialog).toContainText('This file is too large to import');
  98  | 	await dialog.locator('input[type=file]').setInputFiles('/tmp/15.csv');
  99  | 	await dialog.getByRole('button', { name: 'Upload' }).click();
  100 | 	await expect(dialog).toContainText('7500 rows imported', { timeout: 60_000 });
  101 | });
  102 | 
```