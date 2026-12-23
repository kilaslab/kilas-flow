<script lang="ts">
	import { dateLocale } from '#lib/i18n/date-locale.js';
	import * as m from '#lib/paraglide/messages.js';
	import { MAX_CALLS_PER_NODE, type AiLog, type CallGroup } from '#lib/workflow-editor/ai-log.svelte.js';

	import AiCallDetail from './ai-call-detail.svelte';
	import AiLogTree from './ai-log-tree.svelte';

	/**
	 * Calls on one side, the selected call's detail on the other.
	 *
	 * The logs panel under a canvas lays the two side by side; the inspector's
	 * rail is too narrow for that and stacks them.
	 */
	let { log, groups, layout = 'split' }: { log: AiLog; groups: CallGroup[]; layout?: 'split' | 'stack' } = $props();

	let picked = $state<string | null>(null);
	// The first call is shown until another is picked, so the detail is never
	// an instruction to click something while calls are on screen.
	const first = $derived(groups.find((group) => group.roots.length > 0)?.roots[0] ?? null);
	const selected = $derived(picked && log.calls.has(picked) && groups.some((group) => !group.flat || group.roots.includes(picked!)) ? picked : first);
	const call = $derived(selected ? log.calls.get(selected) : undefined);
</script>

<div class={layout === 'split' ? 'grid h-full min-h-0 grid-rows-[minmax(0,1fr)_minmax(0,1fr)] md:grid-cols-[minmax(15rem,2fr)_minmax(0,3fr)] md:grid-rows-1' : 'flex flex-col gap-3'}>
	<div class={layout === 'split' ? 'min-h-0 overflow-y-auto border-b border-border py-1 md:border-r md:border-b-0' : 'max-h-56 overflow-y-auto rounded-(--kf-radius-sm) border border-border py-1'}>
		{#each groups as group (group.key)}
			{#if groups.length > 1}
				<p class="truncate px-2 pt-1 text-xs text-muted-foreground">{group.name}</p>
			{/if}
			<AiLogTree {log} roots={group.roots} flat={group.flat} label={m.executions_ai_tree_aria({ name: group.name })} bind:selected={() => selected, (id) => (picked = id)} />
			{#if group.dropped}
				<p data-testid="ai-calls-dropped" class="px-2 py-1 text-xs leading-5 text-muted-foreground">
					{m.executions_ai_dropped_calls({ count: group.dropped.toLocaleString(dateLocale()), limit: MAX_CALLS_PER_NODE.toLocaleString(dateLocale()) })}
				</p>
			{/if}
		{/each}
	</div>
	<!-- Scrolls on its own, so the keyboard has to be able to get to it. -->
	<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
	<div class={layout === 'split' ? 'focus-inset min-h-0 overflow-y-auto p-3' : ''} tabindex={layout === 'split' ? 0 : undefined} role="region" aria-label={call ? m.executions_ai_detail_aria({ name: call.name }) : m.executions_ai_logs()}>
		{#if call}
			<!-- One node's calls stand under that node's heading; a run's stand on their own. -->
			<AiCallDetail {call} level={groups.some((group) => group.flat) ? 3 : 2} />
		{:else}
			<p class="text-xs leading-5 text-muted-foreground">{m.executions_ai_select_call()}</p>
		{/if}
	</div>
</div>
