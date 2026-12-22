<script lang="ts" module>
	import type { Component } from 'svelte';

	/** One line of a row's overflow menu. */
	export type RowAction = {
		label: string;
		onSelect: () => void;
		/** Neutral until it has focus or the pointer, then --kf-danger; set apart from what comes before it. */
		destructive?: boolean;
		disabled?: boolean;
	};

	/** The one action a row offers without opening its menu. */
	export type RowPrimaryAction = {
		icon: Component;
		/** Its accessible name and its tooltip, so it names the row too: "Edit Billing". */
		label: string;
		onclick: () => void;
		disabled?: boolean;
	};
</script>

<script lang="ts">
	import Ellipsis from '@lucide/svelte/icons/ellipsis';

	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dropdown from '#lib/components/ui/dropdown-menu/index.js';

	/**
	 * What can be done with one row of a dashboard list (FEAT-f3hx3a): at most
	 * one inline action, then the "⋯" menu with the rest. Both are borderless
	 * 24 px icon buttons, so a page of rows is not a page of outlines, and
	 * nothing in a row is red before the user reaches for it. A row with
	 * nothing in its menu draws no menu.
	 *
	 * The menu gives focus back to its button when it closes. A dialog opened
	 * from it therefore remembers that button, and returns focus there too.
	 */
	let {
		label,
		actions = [],
		primary,
		menuTestId
	}: {
		/** Names the row, for the button and the menu it opens: "Actions for Billing". */
		label: string;
		actions?: RowAction[];
		primary?: RowPrimaryAction;
		menuTestId?: string;
	} = $props();
</script>

<span class="inline-flex shrink-0 items-center justify-end gap-1" data-slot="row-actions">
	{#if primary}
		{@const Icon = primary.icon}
		<Button variant="ghost" size="icon-xs" class="text-muted-foreground" aria-label={primary.label} title={primary.label} disabled={primary.disabled} onclick={primary.onclick}>
			<Icon aria-hidden="true" />
		</Button>
	{/if}
	{#if actions.length > 0}
		<Dropdown.Root>
			<Dropdown.Trigger>
				{#snippet child({ props })}
					<Button {...props} variant="ghost" size="icon-xs" class="text-muted-foreground" aria-label={label} title={label} data-testid={menuTestId}>
						<Ellipsis aria-hidden="true" />
					</Button>
				{/snippet}
			</Dropdown.Trigger>
			<Dropdown.Content align="end" class="w-auto min-w-40" aria-label={label}>
				{#each actions as action, index (action.label)}
					{#if action.destructive && index > 0}<Dropdown.Separator />{/if}
					<Dropdown.Item
						variant={action.destructive ? 'destructive' : 'default'}
						class={action.destructive ? 'data-[variant=destructive]:text-popover-foreground' : undefined}
						disabled={action.disabled}
						onSelect={action.onSelect}
					>
						{action.label}
					</Dropdown.Item>
				{/each}
			</Dropdown.Content>
		</Dropdown.Root>
	{/if}
</span>
