import { describe, expect, it } from 'vitest';

import { CHANGELOG_URL, DOCS_URL, helpLinks } from './help-links';

describe('the Help menu links', () => {
	it('points the API reference and the OpenAPI document at the server pages', () => {
		const byKey = Object.fromEntries(helpLinks.map((link) => [link.key, link]));

		expect(byKey['api-reference'].href).toBe('/docs');
		expect(byKey['openapi'].href).toBe('/api/openapi.json');
	});

	it('opens only the off-site documentation in a new tab', () => {
		expect(helpLinks.filter((link) => link.newTab).map((link) => link.key)).toEqual(['docs']);
		expect(helpLinks.find((link) => link.key === 'docs')?.href).toBe(DOCS_URL);
		expect(new URL(DOCS_URL).pathname).toMatch(/\/docs\/src\/content\/docs$/);
		expect(new URL(CHANGELOG_URL).pathname).toMatch(/\/CHANGELOG\.md$/);
	});

	it('gives every link a visible label', () => {
		for (const link of helpLinks) expect(link.label().trim()).not.toBe('');
	});
});
