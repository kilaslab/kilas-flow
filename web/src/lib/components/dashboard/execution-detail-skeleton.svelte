<script lang="ts">
	import CanvasSkeleton from '#lib/components/workflow-editor/canvas-skeleton.svelte';
	import * as m from '#lib/paraglide/messages.js';
	import { cn } from '#lib/utils.js';
	import { railWidth } from '#lib/workflow-editor/rail-width.svelte.js';

	/**
	 * An execution before its record arrives, drawn box for box like the
	 * loaded execution-detail.svelte and execution-trace.svelte:
	 * - the title as a 28 px line, the status and figures as a 20 px one, and
	 *   the 28 px action buttons beside them;
	 * - the trace grid with the same classes as the loaded one: the canvas box
	 *   and the node rail at the user's own rail width, read from the same
	 *   store. On the run's own page it fills what the header leaves; in a
	 *   `pane` it has the trace's own height.
	 *
	 * Its root has the detail's own column and gap, so it slots into the
	 * detail's wrapper in place of the content.
	 */
	let { pane = false }: { pane?: boolean } = $props();
</script>

<div data-testid="execution-detail-skeleton" aria-busy="true" class="flex min-w-0 flex-col gap-3 {pane ? '' : 'min-h-0 flex-1'}">
	<p role="status" class="sr-only">{m.executions_loading_execution()}</p>
	<div aria-hidden="true" class="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
		<div class="min-w-0 flex-1 basis-80">
			<div class="flex h-7 items-center"><span class="kf-skeleton block h-5 w-48 rounded-sm"></span></div>
			<div class="mt-1 flex h-5 items-center gap-4">
				<span class="kf-skeleton block h-5 w-20 rounded-full"></span>
				<span class="kf-skeleton block h-4 w-72 max-w-full rounded-sm"></span>
			</div>
		</div>
		<div class="flex gap-2">
			<span class="kf-skeleton block h-7 w-28 rounded-md"></span>
			<span class="kf-skeleton block h-7 w-20 rounded-md"></span>
		</div>
	</div>

	<div aria-hidden="true" class={cn('grid gap-3 lg:grid-cols-[minmax(0,1fr)_var(--rail)]', !pane && 'lg:min-h-80 lg:flex-1 lg:grid-rows-[minmax(0,1fr)]')} style="--rail: {railWidth.px}px">
		<div class={cn('flex h-[34rem] flex-col overflow-hidden rounded-lg border border-border lg:h-[calc(100dvh-13rem)] lg:min-h-[34rem]', !pane && 'lg:h-full lg:min-h-0')}>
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
