<script lang="ts">
	import type { Snippet } from 'svelte';
	import { useInternalNode, useStore } from '@xyflow/svelte';

	import { toolbarShift } from '#lib/workflow-editor/canvas-chrome.js';

	/**
	 * The bar of a selected node, kept inside the canvas.
	 *
	 * A component of its own because it follows the viewport: it is only there
	 * while a node is selected, so the other tiles read nothing on a pan.
	 */
	let { nodeID, children }: { nodeID: string; children: Snippet } = $props();

	const store = useStore();
	// svelte-ignore state_referenced_locally -- a tile keeps its id for life
	const node = useInternalNode(nodeID);
	let width = $state(0);
	let height = $state(0);
	const shift = $derived.by(() => {
		const held = node.current;
		if (!held) return { x: 0, y: 0 };
		const { x, y, zoom } = store.viewport;
		const at = held.internals.positionAbsolute;
		const tile = { x: at.x * zoom + x, y: at.y * zoom + y, width: (held.measured.width ?? 0) * zoom, height: (held.measured.height ?? 0) * zoom };
		return toolbarShift(tile, { width, height }, zoom, { width: store.width, height: store.height });
	});
</script>

<div
	bind:offsetWidth={width}
	bind:offsetHeight={height}
	class="nodrag flex items-center gap-1 rounded-lg border border-border bg-popover p-0 shadow-(--kf-shadow-2)"
	style:transform="translate({shift.x}px, {shift.y}px)"
	data-testid="node-toolbar"
>
	{@render children()}
</div>
