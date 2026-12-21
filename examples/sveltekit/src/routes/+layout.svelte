<script lang="ts">
	import '#lib/orderly/orderly.css';
	import type { LayoutProps } from './$types';

	let { children }: LayoutProps = $props();
</script>

<svelte:head>
	<title>Orderly · KilasFlow embed example</title>
</svelte:head>

{@render children()}
