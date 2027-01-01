import type { Locator, Page } from '@playwright/test';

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

/**
 * Picks `option` in one of the form's styled selects (FEAT-f3hx3a): the
 * trigger opens the list and a click picks. The list is portalled to the end
 * of the body, outside the dialog, so the option is found on the page.
 */
async function pick(page: Page, trigger: Locator, option: string): Promise<void> {
	await trigger.click();
	await page.getByRole('option', { name: option, exact: true }).click();
	await expect(page.getByRole('listbox')).toBeHidden();
	await expect(trigger).toHaveText(option);
}

/** Finds a credential type by typing: a combobox named exactly "Type", not "Key type". */
async function pickType(page: Page, dialog: Locator, type: string): Promise<void> {
	const field = dialog.getByRole('combobox', { name: 'Type', exact: true });
	await field.fill(type.toLowerCase());
	await page.getByRole('option', { name: type, exact: true }).click();
	await expect(page.getByRole('listbox')).toBeHidden();
	await expect(field).toHaveValue(type);
}

// FEAT-wcr6en: the form renders the control each field's kind names, and what
// it saves is still a string per field.
test('the credential form renders selects, number inputs and switches', async ({ page, server }) => {
	await page.goto(`${server.baseURL}/credentials`);
	await page.getByRole('button', { name: 'New credential' }).click();
	const dialog = page.getByRole('dialog');

	await pickType(page, dialog, 'PostgreSQL');
	// A styled select (FEAT-f3hx3a): a combobox the label names, its value on
	// data-value, its options in a list that opens from it.
	const sslMode = dialog.getByRole('combobox', { name: 'SSL mode', exact: true });
	await expect(sslMode).toHaveAttribute('data-value', 'verify-full');
	await expect(sslMode).toHaveText('Verify certificate and host (verify-full)');
	await sslMode.click();
	await expect(page.getByRole('listbox').getByRole('option')).toHaveText([
		'Verify certificate and host (verify-full)',
		'Verify certificate (verify-ca)',
		'Encrypt without verifying (require)',
		'Off (disable)'
	]);
	// Picking the shown option closes the list and changes nothing.
	await page.getByRole('option', { name: 'Verify certificate and host (verify-full)', exact: true }).click();
	await expect(page.getByRole('listbox')).toBeHidden();
	await expect(sslMode).toHaveAttribute('data-value', 'verify-full');
	await expect(dialog.getByRole('spinbutton', { name: 'Port' })).toHaveAttribute('type', 'number');

	// Saving with a required field empty names the field, on the field.
	await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('E2E Postgres');
	await dialog.getByRole('button', { name: 'Save credential' }).click();
	const host = dialog.getByRole('textbox', { name: 'Host', exact: true });
	await expect(host).toBeFocused();
	await expect(host).toHaveAttribute('aria-invalid', 'true');
	await expect(dialog.locator('#credential-field-host-error')).toHaveText('Enter Host.');

	await host.fill('db.example.test');
	await dialog.getByRole('spinbutton', { name: 'Port' }).fill('6543');
	await dialog.getByRole('textbox', { name: 'Database', exact: true }).fill('app');
	await dialog.getByRole('textbox', { name: 'User', exact: true }).fill('ada');
	await dialog.locator('#credential-field-password').fill('hunter2');
	await pick(page, sslMode, 'Encrypt without verifying (require)');
	await expect(sslMode).toHaveAttribute('data-value', 'require');
	await dialog.getByRole('button', { name: 'Save credential' }).click();
	await expect(dialog).toBeHidden();

	// The port is stored as the string it always was, not as a number.
	const stored = await credentialFields(server.baseURL, 'E2E Postgres');
	expect(stored.port).toBe('6543');
	expect(stored.sslMode).toBe('require');

	// A boolean field is a switch that stores "true" or "false".
	await page.getByRole('button', { name: 'New credential' }).click();
	await pickType(page, dialog, 'Redis');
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
	await pickType(page, dialog, 'HTTP Custom Auth');
	await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('E2E Custom');

	// A multi-line code editor, not a masked single line.
	const editor = dialog.locator('[data-credential-field="json"] .cm-content');
	await expect(editor).toBeVisible();
	await expect(editor).toHaveAttribute('aria-label', 'JSON');
	await expect(dialog.locator('[data-credential-field="json"] input[type="password"]')).toHaveCount(0);

	await editor.click();
	await page.keyboard.type('{"headers": ');
	await dialog.getByRole('button', { name: 'Save credential' }).click();
	await expect(dialog.locator('[data-credential-field="json"] [data-field-error]')).toContainText('This is not valid JSON');
	await expect(dialog).toBeVisible();
	// The editor is the invalid control and takes the focus, as an input would.
	await expect(editor).toHaveAttribute('aria-invalid', 'true');
	await expect(editor).toBeFocused();

	await editor.click();
	await page.keyboard.press('ControlOrMeta+A');
	await page.keyboard.insertText('{"headers":{"X-Api-Key":"abc"}}');
	await expect(dialog.locator('[data-field-error]')).toHaveCount(0);
	await expect(editor).not.toHaveAttribute('aria-invalid', 'true');
	await dialog.getByRole('button', { name: 'Save credential' }).click();
	await expect(dialog).toBeHidden();

	// The template is a secret: it is stored, never sent back, and the editor
	// says so instead of showing it.
	const stored = await credentialFields(server.baseURL, 'E2E Custom');
	expect(stored.json).toBe('••••••••');
	await page.getByRole('main').getByRole('listitem').filter({ hasText: 'E2E Custom' }).getByRole('button', { name: 'Edit' }).click();
	await expect(dialog.getByText('A value is stored and is not shown.')).toBeVisible();
});

