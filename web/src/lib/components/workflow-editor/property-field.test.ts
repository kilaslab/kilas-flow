import { render } from 'svelte/server';
import { describe, expect, it, vi } from 'vitest';

import type { PropertyDefinition } from '#lib/api/generated/models/index.js';

import { setExpressionGrammar } from '#lib/workflow-editor/expression-grammar.js';
import { flipMode } from '#lib/workflow-editor/parameter.js';

import PropertyField from './property-field.svelte';

// The styled select mounts its list only when opened, so these server
// renders read the options each select is given through a stand-in that
// lists them (option-select-double.svelte). The real trigger is tested,
// unmocked, in editor-styled-selects.test.ts.
vi.mock('#lib/components/dashboard/option-select.svelte', async (importOriginal) => ({
	...(await importOriginal<object>()),
	default: (await import('#lib/components/dashboard/option-select-double.svelte')).default
}));

/**
 * The field's server-rendered markup.
 *
 * An `options` property is a control whose whole value set is declared, so it
 * belongs to a select and not to a free-text box: the customer types a value
 * the node will refuse, or picks one the loader would have offered, and finds
 * out only when the workflow runs. These render observations pin the control
 * kind, the label's target and the value the control shows; the browser
 * behaviour (a loader answering, an edit round-tripping) is the e2e suite's.
 *
 * SSR is the right level here because it needs no DOM: `$effect` never runs
 * on the server, so a loader-backed property stays at the value it was given,
 * which is exactly how a saved node renders before its loader answers.
 */
function html(property: PropertyDefinition, value: unknown): string {
	const rendered = render(PropertyField, {
		props: { property, value, onChange() {} }
	});
	// SSR leaves hydration markers between elements; they are not markup.
	return rendered.body.replace(/<!--.*?-->/g, '');
}

const RESOURCE: PropertyDefinition = {
	key: 'resource',
	label: 'Resource',
	kind: 'options',
	required: false,
	options: [
		{ label: 'Message', value: 'message' },
		{ label: 'Mailbox', value: 'mailbox' }
	]
};

describe('what a parameter is for', () => {
	const described = { ...RESOURCE, description: 'What the node works on.' };

	it('is one click away beside the label, and not in the way', () => {
		const markup = html(described, 'mailbox');

		expect(markup).toMatch(/<button[^>]*aria-expanded="false"[^>]*data-field-help="resource"/);
		expect(markup).not.toContain('What the node works on.');
	});

	it('is offered only where there is something to say, and once', () => {
		expect(html(RESOURCE, 'mailbox')).not.toContain('data-field-help');
		const notice = html({ ...described, kind: 'notice' }, undefined);
		expect(notice).not.toContain('data-field-help');
		expect(notice.split('What the node works on.')).toHaveLength(2);
	});
});

describe('an options property', () => {
	it('renders a select carrying every declared option', () => {
		const markup = html(RESOURCE, 'mailbox');

		expect(markup).toContain('<option-select');
		expect(markup).toContain('<option value="message">Message</option>');
		expect(markup).toContain('<option value="mailbox" selected="">Mailbox</option>');
		expect(markup).not.toMatch(/<input[^>]*type="text"/);
	});

	it('the label of an options property points at the select it renders', () => {
		const markup = html(RESOURCE, 'mailbox');
		const target = markup.match(/for="(property-[^"]+)"/)?.[1];

		expect(target).toBeDefined();
		expect(markup).toContain(`<option-select id="${target}"`);
	});

	it('a stored value that is not in the list stays visible and selected', () => {
		const markup = html(RESOURCE, 'legacy');

		expect(markup).toContain('<option value="legacy" selected="">legacy</option>');
		expect(markup).toContain('<option value="message">Message</option>');
		expect(markup).toContain('<option value="mailbox">Mailbox</option>');
	});

	it('says a choice is still to be made, rather than nothing', () => {
		expect(html(RESOURCE, undefined)).toContain('<option value="" selected="">Choose…</option>');
		expect(html(RESOURCE, 'mailbox')).not.toContain('Choose…');
	});

	it('keeps the name of a stored value the other settings no longer offer', () => {
		const operation: PropertyDefinition = {
			key: 'operation',
			label: 'Operation',
			kind: 'options',
			required: false,
			options: [
				{ label: 'Get', value: 'get' },
				{ label: 'Move to trash', value: 'trash', visibleWhen: [{ key: 'resource', equals: 'thread' }] }
			]
		};
		const markup = html(operation, 'trash');
		expect(markup).toContain('<option value="trash" selected="">Move to trash</option>');
		expect(html(operation, 'get')).not.toContain('Move to trash');
	});

	it('an options property fed by a loader shows its current value until the loader answers', () => {
		const loaded: PropertyDefinition = {
			key: 'operation',
			label: 'Operation',
			kind: 'options',
			required: false,
			loadOptions: { source: 'node', name: 'operation', dependsOn: ['resource'] }
		};

		const markup = html(loaded, 'sendMessage');

		expect(markup).toContain('<option-select');
		expect(markup).toContain('<option value="sendMessage" selected="">sendMessage</option>');
	});

	it('is a picker inside a row too, showing the name typed before the row had a list', () => {
		const items: PropertyDefinition = {
			key: 'items',
			label: 'Items',
			kind: 'fixedCollection',
			required: true,
			typeOptions: { multipleValues: true },
			groups: [
				{
					key: 'rows',
					label: 'Item',
					fields: [{ key: 'product', label: 'Product', kind: 'options', required: true, loadOptions: { source: 'http', endpoint: '/products', valueField: 'sku' } }]
				}
			]
		};

		const markup = html(items, { rows: [{ product: 'Coffee 250 g' }] });

		expect(markup).toContain('<option value="Coffee 250 g" selected="">Coffee 250 g</option>');
	});
});

describe('a code property', () => {
	const GO_CODE: PropertyDefinition = {
		key: 'code',
		label: 'Go code',
		kind: 'string',
		required: true,
		default: 'return items, nil',
		typeOptions: { rows: 12, editor: 'code', editorLanguage: 'go' }
	};

	it('renders a code editor rather than a one-line input, even for a one-line body', () => {
		// The default is one line, which is exactly the value that used to pick
		// <input type=text>: Enter did nothing and a pasted body lost its newlines.
		const markup = html(GO_CODE, 'return items, nil');

		expect(markup).toContain('data-code-editor="go"');
		expect(markup).not.toContain('<input');
		expect(markup).not.toContain('<textarea');
	});

	it('offers no expression toggle, since a template marker in a program is program text', () => {
		const markup = html(GO_CODE, 'return items, nil');

		expect(markup).not.toContain('role="switch"');
	});

	it('names the editor with a plain label, because a <label for> cannot name a contenteditable', () => {
		const markup = html(GO_CODE, 'return items, nil');

		expect(markup).not.toContain('<label');
		expect(markup).toContain('Go code');
	});

	it('a string with rows but no editor is still a textarea, as a sticky note content is', () => {
		const content: PropertyDefinition = {
			key: 'content',
			label: 'Content',
			kind: 'string',
			required: false,
			default: '## Note',
			typeOptions: { rows: 6 }
		};

		const markup = html(content, '## Note');

		expect(markup).toContain('<textarea');
		expect(markup).not.toContain('data-code-editor');
	});
});

