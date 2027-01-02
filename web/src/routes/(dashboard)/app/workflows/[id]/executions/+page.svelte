<script lang="ts">
	import { EmptyState } from '#lib/components/ui/empty-state/index.js';
	import { goto } from '$app/navigation';
	import { page as route } from '$app/state';
	import { onDestroy, onMount } from 'svelte';
	import ArrowLeft from '@lucide/svelte/icons/arrow-left';
	import RefreshCw from '@lucide/svelte/icons/refresh-cw';

	import { message } from '#lib/api/http.js';
	import { listExecutions } from '#lib/api/generated/executions/executions.js';
	import { createGetWorkflow } from '#lib/api/generated/workflows/workflows.js';
	import type { ExecutionSummary, WorkflowResource } from '#lib/api/generated/models/index.js';
	import ExecutionCustomData from '#lib/components/dashboard/execution-custom-data.svelte';
	import ExecutionDetail from '#lib/components/dashboard/execution-detail.svelte';
	import OptionSelect, { type OptionSelectOption } from '#lib/components/dashboard/option-select.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import WorkflowViewTabs from '#lib/components/workflow-editor/workflow-view-tabs.svelte';
	import { appendPageIfCurrent, canLoadMore, emptyPage, mergeHead, readPage, type CursorPage } from '#lib/dashboard/cursor-page.js';
	import {
		EXECUTION_STATUSES,
		HEAD_POLL_INTERVAL_MS,
		NO_EXECUTION_FILTERS,
		buildListExecutionsParams,
		shouldPollHead,
		type ExecutionFilters,
		type ExecutionStatusFilter
	} from '#lib/dashboard/execution-list.js';
	import { RequestGuard } from '#lib/dashboard/request-guard.js';
	import { RUN_PARAM, runAfterRemoval, runEdgeClass, shownRun, withoutRun, workflowRunsHref } from '#lib/dashboard/workflow-runs.js';
	import { hasStatus } from '#lib/workflow-editor/save-feedback.js';
	import { formatDuration, formatTimestamp, statusIcon, statusLabel } from '#lib/workflow-editor/execution.js';
	import * as m from '#lib/paraglide/messages.js';

	/*
	 * A workflow's Executions view, laid out the way n8n shows a workflow's
	 * runs: the runs in a narrow list on the left, newest first, and the run
	 * picked there on the right with its canvas, so reading run after run is
	 * one click each rather than a trip to a page and back. The run shown is
	 * in the URL (?execution=), so a reload or a shared link opens the same
	 * one. The workspace-wide list at /executions stays for every workflow.
	 */

	const workflowId = $derived(route.params.id ?? '');
	const workflow = createGetWorkflow<WorkflowResource>(() => workflowId, () => ({
		query: {
			select: (response) => {
				if (response.status !== 200) throw new Error(m.workflows_unexpected_workflow());
				return response.data;
			}
		}
	}));

	let status = $state<ExecutionStatusFilter>('');
	const statusOptions = $derived<OptionSelectOption<ExecutionStatusFilter>[]>([
		{ value: '', label: m.executions_all_statuses() },
		...EXECUTION_STATUSES.map((option) => ({ value: option, label: statusLabel(option) }))
	]);
	const filters = $derived<ExecutionFilters>({ ...NO_EXECUTION_FILTERS, workflowId, status });
	let autoRefresh = $state(true);
	let tabHidden = $state(false);
	// Bumped after every poll so the poll effect re-arms even when a poll
	// changed nothing else it reads (the workspace list has the full story).
	let pollTurn = $state(0);
	let runs = $state<CursorPage<ExecutionSummary>>(emptyPage());
	let loading = $state(true);
	let loadingMore = $state(false);
	let failure = $state<unknown>(null);
	const guard = new RequestGuard();
	// Runs deleted from this view. A poll sent before the delete can land
	// after it, and must not put the row back.
	const removed = new Set<string>();
	// A request that lands after the user has left must not write the URL:
	// show() would navigate them back here.
	let destroyed = false;

	const requested = $derived(route.url.searchParams.get(RUN_PARAM) ?? '');
	const shown = $derived(shownRun(requested, runs.items));

	onMount(() => {
		tabHidden = document.hidden;
	});
	onDestroy(() => {
		destroyed = true;
		guard.start();
	});

	/** The page without the runs deleted from this view. */
	function live(page: CursorPage<ExecutionSummary>): CursorPage<ExecutionSummary> {
		return removed.size === 0 ? page : { ...page, items: page.items.filter((row) => !removed.has(row.id)) };
	}

	// The status the list was last loaded with, so only a change of filter
	// (not Refresh or Try again) moves the pane off a run the filter hides.
	let loadedStatus: ExecutionStatusFilter | null = null;

	$effect(() => {
		const active = filters;
		if (!active.workflowId) return;
		const filterChanged = loadedStatus !== null && loadedStatus !== active.status;
		loadedStatus = active.status;
		void load(active, filterChanged);
	});

	$effect(() => {
		void pollTurn;
		const active = filters;
		if (!active.workflowId || !shouldPollHead(pollSignals())) return;
		const timer = setTimeout(() => void refreshHead(active), HEAD_POLL_INTERVAL_MS);
		return () => clearTimeout(timer);
	});

	function pollSignals() {
		return {
			enabled: autoRefresh,
			loading,
			loadingMore,
			hidden: tabHidden,
			failedFirstLoad: failure !== null && runs.items.length === 0
		};
	}

	async function load(active: ExecutionFilters, filterChanged = false) {
		const token = guard.start();
		loading = true;
		// A Load more still in flight belongs to the list this load replaces;
		// its answer is dropped, so its flag must not outlive it.
		loadingMore = false;
		failure = null;
		try {
			const response = await listExecutions(buildListExecutionsParams(active));
			if (response.status !== 200) throw new Error(m.executions_unexpected_execution_list());
			if (!guard.holds(token)) return;
			runs = live(readPage(response.data));
			// A status filter that hides the run on screen moves the pane to the
			// first run it does show; with no filter a named run stays, since an
			// older run is simply past the first page.
			if (filterChanged && active.status && requested && !runs.items.some((row) => row.id === requested)) show(runs.items[0]?.id ?? null);
			else pinShown();
		} catch (cause) {
			if (!guard.holds(token)) return;
			failure = cause;
			runs = emptyPage();
		} finally {
			if (guard.holds(token)) loading = false;
		}
	}

	async function refreshHead(active: ExecutionFilters, force = false) {
		// A failed poll says nothing about the rows on screen, so it is
		// swallowed; the chain re-arms either way.
		if (!force && !shouldPollHead(pollSignals())) return;
		const token = guard.current;
		try {
			const response = await listExecutions(buildListExecutionsParams(active));
			if (response.status !== 200) throw new Error(m.executions_unexpected_execution_list());
			if (!guard.holds(token)) return;
			runs = live(mergeHead(runs, readPage(response.data), (row) => row.id));
			pinShown();
		} catch {
			// Deliberately swallowed.
		} finally {
			pollTurn += 1;
		}
	}

	async function loadMore() {
		if (!canLoadMore(runs) || loadingMore) return;
		const token = guard.current;
		const asked = runs.nextCursor;
		loadingMore = true;
		failure = null;
		try {
			const response = await listExecutions(buildListExecutionsParams(filters, asked));
			if (response.status !== 200) throw new Error(m.executions_unexpected_execution_list());
			if (!guard.holds(token)) return;
			runs = live(appendPageIfCurrent(runs, asked, response.data));
		} catch (cause) {
			if (!guard.holds(token)) return;
			failure = cause;
		} finally {
			// Cleared whatever happened to the token: a superseded Load more
			// that kept the flag would disable the button and the poll for good.
			if (guard.holds(token)) loadingMore = false;
		}
	}

	/**
	 * Writes the run on screen into the URL once there is one, so a newer run
	 * arriving on the next poll joins the list without taking the pane from
	 * the run being read.
	 */
	function pinShown() {
		if (requested || !runs.items[0]) return;
		show(runs.items[0].id);
	}

	function show(executionId: string | null) {
		if (destroyed) return;
		void goto(workflowRunsHref(workflowId, executionId), { replace: true, reset: false });
	}

	function retried(executionId: string) {
		show(executionId);
		void refreshHead(filters, true);
	}

	function deleted(executionId: string) {
		const next = runAfterRemoval(runs.items, executionId);
		removed.add(executionId);
		runs = { ...runs, items: withoutRun(runs.items, executionId) };
		show(next);
	}
