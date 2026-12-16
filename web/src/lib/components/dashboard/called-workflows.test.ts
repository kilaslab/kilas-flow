import type { ComponentProps } from 'svelte';
import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';

import type { WorkflowReference } from '#lib/api/generated/models/index.js';

import CalledWorkflows from './called-workflows.svelte';

const references: WorkflowReference[] = [
	{ n8nWorkflowId: 'n8nAAA', nodes: [{ id: 'a', name: 'By ID' }, { id: 'x', name: 'Again by ID' }] },
	{ n8nWorkflowId: 'n8nDDD', nodes: [{ id: 'w', name: 'Lookup tool' }] }
];

const workflows = [
	{ id: 'wf_enrich', name: 'Enrich' },
	{ id: 'wf_lookup', name: 'Lookup' }
];

type Props = ComponentProps<typeof CalledWorkflows>;

/** The section's server-rendered markup, hydration markers removed. */
function html(overrides: Partial<Props> = {}): string {
	const rendered = render(CalledWorkflows, {
		props: {
			references,
			choices: {},
			workflows,
			blocked: new Set<string>(),
			confirmed: {},
			checking: false,
			atCap: false,
			problem: null,
			onChoose() {},
			...overrides
		}
	});
	return rendered.body.replace(/<!--.*?-->/g, '');
}

describe('the import dialog lists the workflows a document calls', () => {
	it('renders nothing before a preview has answered', () => {
		expect(html({ references: null }).trim()).toBe('');
	});

	it('says so when the document calls no other workflow', () => {
		const markup = html({ references: [] });
		expect(markup).toContain('data-testid="called-workflows-empty"');
		expect(markup).toContain('This workflow calls no other workflows.');
		expect(markup).not.toContain('<select');
	});

	it('gives each n8n ID a labelled picker, unmapped by default, naming the nodes that call it', () => {
		const markup = html();
		expect(markup).toMatch(/<legend[^>]*>Called workflows<\/legend>/);
		expect(markup).toMatch(/<label[^>]*for="called-workflow-0"[^>]*>n8n workflow n8nAAA<\/label>/);
		expect(markup).toMatch(/<select[^>]*id="called-workflow-0"[^>]*aria-describedby="called-workflow-0-by"/);
		expect(markup).toContain('Called by By ID, Again by ID');
		expect(markup).toContain('Called by Lookup tool');
		expect(markup).toMatch(/<option value="" selected[^>]*>Not mapped \(imports blocked\)<\/option>/);
		expect(markup).toMatch(/<option value="wf_enrich"[^>]*>Enrich<\/option>/);
	});

	it('shows the picked workflow, and what the preview made of it', () => {
		const checking = html({ choices: { n8nAAA: 'wf_enrich' }, checking: true });
		expect(checking).toMatch(/<option value="wf_enrich" selected[^>]*>Enrich<\/option>/);
		expect(checking).toContain('Checking the map…');

		const mapped = html({ choices: { n8nAAA: 'wf_enrich' }, confirmed: { n8nAAA: 'wf_enrich' } });
		expect(mapped).toContain('Mapped: the call imports pointing at this workflow.');
		expect(mapped).toMatch(/aria-describedby="called-workflow-0-by called-workflow-0-status"/);

		const stillBlocked = html({
			choices: { n8nAAA: 'wf_enrich' },
			confirmed: { n8nAAA: 'wf_enrich' },
			blocked: new Set(['n8nAAA'])
		});
		expect(stillBlocked).toContain('still blocked by another problem');
	});

	it('disables the unmapped pickers once the map is full', () => {
		const markup = html({ choices: { n8nAAA: 'wf_enrich' }, atCap: true });
		const selects = markup.match(/<select[^>]*>/g) ?? [];
		expect(selects).toHaveLength(2);
		expect(selects[0]).not.toContain(' disabled=');
		expect(selects[1]).toContain(' disabled=');
		expect(markup).toContain('At most 200 workflows can be mapped in one import.');
	});

	it('says there is nothing to pick in an empty workspace, and shows a refused map', () => {
		const markup = html({ workflows: [], problem: 'workflowIds: n8nAAA maps to workflow wf_gone, which does not exist' });
		expect(markup).toContain('This workspace has no workflows to pick yet.');
		expect(markup).toMatch(/role="alert"[^>]*>workflowIds: n8nAAA maps to workflow wf_gone/);
	});
});
