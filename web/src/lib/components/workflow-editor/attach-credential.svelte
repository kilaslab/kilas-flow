<script lang="ts">
	import { tick } from 'svelte';
	import Check from '@lucide/svelte/icons/check';
	import KeyRound from '@lucide/svelte/icons/key-round';

	import OptionSelect, { type OptionSelectOption } from '#lib/components/dashboard/option-select.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { currentLocale } from '#lib/i18n/locale.svelte.js';
	import * as m from '#lib/paraglide/messages.js';
	import { credentialOptionLabels } from '#lib/workflow-editor/credential-labels.js';
	import {
		chooseCredential,
		credentialValue,
		newCredentialValue,
		type CredentialAttachHost,
		type CredentialAttachment
	} from '#lib/workflow-editor/credential-attach.js';

	/**
	 * "Attach credential" on an import report entry that says a node arrived
	 * without its credential.
	 *
	 * It offers what the node's own picker offers for the types the importer
	 * named, and nothing else: the session's credentials of those types and,
	 * where the editor makes credentials in place, its "New … credential"
	 * form. A pick goes through the editor that owns the draft, so the node
	 * ends up exactly as a pick in its picker leaves it.
	 */
	let {
		attachment,
		host,
		nodesLabel,
		open = false
	}: {
		attachment: CredentialAttachment;
		host: CredentialAttachHost;
		/** The entry's nodes as the report names them, for the action's accessible name. */
		nodesLabel: string;
		/** Whether the picker starts open; the report opens it only on a press. */
		open?: boolean;
	} = $props();

	const id = $props.id();
	// Where the editor puts focus back when its "new credential" form closes
	// and the control that opened it is gone; it names the entry by its nodes.
	const anchor = $derived(`credential-attach-${attachment.nodeIDs.join('-')}`);
	// Seeded from the prop once: after that the entry's own buttons decide.
	let expanded = $state((() => open)());
	let select = $state<HTMLButtonElement | null>(null);
	let toggle = $state<HTMLButtonElement | null>(null);

	const multiple = $derived(attachment.choices.length > 1);
	const listed = $derived(attachment.choices.some((choice) => choice.credentials.length > 0));
	const canCreate = $derived(Boolean(host.create));

	function addedLabel(createdAt: string): string {
		const date = new Date(createdAt);
		if (Number.isNaN(date.getTime())) return '';
		return m.properties_credential_added({ date: new Intl.DateTimeFormat(currentLocale(), { dateStyle: 'medium', timeStyle: 'short' }).format(date) });
	}

	async function show() {
		expanded = true;
		await tick();
		select?.focus();
	}

	async function hide() {
		expanded = false;
		await tick();
		// The button that now shows: Attach, or Change once a credential is on.
		(toggle?.isConnected ? toggle : globalThis.document?.getElementById(anchor)?.querySelector('button'))?.focus();
	}

	// The report's credential form opens at z-[60] over the report sheet and
	// its own lists at z-[70]; the picker's list goes there too, so it is never
	// drawn beneath a layer the report raised.
	const POPUP_ABOVE_REPORT = 'z-[70]';

	// "Choose …" first, then each type's credentials and its "New …"; grouped
	// under the type's name when the entry names more than one type. The
	// picker is controlled and stays on "Choose …": every row is an action.
	const choices = $derived.by<OptionSelectOption[]>(() => {
		const rows: OptionSelectOption[] = [{ value: '', label: m.workflows_attach_credential_choose() }];
		for (const choice of attachment.choices) {
			const labels = credentialOptionLabels(choice.credentials, addedLabel);
			const group = multiple ? choice.typeName : undefined;
			for (const credential of choice.credentials) {
				rows.push({ value: credentialValue(choice.typeID, credential.id), label: labels.get(credential.id) ?? credential.name, group });
			}
			if (canCreate) {
				rows.push({ value: newCredentialValue(choice.typeID), label: m.properties_credential_new_option({ type: choice.typeName }), group, testid: 'attach-credential-new' });
			}
		}
		return rows;
	});

	function pick(value: string) {
		const before = attachment.resolved?.credentialID ?? null;
		const outcome = chooseCredential(value, attachment, host);
		// The picker goes and the entry reads as resolved; focus moves to its
		// Change button rather than falling to the page.
		if (outcome === 'attached') void hide();
		if (outcome === 'creating') creatingOver = before;
	}

	function create(typeID: string) {
		const before = attachment.resolved?.credentialID ?? null;
		if (chooseCredential(newCredentialValue(typeID), attachment, host) === 'creating') creatingOver = before;
	}

	// A credential made in the editor's form is attached once it is saved,
	// which happens after the pick. The picker closes when the entry then
	// reads as resolved by a credential it did not have when the form opened.
	let creatingOver: string | null | undefined = undefined;

	$effect(() => {
		const now = attachment.resolved?.credentialID ?? null;
		if (creatingOver === undefined || now === null || now === creatingOver) return;
		creatingOver = undefined;
		expanded = false;
	});
