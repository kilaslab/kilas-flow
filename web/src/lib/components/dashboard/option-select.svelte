<script lang="ts" module>
	export interface OptionSelectOption<T extends string = string> {
		value: T;
		label: string;
		disabled?: boolean;
		/**
		 * The heading the option is listed under. Options that share one in a
		 * row are drawn as one labelled group, the way a native `<optgroup>`
		 * groups them; options without one are listed on their own.
		 */
		group?: string;
		/** A `data-testid` for the option's row in the open list. */
		testid?: string;
	}

	/**
	 * The option a key typed on the closed select moves to, as a native
	 * select's: the next one after the chosen option whose label starts with
	 * what was typed, wrapping round. `typed` is what was typed within the last
	 * second; one letter pressed again and again steps through the options
	 * that start with it. Disabled options are skipped. Undefined when none
	 * matches.
	 */
	export function typeaheadMatch<T extends string>(options: readonly OptionSelectOption<T>[], current: string, typed: string): OptionSelectOption<T> | undefined {
		const search = typed.toLowerCase();
		if (search === '') return undefined;
		const repeated = [...search].every((character) => character === search[0]);
		const needle = repeated ? search[0] : search;
		const at = options.findIndex((option) => option.value === current);
		// A longer search may still be the chosen option ("pa" while on
		// "Paris"); a single letter, or one repeated, moves past it.
		const from = needle.length > 1 && at >= 0 ? at : at + 1;
		const order = [...options.slice(from), ...options.slice(0, from)];
		return order.find((option) => !option.disabled && option.label.toLowerCase().startsWith(needle));
	}

	export interface OptionSelectGroup<T extends string = string> {
		/** The heading, or undefined for options listed on their own. */
		heading: string | undefined;
		options: OptionSelectOption<T>[];
	}

	/**
	 * The options in runs that share a heading, in their given order. A
	 * heading that comes back after another one starts a run of its own,
	 * rather than pulling its options out of order.
	 */
	export function groupOptions<T extends string>(options: readonly OptionSelectOption<T>[]): OptionSelectGroup<T>[] {
		const runs: OptionSelectGroup<T>[] = [];
		for (const option of options) {
			const last = runs.at(-1);
			if (last && last.heading === option.group) last.options.push(option);
			else runs.push({ heading: option.group, options: [option] });
		}
		return runs;
	}

	// bits-ui's Select reads an empty value as "nothing chosen": the list then
	// opens with no option highlighted and the trigger is marked as showing a
	// placeholder. Every dashboard filter has an "All …" option whose value is
	// the empty string, so each value is carried through the primitive under a
	// prefix that can never leave it empty.
	const KEY_PREFIX = 'opt:';

	/** The value the primitive holds for an option's own value. */
	export function optionKey(value: string): string {
		return KEY_PREFIX + value;
	}

	/** The option's own value back from what the primitive holds. */
	export function optionValue(key: string): string {
		return key.startsWith(KEY_PREFIX) ? key.slice(KEY_PREFIX.length) : key;
	}

	/**
	 * What the trigger shows: the chosen option's label, else the value itself,
	 * so a value no option names (a workflow since deleted, linked by URL) is
	 * still said rather than shown as a blank field.
	 */
	export function optionLabel(options: readonly OptionSelectOption[], value: string): string {
		return options.find((option) => option.value === value)?.label ?? value;
	}

	/**
	 * The options with each value once, the first of a repeated value kept.
	 * The list is keyed by value, and a caller that puts its own empty
	 * "Choose …" entry before a list it does not control (a data table
	 * column's options, a credential field's) could otherwise repeat one.
	 */
	export function distinctOptions<T extends string>(options: readonly OptionSelectOption<T>[]): OptionSelectOption<T>[] {
		const seen = new Set<string>();
		return options.filter((option) => {
			if (seen.has(option.value)) return false;
			seen.add(option.value);
			return true;
		});
	}
</script>

