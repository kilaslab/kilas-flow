import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { ImportIssue, WorkflowReference } from '#lib/api/generated/models/index.js';

import {
	atMappingCap,
	blockedReferences,
	chosenWorkflowIds,
	importRequest,
	MAX_WORKFLOW_ID_MAPPINGS,
	PreviewScheduler,
	previewRequest
} from './workflow-id-map.js';

const references: WorkflowReference[] = [
	{ n8nWorkflowId: 'n8nAAA', nodes: [{ id: 'a', name: 'By ID' }, { id: 'x', name: 'Again by ID' }] },
	{ n8nWorkflowId: 'n8nBBB', nodes: [{ id: 'b', name: 'From list' }] },
	{ n8nWorkflowId: 'n8nDDD', nodes: [{ id: 'w', name: 'Lookup tool' }] }
];

describe('the workflow ID map the import dialog sends', () => {
	it('holds only the IDs mapped to a workflow, trimmed', () => {
		expect(chosenWorkflowIds({ n8nAAA: ' wf_a ', n8nBBB: '', n8nDDD: '   ' }, references)).toEqual({ n8nAAA: 'wf_a' });
	});

	it('leaves out an ID the document no longer calls', () => {
		expect(chosenWorkflowIds({ n8nAAA: 'wf_a', gone: 'wf_g' }, references)).toEqual({ n8nAAA: 'wf_a' });
	});

	it('is undefined when nothing is mapped, so no empty map is sent', () => {
		expect(chosenWorkflowIds({}, references)).toBeUndefined();
		expect(chosenWorkflowIds({ n8nAAA: 'wf_a' }, [])).toBeUndefined();
	});

	it('puts only the chosen mappings in the import request', () => {
		expect(importRequest({ nodes: [] }, 'Caller', { n8nBBB: 'wf_b', n8nDDD: '' }, references)).toEqual({
			format: 'n8n',
			workflow: { nodes: [] },
			name: 'Caller',
			workflowIds: { n8nBBB: 'wf_b' }
		});
		expect(importRequest({ nodes: [] }, undefined, { n8nBBB: '' }, references)).toEqual({
			format: 'n8n',
			workflow: { nodes: [] }
		});
	});

	it('previews with the same map', () => {
		expect(previewRequest({ nodes: [] }, { n8nAAA: 'wf_a' }, references)).toEqual({
			format: 'n8n',
			workflow: { nodes: [] },
			workflowIds: { n8nAAA: 'wf_a' }
		});
		expect(previewRequest({ nodes: [] }, {}, references)).not.toHaveProperty('workflowIds');
	});

	it(`stops at the API's ${MAX_WORKFLOW_ID_MAPPINGS} entries`, () => {
		const many = Array.from({ length: MAX_WORKFLOW_ID_MAPPINGS + 5 }, (_, index) => ({
			n8nWorkflowId: `n8n${index}`,
			nodes: []
		}));
		const all = Object.fromEntries(many.map((reference) => [reference.n8nWorkflowId, 'wf_x']));
		const sent = chosenWorkflowIds(all, many) ?? {};
		expect(Object.keys(sent)).toHaveLength(MAX_WORKFLOW_ID_MAPPINGS);
		expect(sent).toHaveProperty('n8n0');
		expect(sent).not.toHaveProperty(`n8n${MAX_WORKFLOW_ID_MAPPINGS}`);
		expect(atMappingCap(all, many)).toBe(true);

		const oneShort = Object.fromEntries(many.slice(0, MAX_WORKFLOW_ID_MAPPINGS - 1).map((r) => [r.n8nWorkflowId, 'wf_x']));
		expect(atMappingCap(oneShort, many)).toBe(false);
	});
});

describe('which called workflows the preview still blocks', () => {
	it('names an ID whose node keeps a blocking workflowId or source issue', () => {
		const issues: ImportIssue[] = [
			{ nodeId: 'x', field: 'workflowId', severity: 'blocking', reason: 'n8n ID' },
			{ nodeId: 'b', field: 'source', severity: 'blocking', reason: 'from a URL' },
			{ nodeId: 'w', field: 'workflowInputs', severity: 'blocking', reason: 'unrelated' },
			{ nodeId: 'w', field: 'workflowId', severity: 'lossy', reason: 'not blocking' }
		];
		expect([...blockedReferences(references, issues)].sort()).toEqual(['n8nAAA', 'n8nBBB']);
	});
});

describe('the preview scheduler', () => {
	beforeEach(() => vi.useFakeTimers());
	afterEach(() => vi.useRealTimers());

	it('runs once the input settles, with the latest request', async () => {
		const settled: unknown[] = [];
		const scheduler = new PreviewScheduler<string>(300, (outcome) => settled.push(outcome));
		const first = vi.fn(async () => 'first');
		const second = vi.fn(async () => 'second');
		scheduler.request(first);
		await vi.advanceTimersByTimeAsync(100);
		scheduler.request(second);
		await vi.advanceTimersByTimeAsync(300);
		expect(first).not.toHaveBeenCalled();
		expect(second).toHaveBeenCalledOnce();
		expect(settled).toEqual([{ value: 'second' }]);
	});

	it('refreshes when the map changes, dropping a slower earlier answer', async () => {
		const settled: unknown[] = [];
		const scheduler = new PreviewScheduler<string>(10, (outcome) => settled.push(outcome));
		let releaseUnmapped: (value: string) => void = () => {};
		scheduler.request(() => new Promise((resolve) => (releaseUnmapped = resolve)));
		await vi.advanceTimersByTimeAsync(10);
		// The map changed while the first preview was in flight.
		scheduler.request(async () => 'mapped');
		await vi.advanceTimersByTimeAsync(10);
		releaseUnmapped('unmapped');
		await vi.advanceTimersByTimeAsync(0);
		expect(settled).toEqual([{ value: 'mapped' }]);
	});

	it('hands over a failure, and nothing once cancelled', async () => {
		const settled: unknown[] = [];
		const scheduler = new PreviewScheduler<string>(10, (outcome) => settled.push(outcome));
		const failure = new Error('refused');
		scheduler.request(async () => {
			throw failure;
		});
		await vi.advanceTimersByTimeAsync(10);
		expect(settled).toEqual([{ error: failure }]);

		const run = vi.fn(async () => 'late');
		scheduler.request(run);
		scheduler.cancel();
		await vi.advanceTimersByTimeAsync(50);
		expect(run).not.toHaveBeenCalled();
		expect(settled).toHaveLength(1);
	});
});
