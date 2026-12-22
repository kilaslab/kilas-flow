import { readFileSync } from 'node:fs';
import { basename, join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';

import { parse } from 'svelte/compiler';
import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';

import type { Definition } from '#lib/api/generated/models/index.js';
import NodeIcon from '#lib/components/workflow-editor/node-icon.svelte';
import { glyphClass, type NodeShape } from '#lib/workflow-editor/node-visual.js';

import { readAppCss } from './app-css';
import { scanSvelte, scanTs, sourceFiles, utilityOf, variantsOf, type ScanResult } from './class-scan';

// The icon size lint (FEAT-38je8w): a lucide icon renders at 14, 16 or 20 px
// only — size-3.5, size-4 or size-5 — and draws the one 1.5 px stroke that
// app.css gives every lucide svg. Enforced as part of lint:tokens.
//
// A lucide icon is a component imported from '@lucide/svelte/icons/…', or one
// passed in or derived at run time (a prop `Icon`, `{@const EmptyIcon}`,
// `<visual.icon>`): a tag named `Icon`, `…Icon` or `….icon` that the file does
// not import from anywhere else. Its class may carry no other size, its
// size/width/height props must be 14, 16 or 20, and it sets no stroke of its
// own. A parent that sizes the svgs inside it (`[&_svg]:size-4` in Button,
// Select, the dropdown items) is held to the same three sizes.
//
// The picture of a node (node-glyph.svelte: a service's logo, or the type's own
// glyph) is the exception the owner asked for on 2026-12-16: it is drawn large
// on the canvas. Its sizes are the closed set in NODE_PICTURES below.

const SRC = fileURLToPath(new URL('../../', import.meta.url));

const ICON_STEPS = new Set(['3.5', '4', '5']);
const ICON_PX = new Set([14, 16, 20]);
const SIZE_UTILITY = /^(?:size|w|h)-(.+)$/;
const LUCIDE_IMPORT = /import\s+(\w+)\s+from\s+['"]@lucide\/svelte\/icons\/[^'"]+['"]/g;
const ANY_IMPORT = /import\s+(?:type\s+)?([\w$]+)?\s*,?\s*(?:\{([^}]*)\})?\s*from\s/g;
const NAMESPACE_IMPORT = /import\s+\*\s+as\s+([\w$]+)\s+from\s/g;
const STROKE_PROPS = new Set(['strokeWidth', 'absoluteStrokeWidth', 'nonScalingStroke', 'stroke-width']);

interface Violation {
	where: string;
	what: string;
}

type AnyNode = { type?: string; [key: string]: unknown };

/** The tag names in a .svelte file that render a lucide icon. */
function iconTags(source: string): (name: string) => boolean {
	const lucide = new Set([...source.matchAll(LUCIDE_IMPORT)].map((m) => m[1]));
	const imported = new Set<string>();
	for (const m of source.matchAll(ANY_IMPORT)) {
		if (m[1]) imported.add(m[1]);
		for (const spec of (m[2] ?? '').split(',')) {
			const local = spec.split(/\s+as\s+/).pop()?.replace(/^type\s+/, '').trim();
			if (local) imported.add(local);
		}
	}
	for (const m of source.matchAll(NAMESPACE_IMPORT)) imported.add(m[1]);
	return (name) => {
		if (lucide.has(name)) return true;
		const root = name.split('.')[0];
		if (imported.has(root) && !lucide.has(root)) return false;
		return /^(?:\w*Icon|[\w.]+\.icon)$/.test(name);
	};
}

/** Every number or string literal an attribute value can take (`{14}`, `"16"`, `{small ? 14 : 16}`). */
function literalValues(node: unknown, out: Array<string | number> = []): Array<string | number> {
	if (!node || typeof node !== 'object') return out;
	if (Array.isArray(node)) {
		for (const child of node) literalValues(child, out);
		return out;
	}
	const n = node as AnyNode;
	if (n.type === 'Text') out.push(String(n.data ?? ''));
	if (n.type === 'Literal' && (typeof n.value === 'number' || typeof n.value === 'string')) out.push(n.value);
	for (const [key, value] of Object.entries(n)) {
		if (key === 'loc' || key === 'metadata' || key === 'parent') continue;
		if (value && typeof value === 'object') literalValues(value, out);
	}
	return out;
}

