import { test, expect } from '../fixtures';
import { createCredential } from '../helpers/seed';

// A spec of its own: the closest one, google-oauth.spec.ts, opens the
// credential form only for the Google Connect flow, on a type with no select,
// number or JSON field.

async function credentialFields(baseURL: string, name: string): Promise<Record<string, string>> {
	const response = await fetch(`${baseURL}/api/v1/credentials?limit=500`);
	const rows = (await response.json()) as { name: string; fields: Record<string, string> }[];
	const found = rows.find((row) => row.name === name);
	if (!found) throw new Error(`credential ${name} was not saved`);
	return found.fields;
}

// FEAT-wcr6en: the form renders the control each field's kind names, and what
// it saves is still a string per field.
test('the credential form renders selects, number inputs and switches', async ({ page, server }) => {
	await page.goto(`${server.baseURL}/credentials`);
	await page.getByRole('button', { name: 'New credential' }).click();
	const dialog = page.getByRole('dialog');

	await dialog.getByLabel('Type').selectOption({ label: 'PostgreSQL' });
	const sslMode = dialog.getByLabel('SSL mode');
	await expect(sslMode).toHaveJSProperty('tagName', 'SELECT');
	await expect(sslMode).toHaveValue('verify-full');
	await expect(sslMode.locator('option')).toHaveText([
		'Verify certificate and host (verify-full)',
		'Verify certificate (verify-ca)',
		'Encrypt without verifying (require)',
		'Off (disable)'
	]);
	await expect(dialog.getByRole('spinbutton', { name: 'Port' })).toHaveAttribute('type', 'number');

	// Saving with a required field empty names the field, on the field.
	await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('E2E Postgres');
	await dialog.getByRole('button', { name: 'Save credential' }).click();
	const host = dialog.getByRole('textbox', { name: 'Host', exact: true });
	await expect(host).toBeFocused();
	await expect(host).toHaveAttribute('aria-invalid', 'true');
	await expect(dialog.getByRole('alert').filter({ hasText: 'Enter Host.' })).toBeVisible();

	await host.fill('db.example.test');
	await dialog.getByRole('spinbutton', { name: 'Port' }).fill('6543');
	await dialog.getByRole('textbox', { name: 'Database', exact: true }).fill('app');
	await dialog.getByRole('textbox', { name: 'User', exact: true }).fill('ada');
	await dialog.locator('#credential-field-password').fill('hunter2');
	await sslMode.selectOption('require');
	await dialog.getByRole('button', { name: 'Save credential' }).click();
	await expect(dialog).toBeHidden();

	// The port is stored as the string it always was, not as a number.
	const stored = await credentialFields(server.baseURL, 'E2E Postgres');
	expect(stored.port).toBe('6543');
	expect(stored.sslMode).toBe('require');

	// A boolean field is a switch that stores "true" or "false".
	await page.getByRole('button', { name: 'New credential' }).click();
	await dialog.getByLabel('Type').selectOption({ label: 'Redis' });
	const ssl = dialog.getByRole('switch', { name: 'SSL', exact: true });
	await expect(ssl).toHaveAttribute('aria-checked', 'false');
	await ssl.click();
	await expect(ssl).toHaveAttribute('aria-checked', 'true');
	await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('E2E Redis');
	await dialog.getByRole('textbox', { name: 'Host', exact: true }).fill('cache.example.test');
	await dialog.getByRole('button', { name: 'Save credential' }).click();
	await expect(dialog).toBeHidden();
	const redis = await credentialFields(server.baseURL, 'E2E Redis');
	expect(redis.ssl).toBe('true');
	expect(redis.port).toBe('6379');
});

test('HTTP Custom Auth JSON is a readable editor that refuses invalid JSON', async ({ page, server }) => {
	await page.goto(`${server.baseURL}/credentials`);
	await page.getByRole('button', { name: 'New credential' }).click();
	const dialog = page.getByRole('dialog');
	await dialog.getByLabel('Type').selectOption({ label: 'HTTP Custom Auth' });
	await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('E2E Custom');

	// A multi-line code editor, not a masked single line.
	const editor = dialog.locator('[data-credential-field="json"] .cm-content');
	await expect(editor).toBeVisible();
	await expect(editor).toHaveAttribute('aria-label', 'JSON');
	await expect(dialog.locator('[data-credential-field="json"] input[type="password"]')).toHaveCount(0);

	await editor.click();
	await page.keyboard.type('{"headers": ');
	await dialog.getByRole('button', { name: 'Save credential' }).click();
	await expect(dialog.getByRole('alert').filter({ hasText: 'This is not valid JSON' })).toBeVisible();
	await expect(dialog).toBeVisible();

	await editor.click();
	await page.keyboard.press('ControlOrMeta+A');
	await page.keyboard.insertText('{"headers":{"X-Api-Key":"abc"}}');
	await expect(dialog.getByRole('alert')).toHaveCount(0);
	await dialog.getByRole('button', { name: 'Save credential' }).click();
	await expect(dialog).toBeHidden();

	// The template is a secret: it is stored, never sent back, and the editor
	// says so instead of showing it.
	const stored = await credentialFields(server.baseURL, 'E2E Custom');
	expect(stored.json).toBe('••••••••');
	await page.getByRole('listitem').filter({ hasText: 'E2E Custom' }).getByRole('button', { name: 'Edit' }).click();
	await expect(dialog.getByText('A value is stored and is not shown.')).toBeVisible();
});

// A stored credential can hold a mode the list does not name, from when the
// field was free text; opening and saving it must not change the mode.
test('a stored value outside the options survives an edit', async ({ page, server }) => {
	await createCredential(server.baseURL, {
		name: 'E2E Legacy Postgres',
		type: 'postgres',
		fields: { host: 'db.example.test', database: 'app', user: 'ada', password: 'hunter2', sslMode: 'prefer' }
	});
	await page.goto(`${server.baseURL}/credentials`);
	await page.getByRole('listitem').filter({ hasText: 'E2E Legacy Postgres' }).getByRole('button', { name: 'Edit' }).click();
	const dialog = page.getByRole('dialog');
	await expect(dialog.getByLabel('SSL mode')).toHaveValue('prefer');
	await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('E2E Legacy Postgres renamed');
	await dialog.getByRole('button', { name: 'Save credential' }).click();
	await expect(dialog).toBeHidden();
	expect((await credentialFields(server.baseURL, 'E2E Legacy Postgres renamed')).sslMode).toBe('prefer');
});
