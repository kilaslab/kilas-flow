<script lang="ts">
	import { onMount } from 'svelte';
	import Bot from '@lucide/svelte/icons/bot';
	import ExternalLink from '@lucide/svelte/icons/external-link';
	import KeyRound from '@lucide/svelte/icons/key-round';
	import LogOut from '@lucide/svelte/icons/log-out';
	import UserRoundPlus from '@lucide/svelte/icons/user-round-plus';

	import { message } from '#lib/api/http.js';
	import {
		createGetMe,
		createGetSetup,
		listApiKeys,
		logout,
		revokeApiKey
	} from '#lib/api/generated/auth/auth.js';
	import { createGetHealth } from '#lib/api/generated/system/system.js';
	import type { APIKeyResource, HealthOutputBody, PrincipalResource, SetupOutputBody } from '#lib/api/generated/models/index.js';
	import ConnectedAppsSection from '#lib/components/dashboard/connected-apps-section.svelte';
	import ListStates from '#lib/components/dashboard/list-states.svelte';
	import NewApiKey from '#lib/components/dashboard/new-api-key.svelte';
	import RowActions from '#lib/components/dashboard/row-actions.svelte';
	import LocaleSwitcher from '#lib/components/dashboard/locale-switcher.svelte';
	import ServerUpdates from '#lib/components/dashboard/server-updates.svelte';
	import VariablesSection from '#lib/components/dashboard/variables-section.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { PageHeader } from '#lib/components/ui/page-header/index.js';
	import { DRAIN_PAGE_LIMIT, drainPages, headerCursor, readPage, type CursorPage } from '#lib/dashboard/cursor-page.js';
	import { instanceConfigLinks } from '#lib/dashboard/help-links.js';
	import { describeKey } from '#lib/dashboard/key-scopes.js';
	import { RequestGuard } from '#lib/dashboard/request-guard.js';
	import { RowFocus } from '#lib/dashboard/row-focus.svelte.js';
	import * as m from '#lib/paraglide/messages.js';
	import { toast } from 'svelte-sonner';
	import { whenInline } from '#lib/dashboard/when.js';

	/**
	 * Settings: account, API keys and instance info (FEAT-x5km1z).
	 *
	 * The key endpoints existed with no UI, so server-to-server keys needed
	 * curl plus a session cookie. Create shows the secret once — the server
	 * keeps only a hash and cannot show it again — and revoke keeps the row
	 * for audit, which is why the list marks revoked keys rather than
	 * dropping them.
	 */
	let rows = $state<APIKeyResource[]>([]);
	let loading = $state(true);
	let listFailure = $state<unknown>(null);
	const listGuard = new RequestGuard();
	const rowFocus = new RowFocus();

	/** One page of the key listing: rows from the body, cursor from the header. */
	async function fetchKeyPage(cursor: string): Promise<CursorPage<APIKeyResource>> {
		const response = await listApiKeys({ limit: DRAIN_PAGE_LIMIT, cursor: cursor || undefined });
		if (response.status !== 200) throw new Error(m.settings_error_unexpected_key());
		return readPage({ items: response.data.items, nextCursor: headerCursor(response.headers) });
	}

	async function loadKeys() {
		const token = listGuard.start();
		listFailure = null;
		loading = rows.length === 0;
		try {
			const items = await drainPages(fetchKeyPage);
			if (!listGuard.holds(token)) return;
			rows = items;
		} catch (cause) {
			if (!listGuard.holds(token)) return;
			listFailure = cause;
		} finally {
			if (listGuard.holds(token)) loading = false;
		}
	}

	onMount(() => void loadKeys());

	const health = createGetHealth<HealthOutputBody>(() => ({
		query: {
			select: (response) => {
				if (response.status !== 200) throw new Error(m.settings_error_unexpected_health());
				return response.data;
			}
		}
	}));
	// The health probe says whether auth is on, so /auth/me is only asked when
	// there can be someone signed in: with auth off it answered 401 on every
	// visit, and that 401 was how this page used to learn the mode. An
	// unreadable probe still asks, which keeps the account visible.
	const identity = createGetMe<PrincipalResource>(() => ({
		query: {
			retry: false,
			enabled: health.isSuccess ? health.data.authEnabled : health.isError,
			select: (response) => {
				if (response.status !== 200) throw new Error(m.settings_error_unexpected_identity());
				return response.data;
			}
		}
	}));

	// A server that runs without a sign-in only because it always did invites
	// its operator to create the owner; one with sign-in switched off does not.
	const setup = createGetSetup<SetupOutputBody>(() => ({
		query: {
			retry: false,
			enabled: health.data?.authEnabled === false,
			select: (response) => {
				if (response.status !== 200) throw new Error(m.setup_error_unexpected_response());
				return response.data;
			}
		}
	}));

	let createOpen = $state(false);
	let createForAgent = $state(false);
	let revoking = $state<APIKeyResource | null>(null);
	let revokingBusy = $state(false);
	let revokeError = $state<string | null>(null);

	const authOff = $derived(health.data?.authEnabled === false);

	function openCreate(forAgent: boolean) {
		createForAgent = forAgent;
		createOpen = true;
	}

	async function confirmRevoke() {
		if (!revoking || revokingBusy) return;
		revokingBusy = true;
		revokeError = null;
		try {
			const { id, label: name } = revoking;
			await revokeApiKey(id);
			const focusNext = rowFocus.leaving(rows.findIndex((row) => row.id === id));
			await loadKeys();
			focusNext(revoking !== null);
			revoking = null;
			toast.success(m.settings_revoked_toast({ name }));
		} catch (error) {
			revokeError = message(error);
		} finally {
			revokingBusy = false;
		}
	}

	async function signOut() {
		try {
			await logout();
		} finally {
			window.location.assign('/login');
		}
	}

	/**
	 * The hover text for a key row: the facts the row shows, unstyled and
	 * untruncated. Assembled from the row's own messages rather than a second
	 * English template, so the tooltip and the line it stands in for agree in
	 * every locale. The revoked badge carries no separator of its own — in the
	 * row it sits in a chip — so the tooltip puts one back.
	 */
	function keyTitle(key: APIKeyResource): string {
		const parts = [key.prefix, m.settings_key_created({ at: key.createdAt })];
		if (key.lastUsedAt) parts.push(m.settings_key_last_used({ at: key.lastUsedAt }));
		if (key.revokedAt) parts.push(`· ${m.settings_key_revoked()}`);
		return parts.join(' ');
	}
