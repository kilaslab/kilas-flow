<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import CircleAlert from '@lucide/svelte/icons/circle-alert';
	import CircleCheck from '@lucide/svelte/icons/circle-check';
	import CircleSlash from '@lucide/svelte/icons/circle-slash';

	import { message } from '#lib/api/http.js';
	import { listCredentials } from '#lib/api/generated/credentials/credentials.js';
	import { importWorkflows } from '#lib/api/generated/interop/interop.js';
	import type { CredentialResource, ImportAllResource, ImportAllWorkflow, ImportFile } from '#lib/api/generated/models/index.js';
	import OptionSelect from '#lib/components/dashboard/option-select.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import ImportReport from '#lib/components/workflow-editor/import-report.svelte';
	import { DRAIN_PAGE_LIMIT, drainPages, headerCursor, readPage } from '#lib/dashboard/cursor-page.js';
	import { archivedCount, credentialChoices, credentialKey } from '#lib/dashboard/import-several.js';
	import { RequestGuard } from '#lib/dashboard/request-guard.js';
	import * as m from '#lib/paraglide/messages.js';

	/**
	 * An n8n export with several workflows: what the import would do with each,
	 * then the import, then the same report with the workflows to open. The
	 * server answers both, in the order the workflows need attention.
	 */
	let {
		files,
		onBack,
		onClose,
		onImported,
		onDone
	}: {
		files: ImportFile[];
		onBack: () => void;
		onClose: () => void;
		onImported: () => void;
		/** Told once the import is over, for the dialog's own title. */
		onDone: () => void;
	} = $props();

	let report = $state<ImportAllResource | null>(null);
	let working = $state(false);
	let problem = $state<string | null>(null);
	let picked = $state<Record<string, string>>({});
	let includeArchived = $state(false);
	let credentials = $state<CredentialResource[]>([]);
	// Kept from the first report, for the box stays once it is ticked.
	let archived = $state(0);
	const guard = new RequestGuard();

	const done = $derived(report !== null && !report.preview);
	const waiting = $derived(report?.credentials ?? []);
	const workflows = $derived(report?.workflows ?? []);
	const failed = $derived(workflows.filter((workflow) => workflow.status === 'failed'));
	const listed = $derived(workflows.filter((workflow) => workflow.status !== 'failed'));
	const importable = $derived(report?.imported ?? 0);

	async function ask(preview: boolean) {
		const token = guard.start();
		working = true;
		problem = null;
		try {
			const response = await importWorkflows({
				files,
				preview,
				includeArchived,
				connectByName: true,
				credentials: credentialChoices(waiting, picked)
			});
			if (!guard.holds(token)) return;
			if (response.status !== 200) throw new Error(m.workflows_unexpected_import());
			report = response.data;
			if (!includeArchived) archived = archivedCount(response.data);
			if (!preview) {
				onDone();
				onImported();
			}
		} catch (thrown) {
			if (guard.holds(token)) problem = message(thrown);
		} finally {
			if (guard.holds(token)) working = false;
		}
	}

	/** Reads the credentials again, then the report: one may have been created meanwhile. */
	async function check() {
		try {
			credentials = await drainPages(async (cursor: string) => {
				const response = await listCredentials({ limit: DRAIN_PAGE_LIMIT, cursor: cursor || undefined });
				if (response.status !== 200) throw new Error(m.workflows_unexpected_credential_list());
				return readPage({ items: response.data, nextCursor: headerCursor(response.headers) });
			});
		} catch {
			// The report still says what each workflow needs; only the pickers are empty.
			credentials = [];
		}
		await ask(true);
	}

	onMount(() => {
		void untrack(check);
		return () => guard.start();
	});

	function options(types: readonly string[] | null) {
		return [
			{ value: '', label: m.workflows_several_credential_later() },
			...credentials.filter((one) => (types ?? []).includes(one.type)).map((one) => ({ value: one.id, label: one.name }))
		];
	}

	function stateOf(workflow: ImportAllWorkflow) {
		if (workflow.status === 'skipped') return { Icon: CircleSlash, tone: 'text-muted-foreground', label: m.workflows_several_skipped() };
		if (workflow.blocking > 0) return { Icon: CircleAlert, tone: 'text-warning', label: m.workflows_several_to_fix({ count: workflow.blocking }) };
		return { Icon: CircleCheck, tone: 'text-success', label: m.workflows_several_ready() };
	}

	function notes(workflow: ImportAllWorkflow): string[] {
		const list: string[] = [];
		if (workflow.activeInN8n) list.push(m.workflows_several_active_in_n8n());
		if (workflow.nameTaken) list.push(m.workflows_several_name_taken());
		return list;
	}
