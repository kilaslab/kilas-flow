<script lang="ts">
	import type { Component, Snippet } from 'svelte';

	import { cn } from '#lib/utils.js';

	/*
	 * The one empty state (FEAT-3ykb4v AC4): a glyph chip, a title and a line
	 * of what to do, and at most one action. Every list that can come back
	 * empty uses it, on its own page or inside a panel (compact), so "nothing
	 * here" reads the same everywhere. The body is --kf-fg-muted, which the
	 * contrast tests hold at 4.5:1 on every reading surface.
	 */
	let {
		icon: Icon,
		title,
		body,
		action,
		compact = false,
		class: className,
		...rest
	}: {
		icon?: Component;
		title: string;
		body?: string;
		action?: Snippet;
		/** Inside a panel: no frame, less height, left-aligned. */
		compact?: boolean;
		class?: string;
		[key: `data-${string}`]: string | undefined;
	} = $props();
</script>

<div
	class={cn(
		compact ? 'px-3 py-4' : 'grid min-h-56 place-items-center rounded-lg border border-dashed border-border px-6 py-10 text-center',
		className
	)}
	{...rest}
>
	<div class={compact ? '' : 'max-w-xs'}>
		{#if Icon}
			<div aria-hidden="true" class={cn('grid size-8 place-items-center rounded-lg bg-accent text-accent-foreground', compact ? 'mb-2' : 'mx-auto mb-3')}><Icon class="size-4" /></div>
		{/if}
		<h2 class="text-sm font-semibold tracking-tight">{title}</h2>
		{#if body}<p class="mt-1 text-xs leading-5 text-(--kf-fg-muted)">{body}</p>{/if}
		{@render action?.()}
	</div>
</div>
