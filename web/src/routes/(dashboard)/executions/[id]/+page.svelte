<script lang="ts">
	import { untrack } from 'svelte';

	import { page } from '$app/state';
	import ArrowLeft from '@lucide/svelte/icons/arrow-left';
	import ChevronLeft from '@lucide/svelte/icons/chevron-left';
	import ChevronRight from '@lucide/svelte/icons/chevron-right';
	import Paperclip from '@lucide/svelte/icons/paperclip';

	import { message } from '$lib/api/http';
	import { cancelExecution, createGetExecution } from '$lib/api/generated/executions/executions';
	import { createListNodeTypes } from '$lib/api/generated/nodes/nodes';
	import { createGetWorkflowVersion } from '$lib/api/generated/workflows/workflows';
	import type { Definition, ExecutionResource, WorkflowVersionResource } from '$lib/api/generated/models';
	import { Button } from '$lib/components/ui/button';
	import { StatusBadge } from '$lib/components/ui/status-badge';
	import ExecutionCanvas from '$lib/components/workflow-editor/execution-canvas.svelte';
	import NodeConsole from '$lib/components/workflow-editor/node-console.svelte';
	import RailGrip from '$lib/components/workflow-editor/rail-grip.svelte';
	import { railWidth } from '$lib/workflow-editor/rail-width.svelte';
	import { hasStatus } from '$lib/workflow-editor/save-feedback';
	import { actorName } from '$lib/workflow-editor/version-history';
	import * as m from '$lib/paraglide/messages.js';
	import { applyEvents, executionEvents, isTerminalStatus, latestExecutionStatus, liveConsole } from '$lib/workflow-editor/event-stream.svelte';
	import {
		binaryAttachments,
		CODE_NODE_TYPE,
		executionDurationMs,
		formatBytes,
		formatDuration,
		formatTimestamp,
		latestNodeRuns,
		nodeRunsByNode,
		parseConsole,
		preferredNodeRun,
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
	// Replay the revision this execution pinned, not the workflow's current
	// draft: the graph may have changed many times since the run.
	const version = createGetWorkflowVersion<WorkflowVersionResource>(
		() => execution.data?.workflowId ?? '',
		() => execution.data?.workflowVersionId ?? '',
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
	// Payloads never leave the server's binary store, so the inspector lists
	// what an attachment *is* — name, type, size — and never tries to render
	// one. There is nothing to render: the API serves the reference only.
	const attachments = $derived(binaryAttachments(selectedRun?.output));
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

	function asJSON(value: unknown): string {
		if (value === undefined || value === null) return 'null';
		try {
			return JSON.stringify(value, null, 2);
		} catch {
			return String(value);
		}
	}

	/** A wrapped error title: the message first, never a sideways-scrolling blob. */
	function errorTitle(error: unknown): string {
		if (typeof error === 'string') return error;
		if (error !== null && typeof error === 'object') {
			const record = error as Record<string, unknown>;
			if (typeof record.message === 'string' && record.message) return record.message;
			if (typeof record.code === 'string' && record.code) return record.code;
		}
		return m.executions_run_failed();
	}

	/** The rest of the error record, when it carries more than the title. */
	function errorDetail(error: unknown): string | null {
		if (error === null || typeof error !== 'object' || Array.isArray(error)) return null;
		const record = error as Record<string, unknown>;
		const extras = Object.entries(record).filter(([key, value]) => key !== 'message' && typeof value !== 'object' && value !== undefined && value !== null && String(value) !== '');
		if (extras.length === 0) return null;
		return extras.map(([key, value]) => `${key}: ${String(value)}`).join(' · ');
	}

	let copied = $state<string | null>(null);

	async function copyText(text: string, key: string) {
		try {
			await navigator.clipboard.writeText(text);
			copied = key;
		} catch {
			copied = null;
		}
	}

	/** Payloads over this size are hidden behind an explicit opt-in: dumping
	 * megabytes of JSON into <pre> blocks is what made realistic runs hang
	 * the tab. The count still shows, so nothing reads as missing. */
	const LARGE_PAYLOAD_CHARS = 200_000;

	function payloadSize(value: unknown): number {
		return asJSON(value).length;
	}

	/** The "(1,234 chars)" note that sits beside Input and Output once a node is picked. */
	function payloadChars(value: unknown): string {
		return ` (${m.executions_char_count({ count: payloadSize(value).toLocaleString() })})`;
	}

	let expandedPayloads = $state<Set<string>>(new Set());

	function payloadExpanded(key: string): boolean {
		return expandedPayloads.has(key);
	}

	function expandPayload(key: string) {
		expandedPayloads = new Set(expandedPayloads).add(key);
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
					{/if}
				</div>
				<p class="mt-1 font-mono text-xs text-muted-foreground">{execution.data.id}</p>
				<p class="mt-1 text-xs">
					<a class="rounded text-(--kf-accent-text) underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2" href={`/app/workflows/${execution.data.workflowId}`}>{m.executions_open_workflow()}</a>
					<span class="text-muted-foreground"> · {version.data?.document.name ?? execution.data.workflowId}</span>
				</p>
				{#if stopError}<p role="alert" class="mt-1 text-xs text-destructive">{m.executions_stop_failed({ message: stopError })}</p>{/if}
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
					<pre class="mt-2 max-h-40 overflow-auto rounded-lg bg-background p-3 font-mono text-[0.6875rem] leading-5 break-all whitespace-pre-wrap text-muted-foreground">{asJSON(execution.data.error)}</pre>
				</details>
				<Button class="mt-2" variant="outline" onclick={() => copyText(asJSON(execution.data.error), 'error')}>{m.executions_copy_error()}</Button>
				{#if copied === 'error'}<span class="ml-2 text-xs text-muted-foreground" role="status">{m.executions_copied()}</span>{/if}
			</div>
		{/if}

		<div class="grid gap-3 lg:grid-cols-[minmax(0,1fr)_var(--rail)]" style="--rail: {railWidth.px}px">
			<div class="h-[26rem] overflow-hidden rounded-lg border border-border lg:h-[calc(100dvh-13rem)] lg:min-h-[26rem]">
				{#if version.isPending}
					<p aria-live="polite" class="grid h-full place-items-center text-sm text-muted-foreground">{m.executions_loading_graph()}</p>
				{:else if version.data && nodeTypes.data}
					<ExecutionCanvas document={version.data.document} definitions={nodeTypes.data} {runs} nodeRuns={execution.data?.nodeRuns} statuses={nodeStatuses} bind:selectedNodeID />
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

			<!-- Node data (error/input/output/attachments) versus what the node's
			     code printed are different questions about the same run, so once
			     a Code node is selected they split into tabs — the same WAI-ARIA
			     pattern `properties-panel.svelte` uses for Parameters/Settings.
			     Every other node type has nothing to put on a Console tab, so it
			     stays untabbed for them rather than showing an empty tab. -->
			{#snippet nodeData()}
				{#if !selectedRun}
					<p class="text-sm leading-6 text-muted-foreground">{m.executions_node_unreached()}</p>
				{:else}
					{#if selectedRun.error}
						<div>
							<h3 class="text-sm font-medium text-destructive">{m.executions_error()}</h3>
							<p class="mt-1 text-xs font-medium break-words text-destructive">{errorTitle(selectedRun.error)}</p>
							{#if errorDetail(selectedRun.error)}
								<p class="mt-1 text-xs leading-5 break-words text-muted-foreground">{errorDetail(selectedRun.error)}</p>
							{/if}
						<details class="mt-2">
							<summary class="cursor-pointer text-xs text-muted-foreground underline-offset-4 hover:underline">{m.executions_full_error_json()}</summary>
							<pre class="mt-2 overflow-x-auto rounded-lg bg-destructive/5 p-3 font-mono text-[0.6875rem] leading-5 break-all whitespace-pre-wrap text-destructive">{asJSON(selectedRun.error)}</pre>
						</details>
					</div>
					{/if}
					<div>
						<h3 class="text-sm font-medium">{m.executions_input()}{selectedNodeID ? payloadChars(selectedRun.input) : ''}</h3>
						{#if payloadSize(selectedRun.input) > LARGE_PAYLOAD_CHARS && !payloadExpanded(`input:${selectedNodeID}`)}
							<div class="mt-2 rounded-lg border border-border bg-muted/40 p-3">
								<p class="text-xs leading-5 text-muted-foreground">{m.executions_payload_too_large({ count: payloadSize(selectedRun.input).toLocaleString() })}</p>
								<Button class="mt-2" variant="outline" onclick={() => expandPayload(`input:${selectedNodeID}`)}>{m.executions_show_anyway()}</Button>
							</div>
						{:else}
							<pre class="mt-2 max-h-96 overflow-auto rounded-lg bg-muted p-3 font-mono text-[0.6875rem] leading-5 break-all whitespace-pre-wrap">{asJSON(selectedRun.input)}</pre>
						{/if}
					</div>
					<div>
						<h3 class="text-sm font-medium">{m.executions_output()}{selectedNodeID ? payloadChars(selectedRun.output) : ''}</h3>
						{#if payloadSize(selectedRun.output) > LARGE_PAYLOAD_CHARS && !payloadExpanded(`output:${selectedNodeID}`)}
							<div class="mt-2 rounded-lg border border-border bg-muted/40 p-3">
								<p class="text-xs leading-5 text-muted-foreground">{m.executions_payload_too_large({ count: payloadSize(selectedRun.output).toLocaleString() })}</p>
								<Button class="mt-2" variant="outline" onclick={() => expandPayload(`output:${selectedNodeID}`)}>{m.executions_show_anyway()}</Button>
							</div>
						{:else}
							<pre class="mt-2 max-h-96 overflow-auto rounded-lg bg-muted p-3 font-mono text-[0.6875rem] leading-5 break-all whitespace-pre-wrap">{asJSON(selectedRun.output)}</pre>
						{/if}
					</div>
					{#if attachments.length > 0}
						<div>
							<h3 class="text-sm font-medium">{m.executions_attachments()}</h3>
							<ul class="mt-2 space-y-2">
								{#each attachments as attachment (`${attachment.port}:${attachment.item}:${attachment.property}`)}
									<li class="flex items-start gap-2 rounded-lg border border-border px-3 py-2">
										<Paperclip class="mt-1 size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
										<div class="min-w-0">
											<p class="truncate text-xs font-medium">{attachment.reference.fileName || attachment.property}</p>
											<p class="mt-1 text-xs text-muted-foreground">
												{attachment.reference.mediaType || m.executions_unknown_media_type()} · {formatBytes(attachment.reference.size)} · {m.executions_attachment_item({ index: attachment.item + 1 })}
											</p>
										</div>
									</li>
								{/each}
							</ul>
							<p class="mt-2 text-xs text-muted-foreground">{m.executions_contents_server_held()}</p>
						</div>
					{/if}
					<p class="text-xs text-muted-foreground">
						{formatTimestamp(selectedRun.startedAt)} · {formatDuration(executionDurationMs(selectedRun))}
					</p>
				{/if}
			{/snippet}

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
								<!-- A loop body ran once per iteration; this selector is the
								     only way back to what the earlier ones carried. -->
								<div class="mt-2 flex items-center gap-1" role="group" aria-label={m.executions_run_selector_aria({ name: selectedNode?.name ?? selectedNodeID })}>
									<button
										type="button"
										class="grid size-6 place-items-center rounded-md border border-border text-muted-foreground transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring disabled:pointer-events-none disabled:opacity-40"
										aria-label={m.executions_previous_run()}
										disabled={activeRunIndex <= 0}
										onclick={() => (selectedRunIndex = Math.max(0, activeRunIndex - 1))}
									>
										<ChevronLeft aria-hidden="true" class="size-3.5" />
									</button>
									<span class="min-w-24 text-center text-xs text-muted-foreground">{m.executions_run_of({ n: activeRunIndex + 1, total: selectedNodeRuns.length })}</span>
									<button
										type="button"
										class="grid size-6 place-items-center rounded-md border border-border text-muted-foreground transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring disabled:pointer-events-none disabled:opacity-40"
										aria-label={m.executions_next_run()}
										disabled={activeRunIndex >= selectedNodeRuns.length - 1}
										onclick={() => (selectedRunIndex = Math.min(selectedNodeRuns.length - 1, activeRunIndex + 1))}
									>
										<ChevronRight aria-hidden="true" class="size-3.5" />
									</button>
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
							{#if !isCodeNode || activePanelTab === 'data'}
								{@render nodeData()}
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
	{/if}
</section>
