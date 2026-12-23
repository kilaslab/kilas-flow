<script lang="ts">
	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import ChevronRight from '@lucide/svelte/icons/chevron-right';

	import { dateLocale } from '#lib/i18n/date-locale.js';
	import * as m from '#lib/paraglide/messages.js';
	import { rootKey, type AiLog, type CallGroup } from '#lib/workflow-editor/ai-log.svelte.js';

	import AiCallBrowser from './ai-call-browser.svelte';

	/**
	 * The AI logs panel under a canvas (FEAT-ky75b5).
	 *
	 * It lists every model and tool call the run's AI nodes made, as a tree
	 * per node, live while the run is in flight and from the stored log once
	 * it is read back. The editor and the execution page both mount it, each
	 * handing it the one log they keep for the run they show.
	 */
	let {
		log,
		nodeName,
		running = false,
		emptyText,
		open = $bindable(true)
	}: {
		log: AiLog;
		/** A node's display name by id. */
		nodeName: (id: string) => string;
		/** The run is in flight: an empty log is waiting, not empty. */
		running?: boolean;
		/** What an empty log says once the run is over. */
		emptyText: string;
		open?: boolean;
	} = $props();

	const groups = $derived<CallGroup[]>(
		log.nodeIds.map((id) => ({ key: id, name: nodeName(id), roots: log.children.get(rootKey(id)) ?? [], dropped: log.dropped.get(id) }))
	);
	const count = $derived(log.calls.size);
</script>

<section data-testid="ai-logs-panel" aria-label={m.executions_ai_logs()} class="flex min-h-0 shrink-0 flex-col border-t border-border bg-card {open ? 'h-64' : ''}">
	<button
		type="button"
		class="focus-inset flex h-7 w-full shrink-0 items-center gap-2 px-2 text-left text-xs font-medium transition-colors duration-(--kf-dur-fast) hover:bg-(--kf-hover) focus-visible:outline-2 focus-visible:outline-ring"
		aria-expanded={open}
		aria-controls="ai-logs-body"
		onclick={() => (open = !open)}
	>
		{#if open}<ChevronDown aria-hidden="true" class="size-3.5 text-muted-foreground" />{:else}<ChevronRight aria-hidden="true" class="size-3.5 text-muted-foreground" />{/if}
		<span>{m.executions_ai_logs()}</span>
		{#if count > 0}
			<span class="font-normal text-muted-foreground tabular-nums">{m.executions_ai_logs_count({ count: count.toLocaleString(dateLocale()) })}</span>
		{/if}
	</button>
	{#if open}
		<div id="ai-logs-body" class="min-h-0 flex-1 border-t border-border">
			{#if count === 0}
				<p class="grid h-full place-items-center p-4 text-center text-xs leading-5 text-muted-foreground" aria-live="polite">
					{running ? m.executions_ai_logs_waiting() : emptyText}
				</p>
			{:else}
				<AiCallBrowser {log} {groups} />
			{/if}
		</div>
	{/if}
</section>
