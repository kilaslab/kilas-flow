import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';

import ExecutionCustomData from './execution-custom-data.svelte';

/** The chips' server-rendered markup, hydration markers removed. */
function html(props: { data: Record<string, string> | null | undefined; limit?: number; linked?: boolean }): string {
	return render(ExecutionCustomData, { props }).body.replace(/<!--.*?-->/g, '');
}

describe('the custom data an Execution Data node saved on a run', () => {
	it('renders nothing for a run that saved none', () => {
		expect(html({ data: undefined })).toBe('');
		expect(html({ data: {} })).toBe('');
	});

	it('shows every pair in key order as plain chips in a list row', () => {
		const markup = html({ data: { orderId: 'A-1', customer: 'c42' } });
		const pairs = [...markup.matchAll(/data-testid="custom-data-pair"><span class="text-foreground">(\w+)<\/span>: ([^<]*)</g)];
		expect(pairs.map((pair) => `${pair[1]}=${pair[2]}`)).toEqual(['customer=c42', 'orderId=A-1']);
		expect(markup).not.toContain('<a');
	});

	it('shows the first few and counts the rest', () => {
		const markup = html({ data: { a: '1', b: '2', c: '3', d: '4' }, limit: 2 });
		expect(markup.match(/data-testid="custom-data-pair"/g)).toHaveLength(2);
		expect(markup).toContain('+2');
		expect(markup).toContain('title="c: 3, d: 4"');
	});

	it('links each pair to the list filtered by it on the run page', () => {
		const markup = html({ data: { note: 'a=b c' }, linked: true });
		expect(markup).toContain('href="/executions?customData=note%3Da%3Db+c"');
	});

	it('escapes what a workflow saved rather than rendering it as markup', () => {
		const markup = html({ data: { note: '<img src=x onerror=alert(1)>' } });
		expect(markup).not.toContain('<img');
		expect(markup).toContain('&lt;img');
	});
});
