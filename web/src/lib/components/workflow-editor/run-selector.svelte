<script lang="ts">
	import ChevronLeft from '@lucide/svelte/icons/chevron-left';
	import ChevronRight from '@lucide/svelte/icons/chevron-right';

	import * as m from '$lib/paraglide/messages.js';

	/**
	 * "Run 2 of 5": steps through the runs of one node.
	 *
	 * A loop body ran once per iteration, and this is the only way back to what
	 * the earlier ones carried (BUG-0xv7bg). Shared by the execution page's
	 * inspector and the editor's "Last run" section.
	 */
	let { name, index, total, onSelect }: { name: string; index: number; total: number; onSelect: (index: number) => void } = $props();

	const stepClass =
		'grid size-6 place-items-center rounded-md border border-border text-muted-foreground transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring disabled:pointer-events-none disabled:opacity-40';
</script>

<div class="flex items-center gap-1" role="group" aria-label={m.executions_run_selector_aria({ name })}>
	<button type="button" class={stepClass} aria-label={m.executions_previous_run()} disabled={index <= 0} onclick={() => onSelect(Math.max(0, index - 1))}>
		<ChevronLeft aria-hidden="true" class="size-3.5" />
	</button>
	<span class="min-w-24 text-center text-xs text-muted-foreground">{m.executions_run_of({ n: index + 1, total })}</span>
	<button type="button" class={stepClass} aria-label={m.executions_next_run()} disabled={index >= total - 1} onclick={() => onSelect(Math.min(total - 1, index + 1))}>
		<ChevronRight aria-hidden="true" class="size-3.5" />
	</button>
</div>
