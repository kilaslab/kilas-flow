<script lang="ts" module>
	import type { MapperColumn as MapperColumnShape } from '#lib/api/generated/models/index.js';

	// Shared across every field of every node on the page, and bounded inside
	// `loadSoon`: the same loader with the same dependencies and the same
	// credential has one answer, so flicking between two nodes of a type must
	// not re-ask the server for it.
	const optionsCache = new Map<string, { options: { label: string; value: string }[]; reason: string }>();
	const schemaCache = new Map<string, { fields: MapperColumnShape[]; reason: string }>();

	// A true/false value as a choice of two, the way a boolean column or a
	// boolean assignment row is picked.
	const BOOLEAN_CHOICES = [
		{ value: 'true', label: 'true' },
		{ value: 'false', label: 'false' }
	] as const;
</script>

<script lang="ts">
	import { tick, untrack } from 'svelte';

	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import ChevronUp from '@lucide/svelte/icons/chevron-up';
	import CircleHelp from '@lucide/svelte/icons/circle-help';
	import Plus from '@lucide/svelte/icons/plus';
	import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
	import X from '@lucide/svelte/icons/x';

	import type { MapperColumn, PropertyDefinition } from '#lib/api/generated/models/index.js';
	// Self-import rather than <svelte:self>, which Svelte 5 deprecates.
	import PropertyField from './property-field.svelte';
	import { keyValueObject, keyValueRows, renameKeyValue, repeatedNameValue, shownKeyValue, typedValue, type KeyValueRow } from '#lib/workflow-editor/key-value.js';
	import {
		ASSIGNMENT_TYPES,
		defaultForType,
		newAssignmentID,
		assignmentName,
		assignmentNameFromTyping,
		readAssignments,
		writeAssignments,
		type Assignment,
		type AssignmentType
	} from '#lib/workflow-editor/assignments.js';
import { expressionSyntaxError, strayClosingBraces, unknownNodeReference, validateExpressionShape } from '#lib/workflow-editor/expression-grammar.js';
	import { needsEvaluation, previewScheduler, type ExpressionPreviewSource, type PreviewAnswer } from '#lib/workflow-editor/expression-preview.js';
	import {
		VALUELESS_OPERATORS,
		moveCondition,
		newCondition,
		operandFromTyping,
		operandText,
		removeCondition,
		toggleOperand,
		readFilterValue,
		operationsFor,
		operatorForType,
		updateCondition,
		writeFilterValue,
		type Condition,
		type ConditionOperand,
		type ConditionOperator,
		type ConditionValueType
	} from '#lib/workflow-editor/conditions.js';
	import { currentMode, readLocator, switchMode, writeLocator } from '#lib/workflow-editor/resource-locator.js';
	import {
		MAPPING_MANUAL,
		columnControl,
		columnDraft,
		columnText,
		editColumn,
		flipColumnExpression,
		flipColumnSource,
		isModelDefined,
		isWholeExpression,
		incomingColumns,
		knownColumnType,
		matchableColumns,
		readMapping,
		topLevelNames,
		typeIntoColumn,
		wholeExpressionTemplate,
		writableColumns,
		writeMapping
	} from '#lib/workflow-editor/resource-mapper.js';
	import {
		editableGroup,
		followRows,
		formValue,
		groupEntries,
		groupFields,
		kindsOfEntry,
		newGroupEntry,
		repeatedGroup,
		rowsShow,
		singleGroup,
		visibleGroupFields,
		writeGroupEntries,
		writeGroupField,
		writeKindOfEntry,
		type FollowedRow
	} from '#lib/workflow-editor/fixed-collection.js';
	import {
		addOption,
		addableOptions,
		collectionValue,
		removeOption,
		setOption,
		setOptions,
		strandedOptions,
		unreadable
	} from '#lib/workflow-editor/collection.js';
import { asExpression, asFixed, pickerColor, readMarked, choiceAfterMove, exactNumber, expressionFromTyping, expressionTemplate, shownText, flipMode, isExpression, needsMultiline, type ExpressionValue } from '#lib/workflow-editor/parameter.js';
	import { draggedFieldName, withFieldName } from '#lib/workflow-editor/field-names.js';
	import { asMeant, writtenAsText } from '#lib/workflow-editor/written-as-text.js';
	import CodeEditor from './code-editor.svelte';
	import ExpressionText from './expression-text.svelte';
	import SchemaEditor from './schema-editor.svelte';
	import OptionSelect, { type OptionSelectOption } from '#lib/components/dashboard/option-select.svelte';
	import { Switch } from '#lib/components/ui/switch/index.js';
