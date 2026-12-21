import { describe, expect, it } from 'vitest';

import { readLines, readNdjsonStream } from '../src/ndjson.js';
import { collect, streamOf } from './helpers.js';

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
});
