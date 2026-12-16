<script lang="ts">
	import { goto } from '$app/navigation';
	import { page as route } from '$app/state';
	import { onMount } from 'svelte';
	import Activity from '@lucide/svelte/icons/activity';
	import Ellipsis from '@lucide/svelte/icons/ellipsis';
	import RefreshCw from '@lucide/svelte/icons/refresh-cw';
	import Square from '@lucide/svelte/icons/square';
	import Trash2 from '@lucide/svelte/icons/trash-2';

	import { message } from '#lib/api/http.js';
	import { cancelExecution, listExecutions } from '#lib/api/generated/executions/executions.js';
	import { listWorkflows } from '#lib/api/generated/workflows/workflows.js';
	import type { ExecutionSummary, WorkflowSummary } from '#lib/api/generated/models/index.js';
	import ExecutionCustomData from '#lib/components/dashboard/execution-custom-data.svelte';
	import ExecutionDeleteDialog from '#lib/components/dashboard/execution-delete-dialog.svelte';
	import FieldError from '#lib/components/dashboard/field-error.svelte';
	import OptionSelect, { type OptionSelectOption } from '#lib/components/dashboard/option-select.svelte';
	import ListStates from '#lib/components/dashboard/list-states.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dropdown from '#lib/components/ui/dropdown-menu/index.js';
	import { PageHeader } from '#lib/components/ui/page-header/index.js';
	import { StatusBadge } from '#lib/components/ui/status-badge/index.js';
	import * as Table from '#lib/components/ui/table/index.js';
	import {
		appendPageIfCurrent,
		canLoadMore,
		DRAIN_PAGE_LIMIT,
		drainPages,
		emptyPage,
		headerCursor,
		mergeHead,
		readPage,
		type CursorPage
	} from '#lib/dashboard/cursor-page.js';
	import {
		EXECUTION_STATUSES,
		type ExecutionStatusFilter,
		HEAD_POLL_INTERVAL_MS,
		buildExecutionSearch,
		buildListExecutionsParams,
		customDataConditionProblem,
		deletableSelection,
		executionListSummary,
		filterWorkflowOptions,
		hasActiveFilters,
		isBackwardsDateRange,
		isDeletedWorkflow,
		isFinishedStatus,
		isStoppableStatus,
		normalizeCustomDataCondition,
		parseExecutionFilters,
		shouldPollHead,
		type ExecutionFilters,
		type HeadPollSignals
	} from '#lib/dashboard/execution-list.js';
	import { deleteRuns, retryRun } from '#lib/dashboard/execution-actions.js';
	import { failedBesideRows } from '#lib/dashboard/list-state.js';
	import { RequestGuard } from '#lib/dashboard/request-guard.js';
	import { workflowRunsHref } from '#lib/dashboard/workflow-runs.js';
	import * as m from '#lib/paraglide/messages.js';
	import { formatDuration, formatTimestamp, statusLabel } from '#lib/workflow-editor/execution.js';

	// Names, the filter's options and the "deleted" badge all come from the
	// workflow listing, which the server pages: reading one page would put every
	// workflow past it beyond the filter's reach and label its executions
	// "deleted" simply because the page could not see them.
	let workflowRows = $state<WorkflowSummary[]>([]);
	let workflowsLoading = $state(true);
	let workflowsFailed = $state(false);
	const workflowGuard = new RequestGuard();

	/** One page of the workflow listing, read only for its names and ids. */
	async function fetchWorkflowPage(cursor: string): Promise<CursorPage<WorkflowSummary>> {
		const response = await listWorkflows({ limit: DRAIN_PAGE_LIMIT, cursor: cursor || undefined });
		if (response.status !== 200) throw new Error(m.executions_unexpected_workflow_list());
		return readPage({ items: response.data, nextCursor: headerCursor(response.headers) });
	}

	async function loadWorkflowNames() {
		const token = workflowGuard.start();
		workflowsFailed = false;
		try {
			const items = await drainPages(fetchWorkflowPage);
			if (!workflowGuard.holds(token)) return;
			workflowRows = items;
		} catch {
			// A failure here leaves the ids as the only labels and no row
			// marked deleted: an unreadable name is not a deleted workflow.
			if (!workflowGuard.holds(token)) return;
			workflowsFailed = true;
		} finally {
			if (workflowGuard.holds(token)) workflowsLoading = false;
		}
	}

	onMount(() => {
		// The tab can already be in the background when this page boots, and
		// `tabHidden` starts false because it must be a value the poll effect
		// can react to: seeding it from the real document here is what keeps a
		// hidden tab from arming a poll nothing would ever re-arm.
		tabHidden = document.hidden;
		void loadWorkflowNames();
	});

	// Filters live in the URL (?status=&workflowId=&from=&to=&customData=) so a view
	// survives reload and can be linked. `replaceState` on change keeps the
	// back button for navigation rather than for every keystroke of a filter.
	// A link with ?workflowId=<id> (from a shared URL or the workflow list's
	// filter) must show that workflow's runs on the first paint, which is why
	// it reads the URL before it loads anything.
	let status = $state(parseExecutionFilters(route.url.search).status);
	let workflowID = $state(parseExecutionFilters(route.url.search).workflowId);
	// The first and last day a run may have started on, as the date inputs
	// hold them: the viewer's own calendar days.
	let from = $state(parseExecutionFilters(route.url.search).from);
	let to = $state(parseExecutionFilters(route.url.search).to);
	// The custom data condition the list is filtered by, and the text the
	// field holds. The field is applied when it is committed (Enter or
	// leaving it), not on every keystroke, and only when it could match:
	// a condition the API would refuse is said under the field instead.
	let customData = $state(parseExecutionFilters(route.url.search).customData);
	let customDataText = $state(customData);
	const customDataProblem = $derived(customDataConditionProblem(normalizeCustomDataCondition(customDataText)));
	const filters = $derived<ExecutionFilters>({ status, workflowId: workflowID, from, to, customData });
	// A range that ends before it begins is said under the field and not sent:
	// the API would refuse it, and the list would trade its rows for an error.
	const rangeBackwards = $derived(isBackwardsDateRange({ from, to }));
	let workflowSearch = $state('');
	let autoRefresh = $state(true);
	// Whether the tab is in the background, as reactive state: a poll effect
	// that reads document.hidden directly never re-runs when the tab comes
	// back, which is how polling used to stop for good after one hide. Seeded
	// in onMount and kept honest by the visibilitychange handler in the markup.
	let tabHidden = $state(false);
	// Bumped after every poll. A poll that finds nothing new changes no other
	// reactive value the poll effect reads, so without this the effect would
	// arm exactly one timer and then stop.
	let pollTurn = $state(0);
	let page = $state<CursorPage<ExecutionSummary>>(emptyPage());
	let loading = $state(true);
	let loadingMore = $state(false);
	// The rejection itself rather than its text: message() is applied once, at
	// the shell, so this page holds no opinion about how a failure is worded.
	let failure = $state<unknown>(null);
	let stoppingID = $state<string | null>(null);
	let stopError = $state<string | null>(null);
	let retryingID = $state<string | null>(null);
	// A retry or delete that failed, already worded; and the last one that
	// worked, which the rows alone cannot show.
	let actionError = $state<string | null>(null);
	// Keyed by which field is set rather than by a tag: the new run's id after
	// a retry, or how many runs a delete removed.
	let notice = $state<{ retryId: string } | { count: number } | null>(null);
	// Ticked rows, by id. A row that leaves the list (deleted, or filtered
	// away) may linger here; everything that reads the selection goes through
	// the loaded rows, so a lingering id selects nothing.
	let selected = $state<Set<string>>(new Set());
	let deleteOpen = $state(false);
	let deleteTarget = $state<{ ids: string[]; unfinished: number }>({ ids: [], unfinished: 0 });
	let deleting = $state(false);
	let deleteError = $state<string | null>(null);

	// This list reads lazily by cursor and filters on the server, so it drives
	// its own request state instead of TanStack Query. It pages rather than
	// draining because it grows with traffic (execution.retention keeps every
	// run by default) and the server filters the whole history; the
	// tenant-bounded lists drain every page instead (drainPages in
	// cursor-page.ts has the reasoning).
	const guard = new RequestGuard();

	const workflowNames = $derived(new Map(workflowRows.map((workflow) => [workflow.id, workflow.name])));
	// "Loaded" is what licenses the deleted badge: only a list that was read to
	// the end can say an id is not in it.
	const workflowsLoaded = $derived(!workflowsLoading && !workflowsFailed);
	const workflowFilterOptions = $derived(filterWorkflowOptions(workflowRows, workflowSearch));
	const statusOptions = $derived<OptionSelectOption<ExecutionStatusFilter>[]>([
		{ value: '', label: m.executions_all_statuses() },
		...EXECUTION_STATUSES.map((option) => ({ value: option, label: statusLabel(option) }))
	]);
	// The chosen workflow stays listed when the search leaves it out, so
	// narrowing the list never blanks the field that says what is filtered.
	const workflowSelectOptions = $derived.by<OptionSelectOption[]>(() => {
		const shown = workflowFilterOptions.some((workflow) => workflow.id === workflowID)
			? workflowFilterOptions
			: [...workflowFilterOptions, ...workflowRows.filter((workflow) => workflow.id === workflowID)];
		return [
			{ value: '', label: m.executions_all_workflows() },
			...shown.map((workflow) => ({ value: workflow.id, label: workflow.name }))
		];
	});

	// A failure with rows behind it came from "Load more" — load() empties the
	// page before it records one, so a first-load failure never reaches here.
	const pagingFailure = $derived(
		failedBesideRows({ loading, failed: failure !== null, count: page.items.length })
	);
	const filtersActive = $derived(hasActiveFilters(filters));
	const selection = $derived(deletableSelection(page.items, selected));
	const selectedCount = $derived(selection.ids.length + selection.unfinished);
	const allSelected = $derived(page.items.length > 0 && selectedCount === page.items.length);

	$effect(() => {
		// Re-read whenever a filter changes; the first run also loads the page.
		// The URL write is guarded by comparison: writing unconditionally
		// would loop back through $app/state and re-trigger this effect.
		const active = filters;
		const search = buildExecutionSearch(active);
		const current = route.url.search.startsWith('?') ? route.url.search.slice(1) : route.url.search;
		if (search !== current) {
			void goto(`/executions${search ? `?${search}` : ''}`, { replace: true, reset: false });
		}
		// A different filter is a different list: rows ticked in the old one
		// are not on screen to be seen before they are deleted, and the result
		// of the last action is about a list that is no longer shown.
		selected = new Set();
		notice = null;
		if (isBackwardsDateRange(active)) return;
		void load(active);
	});

	// One source of truth for whether the poll may run, read by the effect
	// below and by refreshHead itself (a timer that fired just as a load began
	// must not fetch either).
	function pollSignals(): HeadPollSignals {
		return {
			enabled: autoRefresh,
			loading,
			loadingMore,
			hidden: tabHidden,
			failedFirstLoad: failure !== null && page.items.length === 0
		};
	}

	$effect(() => {
		// Auto-refresh polls the newest page and MERGES it into what is loaded
		// (mergeHead), so a poll keeps the tail the user loaded and the cursor
		// "Load more" resumes from instead of cutting the list back to the
		// first page. Watching production runs without pressing Refresh is the
		// reason this page exists; it pauses on a manual load, on a first-load
		// failure and while the tab is hidden, where a fetch would either
		// discard loaded rows or burn a laptop.
		//
		// `pollTurn` is read so the chain keeps going: a poll that finds
		// nothing new changes no other reactive value this effect reads (the
		// `&&` in pollSignals short-circuits the page read whenever there is
		// no failure), so without it the effect would arm one timer and stop.
		// The effect only READS reactive state — pollTurn is written by
		// refreshHead, outside the effect — so it cannot loop.
		void pollTurn;
		const active = filters;
		if (!shouldPollHead(pollSignals()) || isBackwardsDateRange(active)) return;
		const timer = setTimeout(() => void refreshHead(active), HEAD_POLL_INTERVAL_MS);
		return () => clearTimeout(timer);
	});

	async function load(active: ExecutionFilters) {
		const token = guard.start();
		loading = true;
		failure = null;
		try {
			const response = await listExecutions(buildListExecutionsParams(active));
			if (response.status !== 200) throw new Error(m.executions_unexpected_execution_list());
			if (!guard.holds(token)) return;
			page = readPage(response.data);
		} catch (cause) {
			if (!guard.holds(token)) return;
			failure = cause;
			page = emptyPage();
		} finally {
			if (guard.holds(token)) loading = false;
		}
	}

	async function refreshHead(active: ExecutionFilters) {
		// A poll that finds nothing new must never surface as a failure: the
		// rows on screen arrived intact, and a transient poll error is news
		// about nothing. It rewrites the rows the head covers and leaves a
		// Load more tail where it was, but it can move the list's cursor: when
		// the head falls back to the newest page alone, the cursor it carries
		// replaces the loaded one, which is why loadMore re-checks the cursor
		// it asked with before appending (appendPageIfCurrent).
		if (!shouldPollHead(pollSignals())) return;
		const token = guard.current;
		try {
			const response = await listExecutions(buildListExecutionsParams(active));
			if (response.status !== 200) throw new Error(m.executions_unexpected_execution_list());
			if (!guard.holds(token)) return;
			// `page` is read here, when the response resolves, not before the
			// await: a Load more that finished meanwhile is part of the list
			// this merge folds the new page into, and a copy taken earlier
			// would overwrite it.
			page = mergeHead(page, readPage(response.data), (row) => row.id);
		} catch {
			// Deliberately swallowed: see above.
		} finally {
			// Bumped even after a swallowed failure: the chain has to keep
			// going, or one bad poll would end auto-refresh for good.
			pollTurn += 1;
		}
	}

	async function loadMore() {
		if (!canLoadMore(page) || loadingMore) return;
		// Joins the request already in flight rather than starting a new one:
		// starting would supersede that request, which would then discard its
		// own answer and leave the page stuck on its skeleton.
		const token = guard.current;
		// The cursor this request is made with, held so the answer can be
		// checked against it: a poll that lands in the meantime may have moved
		// the list's cursor, and the page that arrives under the old one no
		// longer follows the rows it would be appended to.
		const asked = page.nextCursor;
		loadingMore = true;
		// Clearing here rather than on success is what makes a second press of
		// the button read as a retry: the notice goes away while the attempt
		// it describes is running, and comes back only if this one fails too.
		failure = null;
		try {
			const response = await listExecutions(buildListExecutionsParams(filters, asked));
			if (response.status !== 200) throw new Error(m.executions_unexpected_execution_list());
			if (!guard.holds(token)) return;
			// Drop the page instead of splicing it on when the cursor moved:
			// appending it anyway would leave a hole the user never sees.
			// appendPageIfCurrent reads `page` when the response resolves.
			page = appendPageIfCurrent(page, asked, response.data);
		} catch (cause) {
			// `page` is deliberately left alone: the cursor only moves on
			// success, so a retry asks for the page that failed rather than
			// the one after it. Resetting the rows here would lose every page
			// already loaded.
			if (guard.holds(token)) failure = cause;
		} finally {
			loadingMore = false;
		}
	}

	async function stop(item: ExecutionSummary) {
		if (stoppingID) return;
		stoppingID = item.id;
		stopError = null;
		try {
			const response = await cancelExecution(item.id);
			if (response.status !== 202 && response.status !== 200) throw new Error(m.executions_unexpected_cancel());
			await load(filters);
		} catch (error) {
			stopError = message(error);
		} finally {
			stoppingID = null;
		}
	}

	async function retry(id: string, useCurrentRevision: boolean) {
		if (retryingID) return;
		retryingID = id;
		actionError = null;
		notice = null;
		try {
			const queued = await retryRun(id, useCurrentRevision);
			notice = { retryId: queued.id };
			// The new run is the newest row of this workflow; re-reading is
			// what puts it on screen without waiting for the next poll.
			await load(filters);
		} catch (error) {
			actionError = m.executions_retry_failed({ message: message(error) });
		} finally {
			retryingID = null;
		}
	}

	function askDelete(ids: string[], unfinished: number) {
		deleteTarget = { ids, unfinished };
		deleteError = null;
		deleteOpen = true;
	}

	async function confirmDelete() {
		if (deleting || deleteTarget.ids.length === 0) return;
		deleting = true;
		deleteError = null;
		actionError = null;
		notice = null;
		const result = await deleteRuns(deleteTarget.ids);
		deleting = false;
		// The rows go from what is loaded rather than through a re-read: a
		// re-read would cut the list back to its first page, and the cursor a
		// Load more resumes from does not move when rows above it disappear.
		const gone = new Set(result.deleted);
		page = { ...page, items: page.items.filter((row) => !gone.has(row.id)) };
		selected = new Set([...selected].filter((id) => !gone.has(id)));
		if (result.failed === 0) {
			deleteOpen = false;
			notice = { count: result.deleted.length };
		} else if (result.deleted.length === 0) {
			// Nothing went, so the dialog still describes what would: it keeps
			// the reason and stays for another try.
			deleteError = result.firstFailure;
		} else {
			deleteOpen = false;
			actionError = m.executions_delete_partial({ deleted: result.deleted.length, failed: result.failed, message: result.firstFailure ?? '' });
		}
	}

	function toggleSelected(id: string, on: boolean) {
		selected = new Set(on ? [...selected, id] : [...selected].filter((entry) => entry !== id));
	}

	function toggleAll(on: boolean) {
		selected = new Set(on ? page.items.map((row) => row.id) : []);
	}

	/**
	 * Opens the run a row stands for, for a click that was not aimed at
	 * something in the row: its checkbox, its links and its menu keep their own
	 * meaning, and a drag that selected text (to copy the id) is not a click.
	 */
	function openRow(event: MouseEvent, id: string) {
		const target = event.target as HTMLElement | null;
		if (target?.closest('a, button, input, label')) return;
		if (window.getSelection()?.toString()) return;
		void goto(`/executions/${id}`);
	}

	/** The end of an id, which is the part that differs between two runs. */
	function tailOf(id: string): string {
		return id.length > 8 ? `…${id.slice(-8)}` : id;
	}

	function clearFilters() {
		status = '';
		workflowID = '';
		workflowSearch = '';
		from = '';
		to = '';
		customData = '';
		customDataText = '';
	}

	function applyCustomData() {
		const condition = normalizeCustomDataCondition(customDataText);
		if (customDataConditionProblem(condition) !== null) return;
		customDataText = condition;
		customData = condition;
	}
