<script lang="ts">
	import { tick } from 'svelte';
	import Check from '@lucide/svelte/icons/check';
	import Copy from '@lucide/svelte/icons/copy';

	import { createApiKey } from '#lib/api/generated/auth/auth.js';
	import type { CreatedAPIKeyResource } from '#lib/api/generated/models/index.js';
	import { copyToClipboard } from '#lib/clipboard.js';
	import AgentSetup from '#lib/components/dashboard/agent-setup.svelte';
	import AppsSignIn from '#lib/components/dashboard/apps-sign-in.svelte';
	import FieldError from '#lib/components/dashboard/field-error.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { describedBy, focusFirstInvalid, FormErrors } from '#lib/dashboard/form-errors.svelte.js';
	import { AGENT_CHOICE, chosenScopes, READ_ONLY_CHOICE } from '#lib/dashboard/key-scopes.js';
	import * as m from '#lib/paraglide/messages.js';

	/**
	 * What the "New API key" and "Connect an AI agent" dialogs hold: the form,
	 * then the key, this once. The dialog mounts it when it opens and drops it
	 * when it has closed, and the key goes with it.
	 */
	let {
		forAgent = false,
		appSignIn = false,
		onmade,
		onclose
	}: {
		/** Made for an agent: always limited, as /mcp refuses a key that may do everything. */
		forAgent?: boolean;
		appSignIn?: boolean;
		onmade: () => void | Promise<void>;
		onclose: () => void;
	} = $props();

	// The dialog opens for one of the two and mounts this anew each time.
	// svelte-ignore state_referenced_locally
	const agent = forAgent;
	let label = $state(agent ? m.settings_agent_label() : '');
	let limited = $state(agent);
	const choice = $state({ ...(agent ? AGENT_CHOICE : READ_ONLY_CHOICE) });

	let creating = $state(false);
	const errors = new FormErrors(['label'] as const);
	let form = $state<HTMLFormElement | null>(null);
	let minted = $state<CreatedAPIKeyResource | null>(null);
	let copied = $state(false);
	let copyButton = $state<HTMLElement | null>(null);

	async function submit() {
		const trimmed = label.trim();
		errors.reset();
		if (!trimmed) {
			errors.set('label', m.settings_label_required());
			void focusFirstInvalid(form);
			return;
		}
		creating = true;
		try {
			const response = await createApiKey(limited ? { label: trimmed, scopes: chosenScopes(choice) } : { label: trimmed });
			if (response.status !== 201) throw new Error(m.settings_error_unexpected_key());
			minted = response.data;
			void onmade();
		} catch (error) {
			errors.fail(error);
		} finally {
			creating = false;
		}
		// After `creating` is cleared: a disabled control cannot take focus.
		if (errors.blocked) void focusFirstInvalid(form);
		if (minted) {
			// The button that had focus went with the form.
			await tick();
			copyButton?.focus();
		}
	}

	async function copyToken() {
		if (!minted) return;
		copied = await copyToClipboard(minted.token);
	}
</script>

<Dialog.Header>
	<Dialog.Title>{agent ? m.settings_agent_connect() : m.settings_create_key()}</Dialog.Title>
	<Dialog.Description id="new-api-key-description">
		{!agent ? m.settings_create_key_description() : minted ? m.settings_agent_key_made() : m.settings_agent_description()}
	</Dialog.Description>
