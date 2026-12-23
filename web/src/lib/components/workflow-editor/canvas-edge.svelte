<script lang="ts">
	import { BaseEdge, EdgeLabel, EdgeReconnectAnchor, useStore, type EdgeProps } from '@xyflow/svelte';
	import Plus from '@lucide/svelte/icons/plus';
	import Trash2 from '@lucide/svelte/icons/trash-2';

	import * as m from '#lib/paraglide/messages.js';
	import { getCanvasActions } from '#lib/workflow-editor/canvas-actions.js';
	import type { EditorFlowEdge } from '#lib/workflow-editor/document.js';
	import { attachmentEdgeGeometry, mainEdgeGeometry } from '#lib/workflow-editor/edge-path.js';
	import { portsInRows } from '#lib/workflow-editor/node-visual.js';
	import { getRunOverlay } from '#lib/workflow-editor/run-overlay.svelte.js';

	/**
	 * A connection with the two actions n8n puts on one: insert a step in the
	 * middle of it, or delete it.
	 *
	 * Both were previously reachable only by selecting the wire and then
	 * finding the toolbar, which is a detour for the most common edit on a
	 * finished workflow — dropping a step into an existing chain.
	 *
	 * It also carries what a run says about the wire (FEAT-4bvcrb): the items
	 * it carried, in the edge-label pill, and the marching dash while its
	 * source node runs. The replay draws its wires with this component too, so
	 * both canvases read the run off one place; there the actions are absent.
	 */
	let {
		id,
		type,
		source,
		sourceX,
		sourceY,
		targetX,
		targetY,
		sourcePosition,
		targetPosition,
		markerEnd,
		style,
		selected,
		interactionWidth = 20
	}: EdgeProps<EditorFlowEdge> = $props();

	const actions = getCanvasActions();
	const editable = $derived(actions ? !actions.readOnly() : false);
	// Read by key, so a live event redraws only the wires it is about.
	const overlay = getRunOverlay();
	const run = $derived(overlay?.edges.get(id) ?? null);
	// The count on a wire out of an edited node is from before the edit.
	const stale = $derived(overlay?.stale.has(source) ?? false);
	const store = useStore();
	// The wires of a node with a row for each output have the names on them.
	// Its outputs change place with their number, so its end tells when to look.
	const named = $derived.by(() => {
		void sourceY;
		const ports = store.nodeLookup.get(source)?.internals.handleBounds?.source ?? [];
		return portsInRows(ports.filter((port) => port.position === 'right').length);
	});
	// 'default' is an attachment wire; 'smoothstep' is the type name a main
	// wire has always carried, kept so saved layouts and tests stay valid even
	// though it now draws as a curve whenever the target is ahead.
	const geometry = $derived(
		type === 'default'
			? attachmentEdgeGeometry({ sourceX, sourceY, sourcePosition, targetX, targetY, targetPosition })
			: mainEdgeGeometry({ sourceX, sourceY, sourcePosition, targetX, targetY, targetPosition }, named)
	);

	// The buttons live in the edge-label layer, which is outside this edge's own
	// group. Moving the pointer from the wire to them crosses that boundary, so
	// leaving is delayed long enough for the trip — otherwise the buttons
	// vanish as the pointer arrives.
	let hovered = $state(false);
	/** One of the wire's ends is being dragged to another port. */
	let moving = $state(false);
	// A step's wire can be taken by either end. The grips sit on the wire a
	// little off the ports, which keep starting a new wire of their own.
	const GRIP_OFFSET = 18;
	const grips = $derived(
		type === 'default'
			? []
			: ([
					{ end: 'source', x: sourceX + GRIP_OFFSET, y: sourceY },
					{ end: 'target', x: targetX - GRIP_OFFSET, y: targetY }
				] as const)
	);
	// Selecting everything selects the wires too: their actions on every one of
	// them at once hid the graph and offered nothing anyone was after.
	const showActions = $derived(editable && (hovered || (selected && (actions?.isSelectedAlone(id) ?? false))));
	let hideTimer: ReturnType<typeof setTimeout> | undefined;
	function enter() {
		clearTimeout(hideTimer);
		hovered = true;
	}
	function leave() {
		clearTimeout(hideTimer);
		hideTimer = setTimeout(() => (hovered = false), 200);
	}
</script>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<g onmouseenter={enter} onmouseleave={leave} role="presentation">
	<BaseEdge {id} path={geometry[0]} {markerEnd} style={moving ? `${style ?? ''}; opacity: 0.3` : style} {interactionWidth} class={run?.running ? 'kf-edge-running' : undefined} />
	{#if run?.items !== undefined && !showActions}
		<!-- The count gives way to the actions while the wire is hovered: both
		     sit on its midpoint. The edge's accessible name carries the count. -->
		<EdgeLabel x={geometry[1]} y={geometry[2]} data-edge-items={id} data-run-stale={stale ? 'true' : undefined} title={stale ? m.canvas_run_stale() : undefined} onmouseenter={enter} onmouseleave={leave}>{m.common_item_count({ count: run.items })}</EdgeLabel>
	{/if}
	{#if showActions || moving}
		{#each grips as grip (grip.end)}
			<EdgeReconnectAnchor type={grip.end} position={{ x: grip.x, y: grip.y }} size={16} bind:reconnecting={moving} class="grid place-items-center" onmouseenter={enter} onmouseleave={leave} data-edge-grip={grip.end} title={m.canvas_edge_move_end()}>
				<span aria-hidden="true" class="block size-2 rounded-full border border-(--kf-selection) bg-(--kf-canvas)"></span>
			</EdgeReconnectAnchor>
		{/each}
	{/if}
	{#if showActions && !moving}
		<EdgeLabel x={geometry[1]} y={geometry[2]} class="nodrag nopan" onmouseenter={enter} onmouseleave={leave}>
			<div data-edge-actions={id} class="flex items-center gap-1 rounded-md border border-border bg-popover p-0 shadow-(--kf-shadow-2)">
				<button
					type="button"
					class="grid size-6 place-items-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-1"
					aria-label={m.canvas_edge_insert_aria()}
					onclick={() => actions?.splice(id)}
				>
					<Plus aria-hidden="true" class="size-3.5" />
				</button>
				<button
					type="button"
					class="grid size-6 place-items-center rounded-md text-muted-foreground hover:bg-destructive/10 hover:text-destructive focus-visible:outline-2 focus-visible:outline-offset-1"
					aria-label={m.canvas_edge_delete_aria()}
					onclick={() => actions?.removeEdge(id)}
				>
					<Trash2 aria-hidden="true" class="size-3.5" />
				</button>
			</div>
		</EdgeLabel>
	{/if}
</g>
