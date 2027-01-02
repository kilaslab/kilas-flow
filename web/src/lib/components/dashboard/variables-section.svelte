<script lang="ts">
	import { message } from '#lib/api/http.js';
	import { onMount } from 'svelte';
	import Braces from '@lucide/svelte/icons/braces';
	import Pencil from '@lucide/svelte/icons/pencil';

	import { createVariable, deleteVariable, listVariables, updateVariable } from '#lib/api/generated/variables/variables.js';
	import type { VariableResource } from '#lib/api/generated/models/index.js';
	import FieldError from '#lib/components/dashboard/field-error.svelte';
	import ListStates from '#lib/components/dashboard/list-states.svelte';
	import RowActions from '#lib/components/dashboard/row-actions.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { describedBy, focusFirstInvalid, FormErrors } from '#lib/dashboard/form-errors.svelte.js';
	import { RequestGuard } from '#lib/dashboard/request-guard.js';
	import { RowFocus } from '#lib/dashboard/row-focus.svelte.js';
	import * as m from '#lib/paraglide/messages.js';
	import { toast } from 'svelte-sonner';

	/**
	 * Settings → Variables (FEAT-m7aw75): the tenant's key/value pairs every
	 * workflow reads as `$vars.KEY`. Values are plain text on the server, so the
	 * section says plainly that secrets belong in a credential.
	 */
	const KEY_PATTERN = /^[A-Za-z_][A-Za-z0-9_]*$/;

	let rows = $state<VariableResource[]>([]);
	let loading = $state(true);
	let listFailure = $state<unknown>(null);
	const listGuard = new RequestGuard();
	const rowFocus = new RowFocus();

	let newKey = $state('');
	let newValue = $state('');
	let adding = $state(false);
	// Both forms name their fields by the path in the request body. The value for
	// staging is in the edit dialog alone: most workspaces never need one.
	const addErrors = new FormErrors(['key', 'value'] as const);
	let addForm = $state<HTMLFormElement | null>(null);

	let editing = $state<VariableResource | null>(null);
	let editKey = $state('');
	let editValue = $state('');
	let editStagingValue = $state('');
	let saving = $state(false);
	const editErrors = new FormErrors(['key', 'value', 'stagingValue'] as const);
	let editForm = $state<HTMLFormElement | null>(null);

	let removing = $state<VariableResource | null>(null);
	let removingBusy = $state(false);
	let removeError = $state<string | null>(null);

	async function load() {
		const token = listGuard.start();
		listFailure = null;
		loading = rows.length === 0;
		try {
			const response = await listVariables();
			if (response.status !== 200) throw new Error(m.settings_variables_error_unexpected());
			if (!listGuard.holds(token)) return;
			rows = response.data ?? [];
		} catch (cause) {
			if (!listGuard.holds(token)) return;
			listFailure = cause;
		} finally {
			if (listGuard.holds(token)) loading = false;
		}
	}

	onMount(() => void load());

	/** The client-side half of the server's key rule, so a typo is caught before a round trip. */
	function keyProblem(key: string): string | null {
		if (!key) return m.settings_variables_key_required();
		if (key.length > 64 || !KEY_PATTERN.test(key)) return m.settings_variables_key_invalid();
		return null;
	}

	async function submitAdd() {
		const key = newKey.trim();
		addErrors.reset();
		const problem = keyProblem(key);
		if (problem) {
			addErrors.set('key', problem);
			void focusFirstInvalid(addForm);
			return;
		}
		adding = true;
		try {
			const response = await createVariable({ key, value: newValue });
			if (response.status !== 201) throw new Error(m.settings_variables_error_unexpected());
			newKey = '';
			newValue = '';
			await load();
			toast.success(m.settings_variables_saved_toast({ name: key }));
			// Ready for the next pair.
			document.getElementById('variable-new-key')?.focus();
		} catch (error) {
			addErrors.fail(error);
		} finally {
			adding = false;
		}
		if (addErrors.blocked) void focusFirstInvalid(addForm);
	}

	function openEdit(variable: VariableResource) {
		editing = variable;
		editKey = variable.key;
		editValue = variable.value;
		editStagingValue = variable.stagingValue ?? '';
		editErrors.reset();
	}

	async function submitEdit() {
		if (!editing) return;
		const key = editKey.trim();
		editErrors.reset();
		const problem = keyProblem(key);
		if (problem) {
			editErrors.set('key', problem);
			void focusFirstInvalid(editForm);
			return;
		}
		saving = true;
		try {
			const response = await updateVariable(editing.id, { key, value: editValue, stagingValue: editStagingValue });
			if (response.status !== 200) throw new Error(m.settings_variables_error_unexpected());
			editing = null;
			await load();
			toast.success(m.settings_variables_saved_toast({ name: key }));
		} catch (error) {
			editErrors.fail(error);
		} finally {
			saving = false;
		}
		if (editErrors.blocked) void focusFirstInvalid(editForm);
	}

	async function confirmRemove() {
		if (!removing) return;
		removingBusy = true;
		removeError = null;
		try {
			const { id, key } = removing;
			const response = await deleteVariable(id);
			if (response.status !== 204) throw new Error(m.settings_variables_error_unexpected());
			const focusNext = rowFocus.leaving(rows.findIndex((row) => row.id === id));
			await load();
			focusNext(removing !== null);
			removing = null;
			toast.success(m.settings_variables_deleted_toast({ name: key }));
		} catch (error) {
			removeError = message(error);
		} finally {
			removingBusy = false;
		}
	}
