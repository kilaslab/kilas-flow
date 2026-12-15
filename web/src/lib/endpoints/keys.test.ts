import { describe, expect, it } from 'vitest';

import type { EndpointResource } from '#lib/api/generated/models/index.js';
import { describeScope, readKeyForm, scopeKey, scopeOptions } from '#lib/endpoints/keys.js';

function endpoint(method: string, pattern: string, authentication = 'apiKey'): EndpointResource {
	return {
		method, pattern, version: 'v1', parameters: [], summary: '', authentication,
		workflowId: `wf ${pattern}`, nodeId: 'trigger', url: `/endpoints/acme${pattern}`
	};
}

describe('endpoint key scope entries', () => {
	it('compare equal whatever the parameters are called, the method is cased, or a slash trails', () => {
		expect(scopeKey('GET /v1/users/:id')).toBe(scopeKey('get /v1/users/:userId/'));
		expect(scopeKey('GET /v1/users/:id')).not.toBe(scopeKey('POST /v1/users/:id'));
		expect(scopeKey('GET /v1/users/:id')).not.toBe(scopeKey('GET /v1/users/id'));
		expect(scopeKey('  DELETE   /v1/a/:x/b/:y ')).toBe('DELETE /v1/a/:/b/:');
		expect(scopeKey('GET /')).toBe('GET /');
		expect(scopeKey('nonsense')).toBe('NONSENSE');
	});

	it('are offered only for served endpoints that take a key, once each, by path then method', () => {
		const options = scopeOptions([
			endpoint('POST', '/v1/users'),
			endpoint('get', '/v1/users'),
			endpoint('GET', '/v1/open', 'none'),
			endpoint('GET', '/v1/signed', 'hmacAuth'),
			endpoint('GET', '/v1/users/:id'),
			// The same route served twice under another parameter name is one choice.
			endpoint('GET', '/v1/users/:userId'),
			endpoint('DELETE', '/v1/accounts/:id')
		]);
		expect(options).toEqual(['DELETE /v1/accounts/:id', 'GET /v1/users', 'POST /v1/users', 'GET /v1/users/:id']);
		expect(scopeOptions([])).toEqual([]);
	});

	it('describe a key with no scope as every endpoint, and mark entries nothing serves now', () => {
		const served = [endpoint('GET', '/v1/users/:userId'), endpoint('POST', '/v1/orders', 'none')];
		expect(describeScope({ endpoints: null }, served)).toBeNull();
		expect(describeScope({ endpoints: [] }, served)).toBeNull();
		expect(describeScope({ endpoints: ['GET /v1/users/:id', 'POST /v1/orders', 'PUT /v1/gone'] }, served)).toEqual([
			{ entry: 'GET /v1/users/:id', served: true },
			// Served, but without a key, so the key calls nothing there.
			{ entry: 'POST /v1/orders', served: false },
			{ entry: 'PUT /v1/gone', served: false }
		]);
	});

	it('mark nothing while the served endpoints are not known', () => {
		expect(describeScope({ endpoints: ['GET /v1/users/:id'] }, null)).toEqual([{ entry: 'GET /v1/users/:id', served: null }]);
		expect(describeScope({ endpoints: [] }, null)).toBeNull();
	});
});

describe('the new endpoint key form', () => {
	const base = { name: 'Mobile app', rateLimit: '', scoped: false, endpoints: [] as string[] };

	it('builds the body the server expects, trimming the name and reading an empty limit as none', () => {
		expect(readKeyForm({ ...base, name: '  Mobile app  ' })).toEqual({ ok: true, body: { name: 'Mobile app', rateLimitPerMinute: 0 } });
		expect(readKeyForm({ ...base, rateLimit: ' 120 ' })).toEqual({ ok: true, body: { name: 'Mobile app', rateLimitPerMinute: 120 } });
		expect(readKeyForm({ ...base, rateLimit: '100000' })).toMatchObject({ ok: true, body: { rateLimitPerMinute: 100000 } });
		expect(readKeyForm({ ...base, rateLimit: '0' })).toMatchObject({ ok: true, body: { rateLimitPerMinute: 0 } });
	});

	it('sends a scope only when the key is scoped, without repeats', () => {
		const result = readKeyForm({ ...base, scoped: true, endpoints: ['GET /v1/users', 'GET /v1/users', 'POST /v1/users'] });
		expect(result).toEqual({ ok: true, body: { name: 'Mobile app', rateLimitPerMinute: 0, endpoints: ['GET /v1/users', 'POST /v1/users'] } });
		// Unticking "only some endpoints" drops the ticks rather than sending them.
		expect(readKeyForm({ ...base, scoped: false, endpoints: ['GET /v1/users'] })).toEqual({ ok: true, body: { name: 'Mobile app', rateLimitPerMinute: 0 } });
	});

	it('refuses a missing or overlong name, counting characters as the server does', () => {
		expect(readKeyForm({ ...base, name: '   ' })).toEqual({ ok: false, problems: { name: 'nameRequired' } });
		expect(readKeyForm({ ...base, name: 'x'.repeat(64) }).ok).toBe(true);
		expect(readKeyForm({ ...base, name: 'x'.repeat(65) })).toEqual({ ok: false, problems: { name: 'nameTooLong' } });
		// 64 emoji are 128 UTF-16 units but 64 characters.
		expect(readKeyForm({ ...base, name: '🔑'.repeat(64) }).ok).toBe(true);
		expect(readKeyForm({ ...base, name: '🔑'.repeat(65) }).ok).toBe(false);
	});

	it('refuses a rate limit that is not a whole number from 0 to 100000', () => {
		for (const rateLimit of ['-1', '1.5', '1e3', 'ten', '100001', '99999999999999999999', '0x10', '+5']) {
			expect(readKeyForm({ ...base, rateLimit }), rateLimit).toEqual({ ok: false, problems: { rateLimitPerMinute: 'rateInvalid' } });
		}
	});

	it('refuses a scoped key with no endpoint ticked, which the server would read as every endpoint', () => {
		expect(readKeyForm({ ...base, scoped: true })).toEqual({ ok: false, problems: { endpoints: 'scopeEmpty' } });
		const many = Array.from({ length: 101 }, (_, index) => `GET /v1/r${index}`);
		expect(readKeyForm({ ...base, scoped: true, endpoints: many })).toEqual({ ok: false, problems: { endpoints: 'scopeTooMany' } });
	});

	it('reports every refused field at once', () => {
		expect(readKeyForm({ name: '', rateLimit: '-3', scoped: true, endpoints: [] })).toEqual({
			ok: false,
			problems: { name: 'nameRequired', rateLimitPerMinute: 'rateInvalid', endpoints: 'scopeEmpty' }
		});
	});
});
