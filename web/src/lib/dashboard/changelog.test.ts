import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { describe, expect, it } from 'vitest';

import { ENTRIES_PER_SECTION, inlineParts, parseLatestRelease } from './changelog';

// A new file: help-links.test.ts covers the menu's hrefs and holds no Markdown, so the parser has nothing there to extend.
const FIXTURE = `# Changelog

## How this file is kept

- Not an entry.

## [Unreleased]

## [1.2.0] - 2026-01-05

### Added

- First entry, wrapped
  over two lines.
- Second entry:
  - a nested point
    that wraps
  - another point

### Changed

- Changed once.

### Added

- Third entry under a repeated heading.

## [1.1.0] - 2025-12-01

### Fixed

- An older fix.
`;

describe('parseLatestRelease', () => {
	it('reads the newest release that has entries, skipping an empty Unreleased', () => {
		const release = parseLatestRelease(FIXTURE);

		expect(release?.version).toBe('1.2.0');
		expect(release?.date).toBe('2026-01-05');
		expect(release?.sections.map((section) => section.title)).toEqual(['Added', 'Changed']);
	});

	it('joins wrapped lines, keeps nested bullets and merges a repeated heading', () => {
		const added = parseLatestRelease(FIXTURE)?.sections[0];

		expect(added?.items).toEqual([
			{ text: 'First entry, wrapped over two lines.', details: [] },
			{ text: 'Second entry:', details: ['a nested point that wraps', 'another point'] },
			{ text: 'Third entry under a repeated heading.', details: [] }
		]);
	});

	it('keeps the newest entries of a section and counts the rest', () => {
		const added = parseLatestRelease(FIXTURE, 2)?.sections[0];

		expect(added?.items.map((item) => item.text)).toEqual(['First entry, wrapped over two lines.', 'Second entry:']);
		expect(added?.earlier).toBe(1);
	});

	it('answers null when no release has an entry', () => {
		expect(parseLatestRelease('# Changelog\n\n## [Unreleased]\n')).toBeNull();
	});
});

describe('inlineParts', () => {
	it('reads single stars as emphasis, and leaves a cron or a product alone', () => {
		expect(inlineParts('*Execute Sub-workflow* has a mode, *Start it*: done')).toEqual([
			{ kind: 'em', text: 'Execute Sub-workflow' },
			{ kind: 'text', text: ' has a mode, ' },
			{ kind: 'em', text: 'Start it' },
			{ kind: 'text', text: ': done' }
		]);
		for (const text of ['every 0 9 * * * in UTC', '2*3*4']) expect(inlineParts(text)).toEqual([{ kind: 'text', text }]);
	});

	it('separates code, strong text and absolute links from plain text', () => {
		expect(inlineParts('Set `a.b` to **on**, see [the guide](https://example.com/guide).')).toEqual([
			{ kind: 'text', text: 'Set ' },
			{ kind: 'code', text: 'a.b' },
			{ kind: 'text', text: ' to ' },
			{ kind: 'strong', text: 'on' },
			{ kind: 'text', text: ', see ' },
			{ kind: 'link', text: 'the guide', href: 'https://example.com/guide' },
			{ kind: 'text', text: '.' }
		]);
	});

	it('drops the target of a repository-relative link', () => {
		expect(inlineParts('[`sdk/CHANGELOG.md`](sdk/CHANGELOG.md)')).toEqual([{ kind: 'text', text: '`sdk/CHANGELOG.md`' }]);
	});
});

describe('the changelog the build carries', () => {
	const file = readFileSync(fileURLToPath(new URL('../../../../CHANGELOG.md', import.meta.url)), 'utf8');

	it('is the repository CHANGELOG.md, read by vite.config.ts', () => {
		expect(__KF_CHANGELOG__).toEqual(parseLatestRelease(file));
	});

	it('has entries, none longer than the dialog shows', () => {
		expect(__KF_CHANGELOG__?.sections.length).toBeGreaterThan(0);
		for (const section of __KF_CHANGELOG__?.sections ?? []) {
			expect(section.items.length).toBeGreaterThan(0);
			expect(section.items.length).toBeLessThanOrEqual(ENTRIES_PER_SECTION);
		}
	});
});
