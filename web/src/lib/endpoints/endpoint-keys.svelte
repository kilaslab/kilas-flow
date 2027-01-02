<script lang="ts">
	import { onMount } from 'svelte';
	import Check from '@lucide/svelte/icons/check';
	import Copy from '@lucide/svelte/icons/copy';
	import KeyRound from '@lucide/svelte/icons/key-round';

	import { errorStatus, message } from '#lib/api/http.js';
	import { createEndpointKey, deleteEndpointKey, listEndpointKeys } from '#lib/api/generated/endpoints/endpoints.js';
	import type { CreatedEndpointKeyResource, EndpointKeyResource, EndpointResource } from '#lib/api/generated/models/index.js';
	import FieldError from '#lib/components/dashboard/field-error.svelte';
	import ListStates from '#lib/components/dashboard/list-states.svelte';
	import RowActions from '#lib/components/dashboard/row-actions.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { StatusBadge } from '#lib/components/ui/status-badge/index.js';
	import { describedBy, focusFirstInvalid, FormErrors } from '#lib/dashboard/form-errors.svelte.js';
	import { RowFocus } from '#lib/dashboard/row-focus.svelte.js';
	import { describeScope, readKeyForm, scopeOptions, type KeyField, type KeyFormProblem } from '#lib/endpoints/keys.js';
	import * as m from '#lib/paraglide/messages.js';
	import { copyToClipboard } from '#lib/clipboard.js';
	import { whenInline } from '#lib/dashboard/when.js';
	import { dateLocale } from '#lib/i18n/date-locale.js';

	/**
	 * The endpoint keys of the workspace: the keys callers send to an API
	 * endpoint whose authentication is API key. Until this section a key could
	 * only be minted with curl against create-endpoint-key.
	 *
	 * The list never holds a secret: the server keeps a hash, and the whole key
	 * is in the create answer alone, shown once in the dialog. A caller that
	 * may not manage endpoint keys (an embed session, a workflow-bound key) is
	 * refused the list with 403, and an instance without endpoint keys answers
	 * 503; the section then shows nothing rather than offering a button the
	 * server would refuse.
	 *
	 * `endpoints` is the page's list of served endpoints, used to offer the
	 * ones a key can be scoped to and to mark scope entries nothing serves.
	 * It is null while that list is loading or could not be read: then no
	 * entry is marked and the form says the list is not known, rather than
	 * that no endpoint takes a key.
	 *
	 * `staging` is the same list for the staging side, and null in a workspace
	 * that has nothing there: then every key is production's and nothing says
	 * so. A key opens one side only, so its scope is read against that side.
	 * `side` is the one the page shows, which a new key starts on.
	 */
	let {
		endpoints,
		staging = null,
		side = 'production',
		keyless = $bindable(0)
	}: {
		endpoints: readonly EndpointResource[] | null;
		staging?: readonly EndpointResource[] | null;
		side?: EndpointKeyResource['environment'];
		/** How many of the shown side's routes ask for a key while there is none to send, so every call to them is refused. */
		keyless?: number;
	} = $props();
	const sides: readonly EndpointKeyResource['environment'][] = ['production', 'staging'];
	const sideName = (name: EndpointKeyResource['environment']) => (name === 'staging' ? m.staging_title() : m.staging_production());
	const servedOn = (name: EndpointKeyResource['environment']) => (name === 'staging' ? (staging ?? []) : endpoints);

	/** Opens the form for a new key, for the page's notice that one is missing. */
	export function openCreate() {
		startCreate();
		createOpen = true;
	}

	let keys = $state<EndpointKeyResource[]>([]);
	let loading = $state(true);
	let listFailure = $state<unknown>(null);
	let unavailable = $state(false);
	let pageError = $state<string | null>(null);
	const rowFocus = new RowFocus();

	async function loadKeys() {
		listFailure = null;
		try {
			const response = await listEndpointKeys();
			if (response.status !== 200) throw new Error(m.endpoint_keys_error());
			keys = response.data ?? [];
		} catch (error) {
			// 403: this caller may not manage endpoint keys. 503: the instance
			// runs without them. Neither is a failure to retry.
			if (errorStatus(error) === 403 || errorStatus(error) === 503) unavailable = true;
			else listFailure = error;
		} finally {
			loading = false;
		}
	}

	onMount(() => {
		void loadKeys();
	});

	$effect(() => {
		const known = !loading && !unavailable && listFailure === null;
		keyless = !known || keys.some((key) => key.environment === side) ? 0 : (servedOn(side) ?? []).filter((endpoint) => endpoint.authentication === 'apiKey').length;
	});

	let keySide = $state<EndpointKeyResource['environment']>('production');
	const servedForKey = $derived(servedOn(keySide));
	const options = $derived(servedForKey === null ? [] : scopeOptions(servedForKey));

	let createOpen = $state(false);
	let name = $state('');
	let rateLimit = $state('');
	let scoped = $state(false);
	let chosen = $state<string[]>([]);
	let creating = $state(false);
	let createForm = $state<HTMLFormElement | null>(null);
	const createErrors = new FormErrors<KeyField>(['name', 'rateLimitPerMinute', 'endpoints']);
	let minted = $state<CreatedEndpointKeyResource | null>(null);
	let copied = $state(false);
	// Bumped each time the dialog closes, so a create that answers after the
	// dialog was closed mid-request does not keep its key for the next opening.
	let dialogGeneration = 0;

	const PROBLEMS: Record<KeyFormProblem, () => string> = {
		nameRequired: m.endpoint_keys_name_required,
		nameTooLong: m.endpoint_keys_name_too_long,
		rateInvalid: m.endpoint_keys_rate_invalid,
		scopeEmpty: m.endpoint_keys_scope_empty,
		scopeTooMany: m.endpoint_keys_scope_too_many
	};

	async function submitCreate() {
		createErrors.reset();
		const form = readKeyForm({ name, rateLimit, scoped, endpoints: chosen });
		if (!form.ok) {
			for (const [field, problem] of Object.entries(form.problems) as [KeyField, KeyFormProblem][]) {
				createErrors.set(field, PROBLEMS[problem]());
			}
			void focusFirstInvalid(createForm);
			return;
		}
		// Ticks for endpoints a refetch has since taken away are not on screen,
		// so they are not sent either.
		const body = form.body.endpoints ? { ...form.body, endpoints: form.body.endpoints.filter((entry) => options.includes(entry)) } : form.body;
		if (body.endpoints?.length === 0) {
			createErrors.set('endpoints', PROBLEMS.scopeEmpty());
			void focusFirstInvalid(createForm);
			return;
		}
		const mine = dialogGeneration;
		creating = true;
		try {
			const response = await createEndpointKey({ ...body, environment: keySide });
			if (response.status !== 201) throw new Error(m.endpoint_keys_unexpected());
			if (mine === dialogGeneration) minted = response.data;
			await loadKeys();
		} catch (error) {
			if (mine === dialogGeneration) createErrors.fail(error);
			else pageError = message(error);
		} finally {
			creating = false;
		}
		if (mine === dialogGeneration && createErrors.blocked) void focusFirstInvalid(createForm);
	}

	function resetCreate() {
		name = '';
		rateLimit = '';
		scoped = false;
		chosen = [];
		createErrors.reset();
		minted = null;
		copied = false;
	}

	function startCreate() {
		pageError = null;
		keySide = side;
	}

	function closeCreate() {
		dialogGeneration += 1;
		createOpen = false;
		resetCreate();
	}

	function toggle(entry: string, on: boolean) {
		chosen = on ? [...chosen.filter((item) => item !== entry), entry] : chosen.filter((item) => item !== entry);
		createErrors.clear('endpoints');
	}

	async function copyToken() {
		if (!minted) return;
		copied = await copyToClipboard(minted.token);
	}

	let revoking = $state<EndpointKeyResource | null>(null);
	let revokingBusy = $state(false);

	async function confirmRevoke() {
		if (!revoking || revokingBusy) return;
		const { id } = revoking;
		revokingBusy = true;
		pageError = null;
		try {
			await deleteEndpointKey(id);
		} catch (error) {
			// A key revoked meanwhile, in another tab, is gone either way.
			if (errorStatus(error) !== 404) pageError = message(error);
		}
		const focusNext = pageError === null ? rowFocus.leaving(keys.findIndex((key) => key.id === id)) : null;
		await loadKeys();
		focusNext?.(revoking !== null);
		revoking = null;
		revokingBusy = false;
	}
