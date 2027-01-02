<script lang="ts">
	import { untrack } from 'svelte';

	import { Background, BackgroundVariant, Controls, SvelteFlow, type EdgeTypes } from '@xyflow/svelte';

	import type { Definition, Document, ExecutionNodeRunResource } from '#lib/api/generated/models/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { documentFromCanvas, type EditorFlowEdge, type EditorFlowNode } from '#lib/workflow-editor/document.js';
	import { runOverlayViews, type ExecutionEvent } from '#lib/workflow-editor/event-stream.svelte.js';
	import { nodeRunStatus, runStateLabel } from '#lib/workflow-editor/execution.js';
	import { createRunOverlay, setRunOverlay, syncRunViews } from '#lib/workflow-editor/run-overlay.svelte.js';

	import CanvasEdge from './canvas-edge.svelte';
	import ExecutionCanvasNode from './execution-canvas-node.svelte';

	let {
		document,
		definitions,
		runs,
		/** The whole durable trace, every run of every node: edge counts sum
		     across a loop node's iterations rather than reading the last one. */
		nodeRuns = null,
		statuses,
		events = [],
		selectedNodeID = $bindable(null)
	}: {
		document: Document;
		definitions: Definition[];
		runs: Map<string, ExecutionNodeRunResource>;
		nodeRuns?: ExecutionNodeRunResource[] | null;
		// Node statuses folded from the durable trace plus any live events, so
		// the canvas has one source rather than two that can disagree.
		statuses?: Map<string, string>;
		/** The live feed since the trace was fetched: what is running or waiting now. */
		events?: ExecutionEvent[];
		selectedNodeID?: string | null;
	} = $props();

	const nodeTypes = { workflow: ExecutionCanvasNode };
	// The editor's own wire, which draws the item count and the running dash
	// off the overlay; with no canvas actions in context it offers no edits.
	const edgeTypes = { smoothstep: CanvasEdge, default: CanvasEdge } as unknown as EdgeTypes;
	// One fold of trace and feed, shared with the editor canvas. The nodes and
	// wires read it by key through the overlay, so a live event redraws only
	// what it changed.
	const views = $derived(runOverlayViews(document, definitions, nodeRuns, events));
	const overlay = createRunOverlay();
	setRunOverlay(overlay);
	$effect(() => {
		syncRunViews(overlay.nodes, views.nodes);
		syncRunViews(overlay.edges, views.edges);
	});
	const projection = $derived(documentFromCanvas(document, definitions));

	// Svelte Flow needs to own these arrays, but the execution view never writes
	// back: every mutation affordance below is disabled, so the bound arrays only
	// ever carry selection state.
	let nodes = $state.raw<EditorFlowNode[]>([]);
	let edges = $state.raw<EditorFlowEdge[]>([]);

	$effect(() => {
		nodes = projection.nodes.map((node) => {
			const runStatus = statuses?.get(node.id) ?? nodeRunStatus(node.id, runs);
			return {
				...node,
				draggable: false,
				connectable: false,
				deletable: false,
				selected: node.id === selectedNodeID,
				// The name says how the step went; the editor's description is not here.
				domAttributes: undefined,
				// Status is the reason this view exists, so it goes in the name the
				// node announces rather than only in a badge and a `title`.
				ariaLabel: `${node.ariaLabel}: ${runStateLabel(views.nodes.get(node.id) ?? { status: runStatus })}`
			};
		});
		edges = projection.edges.map((edge) => {
			const count = views.edges.get(edge.id)?.items;
			// A source that recorded no output has nothing to count, and that is
			// not the same as an edge that carried zero items: only the first
			// gets no label at all. The count itself is the catalog's one item
			// message, the same one the dashboard counts with.
			const items = count === undefined ? null : m.common_item_count({ count });
			return {
				...edge,
				deletable: false,
				selectable: false,
				// The name the edge announces carries the same count as the label
				// the wire draws, from the one message, so the two cannot drift.
				ariaLabel: `${edge.ariaLabel}${items === null ? '' : `, ${items}`}`
			};
		});
	});

	function onSelectionChange({ nodes: selected }: { nodes: EditorFlowNode[] }) {
		// It tells of an empty selection as it mounts, before it has the nodes. The step that
		// the page opens on stays.
		if (untrack(() => nodes).length === 0) return;
		selectedNodeID = selected[0]?.id ?? null;
	}

	/**
	 * SvelteFlow's own control chrome, in the runtime locale.
	 *
	 * The zoom buttons carry these as both their accessible name and their
	 * tooltip, so they are copy a sighted user reads — the library ships them in
	 * English and reads the override out of this prop. Derived rather than
	 * declared, so flipping the locale re-labels the buttons without a remount.
	 */
	const ariaLabels = $derived({
		'controls.ariaLabel': m.canvas_controls_aria(),
		'controls.zoomIn.ariaLabel': m.canvas_zoom_in(),
		'controls.zoomOut.ariaLabel': m.canvas_zoom_out(),
		'controls.fitView.ariaLabel': m.canvas_fit_view(),
		'node.a11yDescription.default': m.canvas_keys_replay(),
		'node.a11yDescription.keyboardDisabled': m.canvas_keys_replay()
	});
</script>

<div class="relative size-full" data-testid="execution-canvas">
	<SvelteFlow
		bind:nodes
		bind:edges
		{nodeTypes}
		{edgeTypes}
		fitView
		fitViewOptions={{ padding: 0.12, maxZoom: 1 }}
		zoomOnScroll={false}
		preventScrolling={false}
		minZoom={0.3}
		nodesDraggable={false}
		nodesConnectable={false}
		elementsSelectable
		deleteKey={null}
		onselectionchange={onSelectionChange}
		ariaLabelConfig={ariaLabels}
	>
		<Background variant={BackgroundVariant.Dots} gap={16} size={1} patternColor="var(--border)" />
		<Controls showLock={false} />
	</SvelteFlow>

	<p class="pointer-events-none absolute left-2 top-2 z-10 rounded-md border border-border bg-card/90 px-1 py-0 text-2xs font-medium text-muted-foreground backdrop-blur">
		{m.executions_read_only_replay()}
	</p>
</div>
