import { readdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { describe, expect, it } from 'vitest';

import { sampleWorkflows } from './sample-workflows';

// A new file: workflow-list.test.ts covers filtering and paging of loaded rows, and the samples are a separate module with no row to filter.
describe('the sample workflows', () => {
	it('offers every document in $lib/samples, which is the set the Go suite creates through the API', () => {
		const files = readdirSync(fileURLToPath(new URL('../samples', import.meta.url)))
			.filter((entry) => entry.endsWith('.json'))
			.map((entry) => entry.slice(0, -'.json'.length))
			.sort();

		expect(sampleWorkflows.map((sample) => sample.key).sort()).toEqual(files);
	});

	it('gives each sample a title, a description and a named document', () => {
		for (const sample of sampleWorkflows) {
			expect(sample.title().trim()).not.toBe('');
			expect(sample.description().trim()).not.toBe('');
			expect(sample.document.name.trim()).not.toBe('');
			expect(sample.document.nodes?.length).toBeGreaterThan(0);
		}
	});
});
