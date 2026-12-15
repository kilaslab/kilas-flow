// The published reference for a workspace's API endpoints (FEAT: API builder,
// OpenAPI and docs). The page renders text the workspace wrote, so it is
// served under a CSP sandbox with an opaque origin; these tests prove it
// still renders there, can reach nothing of the instance, and that the
// document and page are absent while the workspace has not published them.
import { test, expect } from '@playwright/test';

import { publishOrdersApi, type PublishedApi } from '../fixtures/api-endpoints';

let published: PublishedApi | undefined;

test.afterEach(async () => {
	await published?.server.close();
	published = undefined;
});

test('a published reference renders under its sandbox', async ({ page }) => {
	published = await publishOrdersApi({ publicDocs: true });
	const { server, baseUrl } = published;

	const errors: string[] = [];
	page.on('pageerror', (error) => errors.push(error.message));

	const fetched = page.waitForResponse((answer) => answer.url().endsWith(`${baseUrl}/openapi.json`));
	const response = await page.goto(`${server.baseURL}${baseUrl}/docs`);
	expect(response?.status()).toBe(200);
	const csp = response?.headers()['content-security-policy'] ?? '';
	expect(csp).toContain('sandbox allow-scripts');
	expect(csp).not.toContain('allow-same-origin');

	// The document was fetched cross-origin from the opaque page, which only
	// works because it is served with Access-Control-Allow-Origin: *, and the
	// operation it describes was rendered.
	expect((await fetched).status()).toBe(200);
	await expect(page.getByText('Place an order').first()).toBeVisible();
	await expect(page.locator('body')).not.toHaveClass(/docs-failed/);

	// The page runs as no one: it has no origin of its own and cannot read
	// what the instance would answer its own origin.
	expect(await page.evaluate(() => window.origin)).toBe('null');
	const reached = await page.evaluate(async () => {
		try {
			const answer = await fetch('/api/v1/endpoints', { credentials: 'include' });
			return answer.status;
		} catch {
			return 'refused';
		}
	});
	expect(reached).toBe('refused');

	expect(errors).toEqual([]);
});

test('the published document is the one callers meet', async () => {
	published = await publishOrdersApi({ publicDocs: true });
	const { server, baseUrl } = published;

	const answer = await fetch(`${server.baseURL}${baseUrl}/openapi.json`);
	expect(answer.status).toBe(200);
	expect(answer.headers.get('access-control-allow-origin')).toBe('*');
	const etag = answer.headers.get('etag');
	expect(etag).toBeTruthy();
	const document = (await answer.json()) as any;
	expect(document.openapi).toMatch(/^3\.1/);
	const operation = document.paths['/v1/stores/{storeId}/orders'].post;
	expect(operation.summary).toBe('Place an order');
	expect(operation['x-kilasflow-workflow']).toBeUndefined();
	expect(Object.keys(operation.responses)).toEqual(expect.arrayContaining(['400', '401', '429', 'default']));

	const again = await fetch(`${server.baseURL}${baseUrl}/openapi.json`, { headers: { 'if-none-match': etag! } });
	expect(again.status).toBe(304);
});

test('an unpublished reference is any unknown path', async () => {
	published = await publishOrdersApi({ publicDocs: false });
	const { server, baseUrl, tenantKey } = published;

	for (const path of ['/docs', '/openapi.json']) {
		const answer = await fetch(`${server.baseURL}${baseUrl}${path}`);
		expect(answer.status, path).toBe(404);
	}

	// The workspace still has its own copy, with the workflow behind each
	// operation named.
	const own = await fetch(`${server.baseURL}/api/v1/endpoints/openapi.json`, {
		headers: { authorization: `Bearer ${tenantKey}` }
	});
	expect(own.status).toBe(200);
	const document = (await own.json()) as any;
	expect(document.paths['/v1/stores/{storeId}/orders'].post['x-kilasflow-workflow']).toBeTruthy();
});
