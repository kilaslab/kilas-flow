<script lang="ts">
	import FieldError from '#lib/components/dashboard/field-error.svelte';
	import OptionSelect from '#lib/components/dashboard/option-select.svelte';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Textarea } from '#lib/components/ui/textarea/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import type { FormAnswers, FormSampleField } from '#lib/workflow-editor/form-sample.js';

	/** A Form trigger's own questions, answered in the editor to try the workflow. */
	let {
		fields,
		answers = $bindable(),
		missing
	}: {
		fields: FormSampleField[];
		answers: FormAnswers;
		/** The labels of the required questions a run was refused for. */
		missing: string[];
	} = $props();

	const shown = $derived(fields.filter((field) => field.kind !== 'hidden'));
	const one = (label: string) => (Array.isArray(answers[label]) ? '' : ((answers[label] as string | undefined) ?? ''));
	const some = (label: string) => (Array.isArray(answers[label]) ? (answers[label] as string[]) : []);

	function toggle(field: FormSampleField, option: string, on: boolean) {
		// In the order the form lists them, as the page would send them.
		const ticked = new Set(some(field.label));
		if (on) ticked.add(option);
		else ticked.delete(option);
		answers = { ...answers, [field.label]: field.options.filter((candidate) => ticked.has(candidate)) };
	}
</script>

{#if shown.length === 0}
	<p class="text-sm text-muted-foreground">{m.editor_form_test_none()}</p>
{/if}
{#each shown as field, index (field.label)}
	{@const id = `form-sample-${index}`}
	{@const refused = missing.includes(field.label)}
	{@const described = { 'aria-invalid': refused ? ('true' as const) : undefined, 'aria-describedby': refused ? `${id}-error` : undefined }}
	{#snippet name()}{field.label}{#if field.required}<span class="text-destructive" aria-hidden="true"> *</span>{/if}{/snippet}
	{#if field.multiple}
		<fieldset class="grid min-w-0 gap-2" {...described}>
			<legend class="mb-2 text-sm font-medium">{@render name()}</legend>
			{#each field.options as option, position (option)}
				<label class="flex min-w-0 items-center gap-2 text-sm">
					<Checkbox id={position === 0 ? id : undefined} checked={some(field.label).includes(option)} onCheckedChange={(on) => toggle(field, option, on === true)} />
					<span class="min-w-0 break-words">{option}</span>
				</label>
			{/each}
			<FieldError id="{id}-error" text={refused ? m.editor_required_parameter({ label: field.label }) : null} />
		</fieldset>
	{:else}
		<div class="grid min-w-0 gap-2">
			<label for={id} class="text-sm font-medium">{@render name()}</label>
			{#if field.kind === 'file'}
				<p {id} class="text-xs text-muted-foreground">{m.editor_form_test_file()}</p>
			{:else if field.kind === 'dropdown' || field.kind === 'radio'}
				<OptionSelect
					{id}
					class="w-full"
					{...described}
					value={one(field.label)}
					options={[{ value: '', label: m.editor_form_test_choose() }, ...field.options.map((option) => ({ value: option, label: option }))]}
					onchange={(value) => (answers = { ...answers, [field.label]: value })}
				/>
			{:else if field.kind === 'textarea'}
				<Textarea {id} rows={3} placeholder={field.placeholder} aria-required={field.required} {...described} value={one(field.label)} oninput={(event) => (answers = { ...answers, [field.label]: event.currentTarget.value })} />
			{:else}
				<Input
					{id}
					type={field.kind}
					step={field.kind === 'number' ? 'any' : undefined}
					autocomplete="off"
					placeholder={field.placeholder}
					aria-required={field.required}
					{...described}
					value={one(field.label)}
					oninput={(event) => (answers = { ...answers, [field.label]: event.currentTarget.value })}
				/>
			{/if}
			<FieldError id="{id}-error" text={refused ? m.editor_required_parameter({ label: field.label }) : null} />
		</div>
	{/if}
{/each}
