<script lang="ts">
	import TriangleAlert from '@lucide/svelte/icons/triangle-alert';

	import type { ExecutionNodeRunResource } from '#lib/api/generated/models/index.js';
	import { runWarnings } from '#lib/workflow-editor/execution.js';

	/**
	 * What a step that succeeded still has to say, such as a data table that
	 * found no column for anything it was given, or a Code step's own
	 * console.warn. All a step printed is in the execution's Console tab.
	 */
	let { run }: { run: ExecutionNodeRunResource } = $props();

	const warnings = $derived(runWarnings(run));
</script>

{#each warnings as text, index (index)}
	<p class="flex shrink-0 items-start gap-2 rounded-lg border border-warning/40 bg-warning/5 px-3 py-2 text-xs leading-5" data-testid="run-warning">
		<TriangleAlert aria-hidden="true" class="mt-1 size-3.5 shrink-0 text-warning" />
		<span class="min-w-0 wrap-anywhere">{text}</span>
	</p>
{/each}
