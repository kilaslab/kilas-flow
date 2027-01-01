import { APP, expect, field, flow, node, panel, shoot, snug, test, tile } from './kit';

// concepts/credentials.

test('the list and the form', async ({ app, page }) => {
	await app.credential('OpenAI', 'openAiApi', { apiKey: 'sk-sample' });
	await app.credential('Shop bot', 'telegramApi', { accessToken: '123:sample' });
	await page.setViewportSize({ width: 1040, height: 800 });
	await page.goto(`${APP}/credentials`);
	const create = page.getByRole('button', { name: 'New credential' });
	await expect(page.getByText('Shop bot')).toBeVisible();
	await shoot(page, 'credentials', { of: { x: 0, y: 0, width: 1040, height: 250 }, pad: 0, marks: [page.getByRole('link', { name: 'Credentials' }).first(), create] });
	await create.click();
	const dialog = page.getByRole('dialog');
	await dialog.getByRole('combobox', { name: 'Type', exact: true }).fill('bearer');
	await page.getByRole('option', { name: /Bearer/ }).first().click();
	await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('Shop API');
	await dialog.getByLabel('Token').fill('sample-token');
	const hosts = dialog.getByLabel('Allowed hosts');
	await hosts.fill('api.kopikilas.example');
	await shoot(page, 'credential-form', { of: dialog, pad: 0, marks: [hosts, dialog.getByRole('button', { name: 'Save credential' })] });
});

test('Google', async ({ page, app }) => {
	await page.goto(`${APP}/credentials`);
	await page.getByRole('button', { name: 'New credential' }).first().click();
	const dialog = page.getByRole('dialog');
	await dialog.getByRole('combobox', { name: 'Type', exact: true }).fill('google sheets');
	await page.getByRole('option', { name: 'Google Sheets OAuth2', exact: false }).first().click();
	await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('Google Sheets');
	await dialog.getByLabel('Client ID').fill('1234567890-sample.apps.googleusercontent.com');
	await dialog.getByLabel('Client secret').fill('sample-secret');
	await shoot(page, 'credential-google', {
		of: dialog,
		pad: 0,
		marks: [dialog.getByTestId('oauth-redirect-url'), [dialog.getByLabel('Client ID'), dialog.getByLabel('Client secret')], dialog.getByRole('button', { name: 'Connect with Google' })].map((at) => ({ at }))
	});
	void app;
});

test('on a node', async ({ app, page }) => {
	await app.credential('Shop bot', 'telegramApi', { accessToken: '123:sample' });
	await app.open(flow('Tell the team', [{ ...node('send', 'Telegram', 'x', 0, 0, { resource: 'message', operation: 'sendMessage', chatId: '-100200300', text: 'A new order came in' }), type: 'pack.telegram' }]));
	await tile(page, 'send').click();
	const select = page.getByTestId('credential-select').first();
	await select.click();
	await shoot(page, 'credential-picker', { of: await snug(panel(page), field(page, 'text')), pad: 0, marks: [select, page.getByRole('option', { name: /New .* credential/ })] });
});

test('predefined type', async ({ app, page }) => {
	await app.credential('Notion', 'notionApi', { apiKey: 'sample' });
	await app.open(flow('Read pages', [node('call', 'HTTP Request', 'httpRequest', 0, 0, { method: 'GET', url: 'https://api.notion.com/v1/users', authentication: 'predefinedCredentialType', nodeCredentialType: 'notionApi' })]));
	await tile(page, 'call').click();
	const fieldNamed = (name: string) => panel(page).locator('[data-field]').filter({ has: page.getByText(name, { exact: true }) }).first();
	await shoot(page, 'credential-predefined', { of: await snug(panel(page), page.getByTestId('credential-select').first()), pad: 0, marks: [fieldNamed('Authentication'), fieldNamed('Credential type')] });
});
