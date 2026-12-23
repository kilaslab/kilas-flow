<script lang="ts">
	import * as m from '#lib/paraglide/messages.js';
	import { listItems, schemaFields, typeName, unshownKeywords, type Schema } from '#lib/workflow-editor/schema-fields.js';

	import SchemaFields from './schema-fields.svelte';
	import SchemaNested from './schema-nested.svelte';
	import SchemaTypeSelect from './schema-type-select.svelte';

	/**
	 * What a schema holds beyond its type: an object's fields, what a list is
	 * of, and the names of the keywords that only its JSON shows.
	 */
	let { schema, label, onChange }: { schema: Schema; label: string; onChange: (next: Schema) => void } = $props();

	const type = $derived(typeName(schema));
	const items = $derived(listItems(schema) ?? {});
	const unshown = $derived(unshownKeywords(schema));
	const ofLabel = $derived(m.properties_schema_items({ label }));
</script>

{#if type === 'object' && schemaFields(schema) !== null}
	<SchemaFields {schema} {label} {onChange} />
{:else if type === 'array' && (schema.items === undefined || listItems(schema))}
	<div class="grid grid-cols-[minmax(0,1fr)_7rem] items-center gap-1">
		<span class="text-2xs text-muted-foreground">{m.properties_schema_each_item()}</span>
		<SchemaTypeSelect schema={items} label={ofLabel} onChange={(next) => onChange({ ...schema, items: next })} />
	</div>
	<SchemaNested schema={items} label={ofLabel} onChange={(next) => onChange({ ...schema, items: next })} />
{/if}
{#if unshown.length > 0}
	<p class="text-2xs leading-4 text-muted-foreground wrap-anywhere" data-schema-unshown>{m.properties_schema_unshown({ keywords: unshown.join(', ') })}</p>
{/if}
