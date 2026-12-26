# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: tests/canvas-hands-on.spec.ts >> in a narrow window a step is moved without its panel covering the canvas
- Location: tests/canvas-hands-on.spec.ts:298:1

# Error details

```
Error: expect(locator).toHaveCount(expected) failed

Locator:  getByRole('dialog')
Expected: 0
Received: 1
Timeout:  10000ms

Call log:
  - Expect "toHaveCount" getByRole('dialog') with timeout 10000ms
  - waiting for getByRole('dialog')
    24 × locator resolved to 1 element
       - unexpected value "1"

```

# Page snapshot

```yaml
- generic [ref=e2]:
  - generic [ref=e3]:
    - button "Skip to content" [ref=e4]
    - generic [ref=e6]:
      - generic [ref=e7]:
        - button "Open workspace navigation" [ref=e8]
        - navigation "Breadcrumb" [ref=e9]:
          - list [ref=e10]:
            - listitem [ref=e11]: Workflows
      - main [ref=e12]:
        - region "Workflow editor" [ref=e14]:
          - generic [ref=e15]:
            - link "All workflows" [ref=e16] [cursor=pointer]:
              - /url: /app/workflows
            - heading [level=1] [ref=e18]:
              - 'button "Rename workflow: Hands on" [ref=e19]': Hands on
            - button "Export as n8n JSON" [ref=e21]
            - generic [ref=e24]:
              - button "Add step" [ref=e25]
              - button "Undo" [ref=e28]
              - button "Redo" [disabled] [ref=e30]
              - button "Save" [ref=e32]
              - 'button "Test runs off: runs from the editor are real" [ref=e35]'
              - button "Execute" [ref=e37]
              - navigation "Workflow views" [ref=e39]:
                - link "Editor" [ref=e40] [cursor=pointer]:
                  - /url: ""
                - link "Executions" [ref=e41] [cursor=pointer]:
                  - /url: /app/workflows/wf_01a2b36a-9e62-7445-aa75-f2f2fe36889a/executions
              - button "Workflow settings" [ref=e42]
              - button "History" [ref=e44]
              - button "Keyboard shortcuts" [ref=e46]
            - generic [ref=e48]:
              - generic "Activate" [ref=e49]:
                - generic [ref=e50]: Inactive
                - switch "Workflow active" [disabled] [ref=e51]
              - generic [ref=e54]: Unsaved changes
            - generic [ref=e55]: Save your changes before activating this workflow.
            - generic [ref=e56]: Runs the canvas as it is, unsaved changes included, without saving.
          - paragraph [ref=e57]
          - paragraph [ref=e58]
          - generic [ref=e59]:
            - generic [ref=e61]:
              - application [ref=e62]:
                - generic [ref=e64]:
                  - generic:
                    - generic:
                      - img:
                        - group "Manual Trigger main to First main"
                      - img:
                        - group "First main to Second main"
                    - generic:
                      - group "Manual Trigger" [ref=e65]:
                        - generic [ref=e66]:
                          - generic:
                            - paragraph: Manual Trigger
                          - button "Manual Trigger output main" [ref=e70]
                      - group "First" [ref=e72]:
                        - generic [ref=e73]:
                          - generic:
                            - paragraph: First
                          - button "First input main" [ref=e77]
                          - button "First output main" [ref=e79]
                      - group "Second" [ref=e81]:
                        - generic [ref=e82]:
                          - generic:
                            - paragraph: Second
                          - button "Second input main" [ref=e86]
                          - button "Second output main" [ref=e88]
                          - button "Add a step after Second" [ref=e90]
                      - group "Third" [ref=e92]:
                        - generic [ref=e93]:
                          - generic:
                            - paragraph: Third
                          - button "Third input main" [ref=e97]
                          - button "Third output main" [ref=e99]
                          - button "Add a step after Third" [ref=e101]
                - link "Svelte Flow attribution" [ref=e104] [cursor=pointer]:
                  - /url: https://svelteflow.dev/?utm_source=attribution
                  - text: Svelte Flow
                - generic "Control Panel" [ref=e106]:
                  - button "Zoom In" [ref=e107] [cursor=pointer]
                  - button "Zoom Out" [ref=e109] [cursor=pointer]
                  - button "Fit View" [ref=e111] [cursor=pointer]
                  - button "Tidy up" [ref=e113] [cursor=pointer]
                - generic [ref=e116]:
                  - button "Execute step Third" [ref=e117]
                  - button "Pin data of Third" [ref=e119]
                  - button "Rename Third" [ref=e122]
                  - button "Disable Third" [ref=e124]
                  - button "Delete Third" [ref=e126]
              - button "Execute workflow" [ref=e128]
              - generic:
                - generic:
                  - status
            - dialog "Third properties" [ref=e130]:
              - button "Close node properties" [active] [ref=e132]
              - region "Third properties" [ref=e135]:
                - generic [ref=e136]:
                  - img "Flow node" [ref=e137]
                  - generic [ref=e139]:
                    - generic [ref=e140]: Node name
                    - textbox "Node name" [ref=e141]: Third
                    - paragraph [ref=e142]: No Operation
                - tablist "Node configuration" [ref=e143]:
                  - tab "Parameters" [ref=e144]
                  - tab "Settings" [selected] [ref=e145]
                - tabpanel "Settings" [ref=e146]:
                  - generic [ref=e147]:
                    - generic [ref=e148]:
                      - paragraph [ref=e149]: Node state
                      - generic [ref=e150]:
                        - generic [ref=e151]: Disabled
                        - switch "Disabled" [ref=e152]
                      - paragraph [ref=e153]: "A disabled node is skipped: a run passes its input items through without executing it."
                      - generic [ref=e154]: Notes
                      - textbox "Notes" [ref=e155]
                      - paragraph [ref=e156]: Documentation for this node. It is saved with the workflow.
                      - generic [ref=e157]:
                        - generic [ref=e158]: Display note in flow
                        - switch "Display note in flow" [ref=e159]
                      - paragraph [ref=e160]: Shows the note under the node on the canvas.
                    - generic [ref=e161]:
                      - generic [ref=e162]:
                        - generic [ref=e163]:
                          - generic [ref=e164]: On error
                          - button "What is this for?" [ref=e165]
                        - 'switch "On error: expression mode" [ref=e168]':
                          - generic [aria-hidden] [ref=e169]: Fixed
                          - generic [aria-hidden] [ref=e170]: Expression
                      - combobox "On error" [ref=e171]:
                        - generic "Stop workflow" [ref=e172]
                    - generic [ref=e174]:
                      - generic [ref=e175]: Retry on fail
                      - switch "Retry on fail" [ref=e177]
                    - generic [ref=e178]:
                      - generic [ref=e179]:
                        - generic [ref=e180]: Timeout (seconds)
                        - 'switch "Timeout (seconds): expression mode" [ref=e183]':
                          - generic [aria-hidden] [ref=e184]: Fixed
                          - generic [aria-hidden] [ref=e185]: Expression
                      - textbox "Timeout (seconds)" [ref=e186]: "0"
                    - generic [ref=e188]:
                      - generic [ref=e189]:
                        - generic [ref=e190]: Always output data
                        - button "What is this for?" [ref=e191]
                      - switch "Always output data" [ref=e193]
                  - generic [ref=e194]:
                    - paragraph [ref=e195]: Passes items through unchanged. Useful as a join point or a label.
                    - paragraph [ref=e196]: kilasflow.noOp@1
              - generic [ref=e197]:
                - generic [ref=e199]: Unsaved changes
                - button "Save workflow Ctrl+S" [ref=e200]:
                  - text: Save workflow
                  - generic [ref=e202]: Ctrl+S
  - region "Notifications alt+T"
```

# Test source

```ts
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
  274 | 	await expect(page.getByTestId('toolbar-save')).toBeEnabled();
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
> 305 | 	await expect(page.getByRole('dialog')).toHaveCount(0);
      |                                         ^ Error: expect(locator).toHaveCount(expected) failed
  306 | 	await saved(page, server.baseURL, workflow.id);
  307 | 	const stored = await apiJson(server.baseURL, 'GET', `/workflows/${workflow.id}`);
  308 | 	expect(stored.latestVersion.document.nodes.find((step: any) => step.id === 'third').position.y).toBeGreaterThan(220);
  309 | 
  310 | 	await node$(page, 'third').locator('.kf-node-tile').click();
  311 | 	await expect(page.getByRole('dialog', { name: 'Third properties' })).toBeVisible();
  312 | });
  313 | 
```