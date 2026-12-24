import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';

import RunDataPane from './run-data-pane.svelte';

function html(props: { value: unknown; slot: 'in' | 'out'; leftOut?: number; executionId?: string | null }): string {
	const rendered = render(RunDataPane, { props: { nodeKey: 'n', ...props } });
	return rendered.body.replace(/<!--.*?-->/g, '');
}

describe('data that was too large to load', () => {
	it('says how large it is and offers the run instead', () => {
		const markup = html({ value: undefined, slot: 'out', leftOut: 48_000_000, executionId: 'exec_1' });
		expect(markup).toContain('data-testid="run-data-left-out"');
		expect(markup).toContain('48 MB');
		expect(markup).toContain('Download the run');
		expect(markup).not.toContain('role="radiogroup"');
		expect(markup).not.toContain('No items');
	});

	it('offers no download without a run to download', () => {
		expect(html({ value: undefined, slot: 'in', leftOut: 48_000_000 })).not.toContain('Download the run');
	});

	it('leaves other data as it was', () => {
		const markup = html({ value: [[{ json: { name: 'Ada' } }]], slot: 'out', executionId: 'exec_1' });
		expect(markup).toContain('Ada');
		expect(markup).toContain('role="radiogroup"');
		expect(markup).not.toContain('run-data-left-out');
	});
});
