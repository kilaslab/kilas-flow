import { createHash, randomBytes } from 'node:crypto';

import type { Page } from '@playwright/test';

import { expect, test } from '../fixtures';
import { operatorKey, startServer, type E2EServer } from '../helpers/server';

// An app like Claude connects to /mcp with a sign-in: it finds the server by
// its refusal, registers, and sends the person to a page that asks. The Go
// tests hold the protocol and what it refuses; this holds the person's way
// through it, and that Settings ends it.

const EMAIL = 'ayu@example.com';
const PASSWORD = 'correct horse battery';
const CALLBACK = 'https://app.example/callback';

function mcp(server: E2EServer, token?: string): Promise<Response> {
	return fetch(`${server.baseURL}/mcp`, {
		method: 'POST',
		headers: {
			'content-type': 'application/json',
			accept: 'application/json, text/event-stream',
			...(token ? { authorization: `Bearer ${token}` } : {})
		},
		body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'tools/list', params: {} })
	});
}

async function signIn(page: Page): Promise<void> {
	await page.getByLabel('Email', { exact: true }).fill(EMAIL);
	await page.getByLabel('Password', { exact: true }).fill(PASSWORD);
	await page.getByRole('button', { name: 'Sign in', exact: true }).click();
}

/** Registers an app, and says where it sends the person. */
async function register(page: Page, server: E2EServer) {
	const refused = await mcp(server);
	expect(refused.status).toBe(401);
	const pointer = /resource_metadata="([^"]+)"/.exec(refused.headers.get('www-authenticate') ?? '')?.[1];
	const resource = await (await fetch(pointer ?? '')).json();
	const metadata = await (await fetch(`${resource.authorization_servers[0]}/.well-known/oauth-authorization-server`)).json();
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
		scope: resource.scopes_supported.join(' '),
		state: 'kept',
		code_challenge: createHash('sha256').update(verifier).digest('base64url'),
		code_challenge_method: 'S256',
		resource: resource.resource
	})}`;
	await page.route('https://app.example/**', (route) => route.fulfill({ contentType: 'text/html', body: 'back' }));
	return { resource, metadata, app, verifier, authorize };
}

/** Goes the whole way, from a new server to an app that can use it. */
async function connect(page: Page, server: E2EServer): Promise<string> {
	await page.goto(server.baseURL);
	await page.getByLabel('Email', { exact: true }).fill(EMAIL);
	await page.getByLabel('Password', { exact: true }).fill(PASSWORD);
	await page.getByRole('button', { name: 'Create account', exact: true }).click();
	await expect(page).toHaveURL(/\/app\/workflows$/);
	// The dashboard goes to /login by itself once it notices that the session is
	// gone, which would get in the way of what comes next.
	await page.goto('about:blank');
	await page.context().clearCookies();
	const { resource, metadata, app, verifier, authorize } = await register(page, server);

	// Nobody is signed in in this browser: the question waits behind /login.
	await page.goto(authorize);
	await expect(page).toHaveURL(/\/login/);
	await signIn(page);
	await expect(page.getByRole('heading', { name: 'Connect “Test app” to KilasFlow?' })).toBeVisible();
	// The app asks for all there is. Switching on is for the person to add.
	expect(resource.scopes_supported).toContain('workflow:activate');
	await expect(page.getByRole('checkbox', { name: 'Run workflows' })).toBeChecked();
	await expect(page.getByRole('checkbox', { name: 'Switch on the workflows it makes itself' })).not.toBeChecked();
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
	expect(tokens.scope).toBe('workflow:read workflow:write workflow:run');
	expect((await mcp(server, tokens.access_token)).status).toBe(200);
	return tokens.access_token;
}

async function disconnect(page: Page): Promise<void> {
	const section = page.getByRole('region', { name: 'Connected apps' });
	await section.getByRole('button', { name: /Test app/ }).click();
	await page.getByRole('menuitem', { name: 'Disconnect' }).click();
	await page.getByRole('dialog').getByRole('button', { name: 'Disconnect', exact: true }).click();
	await expect(page.getByRole('dialog')).toHaveCount(0);
	await expect(section.getByText('Test app')).toHaveCount(0);
}

test('an app connects with a sign-in, and Settings disconnects it', async ({ page }) => {
	const server = await startServer({ signIn: 'auto', connectedApps: true });
	try {
		const token = await connect(page, server);
		await page.goto(`${server.baseURL}/settings`);
		await disconnect(page);
		expect((await mcp(server, token)).status).toBe(401);
	} finally {
		await server.close();
	}
});

test('a page that was shown to another account sends no answer', async ({ page }) => {
	const operator = operatorKey();
	const server = await startServer({ operatorKey: operator, connectedApps: true });
	const post = async (path: string, data: object, headers: Record<string, string>) => {
		const got = await page.request.post(`${server.baseURL}/api/v1${path}`, { headers, data });
		expect(got.ok(), await got.text()).toBe(true);
	};
	// The page shares its cookies, as two tabs of a browser do.
	const signInAs = (email: string) => post('/auth/login', { email, password: PASSWORD }, { origin: server.baseURL });
	const other = 'budi@example.com';
	try {
		const authorization = { authorization: `Bearer ${operator}` };
		await post('/tenants', { id: 'acme', name: 'Acme' }, authorization);
		for (const email of [EMAIL, other]) await post('/tenants/acme/users', { email, name: email, password: PASSWORD }, authorization);
		await signInAs(EMAIL);

		const { authorize } = await register(page, server);
		await page.goto(authorize);
		await page.getByRole('checkbox', { name: 'Switch on the workflows it makes itself' }).click();
		await expect(page.getByText(EMAIL)).toBeVisible();
		await signInAs(other);
		await page.getByRole('button', { name: 'Allow', exact: true }).click();
		await expect(page.getByRole('heading', { name: 'Somebody else is signed in now' })).toBeFocused();
		await expect(page.getByText(EMAIL)).toHaveCount(0);
		await page.getByRole('button', { name: 'Reload', exact: true }).click();
		await expect(page.getByText(other)).toBeVisible();
		await expect(page.getByRole('checkbox', { name: 'Switch on the workflows it makes itself' })).not.toBeChecked();
		await page.getByRole('button', { name: 'Allow', exact: true }).click();
		await expect(page).toHaveURL(/^https:\/\/app\.example\/callback\?code=/);
	} finally {
		await server.close();
	}
});

test('an app of before can be disconnected after signing in was turned off', async ({ page }) => {
	const before = await startServer({ signIn: 'auto', connectedApps: true });
	try {
		await connect(page, before);
	} finally {
		await before.close();
	}
	const after = await startServer({ signIn: 'auto', dataDir: before.dataDir });
	try {
		await page.goto(`${after.baseURL}/login`);
		await signIn(page);
		await expect(page).toHaveURL(/\/app\/workflows$/);
		await page.goto(`${after.baseURL}/settings`);
		await expect(page.getByText('No app can sign in to this server now')).toBeVisible();
		await disconnect(page);
		// With none left there is nothing to say about apps here.
		await expect(page.getByRole('region', { name: 'Connected apps' })).toHaveCount(0);
	} finally {
		await after.close();
	}
});
