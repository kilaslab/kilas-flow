# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: tests/expression-preview.spec.ts >> a suggestion reads the field it names, whatever its name is
- Location: tests/expression-preview.spec.ts:92:1

# Error details

```
TimeoutError: locator.pressSequentially: Timeout 8000ms exceeded.
Call log:
  - waiting for getByRole('region', { name: 'Render properties' }).getByRole('combobox', { name: 'Markdown', exact: true })

```

# Page snapshot

```yaml
- generic [ref=e2]:
  - generic [ref=e3]:
    - button "Skip to content" [ref=e4]
    - generic [ref=e5]:
      - complementary [ref=e6]:
        - generic [ref=e7]:
          - link "KilasFlow" [ref=e8] [cursor=pointer]:
            - /url: /app/workflows
            - generic [aria-hidden] [ref=e9]: K
          - button "Collapse sidebar" [expanded] [ref=e11]
        - navigation "Workspace navigation" [ref=e14]:
          - link "Overview" [ref=e15] [cursor=pointer]:
            - /url: /overview
          - link "Workflows" [ref=e17] [cursor=pointer]:
            - /url: /app/workflows
          - link "Executions" [ref=e19] [cursor=pointer]:
            - /url: /executions
          - link "Schedules" [ref=e21] [cursor=pointer]:
            - /url: /schedules
          - link "Credentials" [ref=e23] [cursor=pointer]:
            - /url: /credentials
          - link "Data tables" [ref=e25] [cursor=pointer]:
            - /url: /datastores
          - link "API" [ref=e27] [cursor=pointer]:
            - /url: /apis
          - link "Settings" [ref=e29] [cursor=pointer]:
            - /url: /settings
        - generic [ref=e31]:
          - button "Help" [ref=e32]
          - 'button "Theme: Dark" [ref=e34]':
            - generic [ref=e36]: Theme
            - generic [ref=e37]: Dark
          - combobox "Language" [ref=e38]:
            - generic "English" [ref=e39]
      - main [ref=e41]:
        - region "Workflow editor" [ref=e43]:
          - generic [ref=e44]:
            - link "All workflows" [ref=e45] [cursor=pointer]:
              - /url: /app/workflows
            - heading [level=1] [ref=e47]:
              - 'button "Rename workflow: Suggested names" [ref=e48]': Suggested names
            - button "Export as n8n JSON" [ref=e50]
            - generic [ref=e53]:
              - button "Add step" [ref=e54]
              - button "Undo" [ref=e57]
              - button "Redo" [disabled] [ref=e59]
              - button "Save" [ref=e61]
              - button "Test run" [ref=e64]
              - button "Execute" [ref=e67]
              - navigation "Workflow views" [ref=e69]:
                - link "Editor" [ref=e70] [cursor=pointer]:
                  - /url: ""
                - link "Executions" [ref=e71] [cursor=pointer]:
                  - /url: /app/workflows/wf_01a2b718-ec89-7398-a45c-4534e259c0e6/executions
              - button "Workflow settings" [ref=e72]
              - button "History" [ref=e74]
              - button "Keyboard shortcuts" [ref=e76]
            - generic [ref=e78]:
              - generic "Activate" [ref=e79]:
                - generic [ref=e80]: Inactive
                - switch "Workflow active" [disabled] [ref=e81]
              - generic [ref=e84]: Unsaved changes
            - generic [ref=e85]: Save your changes before activating this workflow.
            - generic [ref=e86]: Runs the canvas as it is, unsaved changes included, without saving.
          - paragraph [ref=e87]
          - paragraph [ref=e88]
          - generic [ref=e89]:
            - generic [ref=e91]:
              - application [ref=e92]:
                - generic [ref=e94]:
                  - generic:
                    - generic:
                      - img:
                        - group "Manual Trigger main to Prepare main"
                      - img:
                        - group "Prepare main to Render main"
                    - generic:
                      - generic [ref=e95]: 1 item
                      - generic [ref=e96]: 1 item
                    - generic:
                      - group "Prepare" [ref=e97]:
                        - generic [ref=e98]:
                          - img "Succeeded, 1 item" [ref=e102]:
                            - generic [ref=e104]: "1"
                          - generic:
                            - paragraph: Prepare
                          - button "Prepare input main" [ref=e105]
                          - button "Prepare output main" [ref=e107]
                      - group "Render" [ref=e109]:
                        - generic [ref=e110]:
                          - img "Succeeded, 1 item, from before your last edit" [ref=e114]:
                            - generic [ref=e116]: "1"
                          - generic:
                            - paragraph: Render
                            - paragraph: markdownToHtml
                          - button "Render input main" [ref=e117]
                          - button "Render output main" [ref=e119]
                          - button "Add a step after Render" [ref=e121]
                      - group "Manual Trigger" [ref=e123]:
                        - generic [ref=e124]:
                          - img "Succeeded, 1 item" [ref=e128]:
                            - generic [ref=e130]: "1"
                          - generic:
                            - paragraph: Manual Trigger
                          - button "Manual Trigger output main" [ref=e131]
                - link "Svelte Flow attribution" [ref=e134] [cursor=pointer]:
                  - /url: https://svelteflow.dev/?utm_source=attribution
                  - text: Svelte Flow
                - generic "Control Panel" [ref=e136]:
                  - button "Zoom In" [ref=e137] [cursor=pointer]
                  - button "Zoom Out" [ref=e139] [cursor=pointer]
                  - button "Fit View" [ref=e141] [cursor=pointer]
                  - button "Tidy up" [ref=e143] [cursor=pointer]
                - generic [ref=e146]:
                  - button "Execute step Render" [ref=e147]
                  - button "Pin data of Render" [ref=e149]
                  - button "Rename Render" [ref=e152]
                  - button "Disable Render" [ref=e154]
                  - button "Delete Render" [ref=e156]
              - button "Execute workflow" [ref=e158]
              - generic:
                - generic:
                  - status:
                    - generic [ref=e160]:
                      - paragraph [ref=e162]:
                        - text: Run succeeded.
                        - link "View execution (Opens in a new tab)" [ref=e163] [cursor=pointer]:
                          - /url: /executions/exec_01a2b718-f058-74c5-a092-17daf768b8af
                          - text: View execution
                          - generic [ref=e165]: (Opens in a new tab)
                      - button "Dismiss" [ref=e166]
            - complementary [ref=e168]:
              - separator "Resize panel" [ref=e169]
              - generic [ref=e170]:
                - region "Render properties" [ref=e172]:
                  - generic [ref=e173]:
                    - img "Transform node" [ref=e174]
                    - generic [ref=e176]:
                      - generic [ref=e177]: Node name
                      - textbox "Node name" [ref=e178]: Render
                      - paragraph [ref=e179]: Markdown
                  - tablist "Node configuration" [ref=e180]:
                    - tab "Parameters" [selected] [ref=e181]
                    - tab "Settings" [ref=e182]
                  - tabpanel "Parameters" [ref=e183]:
                    - generic [ref=e184]:
                      - generic [ref=e185]:
                        - generic [ref=e186]:
                          - generic [ref=e187]: Mode*
                          - 'switch "Mode: expression mode" [ref=e190]':
                            - generic [aria-hidden] [ref=e191]: Fixed
                            - generic [aria-hidden] [ref=e192]: Expression
                        - combobox "Mode" [ref=e193]:
                          - generic "Markdown to HTML" [ref=e194]
                      - generic [ref=e195]:
                        - generic [ref=e196]:
                          - generic [ref=e197]:
                            - generic [ref=e198]: Markdown
                            - button "What is this for?" [ref=e199]
                          - 'switch "Markdown: expression mode" [ref=e202]':
                            - generic [aria-hidden] [ref=e203]: Fixed
                            - generic [aria-hidden] [ref=e204]: Expression
                        - textbox "Markdown" [active] [ref=e205]
                      - generic [ref=e206]:
                        - generic [ref=e207]:
                          - generic [ref=e208]:
                            - generic [ref=e209]: Destination key
                            - button "What is this for?" [ref=e210]
                          - 'switch "Destination key: expression mode" [ref=e213]':
                            - generic [aria-hidden] [ref=e214]: Fixed
                            - generic [aria-hidden] [ref=e215]: Expression
                        - textbox "Destination key" [ref=e216]: data
                      - group "Options" [ref=e217]:
                        - combobox "Add Options" [ref=e222]:
                          - generic "+ Add option" [ref=e223]
                    - generic [ref=e224]:
                      - paragraph [ref=e225]: Converts Markdown to HTML, or HTML to Markdown, and writes the result to a field.
                      - paragraph [ref=e226]: kilasflow.markdown@1
                - region "Last run of Render" [ref=e227]:
                  - heading [level=2] [ref=e228]:
                    - button "Last run Succeeded" [expanded] [ref=e229]:
                      - generic [ref=e231]: Last run
                      - generic [ref=e232]: Succeeded
                  - generic [ref=e235]:
                    - region "Input" [ref=e236]:
                      - generic [ref=e237]:
                        - heading "Input" [level=3] [ref=e238]
                        - generic [ref=e239]: 1 item
                        - generic [ref=e240]:
                          - generic [ref=e241]:
                            - generic [ref=e243]: Search Input
                            - textbox "Search Input" [ref=e244]:
                              - /placeholder: Search
                          - radiogroup "Display as" [ref=e245]:
                            - radio "Schema" [checked] [ref=e246]
                            - radio "Table" [ref=e247]
                            - radio "JSON" [ref=e248]
                      - list "Schema" [ref=e250]:
                        - listitem [ref=e251]:
                          - generic "[\"First name\"]" [ref=e252]:
                            - img "string" [ref=e253]
                            - generic [ref=e255]: First name
                            - generic [ref=e256]: Ani
                        - listitem [ref=e257]:
                          - generic "[\"No. HP\"]" [ref=e258]:
                            - img "string" [ref=e259]
                            - generic [ref=e261]: No. HP
                            - generic [ref=e262]: "0812"
                        - listitem [ref=e263]:
                          - generic "[\"Say \\\"hi\\\" [1]\"]" [ref=e264]:
                            - img "string" [ref=e265]
                            - generic [ref=e267]: Say "hi" [1]
                            - generic [ref=e268]: quoted
                        - listitem [ref=e269]:
                          - generic "order" [ref=e270]:
                            - img "object" [ref=e271]
                          - list [ref=e274]:
                            - listitem [ref=e275]:
                              - generic "order[\"Qty.\"]" [ref=e276]:
                                - img "number" [ref=e277]
                                - generic [ref=e279]: Qty.
                                - generic [ref=e280]: "3"
                            - listitem [ref=e281]:
                              - generic "order.id" [ref=e282]:
                                - img "number" [ref=e283]
                                - generic [ref=e285]: id
                                - generic [ref=e286]: "7"
                    - region "Output" [ref=e287]:
                      - generic [ref=e288]:
                        - heading "Output" [level=3] [ref=e289]
                        - generic [ref=e290]: 1 item
                        - generic [ref=e291]:
                          - generic [ref=e292]:
                            - generic [ref=e294]: Search Output
                            - textbox "Search Output" [ref=e295]:
                              - /placeholder: Search
                          - radiogroup "Display as" [ref=e296]:
                            - radio "Schema" [ref=e297]
                            - radio "Table" [checked] [ref=e298]
                            - radio "JSON" [ref=e299]
                      - table [ref=e301]:
                        - rowgroup [ref=e302]:
                          - row [ref=e303]:
                            - columnheader "#" [ref=e304]
                            - columnheader "First name" [ref=e305]
                            - columnheader "No. HP" [ref=e306]
                            - columnheader "Say \"hi\" [1]" [ref=e307]
                            - columnheader "data" [ref=e308]
                            - columnheader "order" [ref=e309]
                        - rowgroup [ref=e310]:
                          - row [ref=e311]:
                            - cell "1" [ref=e312]
                            - cell "Ani" [ref=e313]
                            - cell "0812" [ref=e314]
                            - cell "quoted" [ref=e315]
                            - cell "<h1 id=\"heading\"></h1>" [ref=e316]
                            - 'cell "{\"Qty.\":3,\"id\":7}" [ref=e317]'
                    - paragraph [ref=e318]: Dec 27, 10:43:14 AM · 0 ms
                - generic [ref=e319]:
                  - generic [ref=e321]: Unsaved changes
                  - button "Save workflow Ctrl+S" [ref=e322]:
                    - text: Save workflow
                    - generic [ref=e324]: Ctrl+S
  - region "Notifications alt+T"
```