import { listsOwnRecords, loadSoon, loaderSignature } from '#lib/workflow-editor/loader-cache.js';
import { offeredOptions, withDefaults } from '#lib/workflow-editor/visibility.js';
	import { isEmbedded } from '#lib/embed/embedded.js';
	import * as m from '#lib/paraglide/messages.js';

	let {
		property,
		value,
		siblings = {},
		shownWith,
		onChange,
		loadOptions,
		loadSchema,
		contextKey = '',
		ownerKey = '',
		upstreamNodeNames = [],
		upstreamFieldPaths = [],
		workflowNodeNames = [],
		preview,
		bracesEvaluated = false,
		missing = false
	}: {
		property: PropertyDefinition;
		value: unknown;
		siblings?: Record<string, unknown>;
		/**
		 * The parameters the panel shows the node by: `siblings` with each
		 * unset parameter at its default. A collection decides which of its
		 * options apply from these, as the panel decides which fields show,
		 * so an option that depends on a parameter left at its default (a
		 * public chat's page title under the default hosted mode) is not
		 * called stranded. Defaults to `siblings`.
		 */
		shownWith?: Record<string, unknown>;
		onChange: (value: unknown) => void;
		loadOptions?: (property: PropertyDefinition, mode?: string) => Promise<{ options: { label: string; value: string }[]; reason: string }>;
		loadSchema?: (property: PropertyDefinition) => Promise<{ fields: MapperColumn[]; reason: string }>;
		/**
		 * What outside the node's parameters a loader's answer depends on — the
		 * selected credential, today.
		 *
		 * Passed in rather than read from the node: this component must not track
		 * the whole node, or every keystroke elsewhere re-fires its loader.
		 */
		contextKey?: string;
		/**
		 * Which node this field edits. The panel reuses a field across node
		 * selections when two nodes share a parameter key, so a control that keeps
		 * its own state — a code editor's undo history — remounts on a change.
		 */
		ownerKey?: string;
		/** Names of upstream nodes, for `$('Name')` completions. */
		upstreamNodeNames?: string[];
		/** Dotted `$json` paths from the last run, for field completions. */
		upstreamFieldPaths?: string[];
		/**
		 * Every node name in the workflow, so a `$('Name')` that names none of
		 * them is flagged as it is typed. Empty when the host does not know them,
		 * which flags nothing.
		 */
		workflowNodeNames?: string[];
		/**
		 * What an expression here can be previewed against: the items of the
		 * node's last run and a way to evaluate a template for one of them, or
		 * `not-run` when the last run never reached the node.
		 */
		preview?: ExpressionPreviewSource;
		/** The node evaluates a `{{ }}` without the expression mark as well, so a text with one needs no notice. */
		bracesEvaluated?: boolean;
		/** A required field the node shows and leaves empty: outlined, with a line saying so. */
		missing?: boolean;
	} = $props();

	// Every free-text control can carry an expression; only a checkbox and a
	// nested collection lack a surface to show a template in, and a code
	// editor holds a program, where `{{ }}` or a leading `=` is program text. Selects,
	// locators, key-value rows, assignment rows and condition operands all get
	// the toggle — n8n reaches the same shape through noDataExpression.
	/**
	 * A field dragged from the node view's Input arrives as `{{ $json.… }}`.
	 * Dropped on a fixed text field it turns the field into an expression,
	 * the drop appended to what was there, as n8n's mapping does. A field that
	 * holds the names of fields takes the name.
	 */
	function dropMapping(event: DragEvent) {
		const text = event.dataTransfer?.getData('text/plain') ?? '';
		if (!expressionCapable || !text.startsWith('{{') || !text.endsWith('}}')) return;
		event.preventDefault();
		const name = typeOptions.fieldNames ? draggedFieldName(text) : null;
		if (name !== null && typeOptions.fieldNames) onChange(withFieldName(stringValue, name, typeOptions.fieldNames));
		else onChange({ mode: 'expression', value: stringValue ? `${stringValue} ${text}` : text });
	}

	const ROW_KINDS = new Set(['fixedCollection', 'keyValue', 'assignmentCollection', 'conditions']);
	const expressionCapable = $derived(
		(property.kind === 'string' && property.typeOptions?.editor !== 'code') ||
			property.kind === 'number' ||
			property.kind === 'json' ||
			property.kind === 'dateTime' ||
			property.kind === 'options' ||
			property.kind === 'resourceLocator' ||
			property.kind === 'keyValue' ||
			property.kind === 'assignmentCollection' ||
			property.kind === 'conditions' ||
			// Rows that the node reads as a whole too.
			(property.kind === 'fixedCollection' && (property.typeOptions?.jsonValue ?? false))
	);

	/** Every kind this panel knows how to render. */
	const RENDERED = new Set([
		'string', 'number', 'boolean', 'options', 'multiOptions',
		'collection', 'fixedCollection', 'notice', 'json', 'dateTime',
		'keyValue', 'conditions', 'assignmentCollection', 'resourceLocator', 'resourceMapper'
	]);

	const typeOptions = $derived(property.typeOptions ?? {});
	const schemaEditor = $derived(property.kind === 'string' && typeOptions.editor === 'jsonSchema');
	const colorEditor = $derived(property.kind === 'string' && typeOptions.editor === 'color');
	const codeEditor = $derived(property.kind === 'string' && typeOptions.editor === 'code' && !!typeOptions.editorLanguage);

	/**
	 * A unique suffix for this field's controls.
	 *
	 * `property-{key}` was reused by every recursive instance, so two rows of a
	 * fixed collection shared one id and every label pointed at the first of
	 * them.
	 */
	const fieldID = $props.id();

	/**
	 * Kinds that render one element carrying the field's id.
	 *
	 * The others — collections, key/value rows, a mapper — are a group of
	 * controls with no single target, and a `<label for>` pointing at an id
	 * nothing renders is a label that does not label anything.
	 */
	const CONTROL_KINDS: Record<string, true> = {
		string: true,
		number: true,
		boolean: true,
		options: true,
		dateTime: true,
		json: true,
		resourceLocator: true
	};
	// A code editor's surface is a contenteditable, which a <label for> cannot
	// name; it carries the label as its own aria-label instead.
	// Read through a derived: the prop is `node.id` of a node that is a new
	// object after every edit, and an effect reading it directly runs again on
	// each keystroke, which threw away the JSON being typed.
	const ownerID = $derived(ownerKey);
	const labelTarget = $derived(CONTROL_KINDS[property.kind] && !codeEditor && !(schemaEditor && !isExpression(value)) ? `property-${fieldID}` : null);

	/** The one group of a repeatable fixedCollection, when the property is one its rows can show whole. */
	const repeated = $derived(repeatedGroup(property));
	const formed = $derived(formValue(property, value));
	const group = $derived(repeated && rowsShow(property, formed) ? repeated : null);
	const entries = $derived(group ? groupEntries(group, formed) : []);
	// The ids stay in the editor: the rows are stored without them.
	let made = 0;
	let followed: { owner: string; rows: FollowedRow[] } = { owner: '', rows: [] };
	const rowIDs = $derived.by(() => {
		followed = { owner: ownerID, rows: followRows(followed.owner === ownerID ? followed.rows : [], entries, () => ++made) };
		return followed.rows.map((row) => row.id);
	});
	/** The one group of a fixedCollection holding a single set of fields, when the property is one. */
	const fieldsGroup = $derived(editableGroup(property, formed));
	/** The kinds of entry of a repeatable fixedCollection that has several, each a repeatable one of its own. */
	const kinds = $derived(kindsOfEntry(property, value));

	/** A row as its fields show it; what is stored is left as it is until it is edited. */
	function readRow(entry: Record<string, unknown>): Record<string, unknown> {
		return Object.fromEntries(Object.entries(entry).map(([key, stored]) => [key, readMarked(stored)]));
	}

	function commitEntries(next: Record<string, unknown>[]): void {
		if (!group) return;
		onChange(writeGroupEntries(group, formed, next));
	}

	function addGroupEntry(): void {
		if (!group) return;
		commitEntries([...entries, newGroupEntry(group)]);
		void focusNewRow();
	}

	/** The keyboard goes on from the row that took the removed one's place, or from the button that adds one. */
	async function removeGroupEntry(index: number) {
		const list = root?.querySelector<HTMLElement>(':scope > [data-rows]');
		commitEntries(entries.filter((_, position) => position !== index));
		await tick();
		const rows = list?.querySelectorAll<HTMLElement>(':scope > [data-row]');
		(rows?.[index]?.querySelector<HTMLElement>('[data-remove-row]') ?? list?.querySelector<HTMLElement>(':scope > button'))?.focus();
	}

	function updateGroupEntry(index: number, key: string, next: unknown): void {
		commitEntries(entries.map((entry, position) => (position === index ? { ...entry, [key]: next } : entry)));
	}

	/**
	 * Options for a property whose valid values live on the customer's own
	 * service. A fixed list is used as-is; a loader is fetched, and until it
	 * answers the current value is shown so the select never looks empty.
	 */
	let loadState = $state<{ options: { label: string; value: string }[]; reason: string }>({
		options: [],
		reason: ''
	});
	/** Whether the list has answered, so that "none yet" is not said while it is on its way. */
	let listSettled = $state(false);
	/** A resource mapper's columns, and the mapping over them. */
	let schemaState = $state<{ fields: MapperColumn[]; reason: string }>({ fields: [], reason: '' });
	/** Whether the loader has answered yet (with columns, with none, or with a failure). */
	let schemaSettled = $state(false);
	const mapping = $derived(readMapping(property, value));
	// The live columns when they have loaded, the stored copy until then, so
	// the form is not empty on the first render of a saved node.
	const schemaColumns = $derived(schemaState.fields.length > 0 ? schemaState.fields : (mapping.schema ?? []));

	/** What automatic mapping will do with the fields known to come in; null while none are known. */
	const incoming = $derived(
		property.kind === 'resourceMapper' && upstreamFieldPaths.length > 0 && schemaColumns.length > 0
			? incomingColumns(schemaColumns, topLevelNames(upstreamFieldPaths), property.mapper?.matchesLoosely === true)
			: null
	);
	const named = (columns: MapperColumn[]) => columns.map((column) => column.displayName).join(', ');

	/** A resource mapper's columns depend on the parameters it declared, as above. */
	const schemaKey = $derived(property.kind === 'resourceMapper' ? loaderSignature(property.mapper?.schema, siblings, contextKey) : '');

	$effect(() => {
		const key = schemaKey;
		if (key === '' || !loadSchema) return;
		// A new key is a new question (another workflow, another node): the
		// answer given to the last one says nothing about this one's columns.
		schemaSettled = false;
		return loadSoon({
			key: `schema:${key}`,
			load: () => untrack(() => loadSchema(property)),
			apply: (result) => {
				schemaState = result;
				schemaSettled = true;
			},
			fail: (reason) => ({ fields: [], reason }),
			// A workflow's declared inputs change whenever its author edits
			// and activates it, in this same page session; the server answers
			// no-store for that reason, so the column list is not remembered.
			cache: modelDefinable ? undefined : schemaCache
		});
	});

	/** Sets one column, or takes it out of the mapping when it has no value. */
	function setColumn(id: string, next: unknown) {
		const { [id]: _previous, ...rest } = mapping.value;
		onChange(writeMapping({ ...mapping, value: next === undefined ? rest : { ...mapping.value, [id]: next } }, schemaColumns));
	}

	/** What was typed last into a column's box, for columnDraft. */
	let typedColumn = $state<{ owner: string; id: string; text: string }>();
	const shownColumn = (id: string) =>
		columnDraft(typedColumn?.owner === ownerID && typedColumn.id === id ? typedColumn.text : undefined, mapping.value[id]);

	function columnTyping(column: MapperColumn, event: Event & { currentTarget: HTMLInputElement | HTMLTextAreaElement }) {
		const control = event.currentTarget;
		const text = control.value;
		typedColumn = { owner: ownerID, id: column.id, text };
		if (modelDefinable) {
			setColumn(column.id, editColumn(mapping.value[column.id], text, columnControl(column.type)));
			return;
		}
		const next = typeIntoColumn(mapping.value[column.id], text, columnControl(column.type), control.selectionStart ?? text.length);
		setColumn(column.id, next.value);
		if (next.caret !== undefined) void placeCaretIn(control, next.caret);
	}

	/**
	 * Whether the mapper lets the model fill a column. Opt-in, declared by the
	 * node: a table's columns have no business being offered to a model, so a
	 * mapper without the flag renders no switch.
	 */
	const modelDefinable = $derived(property.kind === 'resourceMapper' && property.mapper?.modelDefinable === true);
	/** The inputs are one expression, which no per-column form can show. */
	const mapperIsExpression = $derived(modelDefinable && isWholeExpression(value));
	/**
	 * Keys the stored value carries that the loaded columns do not list — the
	 * extra static inputs a plain-JSON tool kept — so they stay visible and
	 * removable instead of being sent unseen. A workflow that declares no
	 * columns (one that takes anything, one that is inactive or unreadable, or
	 * one named by an expression) lists every key it has: those are exactly the
	 * inputs the form could not otherwise show. Not while a loader is still on
	 * its way, when every key would look undeclared for a moment.
	 */
	const columnsKnown = $derived(!loadSchema || schemaSettled);
	const undeclaredKeys = $derived(
		modelDefinable && (schemaColumns.length > 0 || columnsKnown)
			? Object.keys(mapping.value).filter((key) => !schemaColumns.some((column) => column.id === key))
			: []
	);
	/**
	 * The same for a table: values for a column that was renamed or deleted, or
	 * that the table fills itself. A Data table step fails on them at every run,
	 * and the form showed no trace of them. Only once the live columns are here: the
	 * stored copy is what the table looked like before.
	 */
	const goneKeys = $derived(
		property.kind === 'resourceMapper' && !modelDefinable && mapping.mappingMode === MAPPING_MANUAL && schemaState.fields.length > 0
			? Object.keys(mapping.value).filter((key) => !schemaState.fields.some((column) => column.id.toLowerCase() === key.toLowerCase() && !column.readOnly))
			: []
	);

	function flipSource(column: MapperColumn) {
		onChange(writeMapping(flipColumnSource(mapping, column), schemaColumns));
	}

	function removeUndeclared(key: string) {
		const { [key]: _removed, ...rest } = mapping.value;
		onChange(writeMapping({ ...mapping, value: rest }, schemaColumns));
	}

	/**
	 * Replacing a whole expression with the per-field form deletes the
	 * expression, which is the author's code, so it is asked for first.
	 */
	let confirmingFieldInputs = $state(false);
	let cancelFieldInputsButton = $state<HTMLButtonElement>();
	let fieldInputsTrigger = $state<HTMLButtonElement>();
	// A plain variable, not state: the effect below both reads and writes it.
	let wasConfirmingFieldInputs = false;

	$effect(() => {
		// The trigger is gone once the question is open, which leaves focus on
		// the page and Escape with nothing to act on: take focus into the
		// question, on its safe answer.
		if (confirmingFieldInputs && !wasConfirmingFieldInputs) void tick().then(() => cancelFieldInputsButton?.focus());
		wasConfirmingFieldInputs = confirmingFieldInputs;
	});

	// This field is reused when another node is selected, so a question left
	// open for one node must not greet the next, nor outlive its expression.
	let confirmOwner = '';
	$effect(() => {
		const owner = ownerID;
		const isExpressionNow = mapperIsExpression;
		if (!isExpressionNow || owner !== confirmOwner) confirmingFieldInputs = false;
		confirmOwner = owner;
	});

	function cancelFieldInputs() {
		confirmingFieldInputs = false;
		void tick().then(() => fieldInputsTrigger?.focus());
	}

	function useFieldInputs() {
		confirmingFieldInputs = false;
		onChange(writeMapping({ mappingMode: MAPPING_MANUAL, value: {}, matchingColumns: [] }, schemaColumns));
	}

	// A Data table step finds its rows by its own conditions, and a new row is not looked for.
	const findsRow = $derived(property.mapper?.matchesLoosely !== true && !['insert', 'append', 'create'].includes(String((shownWith ?? siblings)?.operation ?? '')));

	function toggleMatch(id: string, on: boolean): string[] {
		// More than one matching column is allowed: a composite key is a key.
		const without = mapping.matchingColumns.filter((column) => column !== id);
		return on ? [...without, id] : without;
	}

	/** The locator this property currently holds, and the mode it names. */
	const locator = $derived(readLocator(property, value));
	const locatorMode = $derived(currentMode(property, locator));
	/** The locator's value as a reader sees it: JSON for anything structured. */
	const locatorDisplay = $derived(displayValue(locator.value));

	// A locator's loader lives on the mode it is currently in, so the list is
	// fetched — and discarded — when the mode changes, not only when the
	// property does.
	const activeLoader = $derived(locatorMode?.loadOptions ?? property.loadOptions);
	const declaredOptions = $derived(offeredOptions(property.options ?? [], shownWith ?? siblings));
	const selectableOptions = $derived(activeLoader ? loadState.options : declaredOptions);
	/** The choices last offered, to tell the resource being changed from the panel opening. */
	let offered: { owner: string; key: string } | null = null;

	$effect(() => {
		const owner = ownerID;
		const key = declaredOptions.map((option) => option.value).join('\n');
		const moved = offered !== null && offered.owner === owner && offered.key !== key;
		offered = { owner, key };
		if (!moved || property.kind !== 'options' || untrack(() => activeLoader)) return;
		const next = untrack(() => choiceAfterMove(value, declaredOptions));
		if (next !== undefined) untrack(() => onChange(next));
	});

	/**
	 * What a loader's answer depends on: the parameters it declared, and the
	 * credential the call is made with.
	 *
	 * Keying the effect on anything else — the whole node, as it was — means a
	 * keystroke in an unrelated field sends a new request, and for a model list,
	 * one to the customer's own AI provider.
	 */
	const loaderKey = $derived(loaderSignature(activeLoader, siblings, contextKey));
	/** The list this field last showed, to tell a setting it follows being changed from the panel opening. */
	let listed: { owner: string; key: string } | null = null;

	$effect(() => {
		const key = loaderKey;
		const owner = ownerID;
		const loader = untrack(() => activeLoader);
		if (!loader || !loadOptions) return;
		const mode = untrack(() => (property.kind === 'resourceLocator' ? locator.mode : undefined));
		return loadSoon({
			key,
			// The request itself reads the node's parameters to build its body, so
			// the call is untracked: the key above is the whole dependency.
			load: () => untrack(() => loadOptions(property, mode)),
			apply: (result) => {
				loadState = result;
				listSettled = true;
				const moved = listed !== null && listed.owner === owner && listed.key !== key;
				listed = { owner, key };
				if (!moved || property.kind !== 'options' || !loader.dependsOn?.length || loader.credentialType) return;
				const next = untrack(() => choiceAfterMove(value, result.options));
				if (next !== undefined) untrack(() => onChange(next));
			},
			fail: (reason) => ({ options: [], reason }),
			cache: listsOwnRecords(loader) ? undefined : optionsCache,
			keep: (result) => result.options.length > 0
		});
	});

	/**
	 * Asks again as the list is opened, and as the reader comes back to a window
	 * whose list was empty: they went to make what was missing from it.
	 */
	async function refreshList() {
		if (!activeLoader || !loadOptions || (loadState.options.length > 0 && !listsOwnRecords(activeLoader))) return;
		const key = loaderKey;
		try {
			const result = await loadOptions(property, property.kind === 'resourceLocator' ? locator.mode : undefined);
			if (key === loaderKey) loadState = result;
		} catch {
			// The list keeps what it showed: a failure on the way in is the effect's to say.
		}
	}

	/** The data table picker, which can send the reader off to make one. */
	const picksDataTable = $derived(activeLoader?.source === 'internal' && activeLoader.name === 'datastores' && !isEmbedded());
	/** An entry no table's id can be. */
	const NEW_DATA_TABLE = ':new-data-table';

	function pickListed(next: string) {
		// In a tab of its own: this workflow may have changes nobody saved.
		if (next === NEW_DATA_TABLE) window.open('/datastores', '_blank', 'noopener');
		else onChange(writeLocator({ ...locator, value: next, cachedResultName: selectedLabel(next) }));
	}

	const selected = $derived(Array.isArray(value) ? (value as unknown[]).map(String) : []);

	function toggleOption(option: string, on: boolean): void {
		const next = new Set(selected);
		if (on) next.add(option);
		else next.delete(option);
		onChange([...next]);
	}
	const expressionMode = $derived(property.kind !== 'collection' && isExpression(value));
	const template = $derived(expressionTemplate(value));
	/**
	 * The engine's own placeholder syntax, shown as the fallback hint.
	 *
	 * A literal and not a catalog value: it is the shape the evaluator accepts,
	 * the same in every locale, and a catalog value cannot hold `{{ … }}` —
	 * paraglide reads that as a variable reference of its own.
	 */
	const expressionExample = '{{ $json.id }}';
	const templateProblem = $derived(expressionHint(template));
	// The field was fixed text until a typed {{ turned it into an expression:
	// the box that takes its place opens its suggestions as it takes focus.
	let justTurned = $state(false);

	// The live Result line. The template is evaluated by the server against
	// one item of the node's last run; a new keystroke or item cancels the
	// pending request, so the line shows only the latest template's answer.
	let previewIndex = $state(0);
	let previewAnswer = $state<PreviewAnswer | null>(null);
	// The answer on screen is for an older template while a new one is being
	// worked out: it stays, dimmed, instead of flickering to "…" per keystroke.
	let previewPending = $state(false);
	// Not reactive: the run and item the answer on screen belongs to. An
	// answer for another node or item must not stand under the new position.
	let previewShownFor: { source: ExpressionPreviewSource; item: number } | null = null;
	const previewTotal = $derived(expressionMode && typeof preview === 'object' ? preview.items : 0);
	const previewAt = $derived(Math.min(previewIndex, Math.max(0, previewTotal - 1)));
	// Another node, another run: start again at its first item.
	$effect(() => {
		void preview;
		previewIndex = 0;
	});
	$effect(() => {
		const source = expressionMode ? preview : undefined;
		const text = template;
		const item = previewAt;
		if (typeof source !== 'object' || source.items === 0) {
			previewAnswer = null;
			previewPending = false;
			previewShownFor = null;
			return;
		}
		if (!needsEvaluation(text)) {
			previewAnswer = { state: 'value', text };
			previewPending = false;
			previewShownFor = { source, item };
			return;
		}
		if (previewShownFor?.source !== source || previewShownFor.item !== item) previewAnswer = null;
		previewPending = true;
		const scheduler = previewScheduler(source.evaluate, (answer) => {
			previewAnswer = answer;
			previewPending = false;
			previewShownFor = { source, item };
		});
		scheduler.request(text, item);
		return () => scheduler.cancel();
	});
	const stringValue = $derived(shownText(value));
	/** The field's own text when it holds an expression that lacks the mark, in a box that may hold one. */
	const bracesAsText = $derived.by(() => {
		// The names of fields take no expression, and the model is shown a tool's description before there is anything to evaluate.
		if (bracesEvaluated || !expressionCapable || ROW_KINDS.has(property.kind) || typeOptions.password || typeOptions.editor === 'jsonSchema' || typeOptions.fieldNames || property.key === 'toolDescription') return null;
		if (isExpression(value)) return null;
		const text = property.kind === 'json' ? jsonText(value) : property.kind === 'resourceLocator' ? locatorDisplay : value;
		return writtenAsText(text) ? text : null;
	});
	/** What was typed last into the box of a number: `-0` and `1.0` are on their way to other numbers, and drawing the stored one back dropped the sign and the point. */
	let typedNumber = $state<{ owner: string; text: string }>();
	const numberShown = $derived(typeof value === 'number' ? columnDraft(typedNumber?.owner === ownerID ? typedNumber.text : undefined, value) : stringValue);
	// Said while the text is there, not refused: "-" and "1." are on their way
	// to being numbers, and a stored word is what the field holds.
	const numberInvalid = $derived(property.kind === 'number' && typeof value === 'string' && !['', '-', '.', '-.'].includes(value.trim()) && Number.isNaN(Number(value)));
	/** A notice's own text, when the server stored one with the node. */
	const noticeText = $derived(property.kind === 'notice' && typeof value === 'string' ? value.trim() : '');

	// The three views of an options collection: what is set, what can still be
	// added, and what is set but no longer applies.
	const shown = $derived(shownWith ?? siblings);
	const chosenOptions = $derived(property.kind === 'collection' ? setOptions(property, value, shown) : []);
	const addable = $derived(property.kind === 'collection' ? addableOptions(property, value, shown) : []);
	const strandedKeys = $derived(property.kind === 'collection' ? strandedOptions(property, value, shown) : []);
	const unreadableCollection = $derived(property.kind === 'collection' ? unreadable(value) : null);
	// Structured values are pretty-printed rather than String()'d: String on an
	// object is "[object Object]", and the first keystroke wrote that text back.
	function jsonText(input: unknown): string {
		if (typeof input === 'string') return input;
		if (input === undefined || input === null) return '';
		try {
			return JSON.stringify(input, null, 2);
		} catch {
			return String(input);
		}
	}

	// JSON as it is being typed. It is stored on every keystroke, parsed once it
	// parses and as text until then, so that Save has it and leaving the node
	// does not lose it; the draft only keeps the reader's own spacing while the
	// box has focus.
	let jsonDraft = $state<string | null>(null);
	/**
	 * The text whose JSON is the text now stored: `"hello"` is stored as hello,
	 * which on its own is not JSON. It is shown as it was typed for as long as
	 * that is the value, and is not called invalid.
	 */
	let jsonTyped = $state.raw<{ text: string; value: string } | null>(null);
	const jsonOwnText = $derived(jsonTyped !== null && jsonTyped.value === value ? jsonTyped.text : null);
	const jsonShown = $derived(jsonDraft ?? jsonOwnText ?? jsonText(value));
	/**
	 * A collection with a form, holding what the form cannot show. While its
	 * JSON is being typed it stays JSON, though it may already read as a form.
	 */
	const outsideForm = $derived(
		property.kind === 'fixedCollection' && (repeated !== null || singleGroup(property) !== null) && !isExpression(value) && (jsonDraft !== null || (!group && !fieldsGroup))
	);
	const jsonInvalid = $derived((property.kind === 'json' || outsideForm) && jsonDraft === null && !isExpression(value) && !tryParseJson(jsonShown).ok);
	$effect(() => {
		void ownerID;
		jsonDraft = null;
		jsonTyped = null;
	});

	function typeJson(text: string) {
		jsonDraft = text;
		const parsed = tryParseJson(text);
		jsonTyped = parsed.ok && typeof parsed.value === 'string' && parsed.value !== '' ? { text, value: parsed.value } : null;
		onChange(parsed.ok ? parsed.value : text);
	}

	/** Laid out once it is left. Saving from the keyboard lets go and takes focus back at once, which is not leaving. */
	function leaveJson(event: FocusEvent) {
		const box = event.currentTarget;
		queueMicrotask(() => {
			if (document.activeElement !== box) jsonDraft = null;
		});
	}

	// What the parameter is for, in the node's own words. It opens under the
	// label, where it can be read on a phone and by keyboard. A notice is its
	// description already.
	let helpShown = $state(false);
	let root = $state<HTMLElement>();

	/**
	 * Puts the keyboard in the row that was just added, on its first box: adding
	 * one is how a name or a value starts to be typed. `key` names the row where
	 * the list keeps an order of its own (an options collection); the last row
	 * otherwise. Text a new row starts with is selected, to be typed over.
	 */
	async function focusNewRow(key?: string) {
		await tick();
		const rows = [...(root?.querySelectorAll<HTMLElement>('[data-row]') ?? [])].filter((row) => row.closest('[data-field]') === root);
		const row = key === undefined ? rows.at(-1) : rows.find((candidate) => candidate.dataset.row === key);
		const control = [...(row?.querySelectorAll<HTMLElement>('input, textarea, [role="combobox"], [role="switch"], [contenteditable="true"]') ?? [])].find((candidate) => !('modeToggle' in candidate.dataset));
		control?.focus();
		if (control instanceof HTMLInputElement && control.type === 'text') control.select();
	}
	const help = $derived(property.kind === 'notice' ? '' : (property.description ?? '').trim());
	$effect(() => {
		void help;
		helpShown = false;
	});

	/** A reason the server gives is a Go error, which starts small and ends open. */
	function asSentence(reason: string): string {
		const text = reason.trim();
		return text === '' ? '' : text[0].toUpperCase() + text.slice(1) + (/[.!?…]$/.test(text) ? '' : '.');
	}

	/** How many rows a text area shows: what the field asks for, more as its text grows. */
	function boxRows(text: string, least: number): number {
		return Math.min(16, Math.max(least, text.split('\n').length));
	}

	function tryParseJson(text: string): { ok: true; value: unknown } | { ok: false } {
		const trimmed = text.trim();
		if (trimmed === '') return { ok: true, value: '' };
		try {
			return { ok: true, value: JSON.parse(text) };
		} catch {
			return { ok: false };
		}
	}
	const objectValue = $derived(isObject(value) ? value : {});
	// Rows, never a string. The whole list is handed back on every edit, so
	const assignments = $derived(readAssignments(value));

	function updateAssignment(index: number, patch: Partial<Assignment>) {
		const next = assignments.map((row, position) => (position === index ? { ...row, ...patch } : row));
		onChange(writeAssignments(next));
	}

	function retypeAssignment(index: number, type: AssignmentType) {
		const current = assignments[index];
		updateAssignment(index, { type, value: defaultForType(type, current?.value) });
	}

	function removeAssignment(index: number) {
		onChange(writeAssignments(assignments.filter((_, position) => position !== index)));
	}

	function addAssignment() {
		onChange(writeAssignments([...assignments, { id: newAssignmentID(assignments), name: '', type: 'string', value: '' }]));
		void focusNewRow();
	}

	/** What a row's value editor shows: the template text for expressions. */
	function assignmentText(row: Assignment): string {
		if (isExpression(row.value)) return expressionTemplate(row.value);
		if (row.type === 'array' || row.type === 'object') {
			return typeof row.value === 'string' ? row.value : JSON.stringify(row.value ?? (row.type === 'array' ? [] : {}));
		}
		return displayValue(row.value);
	}

	const assignmentTypeLabels: Record<AssignmentType, () => string> = {
		string: m.properties_type_string,
		number: m.properties_type_number,
		boolean: m.properties_type_boolean,
		array: m.properties_type_array,
		object: m.properties_type_object
	};

	function assignmentIsExpression(row: Assignment): boolean {
		return isExpression(row.value);
	}

	/**
	 * A row's expression that does not parse or names a node the workflow does
	 * not have, said the way the field-level hint says it. Rows carry no other
	 * hint: the root and function checks belong to the field, but a syntax
	 * error or a wrong node name in one row of many is the mistake a reader
	 * cannot find without being told which row, and the canvas badge names the
	 * row for both.
	 */
	function assignmentProblem(row: Assignment): string | null {
		const named = isExpression(row.name) ? rowExpressionProblem(row.name.value) : null;
		return named ?? (assignmentIsExpression(row) ? rowExpressionProblem(assignmentText(row)) : null);
	}

	function rowExpressionProblem(text: string): string | null {
		const syntax = expressionSyntaxError(text);
		if (syntax) return syntax;
		if (strayClosingBraces(text)) return m.canvas_expression_stray_braces();
		const missingNode = unknownNodeReference(text, workflowNodeNames);
		return missingNode === null ? null : m.canvas_expression_unknown_node({ name: missingNode });
	}

	/** The same for the two sides of a condition, which said nothing and ran to the wrong branch. */
	function conditionProblem(row: Condition): string | null {
		const sides = VALUELESS_OPERATORS.includes(row.operator.operation) ? [row.leftValue] : [row.leftValue, row.rightValue];
		for (const side of sides) {
			const problem = isExpression(side) ? rowExpressionProblem(expressionTemplate(side)) : null;
			if (problem) return problem;
		}
		return null;
	}

	function toggleAssignmentExpression(index: number) {
		const row = assignments[index];
		const next = assignmentIsExpression(row) ? asFixed(row.value) : asExpression(row.value);
		updateAssignment(index, { value: next });
	}

	function assignmentNameInput(index: number, row: Assignment, event: Event & { currentTarget: HTMLInputElement }) {
		const control = event.currentTarget;
		const next = assignmentNameFromTyping(row.name, control.value, control.selectionStart ?? control.value.length);
		updateAssignment(index, { name: next.name });
		if (next.caret !== undefined) void placeCaretIn(control, next.caret);
	}

	function assignmentInput(index: number, row: Assignment, event: Event & { currentTarget: HTMLInputElement | HTMLTextAreaElement }) {
		const control = event.currentTarget;
		const text = control.value;
		if (isExpression(row.value)) {
			updateAssignment(index, { value: { mode: 'expression', value: text } });
			return;
		}
		// Typing {{ (or a lone = into an empty value) switches the row to an
		// expression, by the same rule as every other text field.
		const turned = expressionFromTyping(assignmentText(row), text, control.selectionStart ?? text.length);
		if (turned) {
			updateAssignment(index, { value: turned.value });
			if (turned.value.value !== text) void placeCaretIn(control, turned.caret);
			return;
		}
		updateAssignment(index, { value: text });
	}

	/** What was typed last into a row's box, for shownKeyValue. */
	let typedKeyValue = $state<{ owner: string; index: number; text: string }>();

	function keyValueText(item: unknown, index: number): string {
		if (isExpression(item)) return expressionTemplate(item);
		return shownKeyValue(typedKeyValue?.owner === ownerID && typedKeyValue.index === index ? typedKeyValue.text : undefined, item);
	}

	/** A row that is left shows what is stored. A box that another takes over from, or that a save lets go of, has the focus back by then. */
	function leaveKeyValue(event: FocusEvent & { currentTarget: HTMLElement }) {
		const row = event.currentTarget;
		setTimeout(() => {
			if (!row.contains(document.activeElement)) typedKeyValue = undefined;
		});
	}

	/** Whether a name on two rows is two values, as two Set-Cookie headers are. */
	const repeatedNames = $derived(property.typeOptions?.repeatedNames === true);
	/** HTTP Request's rows that leave as text, whatever they are stored as. */
	const sentAsText = $derived(property.key === 'headers' || property.key === 'queryParameters');
	const keyValues = $derived(keyValueRows(objectValue, repeatedNames));

	function changeKeyValue(index: number, change: Partial<KeyValueRow>) {
		onChange(keyValueObject(keyValues.map((row, at) => (at === index ? { ...row, ...change } : row))));
	}

	function toggleKeyValueExpression(index: number) {
		const item = keyValues[index].value;
		changeKeyValue(index, { value: isExpression(item) ? asFixed(item) : asExpression(item) });
	}

	function keyValueInput(index: number, item: unknown, event: Event & { currentTarget: HTMLInputElement | HTMLTextAreaElement }) {
		const control = event.currentTarget;
		const text = control.value;
		const before = keyValueText(item, index);
		typedKeyValue = { owner: ownerID, index, text };
		if (isExpression(item)) {
			changeKeyValue(index, { value: { mode: 'expression', value: text } });
			return;
		}
		const turned = expressionFromTyping(before, text, control.selectionStart ?? text.length);
		if (turned) {
			changeKeyValue(index, { value: turned.value });
			if (turned.value.value !== text) void placeCaretIn(control, turned.caret);
			return;
		}
		const parsed = typedValue(text, sentAsText);
		const literal = repeatedNames && (item === null || typeof item !== 'object');
		changeKeyValue(index, { value: literal ? repeatedNameValue(text, parsed) : parsed });
	}

	function renameKey(index: number, nextKey: string) {
		if (!repeatedNames) onChange(renameKeyValue(objectValue, keyValues[index].name, nextKey));
		else if (nextKey.trim()) changeKeyValue(index, { name: nextKey });
		else removeKeyValue(index);
	}

	function removeKeyValue(index: number) {
		onChange(keyValueObject(keyValues.filter((_, at) => at !== index)));
	}

	function addKeyValue() {
		// A suffixed key rather than '': adding twice must yield two rows, and
		// renaming onto an existing key must not silently overwrite it.
		let candidate = `field${Object.keys(objectValue).length + 1}`;
		let suffix = Object.keys(objectValue).length + 1;
		while (Object.prototype.hasOwnProperty.call(objectValue, candidate)) {
			suffix += 1;
			candidate = `field${suffix}`;
		}
		onChange({ ...objectValue, [candidate]: '' });
		void focusNewRow();
	}

	function addCondition() {
		writeFilter({ conditions: [...conditionFilter.conditions, newCondition()] });
		void focusNewRow();
	}

	const conditionFilter = $derived(readFilterValue(value));

	/**
	 * The operator picker's labels, keyed by the wire operation.
	 *
	 * A record rather than a hand-written list of `<option>`s: the type makes
	 * the compiler demand a label for every operation the evaluator knows, so a
	 * new one cannot join `ConditionOperator` and go unnamed here. Which of
	 * them a row lists, and in what order, is its type's (`operationsFor`).
	 */
	const operatorLabels: Record<ConditionOperator, () => string> = {
		equals: m.properties_operator_equals,
		notEquals: m.properties_operator_not_equals,
		contains: m.properties_operator_contains,
		notContains: m.properties_operator_not_contains,
		startsWith: m.properties_operator_starts_with,
		notStartsWith: m.properties_operator_not_starts_with,
		endsWith: m.properties_operator_ends_with,
		notEndsWith: m.properties_operator_not_ends_with,
		regex: m.properties_operator_matches_regex,
		notRegex: m.properties_operator_not_matches_regex,
		empty: m.properties_operator_is_empty,
		notEmpty: m.properties_operator_is_not_empty,
		exists: m.properties_operator_exists,
		notExists: m.properties_operator_not_exists,
		gt: m.properties_operator_larger_than,
		gte: m.properties_operator_larger_or_equal,
		lt: m.properties_operator_smaller_than,
		lte: m.properties_operator_smaller_or_equal,
		true: m.properties_operator_is_true,
		false: m.properties_operator_is_false,
		after: m.properties_operator_after,
		before: m.properties_operator_before,
		afterOrEquals: m.properties_operator_after_or_equal,
		beforeOrEquals: m.properties_operator_before_or_equal,
		lengthEquals: m.properties_operator_length_equals,
		lengthNotEquals: m.properties_operator_length_not_equals,
		lengthGt: m.properties_operator_length_larger_than,
		lengthLt: m.properties_operator_length_smaller_than,
		lengthGte: m.properties_operator_length_larger_or_equal,
		lengthLte: m.properties_operator_length_smaller_or_equal,
		like: m.properties_operator_like,
		ilike: m.properties_operator_ilike
	};
	// A field that runs only some operations (a SQL WHERE) lists those, and its
	// rows pick no value type: the database compares in the column's own.
	const declaredOperations = $derived(property.typeOptions?.operations?.length ? property.typeOptions.operations : null);

	// The lists the styled selects below offer (FEAT-f3hx3a). Each is derived
	// and so worked out only when its select is drawn: a field of another kind
	// never reads it.
	const optionChoices = $derived<OptionSelectOption[]>([
		// A stored value the list does not hold is a choice of its own, shown
		// first, so a saved node, a pending loader or a failed one never reads
		// as the first option and a silent change.
		// With nothing stored, that choice says there is one to make.
		...(!selectableOptions.some((option) => option.value === stringValue)
			? [{ value: stringValue, label: stringValue === '' ? m.properties_choose() : (property.options?.find((option) => option.value === stringValue)?.label ?? stringValue) }]
			: []),
		...selectableOptions.map((option) => ({ value: option.value, label: option.label }))
	]);
	const addChoices = $derived<OptionSelectOption[]>([
		{ value: '', label: m.properties_add_option() },
		...addable.map((field) => ({ value: field.key, label: field.label }))
	]);
	const assignmentTypeChoices = $derived<OptionSelectOption<AssignmentType>[]>(ASSIGNMENT_TYPES.map((type) => ({ value: type, label: assignmentTypeLabels[type]() })));
	const locatorModeChoices = $derived<OptionSelectOption[]>([
		...(property.modes ?? []).map((mode) => ({ value: mode.name, label: mode.label })),
		...(!locatorMode ? [{ value: locator.mode, label: locator.mode || m.properties_unknown_locator_mode() }] : [])
	]);
	const locatorValueChoices = $derived<OptionSelectOption[]>([
		{ value: '', label: (locatorMode?.kind === 'options' ? locatorMode.placeholder : '') || m.properties_choose() },
		...selectableOptions.map((option) => ({ value: option.value, label: option.label })),
		...(picksDataTable ? [{ value: NEW_DATA_TABLE, label: m.datastores_new(), testid: 'new-data-table-option' }] : [])
	]);
	const mappingModeChoices = $derived<OptionSelectOption[]>([
		{ value: 'defineBelow', label: m.properties_map_manually() },
		{ value: 'autoMapInputData', label: m.properties_map_automatically() }
	]);
	const combinatorChoices = $derived<OptionSelectOption<'and' | 'or'>[]>([
		{ value: 'and', label: m.properties_all_and() },
		{ value: 'or', label: m.properties_any_or() }
	]);
	const conditionTypeChoices = $derived<OptionSelectOption<ConditionValueType>[]>([
		{ value: 'string', label: m.properties_type_string() },
		{ value: 'number', label: m.properties_type_number() },
		{ value: 'boolean', label: m.properties_type_boolean() },
		{ value: 'dateTime', label: m.properties_type_datetime() },
		{ value: 'array', label: m.properties_type_array() },
		{ value: 'object', label: m.properties_type_object() }
	]);

	function operatorChoices(type: ConditionValueType, operation: ConditionOperator): OptionSelectOption<ConditionOperator>[] {
		return operationsFor(type, operation, declaredOperations).map((option) => ({ value: option, label: operatorLabels[option]() }));
	}

	function columnChoices(column: MapperColumn): OptionSelectOption[] {
		return [{ value: '', label: m.properties_choose() }, ...(column.options ?? []).map((option) => ({ value: option.value, label: option.label }))];
	}

	function writeFilter(next: { combinator?: 'and' | 'or'; conditions?: Condition[] }) {
		onChange(
			writeFilterValue({
				combinator: next.combinator ?? conditionFilter.combinator,
				conditions: next.conditions ?? conditionFilter.conditions,
				options: conditionFilter.options
			})
		);
	}

	/**
	 * A keystroke in a row's left or right value. The operand is a parameter
	 * like any other, so typing `{{` turns it into an expression by the same
	 * rule as every other text field — stored as the marker the engine
	 * resolves per item, not as text it would compare literally.
	 */
	function conditionOperandInput(index: number, side: ConditionOperand, event: Event & { currentTarget: HTMLInputElement | HTMLTextAreaElement }) {
		const control = event.currentTarget;
		const text = control.value;
		const next = operandFromTyping(conditionFilter.conditions[index]?.[side], text, control.selectionStart ?? text.length);
		writeFilter({ conditions: updateCondition(conditionFilter.conditions, index, { [side]: next.value }) });
		if (next.caret !== undefined) void placeCaretIn(control, next.caret);
	}

	function pickOperand(index: number, side: ConditionOperand, template: string) {
		writeFilter({ conditions: updateCondition(conditionFilter.conditions, index, { [side]: { mode: 'expression', value: template } }) });
	}

	function toggleConditionOperand(index: number, side: ConditionOperand) {
		const row = conditionFilter.conditions[index];
		if (!row) return;
		writeFilter({ conditions: updateCondition(conditionFilter.conditions, index, { [side]: toggleOperand(row[side]) }) });
	}

	/** The label of a chosen option, cached so the picker reads back. */
	function selectedLabel(chosen: string): string {
		return selectableOptions.find((option) => option.value === chosen)?.label ?? '';
	}

	/**
	 * Typing `{{`, or a lone `=` into an empty field, turns a fixed text field
	 * into an expression, the same rule for the field, Set's rows and
	 * key-value rows. The expression is drawn by another element, so the
	 * caret is put back once it is there.
	 */
	function typeFixedText(event: Event & { currentTarget: HTMLInputElement | HTMLTextAreaElement }) {
		const control = event.currentTarget;
		const text = control.value;
		const turned = expressionCapable && !typeOptions.password ? expressionFromTyping(stringValue, text, control.selectionStart ?? text.length) : null;
		if (!turned) {
			onChange(text);
			void keepFocus(control);
			return;
		}
		justTurned = true;
		onChange(turned.value);
		void placeCaret(`property-${fieldID}`, turned.caret);
	}

	/**
	 * Goes on in the box that takes over from the one being typed in: an
	 * expression whose last `{{` is deleted becomes a plain field, a text whose
	 * last line break is deleted a box of one line. With the focus left on the
	 * page, the next keys were the canvas's, and Backspace held down to empty
	 * the field went on to delete the step.
	 */
	async function keepFocus(control: HTMLInputElement | HTMLTextAreaElement) {
		const caret = control.selectionStart ?? control.value.length;
		await tick();
		if (!control.isConnected) await placeCaret(`property-${fieldID}`, caret);
	}

	async function placeCaret(id: string, caret: number) {
		await tick();
		const control = document.getElementById(id);
		control?.focus();
		// A list to choose from has no caret, and a date takes none.
		if (control instanceof HTMLTextAreaElement || (control instanceof HTMLInputElement && control.type === 'text')) control.setSelectionRange(caret, caret);
	}

	async function placeCaretIn(control: HTMLInputElement | HTMLTextAreaElement, caret: number) {
		await tick();
		if (!control.isConnected) return;
		control.focus();
		control.setSelectionRange(caret, caret);
	}

	// What the field held before it was switched to Expression. Switching back
	// without having written one puts it back as it was.
	let beforeFlip: { owner: string; fixed: unknown; template: string } | null = null;

	function toggleExpression() {
		justTurned = false;
		if (expressionMode) {
			if (beforeFlip?.owner === ownerKey && beforeFlip.template === template) onChange(beforeFlip.fixed);
			else if (property.kind === 'resourceLocator') onChange(writeLocator({ mode: (property.modes ?? []).find((mode) => mode.kind === 'string')?.name ?? readLocator(property, undefined).mode, value: template }));
			else onChange(flipMode(property.kind, value));
			return;
		}
		// A locator goes over as what it names, not as the object that names it.
		const next = asExpression(property.kind === 'resourceLocator' ? displayValue(readLocator(property, value).value) : value);
		beforeFlip = { owner: ownerKey, fixed: value, template: next.value };
		onChange(next);
	}

	/**
	 * Best-effort preview of what an expression references. The authoritative
	 * evaluation happens on the server, so this reports shape problems only and
	 * never claims a value. The check itself lives in expression-grammar next
	 * to the served allowlist it reads, so there is exactly one copy. A node
	 * name the workflow does not have is flagged after the shape, because a
	 * template that does not parse has no reference worth naming yet.
	 */
	function expressionHint(text: string): string | null {
		const shape = validateExpressionShape(text);
		if (shape) return shape;
		const missingNode = unknownNodeReference(text, workflowNodeNames);
		return missingNode === null ? null : m.canvas_expression_unknown_node({ name: missingNode });
	}

	function isObject(candidate: unknown): candidate is Record<string, unknown> {
		return candidate !== null && typeof candidate === 'object' && !Array.isArray(candidate);
	}

	function displayValue(input: unknown): string {
		if (input === undefined || input === null) return '';
		return typeof input === 'string' ? input : JSON.stringify(input);
	}
