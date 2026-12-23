<script lang="ts">
	import type { Component } from 'svelte';

	import { markEmbedded } from './embedded.js';

	/** Mounts a component as the embed shell would, or outside it, for tests. */
	let { of: Surface, props, embedded }: { of: Component<any>; props: Record<string, unknown>; embedded: boolean } = $props();

	// svelte-ignore state_referenced_locally (set once, like the shell)
	if (embedded) markEmbedded();
</script>

<Surface {...props} />
