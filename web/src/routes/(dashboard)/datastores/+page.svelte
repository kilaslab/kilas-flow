<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import Database from '@lucide/svelte/icons/database';
	import Pencil from '@lucide/svelte/icons/pencil';

	import { message } from '#lib/api/http.js';
	import {
		createDatastore,
		deleteDatastore,
		listDatastores,
		renameDatastore
	} from '#lib/api/generated/datastores/datastores.js';
	import type { DatastoreResource } from '#lib/api/generated/models/index.js';
	import FieldError from '#lib/components/dashboard/field-error.svelte';
	import ListStates from '#lib/components/dashboard/list-states.svelte';
	import RowActions from '#lib/components/dashboard/row-actions.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { PageHeader } from '#lib/components/ui/page-header/index.js';
	import { DRAIN_PAGE_LIMIT, drainPages, headerCursor, readPage, type CursorPage } from '#lib/dashboard/cursor-page.js';
	import { describedBy, focusFirstInvalid, FormErrors } from '#lib/dashboard/form-errors.svelte.js';
	import { RequestGuard } from '#lib/dashboard/request-guard.js';
	import { RowFocus } from '#lib/dashboard/row-focus.svelte.js';
	import { toast } from 'svelte-sonner';
	import * as m from '#lib/paraglide/messages.js';

	// The listing is paged by the server, so one request is only its first page:
	// the rows are read to the end before they are shown, or a datastore past it
	// would be unreachable from this page entirely.
	let rows = $state<DatastoreResource[]>([]);
	let loading = $state(true);
	let listFailure = $state<unknown>(null);
	const listGuard = new RequestGuard();
	const rowFocus = new RowFocus();

	/** One page of the datastore listing: rows from the body, cursor from the header. */
	async function fetchDatastorePage(cursor: string): Promise<CursorPage<DatastoreResource>> {
		const response = await listDatastores({ limit: DRAIN_PAGE_LIMIT, cursor: cursor || undefined });
		if (response.status !== 200) throw new Error(m.datastores_error_list_response());
		return readPage({ items: response.data.items, nextCursor: headerCursor(response.headers) });
	}

	async function loadDatastores() {
		const token = listGuard.start();
		listFailure = null;
		loading = rows.length === 0;
		try {
			const items = await drainPages(fetchDatastorePage);
			if (!listGuard.holds(token)) return;
			rows = items;
		} catch (cause) {
			if (!listGuard.holds(token)) return;
			listFailure = cause;
		} finally {
			if (listGuard.holds(token)) loading = false;
		}
	}

	onMount(() => void loadDatastores());

	let editorOpen = $state(false);
	let editing = $state<DatastoreResource | null>(null);
	let name = $state('');
	let saving = $state(false);
	const errors = new FormErrors(['name'] as const);
	let form = $state<HTMLFormElement | null>(null);
	let deleteError = $state<string | null>(null);
	let deleting = $state<DatastoreResource | null>(null);
	let removing = $state(false);


	function openCreate() {
		editing = null;
		name = '';
		errors.reset();
		editorOpen = true;
	}

	function openRename(datastore: DatastoreResource) {
		editing = datastore;
		name = datastore.name;
		errors.reset();
		editorOpen = true;
	}

	async function save() {
		errors.reset();
		if (!name.trim()) {
			errors.set('name', m.datastores_error_name_required());
			void focusFirstInvalid(form);
			return;
		}
		saving = true;
		try {
			const body = { name: name.trim() };
			if (editing) {
				const response = await renameDatastore(editing.id, body);
				if (response.status !== 200) throw new Error(m.datastores_error_save_response());
			} else {
				const response = await createDatastore(body);
				if (response.status !== 201) throw new Error(m.datastores_error_save_response());
				// A new table has nothing in it yet: its columns are the next step.
				editorOpen = false;
				toast.success(m.datastores_saved_toast({ name: body.name }));
				await goto(`/datastores/${response.data.id}`);
				return;
			}
			await loadDatastores();
			editorOpen = false;
			toast.success(m.datastores_saved_toast({ name: body.name }));
		} catch (error) {
			errors.fail(error);
		} finally {
			saving = false;
		}
		// After `saving` is cleared: a disabled control cannot take focus.
		if (errors.blocked) void focusFirstInvalid(form);
	}

	function askDelete(datastore: DatastoreResource) {
		deleteError = null;
		deleting = datastore;
	}

	async function remove() {
		if (!deleting) return;
		removing = true;
		deleteError = null;
		try {
			const { id, name } = deleting;
			await deleteDatastore(id);
			const focusNext = rowFocus.leaving(rows.findIndex((row) => row.id === id));
			await loadDatastores();
			focusNext(deleting !== null);
			deleting = null;
			toast.success(m.datastores_deleted_toast({ name }));
		} catch (error) {
			deleteError = message(error);
		} finally {
			removing = false;
		}
	}
</script>

