import { describe, expect, it } from 'vitest';

import fixture from '../../../../internal/expression/testdata/syntax.json';
import { expressionSyntaxError, referencedNodeNames } from './expression-grammar';
import { syntaxErrorOffset } from './expression-syntax';

type SyntaxCase = { name: string; template: string; server: 'accepts' | 'refuses'; canvas: boolean; nodeNames?: string[]; note?: string; message?: string };

const cases = (fixture as unknown as { cases: SyntaxCase[] }).cases;

/**
 * The other half of the anti-drift mechanism: internal/expression reads this
 * same file against the server's parser, so a template flagged here is one
 * `workflow validate` refuses.
 */
describe('the expression syntax check, against the shared fixture', () => {
	it('has cases of every kind to run', () => {
		expect(cases.filter((testCase) => testCase.server === 'accepts').length).toBeGreaterThan(20);
		expect(cases.filter((testCase) => testCase.canvas).length).toBeGreaterThan(10);
		expect(cases.filter((testCase) => testCase.server === 'refuses' && !testCase.canvas).length).toBeGreaterThan(10);
	});

	for (const testCase of cases) {
		it(`${testCase.canvas ? 'flags' : 'does not flag'}: ${testCase.name}`, () => {
			const problem = expressionSyntaxError(testCase.template);
			if (testCase.canvas) expect(problem).not.toBeNull();
			else expect(problem).toBeNull();
			if (testCase.message === 'end') expect(problem).toBe('The expression ends before it is complete — the server will reject this expression.');
			else if (testCase.message) expect(problem).toBe(`Syntax error at “${testCase.message}” — the server will reject this expression.`);
		});
	}

	for (const testCase of cases.filter((candidate) => candidate.nodeNames)) {
		it(`reads the server's node names: ${testCase.name}`, () => {
			expect([...new Set(referencedNodeNames(testCase.template))]).toEqual(testCase.nodeNames);
		});
	}
});

describe('syntaxErrorOffset', () => {
	it('points at where the body stops being an expression', () => {
		expect(syntaxErrorOffset(' $json.a ) ')).toBe(9);
		expect(syntaxErrorOffset('$json.a + ')).toBe(10);
		expect(syntaxErrorOffset('$json.a')).toBeNull();
	});
});
