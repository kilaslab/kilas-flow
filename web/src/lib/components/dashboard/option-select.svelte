<script lang="ts" module>
	export interface OptionSelectOption<T extends string = string> {
		value: T;
		label: string;
		disabled?: boolean;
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
</script>

<script lang="ts" generics="T extends string">
	import type { HTMLButtonAttributes } from 'svelte/elements';

	import * as Select from '#lib/components/ui/select/index.js';
	import { cn } from '#lib/utils.js';

	/**
	 * The dashboard's single-choice picker (FEAT-f3hx3a): the filters on the
	 * workflow and execution lists and the import dialog's workflow map, which
	 * used native `<select>`s that drew the operating system's menu in the
	 * dark theme.
	 *
	 * It is the bits-ui Select the rest of the app styles, over a flat list of
	 * { value, label } options. The trigger is a button with the combobox role,
	 * so a `<label for={id}>` names it; Enter, Space and the arrows open the
	 * list, the arrows move through it, Enter picks and Escape closes, and a
	 * typed letter jumps to the option that starts with it. `onchange` fires
	 * only when the reader picks a different option, as a native select's
	 * change event does.
	 */
	let {
		id,
		value = $bindable(),
		options,
		onchange,
		disabled = false,
		class: className,
		contentClass,
		...rest
	}: {
		id?: string;
		value: T;
		options: readonly OptionSelectOption<T>[];
		onchange?: (value: T) => void;
		disabled?: boolean;
		/** Classes for the trigger: its width, mostly. */
		class?: string;
		contentClass?: string;
	} & Pick<HTMLButtonAttributes, 'aria-label' | 'aria-describedby' | 'aria-invalid' | 'title'> &
		Record<`data-${string}`, unknown> = $props();

	const items = $derived(
		options.map((option) => ({ value: optionKey(option.value), label: option.label, disabled: option.disabled }))
	);
	const label = $derived(optionLabel(options, value));
</script>

<Select.Root
	type="single"
	value={optionKey(value)}
	{items}
	{disabled}
	onValueChange={(next) => {
		const chosen = optionValue(next) as T;
		if (chosen === value) return;
		value = chosen;
		onchange?.(chosen);
	}}
>
	<Select.Trigger {id} class={cn('min-w-0 text-xs', className)} {...rest}>
		<span data-slot="select-value" class="min-w-0 truncate" title={label}>{label}</span>
	</Select.Trigger>
	<Select.Content class={cn('max-h-72 p-1', contentClass)}>
		{#each options as option (option.value)}
			<Select.Item value={optionKey(option.value)} label={option.label} disabled={option.disabled} class="text-xs [&>span:last-child]:min-w-0 [&>span:last-child]:shrink [&>span:last-child]:truncate">
				<span class="truncate" title={option.label}>{option.label}</span>
			</Select.Item>
		{/each}
	</Select.Content>
</Select.Root>
