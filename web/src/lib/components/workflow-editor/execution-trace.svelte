<script lang="ts">
	import { untrack } from 'svelte';

	import { message } from '#lib/api/http.js';
	import type { Definition, Document, ExecutionResource } from '#lib/api/generated/models/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import { StatusBadge } from '#lib/components/ui/status-badge/index.js';
	import AiCallBrowser from '#lib/components/workflow-editor/ai-call-browser.svelte';
	import AiLogsPanel from '#lib/components/workflow-editor/ai-logs-panel.svelte';
	import ExecutionCanvas from '#lib/components/workflow-editor/execution-canvas.svelte';
	import NodeConsole from '#lib/components/workflow-editor/node-console.svelte';
	import NodeRunData from '#lib/components/workflow-editor/node-run-data.svelte';
	import RailGrip from '#lib/components/workflow-editor/rail-grip.svelte';
	import RunSelector from '#lib/components/workflow-editor/run-selector.svelte';
	import * as m from '#lib/paraglide/messages.js';
	import { cn } from '#lib/utils.js';
	import { AiLog, callIdsOfSubNode, hasAiNodes, subNodeCalls } from '#lib/workflow-editor/ai-log.svelte.js';
	import { applyEvents, liveConsole, type ExecutionEvent } from '#lib/workflow-editor/event-stream.svelte.js';
	import { CODE_NODE_TYPE, errorDetail, errorTitle, latestNodeRuns, nodeRunsByNode, parseConsole, preferredNodeRun, prettyJSON, selectableNodeRuns } from '#lib/workflow-editor/execution.js';
	import { railWidth } from '#lib/workflow-editor/rail-width.svelte.js';

	/**
	 * The body of a past or running execution: its error, the graph it ran
	 * with the run drawn over it, its AI calls, and the per-node inspector.
	 *
	 * Two surfaces show it. The dashboard's execution page wraps it in a
	 * header with Stop, Retry and Delete, and feeds it the live event stream;
	 * the embedded trace (FEAT-t58m89) wraps it in a read-only header and
	 * feeds it nothing live, because an iframe's `EventSource` cannot carry
	 * the embed token and the embed polls the trace instead. Everything here
	 * is a read: no control in this component changes the run, so a surface
	 * that must not offer one gets that for free.
	 *
	 * The graph is passed in as plain values rather than as the queries that
	 * fetch it, so each surface keeps its own fetching (and its own token) and
	 * this component only decides what to draw for each state.
	 */
	let {
		execution,
		document,
		definitions,
		graphPending,
		graphError = null,
		onRetryGraph,
		events = [],
		running,
		canvasClass
	}: {
		execution: ExecutionResource;
		/** The document this execution ran (the pinned revision, or the draft it was queued with). */
		document: Document | undefined;
		definitions: Definition[] | undefined;
		/** The document is still being read. */
		graphPending: boolean;
		/** Why the document or the node catalogue could not be read; null when nothing failed. */
		graphError?: unknown;
		onRetryGraph: () => void;
		/** Live events received since the trace was fetched. An empty list draws the stored trace alone. */
		events?: ExecutionEvent[];
		/** The run has not reached a terminal state, so the AI log may still grow. */
		running: boolean;
		/** Sizes the canvas column; defaults to the dashboard page's. */
		canvasClass?: string;
	} = $props();

	let selectedNodeID = $state<string | null>(null);

	const runs = $derived(latestNodeRuns(execution.nodeRuns));
	const nodeStatuses = $derived(applyEvents(runs, events));
	// Every run of every node, kept: a loop body ran once per iteration, and
	// the inspector offers them all through a Run N of M selector instead of
	// pinning the tile to whatever the last row happened to be.
	const runGroups = $derived(nodeRunsByNode(execution.nodeRuns));
	const selectedNodeRuns = $derived(selectedNodeID ? selectableNodeRuns(runGroups.get(selectedNodeID) ?? []) : []);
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
	const selectedNode = $derived(selectedNodeID ? ((document?.nodes ?? []).find((node) => node.id === selectedNodeID) ?? null) : null);
	const selectedStatus = $derived((selectedNodeID ? nodeStatuses.get(selectedNodeID) : undefined) ?? selectedRun?.status ?? 'skipped');

	// Only a Code node can print, so its Console tab is the one bit of this
	// panel that is node-type-specific rather than node-run-specific.
	const isCodeNode = $derived(selectedNode?.type === CODE_NODE_TYPE);

	/**
	 * What the selected node printed.
	 *
	 * The persisted trace wins once it has this node's run: the trace is only
	 * refetched when the whole *execution* ends, so for the entire span of an
	 * in-progress run — including after this one node has itself finished —
	 * there is no run row for it yet, and the live feed is the only source.
	 * The moment the trace is refetched, `selectedRun.console` becomes
	 * authoritative and this falls back to it.
	 */
	const printed = $derived(parseConsole(selectedRun?.console) ?? (selectedNodeID ? liveConsole(selectedNodeID, events) : { lines: [], truncated: false }));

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
	 * The model and tool calls of this run's AI nodes (FEAT-ky75b5).
	 *
	 * One log takes both sources: the live feed while the run is in flight,
	 * and the stored log of each node run once the trace has it, which wins.
	 * The writes are untracked because the log is read to be written — a call
	 * is merged into what is held — and an effect that tracked those reads
	 * would re-run on its own writes.
	 *
	 * The log is cleared when the execution changes, which is read through a
	 * derived id: the execution prop changes identity on every refetch, and
	 * clearing on each one would drop the calls only the live feed held.
	 */
	const aiLog = new AiLog();
	const executionID = $derived(execution.id);
	$effect(() => {
		void executionID;
		untrack(() => aiLog.clear());
	});
	$effect(() => {
		const feed = events;
		untrack(() => aiLog.applyFeed(feed));
	});
	$effect(() => {
		const nodeRuns = execution.nodeRuns;
		untrack(() => aiLog.seed(nodeRuns));
	});
	const showAiLogs = $derived(aiLog.calls.size > 0 || hasAiNodes(document?.connections));
	const nodeNames = $derived(new Map((document?.nodes ?? []).map((node) => [node.id, node.name])));
	// A chat model or tool attached to an agent ran nothing of its own: its
	// row holds the descriptor it handed over. What it did is the agent's
	// calls through it, so those are what the inspector shows for it.
	const attached = $derived(selectedNodeID ? subNodeCalls(document?.connections, selectedNodeID) : null);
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

