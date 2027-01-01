<script lang="ts">
	import type { Component } from 'svelte';
	import { onMount } from 'svelte';

	import type { Field } from '#lib/api/generated/models/index.js';
	import FieldError from '#lib/components/dashboard/field-error.svelte';
	import OptionSelect, { type OptionSelectOption } from '#lib/components/dashboard/option-select.svelte';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { Textarea } from '#lib/components/ui/textarea/index.js';
	import { booleanValue, fieldControl, selectOptions } from '#lib/dashboard/credential-form.js';
	import { describedBy } from '#lib/dashboard/form-errors.svelte.js';
	import * as m from '#lib/paraglide/messages.js';

	/**
	 * One credential field, rendered as the control its kind names
	 * (FEAT-wcr6en): a select for an enumeration, a number input for a port, a
	 * switch for a flag, a JSON editor or a multi-line box for text that has
	 * to be read to be checked.
	 *
	 * Whatever the control, the value handed back is a string: a credential's
	 * fields are strings at rest and every consumer parses them itself.
	 */
	let {
		field,
		value,
		stored = false,
		error = null,
		selectContentClass,
		onChange
	}: {
		field: Field;
		value: string;
		/** A secret that holds a stored value the server did not send back. */
		stored?: boolean;
		/** Why the form cannot be saved with this field as it is: the form's own check, or the server's refusal of this field. */
		error?: string | null;
		/** Classes for a select's open list: the editor raises it above its dialog. */
		selectContentClass?: string;
		onChange: (value: string) => void;
	} = $props();

	const control = $derived(fieldControl(field));
	const id = $derived(`credential-field-${field.key}`);
	// The refusal first, then the hints: the order a screen reader reads them
	// in after the label, shared with every other dashboard form.
	const describes = $derived(
		describedBy(error && `${id}-error`, field.description && `${id}-description`, stored && control === 'json' && `${id}-stored`)
	);
	const placeholder = $derived(
		stored ? m.credentials_stored_placeholder() : field.default ? m.credentials_default_placeholder({ value: field.default }) : undefined
	);
	// A switch or a select always shows some value, so an empty field shows
	// the default the server reads an empty field as, not "off" or the first
	// choice. Nothing is written until the user changes it.
	const effective = $derived(value === '' ? (field.default ?? '') : value);
	const choices = $derived(selectOptions(field, effective));
	// A field with nothing chosen and no default offers an empty "Choose…"
	// first, which goes once a value is picked; a stored value the list does
	// not name is kept as a choice of its own, so an edit does not change it.
	const selectChoices = $derived<OptionSelectOption[]>([
		...(effective === '' ? [{ value: '', label: m.credentials_option_choose() }] : []),
		...choices.options.map((option) => ({ value: option.value, label: option.label })),
		...(choices.unlisted !== null ? [{ value: choices.unlisted, label: m.credentials_option_unlisted({ value: choices.unlisted }) }] : [])
	]);

	// The JSON editor is the workflow editor's CodeMirror wrapper. It is loaded
	// when a JSON field is first shown, so the credentials page does not carry
	// CodeMirror for the types that have no such field; the text box below is
	// what is shown until it arrives, and it edits the same value.
	type CodeEditorComponent = Component<{
		value: string;
		language: 'json';
		label: string;
		id?: string;
		rows?: number;
		onChange: (text: string) => void;
	}>;
	let CodeEditor = $state<CodeEditorComponent | null>(null);
	onMount(() => {
		if (control !== 'json') return;
		void import('#lib/components/workflow-editor/code-editor.svelte').then((module) => {
			CodeEditor = module.default as unknown as CodeEditorComponent;
		});
	});

	// The code editor's editing surface carries the field's id but takes no
	// invalid state of its own. It is set here, on the element that takes
	// focus, so a failed save lands on a JSON field the way it lands on any
	// other and a screen reader hears the refusal with it.
	let jsonGroup = $state<HTMLElement | null>(null);
	$effect(() => {
		if (!CodeEditor || !jsonGroup) return;
		const surface = jsonGroup.querySelector<HTMLElement>(`#${CSS.escape(id)}`);
		if (!surface) return;
		if (error) {
			surface.setAttribute('aria-invalid', 'true');
			surface.setAttribute('aria-describedby', `${id}-error`);
		} else {
			surface.removeAttribute('aria-invalid');
			surface.removeAttribute('aria-describedby');
		}
	});
