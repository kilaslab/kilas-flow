import { readFileSync } from 'node:fs';
import { relative } from 'node:path';
import { fileURLToPath } from 'node:url';

import { describe, expect, it } from 'vitest';

import { sourceFiles } from './class-scan';

// FEAT-pqnxx4 criterion 4: a table cell that shows a timestamp or a duration
// sets tabular-nums, so the column lines up digit for digit, and no table
// header shouts in uppercase.

const SRC = fileURLToPath(new URL('../../', import.meta.url));

/** A table cell whose whole content opens with a timestamp or duration formatter. */
const TIME_CELL = /<(Table\.Cell|td)\b([^>]*)>\s*\{(?:format(?:Timestamp|Duration)|when)\(/g;
/** A header element, or a `[&_th]:` variant, carrying `uppercase`. */
const SHOUTING_HEADER = /<(?:Table\.Head|th)\b[^>]*\bclass="[^"]*\buppercase\b|\[&_th\]:uppercase\b/g;

function untabular(file: string, source: string): string[] {
	const bad: string[] = [];
	for (const match of source.matchAll(TIME_CELL)) {
		const cls = /class="([^"]*)"/.exec(match[2])?.[1] ?? '';
		if (!/\btabular-nums\b/.test(cls)) {
			const line = source.slice(0, match.index).split('\n').length;
			bad.push(`${relative(SRC, file)}:${line}`);
		}
	}
	return bad;
}

function shouting(file: string, source: string): string[] {
	return [...source.matchAll(SHOUTING_HEADER)].map((match) => `${relative(SRC, file)}:${source.slice(0, match.index).split('\n').length}`);
}

const files = sourceFiles(SRC).filter((file) => file.endsWith('.svelte'));

describe('table numerals (FEAT-pqnxx4 criterion 4)', () => {
	it('catches what it claims to catch', () => {
		expect(untabular('x.svelte', '<Table.Cell class="px-3">{formatTimestamp(a)}</Table.Cell>')).toHaveLength(1);
		expect(untabular('x.svelte', '<td>{formatDuration(a)}</td>')).toHaveLength(1);
		expect(untabular('x.svelte', '<Table.Cell class="px-3 tabular-nums">{formatTimestamp(a)}</Table.Cell>')).toEqual([]);
		expect(shouting('x.svelte', '<Table.Head class="text-xs uppercase">')).toHaveLength(1);
		expect(shouting('x.svelte', '<table class="[&_th]:uppercase">')).toHaveLength(1);
		expect(shouting('x.svelte', '<Table.Head class="text-xs">')).toEqual([]);
	});

	it('scans a real number of table cells', () => {
		const cells = files.reduce((count, file) => count + [...readFileSync(file, 'utf8').matchAll(TIME_CELL)].length, 0);
		expect(cells).toBeGreaterThanOrEqual(4);
	});

	it('sets tabular-nums on every timestamp and duration cell', () => {
		expect(files.flatMap((file) => untabular(file, readFileSync(file, 'utf8')))).toEqual([]);
	});

	it('keeps table headers in sentence case', () => {
		expect(files.flatMap((file) => shouting(file, readFileSync(file, 'utf8')))).toEqual([]);
	});
});