</script>

<svelte:document onvisibilitychange={() => (tabHidden = document.hidden)} />

<svelte:head>
	<title>{m.executions_page_title()}</title>
</svelte:head>

<section class="mx-auto w-full max-w-(--kf-page-max)">
	<PageHeader title={m.nav_executions()}>
		{#snippet description()}
			<p class="text-xs text-muted-foreground">{m.executions_list_description()}</p>
		{/snippet}
		{#snippet actions()}
			<div class="flex shrink-0 items-center gap-2">
				{#if workflowID}
					<!-- Filtered to one workflow, the workflow's own Executions
					     view (runs beside the run picked) is one click away. -->
					<Button variant="ghost" href={workflowRunsHref(workflowID)} data-testid="open-workflow-runs">{m.workflow_runs_open_view()}</Button>
				{/if}
				<label class="inline-flex h-7 cursor-pointer items-center gap-2 rounded-md border border-border px-2 text-xs font-medium text-muted-foreground transition-colors hover:bg-muted has-checked:text-foreground">
					<input type="checkbox" bind:checked={autoRefresh} class="size-3.5 accent-primary" />
					{m.executions_auto_refresh()}
				</label>
				<Button variant="outline" onclick={() => void load(filters)} disabled={loading || rangeBackwards}>
					<RefreshCw aria-hidden="true" />
					{m.executions_refresh()}
				</Button>
			</div>
		{/snippet}
	</PageHeader>
	{#if stopError}
		<p role="alert" class="mt-4 rounded-lg border border-destructive/25 bg-destructive/5 px-3 py-1 text-xs text-destructive">{m.executions_stop_failed({ message: stopError })}</p>
	{/if}
	{#if actionError}
		<p role="alert" class="mt-4 rounded-lg border border-destructive/25 bg-destructive/5 px-3 py-1 text-xs text-destructive">{actionError}</p>
	{/if}
	{#if notice}
		<!-- The result of a retry or a delete, said where the list is: the rows
		     alone cannot show that a run was queued somewhere above the fold, or
		     which rows used to be there. -->
		<p role="status" class="mt-4 flex min-h-7 flex-wrap items-center gap-x-2 rounded-lg border border-border bg-muted/40 px-3 py-1 text-xs">
			{#if 'retryId' in notice}
				<span>{m.executions_retry_queued()}</span>
				<a href={`/executions/${notice.retryId}`} class="rounded font-medium text-(--kf-accent-text) underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2">{m.executions_open_retry()}</a>
			{:else}
				<span>{notice.count === 1 ? m.executions_deleted_one() : m.executions_deleted_many({ count: notice.count })}</span>
			{/if}
			<Button variant="ghost" size="xs" class="ml-auto" onclick={() => (notice = null)}>{m.executions_dismiss()}</Button>
		</p>
	{/if}

	<div class="mt-6 flex flex-wrap items-end gap-x-3 gap-y-1">
		<div class="grid gap-1">
			<label for="execution-status" class="text-xs font-medium text-muted-foreground">{m.executions_status()}</label>
			<OptionSelect id="execution-status" bind:value={status} options={statusOptions} class="min-w-36" />
		</div>
		<div class="grid gap-1">
			<label for="execution-workflow" class="text-xs font-medium text-muted-foreground">{m.executions_workflow()}</label>
			<OptionSelect id="execution-workflow" bind:value={workflowID} options={workflowSelectOptions} class="min-w-44 max-w-64" contentClass="max-w-96" />
		</div>
		{#if workflowRows.length > 8}
			<div class="grid gap-1">
				<label for="execution-workflow-search" class="text-xs font-medium text-muted-foreground">{m.executions_find_workflow()}</label>
				<input id="execution-workflow-search" type="search" bind:value={workflowSearch} placeholder={m.executions_type_to_narrow()} class="h-7 w-44 rounded-md border border-input bg-background px-2 text-xs" />
			</div>
		{/if}
		<!-- Each end offers only the days the other end leaves, so the picker
		     cannot build a range that runs backwards; a typed one is caught
		     below and said under the field it is about. -->
		<div class="grid gap-1">
			<label for="execution-from" class="text-xs font-medium text-muted-foreground">{m.executions_started_from()}</label>
			<input id="execution-from" type="date" bind:value={from} max={to || undefined} class="h-7 rounded-md border border-input bg-background px-2 text-xs" />
		</div>
		<div class="grid gap-1">
			<label for="execution-to" class="text-xs font-medium text-muted-foreground">{m.executions_started_to()}</label>
			<input id="execution-to" type="date" bind:value={to} min={from || undefined} aria-invalid={rangeBackwards ? 'true' : undefined} aria-describedby={rangeBackwards ? 'execution-to-error' : undefined} class="h-7 rounded-md border border-input bg-background px-2 text-xs aria-invalid:border-destructive" />
		</div>
		<div class="grid gap-1">
			<label for="execution-custom-data" class="text-xs font-medium text-muted-foreground">{m.executions_custom_data()}</label>
			<input
				id="execution-custom-data"
				type="search"
				bind:value={customDataText}
				onchange={applyCustomData}
				placeholder={m.executions_custom_data_placeholder()}
				title={m.executions_custom_data_hint()}
				spellcheck="false"
				autocomplete="off"
				aria-invalid={customDataProblem ? 'true' : undefined}
				aria-describedby={customDataProblem ? 'execution-custom-data-error' : undefined}
				class="h-7 w-44 rounded-md border border-input bg-background px-2 font-mono text-xs aria-invalid:border-destructive"
				data-testid="execution-custom-data-filter"
			/>
		</div>
		{#if filtersActive}
			<Button variant="ghost" onclick={clearFilters}>{m.executions_clear_filters()}</Button>
		{/if}
		<!-- On a line of its own under the controls: inside the field's cell the
		     sentence is wider than a date input, and would widen the field and
		     push its neighbours along the row. -->
		{#if rangeBackwards}
			<div class="basis-full"><FieldError id="execution-to-error" text={m.executions_date_range_backwards()} /></div>
		{/if}
		{#if customDataProblem}
			<div class="basis-full">
				<FieldError
					id="execution-custom-data-error"
					text={customDataProblem === 'key' ? m.executions_custom_data_invalid_key() : m.executions_custom_data_invalid_value()}
				/>
			</div>
		{/if}
	</div>

	<div class="mt-6">
		<ListStates
			label={m.nav_executions()}
			{loading}
			failed={failure !== null}
			error={failure}
			count={page.items.length}
			rowClass="h-(--kf-row-h-table)"
			onRetry={() => void load(filters)}
			onRetryMore={() => void loadMore()}
			emptyIcon={Activity}
			emptyTitle={filtersActive ? m.executions_empty_filtered_title() : m.executions_empty_title()}
			emptyBody={filtersActive ? m.executions_empty_filtered_body() : m.executions_empty_body()}
		>
			{#snippet emptyAction()}
				{#if filtersActive}
					<Button class="mt-3" variant="outline" onclick={clearFilters}>{m.executions_clear_filters()}</Button>
				{/if}
			{/snippet}
			<!-- One line, one height: the summary of what is loaded, or — once
			     rows are ticked — what can be done with them. Swapping in place
			     keeps the table from jumping when the first box is ticked.
			     A plain paragraph, not role=status: with auto-refresh on, a live
			     region would announce every new run to a screen reader. -->
			<div class="mb-2 flex min-h-7 flex-wrap items-center gap-2">
				{#if selectedCount > 0}
					<p class="text-xs font-medium">{m.executions_selected({ count: selectedCount })}</p>
					<Button variant="outline" class="text-destructive hover:text-destructive" onclick={() => askDelete(selection.ids, selection.unfinished)} data-testid="delete-selected-executions">
						<Trash2 aria-hidden="true" />
						{m.executions_delete_selected()}
					</Button>
					<Button variant="ghost" onclick={() => (selected = new Set())}>{m.executions_clear_selection()}</Button>
				{:else}
					<p class="text-xs text-muted-foreground">{executionListSummary({ count: page.items.length, hasMore: canLoadMore(page), filtered: filtersActive })}</p>
				{/if}
			</div>
			<div class="overflow-hidden rounded-xl border border-border bg-card">
				<Table.Root class="min-w-[40rem]">
					<Table.Caption class="sr-only">{m.executions_table_caption()}</Table.Caption>
					<Table.Header class="[&_th]:h-7 [&_th]:px-3 [&_th]:text-xs [&_th]:uppercase [&_th]:tracking-wide [&_th]:text-muted-foreground">
						<Table.Row class="hover:bg-transparent">
							<Table.Head scope="col" class="w-9 pr-0!">
								<input type="checkbox" checked={allSelected} indeterminate={selectedCount > 0 && !allSelected} onchange={(event) => toggleAll(event.currentTarget.checked)} aria-label={m.executions_select_all()} class="block size-3.5 accent-primary" />
							</Table.Head>
							<Table.Head scope="col">{m.executions_status()}</Table.Head>
							<!-- w-full with max-w-0 on its cells: the one column that
							     gives way, so a long workflow name truncates instead
							     of pushing the actions out of the frame. -->
							<Table.Head scope="col" class="w-full">{m.executions_workflow()}</Table.Head>
							<Table.Head scope="col">{m.executions_started()}</Table.Head>
							<Table.Head scope="col" class="text-right">{m.executions_duration()}</Table.Head>
							<Table.Head scope="col">{m.executions_trigger()}</Table.Head>
							<Table.Head scope="col" class="sticky right-0 bg-card"><span class="sr-only">{m.executions_actions()}</span></Table.Head>
						</Table.Row>
					</Table.Header>
					<Table.Body class="[&_td]:h-(--kf-row-h-table)">
						{#each page.items as item (item.id)}
							{@const name = workflowNames.get(item.workflowId) ?? item.workflowId}
							<!-- The whole row opens the run for a pointer; the workflow
							     name is the link a keyboard and a screen reader use,
							     so the row itself takes no role and no tab stop. -->
							<Table.Row class="group cursor-pointer data-picked:bg-muted" data-picked={selected.has(item.id) || undefined} onclick={(event) => openRow(event, item.id)}>
								<Table.Cell class="w-9 py-0 pr-0 pl-3">
									<input type="checkbox" checked={selected.has(item.id)} onchange={(event) => toggleSelected(item.id, event.currentTarget.checked)} aria-label={m.executions_select_row({ id: item.id })} class="block size-3.5 accent-primary" />
								</Table.Cell>
								<Table.Cell class="px-3 py-0">
									<StatusBadge status={item.status} />
								</Table.Cell>
								<Table.Cell class="w-full max-w-0 px-3 py-0">
									<!-- One dense line: the name leads and keeps its width
									     longest; the id is the secondary text beside it and
									     is the first thing to give way when the row is tight. -->
									<span class="flex min-w-0 items-baseline gap-2">
										<a href={`/executions/${item.id}`} title={name} class="min-w-0 truncate rounded text-[0.8125rem] font-medium underline-offset-4 group-hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring" data-testid="open-execution">{name}</a>
										{#if isDeletedWorkflow(item.workflowId, workflowsLoaded, workflowNames)}
											<span class="shrink-0 rounded border border-border bg-muted px-1 py-0 text-[0.625rem] font-medium text-muted-foreground">{m.executions_deleted()}</span>
										{/if}
										<span class="min-w-10 shrink-[9999] truncate font-mono text-[0.6875rem] text-muted-foreground" title={item.id}>{item.id}</span>
										<span class="hidden min-w-0 shrink sm:flex"><ExecutionCustomData data={item.customData} limit={2} /></span>
										{#if item.retryOf}
											<a href={`/executions/${item.retryOf}`} class="shrink-0 rounded text-[0.6875rem] text-muted-foreground underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring" aria-label={m.executions_open_original({ id: item.retryOf })} data-testid="retry-of">{m.executions_retry_of()} <span class="hidden font-mono xl:inline">{tailOf(item.retryOf)}</span></a>
										{/if}
									</span>
								</Table.Cell>
								<Table.Cell class="px-3 py-0 text-muted-foreground">{formatTimestamp(item.startedAt)}</Table.Cell>
								<Table.Cell class="px-3 py-0 text-right tabular-nums text-muted-foreground" data-testid="execution-duration">{formatDuration(item.durationMs ?? null)}</Table.Cell>
								<Table.Cell class="px-3 py-0 text-muted-foreground">{statusLabel(item.trigger)}</Table.Cell>
								<!-- Sticky, so the row's controls stay in the frame when
								     the table is narrower than its columns. The fill is
								     opaque and follows the row's own hover and selection:
								     a translucent one would show the cells sliding under it. -->
								<Table.Cell class="sticky right-0 bg-card py-0 pr-2 pl-3 text-right transition-colors group-hover:bg-[color-mix(in_oklch,var(--muted)_50%,var(--card))] group-data-picked:bg-muted">
									<span class="inline-flex items-center justify-end gap-1">
										{#if isStoppableStatus(item.status)}
											<Button variant="ghost" class="px-2 text-[0.6875rem]" disabled={stoppingID !== null} onclick={() => void stop(item)} aria-label={m.executions_stop_execution({ id: item.id })}>
												<Square aria-hidden="true" class="size-3.5" />
												{stoppingID === item.id ? m.executions_stopping() : m.executions_stop()}
											</Button>
										{:else if isFinishedStatus(item.status)}
											{#if retryingID === item.id}<span class="text-[0.6875rem] text-muted-foreground" role="status">{m.executions_retrying()}</span>{/if}
											<Dropdown.Root>
												<Dropdown.Trigger class="inline-flex size-7 shrink-0 items-center justify-center rounded-md border border-border transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring aria-expanded:bg-muted" aria-label={m.executions_actions_for({ id: item.id })} data-testid="execution-actions">
													<Ellipsis aria-hidden="true" class="size-3.5" />
												</Dropdown.Trigger>
												<Dropdown.Content align="end" class="w-auto min-w-56">
													<Dropdown.Item disabled={retryingID !== null} onclick={() => void retry(item.id, false)}>{m.executions_retry_original()}</Dropdown.Item>
													<Dropdown.Item disabled={retryingID !== null} onclick={() => void retry(item.id, true)}>{m.executions_retry_current()}</Dropdown.Item>
													<Dropdown.Separator />
													<Dropdown.Item variant="destructive" onclick={() => askDelete([item.id], 0)}>{m.executions_delete()}</Dropdown.Item>
												</Dropdown.Content>
											</Dropdown.Root>
										{/if}
									</span>
								</Table.Cell>
							</Table.Row>
						{/each}
					</Table.Body>
				</Table.Root>
			</div>
			{#if canLoadMore(page) && !pagingFailure}
				<div class="mt-4 flex justify-center">
					<Button variant="outline" onclick={() => void loadMore()} disabled={loadingMore}>{loadingMore ? m.executions_loading() : m.executions_load_more()}</Button>
				</div>
			{/if}
		</ListStates>
	</div>

	<ExecutionDeleteDialog bind:open={deleteOpen} count={deleteTarget.ids.length} unfinished={deleteTarget.unfinished} busy={deleting} error={deleteError} onConfirm={() => void confirmDelete()} />
</section>