/**
 * A mapper that opts into the model switch — the Workflow Tool's inputs. Each
 * column is either the model's (a `$fromAI` value, or nothing written) or
 * fixed, and the form says which. The columns come from the stored schema copy
 * because `$effect` never runs on the server, which is how a saved node renders
 * before its loader answers.
 */
describe('a resource mapper that lets the model fill a column', () => {
	const columns = [
		{ id: 'tempC', displayName: 'tempC', type: 'number' },
		{ id: 'roundTo', displayName: 'roundTo', type: 'number' },
		{ id: 'unit', displayName: 'unit', type: 'string' },
		{ id: 'verbose', displayName: 'verbose', type: 'boolean' },
		{ id: 'note', displayName: 'note', type: 'string' }
	];
	const mapperProperty = (modelDefinable: boolean): PropertyDefinition => ({
		key: 'workflowInputs',
		label: 'Workflow inputs',
		kind: 'resourceMapper',
		required: false,
		mapper: {
			schema: { source: 'internal', name: 'workflows.inputs', dependsOn: ['workflowId'] },
			valuesLabel: 'Workflow inputs',
			...(modelDefinable ? { modelDefinable: true } : {})
		}
	});
	const stored = {
		mappingMode: 'defineBelow',
		value: {
			tempC: { mode: 'expression', value: "{{ $fromAI('tempC', '', 'number') }}" },
			unit: 'F',
			note: { mode: 'expression', value: '{{ $json.note }}' }
		},
		matchingColumns: [],
		schema: columns
	};

	/** The opening tag of a column's model switch. */
	function switchOf(markup: string, column: string): string {
		return markup.match(new RegExp(`<button[^>]*aria-label="${column}: defined by the model"[^>]*>`))?.[0] ?? '';
	}
	const hasControl = (markup: string, column: string) => markup.includes(`aria-label="${column}"`);

	it('renders one switch per column, on for the model’s and off for a fixed one', () => {
		const markup = html(mapperProperty(true), stored);

		expect(switchOf(markup, 'tempC')).toContain('role="switch"');
		expect(switchOf(markup, 'tempC')).toContain('aria-checked="true"');
		// Nothing written for a column leaves it to the model.
		expect(switchOf(markup, 'roundTo')).toContain('aria-checked="true"');
		expect(switchOf(markup, 'unit')).toContain('aria-checked="false"');
		expect(switchOf(markup, 'note')).toContain('aria-checked="false"');
		expect(switchOf(markup, 'verbose')).toContain('aria-checked="true"');
	});

	it('shows no value control for a column the model fills, and the typed control for a fixed one', () => {
		const markup = html(mapperProperty(true), stored);

		expect(hasControl(markup, 'tempC')).toBe(false);
		expect(hasControl(markup, 'roundTo')).toBe(false);
		expect(markup).toContain('The model fills this in when it calls the tool.');
		expect(hasControl(markup, 'unit')).toBe(true);
		expect(markup).toMatch(/<input[^>]*aria-label="unit"[^>]*value="F"/);
	});

	// The marker's JSON in a text box, and typing over it, destroyed the
	// expression with the first keystroke.
	it('shows a fixed expression column as its template, not as the marker’s JSON', () => {
		const markup = html(mapperProperty(true), stored);

		expect(markup).toMatch(/<input[^>]*aria-label="note"[^>]*value="\{\{ \$json\.note \}\}"/);
		expect(markup).not.toContain('&quot;mode&quot;');
	});

	/** A column's whole model switch, its two segments included. */
	function toggleOf(markup: string, column: string): string {
		return markup.match(new RegExp(`<button[^>]*aria-label="${column}: defined by the model"[^>]*>[\\s\\S]*?</button>`))?.[0] ?? '';
	}
	const segment = (toggle: string, side: 'on' | 'off') => toggle.match(new RegExp(`<span[^>]*data-segment="${side}"[^>]*>([^<]*)</span>`));

	it('draws the model switch as Fixed | Model, the side in force filled with the selection tokens', () => {
		const markup = html(mapperProperty(true), stored);
		const model = toggleOf(markup, 'tempC');
		const fixed = toggleOf(markup, 'unit');

		expect(segment(model, 'off')?.[1]).toBe('Fixed');
		expect(segment(model, 'on')?.[1]).toBe('Model');
		expect(segment(model, 'on')?.[0]).toContain('bg-(--kf-selection-row) text-(--kf-accent-text)');
		expect(segment(model, 'off')?.[0]).toContain('text-muted-foreground');
		expect(segment(fixed, 'off')?.[0]).toContain('bg-background text-foreground');
		expect(segment(fixed, 'on')?.[0]).not.toContain('--kf-selection-row');
		// The segments are drawing only: the switch's own name and state are what is heard.
		expect(segment(model, 'on')?.[0]).toContain('aria-hidden="true"');
		expect(switchOf(markup, 'tempC')).toContain('border-border');
		// The global focus ring applies; no colour of its own.
		expect(model).not.toMatch(/outline-none|outline-hidden|focus-visible:/);
		expect(model).not.toMatch(/#[0-9a-f]{3,6}|rgb\(|(?:red|green|blue|amber|emerald|sky)-\d/);
	});

	it('does not wrap the switch and the control in one label, so a click on the name cannot flip the switch', () => {
		const markup = html(mapperProperty(true), stored);

		expect(markup).not.toMatch(/<label[^>]*>(?:(?!<\/label>)[\s\S])*role="switch"/);
	});

	// Track-neutral guard: a mapper that never asked for the switch (a table's
	// columns) has no business offering a column to a model.
	it('offers no column of a table to the model, and lets each hold an expression', () => {
		const markup = html(mapperProperty(false), stored);

		expect(markup).not.toContain('defined by the model');
		expect(hasControl(markup, 'tempC')).toBe(true);
		expect(hasControl(markup, 'roundTo')).toBe(true);
		const mode = (column: string) => markup.match(new RegExp(`<button[^>]*aria-checked="(true|false)"[^>]*aria-label="[^"]*${column}[^"]*"[^>]*data-mode-toggle`))?.[1];
		expect(mode('note')).toBe('true');
		expect(mode('unit')).toBe('false');
		expect(mode('verbose')).toBe('false');
	});

	it('names what is wrong with the expression in a column', () => {
		const markup = html(mapperProperty(false), { ...stored, value: { note: { mode: 'expression', value: '{{ 1 + }}' } } });
		expect(markup).toMatch(/aria-invalid="true"/);
		expect(markup).toMatch(/id="property-[^"]*-column-4-problem"/);
	});

	// A workflow that declares no columns (it takes anything, it is inactive, it
	// could not be read, or it is named by an expression) leaves a plain-JSON
	// tool's static inputs with nowhere to show: they were sent unseen and could
	// not be removed.
	it('lists a legacy plain object’s keys, each removable, when no column is known', () => {
		const markup = html(mapperProperty(true), { unit: 'F', note: 'x' });

		expect(markup).not.toContain('role="switch"');
		expect(markup).toContain('Also sent, though the workflow does not declare them:');
		for (const key of ['unit', 'note']) {
			expect(markup).toContain(`>${key}`);
			expect(markup).toMatch(new RegExp(`<button[^>]*aria-label="Remove ${key}"`));
		}
	});

	it('lists nothing as undeclared when the stored value is empty', () => {
		const markup = html(mapperProperty(true), undefined);

		expect(markup).not.toContain('Also sent');
	});

	it('lists a stored key the workflow does not declare, so a legacy static input stays visible', () => {
		const markup = html(mapperProperty(true), { ...stored, value: { ...stored.value, extra: 'x' } });

		expect(markup).toContain('Also sent, though the workflow does not declare them:');
		expect(markup).toContain('>extra');
		expect(markup).toContain('Remove extra');
		// The declared columns are not in that list.
		expect(markup).not.toContain('aria-label="Remove unit"');
	});

	it('says so, with a way out, when the inputs are one expression', () => {
		const markup = html(mapperProperty(true), { mode: 'expression', value: '{{ { unit: "F" } }}' });

		expect(markup).toContain('These inputs are written as one expression');
		expect(markup).toContain('Use per-field inputs');
		expect(markup).not.toContain('role="switch"');
		// Deleting the author's expression is asked for first, not done by the
		// button that offers it.
		expect(markup).not.toContain('role="alertdialog"');
		expect(markup).not.toContain('Delete the expression');
	});

	// The server reads a mapper whose own value is one expression as the whole
	// input (nodes.WorkflowToolInputs). Drawn as columns it listed two inputs
	// named `mode` and `value`.
	it('says the same when it is the mapper’s own value that is the expression', () => {
		const markup = html(mapperProperty(true), {
			mappingMode: 'defineBelow',
			value: { mode: 'expression', value: '{{ { "unit": "F" } }}' },
			matchingColumns: [],
			schema: columns
		});

		expect(markup).toContain('These inputs are written as one expression');
		expect(markup).toContain('{{ { "unit": "F" } }}');
		expect(markup).toContain('Use per-field inputs');
		expect(markup).not.toContain('role="switch"');
		expect(markup).not.toContain('Also sent');
		expect(markup).not.toContain('Remove mode');
	});
});

// A multi-select fed by a loader (the column names of a sheet) shows what the
// node already holds before the loader answers, and when it never does: a node
// just imported from n8n has no credential to load with, so its saved choice is
// all the editor has. Dropping it would hide the selection and leave no way to
// untick it.
describe('a multi-select property', () => {
	const watched = (loaded: boolean): PropertyDefinition => ({
		key: 'columnsToWatch',
		label: 'Columns to watch',
		kind: 'multiOptions',
		required: false,
		...(loaded
			? { loadOptions: { source: 'internal', name: 'googleSheets.headings', dependsOn: ['documentId'] } }
			: { options: [{ label: 'Alpha', value: 'a' }] })
	});

	it('shows a saved selection as checked rows before its loader answers', () => {
		const markup = html(watched(true), ['a', 'b']);

		expect(markup).toMatch(/<input[^>]*type="checkbox"[^>]*checked[^>]*>\s*<span>a<\/span>/);
		expect(markup).toMatch(/<input[^>]*type="checkbox"[^>]*checked[^>]*>\s*<span>b<\/span>/);
	});

	it('shows a saved value the declared options do not list, beside the ones they do', () => {
		const markup = html(watched(false), ['a', 'gone']);

		expect(markup).toMatch(/<input[^>]*checked[^>]*>\s*<span>Alpha<\/span>/);
		expect(markup).toMatch(/<input[^>]*checked[^>]*>\s*<span>gone<\/span>/);
	});

	it('renders no row for a selection that is empty', () => {
		const markup = html(watched(true), []);

		expect(markup).not.toContain('type="checkbox"');
	});
});

describe('a conditions property', () => {
	const CONDITIONS: PropertyDefinition = { key: 'conditions', label: 'Conditions', kind: 'conditions', required: false };
	const rowWith = (type: string, operation: string) => ({ combinator: 'and', conditions: [{ leftValue: '={{ $json.n }}', operator: { type, operation }, rightValue: '1' }], options: { caseSensitive: true } });
	const operatorOptions = (markup: string) => {
		const select = markup.match(/<option-select aria-label="Conditions operator 1"[^>]*>([\s\S]*?)<\/option-select>/)?.[1] ?? '';
		return [...select.matchAll(/<option value="([^"]+)"/g)].map((match) => match[1]);
	};

	it('lists only the chosen type’s operators', () => {
		const number = operatorOptions(html(CONDITIONS, rowWith('number', 'gt')));
		expect(number).toEqual(['equals', 'notEquals', 'gt', 'lt', 'gte', 'lte', 'empty', 'notEmpty', 'exists', 'notExists']);

		const boolean = operatorOptions(html(CONDITIONS, rowWith('boolean', 'true')));
		expect(boolean).toContain('false');
		expect(boolean).not.toContain('startsWith');
		expect(boolean).not.toContain('after');
	});

	it('shows a stored operation its type does not run, selected, rather than a blank', () => {
		const markup = html(CONDITIONS, rowWith('string', 'gt'));
		expect(operatorOptions(markup)[0]).toBe('gt');
		expect(markup).toMatch(/<option value="gt" selected="">larger than<\/option>/);
	});

	it('names the list-length and on-or-after operators', () => {
		expect(html(CONDITIONS, rowWith('array', 'lengthGte'))).toMatch(/<option value="lengthGte" selected="">length larger or equal<\/option>/);
		expect(html(CONDITIONS, rowWith('dateTime', 'beforeOrEquals'))).toMatch(/<option value="beforeOrEquals" selected="">before or equal<\/option>/);
	});

	it('lists only what a field declares it runs, with no type to pick', () => {
		const WHERE: PropertyDefinition = { ...CONDITIONS, key: 'where', label: 'Where', typeOptions: { operations: ['equals', 'gt', 'like', 'ilike', 'exists'] } };
		const markup = html(WHERE, { conditions: [{ leftValue: 'name', operator: { type: 'string', operation: 'ilike' }, rightValue: 'a%' }] });
		const select = markup.match(/<option-select aria-label="Where operator 1"[^>]*>([\s\S]*?)<\/option-select>/)?.[1] ?? '';
		expect([...select.matchAll(/<option value="([^"]+)"/g)].map((match) => match[1])).toEqual(['equals', 'gt', 'like', 'ilike', 'exists']);
		expect(select).toMatch(/<option value="ilike" selected="">is like, any case \(SQL ILIKE\)<\/option>/);
		expect(markup).not.toContain('aria-label="Where type 1"');
		// Without a declaration the type is picked as usual.
		expect(html(CONDITIONS, rowWith('number', 'gt'))).toContain('aria-label="Conditions type 1"');
	});

	// The left and right values are parameters with the same Fixed/Expression
	// switch as an assignment row: a stored expression shows as its template
	// with the switch on, never as "[object Object]".
	it('shows an expression operand as its template, with its switch on', () => {
		const markup = html(CONDITIONS, {
			combinator: 'and',
			conditions: [{ leftValue: { mode: 'expression', value: '{{ $json.total }}' }, operator: { type: 'number', operation: 'gt' }, rightValue: { mode: 'expression', value: '{{ $json.limit }}' } }],
			options: { caseSensitive: true }
		});
		expect(markup).not.toContain('[object Object]');
		expect(markup).toMatch(/<input aria-label="Conditions left value 1" value="{{ \$json.total }}"/);
		expect(markup).toMatch(/<input aria-label="Conditions right value 1" value="{{ \$json.limit }}"/);
		expect(markup).toMatch(/aria-checked="true" aria-label="Conditions left value 1: expression mode"/);
		expect(markup).toMatch(/aria-checked="true" aria-label="Conditions right value 1: expression mode"/);
	});

	it('leaves a fixed operand fixed, even one with braces in its text', () => {
		const markup = html(CONDITIONS, {
			combinator: 'and',
			conditions: [{ leftValue: 'literal {{ text }}', operator: { type: 'string', operation: 'equals' }, rightValue: 100 }],
			options: { caseSensitive: true }
		});
		expect(markup).toMatch(/<input aria-label="Conditions left value 1" value="literal {{ text }}"/);
		expect(markup).toMatch(/<input aria-label="Conditions right value 1" value="100"/);
		expect(markup).toMatch(/aria-checked="false" aria-label="Conditions left value 1: expression mode"/);
		expect(markup).toMatch(/aria-checked="false" aria-label="Conditions right value 1: expression mode"/);
	});
});

describe('a field marked missing', () => {
	const URL_FIELD: PropertyDefinition = { key: 'url', label: 'URL', kind: 'string', required: true };

	function markup(property: PropertyDefinition, value: unknown, missing: boolean): string {
		return render(PropertyField, { props: { property, value, missing, onChange() {} } }).body.replace(/<!--.*?-->/g, '');
	}

	it('outlines the input and points it at the line saying it is required', () => {
		const body = markup(URL_FIELD, '', true);
		const line = body.match(/<p id="(property-[^"]+-required)"[^>]*>([^<]*)<\/p>/);

		expect(line?.[2]).toBe('Required. The node can’t run until this is filled in.');
		expect(body).toMatch(new RegExp(`<input[^>]*aria-invalid="true"[^>]*aria-describedby="${line?.[1]}"`));
	});

	it('does the same for a multi-line text field', () => {
		const body = markup({ ...URL_FIELD, typeOptions: { rows: 4 } }, '', true);

		expect(body).toMatch(/<textarea[^>]*aria-invalid="true"/);
		expect(body).toContain('data-testid="property-required-empty"');
	});

	it('shows neither when the field is not missing', () => {
		const body = markup(URL_FIELD, 'https://example.com', false);

		expect(body).not.toContain('aria-invalid="');
		expect(body).not.toContain('property-required-empty');
	});
});

describe('an expression’s Result line', () => {
	const URL_FIELD: PropertyDefinition = { key: 'url', label: 'URL', kind: 'string', required: false };
	const expression = { mode: 'expression', value: '{{ $json.id }}' };

	function markup(value: unknown, preview: unknown): string {
		return render(PropertyField, { props: { property: URL_FIELD, value, preview: preview as never, onChange() {} } }).body.replace(/<!--.*?-->/g, '');
	}

	it('steps through the items of the node’s last run', () => {
		const body = markup(expression, { items: 3, evaluate: async () => ({ state: 'value', text: '7' }) });

		expect(body).toContain('data-testid="expression-result"');
		expect(body).toContain('Result 1/3:');
		expect(body).toContain('aria-label="Previous item"');
		expect(body).toContain('aria-label="Next item"');
	});

	it('shows no stepper for a run of one item', () => {
		const body = markup(expression, { items: 1, evaluate: async () => ({ state: 'value', text: '7' }) });

		expect(body).toContain('Result:');
		expect(body).not.toContain('aria-label="Next item"');
	});

	it('says to run the workflow when the last run never reached the node', () => {
		const body = markup(expression, 'not-run');

		expect(body).toContain('data-testid="expression-result-unavailable"');
		expect(body).not.toContain('data-testid="expression-result"');
	});

	it('shows nothing for a fixed value or a node with nothing to preview', () => {
		expect(markup('https://example.com', { items: 2, evaluate: async () => ({ state: 'value', text: '' }) })).not.toContain('expression-result');
		expect(markup(expression, undefined)).not.toContain('expression-result');
	});
});

describe('a Set field row', () => {
	const FIELDS: PropertyDefinition = { key: 'fields', label: 'Fields', kind: 'assignmentCollection', required: false };

	it('names each type in full, so the select never reads as a cut-off "stri"', () => {
		const body = html(FIELDS, { assignments: [{ id: 'a', name: 'total', type: 'number', value: 3 }] });
		const options = [...body.matchAll(/<option value="(string|number|boolean|array|object)"[^>]*>([^<]*)<\/option>/g)].map((match) => [match[1], match[2]]);

		expect(options).toEqual([
			['string', 'String'],
			['number', 'Number'],
			['boolean', 'Boolean'],
			['array', 'Array'],
			['object', 'Object']
		]);
	});

	it('puts the name beside the type, and the Fixed switch beside the value it changes', () => {
		const body = html(FIELDS, { assignments: [{ id: 'a', name: 'total', type: 'string', value: 'x' }] });
		const nameLine = body.indexOf('aria-label="Fields field type"');
		const value = body.indexOf('aria-label="Fields field value"');
		const toggle = body.indexOf('aria-label="Fields total: expression mode"');

		expect(nameLine).toBeGreaterThan(-1);
		const name = body.indexOf('aria-label="Fields field name"');
		expect(name).toBeGreaterThan(-1);
		expect(name).toBeLessThan(nameLine);
		expect(value).toBeGreaterThan(nameLine);
		// The switch now follows the value rather than the name.
		expect(toggle).toBeGreaterThan(value);
	});
	it('shows a name that is an expression as its template', () => {
		const body = html(FIELDS, { assignments: [{ id: 'a', name: { mode: 'expression', value: '{{ $json.key }}' }, type: 'string', value: 'x' }] });
		expect(body).not.toContain('[object Object]');
		expect(body).toMatch(/<input aria-label="Fields field name" value="{{ \$json.key }}"/);
	});
	it('keeps a multi-line expression in a textarea, so its line breaks are not flattened', () => {
		const body = html(FIELDS, { assignments: [{ id: 'a', name: 'note', type: 'string', value: { mode: 'expression', value: '{{ $json.a }}\nsecond line' } }] });

		expect(body).toMatch(/<textarea aria-label="Fields field value"[^>]*>/);
		expect(body).not.toMatch(/<input aria-label="Fields field value"/);
	});
});

describe('a text area', () => {
	it('shows the rows its field asks for, and more for longer text, up to a limit', () => {
		const rows = (markup: string) => Number(markup.match(/<textarea[^>]*rows="(\d+)"/)?.[1]);
		const SQL: PropertyDefinition = { key: 'query', label: 'Query', kind: 'string', required: false, typeOptions: { rows: 5 } };
		expect(rows(html(SQL, 'select 1'))).toBe(5);
		expect(rows(html(SQL, Array(9).fill('and a = 1').join('\n')))).toBe(9);
		expect(rows(html(SQL, Array(80).fill('and a = 1').join('\n')))).toBe(16);
		// A fixed height beats rows, and drew every one of them a line high.
		expect(html(SQL, 'select 1')).not.toMatch(/<textarea[^>]*class="(?:[^"]* )?h-7[ "]/);
	});
});

describe('a JSON property', () => {
	const CLAIMS: PropertyDefinition = { key: 'claims', label: 'Claims', kind: 'json', required: false };

	it('shows text that is not JSON yet as it was typed, and says so', () => {
		const markup = html(CLAIMS, '{"a": ');
		expect(markup).toContain('{"a": ');
		expect(markup).toContain('This is not valid JSON yet.');
		expect(html(CLAIMS, { a: 1 })).not.toContain('not valid JSON');
		expect(html(CLAIMS, '')).not.toContain('not valid JSON');
	});
});

describe('a number property', () => {
	const LIMIT: PropertyDefinition = { key: 'limit', label: 'Limit', kind: 'number', required: false };

	it('says when what it holds is no number, and not while one is being typed', () => {
		expect(html(LIMIT, 'ten')).toContain('This has to be a number.');
		for (const value of [10, '10', '-', '', undefined]) expect(html(LIMIT, value)).not.toContain('has to be a number');
	});
});

describe('a boolean property', () => {
	const FLAG: PropertyDefinition = { key: 'flag', label: 'Send headers', kind: 'boolean', required: false };

	it('is one line: its name with the switch beside it, and no word for the state', () => {
		const markup = html(FLAG, true);
		const row = markup.slice(markup.indexOf('<div class="flex justify-between'), markup.indexOf('</button>'));
		expect(row).toContain('Send headers');
		expect(row).toContain('role="switch"');
		expect(markup.replace(/<[^>]*>/g, ' ').trim()).toBe('Send headers');
	});

	it('is a switch named by the property’s label, with no box around it', () => {
		const on = html(FLAG, true);
		const control = on.match(/<button[^>]*role="switch"[^>]*>/)?.[0] ?? '';
		const id = control.match(/id="([^"]+)"/)?.[1];

		expect(control).toContain('aria-checked="true"');
		expect(id).toBeTruthy();
		expect(on).toContain(`for="${id}"`);
		expect(on).not.toContain('type="checkbox"');
		expect(on).not.toMatch(/<(?:label|div)[^>]*rounded-md border border-input[^>]*>\s*<button[^>]*role="switch"/);
		expect(html(FLAG, false).match(/<button[^>]*role="switch"[^>]*>/)?.[0]).toContain('aria-checked="false"');
	});
});

