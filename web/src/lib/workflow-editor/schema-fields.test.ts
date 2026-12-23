import { describe as suite, expect, it } from 'vitest';

import { describe, emptySchema, fieldProblem, listItems, readSchema, retype, sameSchema, schemaFields, typeName, unshownKeywords, writeFields, writeSchema, type Schema } from './schema-fields';

const ticket: Schema = {
	$schema: 'https://json-schema.org/draft/2020-12/schema',
	title: 'Ticket',
	type: 'object',
	additionalProperties: false,
	required: ['mood', 'topic'],
	properties: {
		topic: { type: 'string', description: 'What it is about' },
		mood: { type: 'string', enum: ['good', 'bad'] },
		tags: { type: 'array', items: { type: 'string', minLength: 2 } },
		customer: { type: 'object', properties: { age: { type: 'integer', minimum: 0 } }, required: ['age'] },
		note: { type: ['string', 'null'] }
	}
};

suite('a stored schema as fields', () => {
	it('is read from its text and from the object an import keeps', () => {
		expect(readSchema(JSON.stringify(ticket))).toEqual(ticket);
		expect(readSchema(ticket)).toBe(ticket);
	});

	it('starts empty where nothing is stored', () => {
		for (const nothing of [undefined, null, '', '  ']) expect(readSchema(nothing)).toEqual(emptySchema());
	});

	it('is left to the JSON view when rows would leave something out', () => {
		for (const text of ['{ "type": ', '[1]', 'null', '"text"', '{"type":"object","required":["gone"],"properties":{}}', '{"type":"object","properties":{"a":true}}', '{"type":"object","properties":{"":{"type":"string"},"b":{}}}']) {
			expect(readSchema(text), text).toBeNull();
		}
	});

	it('lists the fields in order, with what each is and whether it has to be there', () => {
		const fields = schemaFields(ticket)!;
		expect(fields.map(({ name, required, schema }) => [name, required, typeName(schema)])).toEqual([
			['topic', true, 'string'],
			['mood', true, 'string'],
			['tags', false, 'array'],
			['customer', false, 'object'],
			['note', false, 'string | null']
		]);
		expect(listItems(fields[2].schema)).toEqual({ type: 'string', minLength: 2 });
	});

	it('names what the rows do not show', () => {
		expect(unshownKeywords(ticket)).toEqual(['title', 'additionalProperties']);
		expect(unshownKeywords({ type: 'string', enum: ['a'] })).toEqual(['enum']);
		expect(unshownKeywords({ anyOf: [{ type: 'string' }] })).toEqual(['anyOf']);
		expect(unshownKeywords({ type: 'array', items: { type: 'string' } })).toEqual([]);
		expect(unshownKeywords({ type: 'object', required: ['gone'] })).toEqual(['required']);
	});
});

suite('an edit', () => {
	it('changes its own field and leaves every other keyword', () => {
		const fields = schemaFields(ticket)!;
		const next = writeFields(ticket, fields.map((field) => (field.name === 'topic' ? { ...field, name: 'subject', schema: describe(field.schema, 'The subject') } : field)));
		expect(next).toEqual({
			...ticket,
			required: ['subject', 'mood'],
			properties: { ...Object.fromEntries(Object.entries(ticket.properties as Schema).filter(([name]) => name !== 'topic')), subject: { type: 'string', description: 'The subject' } }
		});
		expect(Object.keys(next.properties as Schema)[0]).toBe('subject');
	});

	it('is stored as text where text was, and as an object where one was', () => {
		expect(writeSchema(ticket, '')).toBe(JSON.stringify(ticket, null, 2));
		expect(writeSchema(ticket, ticket)).toBe(ticket);
		// With the last field gone the parameter is empty again, and the node asks for it.
		expect(writeSchema(writeFields(emptySchema(), []), '{}')).toBe('');
		expect(writeSchema({ type: 'object', properties: {}, additionalProperties: false }, '')).not.toBe('');
	});

	it('keeps a row without a name, or with a taken one, out of the schema', () => {
		const field = (name: string) => ({ name, required: true, schema: { type: 'string' } });
		const fields = [field('a'), field(''), field('a'), field('__proto__')];
		expect(fields.map((_, index) => fieldProblem(fields, index))).toEqual([null, 'unnamed', 'repeated', null]);
		const written = writeFields(emptySchema(), fields);
		expect(Object.keys(written.properties as Schema)).toEqual(['a', '__proto__']);
		expect(written.required).toEqual(['a', '__proto__']);
	});

	it('comes back as what was written, whatever is stored for it', () => {
		// With the only name emptied nothing is stored, which reads back with
		// its keywords in another order: that is no other schema.
		for (const stored of ['{"properties":{"mood":{"type":"string","enum":["good"]}},"type":"object"}', { properties: { mood: { type: 'string' } }, type: 'object' }]) {
			const before = readSchema(stored)!;
			const written = writeFields(before, [{ ...schemaFields(before)![0], name: '' }]);
			expect(sameSchema(readSchema(writeSchema(written, stored))!, written)).toBe(true);
			expect(sameSchema(before, written)).toBe(false);
		}
		expect(sameSchema({ properties: { a: {}, b: {} } }, { properties: { b: {}, a: {} } })).toBe(false);
	});

	it('of the type narrows a schema that named none, or several with this one', () => {
		expect(retype({ enum: ['good', 'bad'], description: 'Mood' }, 'string')).toEqual({ type: 'string', enum: ['good', 'bad'], description: 'Mood' });
		expect(retype({ type: ['string', 'null'], enum: ['good', null] }, 'string')).toEqual({ type: 'string', enum: ['good', null] });
		expect(retype({ type: ['number', 'null'], minimum: 0 }, 'integer')).toEqual({ type: 'integer', minimum: 0 });
		expect(retype({ type: ['string', 'null'], enum: ['good'] }, 'number')).toEqual({ type: 'number' });
		expect(retype({}, 'array')).toEqual({ type: 'array', items: { type: 'string' } });
		expect(retype({ properties: { a: {} } }, 'string')).toEqual({ type: 'string' });
	});

	it('takes what belongs to the old type away with it', () => {
		expect(retype({ type: 'string', description: 'Mood', enum: ['good'] }, 'number')).toEqual({ type: 'number', description: 'Mood' });
		expect(retype({ type: 'number', minimum: 1 }, 'integer')).toEqual({ type: 'integer', minimum: 1 });
		expect(retype({ type: 'string' }, 'object')).toEqual({ type: 'object', properties: {} });
		expect(retype({ type: 'string' }, 'array')).toEqual({ type: 'array', items: { type: 'string' } });
	});
});
