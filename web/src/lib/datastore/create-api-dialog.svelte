<script lang="ts">
	import { goto } from '$app/navigation';
	import Braces from '@lucide/svelte/icons/braces';

	import { getDatastoreEndpointWorkflow } from '#lib/api/generated/datastores/datastores.js';
	import { createWorkflow } from '#lib/api/generated/workflows/workflows.js';
	import FieldError from '#lib/components/dashboard/field-error.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { describedBy, focusFirstInvalid, FormErrors } from '#lib/dashboard/form-errors.svelte.js';
	import { draftParams, resourceIsValid, suggestedResource } from '#lib/datastore/rest-api.js';
	import * as m from '#lib/paraglide/messages.js';

	/**
	 * "Create REST API" on a data table: the server writes a workflow that
	 * serves the table (list, get, create, update, delete), this creates it
	 * as an ordinary draft and opens it in the editor, where the author reads
	 * it, changes what they like and activates it. Nothing goes live here.
	 */
	let { datastoreId, tableName }: { datastoreId: string; tableName: string } = $props();

	let open = $state(false);
	let resource = $state('');
	let requireKey = $state(true);
	let busy = $state(false);
	let form = $state<HTMLFormElement | null>(null);
	const errors = new FormErrors(['resource'] as const);

	const placeholder = $derived(suggestedResource(tableName));

	function start() {
		resource = '';
		requireKey = true;
		errors.reset();
		open = true;
	}

	async function create() {
		errors.reset();
		const typed = resource.trim();
		if (!resourceIsValid(typed)) {
			errors.set('resource', m.restapi_resource_invalid());
			void focusFirstInvalid(form);
			return;
		}
		busy = true;
		try {
			const draft = await getDatastoreEndpointWorkflow(datastoreId, draftParams(typed, requireKey));
			if (draft.status !== 200) throw new Error(m.restapi_unexpected_response());
			const created = await createWorkflow(draft.data.document);
			if (created.status !== 201) throw new Error(m.restapi_unexpected_response());
			open = false;
			await goto(`/app/workflows/${created.data.id}`);
		} catch (error) {
			errors.fail(error);
		} finally {
			busy = false;
		}
		if (errors.blocked) void focusFirstInvalid(form);
	}
</script>

<Button variant="outline" onclick={start}>
	<Braces aria-hidden="true" />{m.restapi_create()}
</Button>

<Dialog.Root bind:open>
	<Dialog.Content aria-describedby="restapi-description">
		<Dialog.Header>
			<Dialog.Title>{m.restapi_dialog_title()}</Dialog.Title>
			<Dialog.Description id="restapi-description">{m.restapi_dialog_description()}</Dialog.Description>
		</Dialog.Header>
		<form
			bind:this={form}
			novalidate
			class="grid gap-4"
			onsubmit={(event) => {
				event.preventDefault();
				void create();
			}}
		>
			<div class="grid gap-2">
				<label for="restapi-resource" class="text-sm font-medium">{m.restapi_resource_label()}</label>
				<Input
					id="restapi-resource"
					bind:value={resource}
					{placeholder}
					autocomplete="off"
					spellcheck={false}
					aria-invalid={errors.of('resource') ? 'true' : undefined}
					aria-describedby={describedBy(errors.of('resource') && 'restapi-resource-error', 'restapi-resource-hint')}
					oninput={() => errors.clear('resource')}
				/>
				<FieldError id="restapi-resource-error" text={errors.of('resource')} />
				<p id="restapi-resource-hint" class="text-xs leading-5 text-muted-foreground">{m.restapi_resource_hint()}</p>
			</div>
			<label class="flex cursor-pointer items-start gap-2 text-xs leading-5">
				<input type="checkbox" bind:checked={requireKey} class="mt-1" />
				<span>
					{m.restapi_require_key()}
					<span class="block text-muted-foreground">{m.restapi_require_key_note()}</span>
				</span>
			</label>
			{#if errors.form}<p role="alert" class="text-sm text-destructive">{errors.form}</p>{/if}
			<Dialog.Footer>
				<Button type="button" variant="outline" onclick={() => (open = false)} disabled={busy}>{m.restapi_cancel()}</Button>
				<Button type="submit" disabled={busy}>{busy ? m.restapi_creating() : m.restapi_create()}</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
