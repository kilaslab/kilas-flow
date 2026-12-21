import { readFileSync } from 'node:fs';
import { join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';

import { describe, expect, it } from 'vitest';

import { appTokenSheet } from './app-css';
import { scanSvelte, sourceFiles, utilityOf, type ClassSet } from './class-scan';
import { tokenEnv } from './css-tokens';

// FEAT-3ykb4v criterion 1: an overlay surface (bg-popover: menus, popovers,
// toolbars, toasts, dialogs) takes its shadow from the elevation tokens,
// --kf-shadow-2 for things that float over the page and --kf-shadow-3 for
// dialogs. Tailwind's stock shadow-sm…2xl is not part of the system.

const SRC = fileURLToPath(new URL('../../', import.meta.url));
const STOCK_SHADOW = /^shadow(?:-(?:2xs|xs|sm|md|lg|xl|2xl))?$/;
const TOKEN_SHADOW = /^shadow-\(--kf-shadow-[23]\)$/;

function offenders(sets: ClassSet[]): string[] {
	const bad: string[] = [];
	for (const set of sets) {
		const utilities = set.tokens.map(utilityOf);
		if (!utilities.includes('bg-popover')) continue;
		const stock = utilities.filter((utility) => STOCK_SHADOW.test(utility));
		if (stock.length > 0) bad.push(`${relative(SRC, set.file)}:${set.line} ${stock.join(' ')}`);
	}
	return bad;
}

function tokenShadowed(sets: ClassSet[]): number {
	return sets.filter((set) => {
		const utilities = set.tokens.map(utilityOf);
		return utilities.includes('bg-popover') && utilities.some((utility) => TOKEN_SHADOW.test(utility));
	}).length;
}

const scans = sourceFiles(SRC)
	.filter((file) => file.endsWith('.svelte'))
	.map((file) => scanSvelte(file, readFileSync(file, 'utf8')));
const sets = scans.flatMap((scan) => scan.classSets);

describe('overlay elevation (FEAT-3ykb4v criterion 1)', () => {
	it('flags a stock shadow on an overlay and passes a token one', () => {
		const file = join(SRC, 'fixture.svelte');
		expect(offenders(scanSvelte(file, '<div class="bg-popover shadow-md"></div>').classSets)).toHaveLength(1);
		expect(offenders(scanSvelte(file, '<div class="bg-popover hover:shadow-xl"></div>').classSets)).toHaveLength(1);
		expect(offenders(scanSvelte(file, '<div class="bg-popover shadow-(--kf-shadow-2)"></div>').classSets)).toEqual([]);
		expect(offenders(scanSvelte(file, '<div class="bg-card shadow-md"></div>').classSets)).toEqual([]);
	});

	it('scans the overlays it claims to scan', () => {
		expect(tokenShadowed(sets)).toBeGreaterThanOrEqual(12);
	});

	it('gives every overlay surface an elevation token, never a stock shadow', () => {
		expect(offenders(sets)).toEqual([]);
	});
});

// The overlay surface reads as raised: in dark, --kf-overlay sits at least
// ΔL 0.08 above the page background (audit §5, FEAT-3ykb4v criterion 1).
describe('overlay lift (FEAT-3ykb4v criterion 1)', () => {
	it('keeps --kf-overlay ≥ ΔL 0.08 above --kf-bg in dark', () => {
		const env = tokenEnv(appTokenSheet(), 'dark');
		expect(env.color('--kf-overlay').l - env.color('--kf-bg').l).toBeGreaterThanOrEqual(0.08);
	});
});