</Dialog.Header>
{#if minted}
	<div class="grid grid-cols-[minmax(0,1fr)] gap-2">
		<p id="minted-key-label" class="text-sm font-medium">{m.settings_copy_now()}</p>
		<div class="flex items-center gap-2">
			<code id="minted-key" aria-labelledby="minted-key-label" class="min-w-0 flex-1 truncate rounded-md border border-border bg-muted/40 px-2 py-1 font-mono text-xs select-all">{minted.token}</code>
			<Button bind:ref={copyButton} variant="outline" aria-describedby="minted-key-label" onclick={() => void copyToken()}>
				{#if copied}<Check aria-hidden="true" />{m.settings_copied()}{:else}<Copy aria-hidden="true" />{m.settings_copy()}{/if}
			</Button>
		</div>
		{#if !copied}
			<p class="text-xs text-muted-foreground">{m.settings_copy_by_hand()}</p>
		{/if}
	</div>
	{#if agent}<AgentSetup {appSignIn} />{/if}
	<Dialog.Footer>
		<Button onclick={onclose}>{m.settings_done()}</Button>
	</Dialog.Footer>
{:else}
	<form bind:this={form} novalidate class="grid gap-4" onsubmit={(event) => { event.preventDefault(); void submit(); }}>
		<div class="grid gap-2">
			<label for="api-key-label" class="text-sm font-medium">{m.settings_label()}</label>
			<Input
				id="api-key-label"
				bind:value={label}
				maxlength={255}
				placeholder={m.settings_label_placeholder()}
				aria-invalid={errors.of('label') ? 'true' : undefined}
				aria-describedby={describedBy(errors.of('label') && 'api-key-label-error')}
				oninput={() => errors.clear('label')}
			/>
			<FieldError id="api-key-label-error" text={errors.of('label')} />
		</div>
		<fieldset class="grid gap-2" disabled={creating}>
			<legend class="mb-2 text-sm font-medium">{m.auth_app_may()}</legend>
			{#if !agent}
				<label class="flex items-center gap-2 text-sm">
					<input type="radio" name="api-key-may" class="size-4 shrink-0" value={false} bind:group={limited} />
					{m.settings_key_everything()}
				</label>
				<label class="flex items-center gap-2 text-sm">
					<input type="radio" name="api-key-may" class="size-4 shrink-0" value={true} bind:group={limited} />
					{m.settings_key_chosen()}
				</label>
			{/if}
			{#if limited}
				<div role="group" aria-label={agent ? m.auth_app_may() : m.settings_key_chosen()} class="grid gap-2 {agent ? '' : 'pl-6'}">
					<label class="flex items-center gap-2 text-sm">
						<Checkbox checked disabled />
						{m.auth_app_may_read()}
					</label>
					<label class="flex items-center gap-2 text-sm">
						<Checkbox bind:checked={choice.write} />
						{m.auth_app_may_write()}
					</label>
					<label class="flex items-center gap-2 text-sm">
						<Checkbox bind:checked={choice.run} />
						{m.auth_app_may_run()}
					</label>
					<div>
						<label class="flex items-center gap-2 text-sm {choice.write ? '' : 'text-muted-foreground'}">
							<Checkbox
								bind:checked={() => choice.write && choice.activate, (value) => (choice.activate = value)}
								disabled={!choice.write}
								aria-describedby="api-key-activate-hint"
							/>
							{m.auth_app_may_activate()}
						</label>
						<p id="api-key-activate-hint" class="pl-6 text-xs leading-5 text-muted-foreground">{m.auth_app_may_activate_hint()}</p>
					</div>
					<label class="flex items-center gap-2 text-sm">
						<!-- Changing them includes reading them, on the server as here. -->
						<Checkbox bind:checked={() => choice.readTables || choice.writeTables, (value) => (choice.readTables = value)} disabled={choice.writeTables} />
						{m.settings_key_read_tables()}
					</label>
					<label class="flex items-center gap-2 text-sm">
						<Checkbox bind:checked={choice.writeTables} />
						{m.settings_key_write_tables()}
					</label>
				</div>
			{/if}
		</fieldset>
		{#if agent}<AppsSignIn on={appSignIn} />{/if}
		{#if errors.form}<p role="alert" class="text-sm text-destructive">{errors.form}</p>{/if}
		<Dialog.Footer>
			<Button type="button" variant="outline" onclick={onclose} disabled={creating}>{m.settings_cancel()}</Button>
			<Button type="submit" disabled={creating}>{creating ? m.settings_creating() : m.settings_create_key_action()}</Button>
		</Dialog.Footer>
	</form>
{/if}