function lineAt(source: string, offset: number): number {
	return source.slice(0, offset).split('\n').length;
}

function svelteViolations(file: string, source: string, scan: ScanResult): Violation[] {
	const bad: Violation[] = [];
	const where = (line: number) => `${relative(SRC, file)}:${line}`;
	const isIcon = iconTags(source);

	for (const set of scan.classSets) {
		if (!set.element || !isIcon(set.element)) continue;
		for (const token of set.tokens) {
			const step = SIZE_UTILITY.exec(utilityOf(token))?.[1];
			if (step !== undefined && !ICON_STEPS.has(step)) bad.push({ where: where(set.line), what: `<${set.element}> ${token}` });
		}
	}

	const visit = (node: unknown): void => {
		if (!node || typeof node !== 'object') return;
		if (Array.isArray(node)) return node.forEach(visit);
		const n = node as AnyNode;
		if (n.type === 'Component' && typeof n.name === 'string' && isIcon(n.name)) {
			for (const attr of (n.attributes as AnyNode[]) ?? []) {
				if (attr.type !== 'Attribute') continue;
				const name = String(attr.name);
				const line = lineAt(source, Number(attr.start ?? 0));
				if (STROKE_PROPS.has(name)) {
					bad.push({ where: where(line), what: `<${n.name}> ${name}: app.css sets every lucide stroke` });
					continue;
				}
				if (name !== 'size' && name !== 'width' && name !== 'height') continue;
				const values = literalValues(attr.value);
				if (values.length === 0 || values.some((value) => !ICON_PX.has(Number(value)))) {
					bad.push({ where: where(line), what: `<${n.name}> ${name}=${values.join('|') || '(not a literal)'}` });
				}
			}
		}
		for (const [key, value] of Object.entries(n)) {
			if (key === 'loc' || key === 'metadata' || key === 'parent') continue;
			if (value && typeof value === 'object') visit(value);
		}
	};
	visit((parse(source, { modern: true }) as unknown as AnyNode).fragment);
	return bad;
}

/** A parent's `[&_svg]:size-…` (or `[&>svg]`, `*:[svg]`) sizes the icons inside it. */
function descendantViolations(file: string, scan: ScanResult): Violation[] {
	const bad: Violation[] = [];
	for (const set of scan.classSets) {
		for (const token of set.tokens) {
			if (!variantsOf(token).some((variant) => /svg/.test(variant))) continue;
			const step = SIZE_UTILITY.exec(utilityOf(token))?.[1];
			if (step !== undefined && !ICON_STEPS.has(step)) bad.push({ where: `${relative(SRC, file)}:${set.line}`, what: token });
		}
	}
	return bad;
}

function violations(file: string, source: string): Violation[] {
	if (file.endsWith('.svelte')) {
		const scan = scanSvelte(file, source);
		return [...svelteViolations(file, source, scan), ...descendantViolations(file, scan)];
	}
	return descendantViolations(file, scanTs(file, source));
}

const fixture = (name: string, source: string) => violations(join(SRC, name), source);

