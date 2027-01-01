<script lang="ts">
	import type { Component } from 'svelte';

	import CircleCheck from '@lucide/svelte/icons/circle-check';
	import CircleDashed from '@lucide/svelte/icons/circle-dashed';
	import CircleMinus from '@lucide/svelte/icons/circle-minus';
	import CircleX from '@lucide/svelte/icons/circle-x';
	import Clock from '@lucide/svelte/icons/clock';
	import LoaderCircle from '@lucide/svelte/icons/loader-circle';
	import TriangleAlert from '@lucide/svelte/icons/triangle-alert';

	import { Button } from '#lib/components/ui/button/index.js';
	import type { Connection, Definition, Node as WorkflowNode } from '#lib/api/generated/models/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { rootKey, type AiLog, type CallGroup } from '#lib/workflow-editor/ai-log.svelte.js';
	import { resolveDefinition } from '#lib/workflow-editor/document.js';
	import { formatDuration, runState, statusLabel, type RunState } from '#lib/workflow-editor/execution.js';
	import { logsColumnLayout } from '#lib/workflow-editor/logs-dock.svelte.js';
	import { nodeVisual } from '#lib/workflow-editor/node-visual.js';
	import type { RunAsking } from '#lib/workflow-editor/run-log.svelte.js';
	import { stepRows, type RunRow, type StepRow } from '#lib/workflow-editor/run-overview.js';

	import AiCallBrowser from './ai-call-browser.svelte';
	import NodeGlyph from './node-glyph.svelte';

	/**
	 * The Logs column of the dock under the canvas (FEAT-rwitwa).
	 *
	 * With a chat it lists the steps of the run it shows — the latest, or the
	 * one a message's "Show in logs" picked — in the order they ran, beside
	 * that run's model and tool calls. Without a chat it is the AI logs alone,
	 * as the strip under the canvas was. It draws no run data of its own: a
	 * row selects its node, and the inspector's Last run section shows it.
	 */
	let {
		rows,
		executionId = null,
		log,
		live = false,
		overview = false,
		nodes,
		connections = [],
		definitions,
		nodeName,
		selectedNodeId = null,
		onSelectNode,
		emptyText,
		asking = null
	}: {
		rows: RunRow[];
		/** The run the rows are of, once it has a record; null while it is live. */
		executionId?: string | null;
		/** The model and tool calls of the run shown. */
		log: AiLog;
		/** The run shown is in flight: an empty list is waiting, not empty. */
		live?: boolean;
		/** List the run's steps; off, the column is the AI logs alone. */
		overview?: boolean;
		/** The canvas, for names and icons, and for whether a row's node can still be selected. */
		nodes: WorkflowNode[];
		/** The canvas's wiring: an agent's sub-nodes are listed under it, as it used them. */
		connections?: Connection[];
		definitions: Definition[];
		/** A node's name in the graph that ran, for a step the canvas no longer has. */
		nodeName: (id: string) => string;
		selectedNodeId?: string | null;
		onSelectNode: (id: string) => void;
		/** What the AI logs say once a run is over and made no call. */
		emptyText: string;
		/** What the run waits for somebody to do, and the page they do it on. */
		asking?: RunAsking | null;
	} = $props();

	const byId = $derived(new Map(nodes.map((node) => [node.id, node])));
	// The steps as they ran, each agent followed by what it used (BUG-q3jhz8).
	const lines = $derived<StepRow[]>(stepRows(rows, connections, nodes, log.calls.values()));
	const groups = $derived<CallGroup[]>(
		log.nodeIds.map((id) => ({ key: id, name: nodeName(id), roots: log.children.get(rootKey(id)) ?? [], dropped: log.dropped.get(id) }))
	);
	const calls = $derived(log.calls.size);

	// The column is as wide as the person left it beside the chat, often far
	// narrower than the window, so its layout follows its own measured width:
	// one value (logsColumnLayout) puts the step list beside or above the call
	// browser and tells the browser whether to split, so the two never
	// disagree at the threshold.
	let width = $state(0);
	const layout = $derived(logsColumnLayout(width, overview));
	const sideBySide = $derived(layout.sideBySide);

	// Each state has a glyph of its own, so a row never reads on colour alone;
	// the tones are the run-state tokens the canvas badges use.
	const STATE_ICONS: Record<RunState, { icon: Component; tone: string }> = {
		running: { icon: LoaderCircle, tone: 'animate-spin text-(--kf-info) motion-reduce:animate-none' },
		success: { icon: CircleCheck, tone: 'text-(--kf-success)' },
		warning: { icon: TriangleAlert, tone: 'text-(--kf-warning)' },
		error: { icon: CircleX, tone: 'text-(--kf-danger)' },
		waiting: { icon: Clock, tone: 'text-(--kf-info)' },
		skipped: { icon: CircleMinus, tone: 'text-muted-foreground' }
	};
	const UNKNOWN_STATE = { icon: CircleDashed, tone: 'text-muted-foreground' };
</script>

