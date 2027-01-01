import { describe, expect, it } from 'vitest';

import { unwrapTemplate } from './template-envelope';

/**
 * Template downloads imported as they are saved (FEAT-s99vdp AC7).
 *
 * n8n's template site wraps the workflow in the template's record, and the
 * importer refused it as a workflow with no nodes. These pin which values
 * are unwrapped and which reach the importer untouched.
 */

const inner = { nodes: [{ id: 'a', name: 'Start', type: 'n8n-nodes-base.manualTrigger' }], connections: {} };

describe('unwrapTemplate', () => {
	it('passes a plain export through untouched, with no name of its own', () => {
		const plain = { name: 'Mine', ...inner };
		const result = unwrapTemplate(plain);
		expect(result.workflow).toBe(plain);
		expect(result.name).toBeNull();
	});

	it('takes the workflow out of a list of one, and leaves a longer list', () => {
		expect(unwrapTemplate([{ name: 'Mine', ...inner }])).toEqual({ workflow: { name: 'Mine', ...inner }, name: 'Mine' });
		const two = [inner, inner];
		expect(unwrapTemplate(two).workflow).toBe(two);
	});

	it('takes the workflow out of a template record and keeps the template title', () => {
		const result = unwrapTemplate({ id: 2462, name: 'Telegram AI bot', workflow: inner });
		expect(result.workflow).toBe(inner);
		expect(result.name).toBe('Telegram AI bot');
	});

	it('takes the workflow out of the API response around a template record', () => {
		const result = unwrapTemplate({ workflow: { id: 1961, name: ' Chat with PDFs ', workflow: inner } });
		expect(result.workflow).toBe(inner);
		expect(result.name).toBe('Chat with PDFs');
	});

	it('prefers the workflow’s own name to the template’s', () => {
		const result = unwrapTemplate({ id: 1, name: 'Template title', workflow: { ...inner, name: 'Workflow name' } });
		expect(result.name).toBe('Workflow name');
	});

	it('leaves alone a value that has nodes of its own, even with a workflow key', () => {
		const odd = { ...inner, workflow: { nodes: [] } };
		expect(unwrapTemplate(odd).workflow).toBe(odd);
	});

	it('leaves alone values that are not envelopes, for the importer to judge', () => {
		for (const value of [null, [], 'text', 42, { workflow: 'x' }, { workflow: [] }, {}]) {
			const result = unwrapTemplate(value);
			expect(result.workflow).toBe(value);
			expect(result.name).toBeNull();
		}
	});

	it('stops after a few levels instead of following any depth', () => {
		let deep: unknown = inner;
		for (let level = 0; level < 5; level++) deep = { workflow: deep };
		const result = unwrapTemplate(deep);
		expect(result.workflow).not.toBe(inner);
		expect((result.workflow as { workflow?: unknown }).workflow).toBeDefined();
	});
});
