// Standalone: the closest existing tests are document.test.ts's
// `toggleNodesPinned` cases, which cover the document edit and have no text
// parsing to extend; this module is the parser the pinned-data editor reads.
import { describe, expect, it } from 'vitest';

import { PINNED_DATA_LIMIT_BYTES, formatPinnedData, parsePinnedData, pinnableOutput } from './pinned-data';

describe('parsePinnedData', () => {
	it('reads an array of objects as one item each', () => {
		expect(parsePinnedData('[{"a":1},{"b":2}]')).toEqual({ items: [{ json: { a: 1 } }, { json: { b: 2 } }] });
	});

	it('reads one object as one item, and the wrapped form an export carries', () => {
		expect(parsePinnedData('{"a":1}')).toEqual({ items: [{ json: { a: 1 } }] });
		expect(parsePinnedData('[{"json":{"a":1},"pairedItem":{"item":0}}]')).toEqual({ items: [{ json: { a: 1 } }] });
	});

	it('takes a typed empty array as a pin of no items, and refuses an empty field', () => {
		expect(parsePinnedData('[]')).toEqual({ items: [] });
		expect(parsePinnedData('  \n')).toEqual({ error: expect.stringContaining('[]') });
	});

	it('says what is wrong with text that is not JSON', () => {
		expect(parsePinnedData('[{"a":1},]').error).toMatch(/not valid JSON/);
	});

	it('refuses a shape that is not a list of objects, naming the item', () => {
		expect(parsePinnedData('"text"').error).toMatch(/array of objects/);
		expect(parsePinnedData('[{"a":1}, 2]').error).toMatch(/Item 2/);
		expect(parsePinnedData('[[1]]').error).toMatch(/Item 1/);
	});

	it('refuses a binary attachment', () => {
		expect(parsePinnedData('[{"json":{},"binary":{"data":{"id":"x"}}}]').error).toMatch(/binary/);
		// An empty binary map carries nothing, so it is only dropped.
		expect(parsePinnedData('[{"json":{"a":1},"binary":{}}]')).toEqual({ items: [{ json: { a: 1 } }] });
	});

	it('refuses data over the size limit, saying both sizes', () => {
		const big = JSON.stringify([{ text: 'x'.repeat(PINNED_DATA_LIMIT_BYTES) }]);
		expect(parsePinnedData(big).error).toMatch(/257 KB.*256 KB/);
	});
});

describe('formatPinnedData', () => {
	it('prints the payloads, and reads back to the same pin', () => {
		const items = [{ json: { a: 1 } }, { json: { nested: { b: [1, 2] } } }];
		expect(formatPinnedData(items)).toBe(JSON.stringify([{ a: 1 }, { nested: { b: [1, 2] } }], null, 2));
		expect(parsePinnedData(formatPinnedData(items))).toEqual({ items });
	});

	it('keeps a payload that looks like a wrapped item apart from one', () => {
		const items = [{ json: { json: { a: 1 } } }];
		expect(parsePinnedData(formatPinnedData(items))).toEqual({ items });
	});
});

describe('pinnableOutput', () => {
	it('takes the first output of a run that produced one, payloads only', () => {
		const run = { status: 'succeeded', output: [[{ json: { a: 1 }, pairedItem: { item: 0 } }], [{ json: { other: true } }]] };
		expect(pinnableOutput(run)).toEqual({ items: [{ json: { a: 1 } }] });
		expect(pinnableOutput({ status: 'succeeded', output: [[]] })).toEqual({ items: [] });
	});

	it('refuses an output the server stored with a secret redacted, at any depth', () => {
		expect(pinnableOutput({ status: 'succeeded', output: [[{ json: { token: '[redacted]' } }]] })).toEqual({ blocked: 'redacted' });
		expect(pinnableOutput({ status: 'succeeded', output: [[{ json: { auth: { headers: ['x', '[redacted]'] } } }]] })).toEqual({ blocked: 'redacted' });
		// The marker inside a longer string is someone's data, not the marker.
		expect(pinnableOutput({ status: 'succeeded', output: [[{ json: { note: 'was [redacted] here' } }]] })).toEqual({ items: [{ json: { note: 'was [redacted] here' } }] });
	});

	it('has nothing to pin for a node that did not produce output', () => {
		expect(pinnableOutput(null)).toEqual({ blocked: 'none' });
		expect(pinnableOutput({ status: 'failed', output: [[{ json: {} }]] })).toEqual({ blocked: 'none' });
		expect(pinnableOutput({ status: 'succeeded', output: undefined })).toEqual({ blocked: 'none' });
		expect(pinnableOutput({ status: 'succeeded', output: { rows: 3 } })).toEqual({ blocked: 'none' });
	});

	it('refuses binary output and output over the limit', () => {
		expect(pinnableOutput({ status: 'succeeded', output: [[{ json: {}, binary: { data: { id: 'x' } } }]] })).toEqual({ blocked: 'binary' });
		expect(pinnableOutput({ status: 'succeeded', output: [[{ json: { text: 'x'.repeat(PINNED_DATA_LIMIT_BYTES) } }]] })).toEqual({ blocked: 'too-large' });
		expect(pinnableOutput({ status: 'succeeded', output: undefined, omitted: { output: 30_000_000 } })).toEqual({ blocked: 'too-large' });
	});
});
