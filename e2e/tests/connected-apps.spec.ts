import { createHash, randomBytes } from 'node:crypto';

import { expect, test } from '../fixtures';
import { startServer } from '../helpers/server';

// An app like Claude connects to /mcp with a sign-in: it finds the server by
// its refusal, registers, and sends the person to a page that asks. The Go
// tests hold the protocol and what it refuses; this holds the person's way
// through it, and that Settings ends it.

const EMAIL = 'ayu@example.com';
const PASSWORD = 'correct horse battery';
const CALLBACK = 'https://app.example/callback';

test('an app connects with a sign-in, and Settings disconnects it', async ({ page }) => {
	const server = await startServer({ signIn: 'auto', connectedApps: true });
	const mcp = (token?: string) =>
		fetch(`${server.baseURL}/mcp`, {
			method: 'POST',
			headers: {
				'content-type': 'application/json',
				accept: 'application/json, text/event-stream',
				...(token ? { authorization: `Bearer ${token}` } : {})
			},
			body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'tools/list', params: {} })
		});
	try {
		await page.goto(server.baseURL);
		await page.getByLabel('Email', { exact: true }).fill(EMAIL);
		await page.getByLabel('Password', { exact: true }).fill(PASSWORD);
		await page.getByRole('button', { name: 'Create account', exact: true }).click();
		await expect(page).toHaveURL(/\/app\/workflows$/);
		// Left open, the dashboard would notice and go to /login by itself, in the
		// middle of the way in below.
		await page.goto('about:blank');
		await page.context().clearCookies();

		const refused = await mcp();
		expect(refused.status).toBe(401);
		const pointer = /resource_metadata="([^"]+)"/.exec(refused.headers.get('www-authenticate') ?? '')?.[1];
		const resource = await (await fetch(pointer ?? '')).json();
		const metadata = await (
			await fetch(`${resource.authorization_servers[0]}/.well-known/oauth-authorization-server`)
		).json();
		const app = await (
			await fetch(metadata.registration_endpoint, {
				method: 'POST',
				headers: { 'content-type': 'application/json' },
				body: JSON.stringify({ client_name: 'Test app', redirect_uris: [CALLBACK] })
			})
		).json();

		const verifier = randomBytes(32).toString('base64url');
		const authorize = `${metadata.authorization_endpoint}?${new URLSearchParams({
			response_type: 'code',
			client_id: app.client_id,
			redirect_uri: CALLBACK,
			scope: 'workflow:read',
			state: 'kept',
			code_challenge: createHash('sha256').update(verifier).digest('base64url'),
			code_challenge_method: 'S256',
			resource: resource.resource
		})}`;
		await page.route('https://app.example/**', (route) => route.fulfill({ contentType: 'text/html', body: 'back' }));

		// Nobody is signed in in this browser: the question waits behind /login.
		await page.goto(authorize);
		await expect(page).toHaveURL(/\/login/);
		await page.getByLabel('Email', { exact: true }).fill(EMAIL);
		await page.getByLabel('Password', { exact: true }).fill(PASSWORD);
		await page.getByRole('button', { name: 'Sign in', exact: true }).click();
		await expect(page.getByRole('heading', { name: 'Connect “Test app” to KilasFlow?' })).toBeVisible();
		await page.getByRole('button', { name: 'Allow', exact: true }).click();
		await expect(page).toHaveURL(/^https:\/\/app\.example\/callback/);
		const back = new URL(page.url()).searchParams;
		expect(back.get('state')).toBe('kept');

		const tokens = await (
			await fetch(metadata.token_endpoint, {
				method: 'POST',
				body: new URLSearchParams({
					grant_type: 'authorization_code',
					code: back.get('code') ?? '',
					client_id: app.client_id,
					redirect_uri: CALLBACK,
					code_verifier: verifier
				})
			})
		).json();
		expect((await mcp(tokens.access_token)).status).toBe(200);

		await page.goto(`${server.baseURL}/settings`);
		const section = page.getByRole('region', { name: 'Connected apps' });
		await section.getByRole('button', { name: /Test app/ }).click();
		await page.getByRole('menuitem', { name: 'Disconnect' }).click();
		await page.getByRole('dialog').getByRole('button', { name: 'Disconnect', exact: true }).click();
		await expect(page.getByRole('dialog')).toHaveCount(0);
		await expect(section.getByText('Test app')).toHaveCount(0);
		expect((await mcp(tokens.access_token)).status).toBe(401);
	} finally {
		await server.close();
	}
});
