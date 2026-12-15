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

import { evaluationRunNumber, needsEvaluation, previewFieldPaths, previewItemCount, previewScheduler, previewText, runEvaluator, type PreviewAnswer } from './expression-preview';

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
		const signal = new AbortController().signal;
		const answer = await runEvaluator('exec-1', 'set', 2)('{{ $json }}', 1, signal);

		expect(calls).toEqual([['exec-1', { expression: '{{ $json }}', nodeId: 'set', run: 2, item: 1 }, { signal }]]);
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
		expect(evaluate).toHaveBeenCalledWith('{{ $json.a }}', 0, expect.any(AbortSignal));
		expect(answers).toEqual([{ state: 'value', text: '{{ $json.a }}' }]);
	});

	it('drops an answer that a later request made stale', async () => {
		let release!: (answer: PreviewAnswer) => void;
		const evaluate = vi
			.fn<(template: string, item: number, signal?: AbortSignal) => Promise<PreviewAnswer>>()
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

	it('aborts the request a later keystroke or a cancel made stale', async () => {
		const signals: AbortSignal[] = [];
		const evaluate = (_template: string, _item: number, signal?: AbortSignal) => {
			signals.push(signal!);
			return new Promise<PreviewAnswer>(() => {});
		};
		const scheduler = previewScheduler(evaluate, () => {}, 10);

		scheduler.request('{{ 1 }}', 0);
		await vi.advanceTimersByTimeAsync(10);
		expect(signals[0].aborted).toBe(false);

		scheduler.request('{{ 2 }}', 0);
		expect(signals[0].aborted).toBe(true);
		await vi.advanceTimersByTimeAsync(10);
		scheduler.cancel();
		expect(signals[1].aborted).toBe(true);
	});
});

describe('which run the server evaluates', () => {
	const row = (status: string, attempt = 1) => ({ status, attempt });

	it('counts each run of a node in order', () => {
		const group = [row('succeeded'), row('succeeded'), row('succeeded')];
		expect(group.map((entry) => evaluationRunNumber(group, entry))).toEqual([0, 1, 2]);
	});

	it('does not count a pruned row, so a later run keeps the server’s number', () => {
		const group = [row('succeeded'), row('skipped'), row('succeeded')];
		expect(group.map((entry) => evaluationRunNumber(group, entry))).toEqual([0, undefined, 1]);
	});

	it('reads a retried attempt as the run its retry decided', () => {
		const group = [row('failed', 1), row('succeeded', 2), row('succeeded', 1)];
		expect(group.map((entry) => evaluationRunNumber(group, entry))).toEqual([0, 0, 1]);
	});

	it('has no number for a row outside the group', () => {
		expect(evaluationRunNumber([row('succeeded')], row('succeeded'))).toBeUndefined();
	});
});
