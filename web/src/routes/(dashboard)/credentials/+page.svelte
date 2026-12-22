<script lang="ts">
	import { onMount } from 'svelte';
	import KeyRound from '@lucide/svelte/icons/key-round';
	import Pencil from '@lucide/svelte/icons/pencil';

	import { message } from '#lib/api/http.js';
	import { createListCredentialTypes, deleteCredential, getCredential, listCredentials } from '#lib/api/generated/credentials/credentials.js';
	import type { CredentialResource, CredentialTypeResource } from '#lib/api/generated/models/index.js';
	import CredentialEditor from '#lib/components/dashboard/credential-editor.svelte';
	import ListStates from '#lib/components/dashboard/list-states.svelte';
	import RowActions from '#lib/components/dashboard/row-actions.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { PageHeader } from '#lib/components/ui/page-header/index.js';
	import { StatusBadge } from '#lib/components/ui/status-badge/index.js';
	import { connectedAccount, connectionState } from '#lib/dashboard/credential-form.js';
	import { deleteParams, isInUseConflict, usageOf, type CredentialUsage } from '#lib/dashboard/credential-usage.js';
	import { DRAIN_PAGE_LIMIT, drainPages, headerCursor, readPage, type CursorPage } from '#lib/dashboard/cursor-page.js';
	import { RequestGuard } from '#lib/dashboard/request-guard.js';
	import { RowFocus } from '#lib/dashboard/row-focus.svelte.js';
	import { toast } from 'svelte-sonner';
	import * as m from '#lib/paraglide/messages.js';

	// The listing is paged by the server, so one request is only its first
	// page: the rows are read to the end before they are shown, or a credential
	// past it would be invisible and unreachable from the editor's picker.
	let rows = $state<CredentialResource[]>([]);
	let loading = $state(true);
	let listFailure = $state<unknown>(null);
	const listGuard = new RequestGuard();
	const rowFocus = new RowFocus();

	/** One page of the credential listing: rows from the body, cursor from the header. */
	async function fetchCredentialPage(cursor: string): Promise<CursorPage<CredentialResource>> {
		const response = await listCredentials({ limit: DRAIN_PAGE_LIMIT, cursor: cursor || undefined });
		if (response.status !== 200) throw new Error(m.credentials_error_list());
		return readPage({ items: response.data, nextCursor: headerCursor(response.headers) });
	}

	async function loadCredentials() {
		const token = listGuard.start();
		listFailure = null;
		loading = rows.length === 0;
		try {
			const items = await drainPages(fetchCredentialPage);
			if (!listGuard.holds(token)) return;
			rows = items;
		} catch (cause) {
			if (!listGuard.holds(token)) return;
			listFailure = cause;
		} finally {
			if (listGuard.holds(token)) loading = false;
		}
	}

	onMount(() => void loadCredentials());

	const types = createListCredentialTypes<CredentialTypeResource[]>(() => ({
		query: {
			select: (response) => {
				if (response.status !== 200) throw new Error(m.credentials_error_types());
				return response.data ?? [];
			}
		}
	}));

	let editor = $state<ReturnType<typeof CredentialEditor>>();
	let deleteOpen = $state(false);
	let pendingDelete = $state<CredentialResource | null>(null);
	let deleting = $state(false);
	let deleteError = $state<string | null>(null);
	// The workflows the delete dialog warns about, read from the credential
	// when the dialog opens. What was shown decides whether the delete forces.
	let deleteUsage = $state<CredentialUsage[]>([]);
	let checkingUsage = $state(false);

	function openCreate() {
		deleteError = null;
		editor?.openCreate();
	}

	function openEdit(credential: CredentialResource) {
		deleteError = null;
		editor?.openEdit(credential);
	}

	function askDelete(credential: CredentialResource) {
		pendingDelete = credential;
		deleteError = null;
		deleteUsage = [];
		deleteOpen = true;
		void loadUsage(credential.id);
	}

	// A failed read leaves the list empty and the dialog's generic warning in
	// place; the server still refuses a delete that would break a workflow.
	async function loadUsage(id: string) {
		checkingUsage = true;
		try {
			const response = await getCredential(id);
			if (response.status === 200 && pendingDelete?.id === id) deleteUsage = usageOf(response.data);
		} catch {
			// The refusal on delete is the backstop.
		} finally {
			if (pendingDelete?.id === id) checkingUsage = false;
		}
	}

	async function confirmDelete() {
		if (!pendingDelete || deleting) return;
		const id = pendingDelete.id;
		deleting = true;
		deleteError = null;
		try {
			const name = pendingDelete.name;
			await deleteCredential(id, deleteParams(deleteUsage));
			const focusNext = rowFocus.leaving(rows.findIndex((row) => row.id === id));
			await loadCredentials();
			focusNext(deleteOpen);
			deleteOpen = false;
			pendingDelete = null;
			toast.success(m.credentials_deleted_toast({ name }));
		} catch (error) {
			deleteError = message(error);
			// A workflow attached it after the dialog opened: show which one,
			// and the next confirm deletes knowing about it.
			if (isInUseConflict(error)) await loadUsage(id);
		} finally {
			deleting = false;
		}
	}
</script>

<svelte:head>
	<title>{m.credentials_page_title()}</title>
</svelte:head>