// FEAT-tjcr13, the audit's own case: HTTP Header Auth saved with only the
// credential's Name. It read `422 — credential field "name" is required` at
// the foot of the dialog, about the Header name field, and stayed there.
test('a refusal sits under its field, names it by its label, and goes when the field is edited', async ({ page, server }) => {
	await page.goto(`${server.baseURL}/credentials`);
	await page.getByRole('button', { name: 'New credential' }).click();
	const dialog = page.getByRole('dialog');
	await pickType(page, dialog, 'HTTP Header Auth');
	const save = dialog.getByRole('button', { name: 'Save credential' });
	const name = dialog.getByRole('textbox', { name: 'Name', exact: true });
	const headerName = dialog.getByRole('textbox', { name: 'Header name', exact: true });
	const headerValue = dialog.locator('#credential-field-value');
	const errorOf = (key: string) => dialog.locator(`#credential-field-${key}-error`);

	// Everything the form can tell by itself, at once, each under its field.
	await expect(name).toHaveValue('HTTP Header Auth credential');
	await name.fill('');
	await save.click();
	await expect(name).toBeFocused();
	await expect(name).toHaveAttribute('aria-invalid', 'true');
	await expect(dialog.locator('#credential-name-error')).toHaveText('Give this credential a name.');
	await expect(errorOf('name')).toHaveText('Enter Header name.');
	await expect(errorOf('value')).toHaveText('Enter Header value.');
	await expect(dialog.getByRole('alert')).toHaveCount(0);

	// Editing a field clears that field's error and no other.
	await name.fill('E2E Header');
	await expect(dialog.locator('#credential-name-error')).toHaveCount(0);
	await expect(name).not.toHaveAttribute('aria-invalid', 'true');
	await expect(errorOf('name')).toBeVisible();
	await headerName.fill('X-Api-Key');
	await expect(errorOf('name')).toHaveCount(0);
	await expect(errorOf('value')).toBeVisible();

	// The server's refusal lands in the same place. The mask the API shows
	// for a stored secret is a value only the server refuses: a new
	// credential has nothing stored for it to stand for.
	await headerValue.fill('••••••••');
	await expect(errorOf('value')).toHaveCount(0);
	await save.click();
	await expect(errorOf('value')).toContainText('Header value holds the redaction placeholder');
	await expect(headerValue).toBeFocused();
	await expect(headerValue).toHaveAttribute('aria-invalid', 'true');
	await expect(headerValue).toHaveAttribute('aria-describedby', /credential-field-value-error/);
	await expect(dialog.getByRole('alert')).toHaveCount(0);
	await expect(dialog).not.toContainText(/\d{3} —/);
	await expect(dialog).not.toContainText('credential field');
	await headerValue.fill('secret');
	await expect(dialog.locator('[data-field-error]')).toHaveCount(0);

	// A refusal only the server can make, about a field that is not one of
	// the type's own: a SQLite credential names a file and takes no hosts.
	await pickType(page, dialog, 'SQLite file');
	await dialog.getByRole('textbox', { name: 'File path', exact: true }).fill('e2e.db');
	const hosts = dialog.getByRole('textbox', { name: 'Allowed hosts', exact: true });
	await hosts.fill('db.partner.test');
	await save.click();
	await expect(dialog.locator('#credential-domains-error')).toContainText('Allowed hosts must be empty for a SQLite credential');
	await expect(hosts).toBeFocused();
	await expect(dialog.getByRole('alert')).toHaveCount(0);
	await hosts.fill('');
	await expect(dialog.locator('#credential-domains-error')).toHaveCount(0);
	await save.click();
	await expect(dialog).toBeHidden();
	await expect(page.getByRole('main').getByRole('listitem').filter({ hasText: 'E2E Header' })).toBeVisible();
});

