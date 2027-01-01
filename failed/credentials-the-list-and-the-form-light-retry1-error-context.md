# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: credentials.spec.ts >> the list and the form
- Location: docs-pictures/credentials.spec.ts:5:1

# Error details

```
TimeoutError: locator.click: Timeout 10000ms exceeded.
Call log:
  - waiting for getByRole('option', { name: /Bearer/ }).first()

```

# Page snapshot

```yaml
- generic:
  - generic:
    - generic:
      - button "Skip to content"
      - generic:
        - complementary:
          - generic:
            - link "KilasFlow":
              - /url: /app/workflows
              - generic [aria-hidden]: K
            - button "Collapse sidebar" [expanded]
          - generic:
            - navigation "Workspace navigation":
              - link "Overview":
                - /url: /overview
              - link "Workflows":
                - /url: /app/workflows
              - link "Executions":
                - /url: /executions
              - link "Schedules":
                - /url: /schedules
              - link "Credentials":
                - /url: ""
              - link "Data tables":
                - /url: /datastores
              - link "API":
                - /url: /apis
              - link "Settings":
                - /url: /settings
          - generic:
            - button "Help"
            - 'button "Theme: Light"':
              - generic: Theme
              - generic: Light
            - combobox "Language":
              - generic "English"
        - generic:
          - generic:
            - navigation "Breadcrumb":
              - list:
                - listitem: Credentials
          - main:
            - generic:
              - generic:
                - generic:
                  - heading "Credentials" [level=1]
                  - paragraph: Secrets are encrypted before storage and never returned once saved. Scope a credential to the hosts it may be sent to.
                - generic:
                  - button "New credential"
              - generic:
                - list "Credentials":
                  - listitem:
                    - generic:
                      - paragraph:
                        - generic: OpenAI
                      - paragraph: OpenAI · api.openai.com
                    - generic:
                      - button "Edit OpenAI"
                      - button "Actions for OpenAI"
                  - listitem:
                    - generic:
                      - paragraph:
                        - generic: Shop bot
                      - paragraph: Telegram · api.telegram.org
                    - generic:
                      - button "Edit Shop bot"
                      - button "Actions for Shop bot"
    - region "Notifications alt+T"
  - dialog "New credential" [ref=e2]:
    - generic [ref=e3]:
      - heading "New credential" [level=2] [ref=e4]
      - generic [ref=e5]: Values are encrypted before they are stored.
    - generic [ref=e6]:
      - generic [ref=e7]:
        - generic [ref=e8]: Name*
        - textbox "Name" [required] [ref=e9]:
          - /placeholder: e.g. Partner API
      - generic [ref=e10]:
        - generic [ref=e11]: Type
        - generic [ref=e12]:
          - combobox "Type" [expanded] [active] [ref=e13]: Airtable Personal Access Tokenbearer
          - button "Show all types" [ref=e14]
        - paragraph [ref=e16]: An Airtable personal access token, sent as a bearer token to Airtable's REST API.
      - generic [ref=e17]:
        - generic [ref=e18]: Access token*
        - textbox "Access token" [required] [ref=e19]
        - paragraph [ref=e20]: Create one at airtable.com/create/tokens with the data.records:read and data.records:write scopes (and schema.bases:read for the base, table and column pickers), and grant it the bases the workflow uses.
      - generic [ref=e21]:
        - generic [ref=e22]: Allowed hosts
        - textbox "Allowed hosts" [ref=e23]:
          - /placeholder: api.airtable.com
        - paragraph [ref=e24]: Comma separated. Leave empty to allow only api.airtable.com.
      - generic [ref=e25]:
        - button "Test" [ref=e26]
        - button "Cancel" [ref=e27]
        - button "Save credential" [ref=e28]
    - button "Close" [ref=e29]
  - listbox [ref=e32]:
    - paragraph [ref=e33]: No type matches
```

# Test source

