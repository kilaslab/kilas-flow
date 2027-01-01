/**
 * Reading and writing a `conditions` property's rows.
 *
 * The stored value is n8n's filter object
 * `{combinator, conditions: [{leftValue, operator: {type, operation}, rightValue}], options}`
 * — the shape the runtime executes and the importer writes. A bare array of
 * legacy `{field, operator, value}` rows (what this editor used to write) is
 * still read, so old documents keep opening.
 *
 * A row's left and right values are parameters like any other: fixed unless
 * they carry the expression marker `{"mode":"expression","value":"…"}`, which
 * is what the engine resolves per item and what the n8n importer writes for
 * n8n's `={{ … }}` (and the exporter writes back).
 */

import { expressionFromTyping, isExpression } from './parameter.js';

export type ConditionOperator =
	| 'equals'
	| 'notEquals'
	| 'contains'
	| 'notContains'
	| 'startsWith'
	| 'notStartsWith'
	| 'endsWith'
	| 'notEndsWith'
	| 'regex'
	| 'notRegex'
	| 'empty'
	| 'notEmpty'
	| 'exists'
	| 'notExists'
	| 'gt'
	| 'gte'
	| 'lt'
	| 'lte'
	| 'true'
	| 'false'
	| 'after'
	| 'before'
	| 'afterOrEquals'
	| 'beforeOrEquals'
	| 'lengthEquals'
	| 'lengthNotEquals'
	| 'lengthGt'
	| 'lengthLt'
	| 'lengthGte'
	| 'lengthLte'
	| 'like'
	| 'ilike';

export type ConditionValueType = 'string' | 'number' | 'boolean' | 'dateTime' | 'array' | 'object';

export type Combinator = 'and' | 'or';

export type Condition = {
	leftValue: unknown;
	operator: { type: ConditionValueType; operation: ConditionOperator };
	rightValue?: unknown;
};

export type FilterValue = {
	combinator: Combinator;
	conditions: Condition[];
	/** What the editor has no control for, such as `typeValidation`, stays as it is. */
	options: { caseSensitive: boolean; [other: string]: unknown };
};

/** The operators that compare against nothing. */
export const VALUELESS_OPERATORS: ConditionOperator[] = ['exists', 'notExists', 'empty', 'notEmpty', 'true', 'false'];

const OPERATOR_TYPES: Record<ConditionOperator, ConditionValueType> = {
	equals: 'string',
	notEquals: 'string',
	contains: 'string',
	notContains: 'string',
	startsWith: 'string',
	notStartsWith: 'string',
	endsWith: 'string',
	notEndsWith: 'string',
	regex: 'string',
	notRegex: 'string',
	empty: 'string',
	notEmpty: 'string',
	exists: 'string',
	notExists: 'string',
	gt: 'number',
	gte: 'number',
	lt: 'number',
	lte: 'number',
	true: 'boolean',
	false: 'boolean',
	after: 'dateTime',
	before: 'dateTime',
	afterOrEquals: 'dateTime',
	beforeOrEquals: 'dateTime',
	lengthEquals: 'array',
	lengthNotEquals: 'array',
	lengthGt: 'array',
	lengthLt: 'array',
	lengthGte: 'array',
	lengthLte: 'array',
	// SQL's pattern match, offered only where a field declares it (a WHERE
	// row); the IF evaluator has no such operation.
	like: 'string',
	ilike: 'string'
};

/**
 * The operations each type compares with, in the order the picker lists them:
 * the ones internal/conditions runs for that type, and no others. A string
 * row is never offered "is true" or "after", which the evaluator would refuse
 * at run time. `exists` and `notExists` look only at whether the value is
 * there, so every type has them.
 */
export const OPERATIONS_BY_TYPE: Record<ConditionValueType, readonly ConditionOperator[]> = {
	string: ['equals', 'notEquals', 'contains', 'notContains', 'startsWith', 'notStartsWith', 'endsWith', 'notEndsWith', 'regex', 'notRegex', 'empty', 'notEmpty', 'exists', 'notExists'],
	number: ['equals', 'notEquals', 'gt', 'lt', 'gte', 'lte', 'empty', 'notEmpty', 'exists', 'notExists'],
	dateTime: ['equals', 'notEquals', 'after', 'before', 'afterOrEquals', 'beforeOrEquals', 'empty', 'notEmpty', 'exists', 'notExists'],
	boolean: ['true', 'false', 'equals', 'notEquals', 'empty', 'notEmpty', 'exists', 'notExists'],
	array: ['contains', 'notContains', 'lengthEquals', 'lengthNotEquals', 'lengthGt', 'lengthLt', 'lengthGte', 'lengthLte', 'empty', 'notEmpty', 'exists', 'notExists'],
	object: ['empty', 'notEmpty', 'exists', 'notExists']
};