// The JWT form asked for a passphrase and both PEM keys whatever the key type.
test('the JWT form shows the key fields of the chosen key type only', async ({ page, server }) => {
	await page.goto(`${server.baseURL}/credentials`);
	await page.getByRole('button', { name: 'New credential' }).click();
	const dialog = page.getByRole('dialog');
	await pickType(page, dialog, 'JWT Auth');
	const field = (key: string) => dialog.locator(`[data-credential-field="${key}"]`);
	const keyType = dialog.getByRole('combobox', { name: 'Key type', exact: true });

	await expect(keyType).toHaveAttribute('data-value', 'passphrase');
	await expect(field('secret')).toBeVisible();
	await expect(field('publicKey')).toHaveCount(0);
	await expect(field('privateKey')).toHaveCount(0);

	await pick(page, keyType, 'PEM key');
	await expect(keyType).toHaveAttribute('data-value', 'pemKey');
	await expect(field('secret')).toHaveCount(0);
	await expect(field('publicKey')).toBeVisible();
	await expect(field('privateKey')).toBeVisible();
	await expect(field('algorithm')).toBeVisible();
});

// A stored credential can hold a mode the list does not name, from when the
// field was free text; opening and saving it must not change the mode.
test('a whole Google key file is all a service account needs, and is not readable while it is pasted', async ({ page, server }) => {
	await page.goto(`${server.baseURL}/credentials`);
	await page.getByRole('button', { name: 'New credential' }).click();
	const dialog = page.getByRole('dialog');
	await pickType(page, dialog, 'Google Service Account');
	await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('E2E robot');

	const key = dialog.getByRole('textbox', { name: 'Private key' });
	const email = dialog.getByRole('textbox', { name: 'Service account email' });
	await expect(email).not.toHaveAttribute('aria-required', 'true');

	// A key on its own does not say whose it is, and the form asks for that.
	await key.fill('-----BEGIN PRIVATE KEY-----\nabc\n-----END PRIVATE KEY-----\n');
	expect(await key.evaluate((one) => getComputedStyle(one).getPropertyValue('-webkit-text-security'))).toBe('disc');
	await dialog.getByRole('button', { name: 'Save credential' }).click();
	await expect(dialog.locator('[data-credential-field="email"] [data-field-error]')).toContainText('Service account email is required');

	const file = JSON.stringify({ type: 'service_account', private_key: 'x', client_email: 'sheets@example.iam.gserviceaccount.com' }, null, 2);
	await key.fill(file);
	await expect(key).toHaveValue(file);
	await expect(email).toHaveValue('sheets@example.iam.gserviceaccount.com');
	await dialog.getByRole('button', { name: 'Save credential' }).click();
	await expect(dialog).toBeHidden();
	expect(await credentialFields(server.baseURL, 'E2E robot')).toMatchObject({ email: 'sheets@example.iam.gserviceaccount.com', privateKey: '••••••••' });
});

test('a stored value outside the options survives an edit', async ({ page, server }) => {
	await createCredential(server.baseURL, {
		name: 'E2E Legacy Postgres',
		type: 'postgres',
		fields: { host: 'db.example.test', database: 'app', user: 'ada', password: 'hunter2', sslMode: 'prefer' }
	});
	await page.goto(`${server.baseURL}/credentials`);
	await page.getByRole('main').getByRole('listitem').filter({ hasText: 'E2E Legacy Postgres' }).getByRole('button', { name: 'Edit' }).click();
	const dialog = page.getByRole('dialog');
	const sslMode = dialog.getByRole('combobox', { name: 'SSL mode', exact: true });
	await expect(sslMode).toHaveAttribute('data-value', 'prefer');
	await expect(sslMode).toHaveText('prefer (saved value)');
	await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('E2E Legacy Postgres renamed');
	await dialog.getByRole('button', { name: 'Save credential' }).click();
	await expect(dialog).toBeHidden();
	expect((await credentialFields(server.baseURL, 'E2E Legacy Postgres renamed')).sslMode).toBe('prefer');
});

test('a failed test stays with the credential it was made for', async ({ page, server }) => {
	await createCredential(server.baseURL, { name: 'E2E Unreachable', type: 'postgres', fields: { host: 'db.example.test', database: 'app', user: 'ada', password: 'hunter2' } });
	await createCredential(server.baseURL, { name: 'E2E Other', type: 'httpHeaderAuth', fields: { name: 'X-Key', value: 'k' } });
	await page.goto(`${server.baseURL}/credentials`);
	const edit = (name: string) => page.getByRole('main').getByRole('listitem').filter({ hasText: name }).getByRole('button', { name: 'Edit' }).click();
	const dialog = page.getByRole('dialog');
	await edit('E2E Unreachable');
	await dialog.getByRole('button', { name: 'Test' }).click();
	const failed = dialog.getByRole('status').filter({ hasText: 'failed' });
	await expect(failed).toBeVisible({ timeout: 30_000 });
	await dialog.getByRole('button', { name: 'Cancel' }).click();
	await edit('E2E Other');
	await expect(dialog.getByRole('textbox', { name: 'Name', exact: true })).toHaveValue('E2E Other');
	await expect(failed).toHaveCount(0);
});
