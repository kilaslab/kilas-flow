<script lang="ts">
	import TriangleAlert from '@lucide/svelte/icons/triangle-alert';

	import * as m from '#lib/paraglide/messages.js';
	import { cn } from '#lib/utils.js';
	import type { RunWarning } from '#lib/workflow-editor/execution.js';
	import { localizeServerMessage } from '#lib/workflow-editor/server-messages.js';

	/**
	 * What a run that succeeded still wants looked at, one line a step.
	 *
	 * The editor shows it under "Run succeeded" and the run's own page above
	 * its canvas, so a row saved without the fields that did not fit is not
	 * found out from the empty row.
	 */
	let {
		warnings,
		nodes,
		onSelect,
		class: className
	}: {
		warnings: RunWarning[];
		nodes: readonly { id: string; name: string }[] | null | undefined;
		onSelect: (nodeID: string) => void;
		class?: string;
	} = $props();

	const nameOf = $derived(new Map((nodes ?? []).map((node) => [node.id, node.name])));
</script>

{#if warnings.length > 0}
	<ul aria-label={m.editor_run_warnings_aria()} data-testid="run-warnings" class={cn('shrink-0 divide-y divide-warning/20 border-warning/30 bg-warning/10 text-xs', className)}>
		{#each warnings as warning, index (`${warning.nodeID}-${index}`)}
			<li>
				<button type="button" class="flex w-full items-start gap-2 px-3 py-1 text-left focus-visible:outline-2 focus-visible:-outline-offset-2" onclick={() => onSelect(warning.nodeID)}>
					<TriangleAlert aria-hidden="true" class="size-4 shrink-0 text-warning" />
					<span class="min-w-0 break-words"><span class="font-medium">{nameOf.get(warning.nodeID) ?? warning.nodeID}:</span> {localizeServerMessage(warning.text)}</span>
				</button>
			</li>
		{/each}
	</ul>
{/if}
