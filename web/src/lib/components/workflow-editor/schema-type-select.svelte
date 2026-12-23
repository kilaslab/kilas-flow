<script lang="ts">
	import OptionSelect, { type OptionSelectOption } from '#lib/components/dashboard/option-select.svelte';
	import * as m from '#lib/paraglide/messages.js';
	import { SCHEMA_TYPES, retype, typeName, type Schema, type SchemaType } from '#lib/workflow-editor/schema-fields.js';

	let { schema, label, onChange }: { schema: Schema; label: string; onChange: (next: Schema) => void } = $props();

	const TYPE_LABELS: Record<SchemaType, () => string> = {
		string: m.properties_type_string,
		number: m.properties_type_number,
		integer: m.properties_type_integer,
		boolean: m.properties_type_boolean,
		array: m.properties_type_array,
		object: m.properties_type_object
	};
	const type = $derived(typeName(schema));
	const choices = $derived.by<OptionSelectOption[]>(() => {
		const offered: OptionSelectOption[] = SCHEMA_TYPES.map((value) => ({ value, label: TYPE_LABELS[value]() }));
		// A schema that names no type, or several, keeps what it says until
		// somebody picks one.
		if (!offered.some((option) => option.value === type)) offered.unshift({ value: type, label: type === '' ? m.properties_schema_any_type() : type });
		return offered;
	});
</script>

<OptionSelect aria-label={label} value={type} options={choices} class="w-full text-2xs" onchange={(next) => onChange(retype(schema, next))} />