</script>

<svelte:head>
	<title>{m.settings_page_title()}</title>
</svelte:head>

<section class="mx-auto w-full max-w-(--kf-page-max)">
	<PageHeader title={m.nav_settings()}>
		{#snippet description()}
			<p class="text-xs text-muted-foreground">{m.settings_intro()}</p>
		{/snippet}
	</PageHeader>

	<div class="mt-4 grid grid-cols-[minmax(0,1fr)] gap-4">
		<section aria-label={m.settings_account()} class="rounded-xl border border-border bg-card p-4">
			<h2 class="text-sm font-semibold">{m.settings_account()}</h2>
			{#if authOff}
				<p class="mt-1 text-xs leading-5 text-muted-foreground">
					{m.settings_account_auth_off()}
				</p>
				{#if setup.data?.state === 'open'}
					<Button href="/setup" variant="outline" class="mt-3">
						<UserRoundPlus aria-hidden="true" />
						{m.setup_invite_action()}
					</Button>
				{/if}
			{:else if identity.isPending}
				<p class="mt-1 text-xs text-muted-foreground">{m.settings_account_loading()}</p>
			{:else if identity.isError}
				<p class="mt-1 text-xs leading-5 text-muted-foreground">{m.settings_account_unavailable()}</p>
			{:else if identity.data}
				<dl class="mt-2 grid gap-1 text-xs">
					{#if identity.data.email}
						<div class="flex gap-2"><dt class="w-20 shrink-0 text-muted-foreground">{m.settings_email()}</dt><dd class="min-w-0 truncate">{identity.data.email}</dd></div>
					{/if}
					<div class="flex gap-2"><dt class="w-20 shrink-0 text-muted-foreground">{m.settings_tenant()}</dt><dd class="min-w-0 truncate font-mono text-2xs">{identity.data.tenantId}</dd></div>
					<div class="flex gap-2"><dt class="w-20 shrink-0 text-muted-foreground">{m.common_signed_in()}</dt><dd>{identity.data.kind === 'api_key' ? m.settings_signed_in_key() : m.settings_signed_in_password()}</dd></div>
				</dl>
				<Button variant="outline" class="mt-3" onclick={() => void signOut()}>
					<LogOut aria-hidden="true" />
					{m.common_sign_out()}
				</Button>
			{/if}
		</section>

		<section aria-label={m.common_language()} class="rounded-xl border border-border bg-card p-4">
			<h2 class="text-sm font-semibold">{m.common_language()}</h2>
			<p class="mt-1 mb-3 text-xs leading-5 text-muted-foreground">{m.settings_language_body()}</p>
			<LocaleSwitcher plain />
		</section>

		<section aria-label={m.settings_api_keys()} class="rounded-xl border border-border bg-card p-4">
			<div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
				<div>
					<h2 class="text-sm font-semibold">{m.settings_api_keys()}</h2>
					<p class="mt-1 text-xs leading-5 text-muted-foreground">{m.settings_api_keys_description()}</p>
					{#if authOff}
						<p role="note" class="mt-1 text-xs leading-5 text-muted-foreground">{m.settings_keys_auth_off()}</p>
					{/if}
				</div>
				<div class="flex flex-wrap gap-2 sm:shrink-0">
					{#if health.data?.answersAgents}
						<Button variant="outline" onclick={() => openCreate(true)}>
							<Bot aria-hidden="true" />
							{m.settings_agent_connect()}
						</Button>
					{/if}
					<Button onclick={() => openCreate(false)}>
						<KeyRound aria-hidden="true" />
						{m.settings_new_key()}
					</Button>
				</div>
				<Dialog.Root bind:open={createOpen}>
					<Dialog.Content size={createForAgent ? 'md' : 'sm'} aria-describedby="new-api-key-description">
						<NewApiKey forAgent={createForAgent} appSignIn={health.data?.appSignIn} onmade={loadKeys} onclose={() => (createOpen = false)} />
					</Dialog.Content>
				</Dialog.Root>
			</div>
			<div class="mt-4">
				<ListStates
					label={m.settings_api_keys()}
					loading={loading}
					failed={listFailure !== null}
					error={listFailure}
					count={rows.length}
					rows={2}
					rowClass="h-(--kf-row-h-2line)"
					onRetry={() => void loadKeys()}
					emptyIcon={KeyRound}
					emptyTitle={m.settings_keys_empty_title()}
					emptyBody={authOff ? m.settings_keys_auth_off_empty_body() : m.settings_keys_empty_body()}
				>
					<ul bind:this={rowFocus.list} aria-label={m.settings_api_keys()} class="divide-y divide-border overflow-hidden rounded-lg border border-border">
						{#each rows as key (key.id)}
							<li class="flex min-h-(--kf-row-h-2line) items-center gap-3 px-3 py-1">
								<div class="min-w-0 flex-1">
									<p class="truncate text-sm font-medium">{key.label}</p>
									<p class="truncate text-xs text-muted-foreground" title={keyTitle(key)}>
										<span class="font-mono">{key.prefix}</span>
										{m.settings_key_created({ at: whenInline(key.createdAt) })}
										{#if key.lastUsedAt}{m.settings_key_last_used({ at: whenInline(key.lastUsedAt) })}{/if}
										{#if key.revokedAt}<span class="ml-1 rounded border border-border bg-muted px-1 py-0 text-2xs">{m.settings_key_revoked()}</span>{/if}
									</p>
									<p class="text-xs text-muted-foreground">{describeKey(key)}</p>
								</div>
								{#if !key.revokedAt}
									<RowActions
										label={m.common_actions_for({ name: key.label })}
										actions={[{ label: m.settings_revoke(), destructive: true, onSelect: () => { revokeError = null; revoking = key; } }]}
									/>
								{/if}
							</li>
						{/each}
					</ul>
				</ListStates>
			</div>
		</section>

		{#if health.data}
			<ConnectedAppsSection signIn={health.data.appSignIn} />
		{/if}

		<VariablesSection />

		<!-- Node packs, embedding and tenants have no form here on purpose
		     (FEAT-a3dwj2): they are instance configuration, read at startup or
		     held by the operator API, and the API offers a tenant no way to
		     read or change them. The section says where they live. -->
		<section aria-label={m.settings_instance()} class="rounded-xl border border-border bg-card p-4">
			<h2 class="text-sm font-semibold">{m.settings_instance()}</h2>
			<p class="mt-1 max-w-xl text-xs leading-5 text-muted-foreground">{m.settings_instance_body()}</p>
			<ul class="mt-2 flex flex-wrap gap-x-4 gap-y-1 text-xs">
				{#each instanceConfigLinks as link (link.key)}
					<li>
						<a class="inline-flex min-h-6 items-center gap-1 text-(--kf-accent-text) underline underline-offset-2" href={link.href} target="_blank" rel="noreferrer">
							{link.label()}
							<ExternalLink aria-hidden="true" class="size-3.5" />
							<span class="sr-only">{m.nav_help_opens_new_tab()}</span>
						</a>
					</li>
				{/each}
			</ul>
		</section>

		<section aria-label={m.settings_about()} class="rounded-xl border border-border bg-card p-4">
			<h2 class="text-sm font-semibold">{m.settings_about()}</h2>
			{#if health.isPending}
				<p class="mt-1 text-xs text-muted-foreground">{m.settings_about_loading()}</p>
			{:else if health.isError}
				<p class="mt-1 text-xs text-muted-foreground">{m.settings_about_unavailable()}</p>
			{:else if health.data}
				<dl class="mt-2 grid gap-1 text-xs">
					<div class="flex gap-2"><dt class="w-20 shrink-0 text-muted-foreground">{m.settings_status()}</dt><dd>{health.data.status}</dd></div>
					<div class="flex gap-2"><dt class="w-20 shrink-0 text-muted-foreground">{m.settings_version()}</dt><dd class="font-mono text-2xs">{health.data.version}</dd></div>
				</dl>
				<ServerUpdates />
			{/if}
		</section>
	</div>

	<Dialog.Root open={revoking !== null} onOpenChange={(open) => !open && (revoking = null)}>
		<Dialog.Content aria-describedby="revoke-key-description" onCloseAutoFocus={rowFocus.onCloseAutoFocus}>
			<Dialog.Header>
				<Dialog.Title>{m.settings_revoke_title({ label: revoking?.label ?? m.settings_key_noun() })}</Dialog.Title>
				<Dialog.Description id="revoke-key-description">
					{m.settings_revoke_description()}
				</Dialog.Description>
			</Dialog.Header>
			{#if revokeError}<p role="alert" class="text-sm text-destructive">{revokeError}</p>{/if}
			<Dialog.Footer>
				<Button type="button" variant="outline" onclick={() => (revoking = null)} disabled={revokingBusy}>{m.settings_cancel()}</Button>
				<Button type="button" variant="destructive" onclick={() => void confirmRevoke()} disabled={revokingBusy}>
					{revokingBusy ? m.settings_revoking() : m.settings_revoke()}
				</Button>
			</Dialog.Footer>
		</Dialog.Content>
	</Dialog.Root>
</section>
