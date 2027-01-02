<script lang="ts">
	import type { EndpointRequestGapResource, EndpointRequestResource } from '#lib/api/generated/models/index.js';
	import { StatusBadge } from '#lib/components/ui/status-badge/index.js';
	import { exactly, when } from '#lib/dashboard/when.js';
	import { formatDuration, statusFamily, withGaps } from '#lib/endpoints/monitor.js';
	import { dateLocale } from '#lib/i18n/date-locale.js';
	import * as m from '#lib/paraglide/messages.js';

	/**
	 * The newest requests, with a line of its own where some are missing: they
	 * were answered while the database did not keep up. Left out of the list
	 * without a word, they would read as requests that never came. With neither
	 * it says that nothing matches, or that nothing came yet when no filter is
	 * on (`filtered`).
	 */
	let { requests, gaps, busy = false, filtered = false }: { requests: EndpointRequestResource[]; gaps: EndpointRequestGapResource[]; busy?: boolean; filtered?: boolean } = $props();

	const lines = $derived(withGaps(requests, gaps));
</script>

{#if lines.length === 0}
	<p class="mt-2 text-xs text-muted-foreground">{filtered ? m.endpoints_requests_none() : m.endpoints_requests_none_yet()}</p>
{:else}
	<ul aria-busy={busy} class="mt-2 divide-y divide-border overflow-hidden rounded-lg border border-border" data-testid="api-requests">
		{#each lines as { key, request, gap } (key)}
			{#if gap}
				<li class="flex flex-wrap items-center gap-x-3 gap-y-1 bg-muted/40 px-3 py-2 text-xs text-muted-foreground" data-testid="api-gap">
					<span class="min-w-0 flex-1">{m.endpoints_gap({ count: gap.requests.toLocaleString(dateLocale()) })}</span>
					<span class="tabular-nums" title={`${exactly(gap.from)} – ${exactly(gap.to)}`}>{when(gap.from)}</span>
				</li>
			{:else if request}
				<li class="flex min-h-(--kf-row-h-2line) flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2 text-xs">
					<StatusBadge status={statusFamily(request.status)} label={String(request.status)} />
					<!-- On a phone the path has the first line to itself. -->
					<span class="order-first min-w-0 basis-full truncate font-mono sm:order-none sm:flex-1" title={`${request.method} ${request.pattern}`}>
						<span class="font-semibold">{request.method}</span>
						{request.pattern}
					</span>
					<span class="tabular-nums">{formatDuration(request.durationMs)}</span>
					{#if request.keyPrefix}
						<span class="font-mono text-muted-foreground">{m.endpoints_request_key({ prefix: request.keyPrefix })}</span>
					{/if}
					<span class="tabular-nums text-muted-foreground" title={exactly(request.at)}>{when(request.at)}</span>
					{#if request.executionId}
						<a class="text-(--kf-accent-text) underline underline-offset-2" href={`/executions/${request.executionId}`}>{m.endpoints_request_run()}</a>
					{:else}
						<span class="text-muted-foreground">{m.endpoints_request_no_run()}</span>
					{/if}
				</li>
			{/if}
		{/each}
	</ul>
{/if}
