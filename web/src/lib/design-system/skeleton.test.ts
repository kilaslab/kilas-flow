import { readFileSync } from 'node:fs';
import { basename as name, relative } from 'node:path';
import { fileURLToPath } from 'node:url';

import { describe, expect, it } from 'vitest';

import { readAppCss } from './app-css';
import { scanSvelte, scanTs, sourceFiles, utilityOf } from './class-scan';
import { declarations, stylesheetBlocks } from './css-tokens';

// FEAT-zhdxc4 AC4: loading placeholders are token-driven skeletons. There is
// one skeleton style, the `kf-skeleton` utility in app.css: a block in
// --kf-skeleton whose sheen sweeps once every --kf-shimmer. The reduced-motion
// half (the sheen stands still) is pinned in reduced-motion.test.ts.

const SRC = fileURLToPath(new URL('../../', import.meta.url));
const top = stylesheetBlocks(readAppCss());

function atRule(prelude: string): Map<string, string> {
	const rule = top.atRules.find((candidate) => candidate.prelude === prelude);
	expect(rule, prelude).toBeDefined();
	return declarations(rule!.body);
}

describe('the skeleton utility', () => {
	it('fills with --kf-skeleton and sweeps its sheen over --kf-shimmer', () => {
		const skeleton = atRule('@utility kf-skeleton');
		expect(skeleton.get('background-color')).toBe('var(--kf-skeleton)');
		expect(skeleton.get('background-image')).toContain('var(--kf-skeleton)');
		expect(skeleton.get('animation')).toBe('kf-shimmer var(--kf-shimmer) linear infinite');
	});

	it('moves only the background, and rests with the sheen off the box', () => {
		const frames = top.atRules.find((rule) => rule.prelude === '@keyframes kf-shimmer');
		expect(frames).toBeDefined();
		const steps = stylesheetBlocks(frames!.body).rules;
		const animated = steps.flatMap((rule) => [...declarations(rule.body).keys()]);
		expect(new Set(animated)).toEqual(new Set(['background-position']));
		// Where the animation is stopped (reduced motion) the block shows its
		// resting position, which is the first frame: the sheen off the left edge.
		const from = steps.find((rule) => rule.selectors.includes('from'));
		expect(declarations(from!.body).get('background-position')).toBe(atRule('@utility kf-skeleton').get('background-position'));
	});

	it('is the only skeleton style in the sources: no pulsing muted blocks', () => {
		const pulsing: string[] = [];
		let used = 0;
		for (const file of sourceFiles(SRC)) {
			const source = readFileSync(file, 'utf8');
			const scan = name(file).endsWith('.svelte') ? scanSvelte(file, source) : scanTs(file, source);
			for (const set of scan.classSets) {
				const utilities = set.tokens.map(utilityOf);
				if (utilities.includes('kf-skeleton')) used += 1;
				if (utilities.includes('animate-pulse') && utilities.some((utility) => utility.startsWith('bg-muted'))) pulsing.push(`${relative(SRC, file)}:${set.line}`);
			}
		}
		expect(pulsing).toEqual([]);
		expect(used).toBeGreaterThan(0);
	});
});