</script>

<svelte:head>
	<title>{m.workflow_runs_page_title({ name: workflow.data?.name ?? m.workflows_noun_capitalised() })}</title>
</svelte:head>

<svelte:document onvisibilitychange={() => (tabHidden = document.hidden)} />

<section class="flex h-full min-h-0 flex-col bg-background" data-testid="workflow-runs">
	<header class="flex h-10 shrink-0 items-center gap-1 overflow-x-auto border-b border-border bg-card px-2">
		<a href="/app/workflows" class="grid size-6 shrink-0 place-items-center rounded-md text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring" aria-label={m.workflows_all_workflows()}>
			<ArrowLeft aria-hidden="true" class="size-3.5" />
		</a>
		{#if workflow.data}<h1 class="min-w-0 truncate px-1 text-sm font-medium" title={workflow.data.name}>{workflow.data.name}</h1>{/if}
		<span aria-hidden="true" class="mx-1 h-4 w-px shrink-0 bg-border"></span>
		{#if workflowId}<WorkflowViewTabs {workflowId} current="executions" />{/if}
	</header>

	{#if workflow.isError && hasStatus(workflow.error, 404)}
		<div class="m-4 max-w-xl rounded-lg border border-destructive/25 bg-destructive/5 p-3">
			<h2 class="font-semibold">{m.workflows_editor_not_found()}</h2>
			<p class="mt-1 text-xs leading-5 text-muted-foreground">{m.workflows_editor_not_found_body()}</p>
			<Button class="mt-4" href="/app/workflows">
				<ArrowLeft aria-hidden="true" class="size-3.5" />
				{m.workflows_back_to_workflows()}
			</Button>
		</div>
	{:else}
		<div class="flex min-h-0 flex-1 flex-col md:flex-row">
			<aside class="flex max-h-72 shrink-0 flex-col border-b border-border md:max-h-none md:w-80 md:border-r md:border-b-0">
				<!-- Wraps rather than squeezing the select until its value is cut off. -->
				<div class="flex shrink-0 flex-wrap items-center gap-2 border-b border-border px-3 py-2">
					<div class="flex flex-1 items-center gap-2">
						<label for="workflow-runs-status" class="shrink-0 text-xs text-muted-foreground">{m.workflow_runs_status_filter()}</label>
						<OptionSelect id="workflow-runs-status" bind:value={status} options={statusOptions} class="min-w-28 flex-1" data-testid="workflow-runs-status" />
					</div>
					<label class="inline-flex shrink-0 cursor-pointer items-center gap-1 text-xs text-muted-foreground has-checked:text-foreground" title={m.executions_auto_refresh()}>
						<input type="checkbox" bind:checked={autoRefresh} class="size-3.5 accent-primary" data-testid="workflow-runs-auto-refresh" />
						<span class="sr-only lg:not-sr-only">{m.executions_auto_refresh()}</span>
					</label>
					<button type="button" class="grid size-7 shrink-0 place-items-center rounded-md border border-border transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 disabled:opacity-40" disabled={loading} title={m.workflow_runs_refresh()} aria-label={m.workflow_runs_refresh()} onclick={() => void load(filters)}>
						<RefreshCw aria-hidden="true" class="size-3.5" />
					</button>
				</div>
				<div class="min-h-0 flex-1 overflow-y-auto">
					{#if loading && runs.items.length === 0}
						<p aria-live="polite" class="px-3 py-4 text-xs text-muted-foreground">{m.executions_loading()}</p>
					{:else if failure !== null && runs.items.length === 0}
						<div role="alert" class="px-3 py-4">
							<p class="text-xs font-medium text-destructive">{m.common_load_failed({ label: m.nav_executions() })}</p>
							<p class="mt-1 text-xs leading-5 text-muted-foreground">{message(failure)}</p>
							<Button class="mt-2" variant="outline" onclick={() => void load(filters)}>{m.common_try_again()}</Button>
						</div>
					{:else if runs.items.length === 0 && !canLoadMore(runs)}
						{#if status}
							<EmptyState compact data-testid="workflow-runs-empty" title={m.workflow_runs_empty_filtered()} />
						{:else}
							<EmptyState compact data-testid="workflow-runs-empty" title={m.workflow_runs_empty_title()} body={m.workflow_runs_empty_body()}>
								{#snippet action()}
									<Button class="mt-3" variant="outline" href={`/app/workflows/${encodeURIComponent(workflowId)}`}>{m.workflow_runs_open_editor()}</Button>
								{/snippet}
							</EmptyState>
						{/if}
					{:else}
						<ul aria-label={m.workflow_runs_list_aria()} class="divide-y divide-border">
							{#each runs.items as run (run.id)}
								{@const Icon = statusIcon(run.status)}
								{@const current = run.id === shown}
								<li>
									<a
										href={workflowRunsHref(workflowId, run.id)}
										data-sveltekit-replacestate
										data-sveltekit-reset="false"
										aria-current={current ? 'true' : undefined}
										data-testid="workflow-run"
										data-run-id={run.id}
										class="block border-l-2 px-3 py-2 transition-colors focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-ring {runEdgeClass(run.status)} {current ? 'bg-muted' : 'hover:bg-muted/50'}"
									>
										<span class="block truncate text-sm font-medium tabular-nums">{formatTimestamp(run.startedAt)}</span>
										<span class="mt-1 flex items-center gap-1 text-2xs text-muted-foreground">
											{#if Icon}<Icon aria-hidden="true" class="size-3.5 shrink-0 {run.status === 'running' ? 'animate-spin motion-reduce:animate-none' : ''}" />{/if}
											<span class="truncate tabular-nums">
												{run.durationMs !== undefined ? m.workflow_runs_status_in({ status: statusLabel(run.status), duration: formatDuration(run.durationMs) }) : statusLabel(run.status)}{#if run.retryOf}{' · '}{m.workflow_runs_retry_badge()}{/if}{#if run.environment === 'staging'}{' · '}{m.staging_title()}{/if}
											</span>
										</span>
										{#if run.customData}<span class="mt-1 block"><ExecutionCustomData data={run.customData} limit={2} /></span>{/if}
									</a>
								</li>
							{/each}
						</ul>
						{#if failure !== null}
							<p role="alert" class="px-3 py-2 text-xs text-destructive">{message(failure)}</p>
						{/if}
						{#if canLoadMore(runs)}
							<div class="px-3 py-2">
								<Button variant="outline" class="w-full" disabled={loadingMore} onclick={() => void loadMore()}>{m.executions_load_more()}</Button>
							</div>
						{/if}
					{/if}
				</div>
			</aside>
			<div class="min-h-0 min-w-0 flex-1 overflow-y-auto p-4">
				{#if shown}
					<!-- Keyed by the run, so picking another one starts its pane clean:
					     no Stop error, open dialog or live feed carries across. -->
					{#key shown}
						<ExecutionDetail executionId={shown} variant="pane" onRetried={retried} onDeleted={() => deleted(shown)} />
					{/key}
				{/if}
			</div>
		</div>
	{/if}
</section>
