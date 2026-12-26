# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: tests/embed-session-renewal.spec.ts >> the run list and the data table read again when the host renews the session
- Location: tests/embed-session-renewal.spec.ts:54:1

# Error details

```
Error: expect(locator).toHaveCount(expected) failed

Locator:  locator('#e2e-frame').contentFrame().getByTestId('embed-execution-row')
Expected: 1
Received: 0
Timeout:  10000ms

Call log:
  - Expect "toHaveCount" locator('#e2e-frame').contentFrame().getByTestId('embed-execution-row') with timeout 10000ms
  - waiting for locator('#e2e-frame').contentFrame().getByTestId('embed-execution-row')
    24 × locator resolved to 0 elements
       - unexpected value "0"

```

# Page snapshot

```yaml
- iframe [ref=e2]:
  - /baseURI: http://127.0.0.1:22528/embed/wf_01a2b36b-6214-7a77-bfec-25b4ade6b719/executions
  - generic [ref=f1e2]:
    - main [ref=f1e4]:
      - generic [ref=f1e6]:
        - generic [ref=f1e7]:
          - heading "Runs" [level=1] [ref=f1e8]
          - generic [ref=f1e9]:
            - generic [ref=f1e10]: Status
            - combobox "Status" [ref=f1e11]:
              - generic "All statuses" [ref=f1e12]
          - generic [ref=f1e13]:
            - generic [ref=f1e14]: Trigger
            - combobox "Trigger" [ref=f1e15]:
              - generic "All triggers" [ref=f1e16]
          - button "Refresh" [ref=f1e17]
        - generic [ref=f1e18]:
          - heading "Runs could not be loaded" [level=2] [ref=f1e19]
          - paragraph [ref=f1e20]: The embed session is not valid.
          - button "Try again" [ref=f1e21]
    - region "Notifications alt+T"
```

# Test source

