<!--
  One embedded data table: the grid, with the session's branding and scopes.
  `bind:this` reaches `getIframe()` and `refresh()`.
-->
<script lang="ts">
	import type { RefreshResult } from '@kilaslab/flow-sdk/browser';
	import { notMounted, useDatastoreFrame } from './frame.svelte.js';
	import type { KilasFlowDatastoreProps } from './types.js';

	const props: KilasFlowDatastoreProps = $props();
	let container = $state<HTMLDivElement>();
	const frame = useDatastoreFrame(() => props, () => container);

	export function getIframe(): HTMLIFrameElement | null {
		return frame.controller?.iframe ?? null;
	}
	export function refresh(): Promise<RefreshResult> {
		return frame.controller?.refresh() ?? notMounted('refresh', '<KilasFlowDatastore>');
	}
</script>

<div bind:this={container} class={props.class} style={props.style} data-kilasflow="datastore"></div>
