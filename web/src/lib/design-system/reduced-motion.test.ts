import { describe, expect, it } from 'vitest';

import { parseCssDuration } from '#lib/workflow-editor/motion.js';

import { appTokenSheet, readAppCss } from './app-css';
import { declarations, stylesheetBlocks } from './css-tokens';

// FEAT-zhdxc4 AC5: the reduced-motion path is token overrides, not a global
// kill. Under prefers-reduced-motion no transform or keyframe animation runs,
// colour and opacity feedback stays at 120 ms or less, and running edges and
// rings stand still. The browser half of this is
// e2e/tests/motion.spec.ts; this pins the stylesheet's shape.

const css = readAppCss();
const top = stylesheetBlocks(css);
const REDUCE = /^@media\s*\(\s*prefers-reduced-motion\s*:\s*reduce\s*\)$/;
const reduceBlocks = top.atRules.filter((rule) => REDUCE.test(rule.prelude));
const reduce = stylesheetBlocks(reduceBlocks[0]?.body ?? '');
const scales = appTokenSheet().scales;

/** Declarations of the rules in the reduce block whose selector list holds `selector`. */
function ruleWith(selector: string): Map<string, string> {
	const rule = reduce.rules.find((candidate) => candidate.selectors.includes(selector));
	expect(rule, `a rule for ${selector} in the reduced-motion block`).toBeDefined();
	return declarations(rule!.body);
}

function ms(value: string | undefined): number | null {
	const token = /^var\((--kf-dur-[\w-]+)\)$/.exec(value ?? '');
	return parseCssDuration(token ? scales.get(token[1]) : value);
}

const MOVING = /\b(transform|translate|scale|rotate|all|width|height|inset|top|left|right|bottom|margin|padding|grid-template-columns)\b/;

describe('the reduced-motion block (FEAT-zhdxc4 AC5)', () => {
	it('is one block at the top level, and the old 0.01ms kill is gone', () => {
		expect(reduceBlocks).toHaveLength(1);
		expect(css).not.toMatch(/0\.01ms/);
		expect(reduceBlocks[0].body).not.toMatch(/(^|[\s;{])(animation|transition)-duration\s*:/);
	});

	it('drops the tokens that carry movement to 0 and keeps the feedback tokens at 120 ms or less', () => {
		const root = ruleWith(':root');
		for (const name of ['--kf-dur-base', '--kf-dur-panel', '--kf-dur-exit', '--kf-dur-canvas', '--kf-dur-emphasis']) {
			expect(parseCssDuration(root.get(name)), name).toBe(0);
		}
		// The feedback tokens are not overridden, so their normal values apply.
		for (const name of ['--kf-dur-instant', '--kf-dur-fast']) {
			expect(root.has(name), name).toBe(false);
			expect(ms(scales.get(name)), name).toBeLessThanOrEqual(120);
		}
		expect(ms(root.get('--default-transition-duration'))).toBeLessThanOrEqual(120);
	});

	it('lets transitions animate colour and opacity only', () => {
		const all = ruleWith('*');
		const properties = (all.get('transition-property') ?? '').replace(/\s*!important$/, '').split(',').map((p) => p.trim());
		expect(properties).toContain('opacity');
		expect(properties).toContain('background-color');
		for (const property of properties) expect(property, property).not.toMatch(MOVING);
		expect(all.get('transition-property')).toMatch(/!important$/);
	});

	it.each([
		"[class*='animate-in']",
		"[class*='animate-out']",
		'.animate-spin',
		'.animate-ping',
		'.animate-bounce',
		'.animate-pulse',
		'.kf-skeleton',
		'.kf-run-badge',
		'.kf-run-badge-icon',
		'.kf-edge-running .svelte-flow__edge-path',
		'.svelte-flow__edge-path.kf-edge-running',
		'.svelte-flow__edge.animated path'
	])('stops %s', (selector) => {
		expect(ruleWith(selector).get('animation')).toBe('none !important');
	});

	it.each([
		["[class][data-motion='enter']", 'kf-fade-in'],
		["[class][data-motion='exit']", 'kf-fade-out']
	])('leaves %s a fade over --kf-dur-fast', (selector, keyframes) => {
		const animation = ruleWith(selector).get('animation') ?? '';
		expect(animation.split(' ')[0]).toBe(keyframes);
		expect(animation).toContain('var(--kf-dur-fast)');
		const frames = top.atRules.find((rule) => rule.prelude === `@keyframes ${keyframes}`);
		expect(frames, `@keyframes ${keyframes}`).toBeDefined();
		const animated = stylesheetBlocks(frames!.body).rules.flatMap((rule) => [...declarations(rule.body).keys()]);
		expect(animated).toEqual(['opacity']);
	});

	it('does not redefine keyframes Tailwind emits after it', () => {
		// tw-animate-css's `enter` and `exit` come last in the built sheet, so an
		// override here would silently lose (see the block's comment).
		expect(reduce.atRules.filter((rule) => rule.prelude.startsWith('@keyframes'))).toEqual([]);
	});
});