describe('the Fixed | Expression switch above a field', () => {
	const URL_FIELD: PropertyDefinition = { key: 'url', label: 'URL', kind: 'string', required: false };
	const toggle = (markup: string) => markup.match(/<button[^>]*aria-label="URL: expression mode"[^>]*>[\s\S]*?<\/button>/)?.[0] ?? '';
	const filled = (markup: string) => [...toggle(markup).matchAll(/<span[^>]*data-segment="(on|off)"[^>]*class="([^"]*)"[^>]*>([^<]*)<\/span>/g)].filter((match) => /bg-/.test(match[2])).map((match) => match[3]);

	it('names both modes and fills the one in force', () => {
		expect(toggle(html(URL_FIELD, 'https://example.com'))).toContain('aria-checked="false"');
		expect(filled(html(URL_FIELD, 'https://example.com'))).toEqual(['Fixed']);
		expect(toggle(html(URL_FIELD, { mode: 'expression', value: '{{ $json.url }}' }))).toContain('aria-checked="true"');
		expect(filled(html(URL_FIELD, { mode: 'expression', value: '{{ $json.url }}' }))).toEqual(['Expression']);
	});

	it('is 24 px tall, one of the editor’s control heights', () => {
		expect(toggle(html(URL_FIELD, ''))).toMatch(/class="[^"]*\bh-6\b/);
	});
});


