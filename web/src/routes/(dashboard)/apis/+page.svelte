<script lang="ts">
	import Braces from '@lucide/svelte/icons/braces';
	import RefreshCw from '@lucide/svelte/icons/refresh-cw';

	import { keepPreviousData } from '@tanstack/svelte-query';

	import { createGetEndpointStats, createListEndpoints, listEndpointRequests } from '#lib/api/generated/endpoints/endpoints.js';
	import type {
		EndpointListResource,
		EndpointRequestResource,
		EndpointStatsListResource,
		GetEndpointStatsWindow,
		ListEndpointRequestsOutcome
	} from '#lib/api/generated/models/index.js';
	import ListStates from '#lib/components/dashboard/list-states.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { PageHeader } from '#lib/components/ui/page-header/index.js';
	import { StatusBadge } from '#lib/components/ui/status-badge/index.js';
	import * as Table from '#lib/components/ui/table/index.js';
	import EndpointKeys from '#lib/endpoints/endpoint-keys.svelte';
	import { errorShare, formatDuration, mergeRoutes, routeKey, statusFamily, type RouteRow } from '#lib/endpoints/monitor.js';
	import * as m from '#lib/paraglide/messages.js';
	import { exactly, when } from '#lib/dashboard/when.js';

	/**
	 * The API page: each route the workspace's endpoints serve, how often it
	 * was called in the period, how often it failed and how long it took, and
	 * the newest requests underneath. Every figure is the server's, from
	 * get-endpoint-stats and list-endpoint-requests for the caller's tenant;
	 * the page only joins the stats to the list of served routes, so a route
	 * nobody called still shows, as "Not called".
	 *
	 * The request log keeps no body, header, query or path value, so a row
	 * here names the route a request matched, never what the caller sent.
	 */
	const WINDOWS: { value: GetEndpointStatsWindow; label: () => string }[] = [
		{ value: '1h', label: m.endpoints_window_1h },
		{ value: '24h', label: m.endpoints_window_24h },
		{ value: '7d', label: m.endpoints_window_7d }
	];
	const OUTCOMES: { value: ListEndpointRequestsOutcome | ''; label: () => string }[] = [
		{ value: '', label: m.endpoints_outcome_all },
		{ value: 'success', label: m.endpoints_outcome_success },
		{ value: 'clientError', label: m.endpoints_outcome_client },
		{ value: 'serverError', label: m.endpoints_outcome_server }
	];
	const PAGE = 50;

	let period = $state<GetEndpointStatsWindow>('24h');
	let outcome = $state<ListEndpointRequestsOutcome | ''>('');
	let route = $state<{ method: string; pattern: string } | null>(null);

	const endpoints = createListEndpoints<EndpointListResource>(() => ({
		query: {
			refetchOnMount: 'always',
			select: (response) => {
				if (response.status !== 200) throw new Error(m.endpoints_error());
				return response.data;
			}
		}
	}));
	const stats = createGetEndpointStats<EndpointStatsListResource>(
		() => ({ window: period }),
		() => ({
			query: {
				refetchOnMount: 'always',
				// A change of period keeps the table on screen while the new
				// figures load, rather than blanking the page to a skeleton.
				placeholderData: keepPreviousData,
				select: (response) => {
					if (response.status !== 200) throw new Error(m.endpoints_error());
					return response.data;
				}
			}
		})
	);

	const routes = $derived(mergeRoutes(endpoints.data?.items ?? [], stats.data?.items ?? []));

	// The request list pages by id, newest first. A change of filter starts it
	// again; an answer for a filter that has since changed is dropped.
	let requests = $state<EndpointRequestResource[]>([]);
	let next = $state<number | null>(null);
	let loadingRequests = $state(false);
	let requestsFailed = $state(false);
	let generation = 0;

	async function loadRequests(more: boolean) {
		const mine = more ? generation : ++generation;
		loadingRequests = true;
		requestsFailed = false;
		try {
			const response = await listEndpointRequests({
				limit: PAGE,
				...(outcome ? { outcome } : {}),
				...(route ? { method: route.method, pattern: route.pattern } : {}),
				...(more && next !== null ? { before: next } : {})
			});
			if (mine !== generation) return;
			if (response.status !== 200) throw new Error(m.endpoints_error());
			const items = response.data.items ?? [];
			requests = more ? [...requests, ...items] : items;
			next = response.data.next ?? null;
		} catch {
			if (mine === generation) requestsFailed = true;
		} finally {
			if (mine === generation) loadingRequests = false;
		}
	}

	// A filter leaves fewer requests, and what is under them would jump up to
	// where the pointer is. The list keeps the height it has reached instead.
	let requestsHeight = $state(0);
	let requestsFloor = $state(0);
	$effect(() => {
		if (requestsHeight > requestsFloor) requestsFloor = requestsHeight;
	});

	$effect(() => {
		// Read the filters so the effect runs again when one changes.
		void outcome;
		void route;
		void loadRequests(false);
	});

	function refresh() {
		void endpoints.refetch();
		void stats.refetch();
		void loadRequests(false);
	}

	function pick(row: RouteRow) {
		const same = route && routeKey(route.method, route.pattern) === routeKey(row.method, row.pattern);
		route = same ? null : { method: row.method, pattern: row.pattern };
	}

	const pending = $derived(endpoints.isPending || stats.isPending);
	const failed = $derived(endpoints.isError || stats.isError);
	const segment =
		'rounded-md px-3 py-1 text-xs font-medium transition-colors duration-(--kf-dur-fast) hover:bg-(--kf-hover) aria-pressed:bg-(--kf-pressed) aria-pressed:text-foreground text-muted-foreground';
