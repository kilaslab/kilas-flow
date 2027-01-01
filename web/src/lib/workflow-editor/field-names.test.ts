import { describe, expect, it } from 'vitest';

import { draggedFieldName, withFieldName } from './field-names.js';
import { fieldExpression, schemaOf, type SchemaField } from './run-data.js';

/** Every field of an item, as the Input pane offers them to drag. */
function dragged(json: Record<string, unknown>): string[] {
	const all = (fields: SchemaField[]): SchemaField[] => fields.flatMap((field) => [field, ...all(field.children)]);
	return all(schemaOf([{ json, binary: [] }])).map((field) => fieldExpression(field.path));
}

describe('the name of a dragged field', () => {
	it('is what the server looks the field up by', () => {
		const expressions = dragged({ id: 1, customer: { name: 'Sari', 'full name': 'Sari W' }, 'No. HP': '08', 'Place, date': 'x', 'Start: time': 'y', 'He said "hi"': 1, café: 2 });
		expect(expressions.map(draggedFieldName)).toEqual(['id', 'customer', 'customer.name', 'customer.full name', 'No. HP', 'Place, date', 'Start: time', 'He said "hi"', 'café']);
	});

	it('is the field around it where no name reaches further', () => {
		expect(draggedFieldName('{{ $json.lines[0].price }}')).toBe('lines');
		expect(draggedFieldName('{{ $json.customer["a.b"] }}')).toBe('customer');
		expect(draggedFieldName('{{ $json.customer["a, b"].c }}')).toBe('customer');
	});

	it('is nothing for a text that reads no field of the item', () => {
		for (const text of ['id', '{{ $json }}', '{{ $json[0] }}', '{{ $now }}', "{{ $('Set').item.json.id }}", '{{ $json.id + 1 }}', '']) {
			expect(draggedFieldName(text), text).toBeNull();
		}
	});
});

describe('a name dropped on a box', () => {
	it('comes after the names that are there', () => {
		expect(withFieldName('', 'id', 'list')).toBe('id');
		expect(withFieldName('id', 'name', 'list')).toBe('id, name');
		expect(withFieldName('id:desc, ', 'name', 'list')).toBe('id:desc, name');
	});

	it('is not written twice', () => {
		expect(withFieldName('id, name', 'name', 'list')).toBe('id, name');
		expect(withFieldName('id, full name', 'name', 'list')).toBe('id, full name, name');
	});

	it('takes the place of the one a box of a single name holds', () => {
		expect(withFieldName('data', 'body.html', 'one')).toBe('body.html');
	});
});
