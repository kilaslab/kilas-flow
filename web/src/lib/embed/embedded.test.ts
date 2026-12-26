import { QueryClient } from '@tanstack/svelte-query';
import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';

import type { Definition, Node } from '#lib/api/generated/models/index.js';
import Panel from '#lib/components/workflow-editor/panel-query-harness.svelte';
import RunDataPane from '#lib/components/workflow-editor/run-data-pane.svelte';

import Harness from './embedded-harness.svelte';

// What a component leaves out when the reader is a host's customer. The
// dashboard, which mounts the same components, keeps it.

const markup = (of: unknown, props: Record<string, unknown>, embedded: boolean) =>
	render(Harness, { props: { of, props, embedded } as never }).body.replace(/<!--.*?-->/g, '');

describe('a node\'s panel', () => {
	const definition = { type: 'pack.shop', version: 1, displayName: 'Toko', category: 'Toko', documentationUrl: 'https://docs.example', group: [], source: 'pack', inputs: [], outputs: [], parameters: [{ key: 'path', label: 'Path', kind: 'string' }], sharedSettings: [] } as unknown as Definition;
	const node: Node = { id: 'n', name: 'Kirim pesanan', type: 'pack.shop', typeVersion: 1, position: { x: 0, y: 0 }, parameters: {} };
	const panel = (embedded: boolean) =>
		markup(Panel, { client: new QueryClient(), panel: { node, definition, credentials: [], credentialsLoaded: true, onCredentialChange() {}, workflowID: 'wf', savedNode: node, active: false, readOnly: true, onChange() {} } }, embedded);

	it('names the node to a customer and gives its type id in the dashboard', () => {
		expect(panel(true)).toContain('Toko');
		expect(panel(true)).not.toContain('pack.shop');
		expect(panel(false)).toContain('pack.shop');
	});

	it('links the docs in the dashboard only: a host\'s frame opens no window', () => {
		expect(panel(true)).not.toContain('https://docs.example');
		expect(panel(false)).toContain('https://docs.example');
	});
});

describe('a step\'s output', () => {
	const item = (nama: string) => ({ json: { jawaban: { nama } } });
	const opensAs = (items: unknown[], embedded: boolean, slot = 'out') => {
		const html = markup(RunDataPane, { value: slot === 'out' ? [items] : { main: items }, slot, nodeKey: 'n' }, embedded);
		const checked = html.split('<button').filter((button) => button.includes('aria-checked="true"'));
		expect(checked).toHaveLength(1);
		return /data-mode="(\w+)"/.exec(checked[0])?.[1];
	};

	it('opens a single item as its fields for a customer, and several as rows', () => {
		expect(opensAs([item('Wulan')], true)).toBe('schema');
		expect(opensAs([item('Wulan'), item('Budi')], true)).toBe('table');
	});

	it('opens as a table in the dashboard', () => {
		expect(opensAs([item('Wulan')], false)).toBe('table');
		expect(opensAs([item('Wulan')], false, 'in')).toBe('schema');
	});
});
