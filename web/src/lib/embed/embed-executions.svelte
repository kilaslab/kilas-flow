<script lang="ts">
	import { tick, untrack } from 'svelte';

	import { goto } from '$app/navigation';
	import { page as route } from '$app/state';
	import Activity from '@lucide/svelte/icons/activity';
	import RefreshCw from '@lucide/svelte/icons/refresh-cw';

	import { listExecutions } from '#lib/api/generated/executions/executions.js';
	import type { ExecutionSummary } from '#lib/api/generated/models/index.js';
	import ExecutionCustomData from '#lib/components/dashboard/execution-custom-data.svelte';
	import ListStates from '#lib/components/dashboard/list-states.svelte';
	import OptionSelect, { type OptionSelectOption } from '#lib/components/dashboard/option-select.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { StatusBadge } from '#lib/components/ui/status-badge/index.js';
	import * as Table from '#lib/components/ui/table/index.js';
	import { appendPageIfCurrent, canLoadMore, emptyPage, readPage, type CursorPage } from '#lib/dashboard/cursor-page.js';
	import { EXECUTION_STATUSES } from '#lib/dashboard/execution-list.js';
	import { failedBesideRows } from '#lib/dashboard/list-state.js';
	import { RequestGuard } from '#lib/dashboard/request-guard.js';
	import * as m from '#lib/paraglide/messages.js';
	import { EXECUTION_TRIGGERS, formatDuration, formatTimestamp, statusLabel, triggerLabel } from '#lib/workflow-editor/execution.js';
	import EmbedBrandBar from './embed-brand-bar.svelte';
	import EmbedExecutionTrace from './embed-execution-trace.svelte';
	import { embedRunsParams, embedRunsPath, parseEmbedRunFilters, parseExecutionParam, type EmbedRunFilters } from './executions';
	import { linkToHost, notifyHost } from './host-link.svelte';
	import type { EmbedSession } from './session.svelte';

	/**
	 * The session workflow's run history, inside the embed (FEAT-t58m89).
	 *
	 * Newest first, filtered by status and trigger on the server, paged by the
	 * server's cursor with "Load more". Choosing a run opens its read-only
	 * trace over the list, in this same frame and on this same route, and
	 * tells the host with `execution-selected` — a host that would rather
	 * show the run elsewhere has the id the moment it is chosen. "All runs"
	 * closes the trace and the list comes back with its filters.
	 *
	 * The filters and the open run live in the frame's query string, written
	 * with replaceState: the host first sets them through the SDK's
	 * `filters`, and a frame's navigation must not pile entries onto the host
	 * page's own back button.
	 */
	let { session }: { session: EmbedSession } = $props();

	linkToHost(() => session, 'executions', undefined, () => {
		if (pagingFailure) void loadMore();
		else if (failure !== null) void load(filters);
	});

	const filters = $derived(parseEmbedRunFilters(route.url.searchParams));
	const opened = $derived(parseExecutionParam(route.url.searchParams));

	/** Moves the frame to a state of this list, keeping the host's history clean. */
	function show(next: EmbedRunFilters, executionId: string | null = null) {
		void goto(embedRunsPath(session.workflowId, next, executionId), { replace: true, reset: false });
	}

	const statusChoices = $derived<OptionSelectOption[]>([
		{ value: '', label: m.executions_all_statuses() },
		...EXECUTION_STATUSES.map((option) => ({ value: option, label: statusLabel(option) }))
	]);
	const triggerChoices = $derived<OptionSelectOption[]>([
		{ value: '', label: m.executions_all_triggers() },
		...EXECUTION_TRIGGERS.map((option) => ({ value: option, label: triggerLabel(option) }))
	]);

	function setStatus(value: string) {
		show({ ...filters, status: value as EmbedRunFilters['status'] });
	}

	function setTrigger(value: string) {
		show({ ...filters, trigger: value as EmbedRunFilters['trigger'] });
	}

	function openRun(id: string) {
		notifyHost(session, 'execution-selected', { executionId: id });
		show(filters, id);
	}

	// Closing a trace puts focus back on the run it was opened from, once the
	// list has its rows again; a run no longer listed leaves it at the heading.
	let returnTo: string | null = null;
	let list = $state<HTMLElement | null>(null);
	let heading = $state<HTMLElement | null>(null);
	$effect(() => {
		if (opened.kind !== 'none' || loading || returnTo === null) return;
		const id = returnTo;
		returnTo = null;
		void tick().then(() => {
			const row = [...(list?.querySelectorAll<HTMLElement>('[data-execution-id]') ?? [])].find((entry) => entry.dataset.executionId === id);
			(row?.querySelector('button') ?? heading)?.focus();
		});
	});

	function closeRun() {
		returnTo = opened.kind === 'id' ? opened.id : null;
		// Until the reload below says otherwise the rows on screen are the old ones.
		loading = true;
		show(filters);
	}

	function openRow(event: MouseEvent, id: string) {
		// The row's own button carries the keyboard path; a click elsewhere on
		// the row is a pointer shortcut, unless it was a drag to copy text.
		if ((event.target as HTMLElement | null)?.closest('button, a, select, input')) return;
		if (window.getSelection()?.toString()) return;
		openRun(id);
	}

	// This list pages by cursor and filters on the server, so it drives its
	// own request state, as the dashboard's executions page does.
	const guard = new RequestGuard();
	let runs = $state<CursorPage<ExecutionSummary>>(emptyPage());
	let loading = $state(true);
	let loadingMore = $state(false);
	let failure = $state<unknown>(null);
	const pagingFailure = $derived(failedBesideRows({ loading, failed: failure !== null, count: runs.items.length }));
	const filtered = $derived(filters.status !== '' || filters.trigger !== '');

	async function load(active: EmbedRunFilters) {
		const token = guard.start();
		loading = true;
		failure = null;
		try {
			const response = await listExecutions(embedRunsParams(session.workflowId, active));
			if (response.status !== 200) throw new Error(m.executions_unexpected_execution_list());
			if (!guard.holds(token)) return;
			runs = readPage(response.data);
		} catch (cause) {
			if (!guard.holds(token)) return;
			failure = cause;
			runs = emptyPage();
			notifyHost(session, 'error', { code: 'load-failed', message: m.embed_executions_load_failed() });
		} finally {
			if (guard.holds(token)) loading = false;
		}
	}

	async function loadMore() {
		if (!canLoadMore(runs) || loadingMore) return;
		// Joins the request in flight rather than superseding it, and appends
		// only while the list still waits on the cursor it asked with.
		const token = guard.current;
		const asked = runs.nextCursor;
		loadingMore = true;
		failure = null;
		try {
			const response = await listExecutions(embedRunsParams(session.workflowId, filters, asked));
			if (response.status !== 200) throw new Error(m.executions_unexpected_execution_list());
			if (!guard.holds(token)) return;
			runs = appendPageIfCurrent(runs, asked, response.data);
		} catch (cause) {
			if (guard.holds(token)) failure = cause;
		} finally {
			loadingMore = false;
		}
	}

	// A filter change is a different list; so is coming back from a trace,
	// whose run may have finished meanwhile. While a trace is open the list
	// is not on screen and is not read. The load itself is untracked: it
	// reads the session, and a token refresh is no reason to re-read.
	$effect(() => {
		const active = filters;
		if (opened.kind !== 'none') return;
		untrack(() => void load(active));
	});
