<script lang="ts">
	import Globe from '@lucide/svelte/icons/globe';
	import { toast } from 'svelte-sonner';

	import { errorStatus, message } from '#lib/api/http.js';
	import { deleteEndpointHost, setEndpointHost } from '#lib/api/generated/endpoints/endpoints.js';
	import FieldError from '#lib/components/dashboard/field-error.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { describedBy } from '#lib/dashboard/form-errors.svelte.js';
	import { checkHost, type HostProblem } from '#lib/endpoints/host.js';
	import * as m from '#lib/paraglide/messages.js';

	/**
	 * The domain the workspace's API is served at, set beside the base URL it
	 * changes. `host` is the one the workspace has now, empty for none;
	 * `onChanged` reloads the page's endpoint list, whose base URL and route
	 * URLs then name the new domain.
	 */
	let { host, onChanged }: { host: string; onChanged: () => unknown } = $props();

	let open = $state(false);
	let value = $state('');
	let busy = $state<'save' | 'remove' | null>(null);
	let fieldError = $state<string | null>(null);
	let formError = $state<string | null>(null);
	let input = $state<HTMLInputElement | null>(null);

	const PROBLEMS: Record<HostProblem, () => string> = {
		invalid: m.endpoints_host_invalid,
		own: m.endpoints_host_own
	};

	function reset() {
		value = host;
		fieldError = null;
		formError = null;
		busy = null;
	}

	function refuse(text: string) {
		fieldError = text;
		input?.focus();
	}

	async function save() {
		formError = null;
		const checked = checkHost(value, globalThis.location?.hostname ?? '');
		if (!checked.ok) return refuse(PROBLEMS[checked.problem]());
		busy = 'save';
		try {
			const response = await setEndpointHost({ host: checked.host });
			if (response.status !== 200) throw new Error(m.endpoints_error());
			open = false;
			toast.success(m.endpoints_host_saved());
			await onChanged();
		} catch (error) {
			// The form already checked the shape: a 422 now is a host of the
			// instance itself, one this page does not know of.
			if (errorStatus(error) === 409) refuse(m.endpoints_host_taken());
			else if (errorStatus(error) === 422) refuse(m.endpoints_host_own());
			else formError = message(error);
		} finally {
			busy = null;
		}
	}

	async function remove() {
		formError = null;
		busy = 'remove';
		try {
			await deleteEndpointHost();
			open = false;
			toast.success(m.endpoints_host_removed());
			await onChanged();
		} catch (error) {
			formError = message(error);
		} finally {
			busy = null;
		}
	}
</script>

<Dialog.Root bind:open onOpenChange={(next) => next && reset()}>
	<Dialog.Trigger>
		{#snippet child({ props })}
			<Button {...props} variant="ghost" size="xs" data-testid="api-host-open">
				<Globe aria-hidden="true" />{host ? m.endpoints_host_change() : m.endpoints_host_set()}
			</Button>
		{/snippet}
	</Dialog.Trigger>
	<Dialog.Content aria-describedby="api-host-description">
		<Dialog.Header>
			<Dialog.Title>{m.endpoints_host_title()}</Dialog.Title>
			<Dialog.Description id="api-host-description">{m.endpoints_host_description()}</Dialog.Description>
		</Dialog.Header>
		<form novalidate class="grid gap-4" onsubmit={(event) => { event.preventDefault(); void save(); }}>
			<div class="grid gap-2">
				<label for="api-host" class="text-sm font-medium">{m.endpoints_host_label()}</label>
				<Input
					id="api-host"
					bind:ref={input}
					bind:value
					autocomplete="off"
					autocapitalize="off"
					spellcheck={false}
					inputmode="url"
					placeholder="api.example.com"
					class="font-mono"
					aria-invalid={fieldError ? 'true' : undefined}
					aria-describedby={describedBy(fieldError && 'api-host-error', 'api-host-hint')}
					oninput={() => (fieldError = null)}
				/>
				<FieldError id="api-host-error" text={fieldError ?? undefined} />
				<p id="api-host-hint" class="text-xs text-muted-foreground">{m.endpoints_host_hint()}</p>
			</div>
			{#if formError}<p role="alert" class="text-sm text-destructive">{formError}</p>{/if}
			<Dialog.Footer class="sm:justify-between">
				{#if host}
					<Button type="button" variant="ghost" class="text-destructive" disabled={busy !== null} onclick={() => void remove()}>
						{busy === 'remove' ? m.endpoints_host_removing() : m.endpoints_host_remove()}
					</Button>
				{:else}
					<span></span>
				{/if}
				<div class="flex flex-col-reverse gap-2 sm:flex-row">
					<Button type="button" variant="outline" disabled={busy !== null} onclick={() => (open = false)}>{m.settings_cancel()}</Button>
					<Button type="submit" disabled={busy !== null}>{busy === 'save' ? m.endpoints_host_saving() : m.endpoints_host_save()}</Button>
				</div>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
