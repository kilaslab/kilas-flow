import { describe, expect, it } from 'vitest';

import { ApiError } from '#lib/api/http.js';
import { checkHost, proofAsked } from '#lib/endpoints/host.js';

// New file rather than a case in keys.test.ts: the domain form shares no
// helper or fixture with the key form.
describe('the API domain', () => {
	it('is read lower-cased, without a trailing dot', () => {
		expect(checkHost(' API.Acme.COM. ', 'flows.example.com')).toEqual({ ok: true, host: 'api.acme.com' });
		expect(checkHost('acme.localhost', 'localhost')).toEqual({ ok: true, host: 'acme.localhost' });
	});

	it('refuses what is not a domain name, as the server does', () => {
		for (const raw of ['', 'localhost', 'acme', 'https://api.acme.com', 'api.acme.com:8080', 'api.acme.com/v1', '10.0.0.1', '127.1', '0x7f.1', '-a.acme.com', 'a..acme.com', 'a_b.acme.com']) {
			expect(checkHost(raw, 'flows.example.com'), raw).toEqual({ ok: false, problem: 'invalid' });
		}
	});

	it('reads the record the server asks for, and nothing else', () => {
		const proof = { type: 'TXT', name: '_kilasflow.api.acme.com', value: 'kilasflow=k7m2' };
		const refused = (value: unknown) => new ApiError(422, 'no', { title: 'no', status: 422, errors: [{ message: 'no', value }] });
		expect(proofAsked(refused({ ...proof, found: false }))).toEqual(proof);
		for (const error of [refused(undefined), refused('localhost'), refused({ type: 'TXT' }), new ApiError(500, 'no'), new Error('no')]) expect(proofAsked(error)).toBeNull();
	});

	it('refuses the domain this page was opened at', () => {
		expect(checkHost('Flows.Example.com', 'flows.example.com')).toEqual({ ok: false, problem: 'own' });
	});
});
