<script lang="ts">
	/** Editor and Runs for one automation. */
	let { id, current }: { id: string; current: 'editor' | 'runs' } = $props();
	const base = $derived(`/automations/${encodeURIComponent(id)}`);
</script>

<nav class="tabs">
	<a href={base} aria-current={current === 'editor' ? 'page' : undefined}>Editor</a>
	<a href="{base}/runs" aria-current={current === 'runs' ? 'page' : undefined} data-testid="runs-tab">Runs</a>
</nav>
