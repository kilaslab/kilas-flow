<!--
  The embedded KilasFlow workflow editor (or, with `executionId`, one run's
  trace). `bind:this` reaches `getIframe()`, `save()`, `run()` and `focusNode(id)`.
-->
<script lang="ts">
	import type { FocusResult, RunResult, SaveResult } from '@kilaslab/flow-sdk/browser';
	import { notMounted, useFrame } from './frame.svelte.js';
	import type { KilasFlowEditorProps } from './types.js';

	const props: KilasFlowEditorProps = $props();
	let container = $state<HTMLDivElement>();
	const frame = useFrame('editor', () => props, () => container);

	export function getIframe(): HTMLIFrameElement | null {
		return frame.controller?.iframe ?? null;
	}
	export function save(): Promise<SaveResult> {
		return frame.controller?.save() ?? notMounted('save');
	}
	export function run(): Promise<RunResult> {
		return frame.controller?.run() ?? notMounted('run');
	}
	export function focusNode(nodeId: string): Promise<FocusResult> {
		return frame.controller?.focusNode(nodeId) ?? notMounted('focusNode');
	}
</script>

<div bind:this={container} class={props.class} style={props.style} data-kilasflow="editor"></div>
