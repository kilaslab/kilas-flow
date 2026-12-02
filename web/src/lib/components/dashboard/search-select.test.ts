import { describe, expect, it } from 'vitest';

import { matchOptions } from './search-select.svelte';

// A file of its own: search-select is a new component, and the closest test,
// credential-field.test.ts, renders a different control. What the open list
// does in a browser is covered by e2e/tests/dashboard-lists.spec.ts.
describe('the searchable select filter', () => {
	const options = [
		{ value: 'wf_1', label: 'Nightly sync' },
		{ value: 'wf_2', label: 'Daily report' },
		{ value: 'wf_3', label: 'Draft (not activated)', disabled: true }
	];

	it('keeps every option, in order, for an empty query', () => {
		expect(matchOptions(options, '')).toEqual(options);
		expect(matchOptions(options, '   ')).toEqual(options);
	});

	it('matches anywhere in the label, whatever the case', () => {
		expect(matchOptions(options, 'SYNC').map((option) => option.value)).toEqual(['wf_1']);
		expect(matchOptions(options, ' y ').map((option) => option.value)).toEqual(['wf_1', 'wf_2']);
	});

	it('keeps an option that cannot be chosen, so a missing workflow is explained', () => {
		expect(matchOptions(options, 'draft')).toEqual([options[2]]);
		expect(matchOptions(options, 'nothing like it')).toEqual([]);
	});
});
