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
			if (testCase.message === 'end') expect(problem).toBe('The expression ends before it is complete. The server will reject this expression.');
			else if (testCase.message) expect(problem).toBe(`Syntax error at “${testCase.message}”. The server will reject this expression.`);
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

	it('reads a body the way the server trims it, with Go\'s spaces at its ends', () => {
		expect(syntaxErrorOffset('$json.a\u0085')).toBeNull();
		expect(syntaxErrorOffset('\f$json.a\v')).toBeNull();
		expect(syntaxErrorOffset('\u0085\u3000')).toBeNull();
		// Inside the body the server's lexer refuses them, and so does Lezer.
		expect(syntaxErrorOffset('$json.a \f+ 1')).not.toBeNull();
		// The offset is still in the untrimmed body.
		expect(syntaxErrorOffset('\f $json.a ) ')).toBe(10);
	});

	it('answers a long body as a short one, without keeping it', () => {
		const long = `$json.a + '${'x'.repeat(5000)}' + `;
		expect(syntaxErrorOffset(long)).toBe(long.length);
		expect(syntaxErrorOffset(long)).toBe(long.length);
	});
});

describe('the server-only shapes check, on nested template literals', () => {
	const nested = (depth: number) => `${'`<${'.repeat(depth)}$json.items.0${'}>`'.repeat(depth)}`;

	it('lexes each placeholder once, so 30 levels then an error is quick', () => {
		// A body Lezer refuses is lexed to look for a server-only shape. Lexing
		// a placeholder both to find its end and after doubled the work per level.
		const body = `${'`<${'.repeat(30)}1${'}>`'.repeat(30)} + `;
		const started = performance.now();
		expect(syntaxErrorOffset(body)).toBe(body.length);
		expect(performance.now() - started).toBeLessThan(200);
	});

	it('reads a shape as deep as the server reads templates, and no deeper', () => {
		// `$json.items.0` is the server's alone, so Lezer's error stays silent ...
		expect(syntaxErrorOffset(`${nested(32)} + 1`)).toBeNull();
		// ... until the server refuses the nesting itself, and the error stands.
		expect(syntaxErrorOffset(`${nested(33)} + 1`)).not.toBeNull();
	});

	it('stops at the bound on a nest far past it', () => {
		const deep = 5000;
		const body = `${'`<${'.repeat(deep)}1${'}>`'.repeat(deep)} + `;
		const started = performance.now();
		expect(syntaxErrorOffset(body)).not.toBeNull();
		expect(performance.now() - started).toBeLessThan(2000);
	});
});