</script>

<Dialog.Header>
	<Dialog.Title>
		{#if report && done}
			{m.workflows_several_done_title({ count: report.imported })}
		{:else}
			{m.workflows_import_title()}
		{/if}
	</Dialog.Title>
	<Dialog.Description id="import-n8n-description">
		{#if done}
			{m.workflows_several_done_description()}
		{:else}
			{m.workflows_several_description()}
		{/if}
	</Dialog.Description>
</Dialog.Header>

{#snippet workflowList()}
		<section aria-labelledby="several-workflows">
			<h3 id="several-workflows" class="text-xs font-semibold">{m.workflows_several_workflows({ count: listed.length })}</h3>
			{#if archived > 0 && !done}
				<label class="mt-2 flex items-center gap-2 text-xs">
					<Checkbox
						checked={includeArchived}
						disabled={working}
						onCheckedChange={(on) => {
							includeArchived = on === true;
							void ask(true);
						}}
					/>
					{m.workflows_several_include_archived({ count: archived })}
				</label>
			{/if}
			<ul class="mt-2 divide-y divide-border overflow-hidden rounded-lg border border-border">
				{#each listed as workflow, index (index)}
					{@const { Icon, tone, label } = stateOf(workflow)}
					<li class="px-3 py-2">
						<div class="flex items-center gap-2">
							<Icon aria-hidden="true" class="size-4 shrink-0 {tone}" />
							<div class="min-w-0 flex-1">
								{#if workflow.workflowId}
									<a class="block truncate text-xs font-medium underline-offset-2 hover:underline" href="/app/workflows/{workflow.workflowId}" onclick={onClose}>{workflow.name}</a>
								{:else}
									<p class="truncate text-xs font-medium">{workflow.name}</p>
								{/if}
								{#if workflow.reason}
									<p class="text-2xs leading-4 text-muted-foreground">{workflow.reason}</p>
								{/if}
							</div>
							<span class="shrink-0 text-xs text-muted-foreground">{[...notes(workflow), label].join(' · ')}</span>
						</div>
						{#if (workflow.issues ?? []).length > 0 || (workflow.webhooks ?? []).length > 0}
							<details class="group mt-1 ml-6">
								<summary class="cursor-pointer text-2xs text-muted-foreground hover:text-foreground">{m.workflows_several_details()}</summary>
								<div class="mt-2">
									<ImportReport issues={workflow.issues ?? []} workflowName={workflow.name} webhooks={done ? (workflow.webhooks ?? []) : null} />
								</div>
							</details>
						{/if}
					</li>
				{/each}
			</ul>
		</section>
{/snippet}

{#if problem}
	<p role="alert" class="text-sm text-destructive">{problem}</p>
{/if}

{#if !report}
	{#if working}
		<p role="status" class="text-sm text-muted-foreground">{m.workflows_several_reading()}</p>
	{/if}
{:else}
	<div class="grid min-w-0 gap-5" aria-busy={working} data-testid="import-several">
		<dl class="grid grid-cols-2 gap-2 sm:grid-cols-4" data-testid="import-several-counts">
			{#each [[done ? m.workflows_several_count_imported() : m.workflows_several_count_importable(), report.imported], [m.workflows_several_count_blocked(), report.blocked], [m.workflows_several_count_failed(), report.failed], [m.workflows_several_count_skipped(), report.skipped]] as [label, count] (label)}
				<div class="rounded-lg border border-border px-3 py-2">
					<dt class="text-2xs text-muted-foreground">{label}</dt>
					<dd class="text-lg leading-6 font-semibold tabular-nums">{count}</dd>
				</div>
			{/each}
		</dl>

		{#if failed.length > 0}
			<section aria-labelledby="several-failed">
				<h3 id="several-failed" class="text-xs font-semibold">{m.workflows_several_failed_heading({ count: failed.length })}</h3>
				<ul class="mt-2 divide-y divide-border overflow-hidden rounded-lg border border-destructive/25 bg-destructive/5">
					{#each failed as workflow, index (index)}
						<li class="px-3 py-2 text-xs leading-5">
							<p class="font-medium">{workflow.name}</p>
							<p class="text-muted-foreground">{workflow.reason}</p>
						</li>
					{/each}
				</ul>
			</section>
		{/if}

		<!-- Before the import, what can be settled first. After it, the workflows to open. -->
		{#if done}{@render workflowList()}{/if}

		{#if waiting.length > 0}
			<section aria-labelledby="several-credentials">
				<div class="flex items-center justify-between gap-2">
					<h3 id="several-credentials" class="text-xs font-semibold">{m.workflows_several_credentials({ count: waiting.length })}</h3>
					{#if !done}
						<Button type="button" variant="ghost" class="h-6 px-2 text-xs" disabled={working} onclick={() => void check()}>{m.workflows_several_check_again()}</Button>
					{/if}
				</div>
				<p class="mt-1 text-xs leading-5 text-muted-foreground">
					{done ? m.workflows_several_credentials_done_hint() : m.workflows_several_credentials_hint()}
					<a class="underline underline-offset-2 hover:text-foreground" href="/credentials" target="_blank" rel="noopener">{m.workflows_several_open_credentials()}</a>
				</p>
				<ul class="mt-2 divide-y divide-border overflow-hidden rounded-lg border border-border">
					{#each waiting as credential, index (credentialKey(credential))}
						<li class="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2">
							<div class="min-w-0 flex-1 basis-48">
								<p class="truncate text-xs font-medium">{credential.name || credential.type}</p>
								<p class="truncate text-2xs text-muted-foreground" title={(credential.workflows ?? []).join(', ')}>
									<span class="font-mono">{credential.localTypes?.[0] ?? credential.type}</span> · {m.workflows_several_used_by({ count: credential.nodes })}
								</p>
							</div>
							{#if credential.attached === credential.nodes && (done || !picked[credentialKey(credential)])}
								<span class="inline-flex items-center gap-1 text-xs text-success"><CircleCheck aria-hidden="true" class="size-3.5" />{m.workflows_several_attached()}</span>
							{:else if (credential.localTypes ?? []).length === 0}
								<span class="text-xs text-muted-foreground">{m.workflows_several_no_type()}</span>
							{:else if done}
								<span class="text-xs text-muted-foreground">{m.workflows_several_to_attach({ count: credential.nodes - credential.attached })}</span>
							{:else}
								<OptionSelect
									id="several-credential-pick-{index}"
									class="w-52"
									aria-label={credential.name || credential.type}
									value={picked[credentialKey(credential)] ?? ''}
									options={options(credential.localTypes)}
									onchange={(id) => {
										picked = { ...picked, [credentialKey(credential)]: id };
										void ask(true);
									}}
								/>
							{/if}
						</li>
					{/each}
				</ul>
			</section>
		{/if}

		{#if (report.dataTables ?? []).length > 0}
			<section aria-labelledby="several-tables">
				<h3 id="several-tables" class="text-xs font-semibold">{m.workflows_several_tables({ count: report.dataTables?.length ?? 0 })}</h3>
				<p class="mt-1 text-xs leading-5 text-muted-foreground">
					{m.workflows_several_tables_hint()}
					<a class="underline underline-offset-2 hover:text-foreground" href="/datastores" target="_blank" rel="noopener">{m.workflows_several_open_tables()}</a>
				</p>
				<ul class="mt-2 divide-y divide-border overflow-hidden rounded-lg border border-border">
					{#each report.dataTables ?? [] as table (table.name)}
						<li class="flex items-center gap-3 px-3 py-2">
							<div class="min-w-0 flex-1">
								<p class="truncate text-xs font-medium">{table.name}</p>
								<p class="truncate text-2xs text-muted-foreground" title={(table.workflows ?? []).join(', ')}>{m.workflows_several_used_by({ count: table.nodes })}</p>
							</div>
							{#if table.connected === table.nodes}
								<span class="inline-flex items-center gap-1 text-xs text-success"><CircleCheck aria-hidden="true" class="size-3.5" />{m.workflows_several_connected()}</span>
							{:else}
								<span class="text-xs text-muted-foreground">{m.workflows_several_no_table()}</span>
							{/if}
						</li>
					{/each}
				</ul>
			</section>
		{/if}

		{#if (report.unsupportedNodes ?? []).length > 0}
			<section aria-labelledby="several-nodes">
				<h3 id="several-nodes" class="text-xs font-semibold">{m.workflows_several_nodes({ count: report.unsupportedNodes?.length ?? 0 })}</h3>
				<p class="mt-1 text-xs leading-5 text-muted-foreground">{m.workflows_several_nodes_hint()}</p>
				<ul class="mt-2 divide-y divide-border overflow-hidden rounded-lg border border-border">
					{#each report.unsupportedNodes ?? [] as node (node.type)}
						<li class="px-3 py-2 text-xs leading-5">
							<span class="font-mono">{node.type}</span>
							<span class="text-muted-foreground"> · {(node.workflows ?? []).join(', ')}</span>
							{#if node.replacement}
								<p class="text-muted-foreground"><span class="font-medium text-foreground">{m.workflows_diagnostic_replacement()}</span> {node.replacement}</p>
							{/if}
						</li>
					{/each}
				</ul>
			</section>
		{/if}

		{#if (report.missingWorkflows ?? []).length > 0}
			<section aria-labelledby="several-missing">
				<h3 id="several-missing" class="text-xs font-semibold">{m.workflows_several_missing({ count: report.missingWorkflows?.length ?? 0 })}</h3>
				<p class="mt-1 text-xs leading-5 text-muted-foreground">{m.workflows_several_missing_hint()}</p>
				<ul class="mt-2 divide-y divide-border overflow-hidden rounded-lg border border-border">
					{#each report.missingWorkflows ?? [] as missing (missing.n8nWorkflowId)}
						<li class="px-3 py-2 text-xs leading-5">
							{#if missing.name}{missing.name}{:else}<span class="font-mono">{missing.n8nWorkflowId}</span>{/if}
							<span class="text-muted-foreground"> · {m.workflows_called_by({ nodes: (missing.calledBy ?? []).join(', ') })}</span>
						</li>
					{/each}
				</ul>
			</section>
		{/if}

		{#if !done}{@render workflowList()}{/if}
	</div>
{/if}

<Dialog.Footer>
	{#if done}
		<Button type="button" onclick={onClose}>{m.workflows_close()}</Button>
	{:else}
		<Button type="button" variant="outline" disabled={working && report !== null} onclick={onBack}>{m.workflows_several_back()}</Button>
		<Button type="button" disabled={working || importable === 0} onclick={() => void ask(false)}>
			{report && working ? m.workflows_several_working() : m.workflows_several_submit({ count: importable })}
		</Button>
	{/if}
</Dialog.Footer>
