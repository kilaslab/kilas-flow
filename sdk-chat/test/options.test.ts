// @vitest-environment jsdom

import { afterEach, describe, expect, it, vi } from 'vitest';

import { isValidWebhookUrl } from '../src/options.js';

afterEach(() => {
	vi.unstubAllGlobals();
});

describe('isValidWebhookUrl', () => {
	it('accepts absolute http(s) URLs and paths on the page’s origin', () => {
		expect(isValidWebhookUrl('https://kf.example.com/webhook/a')).toBe(true);
		expect(isValidWebhookUrl('http://localhost:5678/webhook/a')).toBe(true);
		expect(isValidWebhookUrl('/webhook/a')).toBe(true);
		expect(isValidWebhookUrl('  /webhook/a  ')).toBe(true);
		// Percent-encoded, a backslash is only a character of the path: the
		// request still goes to the page's own host.
		expect(isValidWebhookUrl('/%5Cevil.com')).toBe(true);
		expect(new URL('/%5Cevil.com', location.href).host).toBe(location.host);
	});

	it.each([
		['//evil.com', 'protocol-relative'],
		['//evil.com/hook', 'protocol-relative with a path'],
		['/\\evil.com/x', 'a backslash after the slash'],
		['/\\\\evil.com', 'two backslashes'],
		['/\\/evil.com', 'backslash then slash'],
		['/\t/evil.com', 'a tab the URL parser would strip'],
		['/webhook/a b', 'whitespace in a path'],
		['webhook/a', 'a relative path'],
		['javascript:alert(1)', 'another scheme'],
		['https:/\\evil.com', 'an absolute URL without its two slashes'],
		['', 'nothing']
	])('refuses %j (%s)', (value) => {
		expect(isValidWebhookUrl(value)).toBe(false);
	});

	it('refuses anything but a string', () => {
		expect(isValidWebhookUrl(undefined)).toBe(false);
		expect(isValidWebhookUrl(42)).toBe(false);
		expect(isValidWebhookUrl({ href: '/webhook/a' })).toBe(false);
	});

	it('judges a path the same way where there is no http(s) page', () => {
		vi.stubGlobal('location', undefined);
		expect(isValidWebhookUrl('/webhook/a')).toBe(true);
		expect(isValidWebhookUrl('/\\evil.com/x')).toBe(false);
		expect(isValidWebhookUrl('//evil.com')).toBe(false);

		vi.stubGlobal('location', { href: 'about:srcdoc' });
		expect(isValidWebhookUrl('/webhook/a')).toBe(true);
		expect(isValidWebhookUrl('/\\evil.com/x')).toBe(false);
	});
});