</script>

<svelte:window onfocus={() => {
	if (picksDataTable && listSettled && loadState.options.length === 0) void refreshList();
}} />

<!-- The control for one fixed mapper column, whatever kind of row holds it. A
     column that holds an expression is edited as its template and stays an
     expression; the marker's own JSON in a text box was destroyed by the first
     keystroke. -->
<!-- Fixed or Expression (or Fixed or Model): one switch drawn as two
     segments, the side in force filled. It stays one button, so a click
     anywhere flips it and assistive technology hears a switch and its state. -->
{#snippet modeToggle(on: boolean, label: string, offText: string, onText: string, flip: () => void, tall = false)}
	<button type="button" role="switch" aria-checked={on} aria-label={label} data-mode-toggle class="inline-flex {tall ? 'h-7' : 'h-6'} shrink-0 items-stretch overflow-hidden rounded-md border border-border bg-muted text-2xs leading-none font-medium transition-colors hover:border-(--kf-border-hover)" onclick={flip}>
		<span aria-hidden="true" data-segment="off" class="flex items-center px-2 transition-colors {on ? 'text-muted-foreground' : 'bg-background text-foreground'}">{offText}</span>
		<span aria-hidden="true" data-segment="on" class="flex items-center px-2 transition-colors {on ? 'bg-(--kf-selection-row) text-(--kf-accent-text)' : 'text-muted-foreground'}">{onText}</span>
	</button>
{/snippet}

<!-- One side of a condition row: its text, as a template when it is an
     expression, and the Fixed/Expression switch beside it. A multi-line value
     gets a textarea, never an input that would flatten it. -->
{#snippet conditionOperand(index: number, side: ConditionOperand, operand: unknown, label: string, modeLabel: string, placeholder?: string)}
	<ExpressionText {label} value={operandText(operand)} expression={isExpression(operand)} {placeholder} maxRows={8} class={isExpression(operand) ? 'font-mono' : 'font-sans'} nodeNames={upstreamNodeNames} fieldPaths={upstreamFieldPaths} oninput={(event) => conditionOperandInput(index, side, event)} onpick={(next) => pickOperand(index, side, next)} />
	{@render modeToggle(isExpression(operand), modeLabel, m.properties_mode_fixed(), m.properties_mode_expr(), () => toggleConditionOperand(index, side), true)}
{/snippet}

<!-- An expression that was saved without its mark looks like any other, and is
     compared or sent as it is written. -->
{#snippet bracesNotice(text: unknown, turn: (meant: ExpressionValue) => void)}
	{#if !bracesEvaluated && writtenAsText(text)}
		<div class="flex items-start gap-1 text-2xs leading-4 text-muted-foreground" data-braces-as-text>
			<TriangleAlert aria-hidden="true" class="size-3.5 shrink-0 text-warning" />
			<p>{m.properties_braces_as_text()} <button type="button" class="rounded font-medium text-foreground underline underline-offset-2 focus-visible:outline-2 focus-visible:outline-ring" onclick={() => turn(asMeant(text))}>{m.properties_make_expression()}</button></p>
		</div>
	{/if}
{/snippet}

{#snippet columnInput(column: MapperColumn)}
	{@const stored = mapping.value[column.id]}
	{@const isTemplate = !modelDefinable && isExpression(stored)}
	{#if columnControl(column.type) === 'boolean' && !isTemplate}
		<OptionSelect aria-label={column.displayName} value={String(stored ?? 'false')} options={BOOLEAN_CHOICES} class="w-full text-2xs" onchange={(next) => setColumn(column.id, next === 'true')} />
	{:else if column.options && column.options.length > 0 && !isTemplate}
		<OptionSelect aria-label={column.displayName} value={displayValue(stored)} options={columnChoices(column)} class="w-full text-2xs" onchange={(next) => setColumn(column.id, next === '' && !modelDefinable ? undefined : next)} />
	{:else if modelDefinable}
		<!-- A number column is a text box too, here and below: a number input
		     refuses the braces an expression needs. -->
		<input aria-label={column.displayName} type="text" inputmode={columnControl(column.type) === 'number' ? 'decimal' : undefined} value={shownColumn(column.id)} class="h-7 rounded border border-input bg-background px-1 text-2xs" oninput={(event) => columnTyping(column, event)} />
	{:else}
		{@const problem = isTemplate ? rowExpressionProblem(columnText(stored)) : null}
		{@const problemID = `property-${fieldID}-column-${schemaColumns.indexOf(column)}-problem`}
		<ExpressionText label={column.displayName} describedBy={problem ? problemID : undefined} invalid={problem !== null} value={shownColumn(column.id)} expression={isTemplate} maxRows={8} class={isTemplate ? 'font-mono' : 'font-sans'} nodeNames={upstreamNodeNames} fieldPaths={upstreamFieldPaths} oninput={(event) => columnTyping(column, event)} onpick={(next) => setColumn(column.id, { mode: 'expression', value: next })} />
		{#if problem}<p id={problemID} class="leading-4 text-destructive">{problem}</p>{/if}
		{@render bracesNotice(stored, (meant) => setColumn(column.id, meant))}
	{/if}
{/snippet}

<!-- What a mapper of the model switch shows when its inputs are one expression:
     the notice, and the way out, which deletes the author's expression and so
     is asked first, inline, as the version panel asks before it restores. -->
{#snippet wholeExpressionNotice()}
	<p class="rounded border border-dashed border-input px-2 py-1 text-2xs leading-4 text-muted-foreground">{m.properties_mapper_expression_notice()}</p>
	{#if confirmingFieldInputs}
		<div role="alertdialog" aria-label={m.properties_mapper_use_fields()} tabindex="-1" class="grid gap-2 rounded border border-border bg-muted/40 p-2" onkeydown={(event) => {
			if (event.key === 'Escape') {
				event.stopPropagation();
				cancelFieldInputs();
			}
		}}>
			<p class="text-2xs leading-4 text-muted-foreground">{m.properties_mapper_use_fields_confirm()}</p>
			<div class="flex justify-end gap-2">
				<button type="button" bind:this={cancelFieldInputsButton} class="rounded px-2 py-1 text-2xs text-muted-foreground hover:bg-muted" onclick={cancelFieldInputs}>{m.workflows_cancel()}</button>
				<button type="button" class="rounded bg-primary px-2 py-1 text-2xs font-medium text-primary-foreground transition-opacity hover:opacity-90" onclick={useFieldInputs}>{m.properties_mapper_use_fields_confirm_action()}</button>
			</div>
		</div>
	{:else}
		<button type="button" bind:this={fieldInputsTrigger} class="justify-self-start rounded border border-border px-2 py-1 text-2xs text-muted-foreground transition-colors hover:bg-muted" onclick={() => (confirmingFieldInputs = true)}>{m.properties_mapper_use_fields()}</button>
	{/if}
{/snippet}

<!-- The help button only shows itself to a pointer over the field, to the
     keyboard that reaches it, and where there is no pointer to hover with: a
     panel of twenty fields is not twenty question marks. -->
<div bind:this={root} data-field={property.key} class="group/field grid grid-cols-[minmax(0,1fr)] gap-1" role={labelTarget ? undefined : 'group'} aria-labelledby={labelTarget ? undefined : `property-label-${fieldID}`}>
	<div class="flex justify-between gap-2 {property.kind === 'boolean' && !expressionMode ? 'items-center' : 'items-baseline'}">
		<div class="flex min-w-0 items-baseline gap-1">
			{#if labelTarget}
				<label class="text-xs font-medium leading-tight" for={labelTarget}>{property.label}{#if property.required}<span aria-hidden="true" class="text-destructive"> *</span>{/if}</label>
			{:else}
				<span id={`property-label-${fieldID}`} class="text-xs font-medium leading-tight">{property.label}{#if property.required}<span aria-hidden="true" class="text-destructive"> *</span>{/if}</span>
			{/if}
			{#if help}
				<button
					type="button"
					class="-my-2 -ml-1 grid size-6 shrink-0 place-items-center self-center rounded-full text-muted-foreground opacity-0 transition-opacity group-hover/field:opacity-100 hover:text-foreground focus-visible:opacity-100 focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring aria-expanded:opacity-100 pointer-coarse:opacity-100"
					aria-label={m.properties_help()}
					aria-expanded={helpShown}
					aria-controls={helpShown ? `property-${fieldID}-help` : undefined}
					data-field-help={property.key}
					onclick={() => (helpShown = !helpShown)}
				><CircleHelp aria-hidden="true" class="size-3.5" /></button>
			{/if}
		</div>
		{#if property.kind === 'boolean' && !expressionMode}
			<!-- An on/off setting is one line: its name, and its switch. -->
			<Switch id={`property-${fieldID}`} class="after:-inset-x-2" checked={typeof value === 'string' ? value.trim().toLowerCase() === 'true' : Boolean(value)} onCheckedChange={(checked) => onChange(checked)} />
		{:else if expressionCapable || (expressionMode && property.kind === 'fixedCollection')}
			<!-- At rest a fixed field shows no switch: every field is fixed until
			     it is not. It comes with the pointer or the keyboard, and stays
			     where there is no pointer and while the field is an expression. -->
			<span class="shrink-0 transition-opacity {expressionMode ? '' : 'opacity-0 group-focus-within/field:opacity-100 group-hover/field:opacity-100 pointer-coarse:opacity-100'}">
				{@render modeToggle(expressionMode, m.properties_expression_mode_aria({ label: property.label }), m.properties_mode_fixed(), m.properties_mode_expr(), toggleExpression)}
			</span>
		{/if}
	</div>
	{#if helpShown && help}
		<p id={`property-${fieldID}-help`} class="text-2xs leading-4 whitespace-pre-line text-muted-foreground wrap-anywhere">{help}</p>
	{/if}
	{#if expressionMode}
		<ExpressionText
			id={`property-${fieldID}`}
			label={labelTarget ? undefined : property.label}
			listLabel={property.label}
			value={template}
			expression
			combobox
			rows={Math.max(2, typeOptions.rows ?? 2)}
			class="rounded-md border-(--kf-selection) px-2 font-mono text-xs leading-5"
			describedBy={`property-${fieldID}-hint`}
			nodeNames={upstreamNodeNames}
			fieldPaths={upstreamFieldPaths}
			suggestOnFocus={justTurned}
			oninput={(event) => {
				justTurned = false;
				const next = event.currentTarget.value;
				// Rows have no box that could take over in mid-word, so they stay
				// an expression until the switch says Fixed.
				onChange(next.includes('{{') || ROW_KINDS.has(property.kind) ? { mode: 'expression', value: next } : next);
				void keepFocus(event.currentTarget);
			}}
			onpick={(next) => onChange({ mode: 'expression', value: next })}
		/>
		{#if previewTotal > 0}
			<div class="flex items-start gap-2 rounded-md border border-border bg-muted/40 px-2 py-1" data-testid="expression-result">
				<span class="shrink-0 text-2xs leading-4 text-muted-foreground">{previewTotal > 1 ? m.properties_result_position({ position: `${previewAt + 1}/${previewTotal}` }) : m.properties_result()}</span>
				<output for={`property-${fieldID}`} aria-live="polite" aria-busy={previewPending} data-pending={previewPending || undefined} class="min-w-0 flex-1 font-mono text-2xs leading-4 break-words whitespace-pre-wrap {previewAnswer?.state === 'error' ? 'text-destructive' : ''} {previewPending && previewAnswer ? 'opacity-60' : ''}" title={previewAnswer?.text}>{previewAnswer ? (previewAnswer.state === 'error' ? m.properties_result_error({ reason: previewAnswer.text }) : previewAnswer.text === '' ? m.properties_result_empty() : previewAnswer.text) : '…'}</output>
				{#if previewTotal > 1}
					<button type="button" class="shrink-0 rounded border border-border px-1 text-2xs" disabled={previewAt <= 0} onclick={() => (previewIndex = previewAt - 1)} aria-label={m.properties_previous_item()}>‹</button>
					<button type="button" class="shrink-0 rounded border border-border px-1 text-2xs" disabled={previewAt >= previewTotal - 1} onclick={() => (previewIndex = previewAt + 1)} aria-label={m.properties_next_item()}>›</button>
				{/if}
			</div>
		{:else if expressionMode && preview === 'not-run'}
			<p class="text-2xs leading-4 text-muted-foreground" data-testid="expression-result-unavailable">{m.properties_result_not_run()}</p>
		{/if}
		<p id={`property-${fieldID}-hint`} class="text-2xs leading-4 {templateProblem ? 'text-destructive' : 'text-muted-foreground'}">
			{#if templateProblem}
				{templateProblem}
			{:else}
				{@const [before, after] = m.properties_expression_hint_default({ example: expressionExample }).split(expressionExample)}
				{before}<code class="font-mono whitespace-nowrap">{expressionExample}</code>{after}
			{/if}
		</p>
		{#if mapperIsExpression}
			<!-- Which columns one expression produces is only known when it
			     runs, so there is nothing to switch per column. The expression
			     stays editable above; the way out replaces it with the
			     per-field form, every column left to the model. -->
			{@render wholeExpressionNotice()}
		{/if}
	{:else if property.kind === 'boolean'}
		<!-- Its switch is beside the label, above. -->
{:else if property.kind === 'number'}
	<!-- Raw text while typing, coerced on blur: Number() on every keystroke
	     turns a leading '-' into NaN (cloned to null), clearing the field
	     before a negative value can be finished. -->
	<input id={`property-${fieldID}`} type="text" inputmode="decimal" value={numberShown} aria-invalid={numberInvalid || missing || undefined} aria-describedby={numberInvalid ? `property-${fieldID}-number-error` : undefined} class="h-7 rounded-md border border-input bg-background px-2 text-xs aria-invalid:border-destructive" oninput={(event) => {
		const text = event.currentTarget.value;
		const turned = expressionFromTyping(numberShown, text, event.currentTarget.selectionStart ?? text.length);
		typedNumber = { owner: ownerID, text };
		if (turned) {
			justTurned = true;
			onChange(turned.value);
			void placeCaret(`property-${fieldID}`, turned.caret);
			return;
		}
		if (text === '' || text === '-' || text === '.' || text === '-.') onChange(text);
		else onChange(exactNumber(text));
	}} onblur={(event) => {
		// Typing {{ swapped this input for the expression editor; a blur
		// from the input on its way out must not write over the expression.
		if (isExpression(value)) return;
		typedNumber = undefined;
		const text = event.currentTarget.value.trim();
		if (text === '') onChange(undefined);
		else {
			const numeric = Number(text);
			if (!Number.isNaN(numeric) && typeof value !== 'string') onChange(numeric);
		}
	}} />
	{#if numberInvalid}<p id={`property-${fieldID}-number-error`} role="alert" class="text-2xs leading-4 text-destructive">{m.properties_error_not_a_number()}</p>{/if}
	{:else if property.kind === 'notice'}
		<!-- A notice never sends an onChange: the user never edits it, and one
		     that round-tripped into the document would fail validation on the
		     next save. Some notices are written by the server instead, like the
		     replacement the n8n importer works out for a Python Code node; that
		     text is the notice, and the property's description only says what
		     kind of text goes there. -->
		<p class="rounded-md border border-border bg-muted/40 px-2 py-1 text-2xs leading-4 whitespace-pre-line wrap-anywhere {noticeText ? 'text-foreground' : 'text-muted-foreground'}" data-notice={property.key}>
			{noticeText || property.description || property.label}
		</p>
	{:else if property.kind === 'dateTime'}
		<input id={`property-${fieldID}`} type="datetime-local" value={stringValue} class="h-7 rounded-md border border-input bg-background px-2 text-xs" oninput={(event) => onChange(event.currentTarget.value)} />
	{:else if property.kind === 'json' || outsideForm}
		{#if outsideForm}<p id={`property-${fieldID}-outside`} class="text-2xs leading-4 text-muted-foreground" data-outside-form>{m.properties_not_in_form()}</p>{/if}
		<textarea id={`property-${fieldID}`} aria-label={outsideForm ? m.properties_property_value_aria({ label: property.label }) : undefined} value={jsonShown} spellcheck="false" rows={boxRows(jsonShown, typeOptions.rows || 4)} class="min-h-7 resize-y rounded-md border border-input bg-background px-2 py-1 font-mono text-2xs aria-invalid:border-destructive" aria-invalid={jsonInvalid || missing || undefined} aria-describedby={[outsideForm && `property-${fieldID}-outside`, jsonInvalid && `property-${fieldID}-json-error`].filter(Boolean).join(' ') || undefined} oninput={(event) => typeJson(event.currentTarget.value)} onblur={leaveJson}></textarea>
		{#if jsonInvalid}<p id={`property-${fieldID}-json-error`} role="alert" class="text-2xs leading-4 text-destructive">{m.properties_error_invalid_json()}</p>{/if}
	{:else if property.kind === 'options'}
		<!-- A property whose valid values are declared (or fetched) is a
		     choice, not free text: 40cc8db dropped this branch, so every one
		     of them fell through to the text input below and the customer
		     could type a value the node would refuse. The value is carried
		     even when it is not in the list — a saved node, a loader still
		     pending, or a loader that failed must not render as the first
		     option and read back as a silent change. -->
		<OptionSelect id={`property-${fieldID}`} value={stringValue} options={optionChoices} class="w-full" onopen={() => void refreshList()} onchange={(next) => onChange(next)} />
		{#if loadState.reason}
			<p class="text-2xs leading-4 text-muted-foreground">{asSentence(loadState.reason)}</p>
		{/if}
	{:else if property.kind === 'multiOptions'}
		<div class="grid gap-1">
			<!-- The loaded list when the property declares a loader (the column
			     names of a sheet), its fixed options otherwise. A saved choice
			     the list does not hold is still a row, checked and labelled by its
			     value, as the single select does: it stays visible, and can be
			     unticked, while the loader is pending, has failed, or answers with
			     only a reason. -->
			{#each selected.filter((value) => !selectableOptions.some((option) => option.value === value)) as value (value)}
				<label class="flex min-h-6 items-center gap-2 text-2xs">
					<input type="checkbox" class="size-3.5 accent-primary" checked onchange={(event) => toggleOption(value, event.currentTarget.checked)} />
					<span>{value}</span>
				</label>
			{/each}
			{#each selectableOptions as option (option.value)}
				<label class="flex min-h-6 items-center gap-2 text-2xs">
					<input type="checkbox" class="size-3.5 accent-primary" checked={selected.includes(option.value)} onchange={(event) => toggleOption(option.value, event.currentTarget.checked)} />
					<span>{option.label}</span>
				</label>
			{/each}
			{#if activeLoader && loadState.reason}
				<p class="text-2xs leading-4 text-muted-foreground">{asSentence(loadState.reason)}</p>
			{/if}
		</div>
	{:else if property.kind === 'fixedCollection' && group}
		<!-- A repeatable named group — a Schedule Trigger's rules, an HTTP
		     node's query pairs. Rendered as real controls rather than a JSON
		     textarea, because the whole point of the shape is that the user
		     does not have to know what it serialises to. The one column is
		     named: an automatic one grows to its widest control, and a row
		     of conditions would run off the panel. -->
		<div class="grid grid-cols-1 gap-2" data-rows>
			{#each entries as entry, index (rowIDs[index])}
				{@const read = readRow(entry)}
				{@const filled = { ...shown, ...withDefaults(group.fields ?? [], read) }}
				<div class="grid grid-cols-[minmax(0,1fr)] gap-2 rounded-md border border-border/70 p-2" data-row>
					<div class="flex items-center justify-between">
						<span class="text-2xs font-medium text-muted-foreground">{group.label} {index + 1}</span>
						<button type="button" data-remove-row aria-label={m.properties_remove_group({ group: group.label, index: index + 1 })} class="grid size-6 place-items-center rounded text-muted-foreground transition-colors hover:bg-destructive/10 hover:text-destructive" onclick={() => removeGroupEntry(index)}>
							<X aria-hidden="true" class="size-3.5" />
						</button>
					</div>
					{#each visibleGroupFields(group, read) as field (field.key)}
						<!-- Self-recursion: a nested field is just another
						     property, so it gets the same control the top level
						     would give it, including its own nesting. -->
						<PropertyField
							property={field}
							value={read[field.key] ?? field.default}
							{siblings}
							shownWith={filled}
							{contextKey}
							{ownerKey}
							{bracesEvaluated}
							{upstreamNodeNames}
							{upstreamFieldPaths}
							{workflowNodeNames}
							{preview}
							onChange={(next: unknown) => updateGroupEntry(index, field.key, next)}
							{loadOptions}
						/>
					{/each}
				</div>
			{/each}
			<button type="button" class="inline-flex h-6 items-center gap-1 justify-self-start rounded border border-border px-1 text-2xs transition-colors hover:bg-muted" onclick={addGroupEntry}>
				<Plus aria-hidden="true" class="size-3.5" />{typeOptions.multipleValueButtonText || m.properties_add_group({ group: group.label })}
			</button>
		</div>
	{:else if property.kind === 'fixedCollection' && fieldsGroup}
		<!-- One set of named fields: the repeatable group's fields, without the
		     rows. -->
		{@const stored = readRow(groupFields(fieldsGroup, formed))}
		<div class="grid grid-cols-[minmax(0,1fr)] gap-2">
			{#each visibleGroupFields(fieldsGroup, stored) as field (field.key)}
				<PropertyField
					property={field}
					value={stored[field.key] ?? field.default}
					{siblings}
					shownWith={{ ...shown, ...withDefaults(fieldsGroup.fields ?? [], stored) }}
					{contextKey}
					{ownerKey}
					{bracesEvaluated}
					{upstreamNodeNames}
					{upstreamFieldPaths}
					{workflowNodeNames}
					{preview}
					onChange={(next: unknown) => onChange(writeGroupField(fieldsGroup, formed, field.key, next))}
					{loadOptions}
				/>
			{/each}
		</div>
	{:else if property.kind === 'collection'}
		<!-- Added one at a time, the way n8n presents the same control. A flat
		     panel of every option would read as a form to fill in, when what
		     the document means is "the ones named here, and the server's own
		     default for everything else". -->
		<div class="grid gap-2">
			{#if unreadableCollection}
				<!-- Named rather than silently replaced: this is a node
				     somebody configured, and showing it as empty would look
				     like the settings had been lost — which, on the next save,
				     they would have been. -->
				<div class="grid gap-1 rounded-md border border-destructive/40 bg-destructive/5 p-1">
					<p class="text-2xs leading-4 text-destructive">{isExpression(value) ? m.properties_collection_expression() : m.properties_collection_unreadable()}</p>
					<code class="overflow-x-auto rounded border border-input bg-background px-1 py-1 font-mono text-2xs text-muted-foreground">{unreadableCollection}</code>
					<button type="button" class="inline-flex h-6 items-center gap-1 justify-self-start rounded border border-border px-1 text-2xs transition-colors hover:bg-muted" onclick={() => onChange({})}>
						<X aria-hidden="true" class="size-3.5" />{m.workflows_clear()}
					</button>
				</div>
			{/if}
			{#each chosenOptions as field (field.key)}
				<div class="grid grid-cols-[minmax(0,1fr)_auto] items-start gap-1 rounded-md border border-border/70 p-2 pr-1" data-row={field.key}>
					<PropertyField
						property={field}
						value={collectionValue(value)[field.key]}
						siblings={{ ...siblings, ...collectionValue(value) }}
						shownWith={{ ...shown, ...collectionValue(value) }}
						{contextKey}
						{ownerKey}
						{bracesEvaluated}
						{upstreamNodeNames}
						{upstreamFieldPaths}
						{workflowNodeNames}
						{preview}
						onChange={(next: unknown) => onChange(setOption(value, field.key, next))}
						{loadOptions}
					/>
					<button type="button" aria-label={m.properties_remove_property({ label: field.label })} class="grid size-7 place-items-center rounded text-muted-foreground transition-colors hover:bg-destructive/10 hover:text-destructive" onclick={() => onChange(removeOption(value, field.key))}>
						<X aria-hidden="true" class="size-3.5" />
					</button>
				</div>
			{/each}
			{#each strandedKeys as key (key)}
				{@const label = property.fields?.find((field) => field.key === key)?.label ?? key}
				<!-- Kept in the document, because switching the operation back
				     must find it, and named here because a node behaving in a
				     way nothing on screen explains is worse than a crowded
				     panel. -->
				<div class="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-1 rounded-md border border-dashed border-input px-1 py-1">
					<span class="text-2xs leading-4 text-muted-foreground">
						{m.properties_stranded_option({ key: label })}
					</span>
					<button type="button" aria-label={m.properties_remove_property({ label })} class="grid size-6 place-items-center rounded text-muted-foreground transition-colors hover:bg-destructive/10 hover:text-destructive" onclick={() => onChange(removeOption(value, key))}>
						<X aria-hidden="true" class="size-3.5" />
					</button>
				</div>
			{/each}
			{#if addable.length > 0}
				<!-- Every row is an action: a pick adds that option, and the
				     select, which is controlled, goes on reading "Add option". -->
				<OptionSelect
					aria-label={m.properties_add_property({ label: property.label })}
					value=""
					options={addChoices}
					controlled
					class="justify-self-start"
					onchange={(key) => {
						const field = addable.find((candidate) => candidate.key === key);
						if (!field) return;
						onChange(addOption(value, field));
						// The list hands focus back to its trigger as it closes, so
						// this waits for that.
						setTimeout(() => void focusNewRow(field.key), 60);
					}}
				/>
			{:else if chosenOptions.length === 0 && strandedKeys.length === 0}
				<p class="text-2xs leading-4 text-muted-foreground">{m.properties_no_applicable_options()}</p>
			{/if}
		</div>
	{:else if property.kind === 'fixedCollection' && kinds}
		<!-- Each kind has its own rows and its own button to add one. -->
		<div class="grid grid-cols-[minmax(0,1fr)] gap-3">
			{#each kinds as kind (kind.property.groups?.[0]?.key)}
				<PropertyField
					property={kind.property}
					value={kind.value}
					{siblings}
					{shownWith}
					{contextKey}
					{ownerKey}
					{bracesEvaluated}
					{upstreamNodeNames}
					{upstreamFieldPaths}
					{workflowNodeNames}
					{preview}
					onChange={(next: unknown) => onChange(writeKindOfEntry(property, value, kind, next))}
					{loadOptions}
				/>
			{/each}
		</div>
	{:else if property.kind === 'fixedCollection'}
		<!-- A collection that holds what rows would leave out, and a single
		     group whose fields are one expression or no object: shown as what is configured without pretending to
		     edit a shape there is no control for. -->
		<div class="grid gap-1 rounded-md border border-dashed border-input p-1 text-2xs text-muted-foreground">
			<span>{m.properties_nested_fields({ count: (property.fields ?? []).length || (property.groups ?? []).length })}</span>
			<textarea aria-label={m.properties_property_value_aria({ label: property.label })} value={jsonText(value)} spellcheck="false" rows={boxRows(jsonText(value), 3)} class="min-h-7 resize-y rounded border border-input bg-background px-1 py-1 font-mono text-2xs" onblur={(event) => {
				const parsed = tryParseJson(event.currentTarget.value);
				if (parsed.ok) onChange(parsed.value);
			}}></textarea>
		</div>
	{:else if property.kind === 'keyValue'}
		<div class="grid gap-2">
			<!-- Keyed by the name and its place among its likes: a row renamed onto
			     another moves up beside it, and by position the caret would stay
			     behind in whatever row took its place. -->
			{#each keyValues as { name: key, value: item }, index (`${key}#${keyValues.slice(0, index).filter((row) => row.name === key).length}`)}
				<div class="grid grid-cols-[minmax(0,1fr)] gap-1 rounded border border-border/70 p-1" data-row onfocusout={leaveKeyValue}>
					<div class="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-1">
						<input aria-label={m.properties_field_name_aria({ label: property.label })} value={key} class="h-7 min-w-0 rounded border border-input bg-background px-1 font-sans text-2xs" onchange={(event) => renameKey(index, event.currentTarget.value)} />
						{@render modeToggle(isExpression(item), m.properties_key_expression_mode_aria({ label: property.label, key }), m.properties_mode_fixed(), m.properties_mode_expr(), () => toggleKeyValueExpression(index), true)}
					</div>
					<div class="grid grid-cols-[minmax(0,1fr)_auto] gap-1">
						<ExpressionText label={m.properties_field_value_aria({ label: property.label })} value={keyValueText(item, index)} expression={isExpression(item)} maxRows={8} class={isExpression(item) || (item !== null && typeof item === 'object') ? 'font-mono' : 'font-sans'} nodeNames={upstreamNodeNames} fieldPaths={upstreamFieldPaths} oninput={(event) => keyValueInput(index, item, event)} onpick={(next) => changeKeyValue(index, { value: { mode: 'expression', value: next } })} />
						<button type="button" aria-label={m.properties_remove_property({ label: key || m.properties_assignment_fallback() })} class="grid size-7 place-items-center rounded text-muted-foreground transition-colors hover:bg-destructive/10 hover:text-destructive" onclick={() => removeKeyValue(index)}>
							<X aria-hidden="true" class="size-3.5" />
						</button>
					</div>
					{@render bracesNotice(item, (meant) => changeKeyValue(index, { value: meant }))}
				</div>
			{/each}
			<button type="button" class="inline-flex h-6 items-center gap-1 justify-self-start rounded border border-border px-1 text-2xs transition-colors hover:bg-muted" onclick={addKeyValue}>
				<Plus aria-hidden="true" class="size-3.5" />{m.properties_add_field()}
			</button>
		</div>
	{:else if property.kind === 'assignmentCollection'}
		<div class="grid gap-2">
			{#each assignments as row, index (row.id)}
				{@const rowProblem = assignmentProblem(row)}
				{@const problemID = `property-${fieldID}-row-${index}-problem`}
				<div class="grid grid-cols-[minmax(0,1fr)] gap-1 rounded border border-border/70 p-1" data-row>
					<!-- Name and type on one line, the value with its Fixed/Expression
					     switch on the next: the switch belongs to the value it changes,
					     and the type reads in full. -->
					<div class="grid grid-cols-[minmax(0,1fr)_6.5rem] items-center gap-1">
						<input aria-label={m.properties_field_name_aria({ label: property.label })} value={assignmentName(row)} placeholder={m.properties_field_name_placeholder()} class={`h-7 min-w-0 rounded border border-input bg-background px-1 text-2xs ${isExpression(row.name) ? 'font-mono' : 'font-sans'}`} oninput={(event) => assignmentNameInput(index, row, event)} />
						<OptionSelect aria-label={`${property.label} field type`} value={row.type} options={assignmentTypeChoices} class="w-full text-2xs" onchange={(next) => retypeAssignment(index, next)} />
					</div>
					<div class="grid grid-cols-[minmax(0,1fr)_auto_auto] items-center gap-1">
						<span class="sr-only">{m.properties_value_label()}</span>
						{#if row.type === 'boolean' && !assignmentIsExpression(row)}
							<OptionSelect aria-label={m.properties_field_value_aria({ label: property.label })} value={row.value === true ? 'true' : 'false'} options={BOOLEAN_CHOICES} class="w-full text-2xs" onchange={(next) => updateAssignment(index, { value: next === 'true' })} />
						{:else}
							<!-- Same rule as top-level strings: a multi-line row value
							     gets a textarea, never an input that would flatten it. -->
							<ExpressionText label={m.properties_field_value_aria({ label: property.label })} describedBy={rowProblem ? problemID : undefined} invalid={rowProblem !== null} value={assignmentText(row)} expression={assignmentIsExpression(row)} maxRows={8} class={assignmentIsExpression(row) || row.type === 'array' || row.type === 'object' ? 'font-mono' : 'font-sans'} nodeNames={upstreamNodeNames} fieldPaths={upstreamFieldPaths} oninput={(event) => assignmentInput(index, row, event)} onpick={(next) => updateAssignment(index, { value: { mode: 'expression', value: next } })} />
						{/if}
						{@render modeToggle(assignmentIsExpression(row), m.properties_key_expression_mode_aria({ label: property.label, key: assignmentName(row) || m.properties_field_fallback() }), m.properties_mode_fixed(), m.properties_mode_expr(), () => toggleAssignmentExpression(index), true)}
						<button type="button" aria-label={m.properties_remove_property({ label: assignmentName(row) || m.properties_field_fallback() })} class="grid size-7 place-items-center rounded text-muted-foreground transition-colors hover:bg-destructive/10 hover:text-destructive" onclick={() => removeAssignment(index)}>
							<X aria-hidden="true" class="size-3.5" />
						</button>
					</div>
					{#if rowProblem}
						<p id={problemID} class="text-2xs leading-4 text-destructive" data-assignment-problem>{rowProblem}</p>
					{/if}
					{@render bracesNotice(row.value, (meant) => updateAssignment(index, { value: meant }))}
				</div>
			{/each}
			<button type="button" class="inline-flex h-6 items-center gap-1 justify-self-start rounded border border-border px-1 text-2xs transition-colors hover:bg-muted" onclick={addAssignment}>
				<Plus aria-hidden="true" class="size-3.5" />{m.properties_add_field()}
			</button>
		</div>
	{:else if property.kind === 'resourceLocator'}
		<!-- A narrow mode select beside the mode's own control, which is the
		     shape n8n uses: the mode is a property of the value, so it sits with
		     it rather than above it as a separate field. -->
		<div class="grid gap-1">
			<div class="flex items-start gap-1">
				<OptionSelect aria-label={m.properties_locator_mode_aria({ label: property.label })} value={locator.mode} options={locatorModeChoices} class="w-28 shrink-0 text-2xs" onchange={(next) => onChange(writeLocator(switchMode(property, locator, next)))} />
				{#if !locatorMode}
					<!-- A mode this build does not know. Read-only and named,
					     rather than an empty control that reads as "this field
					     has no value". -->
					<p class="min-w-0 flex-1 rounded-md border border-dashed border-destructive/40 px-2 py-1 text-2xs leading-4 text-destructive">
						{locatorDisplay ? m.properties_unknown_mode({ mode: locator.mode, value: locatorDisplay }) : m.properties_unknown_mode_empty({ mode: locator.mode })}
					</p>
				{:else if locatorMode.kind === 'options'}
					<OptionSelect id={`property-${fieldID}`} value={displayValue(locator.value)} options={locatorValueChoices} class="flex-1" controlled={picksDataTable} onopen={() => void refreshList()} onchange={pickListed} />
				{:else}
					<input id={`property-${fieldID}`} value={displayValue(locator.value)} placeholder={locatorMode.placeholder ?? ''} class="h-7 min-w-0 flex-1 rounded-md border border-input bg-background px-2 text-xs" oninput={(event) => onChange(writeLocator({ ...locator, value: event.currentTarget.value }))} />
				{/if}
			</div>
			{#if locatorMode?.hint}
				<p class="text-2xs leading-4 text-muted-foreground">{locatorMode.hint}</p>
			{/if}
			{#if loadState.reason && locatorMode?.kind === 'options'}
				<p class="text-2xs leading-4 text-muted-foreground">{asSentence(loadState.reason)}</p>
			{:else if picksDataTable && listSettled && loadState.options.length === 0}
				<p class="text-2xs leading-4 text-muted-foreground" data-testid="no-data-tables">
					{m.properties_no_data_tables()}
					<a href="/datastores" target="_blank" rel="noopener" class="underline underline-offset-2 hover:text-foreground">{m.datastores_new()}</a>
				</p>
			{/if}
		</div>
	{:else if property.kind === 'resourceMapper'}
		<div class="grid gap-2">
			{#if mapperIsExpression}
				<!-- The mapper's own value is the expression (the bare expression
				     takes the textarea above). Shown, not editable here: this shape
				     arrives from an import or the API, and the way out is the same. -->
				<code class="block break-words rounded border border-border bg-muted/40 px-2 py-1 font-mono text-2xs">{wholeExpressionTemplate(value)}</code>
				{@render wholeExpressionNotice()}
			{:else}
			{#if property.mapper?.supportsAutoMap}
				<label class="grid gap-1 text-2xs">
					<span class="text-muted-foreground">{m.properties_mapping_column_mode()}</span>
					<OptionSelect aria-label={m.properties_mapping_mode_aria({ label: property.label })} value={mapping.mappingMode} options={mappingModeChoices} class="w-full text-2xs" onchange={(next) => onChange(writeMapping({ ...mapping, mappingMode: next }, schemaColumns))} />
				</label>
			{/if}
			{#if matchableColumns(schemaColumns).length > 0}
				<div class="grid gap-1 text-2xs">
					<span class="text-muted-foreground">{m.properties_columns_to_match()}</span>
					<div class="grid gap-1 rounded border border-input p-1">
						{#each matchableColumns(schemaColumns) as column (column.id)}
							<label class="flex items-center gap-2">
								<input type="checkbox" class="size-3.5 accent-primary" checked={mapping.matchingColumns.includes(column.id)} onchange={(event) => onChange(writeMapping({ ...mapping, matchingColumns: toggleMatch(column.id, event.currentTarget.checked) }, schemaColumns))} />
								<span>{column.displayName}{column.required ? ' *' : ''}</span>
							</label>
						{/each}
					</div>
				</div>
			{/if}
			{#if mapping.mappingMode === 'autoMapInputData'}
				<!-- A read-only summary of what will be sent, rather than a form
				     nobody fills in. The write is the intersection of the item's
				     keys and these columns, so an absent column is omitted and
				     never sent as an explicit null. -->
				<p class="rounded border border-dashed border-input px-2 py-1 text-2xs leading-4 text-muted-foreground">
					{#if schemaColumns.length === 0}
						{asSentence(schemaState.reason) || m.properties_columns_not_loaded()}
					{:else if incoming && incoming.filled.length + incoming.empty.length > 0}
						{#if incoming.filled.length > 0}<span class="block" data-testid="automap-filled">{m.properties_automap_filled({ columns: named(incoming.filled) })}</span>{/if}
						{#if incoming.filled.length === 0}
							<span class="block text-destructive" data-testid="automap-nothing">{m.properties_automap_nothing({ columns: named(incoming.empty) })}</span>
						{:else if incoming.empty.length > 0}
							<span class="block" data-testid="automap-empty">{m.properties_automap_empty({ columns: named(incoming.empty) })}</span>
						{/if}
					{:else}
						{@const matched = writableColumns(schemaColumns, mapping, findsRow).map((column) => column.displayName).join(', ')}
						{matched ? m.properties_automap_summary({ columns: matched }) : m.properties_automap_summary_none()}
					{/if}
				</p>
			{:else if schemaColumns.length === 0}
				<p class="rounded border border-dashed border-input px-2 py-1 text-2xs leading-4 text-muted-foreground">
					{asSentence(schemaState.reason) || m.properties_columns_not_loaded()}
				</p>
			{:else}
				{#each writableColumns(schemaColumns, mapping, findsRow) as column (column.id)}
					{#if modelDefinable}
						{@const modelFills = isModelDefined(mapping, column.id)}
						<!-- A div, not a label: a label wrapping both the switch and
						     the input would make a click on the column's name flip
						     the switch. The inputs carry their own aria-label. -->
						<div class="grid gap-1 text-2xs">
							<div class="flex items-baseline justify-between gap-2">
								<span class="text-muted-foreground">{column.displayName}{column.required ? ' *' : ''}</span>
								{@render modeToggle(modelFills, m.properties_column_model_aria({ column: column.displayName }), m.properties_mode_fixed(), m.properties_mode_model(), () => flipSource(column))}
							</div>
							{#if modelFills}
								<p class="rounded border border-dashed border-input px-2 py-1 leading-4 text-muted-foreground">{m.properties_column_model_hint()}</p>
							{:else}
								{@render columnInput(column)}
							{/if}
							{#if !knownColumnType(column.type)}
								<span class="text-destructive">{m.properties_unknown_column_type({ type: column.type ?? '' })}</span>
							{/if}
						</div>
					{:else}
						<!-- A div for the reason above: the switch is inside. -->
						<div class="grid gap-1 text-2xs">
							<div class="flex items-baseline justify-between gap-2">
								<span class="text-muted-foreground">{column.displayName}{column.required ? ' *' : ''}</span>
								{@render modeToggle(isExpression(mapping.value[column.id]), m.properties_expression_mode_aria({ label: column.displayName }), m.properties_mode_fixed(), m.properties_mode_expr(), () => setColumn(column.id, flipColumnExpression(mapping.value[column.id], columnControl(column.type))))}
							</div>
							{@render columnInput(column)}
							{#if !knownColumnType(column.type)}
								<!-- Named rather than dropped: a column missing from
								     the form reads as "this table has no such
								     column", which is a worse lie. -->
								<span class="text-destructive">{m.properties_unknown_column_type({ type: column.type ?? '' })}</span>
							{/if}
						</div>
					{/if}
				{/each}
			{/if}
			{#if undeclaredKeys.length + goneKeys.length > 0}
				<!-- After the columns, and also when there are none: a workflow
				     that declares nothing is where the static inputs a plain-JSON
				     tool kept would otherwise be sent unseen. -->
				<div class="grid gap-1 text-2xs">
					<p class={goneKeys.length > 0 ? 'text-destructive' : 'text-muted-foreground'}>{goneKeys.length > 0 ? m.properties_mapper_gone() : m.properties_mapper_undeclared()}</p>
					<div class="flex flex-wrap gap-1">
						{#each [...undeclaredKeys, ...goneKeys] as key (key)}
							<span class="inline-flex items-center gap-1 rounded border border-border px-1 py-0 font-mono text-muted-foreground">
								{key}
								<button type="button" aria-label={m.properties_remove_property({ label: key })} class="grid size-6 place-items-center rounded transition-colors hover:bg-muted" onclick={() => removeUndeclared(key)}><X class="size-3.5" aria-hidden="true" /></button>
							</span>
						{/each}
					</div>
				</div>
			{/if}
			{/if}
		</div>
	{:else if property.kind === 'conditions'}
		<div class="grid grid-cols-1 gap-2">
			<div class="flex items-center gap-2">
				<span class="text-2xs text-muted-foreground">{m.properties_conditions_match()}</span>
				<OptionSelect aria-label={m.properties_combinator_aria({ label: property.label })} value={conditionFilter.combinator} options={combinatorChoices} class="text-2xs" onchange={(next) => writeFilter({ combinator: next === 'or' ? 'or' : 'and' })} />
			</div>
			{#each conditionFilter.conditions as row, index (index)}
				{@const rowProblem = conditionProblem(row)}
				<div class="grid grid-cols-[minmax(0,1fr)] gap-1 rounded border border-border/70 p-1" data-row>
					<div class="flex items-center">
						<span class="min-w-0 flex-1 truncate text-2xs font-medium text-muted-foreground">{m.properties_condition_heading({ index: index + 1 })}</span>
						<!-- Order is meaningful: the rules read top to bottom. -->
						<button type="button" aria-label={m.properties_move_condition_up({ index: index + 1 })} disabled={index === 0} class="grid size-6 place-items-center rounded text-muted-foreground transition-colors hover:bg-muted disabled:opacity-40" onclick={() => writeFilter({ conditions: moveCondition(conditionFilter.conditions, index, -1) })}>
							<ChevronUp aria-hidden="true" class="size-3.5" />
						</button>
						<button type="button" aria-label={m.properties_move_condition_down({ index: index + 1 })} disabled={index === conditionFilter.conditions.length - 1} class="grid size-6 place-items-center rounded text-muted-foreground transition-colors hover:bg-muted disabled:opacity-40" onclick={() => writeFilter({ conditions: moveCondition(conditionFilter.conditions, index, 1) })}>
							<ChevronDown aria-hidden="true" class="size-3.5" />
						</button>
						<button type="button" aria-label={m.properties_remove_condition({ index: index + 1 })} class="grid size-6 place-items-center rounded text-muted-foreground transition-colors hover:bg-destructive/10 hover:text-destructive" onclick={() => writeFilter({ conditions: removeCondition(conditionFilter.conditions, index) })}>
							<X aria-hidden="true" class="size-3.5" />
						</button>
					</div>
					<div class="flex items-start gap-1">
						{@render conditionOperand(index, 'leftValue', row.leftValue, m.properties_condition_left_aria({ label: property.label, index: index + 1 }), m.properties_condition_left_mode_aria({ label: property.label, index: index + 1 }), '{{ $json.field }}')}
					</div>
					{@render bracesNotice(row.leftValue, (meant) => pickOperand(index, 'leftValue', meant.value))}
					<div class={declaredOperations ? 'grid gap-1' : 'grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)] gap-1'}>
						{#if !declaredOperations}
							<OptionSelect aria-label={m.properties_condition_type_aria({ label: property.label, index: index + 1 })} value={row.operator.type} options={conditionTypeChoices} class="w-full text-2xs" onchange={(next) => writeFilter({ conditions: updateCondition(conditionFilter.conditions, index, { operator: operatorForType(next, row.operator.operation) }) })} />
						{/if}
						<OptionSelect aria-label={m.properties_condition_operator_aria({ label: property.label, index: index + 1 })} value={row.operator.operation} options={operatorChoices(row.operator.type, row.operator.operation)} class="w-full text-2xs" onchange={(operation) => writeFilter({ conditions: updateCondition(conditionFilter.conditions, index, { operator: { type: row.operator.type, operation } }) })} />
					</div>
					{#if !VALUELESS_OPERATORS.includes(row.operator.operation)}
						<div class="flex items-start gap-1">
							{@render conditionOperand(index, 'rightValue', row.rightValue, m.properties_condition_right_aria({ label: property.label, index: index + 1 }), m.properties_condition_right_mode_aria({ label: property.label, index: index + 1 }))}
						</div>
						{@render bracesNotice(row.rightValue, (meant) => pickOperand(index, 'rightValue', meant.value))}
					{/if}
					{#if rowProblem}
						<p class="text-2xs leading-4 text-destructive" data-condition-problem>{rowProblem}</p>
					{:else if row.leftValue === ''}
						<!-- It runs all the same: nothing equals nothing, so everything passes. -->
						<p class="text-2xs leading-4 text-warning" data-condition-blank>{m.properties_condition_blank({ example: '{{ $json.status }}' })}</p>
					{/if}
				</div>
			{/each}
			<button type="button" class="inline-flex h-6 items-center gap-1 justify-self-start rounded border border-border px-1 text-2xs transition-colors hover:bg-muted" onclick={addCondition}>
				<Plus aria-hidden="true" class="size-3.5" />{m.properties_add_condition()}
			</button>
		</div>
{:else if schemaEditor}
	<!-- An item list's schema is of one item, which can be plain text; any
	     other answer is an object unless its schema already says otherwise. -->
	{#key `${ownerKey}\u0000${property.key}`}
		<SchemaEditor {value} label={property.label} anyRoot={shown.schemaType === 'itemList'} {onChange} />
	{/key}
{:else if colorEditor}
	<div class="flex items-center gap-1">
		<!-- A picker always shows a colour, black while there is none: the
		     text beside it says which it is. -->
		<input type="color" aria-label={m.properties_color_picker_aria({ label: property.label })} value={pickerColor(value) ?? ''} class="h-7 w-9 shrink-0 cursor-pointer rounded-md border border-input bg-background p-1" oninput={(event) => onChange(event.currentTarget.value)} />
		<input id={`property-${fieldID}`} value={typeof value === 'number' ? (pickerColor(value) ?? stringValue) : stringValue} spellcheck="false" class="h-7 min-w-0 flex-1 rounded-md border border-input bg-background px-2 text-xs" ondrop={dropMapping} oninput={typeFixedText} />
	</div>
{:else if codeEditor && typeOptions.editorLanguage}
	{#key `${ownerKey}\u0000${property.key}`}
		<CodeEditor value={stringValue} language={typeOptions.editorLanguage} label={property.label} rows={typeOptions.rows ?? 12} nodeNames={upstreamNodeNames} onChange={(text) => onChange(text)} />
	{/key}
{:else if RENDERED.has(property.kind) && needsMultiline(value, typeOptions.rows)}
	<!-- Multi-line is a different element, not an attribute: rows has no
	     meaning on an input, and an input strips the newlines of a value
	     that arrived multi-line. -->
	<textarea id={`property-${fieldID}`} value={stringValue} rows={boxRows(stringValue, typeOptions.rows ?? 3)} aria-invalid={missing || undefined} aria-describedby={missing ? `property-${fieldID}-required` : undefined} class="min-h-7 resize-y rounded-md border border-input bg-background px-2 py-1 text-xs aria-invalid:border-destructive" ondrop={dropMapping} oninput={typeFixedText}></textarea>
	{:else if RENDERED.has(property.kind)}
		<input id={`property-${fieldID}`} value={stringValue} type={typeOptions.password ? 'password' : 'text'} aria-invalid={missing || undefined} aria-describedby={missing ? `property-${fieldID}-required` : undefined} class="h-7 rounded-md border border-input bg-background px-2 text-xs aria-invalid:border-destructive" ondrop={dropMapping} oninput={typeFixedText} />
	{:else}
		<!-- A kind this build does not know. Degrading to a named read-only JSON
		     view is what stops a newer pack's field rendering as nothing at all,
		     which reads as "this node has no such setting" rather than "this
		     editor is older than this node". -->
		<div class="grid gap-1 rounded-md border border-dashed border-destructive/40 p-1">
			<p class="text-2xs leading-4 text-destructive">
				{m.properties_unknown_field_type({ kind: property.kind })}
			</p>
			<pre class="overflow-x-auto rounded bg-muted/40 px-1 py-1 font-mono text-2xs">{stringValue}</pre>
		</div>
	{/if}
	{@render bracesNotice(bracesAsText, onChange)}
	{#if missing}
		<p id={`property-${fieldID}-required`} data-testid="property-required-empty" class="text-2xs leading-4 text-destructive">{m.properties_required_empty()}</p>
	{/if}
</div>
