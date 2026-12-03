import { existsSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { describe, expect, it } from 'vitest';

import { CHANGELOG_URL, DOCS_URL, helpLinks, instanceConfigLinks } from './help-links';

describe('the Help menu links', () => {
	it('points the API reference and the OpenAPI document at the server pages', () => {
		const byKey = Object.fromEntries(helpLinks.map((link) => [link.key, link]));

		expect(byKey['api-reference'].href).toBe('/docs');
		expect(byKey['openapi'].href).toBe('/api/openapi.json');
	});

	it('opens only the off-site documentation in a new tab', () => {
		expect(helpLinks.filter((link) => link.newTab).map((link) => link.key)).toEqual(['docs']);
		expect(helpLinks.find((link) => link.key === 'docs')?.href).toBe(DOCS_URL);
		// The published site, which is built with this base path (docs/astro.config.mjs).
		expect(DOCS_URL).toBe('https://kilaslab.github.io/kilas-flow');
		expect(new URL(CHANGELOG_URL).pathname).toMatch(/\/CHANGELOG\.md$/);
	});

	it('gives every link a visible label', () => {
		for (const link of helpLinks) expect(link.label().trim()).not.toBe('');
	});

	// Settings points at these instead of offering a form (FEAT-a3dwj2), so
	// each has to be a page the repository really holds.
	it('points the instance configuration links at documentation pages that exist', () => {
		const docsRoot = fileURLToPath(new URL('../../../../docs/src/content/docs', import.meta.url));
		expect(instanceConfigLinks.map((link) => link.key)).toEqual(['node-packs', 'embedding', 'tenants']);
		for (const link of instanceConfigLinks) {
			expect(link.href.startsWith(`${DOCS_URL}/`), link.href).toBe(true);
			// A site page `/guides/embedding/` is built from `guides/embedding.md`.
			expect(link.href.endsWith('/'), link.href).toBe(true);
			expect(existsSync(`${docsRoot}${link.href.slice(DOCS_URL.length, -1)}.md`), link.href).toBe(true);
			expect(link.label().trim()).not.toBe('');
		}
	});
});
