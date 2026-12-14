<script lang="ts">
	import { Button } from '#lib/components/ui/button/index.js';
	import { sampleWorkflows, type SampleWorkflow } from '#lib/dashboard/sample-workflows.js';
	import * as m from '#lib/paraglide/messages.js';

	/**
	 * The samples an empty workspace is offered (FEAT-p01rcw). The page owns
	 * the create call and the navigation, as it does for New workflow; this
	 * only lays the cards out and says which one is being created.
	 */
	let {
		busyKey,
		error,
		onUse
	}: {
		/** The sample being created, which disables every card while it runs. */
		busyKey: string | null;
		error: string | null;
		onUse: (sample: SampleWorkflow) => void;
	} = $props();
</script>

<section aria-labelledby="sample-workflows-heading" class="mt-6">
	<h2 id="sample-workflows-heading" class="text-sm font-semibold tracking-tight">{m.workflows_samples_heading()}</h2>
	<p class="mt-1 text-xs leading-5 text-muted-foreground">{m.workflows_samples_body()}</p>
	{#if error}
		<p role="alert" class="mt-3 rounded-lg border border-destructive/25 bg-destructive/5 px-3 py-1 text-xs text-destructive">{error}</p>
	{/if}
	<ul class="mt-3 grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
		{#each sampleWorkflows as sample (sample.key)}
			<li class="flex flex-col rounded-lg border border-border p-3">
				<h3 class="text-[0.8125rem] font-medium">{sample.title()}</h3>
				<p class="mt-1 flex-1 text-xs leading-5 text-muted-foreground">{sample.description()}</p>
				<Button class="mt-3 self-start" variant="outline" disabled={busyKey !== null} onclick={() => onUse(sample)}>
					{busyKey === sample.key ? m.workflows_creating() : m.workflows_sample_use()}<span class="sr-only"> {sample.title()}</span>
				</Button>
			</li>
		{/each}
	</ul>
</section>
