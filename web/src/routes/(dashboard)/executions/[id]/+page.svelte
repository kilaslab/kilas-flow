<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import ArrowLeft from '@lucide/svelte/icons/arrow-left';

	import ExecutionDetail from '#lib/components/dashboard/execution-detail.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as m from '#lib/paraglide/messages.js';

	const executionId = $derived(page.params.id ?? '');
</script>

<svelte:head>
	<title>{m.executions_detail_page_title({ name: executionId || m.executions_execution() })}</title>
</svelte:head>

<section class="mx-auto flex w-full max-w-(--kf-page-max) flex-col gap-3">
	<div>
		<Button href="/executions" variant="ghost"><ArrowLeft aria-hidden="true" />{m.executions_all_executions()}</Button>
	</div>
	<!-- Keyed by the run: a retry opens another run on this route, and its
	     page starts clean rather than with the last run's errors and dialogs. -->
	{#key executionId}
		<ExecutionDetail {executionId} onRetried={(id) => void goto(`/executions/${id}`)} onDeleted={() => void goto('/executions')} />
	{/key}
</section>
