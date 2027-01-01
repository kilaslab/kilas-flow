<script lang="ts">
	import { Handle, Position, useNodeConnections, type NodeProps } from '@xyflow/svelte';

	import * as m from '#lib/paraglide/messages.js';
	import type { EditorFlowNode } from '#lib/workflow-editor/document.js';
	import { runCaption, runState } from '#lib/workflow-editor/execution.js';
	import {
		TILE,
		attachmentPorts,
		friendlyOriginalType,
		glyphClass,
		hubMinWidth,
		labelsAttachments,
		mainPorts,
		nodeChromeBorder,
		nodeChromeShadow,
		nodeIconBadgeClass,
		nodeIconHasBadge,
		nodeSubtitle,
		nodeVisual,
		placeholderDefinition,
		portOffset,
		portsInRows,
		slotOffset,
		slotWidth,
		tallTile
	} from '#lib/workflow-editor/node-visual.js';
	import NodeGlyph from './node-glyph.svelte';
	import { portLabel, resolvedPorts } from '#lib/workflow-editor/ports.js';
	import { getRunOverlay } from '#lib/workflow-editor/run-overlay.svelte.js';

	import RunStateDecoration from './run-state-decoration.svelte';

	/**
	 * The replay node keeps the editor node's geometry and ports so a graph reads
	 * the same in both views — both import the same tile table, so that holds by
	 * construction. The run it replays is drawn by the same decoration and the
	 * same `data-run-state` rules the editor uses (FEAT-4bvcrb); the ports and
	 * the glyph keep the node's own category colour, so a status never repaints
	 * them.
	 */
	let { id, data, selected }: NodeProps<EditorFlowNode> = $props();

	const sourceConnections = useNodeConnections({ handleType: 'source' });
	const targetConnections = useNodeConnections({ handleType: 'target' });

	const node = $derived(data.workflowNode);
	// An import placeholder is drawn as the editor draws it: only the ports its
	// edges use, and the readable name of the type it stands in for.
	const isPlaceholder = $derived(node.type === 'kilasflow.unsupported');
	const definition = $derived(
		isPlaceholder
			? placeholderDefinition(
					data.definition,
					new Set(targetConnections.current.map((connection) => connection.targetHandle)),
					new Set(sourceConnections.current.map((connection) => connection.sourceHandle))
				)
			: data.definition
	);
	const subtitle = $derived(
		isPlaceholder
			? friendlyOriginalType(typeof node.parameters?.originalType === 'string' ? node.parameters.originalType : null)
			: nodeSubtitle(node, data.definition)
	);
	// A node with no run record was never reached, which reads as skipped.
	const overlay = getRunOverlay();
	const run = $derived(overlay?.nodes.get(id) ?? { status: 'skipped' });
	const runVisual = $derived(runState(run));
	const runNote = $derived(runCaption(run));
	const reached = $derived(runVisual !== 'skipped');

	// Resolved, not declared: the ports a configuration adds — a Switch's
	// rules, a Merge's inputs, the Error output of a node on "continue using
	// error output" — carry edges in the replay too, and an edge whose handle
	// is missing is silently not drawn (the failed items' branch vanished).
	const ports = $derived(resolvedPorts(node, definition));
	// The tile is cut from the same resolved ports the handles are drawn from.
	const visual = $derived(nodeVisual(definition, ports));
	const mainInputs = $derived(mainPorts(ports.inputs));
	const mainOutputs = $derived(mainPorts(ports.outputs));
	const attachmentInputs = $derived(attachmentPorts(ports.inputs));
	const attachmentOutputs = $derived(attachmentPorts(ports.outputs));
	const showOutputLabels = $derived(mainOutputs.length > 1);
	const rows = $derived(portsInRows(mainOutputs.length));
	const tall = $derived(tallTile(visual.shape, mainInputs.length, mainOutputs.length));
	const slotLabels = $derived(labelsAttachments(attachmentInputs.length));

	const chrome = $derived({ selected: Boolean(selected) });
	const border = $derived(nodeChromeBorder(chrome));
	const shadow = $derived(nodeChromeShadow(chrome));
</script>

<div
	class="relative {node.disabled ? 'opacity-45 grayscale' : ''}"
	style={`--node-accent: ${visual.accent}`}
	data-run-status={run.status}
	data-run-state={runVisual ?? undefined}
	data-selected={selected ? 'true' : undefined}
	data-disabled={node.disabled ? 'true' : undefined}
	data-pinned={data.pinned ? 'true' : undefined}
