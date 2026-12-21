import { readFileSync } from 'node:fs';
import { basename as name, join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';

import { describe, expect, it } from 'vitest';

import { scanSvelte, scanTs, sourceFiles, utilityOf, type ScanResult } from './class-scan';

// The literal lint (FEAT-egm8bf AC2), part of `pnpm lint:tokens`.
//
// 1. Colour literals: a hex, rgb()/rgba(), hsl()/hsla(), oklch()/oklab()/
//    lab()/lch() written anywhere in web/src but app.css is a colour no
//    theme can reach. A few files hold colours that are data, not styling
//    (ALLOWED, each with its reason); `oklch(from <token> …)` derives a
//    colour from a token and is not a literal.
// 2. Arbitrary type and radius classes: `text-[…]` and `rounded-[…]` sit
//    off the scale. The audit counted them; until the typography (FEAT-pqnxx4)
//    and canvas (FEAT-xj5tv6) passes remove them, the budgets below may only
//    go down. When a change removes some, lower the budget in the same change.
//
// Raw Tailwind palette classes are refused by palette-lint.test.ts, and
// duration/delay/easing classes outside the motion tokens by
// motion-lint.test.ts; both already block.

const SRC = fileURLToPath(new URL('../../', import.meta.url));

/** Files whose colour literals are data, not a style a theme should own. */
const ALLOWED: Record<string, string> = {
	'lib/design-system/color.ts': 'parses and converts colours for the contrast tests',
	'lib/design-system/contrast-pairs.ts': 'host accent samples the embed contrast test feeds the theme',
	'lib/design-system/theme-color.ts': 'the <meta name="theme-color"> fallback before the stylesheet has computed',
	'lib/design-system/state-matrix.svelte': 'fixtures for the visual harness: a brand iconColor and a host accent',
	'lib/workflow-editor/brand-marks.generated.ts': 'each brand logo in its owner\'s colours (third_party/brand-marks)'
};

/**
 * Colour literals still owed by a ticket, per file. May only go down; the
 * canvas pass (FEAT-xj5tv6) paid off the sticky swatches and tile shadows.
 */
const COLOUR_BUDGET: Record<string, number> = {};

/** Arbitrary classes owed by a ticket, in all of web/src. May only go down. */
const CLASS_BUDGET = {
	// FEAT-pqnxx4: the 11/12/13/14/16/20 px scale replaced all 216.
	text: 0,
	// What is left is geometry, not a size choice: the trigger tile's
	// half-pill left edge (half its 4.25rem height, in node-visual.ts and the
	// editor's matching skeleton) and the scroll area inheriting its parent.
	rounded: 3
};

const HEX = /#[0-9a-fA-F]{3,8}\b/g;
const FUNCTION = /\b(?:rgba?|hsla?|oklch|oklab|lab|lch)\(/g;

export interface Literal {
	where: string;
	text: string;
}

/** Colour literals in one source, comments skipped. */
export function colourLiterals(file: string, source: string): Literal[] {
	const found: Literal[] = [];
	source.split('\n').forEach((line, index) => {
		const trimmed = line.trim();
		if (trimmed.startsWith('//') || trimmed.startsWith('*') || trimmed.startsWith('/*')) return;
		const where = `${file}:${index + 1}`;
		for (const match of line.matchAll(HEX)) {
			if (![4, 5, 7, 9].includes(match[0].length)) continue;
			const before = line.slice(0, match.index);
			const after = line.slice((match.index ?? 0) + match[0].length);
			// `this.#fed`, `{#each`: a private field access or a block, not a colour.
			if (/[\w.{]$/.test(before)) continue;
			// `#fed = 0;` at the start of a class body line: a private field declaration.
			if (/^\s*(?:(?:static|readonly)\s+)*$/.test(before) && /^\s*(?:=|;|\()/.test(after)) continue;
			found.push({ where, text: match[0] });
		}
		for (const match of line.matchAll(FUNCTION)) {
			const rest = line.slice((match.index ?? 0) + match[0].length);
			// Relative colour syntax derives from a token: oklch(from var(--x) …).
			if (/^\s*from\b/.test(rest)) continue;
			// A word ending in "lab(" or "lch(" inside an identifier is not a colour.
			if (/\w$/.test(line.slice(0, match.index))) continue;
			found.push({ where, text: match[0] });
		}
	});
	return found;
}

type Kind = keyof typeof CLASS_BUDGET;

function arbitraryClasses(scans: { file: string; scan: ScanResult }[]): Record<Kind, Literal[]> {
	const out: Record<Kind, Literal[]> = { text: [], rounded: [] };
	for (const { file, scan } of scans) {
		for (const set of scan.classSets) {
			for (const token of set.tokens) {
				const utility = utilityOf(token);
				const where = `${relative(SRC, file)}:${set.line}`;
				if (/^text-\[/.test(utility)) out.text.push({ where, text: token });
				else if (/^rounded(?:-[a-z]{1,2})?-\[/.test(utility)) out.rounded.push({ where, text: token });
			}
		}
	}
	return out;
}

function report(items: Literal[]): string {
	return items.map((item) => `  ${item.where}  ${item.text}`).join('\n');
}

describe('colour and arbitrary-value literals (FEAT-egm8bf AC2)', () => {
	const files = sourceFiles(SRC);
	const sources = files.map((file) => ({ file, rel: relative(SRC, file), source: readFileSync(file, 'utf8') }));

	it('scans the sources it claims to scan, and its rules can fail', () => {
		expect(files.some((file) => file.endsWith('app.css'))).toBe(false);
		expect(files.length).toBeGreaterThan(100);
		expect(colourLiterals('a.ts', "const c = '#ff0000';").map((l) => l.text)).toEqual(['#ff0000']);
		expect(colourLiterals('a.svelte', '<div style="color: rgb(1 2 3)">').map((l) => l.text)).toEqual(['rgb(']);
		expect(colourLiterals('a.ts', "box-shadow: '0 1px 2px oklch(0 0 0 / 40%)'").map((l) => l.text)).toEqual(['oklch(']);
		expect(colourLiterals('a.ts', 'return `oklch(from ${c} var(--kf-glyph-l) min(c, 0.12) h)`;')).toEqual([]);
		expect(colourLiterals('a.ts', '\t#fed = 0;')).toEqual([]);
		expect(colourLiterals('a.ts', 'this.#fed = events.length;')).toEqual([]);
		expect(colourLiterals('a.svelte', '{#each rows as row}')).toEqual([]);
		expect(colourLiterals('a.ts', '// #ff0000 in a comment')).toEqual([]);
		expect(colourLiterals('a.svelte', '<p style="color: #ff0000;">').map((l) => l.text)).toEqual(['#ff0000']);
		expect(colourLiterals('a.ts', "const css = 'color:#fff;';").map((l) => l.text)).toEqual(['#fff']);
		const path = join(SRC, 'a.svelte');
		const scan = scanSvelte(path, '<p class="text-[0.6875rem] rounded-l-[2rem] rounded-md">x</p>');
		const classes = arbitraryClasses([{ file: path, scan }]);
		expect(classes.text.map((l) => l.text)).toEqual(['text-[0.6875rem]']);
		expect(classes.rounded.map((l) => l.text)).toEqual(['rounded-l-[2rem]']);
	});

	it('names a reason for every file allowed to hold colour literals, and each still exists', () => {
		for (const [file, reason] of Object.entries(ALLOWED)) {
			expect(reason.length, file).toBeGreaterThan(10);
			expect(sources.some((s) => s.rel === file), `${file} is allowed but no longer exists; drop it`).toBe(true);
		}
	});

	it('finds no colour literal outside app.css, the allowed files and the budget', () => {
		const over: string[] = [];
		const unbudgeted: Literal[] = [];
		for (const { rel, source } of sources) {
			if (rel in ALLOWED) continue;
			const literals = colourLiterals(rel, source);
			if (literals.length === 0) continue;
			const budget = COLOUR_BUDGET[rel];
			if (budget === undefined) unbudgeted.push(...literals);
			else if (literals.length > budget) over.push(`${rel}: ${literals.length} colour literals, budget ${budget}\n${report(literals)}`);
		}
		expect(unbudgeted, `colour literals belong in app.css as tokens:\n${report(unbudgeted)}`).toEqual([]);
		expect(over, over.join('\n')).toEqual([]);
	});

	it('keeps arbitrary text sizes and radii within their shrinking budget', () => {
		const scans = files.map((file) => {
			const source = readFileSync(file, 'utf8');
			return { file, scan: name(file).endsWith('.svelte') ? scanSvelte(file, source) : scanTs(file, source) };
		});
		const found = arbitraryClasses(scans);
		for (const kind of Object.keys(CLASS_BUDGET) as Kind[]) {
			expect(found[kind].length, `${found[kind].length} arbitrary ${kind}-[…] classes, budget ${CLASS_BUDGET[kind]}:\n${report(found[kind])}`).toBeLessThanOrEqual(
				CLASS_BUDGET[kind]
			);
		}
	});
});
