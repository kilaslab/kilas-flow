<script lang="ts">
	import LayoutDashboard from '@lucide/svelte/icons/layout-dashboard';
	import RefreshCw from '@lucide/svelte/icons/refresh-cw';

	import { createGetOverview } from '#lib/api/generated/overview/overview.js';
	import type { OverviewResource } from '#lib/api/generated/models/index.js';
	import ListStates from '#lib/components/dashboard/list-states.svelte';
	import ServerUpdates from '#lib/components/dashboard/server-updates.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { ListRow } from '#lib/components/ui/list-row/index.js';
	import { PageHeader } from '#lib/components/ui/page-header/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { exactly, whenInline } from '#lib/dashboard/when.js';
	import { dateLocale } from '#lib/i18n/date-locale.js';
	import { runFailureLine } from '#lib/workflow-editor/execution.js';

	/**
	 * The Overview (FEAT-a3dwj2): what the workspace holds and how the last
	 * day of executions went, from one request to `get-overview`. Every figure
	 * is the server's count for the caller's tenant; the page counts nothing
	 * itself and pages no list.
	 *
	 * A workspace with no workflow has nothing to count, so it shows one empty
	 * state that leads to the workflow list, where a first workflow or a
	 * sample is one click away, instead of a board of zeroes.
	 */
	const overview = createGetOverview<OverviewResource>(() => ({
		query: {
			// Counts are read again on every visit: a figure from an earlier
			// visit is exactly what an overview must not show.
			refetchOnMount: 'always',
			select: (response) => {
				if (response.status !== 200) throw new Error(m.overview_error());
				return response.data;
			}
		}
	}));

	const data = $derived(overview.data);
	const hours = $derived(data?.executions.windowHours ?? 24);
	const failures = $derived(data?.executions.recentFailures ?? []);

	// Each figure is a number with its label under it, and a link to the list
	// it counts. The state is in the label's words, never in a colour alone.
	const runFigures = $derived(
		data
			? [
					{ label: m.overview_succeeded(), value: data.executions.succeeded, href: '/executions?status=succeeded' },
					{ label: m.overview_failed(), value: data.executions.failed, href: '/executions?status=failed' },
					{ label: m.overview_running(), value: data.executions.running, href: '/executions' },
					{ label: m.overview_waiting(), value: data.executions.waiting, href: '/executions?status=waiting' }
				]
			: []
	);
	const inventory = $derived(
		data
			? [
					{ label: m.nav_workflows(), value: data.workflows.total, note: data.workflows.total > 0 ? m.overview_active_of_total({ active: data.workflows.active }) : null, href: '/app/workflows' },
					{ label: m.nav_schedules(), value: data.schedules.total, note: data.schedules.total > 0 ? m.overview_active_of_total({ active: data.schedules.active }) : null, href: '/schedules' },
					{ label: m.nav_credentials(), value: data.credentials.total, note: null, href: '/credentials' }
				]
			: []
	);

	const figureLink =
		'focus-inset block rounded-lg px-3 py-2 transition-colors duration-(--kf-dur-fast) hover:bg-(--kf-hover) active:bg-(--kf-pressed)';
</script>

<svelte:head>
	<title>{m.overview_page_title()}</title>
</svelte:head>

