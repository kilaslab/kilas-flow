<script lang="ts">
	import { SvelteFlow } from '@xyflow/svelte';

	import type { EditorFlowNode } from '#lib/workflow-editor/document.js';
	import type { NodeRunView } from '#lib/workflow-editor/execution.js';
	import { createRunOverlay, setRunOverlay } from '#lib/workflow-editor/run-overlay.svelte.js';

	import CanvasNode from './canvas-node.svelte';
	import ExecutionCanvasNode from './execution-canvas-node.svelte';

	/**
	 * Mounts tiles inside a flow with a run overlay, for tests: a tile's ports
	 * read the flow's store and its run state comes from context, neither of
	 * which a test can hand to `render`.
	 */
	let { nodes, runs = {}, replay = false }: { nodes: EditorFlowNode[]; runs?: Record<string, NodeRunView>; replay?: boolean } = $props();

	const overlay = createRunOverlay();
	setRunOverlay(overlay);
	// svelte-ignore state_referenced_locally
	for (const [id, view] of Object.entries(runs)) overlay.nodes.set(id, view);
</script>

<SvelteFlow {nodes} edges={[]} nodeTypes={{ workflow: replay ? ExecutionCanvasNode : CanvasNode }} />
