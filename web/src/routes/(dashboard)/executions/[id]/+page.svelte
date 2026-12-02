<script lang="ts">
	import { untrack } from 'svelte';

	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import ArrowLeft from '@lucide/svelte/icons/arrow-left';
	import ChevronDown from '@lucide/svelte/icons/chevron-down';

	import { message } from '$lib/api/http';
	import { cancelExecution, createGetExecution, createGetExecutionDocument } from '$lib/api/generated/executions/executions';
	import { createListNodeTypes } from '$lib/api/generated/nodes/nodes';
	import type { Definition, ExecutionDocumentResource, ExecutionResource } from '$lib/api/generated/models';
	import ExecutionDeleteDialog from '$lib/components/dashboard/execution-delete-dialog.svelte';
	import { Button, buttonVariants } from '$lib/components/ui/button';
	import * as Dropdown from '$lib/components/ui/dropdown-menu';
	import { StatusBadge } from '$lib/components/ui/status-badge';
	import AiCallBrowser from '$lib/components/workflow-editor/ai-call-browser.svelte';
	import AiLogsPanel from '$lib/components/workflow-editor/ai-logs-panel.svelte';
	import { deleteRun, retryRun } from '$lib/dashboard/execution-actions';
	import { isFinishedStatus } from '$lib/dashboard/execution-list';
	import ExecutionCanvas from '$lib/components/workflow-editor/execution-canvas.svelte';
	import NodeConsole from '$lib/components/workflow-editor/node-console.svelte';
	import NodeRunData from '$lib/components/workflow-editor/node-run-data.svelte';
	import RailGrip from '$lib/components/workflow-editor/rail-grip.svelte';
	import RunSelector from '$lib/components/workflow-editor/run-selector.svelte';
	import { AiLog, callIdsOfSubNode, hasAiNodes, subNodeCalls } from '$lib/workflow-editor/ai-log.svelte';
	import { railWidth } from '$lib/workflow-editor/rail-width.svelte';
	import { hasStatus } from '$lib/workflow-editor/save-feedback';
	import { actorName } from '$lib/workflow-editor/version-history';
	import * as m from '$lib/paraglide/messages.js';
	import { applyEvents, executionEvents, isTerminalStatus, latestExecutionStatus, liveConsole } from '$lib/workflow-editor/event-stream.svelte';
	import {
		CODE_NODE_TYPE,
		errorDetail,
		errorTitle,
		executionDurationMs,
		formatDuration,
		formatTimestamp,
		latestNodeRuns,
		nodeRunsByNode,
		parseConsole,
		preferredNodeRun,
		prettyJSON,
		statusLabel,
		waitingNotice
	} from '$lib/workflow-editor/execution';

	const execution = createGetExecution<ExecutionResource>(() => page.params.id ?? '', () => ({
		query: {
			select: (response) => {
				if (response.status !== 200) throw new Error(m.executions_unexpected_execution());
				return response.data;
			}
		}
	}));
	const nodeTypes = createListNodeTypes<Definition[]>(() => ({
		query: {
			select: (response) => {
				if (response.status !== 200) throw new Error(m.executions_unexpected_node_catalogue());
				return response.data ?? [];
			}
		}
	}));
	// Replay the document this execution ran, not the workflow's current
	// draft: the graph may have changed many times since the run. The server
	// answers with the revision the execution pinned, or, for a run of an
	// unsaved draft, with that draft, which no revision holds.
	const version = createGetExecutionDocument<ExecutionDocumentResource>(
		() => execution.data?.id ?? '',
		() => ({
			query: {
				enabled: Boolean(execution.data),
				select: (response) => {
					if (response.status !== 200) throw new Error(m.executions_unexpected_workflow_revision());
					return response.data;
				}
			}
		})
	);

	let selectedNodeID = $state<string | null>(null);
	let stopping = $state(false);
	let stopError = $state<string | null>(null);

	async function stop() {
		if (stopping || !execution.data) return;
		stopping = true;
		stopError = null;
		try {
			const response = await cancelExecution(execution.data.id);
			if (response.status !== 202 && response.status !== 200) throw new Error(m.executions_unexpected_cancel());
			await execution.refetch();
		} catch (error) {
			stopError = message(error);
		} finally {
			stopping = false;
		}
	}

	// Retry and delete act on a finished run only; the list offers the same two
	// under the same rule (isFinishedStatus).
	let retrying = $state(false);
	let actionError = $state<string | null>(null);
	let deleteOpen = $state(false);
	let deleting = $state(false);
	let deleteError = $state<string | null>(null);

	async function retry(useCurrentRevision: boolean) {
		if (retrying || !execution.data) return;
		retrying = true;
		actionError = null;
		try {
			const queued = await retryRun(execution.data.id, useCurrentRevision);
			// The retry is a run of its own: watching it is the next thing to do.
			await goto(`/executions/${queued.id}`);
		} catch (error) {
			actionError = m.executions_retry_failed({ message: message(error) });
		} finally {
			retrying = false;
		}
	}

	async function confirmDelete() {
		if (deleting || !execution.data) return;
		deleting = true;
		deleteError = null;
		try {
			await deleteRun(execution.data.id);
			await goto('/executions');
		} catch (error) {
			deleteError = message(error);
		} finally {
			deleting = false;
		}
	}

	// The live feed advances what the fetched trace already showed. It never
	// replaces it: a refresh and a live update converge on the same picture.
	// Nothing is streamed before the trace arrives, and nothing at all for a
	// trace that is already terminal — opening on mount put a request on the
	// wire for every finished execution, whose stream was closed a moment later.
	const live = executionEvents(
		() => page.params.id ?? '',
		() => Boolean(execution.data) && !isTerminalStatus(execution.data?.status)
	);

	const runs = $derived(latestNodeRuns(execution.data?.nodeRuns));
	const nodeStatuses = $derived(applyEvents(runs, live.events));
	// Every run of every node, kept: a loop body ran once per iteration, and
	// the inspector offers them all through a Run N of M selector instead of
	// pinning the tile to whatever the last row happened to be.
	const runGroups = $derived(nodeRunsByNode(execution.data?.nodeRuns));
	const liveStatus = $derived(latestExecutionStatus(live.events));
	const status = $derived(liveStatus ?? execution.data?.status ?? 'queued');
	// Who queued a manual run or a retry; trigger-started runs name nobody.
	const runActor = $derived(actorName(execution.data?.actorKind, execution.data?.actorLabel));
	const stoppable = $derived(status === 'running' || status === 'queued' || status === 'waiting' || status === 'cancelling');
	// Only an approval wait gets the approval page; a timer says when it resumes.
	const waiting = $derived(waitingNotice(execution.data ?? {}));
	const selectedNodeRuns = $derived(selectedNodeID ? (runGroups.get(selectedNodeID) ?? []) : []);
	// null = the default (the latest run that has data); picking from the
	// selector pins a specific iteration until another node is chosen.
	let selectedRunIndex = $state<number | null>(null);
	$effect(() => {
		// A new selection is a new node's history: the pinned index meant
		// nothing there.
		void selectedNodeID;
		selectedRunIndex = null;
	});
	const defaultRunIndex = $derived(selectedNodeRuns.length === 0 ? 0 : selectedNodeRuns.indexOf(preferredNodeRun(selectedNodeRuns) ?? selectedNodeRuns.at(-1)!));
	const activeRunIndex = $derived(Math.min(selectedRunIndex ?? defaultRunIndex, selectedNodeRuns.length - 1));
	const selectedRun = $derived(selectedNodeRuns.length > 0 ? (selectedNodeRuns[activeRunIndex] ?? null) : null);
	const selectedNode = $derived(
		selectedNodeID ? ((version.data?.document.nodes ?? []).find((node) => node.id === selectedNodeID) ?? null) : null
	);
	const duration = $derived(execution.data ? executionDurationMs(execution.data) : null);
	const selectedStatus = $derived(
		(selectedNodeID ? nodeStatuses.get(selectedNodeID) : undefined) ?? selectedRun?.status ?? 'skipped'
	);

	// Only a Code node can print, so its Console tab is the one bit of this
	// panel that is node-type-specific rather than node-run-specific.
	const isCodeNode = $derived(selectedNode?.type === CODE_NODE_TYPE);

	/**
	 * What the selected node printed.
	 *
	 * The persisted trace wins once it has this node's run: `execution.data`
	 * is only refetched when the whole *execution* ends (see the effect
	 * below), so for the entire span of an in-progress run — including after
	 * this one node has itself finished — there is no run row for it yet, and
	 * the live feed is the only source. The moment the trace is refetched,
	 * `selectedRun.console` becomes authoritative and this falls back to it.
	 */
	const printed = $derived(parseConsole(selectedRun?.console) ?? (selectedNodeID ? liveConsole(selectedNodeID, live.events) : { lines: [], truncated: false }));

	let panelTab = $state<'data' | 'console'>('data');
	const panelTabButtons: Record<'data' | 'console', HTMLButtonElement | undefined> = { data: undefined, console: undefined };
	// A node picked while Console was open, that turns out not to be a Code
	// node, must not leave the tabpanel showing a tab with no button to select
	// it — the same fallback `properties-panel.svelte` uses for Settings.
	const activePanelTab = $derived(panelTab === 'console' && !isCodeNode ? 'data' : panelTab);

	/** The WAI-ARIA tabs pattern, as `properties-panel.svelte` implements it. */
	function movePanelTab(event: KeyboardEvent, from: 'data' | 'console') {
		const order: ('data' | 'console')[] = ['data', 'console'];
		const step = event.key === 'ArrowRight' || event.key === 'ArrowDown' ? 1 : event.key === 'ArrowLeft' || event.key === 'ArrowUp' ? -1 : 0;
		if (step === 0) return;
		event.preventDefault();
		const next = order[(order.indexOf(from) + step + order.length) % order.length];
		panelTab = next;
		panelTabButtons[next]?.focus();
	}

	/**
	 * Re-reads the durable trace once, the moment the live feed reports the run
	 * ended.
	 *
	 * Once, because the effect used to read the whole query object while it
	 * refetched, so every notify re-triggered it: a finished execution page sat
	 * in a 200/abort loop at ~900 requests a second, and the constant
	 * re-rendering is what kept a node click from ever opening the inspector.
	 * `untrack` keeps the call out of the dependency set, and the flag makes
	 * the false→true edge the only thing that fires it.
	 */
	let refetchedAfterFinish = false;
	$effect(() => {
		if (!live.finished) {
			refetchedAfterFinish = false;
			return;
		}
		if (refetchedAfterFinish) return;
		refetchedAfterFinish = true;
		untrack(() => void execution.refetch());
	});

	/**
	 * The model and tool calls of this run's AI nodes (FEAT-ky75b5).
	 *
	 * One log takes both sources: the live feed while the run is in flight,
	 * and the stored log of each node run once the trace has it, which wins.
	 * The writes are untracked because the log is read to be written — a call
	 * is merged into what is held — and an effect that tracked those reads
	 * would re-run on its own writes.
	 */
	const aiLog = new AiLog();
	$effect(() => {
		void page.params.id;
		untrack(() => aiLog.clear());
	});
	$effect(() => {
		const events = live.events;
		untrack(() => aiLog.applyFeed(events));
	});
	$effect(() => {
		const nodeRuns = execution.data?.nodeRuns;
		untrack(() => aiLog.seed(nodeRuns));
	});
	const showAiLogs = $derived(aiLog.calls.size > 0 || hasAiNodes(version.data?.document.connections));
	const nodeNames = $derived(new Map((version.data?.document.nodes ?? []).map((node) => [node.id, node.name])));
	// A chat model or tool attached to an agent ran nothing of its own: its
	// row holds the descriptor it handed over. What it did is the agent's
	// calls through it, so those are what the inspector shows for it.
	const attached = $derived(selectedNodeID ? subNodeCalls(version.data?.document.connections, selectedNodeID) : null);
	const subNodeCallIds = $derived(attached && selectedNode ? callIdsOfSubNode(aiLog, attached, selectedNode.name) : []);

	let copied = $state<string | null>(null);

	async function copyText(text: string, key: string) {
		try {
			await navigator.clipboard.writeText(text);
			copied = key;
		} catch {
			copied = null;
		}
	}

