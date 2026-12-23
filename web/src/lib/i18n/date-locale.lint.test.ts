import { describe, expect, it } from 'vitest';

// `toLocaleString()` without a locale writes in the browser's language: an
// Indonesian editor on an English machine showed "Dec 23, 06:36:08 AM" and
// "1,204 items". Every date and number names whose language it is in.
const SOURCES = { ...import.meta.glob('/src/**/*.svelte', { query: '?raw', import: 'default', eager: true }), ...import.meta.glob(['/src/**/*.ts', '!/src/**/*.test.ts', '!/src/lib/paraglide/**', '!/src/lib/api/generated/**'], { query: '?raw', import: 'default', eager: true }) } as Record<string, string>;
const WITHOUT_LOCALE = /\.toLocale(?:Date|Time)?String\(\s*(?:\)|undefined\b|\{)|new Intl\.(?:DateTime|Number|RelativeTime|List)Format\(\s*(?:\)|undefined\b|\{)/g;

describe('dates and numbers in the reader’s language', () => {
	it('name their locale wherever they are written', () => {
		expect(Object.keys(SOURCES).length).toBeGreaterThan(200);
		const found = Object.entries(SOURCES).flatMap(([file, source]) => [...source.matchAll(WITHOUT_LOCALE)].map((match) => `${file}: ${match[0]}`));
		expect(found).toEqual([]);
	});
});