<section class="mx-auto w-full max-w-(--kf-page-max)">
	<PageHeader title={m.nav_overview()}>
		{#snippet description()}
			<p class="text-xs text-muted-foreground">{m.overview_description()}</p>
		{/snippet}
		{#snippet actions()}
			<Button variant="outline" class="w-full sm:w-auto sm:shrink-0" disabled={overview.isFetching} onclick={() => void overview.refetch()}>
				<RefreshCw aria-hidden="true" class={overview.isFetching ? 'animate-spin motion-reduce:animate-none' : ''} />
				{m.overview_refresh()}
			</Button>
		{/snippet}
	</PageHeader>

	<ServerUpdates notice />

	<div class="mt-4">
		<ListStates
			label={m.nav_overview()}
			loading={overview.isPending}
			failed={overview.isError}
			error={overview.error}
			count={(data?.workflows.total ?? 0) + (data?.executions.total ?? 0)}
			rows={4}
			rowClass="h-(--kf-row-h-2line)"
			onRetry={() => void overview.refetch()}
			emptyIcon={LayoutDashboard}
			emptyTitle={m.overview_empty_title()}
			emptyBody={m.overview_empty_body()}
		>
			{#snippet emptyAction()}
				<Button class="mt-3" href="/app/workflows">{m.overview_empty_action()}</Button>
			{/snippet}
			{#if data}
				<div class="grid grid-cols-[minmax(0,1fr)] gap-6">
					<section aria-labelledby="overview-executions">
						<div class="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
							<h2 id="overview-executions" class="text-sm font-semibold">{m.overview_executions_heading({ hours })}</h2>
							<a class="text-xs text-(--kf-accent-text) underline underline-offset-2" href="/executions">{m.overview_executions_view_all()}</a>
						</div>
						{#if data.executions.total === 0}
							<p class="mt-2 text-xs text-muted-foreground">{m.overview_executions_none({ hours })}</p>
						{:else}
							<p class="mt-1 text-xs text-muted-foreground">{m.overview_executions_total({ count: data.executions.total })}</p>
							<ul data-overview-figures="executions" aria-labelledby="overview-executions" class="mt-2 grid grid-cols-2 gap-1 rounded-lg border border-border bg-card p-1 sm:grid-cols-4">
								{#each runFigures as figure (figure.label)}
									<li>
										<a class={figureLink} href={figure.href}>
											<span class="block text-xl font-semibold tabular-nums tracking-tight">{figure.value.toLocaleString(dateLocale())}</span>
											<span class="block text-xs text-muted-foreground">{figure.label}</span>
										</a>
									</li>
								{/each}
							</ul>
						{/if}
					</section>

					<section aria-labelledby="overview-failures">
						<h2 id="overview-failures" class="text-sm font-semibold">{m.overview_failures_heading()}</h2>
						{#if failures.length === 0}
							<p class="mt-2 text-xs text-muted-foreground">{m.overview_failures_none({ hours })}</p>
						{:else}
							<ul aria-labelledby="overview-failures" class="mt-2 divide-y divide-border overflow-hidden rounded-lg border border-border">
								{#each failures as failure (failure.id)}
									{@const name = failure.workflowName || m.overview_failure_deleted_workflow({ id: failure.workflowId })}
									<li>
										<ListRow href={`/executions/${failure.id}`} class="min-h-(--kf-row-h-2line) py-1">
											<span class="min-w-0 flex-1">
												<span class="block truncate font-medium" title={name}>{name}</span>
												{#if failure.error}
													{@const why = runFailureLine({ status: 'failed', error: { message: failure.error } })}
													<span class="block truncate text-xs text-destructive" title={why}>{why}</span>
												{/if}
												<span class="block truncate text-xs text-muted-foreground" title={exactly(failure.startedAt)}>{m.overview_failure_started({ at: whenInline(failure.startedAt) })}</span>
											</span>
										</ListRow>
									</li>
								{/each}
							</ul>
							{#if data.executions.failed > failures.length}
								<p class="mt-2 text-xs">
									<a class="text-(--kf-accent-text) underline underline-offset-2" href="/executions?status=failed">{m.overview_failures_view_all()}</a>
								</p>
							{/if}
						{/if}
					</section>

					<section aria-labelledby="overview-workspace">
						<h2 id="overview-workspace" class="text-sm font-semibold">{m.overview_workspace_heading()}</h2>
						<ul data-overview-figures="workspace" aria-labelledby="overview-workspace" class="mt-2 grid grid-cols-1 gap-1 rounded-lg border border-border bg-card p-1 sm:grid-cols-3">
							{#each inventory as figure (figure.href)}
								<li>
									<a class={figureLink} href={figure.href}>
										<span class="block text-xl font-semibold tabular-nums tracking-tight">{figure.value.toLocaleString(dateLocale())}</span>
										<span class="block text-xs text-muted-foreground">
											{figure.label}{#if figure.note}<span class="before:mx-1 before:content-['·']">{figure.note}</span>{/if}
										</span>
									</a>
								</li>
							{/each}
						</ul>
					</section>
				</div>
			{/if}
		</ListStates>
	</div>
</section>
