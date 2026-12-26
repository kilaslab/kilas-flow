# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: tests/credential-form.spec.ts >> a failed test stays with the credential it was made for
- Location: tests/credential-form.spec.ts:249:1

# Error details

```
Error: expect(locator).toHaveCount(expected) failed

Locator:  getByRole('dialog').getByRole('status').filter({ hasText: 'failed' })
Expected: 0
Received: 1
Timeout:  10000ms

Call log:
  - Expect "toHaveCount" getByRole('dialog').getByRole('status').filter({ hasText: 'failed' }) with timeout 10000ms
  - waiting for getByRole('dialog').getByRole('status').filter({ hasText: 'failed' })
    24 × locator resolved to 1 element
       - unexpected value "1"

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
            - 'button "Theme: Dark"':
              - generic: Theme
              - generic: Dark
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
                        - generic: E2E Other
                      - paragraph: HTTP Header Auth · Any host
                    - generic:
                      - button "Edit E2E Other"
                      - button "Actions for E2E Other"
                  - listitem:
                    - generic:
                      - paragraph:
                        - generic: E2E Unreachable
                      - paragraph: PostgreSQL · Any host
                    - generic:
                      - button "Edit E2E Unreachable"
                      - button "Actions for E2E Unreachable"
    - region "Notifications alt+T"
  - dialog "Edit credential" [ref=e2]:
    - generic [ref=e3]:
      - heading "Edit credential" [level=2] [ref=e4]
      - generic [ref=e5]: Leave a secret field untouched to keep its stored value.
    - generic [ref=e6]:
      - generic [ref=e7]:
        - generic [ref=e8]: Name*
        - textbox "Name" [active] [required] [ref=e9]:
          - /placeholder: e.g. Partner API
          - text: E2E Other
      - generic [ref=e10]:
        - generic [ref=e11]: Type
        - generic [ref=e12]:
          - combobox "Type" [disabled]: HTTP Header Auth
          - button "Show all types" [disabled]
        - paragraph [ref=e13]: Sends a fixed header, for example an API key.
      - generic [ref=e14]:
        - generic [ref=e15]: Header name*
        - textbox "Header name" [required] [ref=e16]: X-Key
      - generic [ref=e17]:
        - generic [ref=e18]: Header value*
        - textbox "Header value" [required] [ref=e19]:
          - /placeholder: Stored — type to replace
      - generic [ref=e20]:
        - generic [ref=e21]: Allowed hosts
        - textbox "Allowed hosts" [ref=e22]:
          - /placeholder: api.partner.test, *.eu.partner.test
        - paragraph [ref=e23]: Comma separated. Leave empty to allow any host.
      - status [ref=e24]: "Test failed — database target is not allowed: postgres host \"db.example.test\" is not allowed: request target is not allowed: host \"db.example.test\" is not in the allowed list"
      - generic [ref=e25]:
        - button "Cancel" [ref=e26]
        - button "Save credential" [ref=e27]
    - button "Close" [ref=e28]
```

# Test source