describe('a $(…) reference to a node the workflow does not have', () => {
	const URL_FIELD: PropertyDefinition = { key: 'url', label: 'URL', kind: 'string', required: false };
	const FIELDS: PropertyDefinition = { key: 'fields', label: 'Fields', kind: 'assignmentCollection', required: false };
	const workflowNodeNames = ['Manual', 'Fetch orders'];

	function markup(property: PropertyDefinition, value: unknown, names: string[] = workflowNodeNames): string {
		return render(PropertyField, { props: { property, value, workflowNodeNames: names, onChange() {} } }).body.replace(/<!--.*?-->/g, '');
	}

	function hint(body: string): string {
		return body.match(/<p id="[^"]*-hint"[^>]*>([\s\S]*?)<\/p>/)?.[0] ?? '';
	}

	it('is named under the field, in the error colour', () => {
		const body = markup(URL_FIELD, { mode: 'expression', value: `{{ $('Fetch order').item.json.url }}` });

		expect(hint(body)).toContain('No node named "Fetch order" in this workflow');
		expect(hint(body)).toContain('text-destructive');
	});

	it('is not flagged when the node exists', () => {
		const body = markup(URL_FIELD, { mode: 'expression', value: `{{ $('Fetch orders').item.json.url }}` });

		expect(hint(body)).not.toContain('No node named');
		expect(hint(body)).toContain('text-muted-foreground');
	});

	it('gives way to a shape problem, which has to be fixed first', () => {
		// A complete part that names a missing node, then a stray {{: the name
		// is readable, but the template does not parse, and that is said first.
		const body = markup(URL_FIELD, { mode: 'expression', value: `{{ $('Nope').item.json.url }} {{` });

		expect(hint(body)).toContain('Unbalanced');
		expect(hint(body)).not.toContain('No node named');
	});

	it('gives way to a syntax error, said under the field', () => {
		const body = markup(URL_FIELD, { mode: 'expression', value: `{{ $('Nope').item.json.url + }}` });

		expect(hint(body)).toContain('The expression ends before it is complete');
		expect(hint(body)).toContain('text-destructive');
		expect(hint(body)).not.toContain('No node named');
	});

	it('is not checked when the host passes no node names', () => {
		const body = markup(URL_FIELD, { mode: 'expression', value: `{{ $('Nope').item.json.url }}` }, []);

		expect(hint(body)).not.toContain('No node named');
	});

	it('is named on the Set row that holds it, and only that row', () => {
		const body = markup(FIELDS, {
			assignments: [
				{ id: 'a', name: 'good', type: 'string', value: { mode: 'expression', value: `{{ $('Manual').item.json.a }}` } },
				{ id: 'b', name: 'bad', type: 'string', value: { mode: 'expression', value: `{{ $node["Gone"].json.b }}` } }
			]
		});
		const problems = [...body.matchAll(/<p id="([^"]+)"[^>]*data-assignment-problem[^>]*>([^<]*)<\/p>/g)];

		expect(problems).toHaveLength(1);
		expect(problems[0][2]).toContain('No node named "Gone"');
		const inputs = [...body.matchAll(/<input aria-label="Fields field value"[^>]*>/g)].map((match) => match[0]);
		expect(inputs[0]).not.toContain('aria-invalid=');
		expect(inputs[0]).not.toContain('aria-describedby=');
		expect(inputs[1]).toContain('aria-invalid="true"');
		expect(inputs[1]).toContain(`aria-describedby="${problems[0][1]}"`);
	});

	it('names a syntax error on the Set row that holds it, before a missing node', () => {
		const body = markup(FIELDS, {
			assignments: [
				{ id: 'a', name: 'good', type: 'string', value: { mode: 'expression', value: `{{ $json.a }}` } },
				{ id: 'b', name: 'bad', type: 'string', value: { mode: 'expression', value: `{{ $('Gone').item.json.b ) }}` } }
			]
		});
		const problems = [...body.matchAll(/<p id="([^"]+)"[^>]*data-assignment-problem[^>]*>([^<]*)<\/p>/g)];

		expect(problems).toHaveLength(1);
		expect(problems[0][1]).toContain('row-1-problem');
		expect(problems[0][2]).toBe('Syntax error at “)”. The server will reject this expression.');
	});

	it('leaves a fixed Set row alone, since its text is sent as written', () => {
		const body = markup(FIELDS, { assignments: [{ id: 'a', name: 'note', type: 'string', value: "{{ $('Gone').item.json }}" }] });

		expect(body).not.toContain('data-assignment-problem');
	});
});

