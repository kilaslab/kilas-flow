<script lang="ts">
	import OptionSelect, { type OptionSelectOption } from '#lib/components/dashboard/option-select.svelte';
	import type { WorkflowReference } from '#lib/api/generated/models/index.js';
	import { MAX_WORKFLOW_ID_MAPPINGS, type WorkflowIdChoices } from '#lib/dashboard/workflow-id-map.js';
	import * as m from '#lib/paraglide/messages.js';

	/**
	 * The import dialog's "Called workflows" section: one row per n8n workflow
	 * ID that the document's Execute Workflow nodes and workflow tools call,
	 * each with a picker of this workspace's workflows. The rows are the
	 * preview's, so they are exactly the IDs a map would change.
	 */
	let {
		references,
		choices,
		workflows,
		blocked,
		confirmed,
		checking,
		atCap,
		problem,
		onChoose
	}: {
		/** null until a preview has answered; then the IDs it found, maybe none. */
		references: readonly WorkflowReference[] | null;
		choices: WorkflowIdChoices;
		workflows: readonly { id: string; name: string }[];
		/** n8n IDs the latest preview still reports as blocking. */
		blocked: ReadonlySet<string>;
		/** n8n ID → the workflow the latest preview mapped it to. */
		confirmed: Readonly<Record<string, string>>;
		/** A preview is waiting or in flight. */
		checking: boolean;
		atCap: boolean;
		problem: string | null;
		onChoose: (n8nWorkflowId: string, workflowId: string) => void;
	} = $props();

	const options = $derived<OptionSelectOption[]>([
		{ value: '', label: m.workflows_called_unmapped() },
		...workflows.map((workflow) => ({ value: workflow.id, label: workflow.name }))
	]);

	function rowStatus(id: string): string | null {
		const chosen = choices[id] ?? '';
		if (!chosen) return null;
		if (checking || confirmed[id] !== chosen) return m.workflows_called_status_checking();
		return blocked.has(id) ? m.workflows_called_status_blocked() : m.workflows_called_status_mapped();
	}
</script>

{#if references === null}
	{#if checking}
		<p class="text-xs text-muted-foreground" aria-live="polite">{m.workflows_called_checking()}</p>
	{/if}
{:else if references.length === 0}
	<p class="text-xs text-muted-foreground" data-testid="called-workflows-empty">{m.workflows_called_none()}</p>
{:else}
	<fieldset class="grid gap-3" aria-describedby="called-workflows-hint" data-testid="called-workflows">
		<legend class="text-sm font-medium">{m.workflows_called_title()}</legend>
		<p id="called-workflows-hint" class="-mt-1 text-xs text-muted-foreground">{m.workflows_called_hint()}</p>
		{#if workflows.length === 0}
			<p class="text-xs text-muted-foreground">{m.workflows_called_no_workflows()}</p>
		{/if}
		<ul class="grid gap-3">
			{#each references as reference, index (reference.n8nWorkflowId)}
				{@const id = reference.n8nWorkflowId}
				{@const chosen = choices[id] ?? ''}
				{@const status = rowStatus(id)}
				<li class="grid gap-1">
					<label for="called-workflow-{index}" class="min-w-0 truncate font-mono text-xs">{m.workflows_called_label({ id })}</label>
					<OptionSelect
						id="called-workflow-{index}"
						class="w-full"
						value={chosen}
						{options}
						disabled={atCap && !chosen}
						aria-describedby="called-workflow-{index}-by{status ? ` called-workflow-${index}-status` : ''}"
						onchange={(next) => onChoose(id, next)}
					/>
					<p id="called-workflow-{index}-by" class="min-w-0 truncate text-xs text-muted-foreground">
						{m.workflows_called_by({ nodes: (reference.nodes ?? []).map((node) => node.name).join(', ') })}
					</p>
					{#if status}
						<p id="called-workflow-{index}-status" class="text-xs text-muted-foreground" aria-live="polite">{status}</p>
					{/if}
				</li>
			{/each}
		</ul>
		{#if atCap}
			<p class="text-xs text-muted-foreground">{m.workflows_called_cap({ max: MAX_WORKFLOW_ID_MAPPINGS })}</p>
		{/if}
		{#if problem}
			<p role="alert" class="text-sm text-destructive">{problem}</p>
		{/if}
	</fieldset>
{/if}
