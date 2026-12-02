import { describe, expect, it } from 'vitest';

import {
	booleanValue,
	connectionState,
	fieldControl,
	fieldProblems,
	jsonProblem,
	redirectReach,
	selectOptions
} from './credential-form';

// A file of its own: the closest tests, credential-test.test.ts and
// credential-scope.test.ts, each cover one other module of the credential
// form (the test verdict, the default scope) and import nothing from this one.

describe('the control a credential field is edited with (FEAT-wcr6en)', () => {
	it('follows the kind the catalogue names', () => {
		expect(fieldControl({ kind: 'number', secret: false })).toBe('number');
		expect(fieldControl({ kind: 'boolean', secret: false })).toBe('switch');
		expect(fieldControl({ kind: 'options', secret: false })).toBe('select');
		expect(fieldControl({ kind: 'multiline', secret: false })).toBe('textarea');
		expect(fieldControl({ kind: 'string', secret: false })).toBe('text');
	});

	it('masks a single-line secret or masked field', () => {
		expect(fieldControl({ kind: 'string', secret: true, masked: true })).toBe('password');
		expect(fieldControl({ kind: 'string', secret: false, masked: true })).toBe('password');
	});

	// HTTP Custom Auth's JSON is a secret, and a masked single line was the
	// defect: the template could not be read while it was typed.
	it('gives a secret JSON field an editor, not a masked line', () => {
		expect(fieldControl({ kind: 'json', secret: true, masked: true })).toBe('json');
	});
});

describe('the choices of an options field', () => {
	const sslMode = { options: [{ label: 'verify-full', value: 'verify-full' }, { label: 'disable', value: 'disable' }] };

	it('offers the declared options for a value among them, or none', () => {
		expect(selectOptions(sslMode, 'disable').unlisted).toBeNull();
		expect(selectOptions(sslMode, '').unlisted).toBeNull();
	});

	// These fields were free text, so a stored credential can hold a value the
	// list does not name; dropping it would save a different mode.
	it('keeps a stored value the list does not name', () => {
		expect(selectOptions(sslMode, 'prefer')).toEqual({ options: sslMode.options, unlisted: 'prefer' });
	});

	it('reads a field with no options as an empty list', () => {
		expect(selectOptions({}, '')).toEqual({ options: [], unlisted: null });
	});
});

describe('a boolean field', () => {
	it('reads the spellings the server reads as on', () => {
		for (const on of ['true', 'TRUE', ' 1 ', 'yes', 'on']) expect(booleanValue(on)).toBe(true);
		for (const off of ['false', '0', '', 'no', undefined]) expect(booleanValue(off)).toBe(false);
	});
});

describe('what keeps a credential form from saving', () => {
	const fields = [
		{ key: 'host', kind: 'string', required: true },
		{ key: 'password', kind: 'string', required: true },
		{ key: 'json', kind: 'json', required: false }
	] as const;

	it('names a required field left empty', () => {
		expect(fieldProblems(fields, { host: '  ', password: 'x' }, () => false)).toEqual({ host: { kind: 'required' } });
	});

	it('lets an untouched stored secret keep its value', () => {
		expect(fieldProblems(fields, { host: 'db' }, (key) => key === 'password')).toEqual({});
	});

	it('names a JSON field that does not parse, and accepts one that does or is empty', () => {
		const problems = fieldProblems(fields, { host: 'db', password: 'x', json: '{"headers":' }, () => false);
		expect(problems.json?.kind).toBe('json');
		expect(fieldProblems(fields, { host: 'db', password: 'x', json: '{"headers":{}}' }, () => false)).toEqual({});
		expect(jsonProblem('')).toBeNull();
		expect(jsonProblem('{')).not.toBeNull();
	});
});

describe('who can reach an OAuth redirect URL (FEAT-fqmh01)', () => {
	it('reads localhost and 127.0.0.0/8 as loopback', () => {
		for (const url of [
			'http://127.0.0.1:18080/oauth/callback',
			'http://localhost:8080/oauth/callback',
			'http://flow.localhost/oauth/callback',
			'http://[::1]:8080/oauth/callback'
		]) {
			expect(redirectReach(url)).toBe('loopback');
		}
	});

	it('reads private ranges and network-only names as private', () => {
		for (const url of [
			'http://10.0.0.5:8080/oauth/callback',
			'http://172.16.4.1/oauth/callback',
			'http://192.168.1.20:8080/oauth/callback',
			'http://169.254.1.1/oauth/callback',
			'http://[fd12:3456::1]/oauth/callback',
			'http://kilasflow:8080/oauth/callback',
			'https://flow.internal/oauth/callback'
		]) {
			expect(redirectReach(url)).toBe('private');
		}
	});

	it('reads a public name or address as public', () => {
		for (const url of [
			'https://flow.example.com/oauth/callback',
			'https://flow.example.com/base/oauth/callback',
			'http://172.32.0.1/oauth/callback',
			'http://8.8.8.8/oauth/callback',
			'http://[2001:db8::1]/oauth/callback'
		]) {
			expect(redirectReach(url)).toBe('public');
		}
	});

	it('says nothing about an address it cannot read', () => {
		expect(redirectReach('')).toBe('public');
	});
});

describe('whether an OAuth credential has an account signed in', () => {
	it('follows the flag the server sends', () => {
		expect(connectionState({ connected: true })).toBe('connected');
		expect(connectionState({ connected: false })).toBe('not-connected');
	});

	it('is not a question for a type the server sends no flag for', () => {
		expect(connectionState({})).toBeNull();
		expect(connectionState(null)).toBeNull();
	});
});