describe('a notice property', () => {
	const REPLACEMENT: PropertyDefinition = {
		key: 'replacement',
		label: 'Suggested replacement',
		kind: 'notice',
		required: false,
		description: 'What this server suggests instead of the Python, worked out from the source when it recognised a common shape.'
	};

	it('shows the text the server stored with the node, not what kind of text goes there', () => {
		const markup = html(REPLACEMENT, 'A Filter node does this without code.');
		expect(markup).toContain('A Filter node does this without code.');
		expect(markup).not.toContain('worked out from the source');
		expect(markup).toContain('data-notice="replacement"');
		expect(markup).not.toMatch(/<(input|textarea|select|option-select)/);
	});

	it('falls back to its description when nothing is stored', () => {
		for (const value of [undefined, '', '   ', 3]) {
			expect(html(REPLACEMENT, value)).toContain('worked out from the source');
		}
	});

	it('falls back to its label when it has no description either', () => {
		expect(html({ ...REPLACEMENT, description: undefined }, undefined)).toContain('Suggested replacement');
	});
});

// A fixed value is prose the customer typed, so it reads in the interface
// font; only an expression, which is code, keeps the monospace face. The class
// on the value control is the observable: the label text matches either way.
describe('value fonts follow fixed and expression mode', () => {
	const fontOf = (body: string, aria: string): string[] =>
		[...body.matchAll(new RegExp(`<(?:input|textarea)[^>]*aria-label="${aria}"[^>]*class="([^"]*)"`, 'g'))].map(([, cls]) => (cls.includes('font-mono') ? 'mono' : cls.includes('font-sans') ? 'sans' : 'none'));

	it('gives key-value rows sans for fixed text, mono for expressions and JSON', () => {
		const HEADERS: PropertyDefinition = { key: 'headers', label: 'Headers', kind: 'keyValue', required: false };
		const body = html(HEADERS, { Accept: 'application/json', Trace: { mode: 'expression', value: '{{ $json.id }}' }, Body: { a: 1 } });
		expect(fontOf(body, 'Headers field value')).toEqual(['sans', 'mono', 'mono']);
	});

	it('shows a header sent twice as two rows, where the field takes a name twice', () => {
		const cookies = { 'Set-Cookie': ['session=1; Path=/', 'refresh=2; Path=/v1/refresh'], 'X-Id': '7' };
		const HEADERS: PropertyDefinition = { key: 'headers', label: 'Headers', kind: 'keyValue', required: false };
		const rows = (body: string) => body.match(/data-row/g)?.length;
		const repeated = html({ ...HEADERS, typeOptions: { repeatedNames: true } }, cookies);
		expect(rows(repeated)).toBe(3);
		expect(repeated.match(/value="Set-Cookie"/g)).toHaveLength(2);
		expect(repeated).toContain('refresh=2; Path=/v1/refresh');
		// Elsewhere a list is one value, as it always was.
		expect(rows(html(HEADERS, cookies))).toBe(2);
	});

	it('keeps Set rows of JSON types in mono even when fixed', () => {
		const FIELDS: PropertyDefinition = { key: 'fields', label: 'Fields', kind: 'assignmentCollection', required: false };
		const body = html(FIELDS, {
			assignments: [
				{ id: 'a', name: 'note', type: 'string', value: 'hello' },
				{ id: 'b', name: 'tags', type: 'array', value: '["x"]' },
				{ id: 'c', name: 'total', type: 'number', value: { mode: 'expression', value: '{{ $json.n }}' } }
			]
		});
		expect(fontOf(body, 'Fields field value')).toEqual(['sans', 'mono', 'mono']);
	});

	it('sets each condition side by its own mode', () => {
		const CONDITIONS: PropertyDefinition = { key: 'conditions', label: 'Conditions', kind: 'conditions', required: false };
		const body = html(CONDITIONS, { combinator: 'and', conditions: [{ leftValue: { mode: 'expression', value: '{{ $json.n }}' }, operator: { type: 'number', operation: 'gt' }, rightValue: '5' }], options: { caseSensitive: true } });
		const fonts = [...body.matchAll(/<input[^>]*class="([^"]*)"[^>]*oninput|<input[^>]*class="([^"]*)"/g)].map((m) => m[1] ?? m[2]).filter((c) => /font-(mono|sans)/.test(c));
		expect(fonts.map((c) => (c.includes('font-mono') ? 'mono' : 'sans'))).toEqual(['mono', 'sans']);
	});
});

