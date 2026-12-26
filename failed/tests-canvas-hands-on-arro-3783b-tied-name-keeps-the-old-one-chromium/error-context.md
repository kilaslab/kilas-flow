# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: tests/canvas-hands-on.spec.ts >> arrow keys move the steps in a selection box for good, and an emptied name keeps the old one
- Location: tests/canvas-hands-on.spec.ts:264:1

# Error details

```
Error: expect(locator).toBeEnabled() failed

Locator:  getByTestId('toolbar-save')
Expected: enabled
Received: disabled
Timeout:  10000ms

Call log:
  - Expect "toBeEnabled" getByTestId('toolbar-save') with timeout 10000ms
  - waiting for getByTestId('toolbar-save')
    24 × locator resolved to <button disabled type="button" aria-label="Save" title="Save (Ctrl+S)" data-testid="toolbar-save" aria-keyshortcuts="Control+S" class="inline-flex h-7 shrink-0 items-center gap-1 whitespace-nowrap rounded-md border px-2 text-xs font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 disabled:cursor-not-allowed border-border hover:bg-muted disabled:opacity-40">…</button>
       - unexpected value "disabled"

```

```yaml
- button "Save" [disabled]
```

# Test source

```ts
  174 | 	const panel = page.getByRole('region', { name: 'By grade properties' });
  175 | 
  176 | 	await panel.getByRole('button', { name: 'Remove Rule 1', exact: true }).click();
  177 | 	await expect(edges(page)).toHaveCount(4);
  178 | 	await expect(page.getByTestId('canvas-notes')).toContainText('Gold');
  179 | 	await saved(page, server.baseURL, workflow.id);
  180 | 	expect(await routes()).toEqual(['0>b', '1>c', '2>d']);
  181 | 
  182 | 	await panel.getByRole('button', { name: 'Add Rule', exact: true }).click();
  183 | 	await saved(page, server.baseURL, workflow.id);
  184 | 	expect(await routes()).toEqual(['0>b', '1>c', '3>d']);
  185 | 
  186 | 	await page.getByTestId('undo-toolbar').click();
  187 | 	await expect(panel.getByRole('button', { name: /^Remove Rule \d$/ })).toHaveCount(2);
  188 | 	await page.getByTestId('undo-toolbar').click();
  189 | 	await expect(edges(page)).toHaveCount(5);
  190 | 	await saved(page, server.baseURL, workflow.id);
  191 | 	expect(await routes()).toEqual(['0>a', '1>b', '2>c', '3>d']);
  192 | });
  193 | 
  194 | test('Ctrl+S while a note is written saves the note, and what is typed counts as a change', async ({ page, server }) => {
  195 | 	const workflow = await createWorkflow(server.baseURL, { ...DOCUMENT, nodes: [...DOCUMENT.nodes, { ...node('note', 'Note', 0, 200, 'stickyNote'), parameters: { content: 'Old', width: 240, height: 120 } }] });
  196 | 	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
  197 | 	await node$(page, 'note').getByTestId('sticky-note').dblclick();
  198 | 	const field = page.getByTestId('sticky-note-field');
  199 | 	await expect(field).toBeFocused();
  200 | 	await page.keyboard.type(' and new');
  201 | 	await expect(page.getByTestId('toolbar-save')).toBeEnabled();
  202 | 	await expect(field).toHaveValue('Old and new');
  203 | 	await page.keyboard.press('ControlOrMeta+s');
  204 | 	await expect(page.getByTestId('toolbar-save')).toBeDisabled();
  205 | 	await expect(field).toHaveCount(0);
  206 | 	await expect(node$(page, 'note')).toBeFocused();
  207 | 	const { latestVersion } = await apiJson(server.baseURL, 'GET', `/workflows/${workflow.id}`);
  208 | 	expect(latestVersion.document.nodes.find((entry: any) => entry.id === 'note').parameters.content).toBe('Old and new');
  209 | });
  210 | 
  211 | test('a double click on Execute starts one run and leaves it running, and a stop that fails says so', async ({ page, server }) => {
  212 | 	const workflow = await createWorkflow(server.baseURL, { ...DOCUMENT, name: 'Slow', nodes: DOCUMENT.nodes.slice(0, 3).map((entry) => (entry.id === 'first' ? { ...node('first', 'First', 280, 0, 'wait'), parameters: { resume: 'timeInterval', amount: 120, unit: 'seconds' } } : entry)) });
  213 | 	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
  214 | 	const button = page.getByTestId('canvas-execute');
  215 | 	await button.dblclick();
  216 | 	await expect(button).toHaveText('Stop run');
  217 | 	await expect.poll(async () => (await listExecutionIds(server.baseURL, workflow.id)).length).toBe(1);
  218 | 	const [id] = await listExecutionIds(server.baseURL, workflow.id);
  219 | 	await page.waitForTimeout(700);
  220 | 	expect((await apiJson(server.baseURL, 'GET', `/executions/${id}`)).status).not.toMatch(/cancel/);
  221 | 	await button.click();
  222 | 	await expect(button).toHaveText('Execute workflow');
  223 | 	// A press that was on its way to Stop starts nothing.
  224 | 	await button.click();
  225 | 	await page.waitForTimeout(600);
  226 | 	expect(await listExecutionIds(server.baseURL, workflow.id)).toHaveLength(1);
  227 | 
  228 | 	// Stopped before the server has named the run, and the cancel fails.
  229 | 	await page.route('**/api/v1/workflows/*/run*', async (route) => {
  230 | 		await new Promise((resolve) => setTimeout(resolve, 900));
  231 | 		await route.continue();
  232 | 	});
  233 | 	await page.route('**/api/v1/executions/*/cancel', (route) => route.fulfill({ status: 500, contentType: 'application/problem+json', body: JSON.stringify({ status: 500, title: 'Internal Server Error', detail: 'no luck' }) }));
  234 | 	await button.click();
  235 | 	await expect(button).toHaveText('Stop run');
  236 | 	await button.click();
  237 | 	await expect(button).toHaveText('Stopping…');
  238 | 	await expect(page.locator('[data-sonner-toast]').filter({ hasText: 'no luck' })).toBeVisible();
  239 | 	await expect(button).toHaveText('Stop run');
  240 | 	await page.unrouteAll({ behavior: 'ignoreErrors' });
  241 | 	await button.click();
  242 | 	await expect(button).toHaveText('Execute workflow');
  243 | });
  244 | 
  245 | test('the last step keeps its + in sight beside the panel it opens', async ({ page, server }) => {
  246 | 	const workflow = await createWorkflow(server.baseURL, {
  247 | 		...DOCUMENT,
  248 | 		name: 'Last step',
  249 | 		nodes: DOCUMENT.nodes.filter((item) => item.id !== 'third').concat(node('last', 'The last step', 840, 0)),
  250 | 		connections: [...DOCUMENT.connections, { id: 'c3', kind: 'main', source: { nodeId: 'second', port: 'main' }, target: { nodeId: 'last', port: 'main' } }]
  251 | 	});
  252 | 	for (const width of [1280, 1040]) {
  253 | 		await page.setViewportSize({ width, height: 800 });
  254 | 		await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
  255 | 		await node$(page, 'last').locator('.kf-node-tile').click();
  256 | 		await expect(page.getByRole('region', { name: 'The last step properties' })).toBeVisible();
  257 | 		// A click that something covers fails, so this is what a hand does.
  258 | 		await node$(page, 'last').locator('[data-add-step="last"]').click({ timeout: 5_000 });
  259 | 		await expect(page.getByTestId('node-picker')).toBeVisible();
  260 | 		await page.keyboard.press('Escape');
  261 | 	}
  262 | });
  263 | 
  264 | test('arrow keys move the steps in a selection box for good, and an emptied name keeps the old one', async ({ page, server }) => {
  265 | 	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
  266 | 	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
  267 | 	const second = (await node$(page, 'second').boundingBox())!;
  268 | 	const third = (await node$(page, 'third').boundingBox())!;
  269 | 	await page.keyboard.down('Shift');
  270 | 	await drag(page, { x: second.x - 20, y: second.y - 20 }, { x: third.x + third.width + 40, y: third.y + third.height + 10 });
  271 | 	await page.keyboard.up('Shift');
  272 | 	await expect(page.locator('.svelte-flow__selection-wrapper')).toBeFocused();
  273 | 	for (let press = 0; press < 3; press += 1) await page.keyboard.press('ArrowDown');
> 274 | 	await expect(page.getByTestId('toolbar-save')).toBeEnabled();
      |                                                 ^ Error: expect(locator).toBeEnabled() failed
  275 | 	await page.keyboard.press('ControlOrMeta+s');
  276 | 	await expect(page.getByTestId('toolbar-save')).toBeDisabled();
  277 | 	const stored = async () => (await apiJson(server.baseURL, 'GET', `/workflows/${workflow.id}`)).latestVersion.document.nodes;
  278 | 	const at = (nodes: any[], id: string) => nodes.find((step) => step.id === id).position;
  279 | 	const moved = await stored();
  280 | 	expect(at(moved, 'second').y).toBeGreaterThan(0);
  281 | 	expect(at(moved, 'third').y - at(moved, 'second').y).toBe(220);
  282 | 	expect(at(moved, 'first')).toEqual({ x: 280, y: 0 });
  283 | 
  284 | 	await page.keyboard.press('Escape');
  285 | 	await node$(page, 'first').click();
  286 | 	await page.keyboard.press('F2');
  287 | 	await page.locator('#node-rename-input').fill('  ');
  288 | 	await page.keyboard.press('Enter');
  289 | 	await expect(page.locator('#node-rename-input')).toHaveCount(0);
  290 | 	await expect(node$(page, 'first')).toContainText('First');
  291 | 	const title = page.getByRole('region', { name: 'First properties' }).getByLabel('Node name');
  292 | 	await title.fill('');
  293 | 	await title.press('Enter');
  294 | 	await expect(title).toHaveValue('First');
  295 | 	await expect(page.getByTestId('toolbar-save')).toBeDisabled();
  296 | });
  297 | 
  298 | test('in a narrow window a step is moved without its panel covering the canvas', async ({ page, server }) => {
  299 | 	await page.setViewportSize({ width: 900, height: 800 });
  300 | 	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
  301 | 	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
  302 | 	const from = await centre(node$(page, 'third').locator('.kf-node-tile'));
  303 | 	await drag(page, from, { x: from.x, y: from.y + 80 });
  304 | 	await expect(page.getByTestId('toolbar-save')).toBeEnabled();
  305 | 	await expect(page.getByRole('dialog')).toHaveCount(0);
  306 | 	await saved(page, server.baseURL, workflow.id);
  307 | 	const stored = await apiJson(server.baseURL, 'GET', `/workflows/${workflow.id}`);
  308 | 	expect(stored.latestVersion.document.nodes.find((step: any) => step.id === 'third').position.y).toBeGreaterThan(220);
  309 | 
  310 | 	await node$(page, 'third').locator('.kf-node-tile').click();
  311 | 	await expect(page.getByRole('dialog', { name: 'Third properties' })).toBeVisible();
  312 | });
  313 | 
```