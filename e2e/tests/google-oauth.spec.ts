import { test, expect } from '../fixtures';
import { createCredential, createWorkflow, manualWorkflowDocument } from '../helpers/seed';

test('Connect with Google opens a popup, not an iframe', async ({ page, server }) => {
	await createCredential(server.baseURL, {
		name: 'E2E Drive',
		type: 'googleDriveOAuth2Api',
		fields: {
			clientId: 'tenant-cid.apps.googleusercontent.com',
			clientSecret: 'tenant-csec'
		}
	});

	await page.addInitScript(() => {
		(window as Window & { __opened?: { url: string; name: string; features: string }[] }).__opened = [];
		window.open = (url?: string | URL, name?: string, features?: string) => {
			(window as Window & { __opened: { url: string; name: string; features: string }[] }).__opened.push({
				url: String(url ?? ''),
				name: String(name ?? ''),
				features: String(features ?? '')
			});
			return { closed: false, close() {}, focus() {} } as Window;
		};
	});

	await page.goto(`${server.baseURL}/credentials`);
	await expect(page.getByRole('heading', { name: 'Credentials' })).toBeVisible();
	await expect(page.getByText('E2E Drive')).toBeVisible();
	// FEAT-fqmh01: a credential nobody has signed in to says so in the list.
	await expect(page.getByRole('main').getByRole('listitem').filter({ hasText: 'E2E Drive' }).getByText('Not connected')).toBeVisible();
	await page.getByRole('button', { name: 'Edit' }).click();

	const dialog = page.getByRole('dialog');
	await expect(dialog.getByText('Google blocks sign-in inside an iframe')).toBeVisible();
	await expect(dialog.locator('iframe')).toHaveCount(0);

	// The redirect URL to register with Google is on the form, with a copy
	// button and a note that this one is a loopback address.
	await expect(dialog.getByText('OAuth redirect URL', { exact: true })).toBeVisible();
	await expect(dialog.getByTestId('oauth-redirect-url')).toHaveText(`${server.baseURL}/oauth/callback`);
	await expect(dialog.getByText('This is a loopback address')).toBeVisible();
	await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
	await dialog.getByRole('button', { name: 'Copy the OAuth redirect URL' }).click();
	await expect(dialog.getByRole('button', { name: 'Copy the OAuth redirect URL' })).toContainText('Copied');
	expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(`${server.baseURL}/oauth/callback`);
	// The dialog says the same as the list, and only the secret that was set
	// reads as stored: the tokens Connect has not written are not on the form.
	await expect(dialog.getByRole('group', { name: 'Google account' }).getByText('Not connected')).toBeVisible();
	await expect(dialog.getByLabel('Client secret')).toHaveAttribute('placeholder', 'Stored — type to replace');
	// Nothing sticks out past the panel (OPS-10).
	const overflow = await dialog.evaluate((panel) => {
		const frame = panel.getBoundingClientRect();
		return [...panel.querySelectorAll('input, select, button, textarea')].filter((control) => {
			const box = control.getBoundingClientRect();
			return box.width > 0 && (box.left < frame.left - 0.5 || box.right > frame.right + 0.5);
		}).length;
	});
	expect(overflow).toBe(0);
	expect(await dialog.evaluate((panel) => panel.scrollWidth <= panel.clientWidth)).toBe(true);
	await dialog.getByRole('button', { name: 'Connect with Google' }).click();

	await expect
		.poll(async () => page.evaluate(() => (window as Window & { __opened?: unknown[] }).__opened?.length ?? 0))
		.toBe(1);
	const opened = await page.evaluate(
		() => (window as Window & { __opened: { url: string; name: string; features: string }[] }).__opened[0]
	);
	expect(opened.name).toBe('kilasflow-oauth');
	expect(opened.url).toContain('accounts.google.com');
	expect(opened.url).toContain('tenant-cid.apps.googleusercontent.com');
	expect(opened.features).toContain('popup=yes');
	await expect(page.locator('iframe')).toHaveCount(0);

	// The sign-in is PKCE-protected and bound to this browser: the start
	// response left an HttpOnly, SameSite=Lax nonce cookie that only the
	// callback path receives, and the nonce is not in the URL.
	const authorize = new URL(opened.url);
	// What the form showed is what Google is sent.
	expect(authorize.searchParams.get('redirect_uri')).toBe(`${server.baseURL}/oauth/callback`);
	expect(authorize.searchParams.get('code_challenge_method')).toBe('S256');
	expect(authorize.searchParams.get('code_challenge')).toBeTruthy();
	const nonceCookies = (await page.context().cookies()).filter((cookie) =>
		cookie.name.startsWith('kilasflow_oauth_')
	);
	expect(nonceCookies).toHaveLength(1);
	expect(nonceCookies[0].httpOnly).toBe(true);
	expect(nonceCookies[0].sameSite).toBe('Lax');
	expect(nonceCookies[0].path).toBe('/oauth/callback');
	expect(opened.url).not.toContain(nonceCookies[0].value);
	expect(await page.evaluate(() => document.cookie)).not.toContain('kilasflow_oauth_');

	// A callback arriving without the cookie — the authorize URL opened in
	// another browser — is refused before any code is exchanged.
	const stranger = await page.context().browser()!.newContext();
	try {
		const strangerPage = await stranger.newPage();
		const state = authorize.searchParams.get('state') ?? '';
		await strangerPage.goto(`${server.baseURL}/oauth/callback?code=stolen&state=${encodeURIComponent(state)}`);
		await expect(strangerPage.getByText('not started in this browser')).toBeVisible();
	} finally {
		await stranger.close();
	}

	// FEAT-fqmh01: "Connected as …". The suite cannot sign in to Google, so
	// the listing is answered here the way the server answers it after a
	// Connect (internal/api/oauth_test.go covers that end): one credential
	// with an account, one connected before accounts were recorded.
	await page.route('**/api/v1/credentials?*', async (route) => {
		const response = await route.fetch();
		const rows = (await response.json()) as Record<string, unknown>[];
		const drive = rows.find((row) => row.name === 'E2E Drive');
		if (drive) {
			drive.connected = true;
			drive.connectedAs = 'ada.lovelace.marketing-operations@example-company.test';
			rows.push({ ...drive, id: 'cred_legacy', name: 'E2E Legacy Drive', connectedAs: undefined });
		}
		await route.fulfill({ response, json: rows });
	});
	await page.reload();
	const named = page.getByRole('main').getByRole('listitem').filter({ hasText: 'E2E Drive' });
	await expect(named.getByText('Connected', { exact: true })).toBeVisible();
	await expect(named.getByTestId('credential-account')).toHaveText('as ada.lovelace.marketing-operations@example-company.test');
	const legacy = page.getByRole('main').getByRole('listitem').filter({ hasText: 'E2E Legacy Drive' });
	await expect(legacy.getByText('Connected', { exact: true })).toBeVisible();
	await expect(legacy.getByTestId('credential-account')).toHaveCount(0);
	await named.getByRole('button', { name: 'Edit' }).click();
	const account = page.getByRole('dialog').getByRole('group', { name: 'Google account' });
	await expect(account.getByText('Connected', { exact: true })).toBeVisible();
	await expect(account.getByTestId('credential-account')).toHaveText('as ada.lovelace.marketing-operations@example-company.test');
	await expect(account.getByRole('button', { name: 'Reconnect with Google' })).toBeVisible();
	// An address is one unbroken line; it is cut short, not allowed to widen the form.
	expect(await page.getByRole('dialog').evaluate((panel) => panel.scrollWidth <= panel.clientWidth)).toBe(true);
	// The address Connect recorded is not a field anyone types.
	await expect(page.getByRole('dialog').locator('[data-credential-field="account"]')).toHaveCount(0);
});

test('the node picker offers Drive, Gmail, and PGVector', async ({ page, server }) => {
	const workflow = await createWorkflow(server.baseURL, manualWorkflowDocument('E2E RAG Picker'));
	await page.goto(`${server.baseURL}/app/workflows/${workflow.id}`);
	await expect(page.locator('[data-testid="workflow-canvas"]')).toBeVisible();

	await page.getByRole('button', { name: 'Add step' }).click();
	const dialog = page.getByRole('dialog');
	await expect(dialog).toBeVisible();

	await page.locator('#node-picker-search').fill('Google Drive');
	await expect(dialog.locator('[id="node-option-kilasflow.googleDrive@1"]')).toBeVisible();

	await page.locator('#node-picker-search').fill('Gmail');
	await expect(dialog.locator('[id="node-option-kilasflow.gmail@1"]')).toBeVisible();

	await page.locator('#node-picker-search').fill('PGVector');
	await expect(dialog.locator('[id="node-option-kilasflow.vectorStorePGVector@1"]')).toBeVisible();
});
