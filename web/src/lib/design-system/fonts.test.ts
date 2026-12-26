import { existsSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import tailwindcss from '@tailwindcss/vite';
import { build } from 'vite';
import { beforeAll, describe, expect, it } from 'vitest';

import { APP_CSS_URL, appTokenSheet } from './app-css';
import { readWoff2 } from './woff2';

// FEAT-pqnxx4 criterion 5: the UI's faces come out of the binary, cost a Latin
// page at most 120 KB of woff2, bring their licence, and keep the equal-width
// digits criterion 4's `tabular-nums` relies on.
//
// The stylesheet is built here the way `pnpm build` builds it (Tailwind, then
// Vite's asset pipeline), so the files counted are the ones that ship.

const WEB = fileURLToPath(new URL('../../../', import.meta.url));
const BUDGET = 120 * 1024;

interface Face {
	family: string;
	style: string;
	weight: string;
	display: string;
	files: string[];
	ranges: Array<[number, number]>;
}

const files = new Map<string, Buffer>();
let css = '';
let faces: Face[] = [];

/** `U+0-FF,U+4??` → [[0, 0xff], [0x400, 0x4ff]] */
function ranges(list: string): Array<[number, number]> {
	return list.split(',').map((range) => {
		const [from, to] = range.trim().replace(/^U\+/i, '').split('-');
		return [parseInt(from.replaceAll('?', '0'), 16), parseInt((to ?? from).replaceAll('?', 'f'), 16)];
	});
}

function parseFaces(source: string): Face[] {
	return [...source.matchAll(/@font-face\s*\{([^}]*)\}/g)].map(([, body]) => {
		const read = (name: string) => new RegExp(`(?:^|;)\\s*${name}:\\s*([^;]+)`).exec(body)?.[1].trim() ?? '';
		return {
			family: read('font-family').replace(/["']/g, ''),
			style: read('font-style'),
			weight: read('font-weight'),
			display: read('font-display'),
			files: [...read('src').matchAll(/url\(["']?([^"')]+)["']?\)/g)].map((match) => match[1]),
			ranges: ranges(read('unicode-range'))
		};
	});
}

/** The faces a browser fetches to draw `text`, in every family. */
function facesFor(text: string): Face[] {
	const codes = [...text].map((character) => character.codePointAt(0)!);
	return faces.filter((face) => face.ranges.some(([from, to]) => codes.some((code) => code >= from && code <= to)));
}

const bytes = (list: Face[]) => list.flatMap((face) => face.files).reduce((sum, file) => sum + files.get(file.split('/').pop()!)!.length, 0);

const familyOf = (token: string) => /^\s*['"]([^'"]+)['"]/.exec(appTokenSheet().scales.get(token) ?? '')?.[1];

beforeAll(async () => {
	const result = await build({
		root: WEB,
		configFile: false,
		logLevel: 'silent',
		plugins: [tailwindcss()],
		build: { write: false, rollupOptions: { input: fileURLToPath(APP_CSS_URL) } }
	});
	for (const output of [result].flat()) {
		if (!('output' in output)) throw new Error('vite returned a watcher');
		for (const item of output.output) {
			if (item.type !== 'asset') continue;
			if (item.fileName.endsWith('.css')) css += item.source.toString();
			else files.set(item.fileName.split('/').pop()!, Buffer.from(item.source));
		}
	}
	faces = parseFaces(css);
}, 120_000);

describe('the faces the build ships', () => {
	it('declares the two families the tokens name, and no other', () => {
		expect(familyOf('--kf-font-sans')).toBe('Atkinson Hyperlegible Next Variable');
		expect(familyOf('--kf-font-mono')).toBe('JetBrains Mono Variable');
		expect(new Set(faces.map((face) => face.family))).toEqual(new Set([familyOf('--kf-font-sans'), familyOf('--kf-font-mono')]));
	});

	it('falls back to the system faces, then to a generic, for the scripts the fonts lack', () => {
		expect(appTokenSheet().scales.get('--kf-font-sans')).toMatch(/, system-ui, .*, sans-serif$/);
		expect(appTokenSheet().scales.get('--kf-font-mono')).toMatch(/, ui-monospace, .*, monospace$/);
		// Thai and Chinese; the code face alone has Vietnamese, Cyrillic and Greek.
		for (const letter of 'ก中') expect(facesFor(letter), letter).toEqual([]);
		for (const letter of 'ệжλ') expect(facesFor(letter).map((face) => face.family), letter).toEqual([familyOf('--kf-font-mono')]);
	});

	it('covers the weights 400, 500 and 600 from one variable file and never hides text while it loads', () => {
		for (const face of faces) {
			const [min, max] = face.weight.split(' ').map(Number);
			expect(min).toBeLessThanOrEqual(400);
			expect(max).toBeGreaterThanOrEqual(600);
			expect(face.display).toBe('swap');
		}
	});

	it('takes every font file from its own origin', () => {
		const sources = faces.flatMap((face) => face.files);
		expect(sources.length).toBeGreaterThan(0);
		for (const source of sources) {
			expect(source).not.toMatch(/^(?:[a-z]+:|\/\/)/i);
			expect(files.has(source.split('/').pop()!), source).toBe(true);
		}
		expect(css).not.toMatch(/@import|fonts\.(?:googleapis|gstatic)\.com/);
		expect(readFileSync(new URL('../../app.html', import.meta.url), 'utf8')).not.toMatch(/https?:\/\//);
	});

	it('costs a Latin page at most 120 KB, both families, and Latin Extended text no more', () => {
		// English and Indonesian copy, and the punctuation the messages use.
		const latin = facesFor('Jalankan otomasi 0123456789 — “…” · × é');
		expect(latin.map((face) => face.family).sort()).toEqual([familyOf('--kf-font-sans'), familyOf('--kf-font-mono')].sort());
		expect(bytes(latin)).toBeGreaterThan(0);
		expect(bytes(latin)).toBeLessThanOrEqual(BUDGET);
		expect(bytes(facesFor('Zażółć gęślą jaźń'))).toBeLessThanOrEqual(BUDGET);
	});
});

describe('digits (criterion 4 relies on these)', () => {
	const widths = (token: string, feature?: string) => {
		const face = facesFor('0').find((candidate) => candidate.family === familyOf(token) && candidate.style === 'normal')!;
		const font = readWoff2(files.get(face.files[0].split('/').pop()!)!);
		const swaps = feature ? font.substitutions(feature) : new Map<number, number>();
		return [...'0123456789'].map((digit) => {
			const glyph = font.glyph(digit);
			expect(glyph, digit).toBeGreaterThan(0);
			return font.advance(swaps.get(glyph) ?? glyph);
		});
	};

	it('the sans face has proportional digits, and tnum makes all ten one width', () => {
		expect(new Set(widths('--kf-font-sans')).size).toBeGreaterThan(1);
		expect(new Set(widths('--kf-font-sans', 'tnum')).size).toBe(1);
	});

	it('the mono face needs no feature', () => {
		expect(new Set(widths('--kf-font-mono')).size).toBe(1);
	});
});

describe('what the code face draws', () => {
	const ink = (text: string) => {
		const face = facesFor('0').find((candidate) => candidate.family === familyOf('--kf-font-mono') && candidate.style === 'normal')!;
		const font = readWoff2(files.get(face.files[0].split('/').pop()!)!);
		return [...text].map((character) => font.advance(font.glyph(character)));
	};

	// The coloured copy of an expression lies on the box's own text only while
	// every character an expression is made of is one width.
	it('gives every printable ASCII character one width', () => {
		const printable = Array.from({ length: 95 }, (_, index) => String.fromCharCode(32 + index)).join('');
		expect(new Set(ink(printable)).size).toBe(1);
	});

	it('is not asked to join operators into one sign', () => {
		expect(css).toMatch(/\.font-mono\s*\{[^}]*font-feature-settings:/);
	});
});

describe('the font licences', () => {
	const manifest = JSON.parse(readFileSync(new URL('../../../package.json', import.meta.url), 'utf8')) as Record<string, Record<string, string>>;
	const packages = Object.keys({ ...manifest.dependencies, ...manifest.devDependencies }).filter((name) => name.startsWith('@fontsource'));

	it('are OFL-1.1 and are served beside the fonts, whole', () => {
		expect(packages).toHaveLength(2);
		for (const name of packages) {
			const directory = new URL(`../../../node_modules/${name}/`, import.meta.url);
			expect(JSON.parse(readFileSync(new URL('package.json', directory), 'utf8')).license).toBe('OFL-1.1');
			const licence = readFileSync(new URL('LICENSE', directory), 'utf8');
			expect(licence).toMatch(/^Copyright .*(Atkinson Hyperlegible|JetBrains Mono)/);
			expect(licence).toContain('SIL OPEN FONT LICENSE Version 1.1');
			// Written by scripts/vendor-docs.mjs on install and before each
			// build; everything in static/ is embedded in the binary.
			const shipped = new URL(`../../../static/vendor/fonts/${name.split('/')[1]}-LICENSE.txt`, import.meta.url);
			expect(existsSync(shipped), `${shipped.pathname} is missing: run pnpm vendor-docs`).toBe(true);
			expect(readFileSync(shipped, 'utf8')).toBe(licence);
		}
	});
});
