<script lang="ts">
	import { untrack } from 'svelte';

	import * as Dropdown from '#lib/components/ui/dropdown-menu/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { cellDraft, figures, rowInputKind, type GridColumn } from './columns.js';

	/**
	 * One cell of the data table grid while it is being edited. It takes focus
	 * as it appears, with its text selected, so typing replaces the value.
	 *
	 * A yes or no and an options column are a list of their values, open at the
	 * cell; every other column is a field of its kind. Enter or leaving the
	 * field saves, Escape gives the old value back. A value left as it was is
	 * a cancel, not a write.
	 */
	let {
		column,
		value,
		typed,
		label,
		emptyText,
		textOf,
		saving,
		invalid,
		errorId,
		onCommit,
		onCancel
	}: {
		column: GridColumn;
		/** The stored value. */
		value: unknown;
		/** What was typed here before and refused, to go on from. */
		typed?: string;
		label: string;
		/** What an empty cell shows, and the list's choice that empties one. */
		emptyText: string;
		/** A value as the grid's cells show it. */
		textOf: (value: unknown) => string;
		saving: boolean;
		invalid: boolean;
		errorId: string;
		/** The value as typed or chosen, and whether the reader is still at the cell. */
		onCommit: (draft: string, stay: boolean) => void;
		onCancel: (stay: boolean) => void;
	} = $props();

	const kind = $derived(rowInputKind(column.type));
	const before = untrack(() => cellDraft(value, column));
	let draft = $state(untrack(() => typed) ?? before);

	const choices = $derived(
		kind === 'boolean'
			? [true, false].map((choice) => ({ value: String(choice), label: textOf(choice) }))
			: (column.options ?? []).map((option) => ({ value: option, label: option }))
	);

	function finish(next: string, stay: boolean) {
		if (saving) return;
		// A date left half typed is no date: the browser reads it as empty, and
		// an empty value would clear the cell.
		if (next === before || field?.validity.badInput) onCancel(stay);
		else onCommit(next, stay);
	}

	// The list closes for a choice and for a press elsewhere alike, and says so
	// on its own; only the second is a cancel.
	let chosen = false;
	function choose(next: string) {
		chosen = true;
		finish(next, true);
	}
	function closed() {
		setTimeout(() => {
			if (!chosen) onCancel(true);
			chosen = false;
		});
	}

	let field = $state<HTMLInputElement | null>(null);
	$effect(() => {
		field?.focus();
		field?.select();
	});
</script>

{#if kind === 'boolean' || kind === 'options'}
	<Dropdown.Root open onOpenChange={(open) => { if (!open) closed(); }}>
		<Dropdown.Trigger>
			{#snippet child({ props })}
				<button {...props} type="button" class="block max-w-full truncate rounded-sm" aria-label={label} aria-busy={saving}>{before === '' ? emptyText : textOf(value)}</button>
			{/snippet}
		</Dropdown.Trigger>
		<Dropdown.Content class="max-h-72 w-auto min-w-32" aria-label={label} onCloseAutoFocus={(event) => event.preventDefault()}>
			<Dropdown.RadioGroup value={before} onValueChange={choose}>
				{#each choices as choice (choice.value)}
					<Dropdown.RadioItem class="text-xs" value={choice.value}>{choice.label}</Dropdown.RadioItem>
				{/each}
				{#if !column.required}
					<Dropdown.RadioItem class="text-xs text-muted-foreground" value="">{emptyText}</Dropdown.RadioItem>
				{/if}
			</Dropdown.RadioGroup>
		</Dropdown.Content>
	</Dropdown.Root>
{:else}
	<!-- The field lies over the cell, which keeps its text and so its width: a
	     column that grew under the field would move the next cell away from the
	     pointer that is about to press it. -->
	<span aria-hidden="true" class="invisible block max-w-full truncate">{before === '' ? emptyText : textOf(value)}</span>
	<Input
		bind:ref={field}
		bind:value={draft}
		type={kind === 'datetime' ? 'datetime-local' : kind === 'dateOnly' ? 'date' : 'text'}
		step={kind === 'datetime' ? '1' : undefined}
		inputmode={kind === 'number' || kind === 'decimal' ? 'decimal' : undefined}
		aria-label={label}
		aria-invalid={invalid ? 'true' : undefined}
		aria-describedby={invalid ? errorId : undefined}
		aria-busy={saving}
		readonly={saving}
		class="absolute top-1/2 left-1 z-10 h-7 w-[calc(100%-0.5rem)] -translate-y-1/2 bg-card px-2 text-xs dark:bg-card {kind === 'datetime' ? 'min-w-48' : 'min-w-28'} {figures(column) ? 'text-right' : ''}"
		onkeydown={(event) => {
			if (event.key === 'Enter') finish(draft, true);
			if (event.key === 'Escape' && !saving) onCancel(true);
		}}
		onblur={() => finish(draft, false)}
	/>
{/if}