<section class="mx-auto w-full max-w-(--kf-page-max)">
	<PageHeader title={m.nav_credentials()}>
		{#snippet description()}
			<p class="text-xs text-muted-foreground">
				{m.credentials_description()}
			</p>
		{/snippet}
		{#snippet actions()}
			<Button onclick={openCreate} disabled={types.isPending} class="w-full sm:w-auto">
				<KeyRound aria-hidden="true" />
				{m.credentials_new()}
			</Button>
		{/snippet}
	</PageHeader>

	{#if deleteError && !deleteOpen}
		<p role="alert" class="mt-4 rounded-lg border border-destructive/25 bg-destructive/5 px-3 py-1 text-xs text-destructive">{m.credentials_delete_failed({ message: deleteError })}</p>
	{/if}
	<div class="mt-4">
		<ListStates
			label={m.nav_credentials()}
			loading={loading}
			failed={listFailure !== null}
			error={listFailure}
			count={rows.length}
			rows={2}
			rowClass="h-(--kf-row-h-2line)"
			onRetry={() => void loadCredentials()}
			emptyIcon={KeyRound}
			emptyTitle={m.credentials_empty_title()}
			emptyBody={m.credentials_empty_body()}
		>
			<ul bind:this={rowFocus.list} aria-label={m.nav_credentials()} class="divide-y divide-border overflow-hidden rounded-lg border border-border">
				{#each rows as credential (credential.id)}
					{@const typeName = (types.data ?? []).find((candidate) => candidate.id === credential.type)?.displayName ?? credential.type}
					{@const state = connectionState(credential)}
					{@const signedInAs = connectedAccount(credential)}
					<li class="flex min-h-(--kf-row-h-2line) items-center gap-3 px-3 py-1">
						<div class="min-w-0 flex-1">
							<p class="flex items-center gap-2">
								<span class="truncate text-sm font-medium">{credential.name}</span>
								{#if state}
									<StatusBadge
										class="shrink-0"
										status={state === 'connected' ? 'active' : 'not-connected'}
										label={state === 'connected' ? m.credentials_connected() : m.credentials_not_connected()}
									/>
								{/if}
								<!-- Beside the badge, so the two read as one sentence, and
								     outside it, so a long address is cut short. It takes
								     only the room the name leaves: the name is what a row
								     is found by, and the dialog shows the address in full. -->
								{#if signedInAs}
									<span data-testid="credential-account" class="min-w-0 flex-1 basis-0 truncate text-xs text-muted-foreground" title={signedInAs}>{m.credentials_connected_as({ account: signedInAs })}</span>
								{/if}
							</p>
							<p class="truncate text-xs text-muted-foreground" title={`${typeName} · ${(credential.allowedDomains ?? []).length > 0 ? (credential.allowedDomains ?? []).join(', ') : m.credentials_any_host()}`}>
								{typeName}
								· {(credential.allowedDomains ?? []).length > 0 ? (credential.allowedDomains ?? []).join(', ') : m.credentials_any_host()}
							</p>
						</div>
						<RowActions
							label={m.common_actions_for({ name: credential.name })}
							primary={{ icon: Pencil, label: m.credentials_edit_aria({ name: credential.name }), onclick: () => openEdit(credential) }}
							actions={[{ label: m.credentials_delete(), destructive: true, onSelect: () => askDelete(credential) }]}
						/>
					</li>
				{/each}
			</ul>
		</ListStates>
	</div>

	<CredentialEditor bind:this={editor} types={types.data ?? []} onSaved={() => loadCredentials()} />

	<Dialog.Root bind:open={deleteOpen}>
		<Dialog.Content aria-describedby="credential-delete-description" onCloseAutoFocus={rowFocus.onCloseAutoFocus}>
			<Dialog.Header>
				<Dialog.Title>{m.credentials_delete_title({ name: pendingDelete?.name ?? m.credentials_delete_unnamed() })}</Dialog.Title>
				<Dialog.Description id="credential-delete-description">
					{m.credentials_delete_body()}
				</Dialog.Description>
			</Dialog.Header>
			{#if checkingUsage}
				<p class="text-sm text-muted-foreground">{m.credentials_delete_checking()}</p>
			{:else if deleteUsage.length > 0}
				<div class="space-y-2 text-sm">
					<p>{m.credentials_delete_in_use()}</p>
					<ul class="list-disc space-y-1 pl-5">
						{#each deleteUsage as user (user.workflowId)}
							<li>
								<a class="font-medium text-(--kf-accent-text) underline underline-offset-2" href={`/app/workflows/${encodeURIComponent(user.workflowId)}`}>{user.name}</a>
								{#if user.active}<span class="text-muted-foreground"> ({m.credentials_delete_usage_active()})</span>{/if}
								{#if user.nodes.length > 0}<span class="block text-muted-foreground">{m.credentials_delete_usage_nodes({ nodes: user.nodes.join(', ') })}</span>{/if}
							</li>
						{/each}
					</ul>
				</div>
			{/if}
			{#if deleteError}<p role="alert" class="text-sm text-destructive">{deleteError}</p>{/if}
			<Dialog.Footer>
				<Button type="button" variant="outline" onclick={() => (deleteOpen = false)} disabled={deleting}>{m.credentials_cancel()}</Button>
				<Button type="button" variant="destructive" onclick={() => void confirmDelete()} disabled={deleting || checkingUsage}>
					{deleting ? m.credentials_deleting() : deleteUsage.length > 0 ? m.credentials_delete_anyway() : m.credentials_delete()}
				</Button>
			</Dialog.Footer>
		</Dialog.Content>
	</Dialog.Root>
</section>