// An n8n import can carry a collection (the Chat Trigger's options) as one
// expression. The collection branch names it unreadable and offers Clear;
// the expression textarea must not take that value first, or the Clear
// button never shows and the stored marker can't be removed.
describe('a collection given as one expression', () => {
	const OPTIONS: PropertyDefinition = {
		key: 'options',
		label: 'Options',
		kind: 'collection',
		required: false,
		fields: [{ key: 'title', label: 'Title', kind: 'string', required: false }]
	};

	it('shows the unreadable notice and its Clear button, not an expression box', () => {
		const markup = html(OPTIONS, { mode: 'expression', value: '{{ $json.options }}' });
		expect(markup).not.toContain('<textarea');
		expect(markup).toContain('{{ $json.options }}');
		expect(markup).toContain('border-destructive/40');
	});

	it('still reads a plain collection as its options', () => {
		const markup = html(OPTIONS, { title: 'Hi' });
		expect(markup).not.toContain('border-destructive/40');
	});
});

// A collection's options follow the parameters as the panel shows them: a
// parameter left at its default counts as set to it. The Chat Trigger's page
// title applies to a public chat in the hosted mode, which is the default
// mode, so a stored title under an unset mode is an option in use, not one
// stranded on "does not apply to this operation".
describe('a collection whose options follow a defaulted parameter', () => {
	const OPTIONS: PropertyDefinition = {
		key: 'options',
		label: 'Options',
		kind: 'collection',
		required: false,
		fields: [
			{
				key: 'title',
				label: 'Title',
				kind: 'string',
				required: false,
				visibleWhen: [{ key: 'public', equals: true }, { key: 'mode', equals: 'hostedChat' }]
			}
		]
	};

	it('calls an option that does not apply by the name it had in the panel', () => {
		const rendered = render(PropertyField, {
			props: { property: OPTIONS, value: { title: 'Warung Sari' }, siblings: { public: false }, shownWith: { public: false, mode: 'hostedChat' }, onChange() {} }
		});
		const markup = rendered.body.replace(/<!--.*?-->/g, '');
		expect(markup).toContain('Title is set but does not apply to this operation.');
		expect(markup).toContain('aria-label="Remove Title"');
	});

	it('reads the option as in use when the panel shows the default', () => {
		const rendered = render(PropertyField, {
			props: {
				property: OPTIONS,
				value: { title: 'Warung Sari' },
				siblings: { public: true },
				shownWith: { public: true, mode: 'hostedChat' },
				onChange() {}
			}
		});
		const markup = rendered.body.replace(/<!--.*?-->/g, '');
		expect(markup).not.toContain('does not apply');
		expect(markup).toContain('Warung Sari');
	});

	it('still names an option that does not apply under the parameters shown', () => {
		const rendered = render(PropertyField, {
			props: {
				property: OPTIONS,
				value: { title: 'Warung Sari' },
				siblings: { public: true },
				shownWith: { public: true, mode: 'webhook' },
				onChange() {}
			}
		});
		expect(rendered.body).toContain('does not apply');
	});
});

