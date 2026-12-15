import { describe, expect, it } from 'vitest';

import { draftParams, resourceIsValid, suggestedResource } from './rest-api';

describe('suggestedResource', () => {
	it('derives the path segment the server derives', () => {
		expect(suggestedResource('Products')).toBe('products');
		expect(suggestedResource('Order Lines 2026')).toBe('order-lines-2026');
		expect(suggestedResource('  --Café ünïcode--')).toBe('caf-n-code');
		expect(suggestedResource('2026 orders')).toBe('orders');
		expect(suggestedResource('!!!')).toBe('rows');
		// Letters whose lower case differs between Go and JS are separators in both.
		expect(suggestedResource('İzmir orders')).toBe('zmir-orders');
		expect(suggestedResource('\u212Aelvin')).toBe('elvin');
		expect(suggestedResource('a'.repeat(80))).toBe('a'.repeat(40));
	});
});

describe('resourceIsValid', () => {
	it('takes what the server takes', () => {
		for (const ok of ['', 'items', 'order-lines', 'a1', 'a'.repeat(40)]) expect(resourceIsValid(ok)).toBe(true);
		for (const bad of ['Items', '1items', 'items/all', 'a")', 'a'.repeat(41), '-items']) {
			expect(resourceIsValid(bad)).toBe(false);
		}
	});
});

describe('draftParams', () => {
	it('sends only what differs from the defaults', () => {
		expect(draftParams('', true)).toEqual({});
		expect(draftParams(' items ', true)).toEqual({ resource: 'items' });
		expect(draftParams('', false)).toEqual({ authentication: 'none' });
	});
});