# Test source

```ts
  16  | 		{
  17  | 			id: 'prepare',
  18  | 			name: 'Prepare',
  19  | 			type: 'kilasflow.jsCode',
  20  | 			typeVersion: 1,
  21  | 			position: { x: 240, y: 0 },
  22  | 			parameters: { mode: 'runOnceForAllItems', jsCode: "return [1, 2, 3].map((n) => ({ json: { n, label: 'row ' + n } }))" }
  23  | 		},
  24  | 		{
  25  | 			id: 'render',
  26  | 			name: 'Render',
  27  | 			type: 'kilasflow.markdown',
  28  | 			typeVersion: 1,
  29  | 			position: { x: 480, y: 0 },
  30  | 			parameters: { mode: 'markdownToHtml', markdown: { mode: 'expression', value: '# {{ $json.label }}' }, destinationKey: 'data' }
  31  | 		}
  32  | 	],
  33  | 	connections: [
  34  | 		{ id: 'c1', kind: 'main', source: { nodeId: 'manual', port: 'main' }, target: { nodeId: 'prepare', port: 'main' } },
  35  | 		{ id: 'c2', kind: 'main', source: { nodeId: 'prepare', port: 'main' }, target: { nodeId: 'render', port: 'main' } }
  36  | 	],
  37  | 	settings: {}
  38  | };
  39  | 
  40  | const canvas = (page: Page) => page.locator('[data-testid="workflow-canvas"]');
  41  | const node = (page: Page, id: string) => canvas(page).locator(`.svelte-flow__node[data-id="${id}"]`);
  42  | 
  43  | test('an expression previews its result for each item of the last run', async ({ page, server }) => {
  44  | 	const workflow = await createWorkflow(server.baseURL, DOCUMENT);
  45  | 	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
  46  | 	await expect(node(page, 'render')).toBeVisible();
  47  | 
  48  | 	// Before a run there is nothing to evaluate against, and the field says so.
  49  | 	await node(page, 'render').click();
  50  | 	const panel = page.getByRole('region', { name: 'Render properties' });
  51  | 	await expect(panel).toBeVisible();
  52  | 	await expect(panel.getByTestId('expression-result-unavailable')).toBeVisible();
  53  | 
  54  | 	await page.getByTestId('toolbar-run').click();
  55  | 	await expect(node(page, 'render').locator('[data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');
  56  | 
  57  | 	await node(page, 'render').click();
  58  | 	const result = panel.getByTestId('expression-result');
  59  | 	await expect(result).toContainText('Result 1/3:');
  60  | 	await expect(result.locator('output')).toHaveText('# row 1');
  61  | 
  62  | 	// Stepping picks another item of the run.
  63  | 	await result.getByRole('button', { name: 'Next item' }).click();
  64  | 	await expect(result).toContainText('Result 2/3:');
  65  | 	await expect(result.locator('output')).toHaveText('# row 2');
  66  | 	await result.getByRole('button', { name: 'Previous item' }).click();
  67  | 	await expect(result.locator('output')).toHaveText('# row 1');
  68  | 	await result.getByRole('button', { name: 'Next item' }).click();
  69  | 	await expect(result.locator('output')).toHaveText('# row 2');
  70  | 
  71  | 	// Typing changes the result once the typing pauses.
  72  | 	const markdown = panel.getByRole('combobox', { name: 'Markdown', exact: true });
  73  | 	await markdown.fill('{{ $json.n * 10 }}');
  74  | 	await expect(result.locator('output')).toHaveText('20');
  75  | 
  76  | 	// A broken template shows the server's reason instead of a value.
  77  | 	await markdown.fill('{{ $json.n + }}');
  78  | 	await expect(result.locator('output')).toHaveText(/^\[Error: .+\]$/);
  79  | 	await expect(result.locator('output')).toHaveClass(/text-destructive/);
  80  | 
  81  | 	// Text around the braces is kept as it is.
  82  | 	await markdown.fill('{{ $json.label }}!');
  83  | 	await expect(result.locator('output')).toHaveText('row 2!');
  84  | 
  85  | 	// The fields the node received are offered as completions.
  86  | 	await markdown.fill('{{ $json.');
  87  | 	await expect(panel.getByRole('listbox', { name: /suggestions/i }).getByRole('option', { name: /\$json\.label/ })).toBeVisible();
  88  | });
  89  | 
  90  | // "No. HP" and "First name" are ordinary names of a spreadsheet's columns: what
  91  | // the suggestions write for them has to read them.
  92  | test('a suggestion reads the field it names, whatever its name is', async ({ page, server }) => {
  93  | 	const row = { 'No. HP': '0812', 'First name': 'Ani', 'Say "hi" [1]': 'quoted', order: { 'Qty.': 3, id: 7 } };
  94  | 	const nodes = DOCUMENT.nodes.map((entry) =>
  95  | 		entry.id === 'prepare' ? { ...entry, parameters: { mode: 'runOnceForAllItems', jsCode: `return [{ json: ${JSON.stringify(row)} }]` } } : entry
  96  | 	);
  97  | 	const workflow = await createWorkflow(server.baseURL, { ...DOCUMENT, name: 'Suggested names', nodes });
  98  | 	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
  99  | 	await page.getByTestId('toolbar-run').click();
  100 | 	await expect(node(page, 'render').locator('[data-run-status]')).toHaveAttribute('data-run-status', 'succeeded');
  101 | 	await node(page, 'render').click();
  102 | 
  103 | 	const panel = page.getByRole('region', { name: 'Render properties' });
  104 | 	const markdown = panel.getByRole('combobox', { name: 'Markdown', exact: true });
  105 | 	const suggestions = panel.getByRole('listbox', { name: /suggestions/i }).getByRole('option');
  106 | 	const result = panel.getByTestId('expression-result').locator('output');
  107 | 	for (const [typed, picked, value] of [
  108 | 		['$json.', '$json["No. HP"]', '0812'],
  109 | 		['$json.no', '$json["No. HP"]', '0812'],
  110 | 		['$json.first', '$json["First name"]', 'Ani'],
  111 | 		['$json.say', '$json["Say \\"hi\\" [1]"]', 'quoted'],
  112 | 		['$json.order.q', '$json.order["Qty."]', '3'],
  113 | 		['$json.order.id', '$json.order.id', '7']
  114 | 	]) {
  115 | 		await markdown.fill('');
> 116 | 		await markdown.pressSequentially(`{{ ${typed}`);
      |                  ^ TimeoutError: locator.pressSequentially: Timeout 8000ms exceeded.
  117 | 		await suggestions.filter({ hasText: picked }).first().click();
  118 | 		await expect(markdown).toHaveValue(`{{ ${picked} }}`);
  119 | 		await expect(result).toHaveText(value);
  120 | 	}
  121 | });
  122 | 
```