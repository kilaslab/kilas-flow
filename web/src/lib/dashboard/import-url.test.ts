import { describe, expect, it, vi } from 'vitest';

import { fetchImportText, ImportUrlError, parseImportUrl } from './import-url';

// A new file: no existing test covers the import dialog (it has no pure module), so there is nothing to extend.
describe('parseImportUrl', () => {
	it('accepts an absolute http or https address', () => {
		expect(parseImportUrl('  https://example.com/flow.json ')?.href).toBe('https://example.com/flow.json');
		expect(parseImportUrl('http://localhost:5678/export')?.protocol).toBe('http:');
	});

	it('refuses anything else', () => {
		for (const text of ['', 'flow.json', 'example.com/flow.json', 'file:///etc/passwd', 'javascript:alert(1)']) {
			expect(parseImportUrl(text), text).toBeNull();
		}
	});
});

describe('fetchImportText', () => {
	it('returns the body and sends no credentials', async () => {
		const fetcher = vi.fn(async () => new Response('{"nodes": []}'));

		await expect(fetchImportText('https://example.com/flow.json', fetcher)).resolves.toBe('{"nodes": []}');
		const [url, init] = fetcher.mock.calls[0] as unknown as [URL, RequestInit];
		expect(url.href).toBe('https://example.com/flow.json');
		expect(init.credentials).toBe('omit');
	});

	it('does not fetch an address it refuses', async () => {
		const fetcher = vi.fn();

		await expect(fetchImportText('ftp://example.com/flow.json', fetcher)).rejects.toMatchObject({ problem: 'invalid' });
		expect(fetcher).not.toHaveBeenCalled();
	});

	it('names a failed or cross-origin-refused request as unreachable', async () => {
		const fetcher = vi.fn(async () => {
			throw new TypeError('Failed to fetch');
		});

		await expect(fetchImportText('https://example.com/flow.json', fetcher)).rejects.toMatchObject({ problem: 'unreachable' });
	});

	it('carries the status of an answer that is not a success', async () => {
		const fetcher = vi.fn(async () => new Response('missing', { status: 404 }));

		const failure = await fetchImportText('https://example.com/flow.json', fetcher).catch((error: unknown) => error);
		expect(failure).toBeInstanceOf(ImportUrlError);
		expect(failure).toMatchObject({ problem: 'status', status: 404 });
	});
});
