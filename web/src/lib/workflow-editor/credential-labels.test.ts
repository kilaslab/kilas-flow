import { describe, expect, it } from 'vitest';
import { credentialOptionLabels, type CredentialNaming } from './credential-labels.js';

const added = (createdAt: string) => `added ${createdAt.slice(0, 16)}`;

function credential(id: string, name: string, extra: Partial<CredentialNaming> = {}): CredentialNaming {
	return { id, name, allowedDomains: [], createdAt: '2026-12-01T09:00:00Z', ...extra };
}

describe('credentialOptionLabels', () => {
	it('shows a name that appears once as it is', () => {
		const labels = credentialOptionLabels([credential('a', 'Stripe live'), credential('b', 'Stripe test')], added);
		expect(labels.get('a')).toBe('Stripe live');
		expect(labels.get('b')).toBe('Stripe test');
	});

	it('tells same-name credentials apart by the hosts they may be sent to', () => {
		const labels = credentialOptionLabels(
			[
				credential('a', 'Header auth', { allowedDomains: ['api.partner.test'] }),
				credential('b', 'Header auth', { allowedDomains: ['staging.partner.test', 'eu.partner.test'] }),
				credential('c', 'Other')
			],
			added
		);
		expect(labels.get('a')).toBe('Header auth · api.partner.test');
		expect(labels.get('b')).toBe('Header auth · staging.partner.test, eu.partner.test');
		expect(labels.get('c')).toBe('Other');
	});

	it('skips the hosts when they do not tell every member apart and uses the connected account', () => {
		const labels = credentialOptionLabels(
			[
				credential('a', 'Google', { allowedDomains: ['googleapis.com'], connectedAs: 'ana@example.test' }),
				credential('b', 'Google', { allowedDomains: ['googleapis.com'], connectedAs: 'budi@example.test' })
			],
			added
		);
		expect(labels.get('a')).toBe('Google · ana@example.test');
		expect(labels.get('b')).toBe('Google · budi@example.test');
	});

	it('does not use a suffix that one member of the group lacks', () => {
		// Hosts would tell `a` from `b`, but `c` has none, so the date is used
		// for all three rather than leaving `c` as a bare name.
		const labels = credentialOptionLabels(
			[
				credential('a', 'Key', { allowedDomains: ['one.test'], createdAt: '2026-12-01T09:00:00Z' }),
				credential('b', 'Key', { allowedDomains: ['two.test'], createdAt: '2026-12-02T09:00:00Z' }),
				credential('c', 'Key', { allowedDomains: null, createdAt: '2026-12-03T09:00:00Z' })
			],
			added
		);
		expect([labels.get('a'), labels.get('b'), labels.get('c')]).toEqual(['Key · added 2026-12-01T09:00', 'Key · added 2026-12-02T09:00', 'Key · added 2026-12-03T09:00']);
	});

	it('numbers a group nothing tells apart, in the order the credentials were made', () => {
		const sameMinute = '2026-12-01T09:00';
		const labels = credentialOptionLabels(
			[
				credential('z', 'Key', { createdAt: `${sameMinute}:40Z` }),
				credential('y', 'Key', { createdAt: `${sameMinute}:05Z` }),
				credential('x', 'Key', { createdAt: `${sameMinute}:05Z` })
			],
			added
		);
		// y and x were made in the same second, so their ids settle the order.
		expect(labels.get('x')).toBe('Key · #1');
		expect(labels.get('y')).toBe('Key · #2');
		expect(labels.get('z')).toBe('Key · #3');
	});

	it('treats names that differ only by surrounding spaces as the same name', () => {
		const labels = credentialOptionLabels(
			[credential('a', 'Key', { allowedDomains: ['one.test'] }), credential('b', ' Key ', { allowedDomains: ['two.test'] })],
			added
		);
		expect(labels.get('a')).toBe('Key · one.test');
		expect(labels.get('b')).toBe('Key · two.test');
	});

	it('keeps names that differ by case apart, since they already read differently', () => {
		const labels = credentialOptionLabels([credential('a', 'key'), credential('b', 'Key')], added);
		expect(labels.get('a')).toBe('key');
		expect(labels.get('b')).toBe('Key');
	});

	it('gives every credential a label and every label in a group differs', () => {
		const group = Array.from({ length: 5 }, (_, index) => credential(`id-${index}`, 'Same', { createdAt: '2026-12-01T09:00:00Z' }));
		const labels = credentialOptionLabels(group, added);
		expect(labels.size).toBe(5);
		expect(new Set(labels.values()).size).toBe(5);
	});

	it('ignores a created-at suffix the caller cannot format', () => {
		const labels = credentialOptionLabels(
			[credential('a', 'Key', { createdAt: '2026-12-01T09:00:00Z' }), credential('b', 'Key', { createdAt: '2026-12-02T09:00:00Z' })],
			() => ''
		);
		expect(labels.get('a')).toBe('Key · #1');
		expect(labels.get('b')).toBe('Key · #2');
	});

	it('returns nothing for no credentials', () => {
		expect(credentialOptionLabels([], added).size).toBe(0);
	});
});
