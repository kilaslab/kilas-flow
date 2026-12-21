<script lang="ts">
	import { KilasFlowExecutions } from '@kilaslab/flow-svelte';
	import AutomationTabs from '#lib/AutomationTabs.svelte';
	import { refresh } from '#lib/sessions.ts';
	import type { PageProps } from './$types';

	let { data }: PageProps = $props();
</script>

<header class="page-head">
	<div>
		<p><a href="/automations">Automations</a></p>
		<h1>{data.name}</h1>
	</div>
</header>
<AutomationTabs id={data.id} current="runs" />
<KilasFlowExecutions
	class="frame"
	baseUrl={data.baseUrl}
	session={data.session}
	locale={data.tenant.locale}
	title="{data.name} runs"
	refreshSession={() => refresh({ kind: 'workflow', workflowId: data.id })}
/>