```ts
  162 | 	await expect(errorOf('value')).toHaveText('Enter Header value.');
  163 | 	await expect(dialog.getByRole('alert')).toHaveCount(0);
  164 | 
  165 | 	// Editing a field clears that field's error and no other.
  166 | 	await name.fill('E2E Header');
  167 | 	await expect(dialog.locator('#credential-name-error')).toHaveCount(0);
  168 | 	await expect(name).not.toHaveAttribute('aria-invalid', 'true');
  169 | 	await expect(errorOf('name')).toBeVisible();
  170 | 	await headerName.fill('X-Api-Key');
  171 | 	await expect(errorOf('name')).toHaveCount(0);
  172 | 	await expect(errorOf('value')).toBeVisible();
  173 | 
  174 | 	// The server's refusal lands in the same place. The mask the API shows
  175 | 	// for a stored secret is a value only the server refuses: a new
  176 | 	// credential has nothing stored for it to stand for.
  177 | 	await headerValue.fill('••••••••');
  178 | 	await expect(errorOf('value')).toHaveCount(0);
  179 | 	await save.click();
  180 | 	await expect(errorOf('value')).toContainText('Header value holds the redaction placeholder');
  181 | 	await expect(headerValue).toBeFocused();
  182 | 	await expect(headerValue).toHaveAttribute('aria-invalid', 'true');
  183 | 	await expect(headerValue).toHaveAttribute('aria-describedby', /credential-field-value-error/);
  184 | 	await expect(dialog.getByRole('alert')).toHaveCount(0);
  185 | 	await expect(dialog).not.toContainText(/\d{3} —/);
  186 | 	await expect(dialog).not.toContainText('credential field');
  187 | 	await headerValue.fill('secret');
  188 | 	await expect(dialog.locator('[data-field-error]')).toHaveCount(0);
  189 | 
  190 | 	// A refusal only the server can make, about a field that is not one of
  191 | 	// the type's own: a SQLite credential names a file and takes no hosts.
  192 | 	await pickType(page, dialog, 'SQLite file');
  193 | 	await dialog.getByRole('textbox', { name: 'File path', exact: true }).fill('e2e.db');
  194 | 	const hosts = dialog.getByRole('textbox', { name: 'Allowed hosts', exact: true });
  195 | 	await hosts.fill('db.partner.test');
  196 | 	await save.click();
  197 | 	await expect(dialog.locator('#credential-domains-error')).toContainText('Allowed hosts must be empty for a SQLite credential');
  198 | 	await expect(hosts).toBeFocused();
  199 | 	await expect(dialog.getByRole('alert')).toHaveCount(0);
  200 | 	await hosts.fill('');
  201 | 	await expect(dialog.locator('#credential-domains-error')).toHaveCount(0);
  202 | 	await save.click();
  203 | 	await expect(dialog).toBeHidden();
  204 | 	await expect(page.getByRole('main').getByRole('listitem').filter({ hasText: 'E2E Header' })).toBeVisible();
  205 | });
  206 | 
  207 | // The JWT form asked for a passphrase and both PEM keys whatever the key type.
  208 | test('the JWT form shows the key fields of the chosen key type only', async ({ page, server }) => {
  209 | 	await page.goto(`${server.baseURL}/credentials`);
  210 | 	await page.getByRole('button', { name: 'New credential' }).click();
  211 | 	const dialog = page.getByRole('dialog');
  212 | 	await pickType(page, dialog, 'JWT Auth');
  213 | 	const field = (key: string) => dialog.locator(`[data-credential-field="${key}"]`);
  214 | 	const keyType = dialog.getByRole('combobox', { name: 'Key type', exact: true });
  215 | 
  216 | 	await expect(keyType).toHaveAttribute('data-value', 'passphrase');
  217 | 	await expect(field('secret')).toBeVisible();
  218 | 	await expect(field('publicKey')).toHaveCount(0);
  219 | 	await expect(field('privateKey')).toHaveCount(0);
  220 | 
  221 | 	await pick(page, keyType, 'PEM key');
  222 | 	await expect(keyType).toHaveAttribute('data-value', 'pemKey');
  223 | 	await expect(field('secret')).toHaveCount(0);
  224 | 	await expect(field('publicKey')).toBeVisible();
  225 | 	await expect(field('privateKey')).toBeVisible();
  226 | 	await expect(field('algorithm')).toBeVisible();
  227 | });
  228 | 
  229 | // A stored credential can hold a mode the list does not name, from when the
  230 | // field was free text; opening and saving it must not change the mode.
  231 | test('a stored value outside the options survives an edit', async ({ page, server }) => {
  232 | 	await createCredential(server.baseURL, {
  233 | 		name: 'E2E Legacy Postgres',
  234 | 		type: 'postgres',
  235 | 		fields: { host: 'db.example.test', database: 'app', user: 'ada', password: 'hunter2', sslMode: 'prefer' }
  236 | 	});
  237 | 	await page.goto(`${server.baseURL}/credentials`);
  238 | 	await page.getByRole('main').getByRole('listitem').filter({ hasText: 'E2E Legacy Postgres' }).getByRole('button', { name: 'Edit' }).click();
  239 | 	const dialog = page.getByRole('dialog');
  240 | 	const sslMode = dialog.getByRole('combobox', { name: 'SSL mode', exact: true });
  241 | 	await expect(sslMode).toHaveAttribute('data-value', 'prefer');
  242 | 	await expect(sslMode).toHaveText('prefer (saved value)');
  243 | 	await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('E2E Legacy Postgres renamed');
  244 | 	await dialog.getByRole('button', { name: 'Save credential' }).click();
  245 | 	await expect(dialog).toBeHidden();
  246 | 	expect((await credentialFields(server.baseURL, 'E2E Legacy Postgres renamed')).sslMode).toBe('prefer');
  247 | });
  248 | 
  249 | test('a failed test stays with the credential it was made for', async ({ page, server }) => {
  250 | 	await createCredential(server.baseURL, { name: 'E2E Unreachable', type: 'postgres', fields: { host: 'db.example.test', database: 'app', user: 'ada', password: 'hunter2' } });
  251 | 	await createCredential(server.baseURL, { name: 'E2E Other', type: 'httpHeaderAuth', fields: { name: 'X-Key', value: 'k' } });
  252 | 	await page.goto(`${server.baseURL}/credentials`);
  253 | 	const edit = (name: string) => page.getByRole('main').getByRole('listitem').filter({ hasText: name }).getByRole('button', { name: 'Edit' }).click();
  254 | 	const dialog = page.getByRole('dialog');
  255 | 	await edit('E2E Unreachable');
  256 | 	await dialog.getByRole('button', { name: 'Test' }).click();
  257 | 	const failed = dialog.getByRole('status').filter({ hasText: 'failed' });
  258 | 	await expect(failed).toBeVisible({ timeout: 30_000 });
  259 | 	await dialog.getByRole('button', { name: 'Cancel' }).click();
  260 | 	await edit('E2E Other');
  261 | 	await expect(dialog.getByRole('textbox', { name: 'Name', exact: true })).toHaveValue('E2E Other');
> 262 | 	await expect(failed).toHaveCount(0);
      |                       ^ Error: expect(locator).toHaveCount(expected) failed
  263 | });
  264 | 
```