/**
 * The operations to list for a row: the field's own list when it declares one
 * (a SQL WHERE runs only a few), otherwise the row's type's. A stored
 * operation the list leaves out (an older or imported document) is put first,
 * so the picker shows what is stored rather than a blank.
 */
export function operationsFor(type: ConditionValueType, current?: ConditionOperator, declared?: readonly string[] | null): ConditionOperator[] {
	const own: ConditionOperator[] = declared?.length ? declared.filter((name): name is ConditionOperator => KNOWN_OPERATIONS.has(name)) : [...OPERATIONS_BY_TYPE[type]];
	return current && !own.includes(current) ? [current, ...own] : own;
}

/**
 * Operations that ask the same question of different types: "larger than" is
 * "after" for a date and "length larger than" for a list. A row whose type
 * changes keeps the question rather than falling back to the first operation.
 */
const EQUIVALENT_OPERATIONS: readonly (readonly ConditionOperator[])[] = [
	['gt', 'after', 'lengthGt'],
	['gte', 'afterOrEquals', 'lengthGte'],
	['lt', 'before', 'lengthLt'],
	['lte', 'beforeOrEquals', 'lengthLte'],
	['equals', 'lengthEquals'],
	['notEquals', 'lengthNotEquals']
];

/**
 * The operator a row gets when its type changes: the same operation when the
 * new type runs it too (equals stays equals from string to number), else the
 * same question in the new type's terms (larger than becomes after for a
 * date), else the new type's first operation.
 */
export function operatorForType(type: ConditionValueType, operation: ConditionOperator): { type: ConditionValueType; operation: ConditionOperator } {
	const own = OPERATIONS_BY_TYPE[type];
	if (own.includes(operation)) return { type, operation };
	const equivalent = EQUIVALENT_OPERATIONS.find((group) => group.includes(operation))?.find((candidate) => own.includes(candidate));
	return { type, operation: equivalent ?? own[0]! };
}

const KNOWN_OPERATIONS = new Set<string>(Object.keys(OPERATOR_TYPES));

/**
 * Legacy aliases folded to the canonical vocabulary the evaluator runs.
 * n8n v1 spelled the numeric comparisons larger/largerEqual/smaller/
 * smallerEqual; the Go evaluator folds both spellings at the comparison
 * (numberOperation), so the editor canonicalises at the read boundary and
 * documents never carry the old names after a save.
 */
const OPERATOR_ALIASES: Record<string, ConditionOperator> = {
	larger: 'gt',
	largerEqual: 'gte',
	smaller: 'lt',
	smallerEqual: 'lte'
};

