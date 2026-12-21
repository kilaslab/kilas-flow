<script lang="ts">
	import { KilasFlowDatastore } from '@kilaslab/flow-svelte';
	import { refresh } from '#lib/sessions.ts';
	import type { PageProps } from './$types';

	let { data }: PageProps = $props();
</script>

<header class="page-head">
	<div>
		<h1>Orders</h1>
		<p>The orders table your automations write to, in KilasFlow's data table grid.</p>
	</div>
</header>
<KilasFlowDatastore
	class="frame"
	baseUrl={data.baseUrl}
	session={data.session}
	locale={data.tenant.locale}
	title="Orders table"
	refreshSession={() => refresh({ kind: 'orders' })}
/>
