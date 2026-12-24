import { describe, expect, it } from 'vitest';

import { answersFrom, exampleAnswers, formSampleFields, submissionItem } from './form-sample';

const TODAY = new Date(2026, 11, 23, 9, 30);
const form = (values: unknown[]) => formSampleFields({ parameters: { formFields: { values } } });
const FIELDS = form([
	{ fieldLabel: 'Full name', requiredField: true, placeholder: 'Rina' },
	{ fieldLabel: 'Email', fieldType: 'email' },
	{ fieldLabel: 'When', fieldType: 'date' },
	{ fieldLabel: 'Seats', fieldType: 'number' },
	{ fieldLabel: 'Topic', fieldType: 'dropdown', fieldOptions: { values: ['Price', { option: 'Help' }, { option: ' ' }] } },
	{ fieldLabel: 'Extras', fieldType: 'checkbox', fieldOptions: { values: [{ option: 'Lunch' }, { option: 'Parking' }] } },
	{ fieldLabel: 'CV', fieldType: 'upload', requiredField: true },
	{ fieldLabel: 'Scan', fieldType: 'file' },
	{ fieldName: 'source', fieldType: 'hiddenField', fieldValue: 'site', requiredField: true },
	{ fieldType: 'html', html: '<p>Hello</p>' },
	{ fieldType: 'text' }
]);

describe('trying a form', () => {
	it('asks what the page asks, and leaves out text blocks and fields without a label', () => {
		expect(FIELDS.map((field) => [field.label, field.kind, field.required])).toEqual([
			['Full name', 'text', true],
			['Email', 'email', false],
			['When', 'date', false],
			['Seats', 'number', false],
			['Topic', 'dropdown', false],
			['Extras', 'checkbox', false],
			['CV', 'file', true],
			['Scan', 'file', false],
			['source', 'hidden', false]
		]);
		expect(formSampleFields({ parameters: {} })).toEqual([]);
	});

	it('starts from an answer that fits each question', () => {
		expect(exampleAnswers(FIELDS, TODAY)).toEqual({ 'Full name': 'Rina', Email: 'name@example.com', When: '2026-12-23', Seats: '1', Topic: 'Price', Extras: ['Lunch'], source: 'site' });
	});

	it('makes the item a browser’s submission makes', () => {
		const at = new Date('2026-12-23T02:30:00.123Z');
		expect(submissionItem(FIELDS, { 'Full name': 'Budi', Extras: ['Lunch', 'Parking'], source: 'site' }, at)).toEqual({
			'Full name': 'Budi',
			Extras: ['Lunch', 'Parking'],
			source: 'site',
			submittedAt: '2026-12-23T02:30:00Z',
			formMode: 'test'
		});
		expect(submissionItem(FIELDS, { Extras: ['Lunch'] }, at)).toMatchObject({ Extras: 'Lunch' });
		expect(submissionItem(FIELDS, { Extras: [] }, at)).not.toHaveProperty('Extras');
	});

	it('takes the last answers back where the form still offers them', () => {
		const stored = JSON.stringify({ 'Full name': 'Budi', Topic: 'Gone', Extras: ['Parking', 'Gone'], source: 'changed', Old: 'x' });
		expect(answersFrom(FIELDS, stored, TODAY)).toMatchObject({ 'Full name': 'Budi', Topic: 'Price', Extras: ['Parking'], source: 'site', Email: 'name@example.com' });
		// A sample kept from when the trigger asked for JSON, or anything unreadable.
		expect(answersFrom(FIELDS, '{"headers":{},"query":{},"body":{}}', TODAY)).toEqual(exampleAnswers(FIELDS, TODAY));
		expect(answersFrom(FIELDS, 'oops', TODAY)).toEqual(exampleAnswers(FIELDS, TODAY));
	});
});