</script>

<section aria-label={m.settings_variables()} class="rounded-xl border border-border bg-card p-4">
	<h2 class="text-sm font-semibold">{m.settings_variables()}</h2>
	<p class="mt-1 text-xs leading-5 text-muted-foreground">{m.settings_variables_description()}</p>
	<p role="note" class="mt-1 text-xs leading-5 text-muted-foreground">{m.settings_variables_secret_note()}</p>

	<form
		bind:this={addForm}
		novalidate
		class="mt-3 grid gap-2 sm:grid-cols-[minmax(0,12rem)_minmax(0,1fr)_auto] sm:items-start"
		onsubmit={(event) => {
			event.preventDefault();
			void submitAdd();
		}}
	>
		<div class="grid gap-1">
			<label for="variable-new-key" class="text-xs font-medium">{m.settings_variables_key()}</label>
			<Input
				id="variable-new-key"
				bind:value={newKey}
				maxlength={64}
				autocomplete="off"
				spellcheck={false}
				class="font-mono"
				placeholder={m.settings_variables_key_placeholder()}
				aria-invalid={addErrors.of('key') ? 'true' : undefined}
				aria-describedby={describedBy(addErrors.of('key') && 'variable-new-key-error')}
				oninput={() => addErrors.clear('key')}
			/>
		</div>
		<div class="grid gap-1">
			<label for="variable-new-value" class="text-xs font-medium">{m.settings_variables_value()}</label>
			<Input
				id="variable-new-value"
				bind:value={newValue}
				maxlength={4096}
				autocomplete="off"
				spellcheck={false}
				aria-invalid={addErrors.of('value') ? 'true' : undefined}
				aria-describedby={describedBy(addErrors.of('value') && 'variable-new-value-error')}
				oninput={() => addErrors.clear('value')}
			/>
		</div>
		<Button type="submit" class="sm:mt-5" disabled={adding}>{adding ? m.settings_variables_adding() : m.settings_variables_add()}</Button>
		<!-- Under the whole row rather than under each input: the key column is
		     12rem wide, and a sentence there wraps to four lines. Each input
		     still names its own line. -->
		{#if addErrors.of('key') || addErrors.of('value')}
			<div class="grid gap-1 sm:col-span-3">
				<FieldError id="variable-new-key-error" text={addErrors.of('key')} />
				<FieldError id="variable-new-value-error" text={addErrors.of('value')} />
			</div>
		{/if}
		{#if addErrors.form}<p role="alert" class="text-sm text-destructive sm:col-span-3">{addErrors.form}</p>{/if}
	</form>

	<div class="mt-4">
		<ListStates
			label={m.settings_variables()}
			{loading}
			failed={listFailure !== null}
			error={listFailure}
			count={rows.length}
			rows={2}
			rowClass="h-(--kf-row-h-2line)"
			onRetry={() => void load()}
			emptyIcon={Braces}
			emptyTitle={m.settings_variables_empty_title()}
			emptyBody={m.settings_variables_empty_body()}
		>
			<ul bind:this={rowFocus.list} aria-label={m.settings_variables()} class="divide-y divide-border overflow-hidden rounded-lg border border-border">
				{#each rows as variable (variable.id)}
					<li class="flex min-h-(--kf-row-h-2line) items-center gap-3 px-3 py-1">
						<div class="min-w-0 flex-1">
							<p class="truncate font-mono text-sm">{variable.key}</p>
							<p class="truncate text-xs text-muted-foreground" title={variable.value}>{variable.value || '—'}</p>
							{#if variable.stagingValue}
								<p class="truncate text-xs text-muted-foreground" title={variable.stagingValue}>{m.settings_variables_on_staging({ value: variable.stagingValue })}</p>
							{/if}
						</div>
						<RowActions
							label={m.common_actions_for({ name: variable.key })}
							primary={{ icon: Pencil, label: m.settings_variables_edit_title({ key: variable.key }), onclick: () => openEdit(variable) }}
							actions={[{ label: m.settings_variables_delete(), destructive: true, onSelect: () => { removeError = null; removing = variable; } }]}
						/>
					</li>
				{/each}
			</ul>
		</ListStates>
	</div>

	<Dialog.Root open={editing !== null} onOpenChange={(open) => !open && (editing = null)}>
		<Dialog.Content>
			<Dialog.Header>
				<Dialog.Title>{m.settings_variables_edit_title({ key: editing?.key ?? '' })}</Dialog.Title>
			</Dialog.Header>
			<form
				bind:this={editForm}
				novalidate
				class="grid gap-4"
				onsubmit={(event) => {
					event.preventDefault();
					void submitEdit();
				}}
			>
				<div class="grid gap-2">
					<label for="variable-edit-key" class="text-sm font-medium">{m.settings_variables_key()}</label>
					<Input
						id="variable-edit-key"
						bind:value={editKey}
						maxlength={64}
						autocomplete="off"
						spellcheck={false}
						class="font-mono"
						aria-invalid={editErrors.of('key') ? 'true' : undefined}
						aria-describedby={describedBy(editErrors.of('key') && 'variable-edit-key-error')}
						oninput={() => editErrors.clear('key')}
					/>
					<FieldError id="variable-edit-key-error" text={editErrors.of('key')} />
				</div>
				<div class="grid gap-2">
					<label for="variable-edit-value" class="text-sm font-medium">{m.settings_variables_value()}</label>
					<Input
						id="variable-edit-value"
						bind:value={editValue}
						maxlength={4096}
						autocomplete="off"
						spellcheck={false}
						aria-invalid={editErrors.of('value') ? 'true' : undefined}
						aria-describedby={describedBy(editErrors.of('value') && 'variable-edit-value-error')}
						oninput={() => editErrors.clear('value')}
					/>
					<FieldError id="variable-edit-value-error" text={editErrors.of('value')} />
				</div>
				<div class="grid gap-2">
					<label for="variable-edit-staging-value" class="text-sm font-medium">{m.settings_variables_staging_value()}</label>
					<Input
						id="variable-edit-staging-value"
						bind:value={editStagingValue}
						maxlength={4096}
						autocomplete="off"
						spellcheck={false}
						aria-invalid={editErrors.of('stagingValue') ? 'true' : undefined}
						aria-describedby={describedBy('variable-edit-staging-value-help', editErrors.of('stagingValue') && 'variable-edit-staging-value-error')}
						oninput={() => editErrors.clear('stagingValue')}
					/>
					<p id="variable-edit-staging-value-help" class="text-xs leading-5 text-muted-foreground">{m.settings_variables_staging_value_help()}</p>
					<FieldError id="variable-edit-staging-value-error" text={editErrors.of('stagingValue')} />
				</div>
				{#if editErrors.form}<p role="alert" class="text-sm text-destructive">{editErrors.form}</p>{/if}
				<Dialog.Footer>
					<Button type="button" variant="outline" onclick={() => (editing = null)} disabled={saving}>{m.settings_cancel()}</Button>
					<Button type="submit" disabled={saving}>{saving ? m.settings_variables_saving() : m.settings_variables_save()}</Button>
				</Dialog.Footer>
			</form>
		</Dialog.Content>
	</Dialog.Root>

	<Dialog.Root open={removing !== null} onOpenChange={(open) => !open && (removing = null)}>
		<Dialog.Content aria-describedby="delete-variable-description" onCloseAutoFocus={rowFocus.onCloseAutoFocus}>
			<Dialog.Header>
				<Dialog.Title>{m.settings_variables_delete_title({ key: removing?.key ?? '' })}</Dialog.Title>
				<Dialog.Description id="delete-variable-description">{m.settings_variables_delete_description()}</Dialog.Description>
			</Dialog.Header>
			{#if removeError}<p role="alert" class="text-sm text-destructive">{removeError}</p>{/if}
			<Dialog.Footer>
				<Button type="button" variant="outline" onclick={() => (removing = null)} disabled={removingBusy}>{m.settings_cancel()}</Button>
				<Button type="button" variant="destructive" onclick={() => void confirmRemove()} disabled={removingBusy}>
					{removingBusy ? m.settings_variables_deleting() : m.settings_variables_delete()}
				</Button>
			</Dialog.Footer>
		</Dialog.Content>
	</Dialog.Root>
</section>
