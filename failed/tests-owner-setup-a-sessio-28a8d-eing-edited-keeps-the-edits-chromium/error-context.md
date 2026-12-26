# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: tests/owner-setup.spec.ts >> a session that ends while a workflow is being edited keeps the edits
- Location: tests/owner-setup.spec.ts:78:1

# Error details

```
Error: expect(received).toBeGreaterThanOrEqual(expected)

Expected: >= 4.5
Received:    1.4639706613142012
```

# Page snapshot

```yaml
- generic [ref=f2e2]:
  - generic [ref=f2e3]:
    - button "Skip to content" [ref=f2e4]
    - generic [ref=f2e5]:
      - complementary [ref=f2e6]:
        - generic [ref=f2e7]:
          - link "KilasFlow" [ref=f2e8] [cursor=pointer]:
            - /url: /app/workflows
            - generic [aria-hidden] [ref=f2e9]: K
          - button "Collapse sidebar" [expanded] [ref=f2e11]
        - navigation "Workspace navigation" [ref=f2e14]:
          - link "Overview" [ref=f2e15] [cursor=pointer]:
            - /url: /overview
          - link "Workflows" [ref=f2e17] [cursor=pointer]:
            - /url: /app/workflows
          - link "Executions" [ref=f2e19] [cursor=pointer]:
            - /url: /executions
          - link "Schedules" [ref=f2e21] [cursor=pointer]:
            - /url: /schedules
          - link "Credentials" [ref=f2e23] [cursor=pointer]:
            - /url: /credentials
          - link "Data tables" [ref=f2e25] [cursor=pointer]:
            - /url: /datastores
          - link "API" [ref=f2e27] [cursor=pointer]:
            - /url: /apis
          - link "Settings" [ref=f2e29] [cursor=pointer]:
            - /url: /settings
        - generic [ref=f2e31]:
          - button "Help" [ref=f2e32]
          - 'button "Theme: Dark" [ref=f2e34]':
            - generic [ref=f2e36]: Theme
            - generic [ref=f2e37]: Dark
          - combobox "Language" [ref=f2e38]:
            - generic "English" [ref=f2e39]
      - main [ref=f2e41]:
        - region "Workflow editor" [ref=f2e43]:
          - generic [ref=f2e44]:
            - link "All workflows" [ref=f2e45] [cursor=pointer]:
              - /url: /app/workflows
            - heading [level=1] [ref=f2e47]:
              - 'button "Rename workflow: Daily stock report" [ref=f2e48]': Daily stock report
            - button "Export as n8n JSON" [ref=f2e50]
            - generic [ref=f2e53]:
              - button "Add step" [ref=f2e54]
              - button "Undo" [ref=f2e57]
              - button "Redo" [disabled] [ref=f2e59]
              - button "Save" [ref=f2e61]
              - button "Test run" [ref=f2e64]
              - button "Execute" [ref=f2e67]
              - navigation "Workflow views" [ref=f2e69]:
                - link "Editor" [ref=f2e70] [cursor=pointer]:
                  - /url: ""
                - link "Executions" [ref=f2e71] [cursor=pointer]:
                  - /url: /app/workflows/wf_01a2b36b-93ef-76bb-8364-51a115fcc711/executions
              - button "Workflow settings" [ref=f2e72]
              - button "History" [ref=f2e74]
              - button "Keyboard shortcuts" [ref=f2e76]
            - generic [ref=f2e78]:
              - generic "Activate" [ref=f2e79]:
                - generic [ref=f2e80]: Inactive
                - switch "Workflow active" [disabled] [ref=f2e81]
              - generic [ref=f2e84]: Unsaved changes
            - generic [ref=f2e85]: Save your changes before activating this workflow.
            - generic [ref=f2e86]: Runs the canvas as it is, unsaved changes included, without saving.
          - alert [ref=f2e87]: "Save failed: This request needs an API key or a signed-in session."
          - paragraph [ref=f2e88]
          - paragraph [ref=f2e89]
          - generic [ref=f2e90]:
            - generic [ref=f2e92]:
              - application [ref=f2e93]:
                - group "Manual Trigger" [ref=f2e96]:
                  - generic [ref=f2e97]:
                    - generic:
                      - paragraph: Manual Trigger
                    - button "Manual Trigger output main" [ref=f2e101]
                    - button "Add a step after Manual Trigger" [ref=f2e103]
                - link "Svelte Flow attribution" [ref=f2e106] [cursor=pointer]:
                  - /url: https://svelteflow.dev/?utm_source=attribution
                  - text: Svelte Flow
                - generic [ref=f2e107]: Moved right
                - generic "Control Panel" [ref=f2e108]:
                  - button "Zoom In" [ref=f2e109] [cursor=pointer]
                  - button "Zoom Out" [ref=f2e111] [cursor=pointer]
                  - button "Fit View" [ref=f2e113] [cursor=pointer]
                  - button "Tidy up" [ref=f2e115] [cursor=pointer]
                - generic [ref=f2e118]:
                  - button "Execute step Manual Trigger" [ref=f2e119]
                  - button "Pin data of Manual Trigger" [ref=f2e121]
                  - button "Rename Manual Trigger" [ref=f2e124]
                  - button "Disable Manual Trigger" [ref=f2e126]
                  - button "Delete Manual Trigger" [ref=f2e128]
              - button "Execute workflow" [ref=f2e130]
              - generic:
                - generic:
                  - status
            - complementary [ref=f2e132]:
              - separator "Resize panel" [ref=f2e133]
              - generic [ref=f2e134]:
                - region "Manual Trigger properties" [ref=f2e136]:
                  - generic [ref=f2e137]:
                    - img "Triggers node" [ref=f2e138]
                    - generic [ref=f2e140]:
                      - generic [ref=f2e141]: Node name
                      - textbox "Node name" [ref=f2e142]: Manual Trigger
                      - paragraph [ref=f2e143]: Triggers
                  - tablist "Node configuration" [ref=f2e144]:
                    - tab "Parameters" [ref=f2e145]
                    - tab "Settings" [selected] [ref=f2e146]
                  - tabpanel "Settings" [ref=f2e147]:
                    - generic [ref=f2e148]:
                      - generic [ref=f2e149]:
                        - paragraph [ref=f2e150]: Node state
                        - generic [ref=f2e151]:
                          - generic [ref=f2e152]: Disabled
                          - switch "Disabled" [ref=f2e153]
                        - paragraph [ref=f2e154]: "A disabled node is skipped: a run passes its input items through without executing it."
                        - generic [ref=f2e155]: Notes
                        - textbox "Notes" [ref=f2e156]
                        - paragraph [ref=f2e157]: Documentation for this node. It is saved with the workflow.
                        - generic [ref=f2e158]:
                          - generic [ref=f2e159]: Display note in flow
                          - switch "Display note in flow" [ref=f2e160]
                        - paragraph [ref=f2e161]: Shows the note under the node on the canvas.
                      - generic [ref=f2e162]:
                        - generic [ref=f2e163]:
                          - generic [ref=f2e164]:
                            - generic [ref=f2e165]: On error
                            - button "What is this for?" [ref=f2e166]
                          - 'switch "On error: expression mode" [ref=f2e169]':
                            - generic [aria-hidden] [ref=f2e170]: Fixed
                            - generic [aria-hidden] [ref=f2e171]: Expression
                        - combobox "On error" [ref=f2e172]:
                          - generic "Stop workflow" [ref=f2e173]
                      - generic [ref=f2e175]:
                        - generic [ref=f2e176]: Retry on fail
                        - switch "Retry on fail" [ref=f2e178]
                      - generic [ref=f2e179]:
                        - generic [ref=f2e180]:
                          - generic [ref=f2e181]: Timeout (seconds)
                          - 'switch "Timeout (seconds): expression mode" [ref=f2e184]':
                            - generic [aria-hidden] [ref=f2e185]: Fixed
                            - generic [aria-hidden] [ref=f2e186]: Expression
                        - textbox "Timeout (seconds)" [ref=f2e187]: "0"
                      - generic [ref=f2e189]:
                        - generic [ref=f2e190]:
                          - generic [ref=f2e191]: Always output data
                          - button "What is this for?" [ref=f2e192]
                        - switch "Always output data" [ref=f2e194]
                    - generic [ref=f2e195]:
                      - paragraph [ref=f2e196]: Starts the workflow when you run it by hand.
                      - paragraph [ref=f2e197]: kilasflow.manual@1
                - generic [ref=f2e198]:
                  - generic [ref=f2e200]: Unsaved changes
                  - button "Save workflow Ctrl+S" [ref=f2e201]:
                    - text: Save workflow
                    - generic [ref=f2e203]: Ctrl+S
  - region "Notifications alt+T":
    - list:
      - listitem [ref=f2e204]:
        - generic [ref=f2e207]:
          - generic [ref=f2e208]: You were signed out
          - generic [ref=f2e209]: Your changes are still here. Sign in in a new tab, then come back and save.
        - button "Sign in" [ref=f2e210] [cursor=pointer]
```

