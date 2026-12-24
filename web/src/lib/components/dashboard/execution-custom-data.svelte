<script lang="ts">
	import * as m from '#lib/paraglide/messages.js';
	import { buildExecutionSearch, NO_EXECUTION_FILTERS } from '#lib/dashboard/execution-list.js';

	/**
	 * The labels of a run (its custom data), from an Execution Data node or from
	 * the host that started it, as `key: value` chips in key order: the first
	 * few, then how many more.
	 *
	 * In a list row the chips are display-only spans, because the row opens
	 * the run and a link inside it would compete with that. With `linked` —
	 * the run's own page — each chip is a link to the executions list
	 * filtered by that pair, which is how a run tagged with a customer leads
	 * to that customer's other runs.
	 */
	let {
		data,
		limit = Infinity,
		linked = false
	}: { data: Readonly<Record<string, string>> | null | undefined; limit?: number; linked?: boolean } = $props();

	const pairs = $derived(
		Object.entries(data ?? {}).sort(([left], [right]) => (left < right ? -1 : left > right ? 1 : 0))
	);
	const shown = $derived(pairs.slice(0, limit));
	const hidden = $derived(pairs.slice(limit));

	function filterHref(key: string, value: string): string {
		return `/executions?${buildExecutionSearch({ ...NO_EXECUTION_FILTERS, customData: `${key}=${value}` })}`;
	}
</script>

{#if pairs.length > 0}
	<span class="flex min-w-0 flex-wrap items-center gap-1" data-testid="execution-custom-data">
		<span class="sr-only">{m.executions_custom_data()}{' '}</span>
		{#each shown as [key, value] (key)}
			{#if linked}
				<a
					href={filterHref(key, value)}
					title={m.executions_custom_data_filter_by({ key, value })}
					class="max-w-64 truncate rounded border border-border bg-muted/40 px-1 font-mono text-2xs text-muted-foreground underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
					data-testid="custom-data-pair"><span class="text-foreground">{key}</span>: {value}</a
				>
			{:else}
				<span
					class="max-w-40 truncate rounded border border-border bg-muted/40 px-1 font-mono text-2xs text-muted-foreground"
					title={`${key}: ${value}`}
					data-testid="custom-data-pair"><span class="text-foreground">{key}</span>: {value}</span
				>
			{/if}
		{/each}
		{#if hidden.length > 0}
			<span
				class="shrink-0 rounded border border-border bg-muted/40 px-1 text-2xs text-muted-foreground"
				title={hidden.map(([key, value]) => `${key}: ${value}`).join(', ')}
				>{m.executions_custom_data_more({ count: hidden.length })}</span
			>
		{/if}
	</span>
{/if}
