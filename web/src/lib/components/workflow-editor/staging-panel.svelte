<script lang="ts">
	import { tick, untrack } from 'svelte';
	import Copy from '@lucide/svelte/icons/copy';
	import Layers2 from '@lucide/svelte/icons/layers-2';
	import RotateCcw from '@lucide/svelte/icons/rotate-ccw';
	import Upload from '@lucide/svelte/icons/upload';
	import { toast } from 'svelte-sonner';

	import { createDatastore, listDatastores } from '#lib/api/generated/datastores/datastores.js';
	import type { ActivationResource, CredentialResource, DatastoreResource, StagingNeedResource, StagingResource } from '#lib/api/generated/models/index.js';
	import { promoteWorkflowStaging, rollbackWorkflow, stageWorkflow, unstageWorkflow } from '#lib/api/generated/staging/staging.js';
	import { listWorkflows } from '#lib/api/generated/workflows/workflows.js';
	import { message } from '#lib/api/http.js';
	import { copyToClipboard } from '#lib/clipboard.js';
	import OptionSelect, { type OptionSelectOption } from '#lib/components/dashboard/option-select.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as Sheet from '#lib/components/ui/sheet/index.js';
	import { StatusBadge } from '#lib/components/ui/status-badge/index.js';
	import { DRAIN_PAGE_LIMIT, drainPages, headerCursor, readPage } from '#lib/dashboard/cursor-page.js';
	import * as m from '#lib/paraglide/messages.js';
	import { railWidth } from '#lib/workflow-editor/rail-width.svelte.js';
	import { localizeServerMessage } from '#lib/workflow-editor/server-messages.js';
	import { canPromote, choosable, chosenByExpression, counterparts, isCollection, needKey, needKindName, needsTables, needsWorkflows, savedChoices, sharedNeedName, stageRequest, stagingChanges, takesNewCredential, unchosen, type StagingChoices } from '#lib/workflow-editor/staging.js';
	import { versionActionFailure } from '#lib/workflow-editor/version-history.js';
	import { absoluteWebhookURL } from '#lib/workflow-editor/webhook-address.js';

	/**
	 * Staging and production of one API workflow, side by side: which revision
	 * each runs, what staging uses in place of production's credentials and
	 * data, and the two moves between them.
	 *
	 * Like the version panel it is not modal, so the canvas stays readable
	 * while the choices for its nodes are made.
	 */
	let {
		open = $bindable(false),
		workflowID,
		status,
		loadError,
		dirty,
		credentials,
		onCreateCredential,
		onChanged,
		onPublished
	}: {
		open?: boolean;
		workflowID: string;
		/** What the server last said, or null while it has not answered. */
		status: StagingResource | null;
		loadError: string | null;
		/** Whether the canvas has edits that no revision holds yet. */
		dirty: boolean;
		credentials: CredentialResource[];
		/** Opens the form for a new credential of a type; `done` gets its id. Absent where none can be made. */
		onCreateCredential?: (typeID: string, done: (id: string) => void) => void;
		/** Something moved: read the status again. Resolves when it has been. */
		onChanged: () => Promise<unknown>;
		/** Production changed, by a promote or by going back. */
		onPublished: (workflow: ActivationResource) => void;
	} = $props();

	type Move = 'promote' | 'back' | 'stop';

	const NEW_TABLE = 'new:table';
	const NEW_CREDENTIAL = 'new:credential';

	let choices = $state<StagingChoices>({});
	let tables = $state<DatastoreResource[]>([]);
	let workflows = $state<{ id: string; name: string }[]>([]);
	let busy = $state(false);
	let actionError = $state<string | null>(null);
	let notices = $state<string[]>([]);
	let confirming = $state<Move | null>(null);
	let confirmButton = $state<HTMLButtonElement | null>(null);
	let root = $state<HTMLElement | null>(null);
	const ASKED_FROM: Record<Move, string> = { promote: 'staging-promote', back: 'staging-rollback', stop: 'staging-stop' };

	const needs = $derived(choosable(status?.needs));
	const loose = $derived(chosenByExpression(status?.needs));
	const missing = $derived(unchosen(status?.needs, choices));
	const changes = $derived(status ? stagingChanges(status, choices) : false);
	const promotable = $derived(status ? canPromote(status) : false);
	const keyed = $derived((status?.endpoints ?? []).some((endpoint) => endpoint.authentication === 'apiKey'));
	const url = $derived(status?.baseUrl ? absoluteWebhookURL(status.baseUrl, globalThis.location?.origin ?? '') : '');
	const putBlocked = $derived.by(() => {
		if (!status) return null;
		if (dirty) return m.staging_hint_save();
		if (!status.stageable) return m.staging_hint_not_stageable();
		if (missing.length > 0) return m.staging_hint_choose();
		return changes ? null : m.staging_hint_current();
	});

	// What the server has wins whenever it is read again, and what was picked
	// here and not sent yet stays: a refetch must not undo a choice being made.
	let served: StagingChoices = {};
	$effect(() => {
		if (!status) return;
		const saved = savedChoices(status.needs);
		const before = served;
		served = saved;
		untrack(() => {
			choices = Object.fromEntries(Object.entries(saved).map(([key, using]) => [key, choices[key] !== undefined && choices[key] !== (before[key] ?? '') ? choices[key] : using]));
		});
	});

	$effect(() => {
		if (!open) return;
		untrack(() => {
			actionError = null;
			notices = [];
			confirming = null;
			void onChanged().catch(() => undefined);
		});
	});

	$effect(() => {
		if (open && needsTables(needs)) void loadTables();
	});
	$effect(() => {
		if (open && needsWorkflows(needs)) void loadWorkflows();
	});

	async function loadTables() {
		try {
			tables = await drainPages(async (cursor) => {
				const response = await listDatastores({ limit: DRAIN_PAGE_LIMIT, cursor: cursor || undefined });
				if (response.status !== 200) throw new Error(m.staging_unexpected_response());
				return readPage({ items: response.data.items, nextCursor: headerCursor(response.headers) });
			});
		} catch (error) {
			actionError = message(error);
		}
	}

	async function loadWorkflows() {
		try {
			workflows = await drainPages(async (cursor) => {
				const response = await listWorkflows({ limit: DRAIN_PAGE_LIMIT, cursor: cursor || undefined });
				if (response.status !== 200) throw new Error(m.staging_unexpected_response());
				return readPage({ items: response.data, nextCursor: headerCursor(response.headers) });
			});
		} catch (error) {
			actionError = message(error);
		}
	}

	const nodeNames = (need: StagingNeedResource) => (need.nodes ?? []).map((node) => node.name).join(', ');

	/** What may stand in for a need: everything of its kind, production's own last and by name. */
	function optionsFor(need: StagingNeedResource): OptionSelectOption[] {
		const others: OptionSelectOption[] = counterparts(need, { credentials, tables, workflows }).map(({ id, name }) => ({ value: id, label: name }));
		const chosen = choices[needKey(need)];
		if (chosen && chosen !== need.id && !others.some((option) => option.value === chosen)) {
			others.push({ value: chosen, label: chosen === need.using ? (need.usingName ?? m.staging_gone()) : chosen });
		}
		const made: OptionSelectOption[] =
			tables.some((table) => table.id === need.id)
				? [{ value: NEW_TABLE, label: m.staging_new_table() }]
				: onCreateCredential && takesNewCredential(need)
					? [{ value: NEW_CREDENTIAL, label: m.staging_new_credential() }]
					: [];
		return [{ value: '', label: m.staging_choose(), disabled: true }, ...others, ...made, ...(need.name ? [{ value: need.id, label: m.staging_same() }] : [])];
	}

	function choose(need: StagingNeedResource, value: string) {
		const key = needKey(need);
		if (value === NEW_TABLE) return void copyTable(need);
		if (value === NEW_CREDENTIAL) return onCreateCredential?.(need.credentialType ?? '', (id) => (choices[key] = id));
		choices[key] = value;
	}

	/** Makes a table with the columns production's has and none of its rows, and chooses it. */
	async function copyTable(need: StagingNeedResource) {
		const source = tables.find((table) => table.id === need.id);
		if (!source || busy) return;
		busy = true;
		actionError = null;
		try {
			const name = freeName(m.staging_new_table_name({ name: source.name }));
			const columns = (source.columns ?? []).map(({ $schema: _schema, ...column }) => ({
				...column,
				// A reference points at the stand-in of the table it names when
				// that has one: a test row then refers to test rows.
				...(column.references ? { references: choices[`dataTable:${column.references}`] || column.references } : {})
			}));
			const response = await createDatastore({ name, columns });
			if (response.status !== 201) throw new Error(m.staging_unexpected_response());
			tables = [...tables, response.data];
			choices[needKey(need)] = response.data.id;
			toast.success(m.staging_new_table_made({ name }));
		} catch (error) {
			actionError = localizeServerMessage(message(error));
		} finally {
			busy = false;
		}
	}

	function freeName(name: string): string {
		const taken = new Set(tables.map((table) => table.name.toLowerCase()));
		let free = name;
		for (let count = 2; taken.has(free.toLowerCase()); count++) free = `${name} ${count}`;
		return free;
	}

	/** Runs one change, and shows what the server holds after it, whether it went through or not. */
	async function act(change: () => Promise<void>) {
		if (busy) return;
		const asked = confirming;
		busy = true;
		actionError = null;
		notices = [];
		try {
			await change();
			confirming = null;
		} catch (error) {
			confirming = null;
			actionError = versionActionFailure(error);
		} finally {
			await onChanged().catch(() => undefined);
			busy = false;
			void focusAfter(asked);
		}
	}

	const put = () =>
		act(async () => {
			if (!status) return;
			const response = await stageWorkflow(workflowID, stageRequest(status.latest.id, status.needs, choices));
			if (response.status !== 200) throw new Error(m.staging_unexpected_response());
			// What an expression names is said under the list, where it can be acted on.
			const open = new Set(loose.flatMap((need) => (need.nodes ?? []).map((node) => node.id)));
			notices = (response.data.notices ?? []).filter((notice) => !open.has(notice.nodeId)).map((notice) => localizeServerMessage(notice.message));
			toast.success(m.staging_staged_toast({ revision: response.data.staged?.revision ?? status.latest.revision }));
		});

	const confirm = () =>
		act(async () => {
			if (!status) return;
			if (confirming === 'stop') {
				const response = await unstageWorkflow(workflowID);
				if (response.status !== 200) throw new Error(m.staging_unexpected_response());
				toast.success(m.staging_stopped_toast());
				return;
			}
			// Both name the revision the question was about, so a change made by
			// somebody else in between is refused rather than published unseen.
			const target = confirming === 'promote' ? status.staged : status.previous;
			if (!target) return;
			const response = await (confirming === 'promote' ? promoteWorkflowStaging : rollbackWorkflow)(workflowID, { versionId: target.id });
			if (response.status !== 200) throw new Error(m.staging_unexpected_response());
			onPublished(response.data);
			toast.success(m.staging_promoted_toast({ revision: target.revision }));
		});

	function ask(move: Move) {
		actionError = null;
		confirming = move;
		void tick().then(() => confirmButton?.focus());
	}

	function dismiss() {
		const asked = confirming;
		confirming = null;
		void focusAfter(asked);
	}

	/** Answered, the question is gone: focus goes back to the button that asked it, or to the panel when that has nothing left to do. */
	async function focusAfter(move: Move | null) {
		await tick();
		if (!open || !move) return;
		const button = root?.querySelector<HTMLButtonElement>(`[data-testid="${ASKED_FROM[move]}"]:not(:disabled)`);
		(button ?? root)?.focus();
	}

	const question = $derived.by(() => {
		if (!status || !confirming) return null;
		const from = status.production?.revision;
		if (confirming === 'stop') return { title: m.staging_confirm_stop_title(), body: m.staging_confirm_stop_body(), action: m.staging_confirm_stop_action() };
		if (confirming === 'promote') {
			const to = status.staged?.revision ?? 0;
			return {
				title: m.staging_confirm_promote_title({ revision: to }),
				body: from === undefined ? m.staging_confirm_activate_body({ to }) : m.staging_confirm_promote_body({ from, to }),
				action: m.staging_confirm_promote_action()
			};
		}
		const to = status.previous?.revision ?? 0;
		return {
			title: m.staging_confirm_back_title({ revision: to }),
			body: from === undefined ? m.staging_confirm_back_off_body({ to }) : m.staging_confirm_back_body({ from, to }),
			action: m.staging_confirm_back_action()
		};
	});