{#if execution.error}
	<div role="alert" class="rounded-xl border border-destructive/25 bg-destructive/5 p-4">
		<h2 class="text-sm font-medium text-destructive">{m.executions_error_heading()}</h2>
		<p class="mt-1 text-xs font-medium break-words text-destructive">{errorTitle(execution.error)}</p>
		{#if errorDetail(execution.error)}
			<p class="mt-1 text-xs leading-5 break-words text-muted-foreground">{errorDetail(execution.error)}</p>
		{/if}
		<details class="mt-2">
			<summary class="cursor-pointer text-xs text-muted-foreground underline-offset-4 hover:underline">{m.executions_full_error_json()}</summary>
			<pre class="mt-2 max-h-40 overflow-auto rounded-lg bg-background p-3 font-mono text-[0.6875rem] leading-5 break-all whitespace-pre-wrap text-muted-foreground">{prettyJSON(execution.error)}</pre>
		</details>
		<Button class="mt-2" variant="outline" onclick={() => copyText(prettyJSON(execution.error), 'error')}>{m.executions_copy_error()}</Button>
		{#if copied === 'error'}<span class="ml-2 text-xs text-muted-foreground" role="status">{m.executions_copied()}</span>{/if}
	</div>
{/if}

<div class="grid gap-3 lg:grid-cols-[minmax(0,1fr)_var(--rail)]" style="--rail: {railWidth.px}px">
	<div class={cn('flex h-[34rem] flex-col overflow-hidden rounded-lg border border-border lg:h-[calc(100dvh-13rem)] lg:min-h-[34rem]', canvasClass)}>
		<div class="min-h-0 flex-1">
		{#if graphPending}
			<p aria-live="polite" class="grid h-full place-items-center text-sm text-muted-foreground">{m.executions_loading_graph()}</p>
		{:else if document && definitions}
			<ExecutionCanvas {document} {definitions} {runs} nodeRuns={execution.nodeRuns} statuses={nodeStatuses} {events} bind:selectedNodeID />
		{:else if graphError}
			<div class="grid h-full place-items-center p-6 text-center">
				<div class="max-w-sm">
					<p class="text-sm text-muted-foreground">{message(graphError)}</p>
					<Button class="mt-4" variant="outline" onclick={onRetryGraph}>{m.common_try_again()}</Button>
				</div>
			</div>
		{:else}
			<p aria-live="polite" class="grid h-full place-items-center text-sm text-muted-foreground">{m.executions_loading_graph()}</p>
		{/if}
		</div>
		{#if showAiLogs}
			<AiLogsPanel log={aiLog} nodeName={(id) => nodeNames.get(id) ?? id} {running} emptyText={m.executions_ai_logs_empty()} />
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
							<div class="mt-3 space-y-4"><NodeRunData run={selectedRun} nodeKey={selectedNodeID} executionId={executionID} /></div>
						</details>
					{:else if !isCodeNode || activePanelTab === 'data'}
						<NodeRunData run={selectedRun} nodeKey={selectedNodeID} executionId={executionID} />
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
