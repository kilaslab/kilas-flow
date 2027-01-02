import { describe, expect, it } from 'vitest';

import { testModeMatters } from './test-mode';

const node = (type: string, parameters: Record<string, unknown> = {}) => ({ id: type, name: type, type, typeVersion: 1, position: { x: 0, y: 0 }, parameters });

describe('testModeMatters', () => {
	it('is false for a workflow of our own steps', () => {
		expect(testModeMatters({ nodes: [node('kilasflow.manual'), node('kilasflow.httpRequest', { url: 'https://api.test/execution/test' })] })).toBe(false);
		expect(testModeMatters({ nodes: null })).toBe(false);
	});

	it('is true for a node pack, which sends the mark to its API', () => {
		expect(testModeMatters({ nodes: [node('kilasflow.manual'), node('pack.shop.order')] })).toBe(true);
	});

	it('is true for an expression or a script that reads the mark', () => {
		expect(testModeMatters({ nodes: [node('kilasflow.if', { conditions: [{ leftValue: { mode: 'expression', value: '{{ $execution.test }}' } }] })] })).toBe(true);
		expect(testModeMatters({ nodes: [node('kilasflow.code', { code: 'return $execution["test"]' })] })).toBe(true);
	});

	it('is true for a workflow that calls another, which may hold either', () => {
		expect(testModeMatters({ nodes: [node('kilasflow.executeWorkflow')] })).toBe(true);
	});
});