>
	<div class="kf-node-tile flex items-center justify-center gap-3 border bg-card {TILE[visual.shape]}" style={`border-color: ${border}; box-shadow: ${shadow}`} style:height={tall ? `${tall.height}px` : undefined} style:min-width={visual.shape === 'hub' ? `${hubMinWidth(attachmentInputs.length)}px` : undefined}>
		<span
			class={nodeIconBadgeClass(visual.shape)}
			style={nodeIconHasBadge(visual.shape) ? 'border-color: color-mix(in oklch, var(--node-accent) 32%, transparent); background: color-mix(in oklch, var(--node-accent) 16%, transparent)' : undefined}
		>
			<NodeGlyph {visual} class={glyphClass(visual.shape)} />
		</span>
		{#if visual.shape === 'hub'}
			<!-- As in the editor: all a hub says is in its tile, clear of its slots. -->
			<span class="flex min-w-0 flex-col {subtitle || runNote ? 'flex-1' : ''}">
				<span class="truncate text-xs font-semibold leading-tight {node.disabled ? 'line-through' : ''}" title={node.name}>{node.name}</span>
				{#if subtitle}
					<span data-node-subtitle class="truncate font-sans text-2xs leading-tight text-muted-foreground [contain:inline-size]" title={subtitle}>{subtitle}</span>
				{/if}
				{#if runNote}
					<span class="kf-run-caption truncate [contain:inline-size]" data-run-caption={node.id} title={runNote}>{runNote}</span>
				{/if}
			</span>
		{/if}
	</div>

	<RunStateDecoration view={run} pinned={Boolean(data.pinned)} />

	{#if visual.shape !== 'hub'}
		<div class="pointer-events-none absolute left-1/2 top-full w-32 -translate-x-1/2 pt-1 text-center">
			<p class="line-clamp-2 break-words text-xs font-semibold leading-tight {node.disabled ? 'line-through' : ''}" class:text-muted-foreground={!reached} title={node.name}>{node.name}</p>
			{#if subtitle}
				<p data-node-subtitle class="truncate pt-0 font-sans text-2xs leading-tight text-muted-foreground">{subtitle}</p>
			{/if}
			{#if runNote}
				<p class="kf-run-caption" data-run-caption={node.id}>{runNote}</p>
			{/if}
		</div>
	{/if}

	{#each mainInputs as port, index (port.name)}
		<Handle type="target" id={port.name} position={Position.Left} isConnectable={false} style={`top: ${portOffset(index, mainInputs.length)}`} aria-label={m.executions_main_input_aria({ name: node.name, port: port.name })}>
			<span class="kf-port"></span>
		</Handle>
	{/each}

	{#each mainOutputs as port, index (port.name)}
		{@const top = portOffset(index, mainOutputs.length)}
		<Handle type="source" id={port.name} position={Position.Right} isConnectable={false} style={`top: ${top}`} aria-label={m.executions_main_output_aria({ name: node.name, port: port.name })}>
			<span class="kf-port"></span>
		</Handle>
		{#if rows}
			<!-- On the wire and on the canvas's own ground, as in the editor. -->
			<span data-output-label={port.name} class="pointer-events-none absolute left-full ml-6 max-w-24 -translate-y-1/2 truncate whitespace-nowrap rounded-sm bg-(--kf-canvas) pr-1 font-sans text-2xs text-muted-foreground" style={`top: ${top}`}>{portLabel(port)}</span>
		{:else if showOutputLabels}
			<!-- Above the wire, as in the editor: centred on the handle the outgoing
			     edge struck the label through. -->
			<span class="pointer-events-none absolute left-full ml-3 max-w-20 -translate-y-full truncate whitespace-nowrap font-sans text-2xs text-muted-foreground" style={`top: calc(${top} - 0.375rem)`}>{portLabel(port)}</span>
		{/if}
	{/each}

	{#each attachmentInputs as port, index (port.name)}
		{@const left = slotOffset(index, attachmentInputs.length)}
		<Handle type="target" id={port.name} position={Position.Bottom} isConnectable={false} style={`left: ${left}`} aria-label={m.executions_attachment_input_aria({ name: node.name, port: port.name })}>
			<span class="kf-port kf-port-attachment"></span>
		</Handle>
		<!-- One slot each, as in the editor. -->
		{#if slotLabels}
			<span
				class="pointer-events-none absolute line-clamp-2 -translate-x-1/2 break-words text-center font-sans text-2xs leading-tight text-muted-foreground"
				style={`left: ${left}; top: calc(100% + 0.5rem); width: ${slotWidth(attachmentInputs.length)}`}
				title={portLabel(port)}
				data-attachment-label={port.name}><span class="rounded-sm bg-(--kf-canvas) box-decoration-clone">{portLabel(port)}</span></span
			>
		{/if}
	{/each}

	{#each attachmentOutputs as port, index (port.name)}
		<Handle type="source" id={port.name} position={Position.Top} isConnectable={false} style={`left: ${portOffset(index, attachmentOutputs.length)}`} aria-label={m.executions_attachment_output_aria({ name: node.name, port: port.name })}>
			<span class="kf-port kf-port-attachment"></span>
		</Handle>
	{/each}
</div>
