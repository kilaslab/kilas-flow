<script lang="ts">
	import { untrack } from 'svelte';

	import * as m from '#lib/paraglide/messages.js';
	import { readSchema, schemaText, typeName, writeSchema, type Schema } from '#lib/workflow-editor/schema-fields.js';

	import SchemaNested from './schema-nested.svelte';
	import SchemaTypeSelect from './schema-type-select.svelte';

	/**
	 * A JSON Schema as a list of fields, or as itself. What is stored is the
	 * schema in either view.
	 */
	let {
		value,
		label,
		anyRoot = false,
		onChange
	}: {
		value: unknown;
		label: string;
		/** Whether the whole may be something other than an object: one item of a list can be plain text. */
		anyRoot?: boolean;
		onChange: (value: unknown) => void;
	} = $props();

	const hintID = $props.id();
	const schema = $derived(readSchema(value));
	const text = $derived(schemaText(value));
	const invalid = $derived.by(() => {
		if (schema !== null) return false;
		try {
			JSON.parse(text);
			return false;
		} catch {
			return true;
		}
	});
	// A schema the rows cannot show opens as JSON, and stays there while it is
	// typed: the moment it can be read is not the moment to take the box away.
	let asJSON = $state(untrack(() => schema === null));
	const showJSON = $derived(asJSON || schema === null);

	// A schema with no field left is stored as nothing. The next field brings it
	// back as what it was, an object or its text.
	let kept = untrack(() => value);
	function commit(next: Schema) {
		if (value !== '') kept = value;
		onChange(writeSchema(next, kept));
	}

	const segment = 'flex items-center px-2 transition-colors disabled:opacity-50';
	const chosen = 'bg-background text-foreground';
	const other = 'text-muted-foreground hover:text-foreground';
</script>

<div class="grid grid-cols-[minmax(0,1fr)] gap-2" data-testid="schema-editor">
	<div role="group" aria-label={m.properties_schema_view_aria({ label })} class="inline-flex h-6 items-stretch justify-self-start overflow-hidden rounded-md border border-border bg-muted text-2xs leading-none font-medium">
		<button type="button" aria-pressed={!showJSON} disabled={schema === null} class="{segment} {showJSON ? other : chosen}" onclick={() => (asJSON = false)}>{m.properties_schema_view_fields()}</button>
		<button type="button" aria-pressed={showJSON} class="{segment} {showJSON ? chosen : other}" onclick={() => (asJSON = true)}>{m.properties_schema_view_json()}</button>
	</div>
	{#if showJSON}
		<textarea aria-label={label} value={text} spellcheck="false" rows={Math.min(16, Math.max(8, text.split('\n').length))} aria-invalid={invalid || undefined} aria-describedby={schema === null ? hintID : undefined} class="min-h-7 resize-y rounded-md border border-input bg-background px-2 py-1 font-mono text-2xs aria-invalid:border-destructive" onfocus={() => (asJSON = true)} oninput={(event) => {
			asJSON = true;
			onChange(event.currentTarget.value);
		}}></textarea>
		{#if schema === null}
			<p id={hintID} class="text-2xs leading-4 {invalid ? 'text-destructive' : 'text-muted-foreground'}">{invalid ? m.properties_error_invalid_json() : m.properties_schema_not_fields()}</p>
		{/if}
	{:else if schema}
		{#if anyRoot || typeName(schema) !== 'object'}
			<div class="grid grid-cols-[minmax(0,1fr)_7rem] items-center gap-1">
				<span class="text-2xs text-muted-foreground">{anyRoot ? m.properties_schema_each_item() : m.properties_schema_whole()}</span>
				<SchemaTypeSelect {schema} label={m.properties_schema_type_aria({ field: label })} onChange={commit} />
			</div>
		{/if}
		<SchemaNested {schema} {label} onChange={commit} />
	{/if}
</div>
