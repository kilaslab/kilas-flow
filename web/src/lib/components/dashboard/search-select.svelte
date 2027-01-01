<script lang="ts" module>
	export interface SearchSelectOption {
		value: string;
		label: string;
		/** Listed, so the reader sees it exists, but not choosable. */
		disabled?: boolean;
	}

	/**
	 * The options a typed query leaves: a case-blind match anywhere in the
	 * label, those that start with it first, so "openai" and Enter is OpenAI
	 * and not Azure OpenAI. An empty query leaves them all.
	 */
	export function matchOptions(options: SearchSelectOption[], query: string): SearchSelectOption[] {
		const needle = query.trim().toLowerCase();
		if (!needle) return options;
		const found = options.filter((option) => option.label.toLowerCase().includes(needle));
		const starts = (option: SearchSelectOption) => option.label.toLowerCase().startsWith(needle);
		return [...found.filter(starts), ...found.filter((option) => !starts(option))];
	}
</script>

<script lang="ts">
	import { Combobox } from 'bits-ui';
	import ChevronsUpDown from '@lucide/svelte/icons/chevrons-up-down';

	import * as Select from '#lib/components/ui/select/index.js';
	import { cn } from '#lib/utils.js';

	/**
	 * A select the reader can type into (FEAT-3t112f): the schedule form's
	 * workflow and timezone pickers, where a native `<select>` meant scrolling
	 * sixty workflows or four hundred zones.
	 *
	 * It is bits-ui's Combobox, which carries the combobox, listbox and option
	 * roles and the arrow, Enter and Escape keys, around the list parts the
	 * dashboard's Select already styles. The text field shows the chosen
	 * option's label; typing filters the list, and leaving without choosing
	 * puts the label back, so what the field shows is always what is selected.
	 */
	let {
		id,
		value = $bindable(''),
		options,
		placeholder,
		emptyText,
		toggleLabel,
		disabled = false,
		invalid = false,
		describedby,
		contentClass,
		onchange
	}: {
		id: string;
		value?: string;
		options: SearchSelectOption[];
		placeholder: string;
		/** Shown in the list when the typed text matches nothing. */
		emptyText: string;
		/** The accessible name of the button that opens the list. */
		toggleLabel: string;
		disabled?: boolean;
		invalid?: boolean;
		describedby?: string;
		/** On the list, for one that opens over a raised dialog. */
		contentClass?: string;
		onchange?: (value: string) => void;
	} = $props();

	const labelOf = (selected: string) => options.find((option) => option.value === selected)?.label ?? selected;

	let open = $state(false);
	// What the field shows. `typed` separates a query from a label that is
	// merely being displayed, which must not filter the list down to itself.
	let text = $state('');
	let typed = $state(false);
	$effect(() => {
		if (!open) {
			text = labelOf(value);
			typed = false;
		}
	});

	const shown = $derived(typed ? matchOptions(options, text) : options);
</script>

<Combobox.Root
	type="single"
	bind:open
	{value}
	{disabled}
	inputValue={text}
	onValueChange={(next) => {
		// Clearing the text does not clear the choice: a required field keeps
		// its value until another option is picked.
		if (!next || next === value) return;
		value = next;
		onchange?.(next);
	}}
>
	<div class="relative">
		<Combobox.Input
			{id}
			{placeholder}
			autocomplete="off"
			spellcheck={false}
			data-value={value}
			aria-invalid={invalid ? 'true' : undefined}
			aria-describedby={describedby}
			oninput={(event) => {
				text = event.currentTarget.value;
				typed = true;
				open = true;
			}}
			onclick={() => (open = true)}
			class="h-7 w-full min-w-0 rounded-lg border border-input bg-transparent py-0 pr-7 pl-2 text-base transition-colors hover:border-(--kf-border-hover) placeholder:text-muted-foreground disabled:pointer-events-none disabled:opacity-50 aria-invalid:border-destructive md:text-sm dark:bg-input/30"
		/>
		<Combobox.Trigger
			aria-label={toggleLabel}
			class="absolute inset-y-0 right-0 grid w-7 place-items-center rounded-r-lg text-muted-foreground hover:text-foreground disabled:pointer-events-none disabled:opacity-50"
		>
			<ChevronsUpDown aria-hidden="true" class="size-3.5" />
		</Combobox.Trigger>
	</div>
	<Select.Content class={cn('max-h-60 w-(--bits-combobox-anchor-width) min-w-(--bits-combobox-anchor-width) p-1', contentClass)}>
		{#each shown as option (option.value)}
			<!-- bits-ui marks a disabled option with data-disabled only; assistive
			     technology needs it said. -->
			<Select.Item value={option.value} label={option.label} disabled={option.disabled} aria-disabled={option.disabled ? 'true' : undefined} class="[&>span:last-child]:min-w-0 [&>span:last-child]:shrink [&>span:last-child]:truncate [&>span:last-child]:whitespace-nowrap">
				<span class="truncate" title={option.label}>{option.label}</span>
			</Select.Item>
		{:else}
			<p class="px-2 py-1 text-xs text-muted-foreground">{emptyText}</p>
		{/each}
	</Select.Content>
</Combobox.Root>
