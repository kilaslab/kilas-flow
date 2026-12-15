import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// A plain function rather than a spy, swapped per test: what the module calls.
let evalExpression: (...args: unknown[]) => Promise<unknown> = async () => undefined;
const calls: unknown[][] = [];
vi.mock('#lib/api/generated/executions/executions.js', () => ({
	evalExpression: (...args: unknown[]) => {
		calls.push(args);
		return evalExpression(...args);
	}
}));

import { ApiError } from '#lib/api/http.js';

import { needsEvaluation, previewFieldPaths, previewItemCount, previewScheduler, previewText, runEvaluator, type PreviewAnswer } from './expression-preview';

const item = (json: unknown) => ({ json, pairedItem: { item: 0 } });

describe('the items a preview can step through', () => {
	it('counts the items the node received on its main input', () => {
		expect(previewItemCount({ main: [item({ a: 1 }), item({ a: 2 }), item({ a: 3 })] })).toBe(3);
		// A flat list reads as one main input.
		expect(previewItemCount([item({ a: 1 })])).toBe(1);
	});

	it('reads a node with several inputs by its main one, or its first', () => {
		expect(previewItemCount({ input1: [item({})], main: [item({}), item({})] })).toBe(2);
		expect(previewItemCount({ input1: [item({})], input2: [item({}), item({})] })).toBe(1);
	});

	it('has nothing to step through for a trigger or an unreadable record', () => {
		expect(previewItemCount(undefined)).toBe(0);
		expect(previewItemCount({ main: [] })).toBe(0);
		expect(previewItemCount('not a run')).toBe(0);
	});
});

describe('the fields an expression completes', () => {
	it('merges the fields of the first items the node received', () => {
		expect(previewFieldPaths({ main: [item({ id: 1 }), item({ id: 2, customer: { name: 'Ada' } })] })).toEqual(['id', 'customer', 'customer.name']);
	});

	it('falls back to the first output stream of the node’s parents before it has run', () => {
		const ifOutput = [[item({ kept: true })], [item({ dropped: true })]];
		expect(previewFieldPaths(undefined, [ifOutput, undefined])).toEqual(['kept']);
	});

	it('prefers what the node itself received over its parents', () => {
		expect(previewFieldPaths({ main: [item({ mine: 1 })] }, [[[item({ theirs: 1 })]]])).toEqual(['mine']);
	});
});

describe('how a result reads', () => {
	it('shows a string as it is and anything else as JSON', () => {
		expect(previewText('Ada')).toBe('Ada');
		expect(previewText(42)).toBe('42');
		expect(previewText({ a: [1, true, null] })).toBe('{"a":[1,true,null]}');
		expect(previewText(null)).toBe('null');
		expect(previewText(undefined)).toBe('');
	});

	it('leaves text with no braces to itself, since a document keeps it literal', () => {
		expect(needsEvaluation('plain $json.x')).toBe(false);
		expect(needsEvaluation('id {{ $json.id }}')).toBe(true);
	});
});

describe('evaluating against a stored run', () => {
	beforeEach(() => {
		calls.length = 0;
	});

	it('asks for the node, run and item, and shows the value', async () => {
		evalExpression = async () => ({ status: 200, data: { value: { total: 3 }, type: 'object' } });
		const answer = await runEvaluator('exec-1', 'set', 2)('{{ $json }}', 1);

		expect(calls).toEqual([['exec-1', { expression: '{{ $json }}', nodeId: 'set', run: 2, item: 1 }]]);
		expect(answer).toEqual({ state: 'value', text: '{"total":3}' });
	});

	it('shows the server’s reason when it refuses the template', async () => {
		evalExpression = async () => {
			throw new ApiError(422, 'expression: unexpected end of input');
		};
		expect(await runEvaluator('exec-1', 'set', 0)('{{ $json.a + }}', 0)).toEqual({ state: 'error', text: 'expression: unexpected end of input' });
	});
});

describe('the debounce between keystrokes', () => {
	beforeEach(() => vi.useFakeTimers());
	afterEach(() => vi.useRealTimers());

	it('evaluates only the template the typing paused on', async () => {
		const evaluate = vi.fn(async (template: string): Promise<PreviewAnswer> => ({ state: 'value', text: template }));
		const answers: PreviewAnswer[] = [];
		const scheduler = previewScheduler(evaluate, (answer) => answers.push(answer), 200);

		scheduler.request('{{ $json.a', 0);
		await vi.advanceTimersByTimeAsync(100);
		scheduler.request('{{ $json.a }}', 0);
		await vi.advanceTimersByTimeAsync(200);

		expect(evaluate).toHaveBeenCalledTimes(1);
		expect(evaluate).toHaveBeenCalledWith('{{ $json.a }}', 0);
		expect(answers).toEqual([{ state: 'value', text: '{{ $json.a }}' }]);
	});

	it('drops an answer that a later request made stale', async () => {
		let release!: (answer: PreviewAnswer) => void;
		const evaluate = vi
			.fn<(template: string, item: number) => Promise<PreviewAnswer>>()
			.mockImplementationOnce(() => new Promise((resolve) => (release = resolve)))
			.mockResolvedValueOnce({ state: 'value', text: 'new' });
		const answers: PreviewAnswer[] = [];
		const scheduler = previewScheduler(evaluate, (answer) => answers.push(answer), 10);

		scheduler.request('old', 0);
		await vi.advanceTimersByTimeAsync(10);
		scheduler.request('new', 1);
		await vi.advanceTimersByTimeAsync(10);
		release({ state: 'value', text: 'old' });
		await vi.runAllTimersAsync();

		expect(answers).toEqual([{ state: 'value', text: 'new' }]);
	});

	it('says nothing after it is cancelled, and turns a failure into an error line', async () => {
		const answers: PreviewAnswer[] = [];
		const failing = previewScheduler(() => Promise.reject(new Error('offline')), (answer) => answers.push(answer), 10);
		failing.request('{{ 1 }}', 0);
		await vi.advanceTimersByTimeAsync(10);
		expect(answers).toEqual([{ state: 'error', text: 'offline' }]);

		const cancelled = previewScheduler(async () => ({ state: 'value', text: 'late' }), (answer) => answers.push(answer), 10);
		cancelled.request('{{ 2 }}', 0);
		cancelled.cancel();
		await vi.runAllTimersAsync();
		expect(answers).toHaveLength(1);
	});
});