</script>

{#if attachment.resolved && !expanded}
	<div class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-xs leading-5" id={anchor} data-credential-attach>
		<p role="status" class="flex min-w-0 items-center gap-1 text-success" data-credential-resolved>
			<Check aria-hidden="true" class="size-3.5 shrink-0" />
			<span class="min-w-0 wrap-anywhere">{m.workflows_attach_credential_resolved({ name: attachment.resolved.name })}</span>
		</p>
		{#if !host.locked}
			<Button bind:ref={toggle} type="button" variant="ghost" class="h-6 px-2 text-[0.6875rem]" aria-expanded="false" onclick={() => void show()}>
				{m.workflows_attach_credential_change()}
			</Button>
		{/if}
	</div>
{:else if !host.locked}
	<div class="grid min-w-0 gap-1" id={anchor} data-credential-attach>
		{#if !expanded}
			<div>
				<Button
					bind:ref={toggle}
					type="button"
					variant="outline"
					class="h-7 px-2 text-[0.6875rem]"
					aria-expanded="false"
					aria-label={m.workflows_attach_credential_for({ nodes: nodesLabel })}
					data-testid="attach-credential"
					onclick={() => void show()}
				>
					<KeyRound aria-hidden="true" class="size-3.5" />{m.workflows_attach_credential()}
				</Button>
			</div>
		{:else}
			<div id={`${id}-picker`} class="grid min-w-0 gap-1">
				<label class="text-[0.6875rem] font-medium" for={`${id}-select`}>{m.workflows_attach_credential_label()}</label>
				<div class="flex min-w-0 items-center gap-2">
					<OptionSelect
						bind:ref={select}
						id={`${id}-select`}
						value=""
						options={choices}
						controlled
						class="w-full flex-1"
						contentClass="{POPUP_ABOVE_REPORT} max-w-96"
						aria-describedby={attachment.nodeIDs.length > 1 ? `${id}-scope` : undefined}
						data-testid="attach-credential-select"
						onchange={pick}
					/>
					<Button type="button" variant="ghost" class="h-7 shrink-0 px-2 text-[0.6875rem]" onclick={() => void hide()}>{m.workflows_attach_credential_cancel()}</Button>
				</div>
				{#if attachment.nodeIDs.length > 1}
					<p id={`${id}-scope`} class="text-[0.625rem] leading-4 text-muted-foreground">{m.workflows_attach_credential_all_nodes()}</p>
				{/if}
				{#if !listed}
					<!-- The node picker's "none yet" hint, for the report: the form it
					     opens is the editor's own, so the credential is made once. -->
					{#each attachment.choices as choice (choice.typeID)}
						<p class="text-[0.625rem] leading-4 text-muted-foreground">
							{m.workflows_attach_credential_none_listed({ type: choice.typeName })}
							{#if canCreate}
								<button type="button" class="underline underline-offset-2" data-testid="attach-credential-create" onclick={() => create(choice.typeID)}>{m.workflows_attach_credential_create()}</button>
							{/if}
						</p>
					{/each}
				{/if}
			</div>
		{/if}
	</div>
{/if}
