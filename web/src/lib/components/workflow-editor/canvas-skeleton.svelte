<script lang="ts">
	import type { Snippet } from 'svelte';

	import { cn } from '#lib/utils.js';

	/**
	 * A canvas that has not loaded yet: the canvas surface and its dot grid,
	 * with three faint step tiles wired in a row where the fitted graph will
	 * land. It stands in for the editor's canvas and for an execution's graph,
	 * filling whatever box the loaded canvas fills, so the swap moves nothing.
	 *
	 * The tiles are skeleton blocks (`kf-skeleton`, app.css); the wires are
	 * plain border lines, since a sheen on a 1 px line reads as flicker.
	 */
	let {
		label,
		testid,
		class: className,
		children
	}: {
		/** Said to assistive technology in place of the picture; omitted where an outer skeleton already says it. */
		label?: string;
		testid?: string;
		class?: string;
		/** Anything else the loaded canvas floats over its surface, such as the Execute button's place. */
		children?: Snippet;
	} = $props();
</script>

<div
	data-testid={testid}
	aria-busy={label ? 'true' : undefined}
	class={cn('relative overflow-hidden bg-(--kf-canvas)', className)}
	style="background-image: radial-gradient(var(--kf-grid-dot) 0.75px, transparent 0.75px); background-size: 16px 16px;"
>
	{#if label}<p role="status" class="sr-only">{label}</p>{/if}
	<div aria-hidden="true" class="absolute inset-0 grid place-items-center">
		<div class="flex items-start">
			{#each [0, 1, 2] as tile (tile)}
				{#if tile > 0}<span class="mt-8 h-px w-12 shrink-0 bg-border"></span>{/if}
				<span class="flex flex-col items-center gap-2">
					<span class="kf-skeleton block size-(--kf-node-size) rounded-(--kf-radius-md)"></span>
					<span class="kf-skeleton block h-3 w-16 rounded-sm"></span>
				</span>
			{/each}
		</div>
	</div>
	{@render children?.()}
</div>