function isObject(value: unknown): value is Record<string, unknown> {
	return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function operatorOf(type: unknown, operation: unknown): { type: ConditionValueType; operation: ConditionOperator } {
	const name = String(operation);
	const canonical = OPERATOR_ALIASES[name] ?? (KNOWN_OPERATIONS.has(name) ? (name as ConditionOperator) : 'equals');
	const declared = type === 'string' || type === 'number' || type === 'boolean' || type === 'dateTime' || type === 'array' || type === 'object' ? (type as ConditionValueType) : null;
	return { type: declared ?? OPERATOR_TYPES[canonical], operation: canonical };
}

function combinatorOf(value: unknown): Combinator {
	return value === 'or' ? 'or' : 'and';
}

/** Reads the stored filter, whatever shape it currently holds. */
export function readFilterValue(value: unknown): FilterValue {
	if (isObject(value) && Array.isArray(value.conditions)) {
		const options = isObject(value.options) ? value.options : {};
		return {
			combinator: combinatorOf(value.combinator),
			conditions: value.conditions.filter(isObject).map((row) => readRichRow(row)),
			options: { ...options, caseSensitive: typeof options.caseSensitive === 'boolean' ? options.caseSensitive : true }
		};
	}
	return { combinator: 'and', conditions: readConditions(value), options: { caseSensitive: true } };
}

function readRichRow(row: Record<string, unknown>): Condition {
	const operator = isObject(row.operator) ? row.operator : {};
	const parsed = operatorOf(operator.type, operator.operation);
	const condition: Condition = { leftValue: row.leftValue ?? '', operator: parsed };
	if (!VALUELESS_OPERATORS.includes(parsed.operation)) condition.rightValue = row.rightValue ?? '';
	return condition;
}

/** Writes rows back in the rich shape the runtime executes. */
export function writeFilterValue(filter: FilterValue): Record<string, unknown> {
	return {
		combinator: filter.combinator,
		conditions: filter.conditions.map((row) => {
			const entry: Record<string, unknown> = {
				leftValue: row.leftValue,
				operator: { type: row.operator.type, operation: row.operator.operation }
			};
			if (!VALUELESS_OPERATORS.includes(row.operator.operation)) entry.rightValue = row.rightValue ?? '';
			return entry;
		}),
		options: { ...filter.options }
	};
}

/** Reads the stored rows, in order, skipping anything that is not one. */
export function readConditions(value: unknown): Condition[] {
	if (!Array.isArray(value)) return [];
	return value.filter(isObject).map((row) => {
		if (isObject(row.operator)) return readRichRow(row);
		const operator = operatorOf(undefined, row.operator);
		const condition: Condition = { leftValue: typeof row.field === 'string' ? row.field : '', operator };
		if (!VALUELESS_OPERATORS.includes(operator.operation)) condition.rightValue = row.value;
		return condition;
	});
}

/** A fresh row, at the defaults the control shows. */
export function newCondition(): Condition {
	return { leftValue: '', operator: { type: 'string', operation: 'equals' }, rightValue: '' };
}

/**
 * Applies a patch to one row, dropping the value when the operator stops
 * taking one — so a rule that becomes "exists" does not keep a stale value
 * that nothing reads and the next reader has to wonder about.
 */
export function updateCondition(rows: Condition[], index: number, patch: Partial<Condition>): Condition[] {
	return rows.map((row, position) => {
		if (position !== index) return row;
		const next: Condition = { ...row, ...patch };
		if (next.operator && VALUELESS_OPERATORS.includes(next.operator.operation)) delete next.rightValue;
		return next;
	});
}

export function removeCondition(rows: Condition[], index: number): Condition[] {
	return rows.filter((_, position) => position !== index);
}

/**
 * Moves one row by an offset, clamped rather than wrapped.
 *
 * Order is meaningful — the rules are read top to bottom — so this exists at
 * all; wrapping would make the last row jump to the top on a click meant to
 * nudge it down, which is the kind of surprise that costs someone their rule.
 */
export function moveCondition(rows: Condition[], index: number, offset: number): Condition[] {
	const target = index + offset;
	if (index < 0 || index >= rows.length || target < 0 || target >= rows.length) return rows;
	const moved = [...rows];
	const [row] = moved.splice(index, 1);
	moved.splice(target, 0, row);
	return moved;
}

/** One side of a condition row. */
export type ConditionOperand = 'leftValue' | 'rightValue';

/**
 * The text an operand's box shows: an expression's template, a fixed value
 * as itself. An expression is never shown as its marker's JSON (or as
 * `[object Object]`), which the first keystroke would write back as text.
 */
export function operandText(value: unknown): string {
	if (isExpression(value)) return value.value;
	if (value === undefined || value === null) return '';
	return typeof value === 'object' ? JSON.stringify(value) : String(value);
}

/**
 * What typing `text` into an operand that held `previous` stores, and where
 * the caret goes when the text was rewritten.
 *
 * The rule is every other text field's (see `expressionFromTyping`): an
 * expression stays one and takes the new template; a fixed value becomes an
 * expression when `{{` (or a lone `=`, or a pasted `={{ … }}`) is typed into
 * it; anything else stays fixed text. A fixed value that already held `{{`
 * stays fixed, which is how a literal `{{` is kept.
 */
export function operandFromTyping(previous: unknown, text: string, caret: number = text.length): { value: unknown; caret?: number } {
	if (isExpression(previous)) return { value: { mode: 'expression', value: text } };
	const turned = expressionFromTyping(operandText(previous), text, caret);
	if (!turned) return { value: text };
	return turned.value.value === text ? { value: turned.value } : { value: turned.value, caret: turned.caret };
}

/** Flips an operand between Fixed and Expression, keeping its text. */
export function toggleOperand(value: unknown): unknown {
	return isExpression(value) ? value.value : { mode: 'expression', value: operandText(value) };
}
