<script lang="ts">
	import type { PageProps } from './$types';

	let { data }: PageProps = $props();

	const stats = $derived([
		{ label: 'Runs', value: data.usage.executions, id: 'usage-executions' },
		{ label: 'Succeeded', value: data.usage.succeeded, id: 'usage-succeeded' },
		{ label: 'Failed', value: data.usage.failed, id: 'usage-failed' },
		{ label: 'Node runs', value: data.usage.nodeRuns, id: 'usage-node-runs' },
		{ label: 'Run time', value: `${(data.usage.durationMs / 1000).toFixed(1)} s`, id: 'usage-duration' }
	]);
</script>

<header class="page-head">
	<div>
		<h1>Usage</h1>
		<p>{data.usage.from} to {data.usage.to}, counted by KilasFlow for your workspace only.</p>
	</div>
</header>
<section class="stats">
	{#each stats as stat (stat.id)}
		<div class="card stat">
			<span>{stat.label}</span>
			<strong data-testid={stat.id}>{stat.value}</strong>
		</div>
	{/each}
</section>