// Respond to Chat's wait limit, inside its Options: one set of named fields,
// which had only a JSON box before.
describe('a fixed collection with one set of fields', () => {
	const VALUES = [
		{ key: 'limitType', label: 'Limit type', kind: 'options', required: false, default: 'afterTimeInterval', options: [{ label: 'After time interval', value: 'afterTimeInterval' }, { label: 'At specified time', value: 'atSpecifiedTime' }] },
		{ key: 'resumeAmount', label: 'Limit amount', kind: 'number', required: false, default: 1, visibleWhen: [{ key: 'limitType', equals: 'afterTimeInterval' }] },
		{ key: 'maxDateAndTime', label: 'Limit at', kind: 'string', required: false, visibleWhen: [{ key: 'limitType', equals: 'atSpecifiedTime' }] }
	] as PropertyDefinition[];
	const OPTIONS: PropertyDefinition = {
		key: 'options',
		label: 'Options',
		kind: 'collection',
		required: false,
		fields: [{ key: 'limitWaitTime', label: 'Limit wait time', kind: 'fixedCollection', required: false, groups: [{ key: 'values', label: 'Limit', fields: VALUES }] }]
	};

	it('shows the fields the stored limit type uses, as controls', () => {
		const interval = html(OPTIONS, { limitWaitTime: { values: { resumeAmount: 45 } } });
		expect(interval).toContain('Limit amount');
		expect(interval).toMatch(/value="45"/);
		expect(interval).not.toContain('Limit at');
		expect(interval).not.toContain('<textarea');

		const date = html(OPTIONS, { limitWaitTime: { values: { limitType: 'atSpecifiedTime', maxDateAndTime: '2027-01-01T09:00:00Z' } } });
		expect(date).toContain('2027-01-01T09:00:00Z');
		expect(date).not.toContain('Limit amount');
	});

	it('keeps the JSON box for fields that are one expression', () => {
		expect(html(OPTIONS, { limitWaitTime: { values: { mode: 'expression', value: '{{ $json.limit }}' } } })).toContain('$json.limit');
	});
});

