import { readFileSync } from 'node:fs';
import { join } from 'node:path';

import Pencil from '@lucide/svelte/icons/pencil';
import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';

import { buttonVariants } from '#lib/components/ui/button/index.js';
import { cn } from '#lib/utils.js';

import RowActions from './row-actions.svelte';

// FEAT-f3hx3a criteria 1, 3 and 5. The menu's own behaviour (keyboard, focus
// return, colours at rest and on focus) needs a browser and is covered by
// e2e/tests/row-actions.spec.ts.

type Props = Parameters<typeof RowActions>[1];
const markup = (props: Props) => render(RowActions, { props }).body.replace(/<!--.*?-->/g, '');
const noop = () => {};

describe('row actions', () => {
	it('draws an inline action and a menu button, each named, with a tooltip, at 24 px and without a fill or an outline', () => {
		const html = markup({
			label: 'Actions for Billing',
			primary: { icon: Pencil, label: 'Edit Billing', onclick: noop },
			actions: [{ label: 'Delete', destructive: true, onSelect: noop }]
		});
		const buttons = html.match(/<button[^>]*>/g) ?? [];
		expect(buttons).toHaveLength(2);
		for (const [index, name] of ['Edit Billing', 'Actions for Billing'].entries()) {
			expect(buttons[index]).toContain(`aria-label="${name}"`);
			expect(buttons[index]).toContain(`title="${name}"`);
			expect(buttons[index]).toMatch(/\bsize-6\b/);
			expect(buttons[index]).toContain('border-transparent');
			expect(buttons[index]).not.toMatch(/(?<![\w:-])(?:bg-(?!clip)|border-border|text-destructive)/);
		}
		expect(buttons[1]).toContain('aria-haspopup="menu"');
		expect(buttons[1]).toContain('aria-expanded="false"');
	});

	it('draws no menu button for a row with nothing in its menu', () => {
		const html = markup({ label: 'Actions for a run', primary: { icon: Pencil, label: 'Stop', onclick: noop, disabled: true } });
		expect(html.match(/<button[^>]*>/g)).toHaveLength(1);
		expect(html).toMatch(/<button[^>]*\sdisabled/);
		expect(html).not.toContain('aria-haspopup');
	});
});

const ROUTES = join(import.meta.dirname, '../../../routes/(dashboard)');
const LISTS = {
	workflows: { path: 'app/workflows/+page.svelte', each: '{#each rows as workflow' },
	executions: { path: 'executions/+page.svelte', each: '{#each page.items as item' },
	credentials: { path: 'credentials/+page.svelte', each: '{#each rows as credential' },
	datastores: { path: 'datastores/+page.svelte', each: '{#each rows as datastore' },
	'API keys': { path: 'settings/+page.svelte', each: '{#each rows as key' },
	variables: { path: '../../lib/components/dashboard/variables-section.svelte', each: '{#each rows as variable' },
	schedules: { path: 'schedules/+page.svelte', each: '{#each rows as schedule' },
	'endpoint keys': { path: '../../lib/endpoints/endpoint-keys.svelte', each: '{#each keys as key' }
};

/** The markup of one row: from its `{#each` to the matching `{/each}`. */
function rowSource({ path, each }: { path: string; each: string }): string {
	const source = readFileSync(join(ROUTES, path), 'utf8');
	const start = source.indexOf(each);
	expect(start, `${path} has ${each}`).toBeGreaterThan(-1);
	let depth = 0;
	for (const match of source.slice(start).matchAll(/\{#each|\{\/each\}/g)) {
		depth += match[0] === '{#each' ? 1 : -1;
		if (depth === 0) return source.slice(start, start + match.index);
	}
	throw new Error(`${path}: ${each} is not closed`);
}

/** Buttons of a row drawn with a fill or an outline, as written in the source. */
function heavyButtons(row: string): string[] {
	return [...row.matchAll(/<(Button|button|[A-Z]\w*\.Trigger)\b(?:[^>{]|\{[^{}]*(?:\{[^{}]*\}[^{}]*)*\})*>/g)]
		.map(([tag, element]) => ({ tag, element }))
		.filter(({ tag, element }) => {
			const variant = /\bvariant="(\w+)"/.exec(tag)?.[1] ?? 'default';
			const own = /\bclass="([^"]*)"/.exec(tag)?.[1] ?? '';
			const classes = element === 'Button' ? cn(buttonVariants({ variant: variant as 'default' }), own) : own;
			return classes.split(/\s+/).some((token) => token === 'border-border' || (token === 'border' && !classes.includes('border-transparent')) || /^bg-(?!clip|transparent)/.test(token));
		})
		.map(({ tag }) => tag);
}

describe('the dashboard lists', () => {
	it.each(Object.entries(LISTS))('%s: rows act through RowActions, with at most one filled or outline button', (_, list) => {
		const row = rowSource(list);
		expect(row).toContain('<RowActions');
		expect(heavyButtons(row).length).toBeLessThanOrEqual(1);
		// A destructive control of its own would be red before anyone reached for it.
		expect(row).not.toMatch(/<(?:Button|button)\b[^>]*text-destructive/);
		expect(row).not.toContain('<Trash2');
	});

	it('counts what it claims to count', () => {
		expect(heavyButtons('<Button variant="outline" onclick={() => open({ a: 1 })}>Edit</Button>')).toHaveLength(1);
		expect(heavyButtons('<Button onclick={save}>Save</Button>')).toHaveLength(1);
		expect(heavyButtons('<Dropdown.Trigger class="size-7 rounded-md border border-border">')).toHaveLength(1);
		expect(heavyButtons('<Button variant="ghost">Edit</Button><button class="hover:bg-muted">x</button>')).toEqual([]);
	});

	it('right-aligns its numbers in tabular figures, header included', () => {
		const cell = (row: string, testid: string) => {
			const tag = row.match(/<[\w.]+\b[^<>]*>/g)?.find((candidate) => candidate.includes(`data-testid="${testid}"`)) ?? '';
			return /class="([^"]*)"/.exec(tag)?.[1].split(/\s+/) ?? [];
		};
		for (const [list, testid] of [
			['workflows', 'workflow-revision'],
			['executions', 'execution-duration'],
			['datastores', 'datastore-column-count']
		] as const) {
			expect(cell(rowSource(LISTS[list]), testid), testid).toEqual(expect.arrayContaining(['text-right', 'tabular-nums']));
		}
		// Executions is the one list with column headers.
		const executions = readFileSync(join(ROUTES, LISTS.executions.path), 'utf8');
		expect(executions).toMatch(/<Table\.Head\b[^>]*class="[^"]*\btext-right\b[^"]*"[^>]*>\{m\.executions_duration\(\)\}/);
	});
});