<svelte:head>
	<title>{m.datastores_page_title()}</title>
</svelte:head>

<section class="mx-auto w-full max-w-(--kf-page-max)">
	<PageHeader title={m.nav_datastores()}>
		{#snippet description()}
			<p class="text-xs text-muted-foreground">{m.datastores_subtitle()}</p>
		{/snippet}
		{#snippet actions()}
			<Button onclick={openCreate} class="w-full sm:w-auto sm:shrink-0">
				<Database aria-hidden="true" />
				{m.datastores_new()}
			</Button>
		{/snippet}
	</PageHeader>

	<div class="mt-4">
		<ListStates
			label={m.nav_datastores()}
			loading={loading}
			failed={listFailure !== null}
			error={listFailure}
			count={rows.length}
			rows={2}
			onRetry={() => void loadDatastores()}
			emptyIcon={Database}
			emptyTitle={m.datastores_empty_title()}
			emptyBody={m.datastores_empty_body()}
		>
			<ul bind:this={rowFocus.list} aria-label={m.nav_datastores()} class="divide-y divide-border overflow-hidden rounded-lg border border-border">
				{#each rows as datastore (datastore.id)}
					{@const columnCount = (datastore.columns ?? []).length}
					<li class="flex h-(--kf-row-h) items-center gap-3 px-3">
						<a
							href={`/datastores/${datastore.id}`}
							class="min-w-0 flex-1 truncate rounded text-sm font-medium focus-visible:outline-2 focus-visible:outline-offset-2"
						>
							{datastore.name}
						</a>
						<span class="min-w-20 shrink-0 text-right text-xs tabular-nums text-muted-foreground" data-testid="datastore-column-count">
							{m.datastores_column_count({ count: columnCount })}
						</span>
						<RowActions
							label={m.common_actions_for({ name: datastore.name })}
							primary={{ icon: Pencil, label: m.datastores_rename_aria({ name: datastore.name }), onclick: () => openRename(datastore) }}
							actions={[{ label: m.datastores_delete_submit(), destructive: true, onSelect: () => askDelete(datastore) }]}
						/>
					</li>
				{/each}
			</ul>
		</ListStates>
	</div>

	<Dialog.Root bind:open={editorOpen}>
		<Dialog.Content aria-describedby="datastore-form-description">
			<Dialog.Header>
				<Dialog.Title>{editing ? m.datastores_rename_title() : m.datastores_new()}</Dialog.Title>
				<Dialog.Description id="datastore-form-description">
					{editing
						? m.datastores_rename_description()
						: m.datastores_create_description()}
				</Dialog.Description>
			</Dialog.Header>
			<form bind:this={form} novalidate class="grid gap-4" onsubmit={(event) => { event.preventDefault(); void save(); }}>
				<div class="grid gap-2">
					<label for="datastore-name" class="text-sm font-medium">{m.datastores_name_label()}</label>
					<Input
						id="datastore-name"
						bind:value={name}
						placeholder={m.datastores_name_placeholder()}
						aria-invalid={errors.of('name') ? 'true' : undefined}
						aria-describedby={describedBy(errors.of('name') && 'datastore-name-error')}
						oninput={() => errors.clear('name')}
					/>
					<FieldError id="datastore-name-error" text={errors.of('name')} />
				</div>
				{#if errors.form}<p role="alert" class="text-sm text-destructive">{errors.form}</p>{/if}
				<Dialog.Footer>
					<Button type="button" variant="outline" onclick={() => (editorOpen = false)} disabled={saving}>{m.datastores_cancel()}</Button>
					<Button type="submit" disabled={saving}>{saving ? m.datastores_saving() : editing ? m.datastores_rename_title() : m.datastores_create_submit()}</Button>
				</Dialog.Footer>
			</form>
		</Dialog.Content>
	</Dialog.Root>

	<Dialog.Root open={deleting !== null} onOpenChange={(open) => { if (!open) deleting = null; }}>
		<Dialog.Content aria-describedby="datastore-delete-description" onCloseAutoFocus={rowFocus.onCloseAutoFocus}>
			<Dialog.Header>
				<Dialog.Title>{m.datastores_delete_title({ name: deleting?.name ?? m.datastores_noun() })}</Dialog.Title>
				<Dialog.Description id="datastore-delete-description">
					{m.datastores_delete_description()}
				</Dialog.Description>
			</Dialog.Header>
			{#if deleteError}<p role="alert" class="text-sm text-destructive">{deleteError}</p>{/if}
			<Dialog.Footer>
				<Button type="button" variant="outline" onclick={() => (deleting = null)} disabled={removing}>{m.datastores_cancel()}</Button>
				<Button type="button" variant="destructive" onclick={() => void remove()} disabled={removing}>
					{removing ? m.datastores_deleting() : m.datastores_delete_submit()}
				</Button>
			</Dialog.Footer>
		</Dialog.Content>
	</Dialog.Root>
</section>
