<!--
  The embedded run history of one workflow. `bind:this` reaches `getIframe()`.
-->
<script lang="ts">
	import { useFrame } from './frame.svelte.js';
	import type { KilasFlowExecutionsProps } from './types.js';

	const props: KilasFlowExecutionsProps = $props();
	let container = $state<HTMLDivElement>();
	const frame = useFrame('executions', () => props, () => container);

	export function getIframe(): HTMLIFrameElement | null {
		return frame.controller?.iframe ?? null;
	}
</script>

<div bind:this={container} class={props.class} style={props.style} data-kilasflow="executions"></div>