</script>

<svelte:head>
	<title>{m.executions_detail_page_title({ name: execution.data?.id ?? m.executions_execution() })}</title>
</svelte:head>

<section class="mx-auto flex w-full max-w-(--kf-page-max) flex-col gap-3">
	<div>
		<Button href="/executions" variant="ghost"><ArrowLeft aria-hidden="true" />{m.executions_all_executions()}</Button>
	</div>

	{#if execution.isPending}
		<p aria-live="polite" class="text-sm text-muted-foreground">{m.executions_loading_execution()}</p>
	{:else if execution.isError && !execution.data}
		<div class="max-w-xl rounded-lg border border-destructive/25 bg-destructive/5 p-3">
			<!-- A run that is not there will not come back on a retry, so a 404
			     says so and offers the way back instead. -->
			{#if hasStatus(execution.error, 404)}
				<h1 class="font-medium">{m.executions_not_found()}</h1>
				<p class="mt-1 text-xs leading-5 text-muted-foreground">{m.executions_not_found_body()}</p>
				<Button class="mt-4" href="/executions">
					<ArrowLeft aria-hidden="true" class="size-3.5" />
					{m.executions_back_to_executions()}
				</Button>
			{:else}
				<h1 class="font-medium">{m.common_load_failed({ label: m.executions_execution() })}</h1>
				<p class="mt-1 text-xs leading-5 text-muted-foreground">{message(execution.error)}</p>
				<Button class="mt-4" variant="outline" onclick={() => void execution.refetch()}>{m.common_try_again()}</Button>
			{/if}
		</div>
	{:else if execution.data}
		<!-- A refetch that fails once the trace is already on screen is a
		     refresh failure, not a page failure: replacing the inspector with an
		     error card throws away the only view of the run the user has. -->
		{#if execution.isError}
			<div role="alert" class="flex flex-wrap items-center gap-2 rounded-lg border border-destructive/25 bg-destructive/5 p-3">
				<p class="min-w-0 flex-1 text-xs leading-5 text-destructive">{m.executions_stale_refresh({ message: message(execution.error) })}</p>
				<Button variant="outline" onclick={() => void execution.refetch()}>{m.executions_refresh()}</Button>
			</div>
		{/if}
		<div class="flex flex-wrap items-start justify-between gap-3">
			<div class="min-w-0">
				<div class="flex flex-wrap items-center gap-2">
					<h1 class="text-base font-semibold tracking-tight">{m.executions_execution()}</h1>
					<StatusBadge {status} />
					{#if live.connected && !live.finished}
						<span class="inline-flex items-center gap-2 text-xs text-muted-foreground" aria-live="polite">
							<span aria-hidden="true" class="size-1.5 animate-pulse rounded-full bg-info motion-reduce:animate-none"></span>
							{m.executions_live()}
						</span>
					{/if}
					{#if stoppable}
						<Button variant="outline" onclick={() => void stop()} disabled={stopping}>
							{stopping ? m.executions_stopping() : m.executions_stop()}
						</Button>
					{:else if isFinishedStatus(status)}
						<Dropdown.Root>
							<Dropdown.Trigger class={buttonVariants({ variant: 'outline' })} disabled={retrying} data-testid="retry-execution">
								{retrying ? m.executions_retrying() : m.executions_retry()}
								<ChevronDown aria-hidden="true" class="size-3.5" />
							</Dropdown.Trigger>
							<Dropdown.Content align="start" class="w-auto min-w-56">
								<Dropdown.Item onclick={() => void retry(false)}>{m.executions_retry_original()}</Dropdown.Item>
								<Dropdown.Item onclick={() => void retry(true)}>{m.executions_retry_current()}</Dropdown.Item>
							</Dropdown.Content>
						</Dropdown.Root>
						<Button variant="ghost" class="text-destructive hover:text-destructive" onclick={() => { deleteError = null; deleteOpen = true; }} data-testid="delete-execution">{m.executions_delete()}</Button>
					{/if}
				</div>
				<p class="mt-1 font-mono text-xs text-muted-foreground">{execution.data.id}</p>
				{#if execution.data.retryOf}
					<p class="mt-1 text-xs text-muted-foreground" data-testid="retry-of">
						{m.executions_retry_of()}
						<a class="rounded font-mono text-(--kf-accent-text) underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2" href={`/executions/${execution.data.retryOf}`}>{execution.data.retryOf}</a>
					</p>
				{/if}
				<p class="mt-1 text-xs">
					<a class="rounded text-(--kf-accent-text) underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2" href={`/app/workflows/${execution.data.workflowId}`}>{m.executions_open_workflow()}</a>
					<span class="text-muted-foreground"> · {version.data?.document.name ?? execution.data.workflowId}{#if execution.data.draft} · {m.executions_draft_run()}{/if}</span>
				</p>
				{#if stopError}<p role="alert" class="mt-1 text-xs text-destructive">{m.executions_stop_failed({ message: stopError })}</p>{/if}
				{#if actionError}<p role="alert" class="mt-1 text-xs text-destructive">{actionError}</p>{/if}
			</div>
			<dl class="grid grid-cols-3 gap-x-6 gap-y-1 text-[0.8125rem]">
				<div>
					<dt class="text-xs text-muted-foreground">{m.executions_started()}</dt>
					<dd class="mt-1">{formatTimestamp(execution.data.startedAt)}</dd>
				</div>
				<div>
					<dt class="text-xs text-muted-foreground">{m.executions_duration()}</dt>
					<dd class="mt-1 tabular-nums">{formatDuration(duration)}</dd>
				</div>
				<div>
					<dt class="text-xs text-muted-foreground">{m.executions_trigger()}</dt>
					<dd class="mt-1">{statusLabel(execution.data.trigger)}{#if runActor} · {runActor}{/if}</dd>
				</div>
			</dl>
		</div>

		{#if status === 'waiting'}
			{#if waiting.kind === 'approval'}
				<div class="rounded-xl border border-info/30 bg-(--kf-info-subtle) p-4">
					<h2 class="text-sm font-medium">{m.executions_waiting_approval()}</h2>
					<p class="mt-1 text-xs leading-5 text-muted-foreground">
						{m.executions_waiting_approval_body()}
					</p>
					<div class="mt-3 flex flex-wrap gap-2">
						<Button variant="outline" href={waiting.approvalUrl}>{m.executions_open_approval_page()}</Button>
						{#if stoppable}
							<Button variant="outline" onclick={() => void stop()} disabled={stopping}>
								{stopping ? m.executions_stopping() : m.executions_stop_waiting()}
							</Button>
						{/if}
					</div>
				</div>
			{:else}
				<div class="rounded-xl border border-border bg-muted/40 p-4">
					<h2 class="text-sm font-medium">
						{waiting.kind === 'timer' ? m.executions_waiting_until({ time: formatTimestamp(waiting.resumeAt) }) : m.executions_waiting_resumes()}
					</h2>
					<p class="mt-1 text-xs leading-5 text-muted-foreground">
						{waiting.kind === 'timer' ? m.executions_waiting_until_body() : m.executions_waiting_resumes_body()}
						{#if stoppable}{m.executions_waiting_cancel_note()}{/if}
					</p>
					{#if stoppable}
						<Button class="mt-3" variant="outline" onclick={() => void stop()} disabled={stopping}>
							{stopping ? m.executions_stopping() : m.executions_stop_waiting()}
						</Button>
					{/if}
				</div>
			{/if}
		{/if}

		{#if execution.data.error}
			<div role="alert" class="rounded-xl border border-destructive/25 bg-destructive/5 p-4">
				<h2 class="text-sm font-medium text-destructive">{m.executions_error_heading()}</h2>
				<p class="mt-1 text-xs font-medium break-words text-destructive">{errorTitle(execution.data.error)}</p>
				{#if errorDetail(execution.data.error)}
					<p class="mt-1 text-xs leading-5 break-words text-muted-foreground">{errorDetail(execution.data.error)}</p>
				{/if}
				<details class="mt-2">
					<summary class="cursor-pointer text-xs text-muted-foreground underline-offset-4 hover:underline">{m.executions_full_error_json()}</summary>
					<pre class="mt-2 max-h-40 overflow-auto rounded-lg bg-background p-3 font-mono text-[0.6875rem] leading-5 break-all whitespace-pre-wrap text-muted-foreground">{prettyJSON(execution.data.error)}</pre>
				</details>
				<Button class="mt-2" variant="outline" onclick={() => copyText(prettyJSON(execution.data.error), 'error')}>{m.executions_copy_error()}</Button>
				{#if copied === 'error'}<span class="ml-2 text-xs text-muted-foreground" role="status">{m.executions_copied()}</span>{/if}
			</div>
		{/if}

		<div class="grid gap-3 lg:grid-cols-[minmax(0,1fr)_var(--rail)]" style="--rail: {railWidth.px}px">
			<div class="flex h-[34rem] flex-col overflow-hidden rounded-lg border border-border lg:h-[calc(100dvh-13rem)] lg:min-h-[34rem]">
				<div class="min-h-0 flex-1">
				{#if version.isPending}
					<p aria-live="polite" class="grid h-full place-items-center text-sm text-muted-foreground">{m.executions_loading_graph()}</p>
				{:else if version.data && nodeTypes.data}
					<ExecutionCanvas document={version.data.document} definitions={nodeTypes.data} {runs} nodeRuns={execution.data?.nodeRuns} statuses={nodeStatuses} events={live.events} bind:selectedNodeID />
				{:else if version.isError || nodeTypes.isError}
					<div class="grid h-full place-items-center p-6 text-center">
						<div class="max-w-sm">
							<p class="text-sm text-muted-foreground">{message(version.isError ? version.error : nodeTypes.error)}</p>
							<Button class="mt-4" variant="outline" onclick={() => { void version.refetch(); void nodeTypes.refetch(); }}>{m.common_try_again()}</Button>
						</div>
					</div>
				{:else}
					<p aria-live="polite" class="grid h-full place-items-center text-sm text-muted-foreground">{m.executions_loading_graph()}</p>
				{/if}
				</div>
				{#if showAiLogs}
					<AiLogsPanel log={aiLog} nodeName={(id) => nodeNames.get(id) ?? id} running={!isTerminalStatus(status)} emptyText={m.executions_ai_logs_empty()} />
				{/if}
			</div>

			<!-- Node data (error/input/output/attachments) versus what the node's
			     code printed are different questions about the same run, so once
			     a Code node is selected they split into tabs — the same WAI-ARIA
			     pattern `properties-panel.svelte` uses for Parameters/Settings.
			     Every other node type has nothing to put on a Console tab, so it
			     stays untabbed for them rather than showing an empty tab. -->
			<aside aria-label={m.executions_node_data()} class="relative min-h-0 overflow-hidden rounded-lg border border-border">
			<RailGrip />
				{#if !selectedNodeID}
					<p class="grid h-full place-items-center p-6 text-center text-sm leading-6 text-muted-foreground">{m.executions_select_node_hint()}</p>
				{:else}
					<div class="flex h-full flex-col">
						<div class="border-b border-border px-4 py-3">
							<p class="text-xs font-medium text-muted-foreground">{m.executions_node()}</p>
							<h2 class="mt-1 truncate text-base font-semibold">{selectedNode?.name ?? selectedNodeID}</h2>
							{#if selectedNodeRuns.length > 1}
								<div class="mt-2">
									<RunSelector name={selectedNode?.name ?? selectedNodeID} index={activeRunIndex} total={selectedNodeRuns.length} onSelect={(index) => (selectedRunIndex = index)} />
								</div>
							{/if}
						<p class="mt-2">
							<StatusBadge status={selectedStatus} />
							{#if selectedRun && selectedRun.attempt > 1}
									<span class="ml-2 text-xs text-muted-foreground">{m.executions_attempt({ count: selectedRun.attempt })}</span>
								{/if}
							</p>
						</div>
						{#if isCodeNode}
							<div class="flex shrink-0 gap-3 border-b border-border px-4" role="tablist" tabindex="-1" aria-label={selectedNode?.name ?? selectedNodeID} onkeydown={(event) => {
								if (event.key === 'ArrowRight' || event.key === 'ArrowLeft' || event.key === 'ArrowUp' || event.key === 'ArrowDown') movePanelTab(event, panelTab);
							}}>
							<button bind:this={panelTabButtons.data} type="button" role="tab" id="run-tab-data" aria-controls="run-tabpanel" aria-selected={activePanelTab === 'data'} tabindex={activePanelTab === 'data' ? 0 : -1} class="h-7 border-b-2 border-transparent py-0 text-xs text-muted-foreground transition-colors aria-selected:border-(--kf-selection) aria-selected:font-medium aria-selected:text-foreground" onclick={() => (panelTab = 'data')}>{m.executions_node_data()}</button>
							<button bind:this={panelTabButtons.console} type="button" role="tab" id="run-tab-console" aria-controls="run-tabpanel" aria-selected={activePanelTab === 'console'} tabindex={activePanelTab === 'console' ? 0 : -1} class="h-7 border-b-2 border-transparent py-0 text-xs text-muted-foreground transition-colors aria-selected:border-(--kf-selection) aria-selected:font-medium aria-selected:text-foreground" onclick={() => (panelTab = 'console')}>{m.executions_console()}</button>
							</div>
						{/if}
						<div class="min-h-0 flex-1 space-y-4 overflow-y-auto p-4" role={isCodeNode ? 'tabpanel' : undefined} id={isCodeNode ? 'run-tabpanel' : undefined} aria-labelledby={isCodeNode ? `run-tab-${activePanelTab}` : undefined}>
							{#if attached && subNodeCallIds.length > 0}
								<section data-testid="sub-node-calls" class="space-y-2">
									<h3 class="text-sm font-medium">{attached.kind === 'tool' ? m.executions_ai_calls_of_tool() : m.executions_ai_calls_of_model()}</h3>
									<AiCallBrowser log={aiLog} layout="stack" groups={[{ key: selectedNodeID, name: selectedNode?.name ?? selectedNodeID, roots: subNodeCallIds, flat: true }]} />
								</section>
								<details>
									<summary class="cursor-pointer text-xs text-muted-foreground underline-offset-4 hover:underline">{m.executions_ai_node_config()}</summary>
									<div class="mt-3 space-y-4"><NodeRunData run={selectedRun} nodeKey={selectedNodeID} /></div>
								</details>
							{:else if !isCodeNode || activePanelTab === 'data'}
								<NodeRunData run={selectedRun} nodeKey={selectedNodeID} />
							{:else if selectedStatus === 'skipped'}
								<p class="text-sm leading-6 text-muted-foreground">{m.executions_node_unreached()}</p>
							{:else}
								<NodeConsole lines={printed.lines} truncated={printed.truncated} />
							{/if}
						</div>
					</div>
				{/if}
			</aside>
		</div>
		<ExecutionDeleteDialog bind:open={deleteOpen} count={1} busy={deleting} error={deleteError} onConfirm={() => void confirmDelete()} />
	{/if}
</section>
