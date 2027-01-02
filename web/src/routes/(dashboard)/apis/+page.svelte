<script lang="ts">
	import Braces from '@lucide/svelte/icons/braces';
	import Copy from '@lucide/svelte/icons/copy';
	import KeyRound from '@lucide/svelte/icons/key-round';
	import ExternalLink from '@lucide/svelte/icons/external-link';
	import RefreshCw from '@lucide/svelte/icons/refresh-cw';

	import { page } from '$app/state';
	import { keepPreviousData } from '@tanstack/svelte-query';

	import { createGetEndpointStats, createListEndpoints, listEndpointRequests, type listEndpointsResponse } from '#lib/api/generated/endpoints/endpoints.js';
	import type {
		EndpointListResource,
		EndpointRequestGapResource,
		EndpointRequestResource,
		EndpointStatsListResource,
		ListEndpointsEnvironment,
		GetEndpointStatsWindow,
		ListEndpointRequestsOutcome
	} from '#lib/api/generated/models/index.js';
	import ListStates from '#lib/components/dashboard/list-states.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { PageHeader } from '#lib/components/ui/page-header/index.js';
	import * as Table from '#lib/components/ui/table/index.js';
	import EndpointHost from '#lib/endpoints/endpoint-host.svelte';
	import EndpointKeys from '#lib/endpoints/endpoint-keys.svelte';
	import { errorShare, formatDuration, mergeRoutes, routeKey, type RouteRow } from '#lib/endpoints/monitor.js';
	import RequestLog from '#lib/endpoints/request-log.svelte';
	import StatsNotes from '#lib/endpoints/stats-notes.svelte';
	import * as m from '#lib/paraglide/messages.js';
	import { copyToClipboard } from '#lib/clipboard.js';
	import { exactly, when } from '#lib/dashboard/when.js';
	import { absoluteWebhookURL } from '#lib/workflow-editor/webhook-address.js';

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

	// Which side of the API the page shows. A link to the staging side names
	// it in the address, as the editor's staging panel does.
	let side = $state<ListEndpointsEnvironment>(page.url.searchParams.get('environment') === 'staging' ? 'staging' : 'production');
	const listed = {
		refetchOnMount: 'always' as const,
		select: (response: listEndpointsResponse) => {
			if (response.status !== 200) throw new Error(m.endpoints_error());
			return response.data;
		}
	};
	const production = createListEndpoints<EndpointListResource>(() => ({ environment: 'production' }), () => ({ query: listed }));
	const staging = createListEndpoints<EndpointListResource>(() => ({ environment: 'staging' }), () => ({ query: listed }));
	const endpoints = $derived(side === 'staging' ? staging : production);
	// A workspace with nothing on staging has one API, and nothing to choose.
	const hasStaging = $derived(side === 'staging' || (staging.data?.items ?? []).length > 0);
	const stats = createGetEndpointStats<EndpointStatsListResource>(
		() => ({ window: period, environment: side }),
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

	// The server gives the workspace's own domain or the API host whole, or /endpoints/<handle>
	// with no host; the latter is reached at the origin this page came from.
	const origin = globalThis.location?.origin ?? '';
	const baseURL = $derived(endpoints.data?.baseUrl ? absoluteWebhookURL(endpoints.data.baseUrl, origin) : '');
	const urlOf = (url: string) => absoluteWebhookURL(url, origin);

	// The request list pages by a cursor, newest first. A change of filter starts it
	// again; an answer for a filter that has since changed is dropped.
	let requests = $state<EndpointRequestResource[]>([]);
	let gaps = $state<EndpointRequestGapResource[]>([]);
	let next = $state<string | null>(null);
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
				environment: side,
				...(outcome ? { outcome } : {}),
				...(route ? { method: route.method, pattern: route.pattern } : {}),
				...(more && next !== null ? { before: next } : {})
			});
			if (mine !== generation) return;
			if (response.status !== 200) throw new Error(m.endpoints_error());
			const items = response.data.items ?? [];
			const missing = response.data.gaps ?? [];
			requests = more ? [...requests, ...items] : items;
			gaps = more ? [...gaps, ...missing] : missing;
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
		void side;
		void outcome;
		void route;
		void loadRequests(false);
	});

	function show(next: ListEndpointsEnvironment) {
		if (next === side) return;
		side = next;
		route = null;
		requests = [];
		gaps = [];
	}

	function refresh() {
		void production.refetch();
		void staging.refetch();
		void stats.refetch();
		void loadRequests(false);
	}

	function pick(row: RouteRow) {
		const same = route && routeKey(route.method, route.pattern) === routeKey(row.method, row.pattern);
		route = same ? null : { method: row.method, pattern: row.pattern };
	}

	let keys = $state<EndpointKeys>();
	let keyless = $state(0);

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

	{#if hasStaging}
		<div role="group" aria-label={m.endpoints_side_label()} class="mt-4 inline-flex flex-wrap gap-1 rounded-lg border border-border bg-card p-1" data-testid="api-side">
			<button type="button" class={segment} aria-pressed={side === 'production'} onclick={() => show('production')}>{m.staging_production()}</button>
			<button type="button" class={segment} aria-pressed={side === 'staging'} onclick={() => show('staging')}>{m.staging_title()}</button>
		</div>
	{/if}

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
			emptyTitle={side === 'staging' ? m.endpoints_empty_staging_title() : m.endpoints_empty_title()}
			emptyBody={side === 'staging' ? m.endpoints_empty_staging_body() : m.endpoints_empty_body()}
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
					<StatsNotes sampled={stats.data?.sampled ?? false} missing={stats.data?.missing ?? 0} />
					{#if baseURL}
						<div class="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 rounded-xl border border-border bg-card px-3 py-2" data-testid="api-base-url">
							<span class="basis-full text-xs text-muted-foreground sm:basis-auto">{m.endpoints_base_url()}</span>
							<code class="min-w-0 basis-full truncate font-mono text-xs select-all sm:flex-1 sm:basis-0" title={baseURL}>{baseURL}</code>
							<div class="flex shrink-0 items-center gap-1">
								<Button variant="outline" size="xs" aria-label={m.endpoints_copy_base_url()} onclick={() => void copyToClipboard(baseURL, m.endpoints_url_copied())}>
									<Copy aria-hidden="true" />{m.settings_copy()}
								</Button>
								<!-- The domain is the workspace's, and its reference describes production. -->
								{#if side === 'production'}
									<EndpointHost host={endpoints.data?.host ?? ''} onChanged={() => Promise.all([production.refetch(), staging.refetch()])} />
									<Button variant="ghost" size="xs" href="/api/v1/endpoints/docs" target="_blank" rel="noopener">
										<ExternalLink aria-hidden="true" />{m.endpoints_reference()}
									</Button>
								{/if}
							</div>
						</div>
					{/if}
					{#if keyless > 0}
						<div class="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 rounded-xl border border-(--kf-warning)/30 bg-(--kf-warning-subtle) px-3 py-2 text-xs" data-testid="api-keyless">
							<p class="min-w-0 flex-1 basis-60">{m.endpoints_keyless()}</p>
							<Button variant="outline" size="xs" onclick={() => keys?.openCreate()}>
								<KeyRound aria-hidden="true" />{m.endpoints_keyless_action()}
							</Button>
						</div>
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
											<div class="flex min-w-0 items-center gap-1">
												<button
													type="button"
													class="focus-inset flex min-w-0 flex-1 items-center gap-2 rounded text-left"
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
												{#if row.url}
													{@const url = urlOf(row.url)}
													<Button
														variant="ghost"
														size="icon-xs"
														class="shrink-0 text-muted-foreground"
														aria-label={m.endpoints_copy_route_url({ route: label })}
														title={url}
														onclick={() => void copyToClipboard(url, m.endpoints_url_copied())}
													>
														<Copy aria-hidden="true" />
													</Button>
												{/if}
											</div>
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
					{/if}
					{#if requests.length === 0 && loadingRequests}
						<!-- Holds the place of the first requests, so what is under them stays put. -->
						<div class="mt-2 h-(--kf-row-h-2line) kf-skeleton rounded-lg" aria-hidden="true"></div>
					{/if}
					{#if requests.length > 0 || gaps.length > 0 || (!loadingRequests && !requestsFailed)}
						<RequestLog {requests} {gaps} busy={loadingRequests} filtered={route !== null || outcome !== ''} />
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
		<EndpointKeys bind:this={keys} bind:keyless endpoints={production.isSuccess ? (production.data?.items ?? []) : null} staging={hasStaging ? (staging.data?.items ?? []) : null} {side} />
	</div>
</section>
