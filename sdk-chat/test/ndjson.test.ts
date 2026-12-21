import { describe, expect, it } from 'vitest';

import { MAX_LINE_LENGTH, readLines, readNdjsonStream } from '../src/ndjson.js';
import { collect, doublingTimes, streamOf } from './helpers.js';

describe('readNdjsonStream', () => {
	it('reads one value per line', async () => {
		expect(await collect(readNdjsonStream(streamOf(['{"a":1}\n{"b":2}\n'])))).toEqual([{ a: 1 }, { b: 2 }]);
	});

	it('joins a line that arrives split across reads', async () => {
		const values = await collect(readNdjsonStream(streamOf(['{"type":"it', 'em","content":"Hel', 'lo"}\n'])));
		expect(values).toEqual([{ type: 'item', content: 'Hello' }]);
	});

	it('decodes a multi-byte character whose bytes are split across reads', async () => {
		const bytes = new TextEncoder().encode('{"content":"é 🙂"}\n');
		// "é" is two bytes and the emoji four; cut inside each of them.
		const firstCut = bytes.indexOf(0xc3) + 1;
		const secondCut = bytes.indexOf(0xf0) + 2;
		const values = await collect(
			readNdjsonStream(streamOf([bytes.slice(0, firstCut), bytes.slice(firstCut, secondCut), bytes.slice(secondCut)]))
		);
		expect(values).toEqual([{ content: 'é 🙂' }]);
	});

	it('skips blank keep-alive lines and lines that are not JSON', async () => {
		const values = await collect(readNdjsonStream(streamOf(['\n{"a":1}\n   \n<html>oops</html>\n{"b":\n{"c":3}\n\n'])));
		expect(values).toEqual([{ a: 1 }, { c: 3 }]);
	});

	it('reads a last line that has no newline after it', async () => {
		expect(await collect(readNdjsonStream(streamOf(['{"a":1}\n{"b"', ':2}'])))).toEqual([{ a: 1 }, { b: 2 }]);
	});

	it('accepts CRLF line endings', async () => {
		expect(await collect(readLines(streamOf(['one\r\ntwo\r', '\nthree'])))).toEqual(['one', 'two', 'three']);
	});

	it('cancels the stream when the reader stops early', async () => {
		let cancelled = false;
		const stream = new ReadableStream<Uint8Array>({
			start(controller) {
				controller.enqueue(new TextEncoder().encode('{"a":1}\n{"b":2}\n'));
			},
			cancel() {
				cancelled = true;
			}
		});
		for await (const value of readNdjsonStream(stream)) {
			expect(value).toEqual({ a: 1 });
			break;
		}
		expect(cancelled).toBe(true);
		expect(stream.locked).toBe(false);
	});

	it('skips a line over the cap, split across reads, and reads the next one', async () => {
		const third = 'a'.repeat(Math.ceil(MAX_LINE_LENGTH / 3) + 1);
		const lines = await collect(readLines(streamOf(['{"x":"', third, third, third, '"}\n{"ok":1}\n'])));
		expect(lines).toEqual(['{"ok":1}']);
	});

	it('skips an over-long line that arrives whole, and one at the very end', async () => {
		const long = 'b'.repeat(MAX_LINE_LENGTH + 1);
		expect(await collect(readLines(streamOf([`${long}\nnext\n`])))).toEqual(['next']);
		expect(await collect(readLines(streamOf(['first\n', long])))).toEqual(['first']);
		expect(await collect(readLines(streamOf(['c'.repeat(MAX_LINE_LENGTH), '\n'])))).toEqual(['c'.repeat(MAX_LINE_LENGTH)]);
	});

	// Each read is searched once: a long line in many small reads must not
	// rescan everything before it on every read.
	// Doubling the reads may at most triple the time (linear doubles it, quadratic
	// quadruples it, and quadratic mixed with linear work lands near 3.4),
	// with a generous absolute ceiling, so a slow CI machine does not fail it;
	// a retry absorbs a burst of load, which a real regression fails every time.
	it('reads a long line in many small reads in linear time', { retry: 2 }, async () => {
		const readsOf = (count: number) => [...Array.from({ length: count }, () => 'x'.repeat(50)), '\n'];
		expect(await collect(readLines(streamOf(readsOf(20_000))))).toEqual(['x'.repeat(1_000_000)]);
		const { single, double } = await doublingTimes((count) => collect(readLines(streamOf(readsOf(count)))), 10_000);
		expect(double).toBeLessThan(2000);
		expect(double).toBeLessThanOrEqual(3 * single);
	});
});
