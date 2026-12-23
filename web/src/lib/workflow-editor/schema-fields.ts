/**
 * A JSON Schema read as a list of fields, and written back.
 *
 * The schema stays what is stored: the rows are a view of it, so a schema an
 * import brought, or somebody wrote by hand, opens as fields and leaves with
 * everything the rows do not show (an enum, a pattern, a title) still in it. An
 * edit changes the keywords it is about and no others.
 */

export type Schema = Record<string, unknown>;

/** The types a row offers. A schema can hold others, which are shown and kept. */
export const SCHEMA_TYPES = ['string', 'number', 'integer', 'boolean', 'array', 'object'] as const;
export type SchemaType = (typeof SCHEMA_TYPES)[number];

/** One property of an object schema. */
export interface SchemaField {
	name: string;
	required: boolean;
	schema: Schema;
}

function isSchema(value: unknown): value is Schema {
	return typeof value === 'object' && value !== null && !Array.isArray(value);
}

/** An answer nobody has described yet. */
export function emptySchema(): Schema {
	return { type: 'object', properties: {} };
}

/**
 * The stored value as a schema: its JSON text, or the object itself, as an
 * import may keep it. Null when it is neither, or one the rows cannot show.
 */
export function readSchema(value: unknown): Schema | null {
	let read = value;
	if (typeof read === 'string') {
		if (read.trim() === '') return emptySchema();
		try {
			read = JSON.parse(read);
		} catch {
			return null;
		}
	}
	if (read === undefined || (read === null && typeof value !== 'string')) return emptySchema();
	if (!isSchema(read)) return null;
	return typeName(read) === 'object' && schemaFields(read) === null ? null : read;
}

/** The schema as it is stored: an object where one was, its JSON text otherwise. */
export function writeSchema(schema: Schema, before: unknown): unknown {
	const bare = Object.keys(schema).every((key) => key === 'type' || key === 'properties');
	if (bare && schema.type === 'object' && Object.keys((schema.properties as Schema | undefined) ?? {}).length === 0) return '';
	return isSchema(before) ? schema : JSON.stringify(schema, null, 2);
}

/** The stored value as the text of the JSON view. */
export function schemaText(value: unknown): string {
	if (typeof value === 'string') return value;
	return value === undefined || value === null ? '' : JSON.stringify(value, null, 2);
}

/**
 * What a schema is, in one word. A list of types reads as its names, and a
 * schema that says no type as the empty word, unless its properties say it for it.
 */
export function typeName(schema: Schema): string {
	if (typeof schema.type === 'string') return schema.type;
	if (Array.isArray(schema.type)) return schema.type.join(' | ');
	return schema.type === undefined && isSchema(schema.properties) ? 'object' : '';
}

/** An object schema's properties as rows, or null when they would leave something out. */
export function schemaFields(schema: Schema): SchemaField[] | null {
	const properties = schema.properties ?? {};
	if (!isSchema(properties)) return null;
	const names = Object.keys(properties);
	// A row without a name is one that is still to be named, and is left out.
	if (names.includes('')) return null;
	const required = schema.required ?? [];
	if (!Array.isArray(required) || !required.every((name) => typeof name === 'string' && names.includes(name))) return null;
	const fields: SchemaField[] = [];
	for (const [name, property] of Object.entries(properties)) {
		if (!isSchema(property)) return null;
		fields.push({ name, required: required.includes(name), schema: property });
	}
	return fields;
}

/** Why a row is not part of the schema yet: it has no name, or one an earlier row has. */
export function fieldProblem(fields: readonly SchemaField[], index: number): 'unnamed' | 'repeated' | null {
	const { name } = fields[index];
	if (name === '') return 'unnamed';
	return fields.findIndex((field) => field.name === name) < index ? 'repeated' : null;
}

/** The schema with these rows for its properties. A row with a problem is left out. */
export function writeFields(schema: Schema, fields: readonly SchemaField[]): Schema {
	const kept = fields.filter((_, index) => fieldProblem(fields, index) === null);
	const next: Schema = { ...schema, properties: Object.fromEntries(kept.map((field) => [field.name, field.schema])) };
	const required = kept.filter((field) => field.required).map((field) => field.name);
	if (required.length > 0) next.required = required;
	else delete next.required;
	return next;
}

/**
 * Whether two schemas say the same, in whatever order their keywords stand. The
 * order of the properties counts: it is the order of the rows.
 */
export function sameSchema(one: Schema, other: Schema): boolean {
	const text = (schema: Schema) => JSON.stringify(Object.keys(schema).sort().map((key) => [key, schema[key]]));
	return text(one) === text(other);
}

/**
 * The schema as another type. What it holds and its title go along; the rest
 * belongs to the type it was, and a list of allowed words says nothing of a
 * number. A number and a whole number share theirs. A schema that named no
 * type, or several with this one among them, is only narrowed and keeps all.
 */
export function retype(schema: Schema, type: string): Schema {
	if (typeName(schema) === type) return schema;
	const numeric = (name: string) => name === 'number' || name === 'integer';
	if (numeric(typeName(schema)) && numeric(type)) return { ...schema, type };
	const before = Array.isArray(schema.type) ? (schema.type as unknown[]) : [];
	if (typeName(schema) === '' || before.includes(type) || (type === 'integer' && before.includes('number'))) {
		const narrowed: Schema = { ...schema, type };
		if (type === 'object') narrowed.properties ??= {};
		if (type === 'array') narrowed.items ??= { type: 'string' };
		return narrowed;
	}
	const next: Schema = { type };
	if (schema.title !== undefined) next.title = schema.title;
	if (schema.description !== undefined) next.description = schema.description;
	if (type === 'object') next.properties = {};
	if (type === 'array') next.items = { type: 'string' };
	return next;
}

/** The schema with another description; an empty one is taken out. */
export function describe(schema: Schema, description: string): Schema {
	const { description: _before, ...rest } = schema;
	return description === '' ? rest : { ...schema, description };
}

/** What each entry of a list is, or undefined when the schema does not say. */
export function listItems(schema: Schema): Schema | undefined {
	return isSchema(schema.items) ? schema.items : undefined;
}

/**
 * The keywords a row does not show, so that it can name them. `$schema` says
 * which edition of JSON Schema it is, which is nothing to know about the field.
 */
export function unshownKeywords(schema: Schema): string[] {
	const type = typeName(schema);
	const shown = new Set(['$schema', 'type']);
	if (typeof schema.description === 'string') shown.add('description');
	if (type === 'object' && schemaFields(schema) !== null) {
		shown.add('properties');
		shown.add('required');
	}
	if (type === 'array' && (listItems(schema) !== undefined || schema.items === undefined)) shown.add('items');
	return Object.keys(schema).filter((key) => !shown.has(key));
}
