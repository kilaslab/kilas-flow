<script lang="ts">
	import { afterNavigate, goto } from '$app/navigation';
	import { page } from '$app/state';
	import ArrowLeft from '@lucide/svelte/icons/arrow-left';

	import ExecutionDetail from '#lib/components/dashboard/execution-detail.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { crumbName, nameCrumb } from '#lib/dashboard/crumb.svelte.js';
	import { executionsListHref } from '#lib/dashboard/list-return.js';
	import * as m from '#lib/paraglide/messages.js';

	const executionId = $derived(page.params.id ?? '');

	// From the list, "All executions" is the browser's Back: the same rows at
	// the same place. From anywhere else it opens the list as last filtered.
	let fromList = $state(false);
	afterNavigate(({ from, type }) => {
		if (type !== 'popstate') fromList = from?.url.pathname === '/executions';
	});
</script>

<svelte:head>
	<title>{m.executions_detail_page_title({ name: crumbName(executionId) ?? m.executions_execution() })}</title>
</svelte:head>

<!-- On a desktop the page is as tall as the window under the top bar, and the
     canvas takes what the header leaves, so the graph is never under the fold. -->
<section class="mx-auto flex w-full max-w-(--kf-page-max) flex-col gap-2 lg:h-[calc(100dvh-5.25rem)] lg:min-h-[36rem]">
	<div>
		<a
			href={executionsListHref()}
			onclick={(event) => {
				if (!fromList || event.metaKey || event.ctrlKey || event.shiftKey) return;
				event.preventDefault();
				history.back();
			}}
			class="inline-flex items-center gap-2 rounded text-xs text-muted-foreground underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2"
		>
			<ArrowLeft aria-hidden="true" class="size-3.5" />{m.executions_all_executions()}
		</a>
	</div>
	<!-- Keyed by the run: a retry opens another run on this route, and its
	     page starts clean rather than with the last run's errors and dialogs. -->
	{#key executionId}
		<ExecutionDetail {executionId} onRetried={(id) => void goto(`/executions/${id}`)} onDeleted={() => void goto(executionsListHref())} onNamed={(name) => nameCrumb(executionId, name)} />
	{/key}
</section>
