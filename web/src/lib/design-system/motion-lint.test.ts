import { readFileSync } from 'node:fs';
import { basename as name, join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';

import { describe, expect, it } from 'vitest';

import { readAppCss } from './app-css';
import { scanSvelte, scanTs, sourceFiles, utilityOf, type ScanResult } from './class-scan';
import { declarations, stylesheetBlocks } from './css-tokens';

// The motion lint (FEAT-zhdxc4 AC1): every transition and animation in
// web/src takes its timing from the --kf-dur-* and --kf-ease-* tokens in
// app.css. Enforced as part of lint:tokens. It fails on
//   - a raw Tailwind duration or delay class (`duration-150`, `delay-75`,
//     `duration-[200ms]`); the token form is `duration-(--kf-dur-fast)`;
//   - an easing keyword utility (`ease-linear`, `ease-in`, `ease-out`,
//     `ease-in-out`) or a bracketed curve; the token form is
//     `ease-(--kf-ease-out)`;
//   - a tw-animate-css entrance or exit (`animate-in`, `animate-out`) with no
//     token duration and easing beside it: without them it runs 150 ms on
//     the browser's `ease`;
//   - a time or a timing keyword written into a transition or animation
//     declaration: app.css outside its token block, a Svelte <style>, an
//     inline style, an arbitrary property such as `[animation-delay:120ms]`.
//     `linear` is allowed in a looping (`infinite`) animation, where a
//     curve would make the loop surge.
// Plain `transition` / `transition-colors` utilities take Tailwind's default
// duration and curve, which app.css's @theme sets to --kf-dur-fast and
// --kf-ease-standard, so they count as tokenised.

const SRC = fileURLToPath(new URL('../../', import.meta.url));

const DURATION_TOKEN = /^(?:\(--kf-dur-[\w-]+\)|\[var\(--kf-dur-[\w-]+\)\])$/;
const EASE_TOKEN = /^(?:\(--kf-ease-[\w-]+\)|\[var\(--kf-ease-[\w-]+\)\])$/;
const MOTION_PROPERTY = /^(?:transition|animation)(?:-(?:duration|delay|timing-function))?$/;
/** A time other than zero: `120ms`, `.2s`, `1.5s`. */
const TIME = /(?<![\w.-])(?:\d+\.?\d*|\.\d+)m?s\b/g;
const KEYWORD_EASE = /(?<![\w-])(?:ease(?:-in-out|-in|-out)?|cubic-bezier\(|steps\()/;
const LINEAR = /(?<![\w-])linear(?![\w-])/;

type MotionViolation = {
	where: string;
	text: string;
	why: 'raw-duration' | 'raw-delay' | 'raw-ease' | 'untimed-animate' | 'time-literal' | 'ease-literal';
};

/** What is wrong with one transition or animation value, written as CSS. */
function valueProblems(value: string): Array<'time-literal' | 'ease-literal'> {
	// Token references are the allowed form; take them out before looking.
	const bare = value.replace(/var\(\s*--kf-[\w-]+\s*\)/g, 'TOKEN').replace(/!important/g, '');
	const problems: Array<'time-literal' | 'ease-literal'> = [];
	const times = [...bare.matchAll(TIME)].filter((match) => !/^0*\.?0*m?s$/.test(match[0]));
	if (times.length > 0) problems.push('time-literal');
	if (KEYWORD_EASE.test(bare) || (LINEAR.test(bare) && !/\binfinite\b/.test(bare))) problems.push('ease-literal');
	return problems;
}

/** Every transition or animation declaration in a block of CSS (comments stripped, nested blocks included). */
function motionDeclarations(css: string): Array<{ property: string; value: string; offset: number }> {
	const found: Array<{ property: string; value: string; offset: number }> = [];
	const text = css.replace(/\/\*[\s\S]*?\*\//g, (comment) => ' '.repeat(comment.length));
	const visit = (block: string, base: number) => {
		const top = stylesheetBlocks(block);
		for (const rule of [...top.rules, ...top.atRules]) {
			const offset = base + Math.max(0, block.indexOf(rule.body));
			for (const [property, value] of declarations(rule.body)) {
				if (MOTION_PROPERTY.test(property)) found.push({ property, value, offset });
			}
			if (rule.body.includes('{')) visit(rule.body, offset);
		}
	};
	visit(text, 0);
	// A style attribute's text has no braces: read it as one rule body.
	if (!text.includes('{')) {
		for (const [property, value] of declarations(text)) if (MOTION_PROPERTY.test(property)) found.push({ property, value, offset: 0 });
	}
	return found;
}

function lineAt(source: string, offset: number): number {
	return source.slice(0, offset).split('\n').length;
}

/** Violations in the class sets, styles and inline styles of scanned sources. */
function classViolations(scans: Array<{ file: string; scan: ScanResult }>): MotionViolation[] {
	const bad: MotionViolation[] = [];
	for (const { file, scan } of scans) {
		const at = (line: number) => `${relative(SRC, file)}:${line}`;
		for (const set of scan.classSets) {
			let animates = false;
			let timed = false;
			let eased = false;
			for (const token of set.tokens) {
				const utility = utilityOf(token);
				const duration = /^(duration|delay)-(.+)$/.exec(utility);
				if (duration) {
					if (!DURATION_TOKEN.test(duration[2])) bad.push({ where: at(set.line), text: token, why: duration[1] === 'delay' ? 'raw-delay' : 'raw-duration' });
					else if (duration[1] === 'duration') timed = true;
					continue;
				}
				const ease = /^ease-(.+)$/.exec(utility);
				if (ease) {
					if (!EASE_TOKEN.test(ease[1])) bad.push({ where: at(set.line), text: token, why: 'raw-ease' });
					else eased = true;
					continue;
				}
				if (utility === 'animate-in' || utility === 'animate-out') {
					animates = true;
					continue;
				}
				const property = /^\[((?:transition|animation)[a-z-]*):(.+)\]$/.exec(utility);
				if (property && MOTION_PROPERTY.test(property[1])) {
					for (const why of valueProblems(property[2].replace(/_/g, ' '))) bad.push({ where: at(set.line), text: token, why });
					continue;
				}
				const arbitraryAnimation = /^animate-\[(.+)\]$/.exec(utility);
				if (arbitraryAnimation) {
					for (const why of valueProblems(arbitraryAnimation[1].replace(/_/g, ' '))) bad.push({ where: at(set.line), text: token, why });
				}
			}
			if (animates && (!timed || !eased)) bad.push({ where: at(set.line), text: set.tokens.filter((t) => /animate-(in|out)$/.test(t)).join(' '), why: 'untimed-animate' });
			for (const declaration of motionDeclarations(set.style)) {
				for (const why of valueProblems(declaration.value)) bad.push({ where: at(set.line), text: `${declaration.property}: ${declaration.value}`, why });
			}
		}
		for (const style of scan.styles) {
			for (const declaration of motionDeclarations(style.css)) {
				for (const why of valueProblems(declaration.value)) {
					bad.push({ where: at(style.line + lineAt(style.css, declaration.offset) - 1), text: `${declaration.property}: ${declaration.value}`, why });
				}
			}
		}
	}
	return bad;
}

/** Violations in a stylesheet such as app.css. */
function cssViolations(file: string, css: string): MotionViolation[] {
	const bad: MotionViolation[] = [];
	for (const declaration of motionDeclarations(css)) {
		for (const why of valueProblems(declaration.value)) {
			bad.push({ where: `${file}:${lineAt(css, declaration.offset)}`, text: `${declaration.property}: ${declaration.value}`, why });
		}
	}
	return bad;
}

/**
 * Class sets that transition on Tailwind's default duration (a `transition*`
 * utility with no duration token beside it): tokenised through @theme, and
 * counted for the report.
 */
function defaultTransitions(scans: Array<{ file: string; scan: ScanResult }>): number {
	let count = 0;
	for (const { scan } of scans) {
		for (const set of scan.classSets) {
			const utilities = set.tokens.map(utilityOf);
			if (!utilities.some((u) => /^transition(?:-|$)/.test(u) && u !== 'transition-none')) continue;
			if (utilities.some((u) => u.startsWith('duration-'))) continue;
			count += 1;
		}
	}
	return count;
}

const fixture = (file: string, source: string): { file: string; scan: ScanResult } => {
	const path = join(SRC, file);
	return { file: path, scan: file.endsWith('.svelte') ? scanSvelte(path, source) : scanTs(path, source) };
};

describe('motion timing comes from the tokens (FEAT-zhdxc4 AC1)', () => {
	const scans = sourceFiles(SRC).map((file) => {
		const source = readFileSync(file, 'utf8');
		return { file, scan: name(file).endsWith('.svelte') ? scanSvelte(file, source) : scanTs(file, source) };
	});
	const css = readAppCss();

	it('scans the sources it claims to scan, and its rules can fail', () => {
		expect(scans.flatMap((s) => s.scan.classSets).length).toBeGreaterThan(0);

		const raw = fixture('a.svelte', '<p class="transition-colors duration-150 hover:delay-75 data-open:duration-[200ms]">x</p>');
		expect(classViolations([raw]).map((v) => v.why)).toEqual(['raw-duration', 'raw-delay', 'raw-duration']);

		const eases = fixture('b.ts', "const c = 'ease-linear ease-in ease-out ease-in-out ease-[cubic-bezier(0,0,1,1)]';");
		expect(classViolations([eases]).map((v) => v.why)).toEqual(Array(5).fill('raw-ease'));

		const untimed = fixture('c.svelte', '<div class="data-open:animate-in data-closed:animate-out fade-in-0">x</div>');
		expect(classViolations([untimed]).map((v) => v.why)).toEqual(['untimed-animate']);

		const literals = fixture(
			'd.svelte',
			'<span class="[animation-delay:120ms] animate-[spin_2s_ease-in-out]" style="transition: opacity 200ms ease">x</span><style>.a { transition: color .15s; }</style>'
		);
		expect(classViolations([literals]).map((v) => v.why).sort()).toEqual(['ease-literal', 'ease-literal', 'time-literal', 'time-literal', 'time-literal', 'time-literal']);

		expect(cssViolations('x.css', '.p { transition: scale 120ms ease; } @media (hover) { .q { animation: spin 1s linear; } }').map((v) => v.why)).toEqual([
			'time-literal',
			'ease-literal',
			'time-literal',
			'ease-literal'
		]);

		const tokenised = fixture(
			'e.svelte',
			'<div class="transition-colors duration-(--kf-dur-fast) ease-(--kf-ease-out) data-open:animate-in data-closed:duration-(--kf-dur-exit) [animation-delay:var(--kf-dur-fast)]" style="transition: opacity var(--kf-dur-base) var(--kf-ease-standard)">x</div>'
		);
		expect(classViolations([tokenised])).toEqual([]);
		expect(cssViolations('y.css', '.r { animation: march var(--kf-march) linear infinite; transition: none; animation-delay: 0s; }')).toEqual([]);
	});

	it('finds no raw duration, delay or easing class', () => {
		expect(classViolations(scans).filter((v) => v.why.startsWith('raw-'))).toEqual([]);
	});

	it('gives every tw-animate-css entrance and exit a token duration and easing', () => {
		expect(classViolations(scans).filter((v) => v.why === 'untimed-animate')).toEqual([]);
	});

	it('finds no time or timing keyword in a transition or animation outside the token block', () => {
		expect(classViolations(scans).filter((v) => v.why.endsWith('-literal'))).toEqual([]);
		expect(cssViolations('app.css', css)).toEqual([]);
	});

	it("sets Tailwind's default transition to the tokens, so a plain `transition` is tokenised", () => {
		const theme = stylesheetBlocks(css).atRules.filter((rule) => rule.prelude === '@theme');
		const values = new Map(theme.flatMap((rule) => [...declarations(rule.body)]));
		expect(values.get('--default-transition-duration')).toBe('var(--kf-dur-fast)');
		expect(values.get('--default-transition-timing-function')).toBe('var(--kf-ease-standard)');
		// The count is for the record (FEAT-zhdxc4's baseline was 63); each of
		// them now runs on --kf-dur-fast and --kf-ease-standard.
		expect(defaultTransitions(scans)).toBeGreaterThan(0);
	});
});