/** The innermost `selector { declarations }` blocks of a stylesheet, comments stripped. */
function cssRules(css: string): Array<{ selector: string; body: string }> {
	const clean = css.replace(/\/\*[\s\S]*?\*\//g, '');
	return [...clean.matchAll(/([^{};]+)\{([^{}]*)\}/g)].map((m) => ({ selector: m[1].trim(), body: m[2] }));
}

function declaration(body: string, property: string): string | undefined {
	return new RegExp(`(?:^|[;\\s])${property}\\s*:\\s*([^;]+)`).exec(body)?.[1].trim();
}

/** 14, 16 or 20 px, written in px or rem. */
function onIconScale(value: string): boolean {
	const m = /^([\d.]+)(px|rem)$/.exec(value);
	if (!m) return false;
	return ICON_PX.has(Number(m[1]) * (m[2] === 'rem' ? 16 : 1));
}

describe('lucide icons at 14, 16 or 20 px with a 1.5 px stroke (FEAT-38je8w)', () => {
	const files = sourceFiles(SRC).map((file) => ({ file, source: readFileSync(file, 'utf8') }));

	it('scans the sources it claims to scan, and its rules can fail', () => {
		expect(files.filter((f) => f.file.endsWith('.svelte')).length).toBeGreaterThan(50);
		expect(files.some((f) => f.source.includes('@lucide/svelte/icons/'))).toBe(true);

		const imported = fixture(
			'a.svelte',
			`<script>import Plus from '@lucide/svelte/icons/plus';</script><Plus class="size-3" /><Plus class="hover:size-7" /><Plus class="h-6 w-6" /><Plus class="size-[13px]" />`
		);
		expect(imported.map((v) => v.what)).toEqual(['<Plus> size-3', '<Plus> hover:size-7', '<Plus> h-6', '<Plus> w-6', '<Plus> size-[13px]']);

		const dynamic = fixture(
			'b.svelte',
			`<script>let { Icon, visual } = $props();</script><Icon class={big ? 'size-6' : 'size-4'} /><visual.icon class="size-8" />`
		);
		expect(dynamic.map((v) => v.what)).toEqual(['<Icon> size-6', '<visual.icon> size-8']);

		const props = fixture(
			'c.svelte',
			`<script>import X from '@lucide/svelte/icons/x';</script><X size={12} /><X width="24" height={16} /><X size={n} /><X strokeWidth={3} />`
		);
		expect(props.map((v) => v.what)).toEqual([
			'<X> size=12',
			'<X> width=24',
			'<X> size=(not a literal)',
			'<X> strokeWidth: app.css sets every lucide stroke'
		]);

		const parents = fixture('d.ts', `const v = "inline-flex [&_svg:not([class*='size-'])]:size-3 [&>svg]:size-6";`);
		expect(parents.map((v) => v.what)).toEqual(["[&_svg:not([class*='size-'])]:size-3", '[&>svg]:size-6']);

		const fine = fixture(
			'e.svelte',
			`<script>
				import Plus from '@lucide/svelte/icons/plus';
				import NodeIcon from './node-icon.svelte';
				import { Button } from '$lib/components/ui/button';
				let { Icon } = $props();
			</script>
			<Button size="icon" class="size-7 [&_svg]:size-4"><Plus class="size-3.5" /></Button>
			<Icon class="size-5 md:size-4" /><Plus size={16} /><NodeIcon class="size-8" />
			<span class="size-3 rounded-full"></span>`
		);
		expect(fine).toEqual([]);
	});

	it('sizes every lucide icon at 14, 16 or 20 px', () => {
		const bad = files.flatMap(({ file, source }) => violations(file, source));
		expect(bad.map((v) => `${v.where} ${v.what}`)).toEqual([]);
	});

	describe('app.css', () => {
		const rules = cssRules(readAppCss());

		it('gives every lucide svg a 1.5 px stroke that does not scale with the icon', () => {
			const stroke = rules.find((r) => /:where\(svg\.lucide\)$/.test(r.selector));
			expect(stroke, 'a :where(svg.lucide) rule').toBeDefined();
			expect(declaration(stroke!.body, 'stroke-width')).toBe('1.5');

			const nonScaling = rules.find((r) => /^:where\(svg\.lucide\)\s+\S/.test(r.selector));
			expect(nonScaling, 'a rule for the shapes inside a lucide svg').toBeDefined();
			expect(declaration(nonScaling!.body, 'vector-effect')).toBe('non-scaling-stroke');
		});

		it('sizes the icons it styles itself on the same scale, with no stroke of their own', () => {
			const iconRules = rules.filter((r) => /svg\.lucide|-icon\b/.test(r.selector) && !r.selector.startsWith(':where'));
			expect(iconRules.length).toBeGreaterThan(0);
			for (const rule of iconRules) {
				for (const property of ['width', 'height']) {
					const value = declaration(rule.body, property);
					if (value !== undefined) expect(onIconScale(value), `${rule.selector} ${property}: ${value}`).toBe(true);
				}
				expect(declaration(rule.body, 'stroke-width'), `${rule.selector} stroke-width`).toBeUndefined();
			}
		});
	});

	describe('the picture of a node', () => {
		/** Every size a node's picture is drawn at, in px; a new size is a decision, made here. */
		const NODE_PICTURES = {
			/** On a canvas tile, by its shape: a logo and a glyph alike. */
			tile: { trigger: 32, step: 32, attachment: 24, hub: 20 } satisfies Record<NodeShape, number>,
			/** In the tinted badge of the picker, the inspector and the lists (NodeIcon). */
			badge: { sm: { logo: 16, glyph: 16 }, md: { logo: 20, glyph: 20 }, lg: { logo: 24, glyph: 20 } },
			/** In a row of the logs panel. */
			log: { logo: 16, glyph: 14 }
		};
		/** The one size-N class of a class list, in px. */
		const px = (classes: string): number => {
			const steps = [...classes.matchAll(/(?<![\w:-])size-([\d.]+)(?![\w.-])/g)].map((match) => Number(match[1]) * 4);
			expect(steps, classes).toHaveLength(1);
			return steps[0];
		};

		it('is 32 px on a step and a trigger, 24 px on an attachment, 20 px on a hub', () => {
			for (const [shape, size] of Object.entries(NODE_PICTURES.tile)) expect(px(glyphClass(shape as NodeShape)), shape).toBe(size);
		});

		it('is 16, 20 or 24 px in a badge, where a lucide glyph stops at 20 px', () => {
			const base: Definition = { type: 'kilasflow.set', version: 1, displayName: 'Set', category: 'Core', group: ['transform'], source: 'builtin', icon: { light: 'builtin:pencil-line' }, inputs: [], outputs: [], parameters: [], sharedSettings: [] };
			const drawn = (definition: Definition, size: 'sm' | 'md' | 'lg') => {
				const svg = /<svg[^>]*>/.exec(render(NodeIcon, { props: { definition, size } }).body);
				return px(/class="([^"]*)"/.exec(svg![0])![1]);
			};
			for (const size of ['sm', 'md', 'lg'] as const) {
				expect(drawn(base, size), `${size} glyph`).toBe(NODE_PICTURES.badge[size].glyph);
				expect(drawn({ ...base, type: 'kilasflow.gmail' }, size), `${size} logo`).toBe(NODE_PICTURES.badge[size].logo);
			}
		});

		it('is drawn nowhere at a size of its own', () => {
			const uses = files.flatMap(({ file, source }) =>
				file.endsWith('.svelte') ? [...source.matchAll(/<NodeGlyph\s([^>]*)\/>/g)].map((match) => `${basename(file)}: ${match[1].trim()}`) : []
			);
			expect(uses.sort()).toEqual([
				'canvas-node.svelte: {visual} class={glyphClass(visual.shape)}',
				'execution-canvas-node.svelte: {visual} class={glyphClass(visual.shape)}',
				'logs-column.svelte: {visual} class="size-4" iconClass="size-3.5"',
				'node-icon.svelte: {visual} class={glyph[size]} iconClass={icon[size]}'
			]);
			const log = uses.find((use) => use.startsWith('logs-column'))!;
			expect(px(/\sclass="([^"]*)"/.exec(log)![1])).toBe(NODE_PICTURES.log.logo);
			expect(px(/iconClass="([^"]*)"/.exec(log)![1])).toBe(NODE_PICTURES.log.glyph);
		});
	});

	it('keeps this lint in the lint:tokens suite', () => {
		expect(basename(fileURLToPath(import.meta.url))).toMatch(/\.test\.ts$/);
		const pkg = JSON.parse(readFileSync(join(SRC, '../package.json'), 'utf8')) as { scripts: Record<string, string> };
		expect(pkg.scripts['lint:tokens']).toContain('src/lib/design-system');
	});
});
