import { describe, expect, it } from 'vitest';

import { withoutLargePins } from './large-pins.js';

const exported = (pinned: number, code = '') => ({ name: 'Orders', nodes: [{ name: 'Edit', parameters: { code } }], connections: {}, pinData: { Edit: [{ json: { text: 'é'.repeat(pinned) } }], Shape: [] } });

describe('withoutLargePins', () => {
	it('leaves an export that fits as it is', () => {
		const small = exported(100);
		expect(withoutLargePins(small)).toBe(small);
	});

	it('takes the pinned data out of one that does not, and keeps the names for the report', () => {
		// Two bytes for each character, so it is the bytes that count.
		const large = exported(600_000);
		expect(withoutLargePins(large)).toEqual({ ...large, pinData: { Edit: null, Shape: null } });
		expect(large.pinData.Edit[0].json.text).toHaveLength(600_000);
	});

	it('has nothing to take out of one that is large for another reason', () => {
		const { pinData: _none, ...large } = exported(0, 'x'.repeat(1_100_000));
		expect(withoutLargePins(large)).toBe(large);
	});

	it('leaves what is no workflow to the server to refuse', () => {
		for (const value of [null, 'text', 3, [], { pinData: [] }]) expect(withoutLargePins(value)).toBe(value);
	});
});