# Test source

```ts
  1   | import { readFile } from 'node:fs/promises';
  2   | 
  3   | import type { Page } from '@playwright/test';
  4   | 
  5   | import { contrast, parseCssColor } from '../../web/src/lib/design-system/color';
  6   | import { expect, test } from '../fixtures';
  7   | import { deliver, mintWebhookWorkflows } from '../fixtures/live-backend';
  8   | import { usedWithoutSignIn } from '../helpers/owner';
  9   | import { manualWorkflowDocument } from '../helpers/seed';
  10  | import { startServer, type E2EServer } from '../helpers/server';
  11  | 
  12  | // Who owns a server: a new one asks its first visitor to create the owner
  13  | // account and answers nothing else until then; one that people used without a
  14  | // sign-in goes on working and invites them to. The Go tests hold the races, the
  15  | // databases and the API; these hold what a person meets in a browser.
  16  | 
  17  | const EMAIL = 'ayu@example.com';
  18  | const PASSWORD = 'correct horse battery';
  19  | 
  20  | /** The link the server printed for creating its owner. */
  21  | async function setupLink(server: E2EServer): Promise<string> {
  22  | 	const link = /http:\S+\/setup#[A-Z0-9-]+/.exec(await readFile(server.logPath, 'utf8'))?.[0];
  23  | 	if (!link) throw new Error('the server printed no setup link');
  24  | 	return link;
  25  | }
  26  | 
  27  | async function fillAccount(page: Page): Promise<void> {
  28  | 	await page.getByLabel('Email', { exact: true }).fill(EMAIL);
  29  | 	await page.getByLabel('Password', { exact: true }).fill(PASSWORD);
  30  | }
  31  | 
  32  | const create = (page: Page) => page.getByRole('button', { name: 'Create account', exact: true });
  33  | 
  34  | /** No request may carry the code anywhere but in the body that uses it. */
  35  | function watchForTheCode(page: Page, code: string): string[] {
  36  | 	const leaks: string[] = [];
  37  | 	page.on('request', (request) => {
  38  | 		if (request.url().includes(code)) leaks.push(request.url());
  39  | 		if (Object.values(request.headers()).some((value) => value.includes(code))) leaks.push(`a header of ${request.url()}`);
  40  | 	});
  41  | 	return leaks;
  42  | }
  43  | 
  44  | test('a new server asks its first visitor for the owner account, and everybody after them to sign in', async ({ page, browser }) => {
  45  | 	const server = await startServer({ signIn: 'auto' });
  46  | 	try {
  47  | 		expect((await fetch(`${server.baseURL}/api/v1/workflows`)).status).toBe(401);
  48  | 
  49  | 		await page.goto(server.baseURL);
  50  | 		await expect(page.getByRole('heading', { name: 'Create the owner account' })).toBeVisible();
  51  | 		// Only this computer can reach the server, so it asks for no code.
  52  | 		await expect(page.getByLabel('Setup code')).toHaveCount(0);
  53  | 
  54  | 		await page.getByLabel('Email', { exact: true }).fill(EMAIL);
  55  | 		await page.getByLabel('Password', { exact: true }).fill('short');
  56  | 		await create(page).click();
  57  | 		await expect(page.getByText('Use at least 8 characters.')).toBeVisible();
  58  | 
  59  | 		await page.getByLabel('Password', { exact: true }).fill(PASSWORD);
  60  | 		await create(page).click();
  61  | 		await expect(page).toHaveURL(/\/app\/workflows$/);
  62  | 		await page.goto(`${server.baseURL}/settings`);
  63  | 		await expect(page.getByText(EMAIL).first()).toBeVisible();
  64  | 
  65  | 		const other = await browser.newContext();
  66  | 		const visitor = await other.newPage();
  67  | 		await visitor.goto(`${server.baseURL}/setup`);
  68  | 		await expect(visitor).toHaveURL(/\/login/);
  69  | 		await fillAccount(visitor);
  70  | 		await visitor.getByRole('button', { name: 'Sign in', exact: true }).click();
  71  | 		await expect(visitor).toHaveURL(/\/app\/workflows$/);
  72  | 		await other.close();
  73  | 	} finally {
  74  | 		await server.close();
  75  | 	}
  76  | });
  77  | 
  78  | test('a session that ends while a workflow is being edited keeps the edits', async ({ page, context }) => {
  79  | 	const server = await startServer({ signIn: 'auto' });
  80  | 	try {
  81  | 		await page.goto(server.baseURL);
  82  | 		await fillAccount(page);
  83  | 		await create(page).click();
  84  | 		await expect(page).toHaveURL(/\/app\/workflows$/);
  85  | 		const made = await page.request.post(`${server.baseURL}/api/v1/workflows`, { data: manualWorkflowDocument('Daily stock report') });
  86  | 		expect(made.status()).toBe(201);
  87  | 		const { id } = (await made.json()) as { id: string };
  88  | 		await page.goto(`${server.baseURL}/app/workflows/${id}`);
  89  | 		const node = page.getByTestId('workflow-canvas').locator('.svelte-flow__node').first();
  90  | 		await node.click();
  91  | 		await page.keyboard.press('ArrowRight');
  92  | 		const header = page.locator('[data-workflow-editor] header');
  93  | 		await expect(header).toContainText('Unsaved changes');
  94  | 
  95  | 		await context.clearCookies();
  96  | 		await page.getByTestId('toolbar-save').click();
  97  | 		const notice = page.locator('[data-sonner-toast]').filter({ hasText: 'You were signed out' });
  98  | 		// What says that nothing is lost can be read, in the dark theme too.
  99  | 		const [text, back] = await notice.evaluate((toast) => [getComputedStyle(toast.querySelector('[data-description]')!).color, getComputedStyle(toast).backgroundColor]);
> 100 | 		expect(contrast(parseCssColor(text), parseCssColor(back))).toBeGreaterThanOrEqual(4.5);
      |                                                              ^ Error: expect(received).toBeGreaterThanOrEqual(expected)
  101 | 		const opened = context.waitForEvent('page');
  102 | 		await notice.getByRole('button', { name: 'Sign in' }).click();
  103 | 		const signIn = await opened;
  104 | 		await fillAccount(signIn);
  105 | 		await signIn.getByRole('button', { name: 'Sign in', exact: true }).click();
  106 | 		await expect(signIn).toHaveURL(/\/app\/workflows$/);
  107 | 		await signIn.close();
  108 | 
  109 | 		await expect(header).toContainText('Unsaved changes');
  110 | 		await page.getByTestId('toolbar-save').click();
  111 | 		await expect(header).toContainText('All changes saved');
  112 | 	} finally {
  113 | 		await server.close();
  114 | 	}
  115 | });
  116 | 
  117 | test('a server that was used without a sign-in keeps working and invites its owner', async ({ page }) => {
  118 | 	const before = await startServer();
  119 | 	const [hook] = await mintWebhookWorkflows(before.baseURL, 1, 'E2E Kept Workflow');
  120 | 	await before.close();
  121 | 	usedWithoutSignIn(before.dataDir);
  122 | 
  123 | 	const server = await startServer({ signIn: 'auto', dataDir: before.dataDir });
  124 | 	try {
  125 | 		await page.goto(`${server.baseURL}/app/workflows`);
  126 | 		await expect(page.getByRole('link', { name: 'E2E Kept Workflow 1' }).first()).toBeVisible();
  127 | 		const invitation = page.getByRole('complementary', { name: 'Create the owner account' });
  128 | 		await expect(invitation).toBeVisible();
  129 | 		await invitation.getByRole('link', { name: 'Create the owner account' }).click();
  130 | 
  131 | 		await expect(page.getByText('What changes when you create it')).toBeVisible();
  132 | 		// The server was in use, so its owner is not whoever comes first.
  133 | 		await fillAccount(page);
  134 | 		await create(page).click();
  135 | 		await expect(page.getByText("Enter the setup code from the server's log.")).toBeVisible();
  136 | 		await page.getByLabel('Setup code').fill('AAAA-AAAA-AAAA-AAAA');
  137 | 		await create(page).click();
  138 | 		await expect(page.getByText("That is not this server's setup code")).toBeVisible();
  139 | 
  140 | 		const link = await setupLink(server);
  141 | 		const code = link.split('#')[1];
  142 | 		const leaks = watchForTheCode(page, code);
  143 | 		await page.goto(link);
  144 | 		await expect(page.getByLabel('Setup code')).toHaveValue(code);
  145 | 		await expect(page).toHaveURL(`${server.baseURL}/setup`);
  146 | 		await fillAccount(page);
  147 | 		await create(page).click();
  148 | 		await expect(page).toHaveURL(/\/app\/workflows$/);
  149 | 		await expect(page.getByRole('link', { name: 'E2E Kept Workflow 1' }).first()).toBeVisible();
  150 | 		await expect(invitation).toHaveCount(0);
  151 | 		expect(leaks).toEqual([]);
  152 | 		expect(await readFile(server.logPath, 'utf8').then((log) => log.split(code).length - 1)).toBe(1);
  153 | 
  154 | 		// A client without a key is refused from now on, and the published
  155 | 		// webhook answers as it did.
  156 | 		expect((await fetch(`${server.baseURL}/api/v1/workflows`)).status).toBe(401);
  157 | 		expect((await deliver(server.baseURL, hook.url, { json: { text: 'still here' } })).status).toBe(200);
  158 | 	} finally {
  159 | 		await server.close();
  160 | 	}
  161 | });
  162 | 
  163 | test('a server with sign-in switched off invites nobody', async ({ page, server }) => {
  164 | 	await page.goto(`${server.baseURL}/app/workflows`);
  165 | 	await expect(page.getByRole('heading', { name: 'Workflows', exact: true })).toBeVisible();
  166 | 	await expect(page.getByRole('complementary', { name: 'Create the owner account' })).toHaveCount(0);
  167 | 	await page.goto(`${server.baseURL}/setup`);
  168 | 	await expect(page).toHaveURL(/\/app\/workflows$/);
  169 | });
  170 | 
```