</script>

<div class="grid gap-2" data-credential-field={field.key} data-credential-control={control}>
	{#if control === 'switch'}
		<div class="flex min-h-7 items-center justify-between gap-3">
			<span id={`${id}-label`} class="text-sm font-medium">{field.label}</span>
			<Switch
				{id}
				checked={booleanValue(effective)}
				aria-labelledby={`${id}-label`}
				aria-describedby={describes}
				onCheckedChange={(checked) => onChange(checked ? 'true' : 'false')}
			/>
		</div>
	{:else}
		<label id={`${id}-label`} for={id} class="text-sm font-medium">
			{field.label}{#if field.required}<span aria-hidden="true" class="text-destructive"> *</span>{/if}
		</label>
		{#if control === 'select'}
			<OptionSelect
				{id}
				value={effective}
				options={selectChoices}
				aria-required={field.required ? 'true' : undefined}
				aria-invalid={error ? 'true' : undefined}
				aria-describedby={describes}
				class="w-full text-xs"
				contentClass={selectContentClass}
				onchange={(next) => onChange(next)}
			/>
		{:else if control === 'json'}
			<!-- The group carries the hints for both editors: CodeMirror's content
			     element takes a label but no description. The error is the text
			     box's through the group, and the code editor's own once it loads. -->
			<div
				bind:this={jsonGroup}
				role="group"
				aria-labelledby={`${id}-label`}
				aria-describedby={CodeEditor ? describedBy(field.description && `${id}-description`, stored && `${id}-stored`) : describes}
				class={error ? 'rounded-md ring-1 ring-destructive' : ''}
			>
				{#if CodeEditor}
					<CodeEditor {value} language="json" label={field.label} {id} rows={6} onChange={(text) => onChange(text)} />
				{:else}
					<!-- The height the code editor takes for six rows, so the field
					     does not jump when the editor replaces this box. -->
					<Textarea
						{id}
						{value}
						spellcheck={false}
						autocomplete="off"
						aria-required={field.required ? 'true' : undefined}
						aria-invalid={error ? 'true' : undefined}
						class="field-sizing-fixed h-[calc(6*1.25rem+0.75rem+2px)] resize-y font-mono text-xs leading-5 md:text-xs"
						oninput={(event) => onChange(event.currentTarget.value)}
					/>
				{/if}
			</div>
			{#if stored}<p id={`${id}-stored`} class="text-xs leading-5 text-muted-foreground">{m.credentials_stored_hint()}</p>{/if}
		{:else if control === 'textarea' || control === 'secret-textarea'}
			<!-- A secret is drawn as dots, its placeholder in words. Its box keeps one
			     height: a whole key file would fill the form with dots. -->
			<Textarea
				{id}
				{value}
				rows={5}
				{placeholder}
				spellcheck={false}
				autocomplete="off"
				aria-required={field.required ? 'true' : undefined}
				aria-invalid={error ? 'true' : undefined}
				aria-describedby={describes}
				class={[
					'font-mono text-xs md:text-xs',
					control === 'secret-textarea' && 'field-sizing-fixed resize-y not-placeholder-shown:[-webkit-text-security:disc]'
				]}
				oninput={(event) => onChange(event.currentTarget.value)}
			/>
		{:else}
			<Input
				{id}
				type={control}
				inputmode={control === 'number' ? 'numeric' : undefined}
				{value}
				{placeholder}
				autocomplete="off"
				aria-required={field.required ? 'true' : undefined}
				aria-invalid={error ? 'true' : undefined}
				aria-describedby={describes}
				oninput={(event) => onChange(event.currentTarget.value)}
			/>
		{/if}
	{/if}
	<FieldError id={`${id}-error`} text={error} />
	{#if field.description}<p id={`${id}-description`} class="text-xs leading-5 text-muted-foreground">{field.description}</p>{/if}
</div>