</script>

{#if !unavailable}
	<section aria-labelledby="endpoint-keys" data-testid="endpoint-keys">
		<div class="flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between">
			<div class="min-w-0">
				<h2 id="endpoint-keys" class="text-sm font-semibold">{m.endpoint_keys_heading()}</h2>
				<p class="mt-1 max-w-prose text-xs leading-5 text-muted-foreground">{m.endpoint_keys_description()}</p>
			</div>
			<Dialog.Root bind:open={createOpen} onOpenChange={(open) => (open ? startCreate() : closeCreate())}>
				<Dialog.Trigger>
					{#snippet child({ props })}
						<Button {...props} variant="outline" class="w-full sm:w-auto sm:shrink-0">
							<KeyRound aria-hidden="true" />
							{m.endpoint_keys_new()}
						</Button>
					{/snippet}
				</Dialog.Trigger>
				<Dialog.Content aria-describedby="new-endpoint-key-description">
					<Dialog.Header>
						<Dialog.Title>{m.endpoint_keys_create_title()}</Dialog.Title>
						<Dialog.Description id="new-endpoint-key-description">{m.endpoint_keys_create_description()}</Dialog.Description>
					</Dialog.Header>
					{#if minted}
						<div class="grid grid-cols-[minmax(0,1fr)] gap-2">
							<p id="minted-endpoint-key-label" class="text-sm font-medium">{m.endpoint_keys_copy_now()}</p>
							<div class="flex items-center gap-2">
								<code id="minted-endpoint-key" aria-labelledby="minted-endpoint-key-label" data-testid="minted-endpoint-key" class="min-w-0 flex-1 truncate rounded-md border border-border bg-muted/40 px-2 py-1 font-mono text-xs select-all">{minted.token}</code>
								<Button variant="outline" onclick={() => void copyToken()}>
									{#if copied}<Check aria-hidden="true" />{m.settings_copied()}{:else}<Copy aria-hidden="true" />{m.settings_copy()}{/if}
								</Button>
							</div>
							{#if !copied}
								<p class="text-xs text-muted-foreground">{m.settings_copy_by_hand()}</p>
							{/if}
						</div>
						<Dialog.Footer>
							<Button onclick={closeCreate}>{m.settings_done()}</Button>
						</Dialog.Footer>
					{:else}
						<form bind:this={createForm} novalidate class="grid gap-4" onsubmit={(event) => { event.preventDefault(); void submitCreate(); }}>
							<div class="grid gap-2">
								<label for="endpoint-key-name" class="text-sm font-medium">{m.endpoint_keys_name_label()}</label>
								<Input
									id="endpoint-key-name"
									bind:value={name}
																		autocomplete="off"
									placeholder={m.endpoint_keys_name_placeholder()}
									aria-invalid={createErrors.of('name') ? 'true' : undefined}
									aria-describedby={describedBy(createErrors.of('name') && 'endpoint-key-name-error', 'endpoint-key-name-hint')}
									oninput={() => createErrors.clear('name')}
								/>
								<FieldError id="endpoint-key-name-error" text={createErrors.of('name')} />
								<p id="endpoint-key-name-hint" class="text-xs text-muted-foreground">{m.endpoint_keys_name_hint()}</p>
							</div>
							{#if staging !== null}
								<fieldset class="grid gap-2">
									<legend class="mb-2 text-sm font-medium">{m.endpoint_keys_side_label()}</legend>
									<div class="flex gap-4">
										{#each sides as name (name)}
											<label class="flex items-center gap-2 text-sm">
												<input
													type="radio"
													name="endpoint-key-side"
													value={name}
													class="size-3.5 accent-primary"
													bind:group={keySide}
													aria-describedby="endpoint-key-side-hint"
													onchange={() => {
														// The ticks named the other side's endpoints.
														chosen = [];
														scoped = false;
														createErrors.clear('endpoints');
													}}
												/>
												{sideName(name)}
											</label>
										{/each}
									</div>
									<p id="endpoint-key-side-hint" class="text-xs text-muted-foreground">{m.endpoint_keys_side_hint()}</p>
								</fieldset>
							{/if}
							<div class="grid gap-2">
								<label for="endpoint-key-rate" class="text-sm font-medium">{m.endpoint_keys_rate_label()}</label>
								<Input
									id="endpoint-key-rate"
									bind:value={rateLimit}
									inputmode="numeric"
									autocomplete="off"
									class="w-40"
									aria-invalid={createErrors.of('rateLimitPerMinute') ? 'true' : undefined}
									aria-describedby={describedBy(createErrors.of('rateLimitPerMinute') && 'endpoint-key-rate-error', 'endpoint-key-rate-hint')}
									oninput={() => createErrors.clear('rateLimitPerMinute')}
								/>
								<FieldError id="endpoint-key-rate-error" text={createErrors.of('rateLimitPerMinute')} />
								<p id="endpoint-key-rate-hint" class="text-xs text-muted-foreground">{m.endpoint_keys_rate_hint()}</p>
							</div>
							<fieldset class="grid gap-2">
								<legend class="sr-only">{m.endpoint_keys_scope_label()}</legend>
								<label class="flex items-center gap-2 text-sm font-medium">
									<input
										type="checkbox"
										class="size-3.5 accent-primary"
										bind:checked={scoped}
										disabled={options.length === 0 && !scoped}
										aria-describedby="endpoint-key-scope-hint"
										onchange={() => createErrors.clear('endpoints')}
									/>
									{m.endpoint_keys_scope_label()}
								</label>
								<p id="endpoint-key-scope-hint" class="text-xs text-muted-foreground">
									{servedForKey === null ? m.endpoint_keys_scope_unknown() : options.length === 0 ? m.endpoint_keys_scope_none() : m.endpoint_keys_scope_hint()}
								</p>
								{#if scoped && options.length > 0}
									<div
										role="group"
										aria-label={m.endpoint_keys_scope_label()}
										aria-describedby={describedBy(createErrors.of('endpoints') && 'endpoint-key-scope-error')}
										class="grid max-h-48 gap-1 overflow-y-auto rounded-md border border-border p-2"
									>
										{#each options as entry, index (entry)}
											<label class="flex min-w-0 items-center gap-2 font-mono text-xs">
												<!-- The first box carries the refusal, so a failed submit lands focus where ticking fixes it. -->
												<input
													type="checkbox"
													class="size-3.5 shrink-0 accent-primary"
													checked={chosen.includes(entry)}
													aria-invalid={index === 0 && createErrors.of('endpoints') ? 'true' : undefined}
													aria-describedby={index === 0 ? describedBy(createErrors.of('endpoints') && 'endpoint-key-scope-error') : undefined}
													onchange={(event) => toggle(entry, event.currentTarget.checked)}
												/>
												<span class="truncate" title={entry}>{entry}</span>
											</label>
										{/each}
									</div>
								{/if}
								<FieldError id="endpoint-key-scope-error" text={createErrors.of('endpoints')} />
							</fieldset>
							{#if createErrors.form}<p role="alert" class="text-sm text-destructive">{createErrors.form}</p>{/if}
							<Dialog.Footer>
								<Button type="button" variant="outline" onclick={closeCreate} disabled={creating}>{m.settings_cancel()}</Button>
								<Button type="submit" disabled={creating}>{creating ? m.settings_creating() : m.endpoint_keys_create()}</Button>
							</Dialog.Footer>
						</form>
					{/if}
				</Dialog.Content>
			</Dialog.Root>
		</div>
		{#if pageError}
			<p role="alert" class="mt-2 text-xs text-destructive">{pageError}</p>
		{/if}
		<div class="mt-2">
			<ListStates
				label={m.endpoint_keys_heading()}
				{loading}
				failed={listFailure !== null}
				error={listFailure}
				count={keys.length}
				rows={2}
				rowClass="h-(--kf-row-h-2line)"
				onRetry={() => void loadKeys()}
				emptyIcon={KeyRound}
				emptyTitle={m.endpoint_keys_empty_title()}
				emptyBody={m.endpoint_keys_empty_body()}
			>
				<ul bind:this={rowFocus.list} aria-label={m.endpoint_keys_heading()} class="divide-y divide-border overflow-hidden rounded-lg border border-border bg-card">
					{#each keys as key (key.id)}
						{@const scope = describeScope(key, servedOn(key.environment))}
						<li class="flex min-h-(--kf-row-h-2line) items-center gap-3 px-3 py-2">
							<div class="min-w-0 flex-1">
								<p class="flex min-w-0 items-center gap-2 text-sm font-medium">
									<span class="truncate">{key.name}</span>
									{#if key.environment === 'staging'}<StatusBadge status="staged" label={m.staging_title()} class="shrink-0" />{/if}
								</p>
								<p class="truncate text-xs text-muted-foreground">
									<span class="font-mono">{key.prefix}</span>
									{m.endpoint_keys_created({ at: whenInline(key.createdAt) })}
									· {key.rateLimitPerMinute > 0 ? m.endpoint_keys_rate({ rate: key.rateLimitPerMinute.toLocaleString(dateLocale()) }) : m.endpoint_keys_no_rate()}
								</p>
								{#if scope === null}
									<p class="text-xs text-muted-foreground">{m.endpoint_keys_every_endpoint()}</p>
								{:else}
									<ul class="mt-1 flex flex-wrap gap-1">
										{#each scope as item (item.entry)}
											<li class="max-w-full truncate rounded border border-border px-1 font-mono text-(length:--kf-text-2xs) {item.served === false ? 'text-muted-foreground line-through' : ''}" title={item.served === false ? `${item.entry} · ${m.endpoint_keys_not_served()}` : item.entry}>
												{item.entry}
												{#if item.served === false}<span class="sr-only">({m.endpoint_keys_not_served()})</span>{/if}
											</li>
										{/each}
									</ul>
								{/if}
							</div>
							<RowActions
								label={m.common_actions_for({ name: key.name })}
								actions={[{ label: m.settings_revoke(), destructive: true, onSelect: () => (revoking = key) }]}
							/>
						</li>
					{/each}
				</ul>
			</ListStates>
		</div>
	</section>

	<Dialog.Root open={revoking !== null} onOpenChange={(open) => !open && (revoking = null)}>
		<Dialog.Content aria-describedby="revoke-endpoint-key-description" onCloseAutoFocus={rowFocus.onCloseAutoFocus}>
			<Dialog.Header>
				<Dialog.Title>{m.endpoint_keys_revoke_title({ name: revoking?.name ?? '' })}</Dialog.Title>
				<Dialog.Description id="revoke-endpoint-key-description">{m.endpoint_keys_revoke_description()}</Dialog.Description>
			</Dialog.Header>
			<Dialog.Footer>
				<Button type="button" variant="outline" onclick={() => (revoking = null)} disabled={revokingBusy}>{m.settings_cancel()}</Button>
				<Button type="button" variant="destructive" onclick={() => void confirmRevoke()} disabled={revokingBusy}>
					{revokingBusy ? m.settings_revoking() : m.settings_revoke()}
				</Button>
			</Dialog.Footer>
		</Dialog.Content>
	</Dialog.Root>
{/if}