{#snippet stepRow(row: RunRow)}
	{@const node = byId.get(row.nodeId)}
	{@const definition = node ? resolveDefinition(node.type, node.typeVersion, definitions) : null}
	{@const visual = definition ? nodeVisual(definition) : null}
	{@const state = runState({ status: row.status })}
	{@const shown = state ? STATE_ICONS[state] : UNKNOWN_STATE}
	{@const name = node?.name ?? nodeName(row.nodeId)}
	<shown.icon aria-hidden="true" class="size-3.5 shrink-0 {shown.tone}" />
	<span class="sr-only">{statusLabel(row.status)}:</span>
	<span class="grid size-4 shrink-0 place-items-center" style={visual ? `--node-accent: ${visual.accent}` : undefined} aria-hidden="true">
		{#if visual}<NodeGlyph {visual} class="size-4" iconClass="size-3.5" />{/if}
	</span>
	<span class="min-w-0 flex-1 truncate {row.status === 'skipped' ? 'text-muted-foreground' : 'font-medium'}">{name}</span>
	{#if row.runs > 1}
		<span class="shrink-0 text-muted-foreground">{m.canvas_run_count({ count: row.runs })}</span>
	{/if}
	{#if row.durationMs !== null}
		<span class="shrink-0 text-muted-foreground tabular-nums">{formatDuration(row.durationMs)}</span>
	{/if}
{/snippet}

<div class="flex h-full min-h-0 flex-col" bind:clientWidth={width}>
	{#if asking}
		<div class="flex shrink-0 items-start gap-3 border-b border-info/30 bg-(--kf-info-subtle) px-3 py-2" role="status" data-testid="run-question">
			<Clock aria-hidden="true" class="mt-1 size-3.5 shrink-0 text-(--kf-info)" />
			<div class="min-w-0 flex-1 text-xs leading-5">
				<p class="font-medium">{asking.question === undefined ? m.executions_waiting_form() : m.executions_waiting_question()}</p>
				<p class="max-h-24 overflow-y-auto whitespace-pre-wrap break-words text-muted-foreground">{asking.question ?? m.executions_waiting_form_body()}</p>
			</div>
			{#if asking.url}
				<Button size="xs" href={asking.url} target="_blank" rel="noopener">{asking.question === undefined ? m.executions_open_form() : m.executions_open_review_page()}</Button>
			{/if}
		</div>
	{/if}
	<div class="flex min-h-0 flex-1 {sideBySide ? 'flex-row' : 'flex-col'}" data-layout={sideBySide ? 'side-by-side' : 'stacked'}>
		{#if overview}
			<div class="min-h-0 overflow-y-auto {calls > 0 ? `shrink-0 border-border ${sideBySide ? 'w-64 border-r' : 'max-h-[45%] border-b'}` : 'flex-1'}">
				{#if rows.length === 0}
					<p class="grid h-full place-items-center p-4 text-center text-xs leading-5 text-muted-foreground" aria-live="polite">
						{live ? m.editor_logs_waiting() : m.editor_logs_empty()}
					</p>
				{:else}
					<ul class="py-1" aria-label={m.editor_logs_steps_aria()} data-testid="chat-logs-overview" data-execution-id={executionId ?? undefined}>
						{#each lines as row (row.key)}
							<li data-node-id={row.nodeId} data-status={row.status} data-depth={row.depth}>
								{#if byId.has(row.nodeId)}
									<button
										type="button"
										class="focus-inset flex h-7 w-full items-center gap-2 {row.depth ? 'pr-3 pl-8' : 'px-3'} text-left text-xs transition-colors hover:bg-(--kf-hover) aria-[current=true]:bg-(--kf-selection-row) aria-[current=true]:shadow-[inset_2px_0_0_var(--kf-selection)]"
										aria-current={selectedNodeId === row.nodeId ? 'true' : undefined}
										title={m.editor_logs_select_node({ name: byId.get(row.nodeId)?.name ?? '' })}
										onclick={() => onSelectNode(row.nodeId)}
									>
										{@render stepRow(row)}
									</button>
								{:else}
									<!-- Deleted since the run: listed, so the run reads whole, but
									     there is nothing on the canvas to select. -->
									<div class="flex h-7 items-center gap-2 {row.depth ? 'pr-3 pl-8' : 'px-3'} text-xs text-muted-foreground" title={m.editor_logs_not_on_canvas({ name: nodeName(row.nodeId) })}>
										{@render stepRow(row)}
									</div>
								{/if}
							</li>
						{/each}
					</ul>
				{/if}
			</div>
		{/if}
		{#if calls > 0}
			<div class="min-h-0 min-w-0 flex-1 {layout.browser === 'stack' ? 'overflow-y-auto p-2' : ''}" data-testid="ai-logs-panel">
				<AiCallBrowser {log} {groups} layout={layout.browser} />
			</div>
		{:else if !overview}
			<p class="grid h-full place-items-center p-4 text-center text-xs leading-5 text-muted-foreground" aria-live="polite" data-testid="ai-logs-panel">
				{live ? m.executions_ai_logs_waiting() : emptyText}
			</p>
		{/if}
	</div>
</div>