```ts
  1  | import { APP, expect, field, flow, node, panel, shoot, test, tile } from './kit';
  2  | 
  3  | // concepts/credentials.
  4  | 
  5  | test('the list and the form', async ({ app, page }) => {
  6  | 	await app.credential('OpenAI', 'openAiApi', { apiKey: 'sk-sample' });
  7  | 	await app.credential('Shop bot', 'telegramApi', { accessToken: '123:sample' });
  8  | 	await page.goto(`${APP}/credentials`);
  9  | 	const create = page.getByRole('button', { name: 'New credential' });
  10 | 	await expect(page.getByText('Shop bot')).toBeVisible();
  11 | 	await shoot(page, 'credentials', { of: { x: 0, y: 0, width: 1200, height: 250 }, pad: 0, marks: [page.getByRole('link', { name: 'Credentials' }).first(), create] });
  12 | 	await create.click();
  13 | 	const dialog = page.getByRole('dialog');
  14 | 	await dialog.getByRole('combobox', { name: 'Type', exact: true }).click();
  15 | 	await page.keyboard.type('bearer');
> 16 | 	await page.getByRole('option', { name: /Bearer/ }).first().click();
     |                                                             ^ TimeoutError: locator.click: Timeout 10000ms exceeded.
  17 | 	await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('Shop API');
  18 | 	await dialog.getByLabel('Token').fill('sample-token');
  19 | 	const hosts = dialog.getByLabel('Allowed hosts');
  20 | 	await hosts.fill('api.kopikilas.example');
  21 | 	await shoot(page, 'credential-form', { of: dialog, pad: 0, marks: [hosts, dialog.getByRole('button', { name: 'Save credential' })] });
  22 | });
  23 | 
  24 | test('Google', async ({ page, app }) => {
  25 | 	await page.goto(`${APP}/credentials`);
  26 | 	await page.getByRole('button', { name: 'New credential' }).first().click();
  27 | 	const dialog = page.getByRole('dialog');
  28 | 	await dialog.getByRole('combobox', { name: 'Type', exact: true }).click();
  29 | 	await page.keyboard.type('google sheets');
  30 | 	await page.getByRole('option', { name: 'Google Sheets OAuth2', exact: false }).first().click();
  31 | 	await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('Google Sheets');
  32 | 	await dialog.getByLabel('Client ID').fill('1234567890-sample.apps.googleusercontent.com');
  33 | 	await dialog.getByLabel('Client secret').fill('sample-secret');
  34 | 	await shoot(page, 'credential-google', {
  35 | 		of: dialog,
  36 | 		pad: 0,
  37 | 		marks: [dialog.getByTestId('oauth-redirect-url'), [dialog.getByLabel('Client ID'), dialog.getByLabel('Client secret')], dialog.getByRole('button', { name: 'Connect with Google' })].map((at) => ({ at }))
  38 | 	});
  39 | 	void app;
  40 | });
  41 | 
  42 | test('on a node', async ({ app, page }) => {
  43 | 	await app.credential('Shop bot', 'telegramApi', { accessToken: '123:sample' });
  44 | 	await app.open(flow('Tell the team', [{ ...node('send', 'Telegram', 'x', 0, 0, { resource: 'message', operation: 'sendMessage', chatId: '-100200300', text: 'A new order came in' }), type: 'pack.telegram' }]));
  45 | 	await tile(page, 'send').click();
  46 | 	const select = page.getByTestId('credential-select').first();
  47 | 	await select.click();
  48 | 	await shoot(page, 'credential-picker', { of: panel(page), pad: 0, marks: [select, page.getByRole('option', { name: /New .* credential/ })] });
  49 | });
  50 | 
  51 | test('predefined type', async ({ app, page }) => {
  52 | 	await app.credential('Notion', 'notionApi', { apiKey: 'sample' });
  53 | 	await app.open(flow('Read pages', [node('call', 'HTTP Request', 'httpRequest', 0, 0, { method: 'GET', url: 'https://api.notion.com/v1/users', authentication: 'predefinedCredentialType', nodeCredentialType: 'notionApi' })]));
  54 | 	await tile(page, 'call').click();
  55 | 	await shoot(page, 'credential-predefined', { of: panel(page), pad: 0, marks: [field(page, 'authentication'), field(page, 'nodeCredentialType')] });
  56 | });
  57 | 
```