describe('a list of rows that was a JSON box', () => {
	const EMBEDS: PropertyDefinition = {
		key: 'embeds',
		label: 'Embeds',
		kind: 'fixedCollection',
		required: false,
		typeOptions: { multipleValues: true, jsonValue: true },
		groups: [
			{
				key: 'values',
				label: 'Embed',
				fields: [
					{ key: 'title', label: 'Title', kind: 'string', required: false },
					{ key: 'color', label: 'Color', kind: 'string', required: false, typeOptions: { editor: 'color' } }
				]
			}
		]
	};

	it('opens the text of its value as rows', () => {
		const markup = html(EMBEDS, '{"values":[{"title":"Release"}]}');
		expect(markup).toContain('value="Release"');
		expect(markup).not.toContain('<textarea');
	});

	it('shows what rows cannot as JSON, and says so', () => {
		const markup = html(EMBEDS, { values: ['text'] });
		expect(markup).toContain('data-outside-form');
		expect(markup).toMatch(/<textarea[^>]*aria-label="Embeds value"/);
		expect(markup).not.toContain('Add Embed');
		expect(html(EMBEDS, '{ not json')).toContain('This is not valid JSON yet.');
	});

	it('an expression in its place stays one, with the way back to the form', () => {
		const markup = html(EMBEDS, { mode: 'expression', value: '{{ $json.embeds }}' });
		expect(markup).toContain('{{ $json.embeds }}');
		expect(markup).toContain('data-mode-toggle');
		// The rows offer the switch too, and so does the text of an expression
		// that was switched to Fixed.
		expect(html(EMBEDS, undefined)).toContain('data-mode-toggle');
		const fixed = html(EMBEDS, flipMode('fixedCollection', { mode: 'expression', value: '{{ $json.embeds }}' }));
		expect(fixed).toMatch(/<textarea[^>]*>\{\{ \$json\.embeds \}\}/);
		expect(fixed).toContain('data-mode-toggle');
		// A list no node reads as an expression has none to offer.
		expect(html({ ...EMBEDS, typeOptions: { multipleValues: true } }, undefined)).not.toContain('data-mode-toggle');
	});

	it('shows an expression an import kept in a row as one, without its mark', () => {
		const markup = html(EMBEDS, { values: [{ title: '={{ $json.title }}' }] });
		expect(markup).toContain('{{ $json.title }}');
		expect(markup).not.toContain('={{');
	});

	it('shows a colour as the text a colour is written in, whatever it is stored as', () => {
		const colour = (value: unknown) => [...html(EMBEDS, { values: [{ color: value }] }).matchAll(/<input[^>]*>/g)].map(([tag]) => [tag.match(/type="(\w+)"/)?.[1], tag.match(/value="([^"]*)"/)?.[1]]).slice(-2);
		expect(colour('#00FF00')).toEqual([['color', '#00ff00'], [undefined, '#00FF00']]);
		expect(colour(65280)).toEqual([['color', '#00ff00'], [undefined, '#00ff00']]);
		expect(colour('red')).toEqual([['color', ''], [undefined, 'red']]);
	});
});

describe('a schema', () => {
	it('says of which field a Required box is', () => {
		const markup = html(SHAPE, '{"type":"object","required":["mood"],"properties":{"mood":{"type":"string"},"topic":{"type":"string"}}}');
		for (const text of ['aria-label="Required: mood"', 'aria-label="Required: topic"']) expect(markup).toContain(text);
	});

	const SHAPE: PropertyDefinition = { key: 'jsonSchema', label: 'Answer', kind: 'string', required: false, typeOptions: { editor: 'jsonSchema' } };

	it('is a list of fields, nested ones too', () => {
		const markup = html(SHAPE, '{"type":"object","required":["mood"],"properties":{"mood":{"type":"string","enum":["good","bad"],"description":"How it reads"},"order":{"type":"object","properties":{"total":{"type":"number"}}}}}');
		for (const text of ['value="mood"', 'value="How it reads"', 'value="order"', 'value="total"', 'aria-label="Name of order field 1"']) expect(markup).toContain(text);
		expect(markup).toMatch(/data-schema-unshown[^>]*>[^<]*enum/);
		expect(markup).not.toContain('<textarea');
	});

	it('that no list of fields can show is its JSON', () => {
		const markup = html(SHAPE, '{"type":"object","required":["gone"],"properties":{}}');
		expect(markup).toContain('<textarea');
		expect(markup).toContain('This schema says more than a list of fields can show');
		expect(html(SHAPE, '{ "type": ')).toContain('This is not valid JSON yet.');
	});

	it('of a list item says what each item is', () => {
		const markup = render(PropertyField, { props: { property: SHAPE, value: '{"type":"string"}', shownWith: { schemaType: 'itemList' }, onChange() {} } }).body;
		expect(markup).toContain('Each item is');
		expect(markup).toContain('<option value="string" selected');
	});
});

describe('the box an expression is typed in', () => {
	const TEXT: PropertyDefinition = { key: 'text', label: 'Text', kind: 'string', required: false, typeOptions: { rows: 3 } };
	const template = "Hi {{ $json.name.trim() || 'you' }}";
	const copy = (markup: string) => /<div[^>]*data-template-colours[^>]*>(.*?)<\/div>/s.exec(markup);
	const textOf = (markup: string) => markup.replace(/<[^>]+>/g, '').replaceAll('&lt;', '<').replaceAll('&amp;', '&');

	it('shows its template in colours, on a copy no assistive technology meets', () => {
		const markup = html(TEXT, { mode: 'expression', value: template });
		const [element, inner] = copy(markup)!;

		expect(textOf(inner)).toBe(template);
		expect(element).toContain('aria-hidden="true"');
		expect(element).toContain('tabindex="-1"');
		expect(inner).toMatch(/<span class="text-\(--code-keyword\)">\$json<\/span>/);
		expect(inner).toMatch(/<span class="text-\(--code-string\)">'you'<\/span>/);
		// The box itself keeps the text, and only its ink is given up.
		expect(markup).toMatch(/<textarea[^>]*class="[^"]*text-transparent[^"]*"[^>]*>/);
	});

	it('keeps its own ink where nothing is coloured: a fixed text, an empty or a very long expression', () => {
		for (const value of ['Hi {there}', { mode: 'expression', value: '' }, { mode: 'expression', value: `{{ $json.a }}${'x'.repeat(20_000)}` }]) {
			const markup = html(TEXT, value);
			expect(copy(markup)).toBeNull();
			expect(markup).not.toContain('text-transparent');
		}
	});

	it('writes the example under it in the code face', () => {
		expect(html(TEXT, { mode: 'expression', value: template })).toMatch(/for example <code class="font-mono[^"]*">\{\{ \$json\.id \}\}<\/code>\./);
	});
});

describe('an expression that was saved as plain text', () => {
	const notices = (property: PropertyDefinition, value: unknown) => {
		setExpressionGrammar({ roots: ['$json', '$now'], functions: [] });
		try {
			return html(property, value).split('data-braces-as-text').length - 1;
		} finally {
			setExpressionGrammar(undefined);
		}
	};
	const meant = '{{ $json.tier }}';
	const marked = { mode: 'expression', value: meant };
	const field = (kind: string, typeOptions = {}, key = 'text') => ({ key, label: 'Text', kind, required: false, typeOptions }) as PropertyDefinition;

	it('has a notice at each side of a condition, and at a row’s or a field’s value', () => {
		const condition = (leftValue: unknown, rightValue: unknown) => ({ combinator: 'and', conditions: [{ leftValue, operator: { type: 'string', operation: 'equals' }, rightValue }] });
		expect(notices(field('conditions'), condition(meant, meant))).toBe(2);
		expect(notices(field('conditions'), condition(marked, 'gold'))).toBe(0);
		expect(notices(field('assignmentCollection'), { assignments: [{ id: 'a', name: 'x', type: 'string', value: meant }, { id: 'b', name: 'y', type: 'string', value: marked }] })).toBe(1);
		expect(notices(field('keyValue'), { Authorization: meant, Accept: 'application/json' })).toBe(1);
		expect(notices(field('string'), `Hi ${meant}`)).toBe(1);
		expect(notices(field('json'), { a: meant })).toBe(1);
		expect(notices(field('string'), marked)).toBe(0);
	});

	it('has none where text may be meant', () => {
		expect(notices(field('string'), 'Hi {{name}}')).toBe(0);
		expect(notices(field('string', { editor: 'code', editorLanguage: 'javaScript' }), `// ${meant}`)).toBe(0);
		expect(notices(field('string', { fieldNames: 'list' }), meant)).toBe(0);
		expect(notices(field('string', { password: true }), meant)).toBe(0);
		expect(notices(field('string', {}, 'toolDescription'), meant)).toBe(0);
	});
});

describe('a switch that holds a text, as an agent may write one', () => {
	const shown = (value: unknown) => /data-state="(\w+)"|aria-checked="(\w+)"/.exec(html({ key: 'sendBody', label: 'Send body', kind: 'boolean', required: false }, value))?.slice(1).find(Boolean);

	it('shows what the text says', () => {
		expect(shown('false')).toBe(shown(false));
		expect(shown('true')).toBe(shown(true));
		expect(shown(true)).not.toBe(shown(false));
	});
});
