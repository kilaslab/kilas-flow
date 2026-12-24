import type { Node as WorkflowNode } from '#lib/api/generated/models/index.js';
import * as m from '#lib/paraglide/messages.js';

/**
 * Trying a form from the editor.
 *
 * A manual run of a Form trigger has no visitor, so it needs the answers from
 * somewhere. A person who built a form knows its questions, not the JSON its
 * submission arrives as, so Execute asks the form's own fields. What comes out
 * is the item a real submission makes (internal/webhook/form.go): each answer
 * under its field's label, a list where several were ticked, with
 * `submittedAt` and `formMode` beside them.
 */
export const FORM_TRIGGER_TYPE = 'kilasflow.formTrigger';

export type FormSampleField = {
	/** What the page asks, and the key the answer is stored under. */
	label: string;
	kind: 'text' | 'email' | 'number' | 'date' | 'textarea' | 'password' | 'dropdown' | 'radio' | 'checkbox' | 'hidden' | 'file';
	required: boolean;
	placeholder: string;
	options: string[];
	/** Several answers at once: ticked boxes, or a list that takes more than one. */
	multiple: boolean;
	/** A hidden field's fixed value. */
	value: string;
};

export type FormAnswers = Record<string, string | string[]>;

type Row = Record<string, unknown>;
const text = (value: unknown): string => (typeof value === 'string' ? value : typeof value === 'number' || typeof value === 'boolean' ? String(value) : '');
const rows = (value: unknown): unknown[] => {
	const values = typeof value === 'object' && value !== null ? (value as Row).values : undefined;
	return Array.isArray(values) ? values : [];
};

const KINDS: Record<string, FormSampleField['kind']> = {
	email: 'email',
	number: 'number',
	date: 'date',
	textarea: 'textarea',
	password: 'password',
	dropdown: 'dropdown',
	radio: 'radio',
	checkbox: 'checkbox',
	hiddenField: 'hidden',
	upload: 'file',
	file: 'file'
};

/** The questions a Form trigger asks, read as the server reads them; one without a label is dropped there too. */
export function formSampleFields(node: Pick<WorkflowNode, 'parameters'>): FormSampleField[] {
	const fields: FormSampleField[] = [];
	for (const entry of rows(node.parameters?.formFields)) {
		if (typeof entry !== 'object' || entry === null) continue;
		const row = entry as Row;
		// A block of text on the page asks nothing.
		if (row.fieldType === 'html') continue;
		const label = text(row.fieldLabel).trim() || text(row.fieldName).trim() || text(row.elementName).trim();
		if (label === '' || fields.some((field) => field.label === label)) continue;
		const kind = KINDS[text(row.fieldType)] ?? 'text';
		const options = rows(row.fieldOptions)
			.map((option) => (typeof option === 'string' ? option : text((option as Row | null)?.option)).trim())
			.filter((option) => option !== '');
		fields.push({
			label,
			kind,
			required: row.requiredField === true && kind !== 'hidden',
			placeholder: text(row.placeholder),
			options,
			multiple: kind === 'checkbox' || (kind === 'dropdown' && row.multiselect === true),
			value: text(row.fieldValue)
		});
	}
	return fields;
}

/** An answer to start from for every question, so that a first run needs no typing. */
export function exampleAnswers(fields: FormSampleField[], today = new Date()): FormAnswers {
	const answers: FormAnswers = {};
	for (const field of fields) {
		if (field.kind === 'file') continue;
		if (field.kind === 'hidden') answers[field.label] = field.value;
		else if (field.multiple) answers[field.label] = field.options.slice(0, 1);
		else if (field.kind === 'dropdown' || field.kind === 'radio') answers[field.label] = field.options[0] ?? '';
		else if (field.kind === 'email') answers[field.label] = field.placeholder.includes('@') ? field.placeholder : 'name@example.com';
		else if (field.kind === 'number') answers[field.label] = field.placeholder.trim() !== '' && Number.isFinite(Number(field.placeholder)) ? field.placeholder : '1';
		else if (field.kind === 'date') answers[field.label] = `${today.getFullYear()}-${String(today.getMonth() + 1).padStart(2, '0')}-${String(today.getDate()).padStart(2, '0')}`;
		else answers[field.label] = field.placeholder || m.editor_form_test_text();
	}
	return answers;
}

/** The answers of the last try, for the questions the form still asks; anything it no longer offers is asked anew. */
export function answersFrom(fields: FormSampleField[], stored: string | undefined, today = new Date()): FormAnswers {
	const answers = exampleAnswers(fields, today);
	if (stored === undefined) return answers;
	let last: unknown;
	try {
		last = JSON.parse(stored);
	} catch {
		return answers;
	}
	if (typeof last !== 'object' || last === null || Array.isArray(last)) return answers;
	for (const field of fields) {
		// A hidden field's value is the form's, not the visitor's.
		if (field.kind === 'file' || field.kind === 'hidden' || !Object.hasOwn(last, field.label)) continue;
		const value = (last as Row)[field.label];
		const offered = (one: string) => field.options.length === 0 || field.options.includes(one);
		if (field.multiple) answers[field.label] = (Array.isArray(value) ? value : [value]).map(text).filter((one) => one !== '' && offered(one));
		else if (!Array.isArray(value) && (offered(text(value)) || text(value) === '')) answers[field.label] = text(value);
	}
	return answers;
}

/**
 * The item the submission makes. As from a browser: one ticked box is a text
 * and several a list, none leaves the key out, and a number is still text.
 */
export function submissionItem(fields: FormSampleField[], answers: FormAnswers, at = new Date()): Record<string, unknown> {
	const item: Record<string, unknown> = {};
	for (const field of fields) {
		const answer = answers[field.label];
		if (answer === undefined) continue;
		if (!Array.isArray(answer)) item[field.label] = answer;
		else if (answer.length > 0) item[field.label] = answer.length === 1 ? answer[0] : answer;
	}
	item.submittedAt = `${at.toISOString().slice(0, 19)}Z`;
	item.formMode = 'test';
	return item;
}
