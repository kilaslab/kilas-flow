<script lang="ts">
	import { tick, untrack } from 'svelte';

	import Plus from '@lucide/svelte/icons/plus';
	import X from '@lucide/svelte/icons/x';

	import * as m from '#lib/paraglide/messages.js';
	import { describe, fieldProblem, sameSchema, schemaFields, typeName, unshownKeywords, writeFields, type Schema, type SchemaField } from '#lib/workflow-editor/schema-fields.js';

	import SchemaNested from './schema-nested.svelte';
	import SchemaTypeSelect from './schema-type-select.svelte';

	/** The fields of an object schema, one row each. */
	let { schema, label, onChange }: { schema: Schema; label: string; onChange: (next: Schema) => void } = $props();

	interface Row extends SchemaField {
		id: number;
	}

	let made = 0;
	function read(from: Schema, before: readonly Row[]): Row[] {
		return (schemaFields(from) ?? []).map((field, index) => ({ ...field, id: before[index]?.id ?? ++made }));
	}

	// The rows are the ones on screen, not the ones stored: a row without a
	// name, or with one that is taken, is no part of the schema yet and stays
	// here to be named. Another schema (undo, another view) starts them over;
	// the one these rows just wrote does not, though a schema left with no
	// field is stored as nothing and comes back with its keywords reordered.
	let rows = $state.raw<Row[]>(untrack(() => read(schema, [])));
	let known = untrack(() => schema);
	$effect.pre(() => {
		if (sameSchema(schema, known)) return;
		known = schema;
		rows = read(schema, untrack(() => rows));
	});

	let list = $state<HTMLElement>();

	function commit(next: Row[]) {
		rows = next;
		known = writeFields(schema, next.map(({ name, required, schema: own }) => ({ name, required, schema: own })));
		onChange(known);
	}

	function update(index: number, patch: Partial<SchemaField>) {
		commit(rows.map((row, position) => (position === index ? { ...row, ...patch } : row)));
	}

	/** The keyboard goes on from the row that took the removed one's place, or from the button that adds one. */
	async function remove(index: number) {
		commit(rows.filter((_, position) => position !== index));
		await tick();
		const next = rows[index] && list?.querySelector<HTMLElement>(`:scope > [data-schema-row="${rows[index].id}"] [data-remove-row]`);
		(next || list?.querySelector<HTMLElement>(':scope > button'))?.focus();
	}

	async function add() {
		const id = ++made;
		commit([...rows, { id, name: '', required: true, schema: { type: 'string' } }]);
		await tick();
		list?.querySelector<HTMLInputElement>(`:scope > [data-schema-row="${id}"] input`)?.focus();
	}
</script>

<div bind:this={list} class="grid grid-cols-[minmax(0,1fr)] gap-2">
	{#each rows as row, index (row.id)}
		{@const problem = fieldProblem(rows, index)}
		{@const spoken = m.properties_schema_field_aria({ label, index: index + 1 })}
		{@const type = typeName(row.schema)}
		<div class="grid grid-cols-[minmax(0,1fr)] gap-1 rounded-md border border-border/70 p-1" data-schema-row={row.id}>
			<div class="grid grid-cols-[minmax(0,1fr)_7rem_auto] items-center gap-1">
				<input aria-label={m.properties_schema_name_aria({ field: spoken })} value={row.name} placeholder={m.properties_schema_name_placeholder()} spellcheck="false" autocomplete="off" class="h-7 min-w-0 rounded border border-input bg-background px-1 text-2xs" oninput={(event) => update(index, { name: event.currentTarget.value })} />
				<SchemaTypeSelect schema={row.schema} label={m.properties_schema_type_aria({ field: spoken })} onChange={(next) => update(index, { schema: next })} />
				<button type="button" data-remove-row aria-label={m.properties_remove_property({ label: row.name || spoken })} class="grid size-7 place-items-center rounded text-muted-foreground transition-colors hover:bg-destructive/10 hover:text-destructive" onclick={() => remove(index)}>
					<X aria-hidden="true" class="size-3.5" />
				</button>
			</div>
			<div class="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-2">
				<input aria-label={m.properties_schema_description_aria({ field: spoken })} value={typeof row.schema.description === 'string' ? row.schema.description : ''} placeholder={m.properties_schema_description_placeholder()} class="h-7 min-w-0 rounded border border-input bg-background px-1 text-2xs" oninput={(event) => update(index, { schema: describe(row.schema, event.currentTarget.value) })} />
				<label class="flex min-h-7 items-center gap-1 pr-1 text-2xs">
					<input type="checkbox" aria-label={m.properties_schema_required_aria({ field: row.name || spoken })} class="size-3.5 accent-primary" checked={row.required} onchange={(event) => update(index, { required: event.currentTarget.checked })} />
					{m.properties_schema_required()}
				</label>
			</div>
			{#if problem}
				<p class="text-2xs leading-4 {problem === 'repeated' ? 'text-destructive' : 'text-muted-foreground'}" data-schema-problem={problem}>{problem === 'repeated' ? m.properties_schema_name_repeated() : m.properties_schema_name_missing()}</p>
			{/if}
			{#if type === 'object' || type === 'array' || unshownKeywords(row.schema).length > 0}
				<div class="grid grid-cols-[minmax(0,1fr)] gap-1 {type === 'object' || type === 'array' ? 'border-l-2 border-border pl-2' : ''}">
					<SchemaNested schema={row.schema} label={row.name || spoken} onChange={(next) => update(index, { schema: next })} />
				</div>
			{/if}
		</div>
	{/each}
	<button type="button" class="inline-flex h-6 items-center gap-1 justify-self-start rounded border border-border px-1 text-2xs transition-colors hover:bg-muted" onclick={add}>
		<Plus aria-hidden="true" class="size-3.5" />{m.properties_add_field()}
	</button>
</div>