</script>

<svelte:head>
	<title>{m.endpoints_page_title()}</title>
</svelte:head>

<section class="mx-auto w-full max-w-(--kf-page-max)">
	<PageHeader title={m.nav_endpoints()}>
		{#snippet description()}
			<p class="text-xs text-muted-foreground">{m.endpoints_description()}</p>
		{/snippet}
		{#snippet actions()}
			<Button variant="outline" class="w-full sm:w-auto sm:shrink-0" disabled={stats.isFetching} onclick={refresh}>
				<RefreshCw aria-hidden="true" class={stats.isFetching ? 'animate-spin motion-reduce:animate-none' : ''} />
				{m.endpoints_refresh()}
			</Button>
		{/snippet}
	</PageHeader>

	<div class="mt-4">
		<ListStates
			label={m.nav_endpoints()}
			loading={pending}
			{failed}
			error={endpoints.error ?? stats.error}
			count={routes.length}
			rows={4}
			onRetry={refresh}
			emptyIcon={Braces}
			emptyTitle={m.endpoints_empty_title()}
			emptyBody={m.endpoints_empty_body()}
		>
			{#snippet emptyAction()}
				<Button class="mt-3" href="/app/workflows">{m.endpoints_empty_action()}</Button>
			{/snippet}
			<div class="grid grid-cols-[minmax(0,1fr)] gap-6">
				<section aria-labelledby="api-routes">
					<div class="flex flex-wrap items-center justify-between gap-2">
						<h2 id="api-routes" class="text-sm font-semibold">{m.endpoints_routes_heading()}</h2>
						<div role="group" aria-label={m.endpoints_window_label()} class="flex flex-wrap gap-1 rounded-lg border border-border bg-card p-1" data-testid="api-window">
							{#each WINDOWS as option (option.value)}
								<button type="button" class={segment} aria-pressed={period === option.value} onclick={() => (period = option.value)}>
									{option.label()}
								</button>
							{/each}
						</div>
					</div>
					{#if stats.data?.sampled}
						<p class="mt-1 text-xs text-muted-foreground">{m.endpoints_sampled()}</p>
					{/if}
					<div class="mt-2 overflow-x-auto rounded-xl border border-border bg-card">
						<Table.Root class="min-w-[40rem]" data-testid="api-routes">
							<Table.Header class="[&_th]:h-7 [&_th]:px-3 [&_th]:text-xs [&_th]:font-medium [&_th]:text-muted-foreground">
								<Table.Row class="hover:bg-transparent">
									<Table.Head scope="col" class="w-full">{m.endpoints_column_route()}</Table.Head>
									<Table.Head scope="col" class="text-right">{m.endpoints_column_requests()}</Table.Head>
									<Table.Head scope="col" class="text-right">{m.endpoints_column_errors()}</Table.Head>
									<Table.Head scope="col" class="text-right">{m.endpoints_column_latency()}</Table.Head>
									<Table.Head scope="col">{m.endpoints_column_last()}</Table.Head>
								</Table.Row>
							</Table.Header>
							<Table.Body>
								{#each routes as row (routeKey(row.method, row.pattern))}
									{@const label = `${row.method} ${row.pattern}`}
									{@const chosen = route !== null && routeKey(route.method, route.pattern) === routeKey(row.method, row.pattern)}
									<Table.Row class="[&_td]:px-3 [&_td]:py-2 {chosen ? 'bg-(--kf-pressed)' : ''}">
										<Table.Cell class="max-w-0">
											<button
												type="button"
												class="focus-inset flex w-full min-w-0 items-center gap-2 rounded text-left"
												aria-pressed={chosen}
												title={m.endpoints_show_requests({ route: label })}
												onclick={() => pick(row)}
											>
												<span class="w-14 shrink-0 font-mono text-(length:--kf-text-2xs) font-semibold">{row.method}</span>
												<span class="truncate font-mono text-xs" title={row.pattern}>{row.pattern}</span>
												{#if !row.live}
													<span class="shrink-0 text-(length:--kf-text-2xs) text-muted-foreground">{m.endpoints_not_served()}</span>
												{/if}
											</button>
										</Table.Cell>
										{#if row.stats}
											{@const share = errorShare(row.stats)}
											<Table.Cell class="text-right tabular-nums">{row.stats.requests}</Table.Cell>
											<Table.Cell class="text-right tabular-nums" title={m.endpoints_errors_detail({ client: row.stats.clientErrors, server: row.stats.serverErrors })}>
												<span class={row.stats.serverErrors > 0 ? 'text-destructive' : ''}>{share}%</span>
												<span class="block text-(length:--kf-text-2xs) text-muted-foreground">{m.endpoints_errors_detail({ client: row.stats.clientErrors, server: row.stats.serverErrors })}</span>
											</Table.Cell>
											<Table.Cell class="text-right whitespace-nowrap tabular-nums">{formatDuration(row.stats.p50Ms)} / {formatDuration(row.stats.p95Ms)}</Table.Cell>
											<Table.Cell class="whitespace-nowrap text-xs text-muted-foreground tabular-nums" title={exactly(row.stats.lastAt)}>{when(row.stats.lastAt)}</Table.Cell>
										{:else}
											<Table.Cell colspan={4} class="text-xs text-muted-foreground">{m.endpoints_not_called()}</Table.Cell>
										{/if}
									</Table.Row>
								{/each}
							</Table.Body>
						</Table.Root>
					</div>
				</section>

				<section aria-labelledby="api-requests">
					<div class="flex flex-wrap items-center justify-between gap-2">
						<div class="min-w-0">
							<h2 id="api-requests" class="text-sm font-semibold">{m.endpoints_requests_heading()}</h2>
							{#if !route}
								<!-- The line is always there, so picking a route moves nothing. -->
								<p class="text-xs text-muted-foreground">{m.endpoints_requests_showing_all()}</p>
							{:else}
								<p class="text-xs text-muted-foreground">
									{m.endpoints_requests_for({ route: `${route.method} ${route.pattern}` })} ·
									<button type="button" class="text-(--kf-accent-text) underline underline-offset-2" onclick={() => (route = null)}>{m.endpoints_requests_all_routes()}</button>
								</p>
							{/if}
						</div>
						<div role="group" aria-label={m.endpoints_outcome_label()} class="flex flex-wrap gap-1 rounded-lg border border-border bg-card p-1" data-testid="api-outcome">
							{#each OUTCOMES as option (option.value)}
								<button type="button" class={segment} aria-pressed={outcome === option.value} onclick={() => (outcome = option.value)}>
									{option.label()}
								</button>
							{/each}
						</div>
					</div>
					<div bind:clientHeight={requestsHeight} style:min-height={requestsFloor ? `${requestsFloor}px` : undefined}>
					{#if requestsFailed}
						<p class="mt-2 text-xs text-destructive" role="alert">
							{m.endpoints_error()}
							<button type="button" class="ml-1 underline underline-offset-2" onclick={() => void loadRequests(requests.length > 0)}>{m.endpoints_refresh()}</button>
						</p>
					{:else if requests.length === 0 && !loadingRequests}
						<p class="mt-2 text-xs text-muted-foreground">{m.endpoints_requests_none()}</p>
					{/if}
					{#if requests.length === 0 && loadingRequests}
						<!-- Holds the place of the first requests, so what is under them stays put. -->
						<div class="mt-2 h-(--kf-row-h-2line) kf-skeleton rounded-lg" aria-hidden="true"></div>
					{/if}
					{#if requests.length > 0}
						<ul aria-busy={loadingRequests} class="mt-2 divide-y divide-border overflow-hidden rounded-lg border border-border" data-testid="api-requests">
							{#each requests as request (request.id)}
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
							{/each}
						</ul>
					{/if}
					{#if next !== null}
						<Button variant="outline" class="mt-2" disabled={loadingRequests} onclick={() => void loadRequests(true)}>
							{loadingRequests ? m.endpoints_loading_more() : m.endpoints_load_more()}
						</Button>
					{/if}
					</div>
				</section>
			</div>
		</ListStates>
	</div>

	<div class="mt-6">
		<EndpointKeys endpoints={endpoints.isSuccess ? (endpoints.data?.items ?? []) : null} />
	</div>
</section>