</script>

<Sheet.Root bind:open>
	<Sheet.Content bind:ref={root} data-staging-panel data-testid="staging-panel" side="right" showOverlay={false} trapFocus={false} preventScroll={false} style="width: min({railWidth.px}px, 92vw)" class="flex flex-col gap-0 border-l border-border p-0 sm:max-w-none" aria-label={m.staging_title()}>
		<Sheet.Header class="shrink-0 gap-1 border-b border-border px-4 py-3 pr-12">
			<Sheet.Title class="flex items-center gap-2 text-sm">
				<Layers2 aria-hidden="true" class="size-4 text-muted-foreground" />{m.staging_title()}
			</Sheet.Title>
			<Sheet.Description class="text-xs">{m.staging_description()}</Sheet.Description>
		</Sheet.Header>

		{#if !status}
			<div class="p-4">
				{#if loadError}
					<div role="alert" class="rounded-lg border border-destructive/25 bg-destructive/5 p-3">
						<p class="text-xs text-destructive">{loadError}</p>
						<Button variant="outline" size="xs" class="mt-2" onclick={() => void onChanged()}>{m.common_try_again()}</Button>
					</div>
				{:else}
					<p class="sr-only" aria-live="polite">{m.staging_loading()}</p>
					{#each Array(2) as _, index (index)}
						<div class="kf-skeleton mb-2 h-14 rounded-lg" aria-hidden="true"></div>
					{/each}
				{/if}
			</div>
		{:else}
			<div class="min-h-0 flex-1 space-y-5 overflow-y-auto p-4">
				<dl class="divide-y divide-border rounded-lg border border-border text-xs">
					<div class="px-3 py-2" data-testid="staging-side-production">
						<dt class="flex min-h-6 items-center justify-between gap-2 font-medium">
							{m.staging_production()}
							{#if status.previous}
								<Button variant="ghost" size="xs" data-testid="staging-rollback" disabled={busy} onclick={() => ask('back')}>
									<RotateCcw aria-hidden="true" />{m.staging_go_back({ revision: status.previous.revision })}
								</Button>
							{/if}
						</dt>
						<dd class="mt-1 flex items-center gap-2">
							{#if status.production}
								<span>{m.staging_revision({ revision: status.production.revision })}</span>
								<StatusBadge status="active" label={m.staging_state_live()} />
							{:else}
								<span class="text-muted-foreground">{m.staging_state_off()}</span>
							{/if}
						</dd>
					</div>
					<div class="px-3 py-2" data-testid="staging-side-staging">
						<dt class="flex min-h-6 items-center justify-between gap-2 font-medium">
							{m.staging_title()}
							{#if status.active}
								<Button variant="ghost" size="xs" class="text-muted-foreground" data-testid="staging-stop" disabled={busy} onclick={() => ask('stop')}>{m.staging_stop()}</Button>
							{/if}
						</dt>
						<dd class="mt-1 flex items-center gap-2">
							{#if status.staged}
								<span>{m.staging_revision({ revision: status.staged.revision })}</span>
								<StatusBadge status={status.active ? 'staged' : 'unstaged'} label={status.active ? m.staging_state_live() : m.staging_state_stopped()} />
							{:else}
								<span class="text-muted-foreground">{m.staging_nothing_yet()}</span>
							{/if}
						</dd>
						{#if status.active && url}
							<dd class="mt-2 flex items-center gap-1 rounded-md bg-muted/60 py-0 pr-0 pl-2">
								<code class="min-w-0 flex-1 truncate font-mono text-2xs select-all" title={url} aria-label={m.staging_url()} data-testid="staging-url">{url}</code>
								<Button variant="ghost" size="icon-xs" aria-label={m.staging_copy_url()} title={m.staging_copy_url()} onclick={() => void copyToClipboard(url, m.endpoints_url_copied())}>
									<Copy aria-hidden="true" />
								</Button>
							</dd>
							{#if keyed}
								<dd class="mt-2 text-2xs leading-4 text-muted-foreground">
									{m.staging_key_note()}
									<a href="/apis?environment=staging" class="text-(--kf-accent-text) underline underline-offset-2">{m.staging_key_link()}</a>
								</dd>
							{/if}
						{/if}
					</div>
				</dl>

				<section aria-labelledby="staging-uses">
					<h3 id="staging-uses" class="text-xs font-semibold">{m.staging_uses_heading()}</h3>
					{#if needs.length === 0 && loose.length === 0}
						<p class="mt-1 text-2xs leading-4 text-muted-foreground">{m.staging_uses_nothing()}</p>
					{:else}
						<p class="mt-1 text-2xs leading-4 text-muted-foreground">{m.staging_uses_body()}</p>
						<ul class="mt-3 space-y-3">
							{#each needs as need (needKey(need))}
								{@const key = needKey(need)}
								{@const id = `staging-${need.kind}-${need.id}`}
								<li data-testid="staging-need">
									{#if need.kind === 'shared'}
										<label class="flex items-start gap-2 text-xs">
											<Checkbox class="mt-0" bind:checked={() => choices[key] === need.id, (on) => (choices[key] = on ? need.id : '')} disabled={busy} aria-describedby="{id}-by" />
											<span class="font-medium">{sharedNeedName(need)}</span>
										</label>
										<p id="{id}-by" class="mt-1 pl-6 text-2xs leading-4 text-muted-foreground">{m.staging_shared_note({ nodes: nodeNames(need) })}</p>
									{:else}
										<label for={id} class="block truncate text-xs font-medium" title={need.name ?? need.id}>{need.name ?? m.staging_gone()}</label>
										<p id="{id}-by" class="truncate text-2xs text-muted-foreground" title={nodeNames(need)}>{m.staging_used_by({ kind: needKindName(need), nodes: nodeNames(need) })}</p>
										{#if isCollection(need)}
											<div class="mt-1 flex items-center gap-1">
												<Input {id} class="h-7 min-w-0 flex-1 text-xs" bind:value={() => choices[key] ?? '', (value) => (choices[key] = value)} placeholder={m.staging_collection_placeholder()} disabled={busy} autocomplete="off" spellcheck={false} aria-describedby="{id}-by" />
												<Button variant="ghost" size="xs" disabled={busy || choices[key] === need.id} onclick={() => (choices[key] = need.id)}>{m.staging_same()}</Button>
											</div>
										{:else}
											<OptionSelect {id} class="mt-1 w-full" controlled value={choices[key] ?? ''} options={optionsFor(need)} disabled={busy} onchange={(value) => choose(need, value)} aria-describedby="{id}-by" />
										{/if}
									{/if}
								</li>
							{/each}
						</ul>
						{#each loose as need, index (index)}
							<p class="mt-3 rounded-md border border-warning/30 bg-warning/10 px-2 py-1 text-2xs leading-4">{m.staging_by_expression({ node: nodeNames(need), kind: needKindName(need).toLowerCase() })}</p>
						{/each}
					{/if}
				</section>
			</div>

			<div class="shrink-0 border-t border-border bg-card px-4 py-3">
				{#if actionError}
					<p role="alert" class="mb-2 rounded-md border border-destructive/25 bg-destructive/5 px-2 py-1 text-xs text-destructive">{actionError}</p>
				{/if}
				{#each notices as notice (notice)}
					<p role="status" class="mb-2 rounded-md border border-warning/30 bg-warning/10 px-2 py-1 text-xs">{notice}</p>
				{/each}
				{#if question}
					<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
					<div
						role="alertdialog"
						tabindex="-1"
						aria-labelledby="staging-question"
						aria-describedby="staging-question-body"
						data-testid="staging-confirm"
						onkeydown={(event) => {
							if (event.key !== 'Escape') return;
							event.stopPropagation();
							event.preventDefault();
							dismiss();
						}}
					>
						<h3 id="staging-question" class="text-xs font-semibold">{question.title}</h3>
						<p id="staging-question-body" class="mt-1 text-2xs leading-4 text-muted-foreground">{question.body}</p>
						<div class="mt-3 flex justify-end gap-2">
							<Button variant="ghost" disabled={busy} onclick={dismiss}>{m.workflows_cancel()}</Button>
							<Button bind:ref={confirmButton} data-testid="staging-confirm-go" disabled={busy} onclick={() => void confirm()}>{busy ? m.staging_working() : question.action}</Button>
						</div>
					</div>
				{:else}
					<div class="flex flex-wrap gap-2">
						<Button variant={promotable && putBlocked ? 'outline' : 'default'} data-testid="staging-put" disabled={busy || putBlocked !== null} aria-describedby={putBlocked ? 'staging-hint' : undefined} onclick={() => void put()}>
							{busy ? m.staging_working() : status.active && status.staged?.id === status.latest.id ? m.staging_save_choices() : m.staging_put({ revision: status.latest.revision })}
						</Button>
						{#if status.active && status.staged}
							<Button variant={promotable && putBlocked ? 'default' : 'outline'} data-testid="staging-promote" disabled={busy || !promotable} title={promotable ? undefined : m.staging_hint_same()} onclick={() => ask('promote')}>
								<Upload aria-hidden="true" />{m.staging_promote({ revision: status.staged.revision })}
							</Button>
						{/if}
					</div>
					{#if putBlocked}
						<p id="staging-hint" class="mt-2 text-2xs leading-4 text-muted-foreground">{putBlocked}</p>
					{/if}
				{/if}
			</div>
		{/if}
	</Sheet.Content>
</Sheet.Root>
