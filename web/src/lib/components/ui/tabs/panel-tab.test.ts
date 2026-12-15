import { readFileSync } from 'node:fs';
import { join } from 'node:path';

import { describe, expect, it } from 'vitest';

import { TOKEN_PAIRS } from '#lib/design-system/contrast-pairs.js';

import { panelTabClass, panelTabListClass } from './panel-tab.js';

const EDITOR = join(process.cwd(), 'src/lib/components/workflow-editor');
const source = (file: string) => readFileSync(join(EDITOR, file), 'utf8');
const tokens = (classes: string) => classes.split(/\s+/);

describe('the panel tab style (FEAT-kpn0m3 AC4)', () => {
	it('is 28px tall, 13px at weight 500, with a 2px --kf-selection underline when selected', () => {
		const classes = tokens(panelTabClass);

		expect(classes).toContain('h-7');
		expect(classes).toContain('text-[0.8125rem]');
		expect(classes).toContain('font-medium');
		expect(classes).toContain('border-b-2');
		expect(classes).toContain('border-transparent');
		expect(classes).toContain('aria-selected:border-(--kf-selection)');
	});

	it('keeps the same weight when selected, so selecting a tab never shifts its neighbours', () => {
		expect(tokens(panelTabClass).filter((token) => token.startsWith('aria-selected:font-'))).toEqual([]);
	});

	it('draws the underline in a colour checked at 3:1 against the panel and the sheet', () => {
		for (const surface of ['--kf-panel', '--kf-overlay']) {
			expect(TOKEN_PAIRS).toContainEqual(expect.objectContaining({ fg: '--kf-selection', bg: surface, kind: 'non-text', min: 3 }));
		}
	});

	it('rules the tab row off from the panel below', () => {
		expect(tokens(panelTabListClass)).toEqual(expect.arrayContaining(['flex', 'border-b', 'border-border']));
	});
});

describe('every editor panel tab uses it', () => {
	it('the inspector and the run panel: each role="tab" button takes panelTabClass and its row panelTabListClass', () => {
		for (const file of ['properties-panel.svelte', 'execution-trace.svelte']) {
			const text = source(file);
			const tabs = [...text.matchAll(/<button\b[^>]*role="tab"[^>]*>/g)].map((match) => match[0]);
			const lists = [...text.matchAll(/<div\b[^>]*role="tablist"[^>]*>/g)].map((match) => match[0]);

			expect(tabs.length, file).toBeGreaterThanOrEqual(2);
			for (const tab of tabs) expect(tab, file).toContain('class={panelTabClass}');
			expect(lists.length, file).toBe(1);
			expect(lists[0], file).toContain('{panelTabListClass}');
		}
	});

	it('the version history: its triggers take panelTabClass, not the generic line tabs', () => {
		const text = source('version-panel.svelte');
		const triggers = [...text.matchAll(/<TabsPrimitive\.Trigger\b[^>]*>/g)].map((match) => match[0]);

		expect(triggers).toHaveLength(2);
		for (const trigger of triggers) expect(trigger).toContain('class={Tabs.panelTabClass}');
		expect(text).toContain('<TabsPrimitive.List class="{Tabs.panelTabListClass} px-4">');
		expect(text).not.toMatch(/<Tabs\.(?:List|Trigger)\b/);
	});
});
