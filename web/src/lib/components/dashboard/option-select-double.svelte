<script lang="ts">
	import type { OptionSelectOption } from './option-select.svelte';

	/**
	 * A stand-in for OptionSelect, for server-rendered tests of the components
	 * that use it.
	 *
	 * The styled select mounts its list only once it is opened, so a test that
	 * renders a form on the server sees the trigger and none of the options
	 * the form built for it. A test file swaps this in with
	 * `vi.mock('#lib/components/dashboard/option-select.svelte', …)` (see
	 * property-field.test.ts) and reads the options the component passed: each
	 * one as an `<option>` under an `<option-select>` element that carries the
	 * select's own attributes, the chosen one marked `selected`. The real
	 * trigger is tested on its own, unmocked (option-select.test.ts and
	 * editor-styled-selects.test.ts).
	 */
	let {
		value,
		options,
		controlled = false,
		disabled = false,
		contentClass,
		class: className,
		onchange: _onchange,
		ref: _ref,
		...rest
	}: {
		value: string;
		options: readonly OptionSelectOption[];
		controlled?: boolean;
		disabled?: boolean;
		contentClass?: string;
		class?: string;
		onchange?: (value: string) => void;
		ref?: HTMLButtonElement | null;
		[key: string]: unknown;
	} = $props();
</script>

<option-select {...rest} data-value={value} data-controlled={controlled ? '' : undefined} data-disabled={disabled ? '' : undefined} data-class={className} data-content-class={contentClass}>
	{#each options as option, index (index)}
		<option value={option.value} selected={option.value === value} data-group={option.group} data-testid={option.testid}>{option.label}</option>
	{/each}
</option-select>
