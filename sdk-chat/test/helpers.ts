/** Test doubles for fetch responses and byte streams. */

const encoder = new TextEncoder();

/** A byte stream that delivers each chunk as one read, in order. */
export function streamOf(chunks: (string | Uint8Array)[]): ReadableStream<Uint8Array> {
	const queue = chunks.map((chunk) => (typeof chunk === 'string' ? encoder.encode(chunk) : chunk));
	// An index, not shift(): shifting a large array copies it on every call,
	// which would make a timing test of many reads measure this helper.
	let next = 0;
	return new ReadableStream<Uint8Array>({
		pull(controller) {
			if (next >= queue.length) controller.close();
			else controller.enqueue(queue[next++]!);
		}
	});
}

/**
 * A byte stream the test feeds by hand, for asserting what is shown between
 * two chunks.
 */
export function manualStream(): { stream: ReadableStream<Uint8Array>; push(chunk: string): void; close(): void } {
	let controller!: ReadableStreamDefaultController<Uint8Array>;
	const stream = new ReadableStream<Uint8Array>({
		start(c) {
			controller = c;
		}
	});
	return {
		stream,
		push: (chunk) => controller.enqueue(encoder.encode(chunk)),
		close: () => controller.close()
	};
}

/** NDJSON text for a list of chunk objects. */
export function ndjson(...chunks: unknown[]): string {
	return chunks.map((chunk) => `${JSON.stringify(chunk)}\n`).join('');
}

export function jsonResponse(value: unknown, init: ResponseInit = {}): Response {
	return new Response(JSON.stringify(value), {
		status: 200,
		...init,
		headers: { 'Content-Type': 'application/json', ...(init.headers as Record<string, string> | undefined) }
	});
}

export function streamResponse(body: ReadableStream<Uint8Array> | string[], contentType = 'application/x-ndjson'): Response {
	return new Response(Array.isArray(body) ? streamOf(body) : body, { status: 200, headers: { 'Content-Type': contentType } });
}

/** Collects an async iterable into an array. */
export async function collect<T>(iterable: AsyncIterable<T>): Promise<T[]> {
	const values: T[] = [];
	for await (const value of iterable) values.push(value);
	return values;
}

/** Waits until `check` stops throwing, polling on macrotasks. */
export async function until(check: () => void, timeoutMs = 1000): Promise<void> {
	const deadline = Date.now() + timeoutMs;
	for (;;) {
		try {
			check();
			return;
		} catch (error) {
			if (Date.now() > deadline) throw error;
			await new Promise((resolve) => setTimeout(resolve, 5));
		}
	}
}

/**
 * How long `work(size)` and `work(2 * size)` take, in ms, for a check that a
 * cost grows linearly without trusting one wall-clock reading on a busy CI
 * machine: each size is run once first to warm the JIT, then `runs` times,
 * and the fastest run is kept, being the one least disturbed by garbage
 * collection or other work.
 */
export async function doublingTimes(work: (size: number) => unknown, size: number, runs = 7): Promise<{ single: number; double: number }> {
	const fastest = async (n: number): Promise<number> => {
		await work(n);
		let best = Number.POSITIVE_INFINITY;
		for (let run = 0; run < runs; run += 1) {
			const started = performance.now();
			await work(n);
			best = Math.min(best, performance.now() - started);
		}
		return best;
	};
	const single = await fastest(size);
	const double = await fastest(size * 2);
	return { single, double };
}
