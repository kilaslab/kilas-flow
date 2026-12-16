import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';

import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';

import FilePicker from './file-picker.svelte';
import OptionSelect, { optionKey, optionLabel, optionValue } from './option-select.svelte';

/** Server-rendered markup, hydration markers removed. */
const html = (body: string) => body.replace(/<!--.*?-->/g, '');

const statuses = [
	{ value: '', label: 'All statuses' },
	{ value: 'failed', label: 'Failed' },
	{ value: 'succeeded', label: 'Succeeded' }
];

describe('the dashboard option select (FEAT-f3hx3a)', () => {
	it('carries every value, the empty "All" one included, through a key that is never empty', () => {
		for (const { value } of statuses) {
			expect(optionKey(value)).not.toBe('');
			expect(optionValue(optionKey(value))).toBe(value);
		}
		// A key that is not one of ours comes back untouched.
		expect(optionValue('failed')).toBe('failed');
	});

	it('shows the chosen label, or the bare value when no option names it', () => {
		expect(optionLabel(statuses, '')).toBe('All statuses');
		expect(optionLabel(statuses, 'failed')).toBe('Failed');
		expect(optionLabel(statuses, 'wf_gone')).toBe('wf_gone');
	});

	it('renders a labelled combobox button showing the chosen option, not a native select', () => {
		const markup = html(
			render(OptionSelect, {
				props: { id: 'execution-status', value: 'failed', options: statuses, 'data-testid': 'status-filter', 'aria-describedby': 'hint' }
			}).body
		);
		expect(markup).not.toContain('<select');
		const trigger = markup.match(/<button[^>]*>/)?.[0] ?? '';
		expect(trigger).toContain('id="execution-status"');
		expect(trigger).toContain('role="combobox"');
		expect(trigger).toContain('aria-haspopup="listbox"');
		expect(trigger).toContain('aria-expanded="false"');
		expect(trigger).toContain('data-testid="status-filter"');
		expect(trigger).toContain('aria-describedby="hint"');
		expect(trigger).toContain('type="button"');
		expect(markup).toMatch(/<span data-slot="select-value"[^>]*>Failed<\/span>/);
		// Shown as a value, not as a placeholder: "All" is a choice too.
		expect(trigger).not.toMatch(/\sdata-placeholder(=|\s|>)/);
		expect(html(render(OptionSelect, { props: { value: '', options: statuses } }).body)).not.toMatch(/\sdata-placeholder(=|\s|>)/);
	});

	it('passes disabled to the trigger', () => {
		const trigger = html(render(OptionSelect, { props: { value: '', options: statuses, disabled: true } }).body).match(/<button[^>]*>/)?.[0];
		expect(trigger).toMatch(/ disabled(=|\s|>)/);
	});
});

describe('the dashboard file picker (FEAT-f3hx3a)', () => {
	const picker = (props: Partial<{ fileName: string | null; describedby: string }> = {}) =>
		html(render(FilePicker, { props: { id: 'import-file', accept: '.json', ...props } }).body);

	it('keeps the native input as the control, visually hidden but focusable', () => {
		const input = picker().match(/<input[^>]*>/)?.[0] ?? '';
		expect(input).toContain('id="import-file"');
		expect(input).toContain('type="file"');
		expect(input).toContain('accept=".json"');
		expect(input).toContain('sr-only');
		expect(input).not.toContain('tabindex');
		expect(input).not.toContain('aria-hidden');
		expect(input).not.toMatch(/class="[^"]*\bhidden\b/);
	});

	it('draws the button as a label of the input and says which file is chosen', () => {
		const empty = picker();
		expect(empty).toMatch(/<label[^>]*for="import-file"[^>]*>[\s\S]*Choose file<\/label>/);
		expect(empty).toContain('No file chosen');
		expect(empty).toMatch(/focus-within-ring/);

		const chosen = picker({ fileName: 'flow.json', describedby: 'import-hint' });
		expect(chosen).toContain('>flow.json</span>');
		expect(chosen).not.toContain('No file chosen');
		expect(chosen.match(/<input[^>]*>/)?.[0]).toContain('aria-describedby="import-file-chosen import-hint"');
	});
});

// AC2 of FEAT-f3hx3a, held: the dashboard's own routes draw no native select
// and no bare file input. Shared components they render are checked by name.
describe('dashboard routes use the styled controls', () => {
	const routes = new URL('../../../routes/(dashboard)', import.meta.url).pathname;
	const files = (dir: string): string[] =>
		readdirSync(dir, { withFileTypes: true }).flatMap((entry) =>
			entry.isDirectory() ? files(join(dir, entry.name)) : entry.name.endsWith('.svelte') ? [join(dir, entry.name)] : []
		);

	it('has no native <select> and no visible native file input', () => {
		const found = files(routes);
		expect(found.length).toBeGreaterThan(10);
		const offenders = found.filter((file) => {
			const source = readFileSync(file, 'utf8');
			return /<select[\s>]/.test(source) || /type="file"/.test(source);
		});
		expect(offenders).toEqual([]);
	});

	it('the import dialog\'s workflow map and the CSV import use them too', () => {
		const called = readFileSync(new URL('./called-workflows.svelte', import.meta.url), 'utf8');
		expect(called).not.toMatch(/<select[\s>]/);
		const grid = readFileSync(new URL('../../datastore/datastore-grid.svelte', import.meta.url), 'utf8');
		// The one raw file input left is the row upload's, hidden behind its button.
		const raw = grid.match(/<input[^>]*type="file"[^>]*>/g) ?? [];
		expect(raw).toHaveLength(1);
		expect(raw[0]).toContain('class="hidden"');
		expect(grid).toMatch(/<FilePicker\s+id="transfer-file"/);
	});
});
