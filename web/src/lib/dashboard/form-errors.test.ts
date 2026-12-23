// A file of its own: the closest existing test, the "placing a refusal on the
// field it is about" block of api/http.test.ts, covers reading the problem
// document. This covers what a form then does with it, in a new module.
import { describe, expect, it } from 'vitest';

import { ApiError, ServerUnreachableError } from '#lib/api/http.js';

import { cronFieldCount } from './cron-fields';
import { describedBy, FormErrors } from './form-errors.svelte';

function refused(status: number, detail: string, errors: Array<{ message: string; location?: string }> = []): ApiError {
	return new ApiError(status, detail, { title: 'Refused', status, detail, errors });
}

describe('FormErrors', () => {
	it('puts a located refusal under its field and leaves the form alert empty', () => {
		const errors = new FormErrors(['workflowId', 'cron'] as const);
		const sentence = 'Cron expression needs 5 fields. This one has 4.';
		errors.fail(refused(422, sentence, [{ message: sentence, location: 'body.cron' }]));

		expect(errors.of('cron')).toBe(sentence);
		expect(errors.of('workflowId')).toBeUndefined();
		// The detail is the same sentence; printing it twice helps nobody.
		expect(errors.form).toBeNull();
		expect(errors.blocked).toBe(true);
	});

	it('gives a refusal inside a field to that field', () => {
		const errors = new FormErrors(['name', 'tags'] as const);
		errors.fail(refused(422, 'validation failed', [{ message: 'expected length <= 40', location: 'body.tags[2]' }]));

		expect(errors.of('tags')).toBe('expected length <= 40');
		expect(errors.form).toBeNull();
	});

	// The credential form: its inputs follow the chosen type, and a field of
	// the payload is `fields.<key>`, which must not be taken for the whole
	// of `fields` or for the credential's own `name`.
	it('reads the fields of a form whose inputs change, each time a failure is placed', () => {
		let shown = ['name', 'fields.name', 'fields.value'];
		const errors = new FormErrors<string>(() => shown);
		const sentence = 'Header name is required.';
		errors.fail(refused(422, sentence, [{ message: sentence, location: 'body.fields.name' }]));
		expect(errors.of('fields.name')).toBe(sentence);
		expect(errors.of('name')).toBeUndefined();
		expect(errors.form).toBeNull();

		// The type changed and that input is gone: the refusal is the form's.
		shown = ['name', 'fields.token'];
		errors.fail(refused(422, sentence, [{ message: sentence, location: 'body.fields.name' }]));
		expect(errors.blocked).toBe(false);
		expect(errors.form).toBe(sentence);
	});

	// A field called "name" must not claim a refusal about "nameServer".
	it('does not match a field by a shared prefix alone', () => {
		const errors = new FormErrors(['name'] as const);
		errors.fail(refused(422, 'validation failed', [{ message: 'no', location: 'body.nameServer' }]));

		expect(errors.of('name')).toBeUndefined();
		expect(errors.form).toBe('validation failed');
	});

	it('shows a failure about no field of this form in the form alert, without the status', () => {
		const errors = new FormErrors(['name'] as const);
		errors.fail(refused(409, 'this row changed since it was read', [{ message: 'stale', location: 'body.ifUpdatedAt' }]));
		expect(errors.form).toBe('this row changed since it was read');
		expect(errors.blocked).toBe(false);

		errors.fail(new ServerUnreachableError(new TypeError('Failed to fetch')));
		expect(errors.form).toBe('The server could not be reached. Check your connection and try again.');
	});

	// The stale alert of the audit: it stayed after the field had been fixed.
	it('forgets a field\'s error, and the form alert, when that field is edited', () => {
		const errors = new FormErrors(['key', 'value'] as const);
		errors.set('key', 'Enter a key.');
		errors.set('value', 'Value is longer than 4096 bytes.');
		errors.setForm('The request could not be completed.');

		errors.clear('key');

		expect(errors.of('key')).toBeUndefined();
		expect(errors.of('value')).toBe('Value is longer than 4096 bytes.');
		expect(errors.form).toBeNull();
		expect(errors.blocked).toBe(true);

		errors.clear('value');
		expect(errors.blocked).toBe(false);
	});

	it('replaces what an earlier submit left behind', () => {
		const errors = new FormErrors(['name'] as const);
		errors.set('name', 'Give this column a name.');
		errors.fail(new Error('offline'));
		expect(errors.of('name')).toBeUndefined();

		errors.reset();
		expect(errors.form).toBeNull();
	});
});

describe('describedBy', () => {
	it('names the error before the hint and leaves out what is not shown', () => {
		expect(describedBy('cron-error', 'cron-hint')).toBe('cron-error cron-hint');
		expect(describedBy(undefined, 'cron-hint')).toBe('cron-hint');
		expect(describedBy('', false, null)).toBeUndefined();
	});
});

// The server's count is scheduler.FieldCount, and what the parser then takes
// is pinned by TestARefusedCronIsLocatedOnTheCronFieldInWords.
describe('cronFieldCount', () => {
	it.each([
		['0 9 * * 1-5', 5],
		['*/30 0 9 * * 1-5', 6],
		['  0   9 * * *  ', 5],
		['TZ=Asia/Jakarta 0 9 * * *', 5],
		['CRON_TZ=Asia/Jakarta 0 9 * * *', 5],
		['TZ=Asia/Jakarta', 0],
		['every day at 9', 4],
		['* * * * * * *', 7],
		['', 0]
	])('counts %j as %i', (expression, count) => {
		expect(cronFieldCount(expression)).toBe(count);
	});
});
