<script lang="ts">
	import * as m from '#lib/paraglide/messages.js';

	/**
	 * Editor | Executions: the two views of one workflow, as a pair of links
	 * that reads like tabs. The editor shows it in its toolbar and the
	 * executions page shows it while filtered to one workflow, so a reader can
	 * go between building a workflow and reading its runs in one click each
	 * way. Dashboard only: an embedding host owns its own navigation.
	 */
	let { workflowId, current }: { workflowId: string; current: 'editor' | 'executions' } = $props();

	const views = $derived([
		{ id: 'editor', label: m.views_editor(), href: `/app/workflows/${encodeURIComponent(workflowId)}`, testid: 'open-editor' },
		{ id: 'executions', label: m.views_executions(), href: `/executions?workflowId=${encodeURIComponent(workflowId)}`, testid: 'open-executions' }
	] as const);
</script>

<nav aria-label={m.views_aria()} class="inline-flex shrink-0 items-center rounded-md border border-border" data-testid="workflow-view-tabs">
	{#each views as view (view.id)}
		<a
			href={view.href}
			data-testid={view.testid}
			aria-current={current === view.id ? 'page' : undefined}
			class="inline-flex h-6 items-center rounded-sm px-2 text-xs transition-colors focus-visible:outline-2 focus-visible:outline-offset-1 {current === view.id ? 'bg-muted font-medium text-foreground' : 'text-muted-foreground hover:text-foreground'}">{view.label}</a
		>
	{/each}
</nav>
