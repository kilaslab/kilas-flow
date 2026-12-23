import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';

import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';

import FilePicker from './file-picker.svelte';
import { cn } from '#lib/utils.js';

import OptionSelect, { distinctOptions, groupOptions, optionKey, optionLabel, optionValue, typeaheadMatch } from './option-select.svelte';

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

	it('keeps each value once, the first of a repeated value, so the keyed list cannot repeat a key', () => {
		const options = [
			{ value: '', label: 'Choose a value' },
			{ value: 'red', label: 'red' },
			{ value: '', label: '(empty)' },
			{ value: 'red', label: 'red again' }
		];
		expect(distinctOptions(options)).toEqual([
			{ value: '', label: 'Choose a value' },
			{ value: 'red', label: 'red' }
		]);
		expect(() => render(OptionSelect, { props: { value: 'red', options } })).not.toThrow();
	});

	it('carries the chosen value on the trigger as data-value, the empty one included', () => {
		const trigger = (value: string) => html(render(OptionSelect, { props: { value, options: statuses } }).body).match(/<button[^>]*>/)?.[0] ?? '';
		expect(trigger('failed')).toContain('data-value="failed"');
		expect(trigger('')).toContain('data-value=""');
	});

	it('groups options that share a heading in a row, in their order, the way optgroups did', () => {
		const options = [
			{ value: '', label: 'Choose' },
			{ value: 'a', label: 'A', group: 'Telegram' },
			{ value: 'b', label: 'B', group: 'Telegram' },
			{ value: 'c', label: 'C', group: 'Slack' },
			{ value: 'd', label: 'D', group: 'Telegram' }
		];
		expect(groupOptions(options).map((run) => [run.heading, run.options.map((option) => option.value)])).toEqual([
			[undefined, ['']],
			['Telegram', ['a', 'b']],
			['Slack', ['c']],
			// Out of order, a heading starts a run of its own rather than moving options.
			['Telegram', ['d']]
		]);
		expect(groupOptions([])).toEqual([]);
	});

	describe('typing on the closed select', () => {
		const methods = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE'].map((value) => ({ value, label: value }));
		const at = (current: string, typed: string) => typeaheadMatch(methods, current, typed)?.value;

		it('moves to the next option that starts with the letter, and a repeated letter steps on, wrapping round', () => {
			expect(at('GET', 'p')).toBe('POST');
			expect(at('POST', 'pp')).toBe('PUT');
			expect(at('PUT', 'ppp')).toBe('PATCH');
			expect(at('PATCH', 'pppp')).toBe('POST');
			expect(at('GET', 'D')).toBe('DELETE');
		});

		it('keeps the chosen option while a longer search still fits it', () => {
			expect(at('PATCH', 'pa')).toBe('PATCH');
			expect(at('GET', 'pu')).toBe('PUT');
		});

		it('matches nothing for a search no label starts with, and skips disabled options', () => {
			expect(at('GET', 'x')).toBeUndefined();
			expect(at('GET', '')).toBeUndefined();
			expect(typeaheadMatch([{ value: 'a', label: 'Alpha' }, { value: 'b', label: 'Apple', disabled: true }, { value: 'c', label: 'Avocado' }], 'a', 'a')?.value).toBe('c');
		});

		// The primitive's own closed typeahead searched named keys too: Tab
		// picked "Table" as focus left, Delete picked "Delete". It is given no
		// items, which turns it off, and the trigger runs typeaheadMatch on
		// printable keys only.
		it('leaves named keys alone', () => {
			const source = readFileSync(new URL('./option-select.svelte', import.meta.url), 'utf8');
			const root = source.match(/<Select\.Root[\s\S]*?>\n/)?.[0] ?? '';
			expect(root).not.toMatch(/\{items\}|items=/);
			expect(source).toMatch(/event\.key\.length !== 1/);
			expect(source).toContain('onkeydown={closedTypeahead}');
		});
	});

	it('marks the trigger nokey, so the editor canvas leaves its Backspace and Delete alone', () => {
		const trigger = html(render(OptionSelect, { props: { value: '', options: statuses } }).body).match(/<button[^>]*>/)?.[0] ?? '';
		expect(trigger).toMatch(/class="[^"]*\bnokey\b/);
	});

	// The inspector draws many selects at once; a closed one must cost a
	// trigger and nothing else. Its list (and the portal that holds it) is
	// mounted on the first open and kept, so the exit animation still plays.
	it('mounts its list only once it has been opened', () => {
		const source = readFileSync(new URL('./option-select.svelte', import.meta.url), 'utf8');
		expect(source).toMatch(/onOpenChange=\{\(open\) => \{\s*if \(open\) mounted = true;\s*\}\}/);
		expect(source).toMatch(/\{#if mounted\}\s*<Select\.Content class=\{cn\('nokey /);
		expect(html(render(OptionSelect, { props: { value: 'failed', options: statuses } }).body)).not.toContain('Succeeded');
	});

	it('reads the value the primitive holds through the caller\'s value, so a controlled select never drifts from it', () => {
		const source = readFileSync(new URL('./option-select.svelte', import.meta.url), 'utf8');
		expect(source).toContain('bind:value={current, pick}');
		expect(source).toMatch(/if \(!controlled\) value = chosen;\s*onchange\?\.\(chosen\);/);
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

// A select opened inside a layer raised above z-50 (the credential editor's
// dialog, over the import report sheet) passes a higher z-index for its list.
// The list's own classes carry z-50, so the override only holds if the class
// merge drops that one rather than leaving both for the stylesheet to order.
describe('a raised select list', () => {
	it('takes the caller\'s z-index over the list\'s own z-50', () => {
		const source = readFileSync(new URL('../ui/select/select-content.svelte', import.meta.url), 'utf8');
		const base = source.match(/"(focus-region [^"]*)"/)?.[1] ?? '';
		expect(base.split(/\s+/)).toContain('z-50');
		const merged = cn(base, cn('max-h-72 p-1', 'z-[70]')).split(/\s+/);
		expect(merged).toContain('z-[70]');
		expect(merged).not.toContain('z-50');
	});

	it('is raised for every select the credential editor dialog opens', () => {
		const editor = readFileSync(new URL('./credential-editor.svelte', import.meta.url), 'utf8');
		expect(editor).toContain("const POPUP_ABOVE_DIALOG = 'z-[70]';");
		expect(editor).toMatch(/<SearchSelect\s+id="credential-type"[^/]*contentClass=\{POPUP_ABOVE_DIALOG\}/);
		expect(editor).toMatch(/<CredentialField[^/]*selectContentClass=\{POPUP_ABOVE_DIALOG\}/);
		const field = readFileSync(new URL('./credential-field.svelte', import.meta.url), 'utf8');
		expect(field).toMatch(/<OptionSelect[^/]*contentClass=\{selectContentClass\}/);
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

	it('the credential form, the language switcher and the data table grid draw no native select', () => {
		const shared = [
			'./credential-editor.svelte',
			'./credential-field.svelte',
			'./locale-switcher.svelte',
			'../../datastore/grid-filter-bar.svelte',
			'../../datastore/datastore-grid.svelte'
		];
		for (const path of shared) {
			const source = readFileSync(new URL(path, import.meta.url), 'utf8');
			expect(source, path).not.toMatch(/<select[\s>]/);
			expect(source, path).toMatch(/<(Option|Search)Select/);
		}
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
