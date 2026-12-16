<script lang="ts">
	import CanvasSkeleton from '#lib/components/workflow-editor/canvas-skeleton.svelte';
	import * as m from '#lib/paraglide/messages.js';
	import { railWidth } from '#lib/workflow-editor/rail-width.svelte.js';

	/**
	 * An execution before its record arrives, drawn box for box like the
	 * loaded execution-detail.svelte and execution-trace.svelte:
	 * - the heading block: a 28 px row (`h-7`, the height of the Retry button
	 *   beside the title and status badge), the run id and the workflow link
	 *   as 16 px lines (`text-xs`), and the Debug in editor button (`mt-2`,
	 *   28 px) a finished run shows; beside it the three started / duration /
	 *   trigger figures;
	 * - the trace grid with the same classes as the loaded one: the canvas box
	 *   at 34 rem (the viewport less 13 rem on large screens) and the node
	 *   rail at the user's own rail width, read from the same store.
	 *
	 * Its root has the detail's own column and gap, so it slots into the
	 * detail's wrapper in place of the content.
	 */
</script>

<div data-testid="execution-detail-skeleton" aria-busy="true" class="flex min-w-0 flex-col gap-3">
	<p role="status" class="sr-only">{m.executions_loading_execution()}</p>
	<div aria-hidden="true" class="flex flex-wrap items-start justify-between gap-3">
		<div class="min-w-0">
			<div class="flex h-7 items-center gap-2">
				<span class="kf-skeleton block h-5 w-24 rounded-sm"></span>
				<span class="kf-skeleton block h-5 w-16 rounded-full"></span>
				<span class="kf-skeleton block h-7 w-20 rounded-md"></span>
			</div>
			<span class="kf-skeleton mt-1 block h-4 w-56 rounded-sm"></span>
			<span class="kf-skeleton mt-1 block h-4 w-40 rounded-sm"></span>
			<span class="kf-skeleton mt-2 block h-7 w-32 rounded-md"></span>
		</div>
		<div class="grid grid-cols-3 gap-x-6 gap-y-1">
			{#each [0, 1, 2] as figure (figure)}
				<div>
					<span class="kf-skeleton block h-4 w-12 rounded-sm"></span>
					<span class="kf-skeleton mt-1 block h-5 w-24 rounded-sm"></span>
				</div>
			{/each}
		</div>
	</div>

	<div aria-hidden="true" class="grid gap-3 lg:grid-cols-[minmax(0,1fr)_var(--rail)]" style="--rail: {railWidth.px}px">
		<div class="flex h-[34rem] flex-col overflow-hidden rounded-lg border border-border lg:h-[calc(100dvh-13rem)] lg:min-h-[34rem]">
			<CanvasSkeleton class="min-h-0 flex-1" />
		</div>
		<div class="relative min-h-0 overflow-hidden rounded-lg border border-border">
			<!-- The rail's "select a step" hint: one 24 px line in 24 px of padding. -->
			<div class="grid h-full place-items-center p-6">
				<span class="kf-skeleton block h-6 w-48 rounded-sm"></span>
			</div>
		</div>
	</div>
</div>