</script>

{#if opened.kind !== 'none'}
	{#key opened.kind === 'id' ? opened.id : ''}
		<EmbedExecutionTrace {session} executionId={opened.kind === 'id' ? opened.id : null} onBack={closeRun} />
	{/key}
{:else}
	<EmbedBrandBar branding={session.branding} />
	<div class="min-h-0 flex-1 overflow-y-auto p-3">
		<section bind:this={list} data-testid="embed-executions" class="flex flex-col gap-3">
			<div class="flex flex-wrap items-end gap-x-3 gap-y-2">
				<h1 bind:this={heading} tabindex="-1" class="focus-region mr-auto text-base font-semibold tracking-tight">{m.embed_executions_heading()}</h1>
				<div class="grid gap-1">
					<label for="embed-run-status" class="text-xs font-medium text-muted-foreground">{m.executions_status()}</label>
					<OptionSelect id="embed-run-status" value={filters.status} options={statusChoices} class="min-w-36" onchange={setStatus} />
				</div>
				<div class="grid gap-1">
					<label for="embed-run-trigger" class="text-xs font-medium text-muted-foreground">{m.executions_trigger()}</label>
					<OptionSelect id="embed-run-trigger" value={filters.trigger} options={triggerChoices} class="min-w-36" onchange={setTrigger} />
				</div>
				{#if filtered}
					<Button variant="ghost" onclick={() => show({ status: '', trigger: '' })}>{m.executions_clear_filters()}</Button>
				{/if}
				<Button variant="outline" onclick={() => void load(filters)} disabled={loading}>
					<RefreshCw aria-hidden="true" />
					{m.executions_refresh()}
				</Button>
			</div>

			<ListStates
				label={m.embed_executions_heading()}
				{loading}
				failed={failure !== null}
				error={failure}
				count={runs.items.length}
				rowClass="h-(--kf-row-h-table)"
				onRetry={() => void load(filters)}
				onRetryMore={() => void loadMore()}
				emptyIcon={Activity}
				emptyTitle={filtered ? m.executions_empty_filtered_title() : m.executions_empty_title()}
				emptyBody={filtered ? m.executions_empty_filtered_body() : m.embed_executions_empty_body()}
			>
				{#snippet emptyAction()}
					{#if filtered}
						<Button class="mt-3" variant="outline" onclick={() => show({ status: '', trigger: '' })}>{m.executions_clear_filters()}</Button>
					{/if}
				{/snippet}
				<div class="overflow-x-auto rounded-xl border border-border bg-card">
					<Table.Root class="min-w-[28rem]">
						<Table.Caption class="sr-only">{m.executions_table_caption()}</Table.Caption>
						<Table.Header class="[&_th]:h-7 [&_th]:px-3 [&_th]:text-xs [&_th]:font-medium [&_th]:text-muted-foreground">
							<Table.Row class="hover:bg-transparent">
								<Table.Head scope="col">{m.executions_status()}</Table.Head>
								<Table.Head scope="col" class="w-full">{m.executions_started()}</Table.Head>
								<Table.Head scope="col">{m.executions_duration()}</Table.Head>
								<Table.Head scope="col">{m.executions_trigger()}</Table.Head>
							</Table.Row>
						</Table.Header>
						<Table.Body class="[&_td]:h-(--kf-row-h-table)">
							{#each runs.items as item (item.id)}
								{@const started = formatTimestamp(item.startedAt, session.locale)}
								<Table.Row class="group cursor-pointer" data-testid="embed-execution-row" data-execution-id={item.id} onclick={(event) => openRow(event, item.id)}>
									<Table.Cell class="px-3 py-0"><StatusBadge status={item.status} /></Table.Cell>
									<Table.Cell class="w-full max-w-0 px-3 py-1 sm:py-0">
										<!-- The row's one tab stop: the start time is what tells
										     two runs apart at a glance, so it is the control. The
										     labels say who or what the run was about: under the
										     time in a narrow frame, beside it in a wider one. -->
										<span class="flex flex-col items-start gap-1 sm:flex-row sm:items-center sm:gap-2">
											<button type="button" class="rounded text-left text-sm whitespace-nowrap font-medium underline-offset-4 group-hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring" aria-label={m.embed_executions_open_run({ started })} onclick={() => openRun(item.id)} data-testid="embed-open-execution">{started}</button>
											<ExecutionCustomData data={item.customData} limit={2} />
										</span>
									</Table.Cell>
									<Table.Cell class="px-3 py-0 whitespace-nowrap tabular-nums text-muted-foreground">{formatDuration(item.durationMs ?? null)}</Table.Cell>
									<Table.Cell class="px-3 py-0 whitespace-nowrap text-muted-foreground">{triggerLabel(item.trigger)}</Table.Cell>
								</Table.Row>
							{/each}
						</Table.Body>
					</Table.Root>
				</div>
				{#if canLoadMore(runs) && !pagingFailure}
					<div class="mt-4 flex justify-center">
						<Button variant="outline" onclick={() => void loadMore()} disabled={loadingMore}>{loadingMore ? m.executions_loading() : m.executions_load_more()}</Button>
					</div>
				{/if}
			</ListStates>
		</section>
	</div>
{/if}