<script lang="ts" generics="T extends string">
	import type { HTMLButtonAttributes } from 'svelte/elements';

	import * as Select from '#lib/components/ui/select/index.js';
	import { cn } from '#lib/utils.js';

	/**
	 * The app's single-choice picker (FEAT-f3hx3a): the dashboard's filters
	 * and forms, the workflow editor's inspector and dialogs, and the embed's
	 * run filters, which used native `<select>`s that drew the operating
	 * system's menu in the dark theme.
	 *
	 * It is the bits-ui Select the rest of the app styles, over a flat list of
	 * { value, label } options. The trigger is a button with the combobox role,
	 * so a `<label for={id}>` names it; Enter, Space and the arrows open the
	 * list, the arrows move through it, Enter picks and Escape closes, and a
	 * typed letter jumps to the option that starts with it. `onchange` fires
	 * only when the reader picks a different option, as a native select's
	 * change event does.
	 *
	 * The closed select's typeahead is this component's, not the primitive's:
	 * the primitive searched every key, named ones included, so Tab on a
	 * closed select picked an option called "Table" and Delete one called
	 * "Delete" as focus left or the reader meant to delete a node. Here only
	 * a printable character moves the choice.
	 *
	 * The trigger carries the chosen value as `data-value`, the one place a
	 * test (or anything else reading the page) finds the value rather than
	 * its label: a button has no `value` the way a native select had.
	 *
	 * The list is not mounted until the select is first opened: a closed
	 * select is its trigger and nothing else, no portal and no items, so a
	 * panel of many fields (the editor's inspector) pays for a list only when
	 * one is opened. Once mounted it stays, so the closing animation plays.
	 */
	let {
		id,
		value = $bindable(),
		options,
		onchange,
		onopen,
		controlled = false,
		disabled = false,
		ref = $bindable(null),
		class: className,
		contentClass,
		...rest
	}: {
		id?: string;
		value: T;
		options: readonly OptionSelectOption<T>[];
		onchange?: (value: T) => void;
		/** The list was opened: the moment to ask again for options that may have grown. */
		onopen?: () => void;
		/**
		 * The trigger shows `value` as the caller passes it and nothing else: a
		 * pick is only reported through `onchange`, and shows once the caller
		 * passes it back. For a select whose options are actions ("Add option",
		 * "New … credential") that leave the shown value where it was, which a
		 * native select did by resetting its own value in the change handler.
		 */
		controlled?: boolean;
		disabled?: boolean;
		/** The trigger button, for a caller that moves focus to it. */
		ref?: HTMLButtonElement | null;
		/** Classes for the trigger: its width, mostly. */
		class?: string;
		/**
		 * Classes for the open list, which is portalled to the end of the body.
		 * Its z-index is z-50, the dialogs' own; a select inside a layer raised
		 * above that passes a higher one here (tailwind-merge drops the z-50).
		 */
		contentClass?: string;
	} & Pick<HTMLButtonAttributes, 'aria-label' | 'aria-describedby' | 'aria-invalid' | 'aria-required' | 'title'> &
		Record<`data-${string}`, unknown> = $props();

	const shown = $derived(distinctOptions(options));
	const runs = $derived(groupOptions(shown));
	const label = $derived(optionLabel(options, value));
	let mounted = $state(false);

	// The primitive reads its value through this getter, so it always holds
	// what the trigger shows: in controlled mode a pick the caller does not
	// take back leaves the primitive on the caller's value too, and the open
	// list marks that one as chosen.
	function current(): string {
		return optionKey(value);
	}

	function pick(next: string) {
		const chosen = optionValue(next) as T;
		if (chosen === value) return;
		if (!controlled) value = chosen;
		onchange?.(chosen);
	}

	// What was typed on the closed trigger within the last second. A
	// controlled select's options are actions ("Add option"), so a letter
	// there does nothing until the list is open, where the list's own
	// typeahead only highlights.
	let typed = '';
	let typedAt = 0;

	function closedTypeahead(event: KeyboardEvent) {
		if (controlled || disabled || event.key.length !== 1 || event.key === ' ' || event.ctrlKey || event.metaKey || event.altKey) return;
		if (ref?.getAttribute('aria-expanded') === 'true') return;
		typed = event.timeStamp - typedAt > 1000 ? event.key : typed + event.key;
		typedAt = event.timeStamp;
		const match = typeaheadMatch(shown, value, typed);
		if (match) pick(optionKey(match.value));
	}
</script>

<Select.Root
	type="single"
	bind:value={current, pick}
	{disabled}
	onOpenChange={(open) => {
		if (open) mounted = true;
		if (open) onopen?.();
	}}
>
	<!-- nokey: the canvas library's own mark for an element whose keys are
	     its own. Its Backspace and Delete handler listens on the window and
	     spares only native fields, so without it Backspace on a select in the
	     editor's inspector, closed or open, deleted the node being edited. -->
	<Select.Trigger bind:ref {id} data-value={value} class={cn('nokey min-w-0 text-xs', className)} onkeydown={closedTypeahead} {...rest}>
		<span data-slot="select-value" class="min-w-0 truncate" title={label}>{label}</span>
	</Select.Trigger>
	{#if mounted}
		<Select.Content class={cn('nokey max-h-72 p-1', contentClass)}>
			{#each runs as run, index (index)}
				{#if run.heading === undefined}
					{@render rows(run.options)}
				{:else}
					<Select.Group class="p-0">
						<Select.GroupHeading class="text-2xs font-medium">{run.heading}</Select.GroupHeading>
						{@render rows(run.options)}
					</Select.Group>
				{/if}
			{/each}
		</Select.Content>
	{/if}
</Select.Root>

{#snippet rows(list: readonly OptionSelectOption[])}
	{#each list as option (option.value)}
		<Select.Item value={optionKey(option.value)} label={option.label} disabled={option.disabled} data-testid={option.testid} class="text-xs [&>span:last-child]:min-w-0 [&>span:last-child]:shrink [&>span:last-child]:truncate">
			<span class="truncate" title={option.label}>{option.label}</span>
		</Select.Item>
	{/each}
{/snippet}
