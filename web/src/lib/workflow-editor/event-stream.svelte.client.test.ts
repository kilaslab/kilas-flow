import { flushSync } from 'svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';

import { executionEvents, startOverKey, startsOver, type ExecutionEvent } from './event-stream.svelte';

// It draws icons, which need a DOM, and nothing here reads it.
vi.mock('./execution', () => ({}));

/** The streams that were opened, and what they tell. */
let streams: { url: string; closed: boolean; tell: (event: Partial<ExecutionEvent>) => void }[];

beforeEach(() => {
	streams = [];
	vi.stubGlobal(
		'EventSource',
		class {
			#listeners = new Map<string, (event: { data: string }) => void>();
			#stream;
			constructor(url: string) {
				this.#stream = {
					url,
					closed: false,
					tell: (event: Partial<ExecutionEvent>) => {
						this.#listeners.get(event.type!)?.({ data: JSON.stringify(event) });
						flushSync();
					}
				};
				streams.push(this.#stream);
			}
			addEventListener(name: string, listener: (event: { data: string }) => void) {
				this.#listeners.set(name, listener);
			}
			close() {
				this.#stream.closed = true;
			}
		}
	);
});

afterEach(() => vi.unstubAllGlobals());

// The page of a run reads it again when it starts over. That must not open the stream
// again, which tells of all that happened from the start: the page would read the run
// once more, and so on without an end.
it('opens one stream for a run, however often the run is read', () => {
	let run = $state.raw({ id: 'exec-1', status: 'running' });
	let reads = 0;
	const stop = $effect.root(() => {
		const live = executionEvents(
			() => run.id,
			() => run.status !== 'succeeded'
		);
		$effect(() => {
			if (!live.events.some(startsOver)) return;
			reads += 1;
			run = { id: 'exec-1', status: 'queued' };
		});
	});
	flushSync();
	expect(streams.map((stream) => stream.url)).toEqual(['/api/v1/executions/exec-1/events']);
	streams[0].tell({ id: 1, type: 'execution.started', status: 'queued', data: { recovered: true } });
	expect(reads).toBe(1);
	expect(streams).toHaveLength(1);

	run = { id: 'exec-2', status: 'running' };
	flushSync();
	expect(streams.map((stream) => stream.closed)).toEqual([true, false]);
	run = { id: 'exec-2', status: 'succeeded' };
	flushSync();
	expect(streams.map((stream) => stream.closed)).toEqual([true, true]);
	stop();
});

// The page of a run reads it again each time it starts over, by this key. The server
// has restarted twice here, and both of its first events have the number 1.
it('tells two starts over apart that have the same number', () => {
	let reads = 0;
	const stop = $effect.root(() => {
		const live = executionEvents(() => 'exec-1');
		const startedOver = $derived(live.events.findLast(startsOver));
		const key = $derived(startedOver && startOverKey(startedOver));
		$effect(() => {
			if (key !== undefined) reads += 1;
		});
	});
	flushSync();
	const again = { id: 1, type: 'execution.started', status: 'running', data: { recovered: true } };
	streams[0].tell({ ...again, at: '2026-12-26T10:00:00Z' });
	streams[0].tell({ id: 2, type: 'node.started', nodeId: 'a', status: 'running', at: '2026-12-26T10:00:01Z' });
	expect(reads).toBe(1);
	streams[0].tell({ ...again, at: '2026-12-26T10:00:09Z' });
	expect(reads).toBe(2);
	stop();
});