```ts
  1  | import type { Page } from '@playwright/test';
  2  | 
  3  | import { addColumn, createDatastore, insertRow, uniqueName } from '../fixtures/datastore';
  4  | import { expect, test } from '../fixtures';
  5  | import { createCredential, createEmbedSession, createWorkflow, runWorkflow, waitForExecution } from '../helpers/seed';
  6  | 
  7  | // A host's page left open for hours, or a laptop that slept: the session has
  8  | // ended and the host hands over a new one. The frame goes on where it was, and
  9  | // what could not be read meanwhile is read then.
  10 | 
  11 | const ENDED = 'ended';
  12 | const step = (id: string, name: string, type: string, x: number, more: Record<string, unknown> = {}) => ({ id, name, type: `kilasflow.${type}`, typeVersion: 1, position: { x, y: 0 }, parameters: {}, ...more });
  13 | 
  14 | /** Opens a frame on the host page. */
  15 | async function open(page: Page, server: { baseURL: string }, stub: { url(path: string): string }, subject: Record<string, string>, session: { token: string; scopes: string[] }) {
  16 | 	const query = new URLSearchParams({ server: server.baseURL, ...subject, token: session.token, scopes: session.scopes.join(',') });
  17 | 	await page.goto(`${stub.url('/host')}?${query}`);
  18 | 	return page.frameLocator('#e2e-frame');
  19 | }
  20 | 
  21 | /** What the SDK's setSession posts. */
  22 | async function renew(page: Page, server: { baseURL: string }, message: Record<string, unknown>) {
  23 | 	await page.evaluate(([origin, data]) => (document.querySelector('iframe') as HTMLIFrameElement).contentWindow!.postMessage({ type: 'kilasflow:embed-session', ...(data as object) }, origin as string), [server.baseURL, message] as const);
  24 | }
  25 | 
  26 | test('an editor opened with an ended session has everything once the host renews it, and keeps its edits when a renewal is unusable', async ({ page, server, stub }) => {
  27 | 	const credential = await createCredential(server.baseURL, { name: 'Shop key', type: 'httpHeaderAuth', fields: { name: 'X-Key', value: 'k' }, allowedDomains: ['example.com'] });
  28 | 	const { id } = await createWorkflow(server.baseURL, {
  29 | 		schemaVersion: 1,
  30 | 		name: 'Renewed',
  31 | 		nodes: [
  32 | 			step('manual', 'Manual Trigger', 'manual', 0),
  33 | 			step('http', 'Call API', 'httpRequest', 240, { parameters: { method: 'GET', url: 'https://example.com', authentication: 'httpHeaderAuth' }, credentials: { httpHeaderAuth: credential.id } })
  34 | 		],
  35 | 		connections: [{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'http', port: 'main' } }],
  36 | 		settings: {}
  37 | 	});
  38 | 	const session = await createEmbedSession(server.baseURL, { workflowId: id, origin: stub.origin });
  39 | 	const frame = await open(page, server, stub, { workflow: id }, { ...session, token: ENDED });
  40 | 	await expect(frame.getByRole('alert')).toBeVisible({ timeout: 30_000 });
  41 | 	await renew(page, server, { token: session.token, scopes: session.scopes });
  42 | 	const http = frame.locator('.svelte-flow__node[data-id="http"]');
  43 | 	await http.click();
  44 | 	await expect(frame.getByTestId('credential-select')).toContainText('Shop key');
  45 | 
  46 | 	await http.press('ArrowRight');
  47 | 	await expect(frame.getByTestId('toolbar-save')).toBeEnabled();
  48 | 	await renew(page, server, { token: session.token });
  49 | 	await expect.poll(() => page.evaluate(() => (window as any).__e2eEvents.filter((event: any) => event.code === 'session-refused').length)).toBe(1);
  50 | 	await expect(http).toBeVisible();
  51 | 	await expect(frame.getByTestId('toolbar-save')).toBeEnabled();
  52 | });
  53 | 
  54 | test('the run list and the data table read again when the host renews the session', async ({ page, server, stub }) => {
  55 | 	const { id } = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'Runs', nodes: [step('manual', 'Manual Trigger', 'manual', 0)], connections: [], settings: {} });
  56 | 	await waitForExecution(server.baseURL, await runWorkflow(server.baseURL, id));
  57 | 	const runs = await createEmbedSession(server.baseURL, { workflowId: id, origin: stub.origin, scopes: ['workflow:read'] });
  58 | 	let frame = await open(page, server, stub, { workflow: id, surface: 'executions' }, { ...runs, token: ENDED });
  59 | 	await expect(frame.getByRole('button', { name: 'Try again' })).toBeVisible({ timeout: 30_000 });
  60 | 	await renew(page, server, { token: runs.token, scopes: runs.scopes });
> 61 | 	await expect(frame.getByTestId('embed-execution-row')).toHaveCount(1);
     |                                                         ^ Error: expect(locator).toHaveCount(expected) failed
  62 | 
  63 | 	const store = await createDatastore(server.baseURL, uniqueName('Contacts'));
  64 | 	await addColumn(server.baseURL, store.id, 'name', 'string');
  65 | 	await insertRow(server.baseURL, store.id, { name: 'Rina' });
  66 | 	const answer = await fetch(`${server.baseURL}/api/v1/embed-sessions`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ datastoreId: store.id, scopes: ['datastore:read'], origin: stub.origin }) });
  67 | 	const table = (await answer.json()) as { token: string; scopes: string[] };
  68 | 	frame = await open(page, server, stub, { datastore: store.id }, { ...table, token: ENDED });
  69 | 	await expect(frame.getByRole('button', { name: 'Try again' })).toBeVisible({ timeout: 30_000 });
  70 | 	await renew(page, server, { token: table.token, scopes: table.scopes, datastoreId: store.id });
  71 | 	await expect(frame.getByRole('cell', { name: 'Rina' })).toBeVisible();
  72 | });
  73 | 
  74 | test('the host\'s save says whether there was something to save', async ({ page, server, stub }) => {
  75 | 	const { id } = await createWorkflow(server.baseURL, { schemaVersion: 1, name: 'Host save', nodes: [step('manual', 'Manual Trigger', 'manual', 0)], connections: [], settings: {} });
  76 | 	const session = await createEmbedSession(server.baseURL, { workflowId: id, origin: stub.origin });
  77 | 	const frame = await open(page, server, stub, { workflow: id }, session);
  78 | 	const node = frame.locator('.svelte-flow__node[data-id="manual"]');
  79 | 	await node.click({ timeout: 30_000 });
  80 | 	const save = () =>
  81 | 		page.evaluate(
  82 | 			(origin) =>
  83 | 				new Promise<any>((resolve) => {
  84 | 					const requestId = `save-${Math.random()}`;
  85 | 					window.addEventListener('message', (event) => event.data?.requestId === requestId && resolve(event.data));
  86 | 					(document.querySelector('iframe') as HTMLIFrameElement).contentWindow!.postMessage({ type: 'kilasflow:command', requestId, command: 'save' }, origin);
  87 | 				}),
  88 | 			server.baseURL
  89 | 		);
  90 | 	expect(await save()).toMatchObject({ ok: true, saved: false, dirty: false, revision: 1 });
  91 | 	await node.press('ArrowRight');
  92 | 	await expect(frame.getByTestId('toolbar-save')).toBeEnabled();
  93 | 	expect(await save()).toMatchObject({ ok: true, saved: true, dirty: false, revision: 2 });
  94 | });
  95 | 
```