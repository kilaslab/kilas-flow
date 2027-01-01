<script lang="ts">
	import CircleArrowUp from '@lucide/svelte/icons/circle-arrow-up';
	import RefreshCw from '@lucide/svelte/icons/refresh-cw';
	import ShieldAlert from '@lucide/svelte/icons/shield-alert';
	import { useQueryClient } from '@tanstack/svelte-query';

	import { message } from '#lib/api/http.js';
	import type { UpdatesOutputBody } from '#lib/api/generated/models/index.js';
	import { checkUpdates, createGetUpdates, getGetUpdatesQueryKey } from '#lib/api/generated/system/system.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import { DOCS_URL } from '#lib/dashboard/help-links.js';
	import { faultsOf, updateState } from '#lib/dashboard/server-updates.js';
	import { whenInline } from '#lib/dashboard/when.js';
	import * as m from '#lib/paraglide/messages.js';

	/**
	 * Whether the server is out of date. In Settings it can look, since the server asks
	 * nobody by itself unless its operator turned that on. On the overview it is a
	 * notice, and only there when something is known that a person should act on.
	 *
	 * The server answers 403 to its customers, who can do nothing about its version;
	 * then there is nothing here.
	 */
	let { notice = false }: { notice?: boolean } = $props();

	const client = useQueryClient();
	const updates = createGetUpdates<UpdatesOutputBody | null>(() => ({
		query: {
			retry: false,
			staleTime: 5 * 60_000,
			select: (response) => (response.status === 200 ? response.data : null)
		}
	}));
	const known = $derived(updates.data ?? null);
	const now = $derived(known ? updateState(known) : 'unchecked');
	const pressing = $derived(now === 'faults' || now === 'newer');

	let looking = $state(false);
	let failure = $state<string | null>(null);

	async function look() {
		if (looking) return;
		looking = true;
		failure = null;
		try {
			const response = await checkUpdates();
			client.setQueryData(getGetUpdatesQueryKey(), response);
		} catch (error) {
			failure = message(error);
		} finally {
			looking = false;
		}
	}

	const link = 'text-(--kf-accent-text) underline underline-offset-2';
</script>

{#snippet found(body: UpdatesOutputBody)}
	{#if now === 'faults'}
		<p class="font-medium">{m.settings_updates_faults({ version: body.version })}</p>
		<ul class="mt-1 grid gap-1">
			{#each faultsOf(body) as fault (fault.id)}
				<li>
					<a class={link} href={fault.url} target="_blank" rel="noreferrer">{fault.summary}<span class="sr-only">{m.nav_help_opens_new_tab()}</span></a>
					<span class="text-muted-foreground">{fault.fixedIn ? m.settings_updates_fixed_in({ version: fault.fixedIn }) : m.settings_updates_not_fixed()}</span>
				</li>
			{/each}
		</ul>
	{:else if now === 'newer'}
		<p>{m.settings_updates_newer({ newest: body.newest ?? '', version: body.version })}</p>
	{:else if now === 'newest'}
		<p>{m.settings_updates_newest()}</p>
	{:else if now === 'not-a-release'}
		<p>{body.newest ? m.settings_updates_not_a_release({ newest: body.newest }) : m.settings_updates_no_release()}</p>
	{/if}
	{#if pressing}
		<p class="mt-1 flex flex-wrap gap-x-3 gap-y-1">
			<a class={link} href={body.changelog} target="_blank" rel="noreferrer">{m.settings_updates_changelog()}<span class="sr-only">{m.nav_help_opens_new_tab()}</span></a>
			<a class={link} href={`${DOCS_URL}/operate/upgrades/`} target="_blank" rel="noreferrer">{m.settings_updates_how()}<span class="sr-only">{m.nav_help_opens_new_tab()}</span></a>
		</p>
	{/if}
{/snippet}

{#if known && notice}
	{#if pressing}
		<aside aria-label={m.settings_updates_label()} class={['mt-4 flex items-start gap-2 rounded-lg border p-3 text-xs leading-5', now === 'faults' ? 'border-destructive/30 bg-destructive/5' : 'border-border bg-card']}>
			{#if now === 'faults'}
				<span class="flex h-5 items-center"><ShieldAlert aria-hidden="true" class="size-4 shrink-0 text-destructive" /></span>
			{:else}
				<span class="flex h-5 items-center"><CircleArrowUp aria-hidden="true" class="size-4 shrink-0 text-muted-foreground" /></span>
			{/if}
			<div class="min-w-0 flex-1">{@render found(known)}</div>
		</aside>
	{/if}
{:else if known}
	<div class="mt-3 grid gap-2 border-t border-border pt-3 text-xs leading-5">
		<div role="status">
			{#if now !== 'unchecked'}
				{@render found(known)}
				<p class="mt-1 text-muted-foreground">{m.settings_updates_checked({ at: whenInline(known.checkedAt ?? '') })}</p>
			{/if}
		</div>
		{#if failure}<p role="alert" class="text-destructive">{failure}</p>{/if}
		<p class="text-muted-foreground">{known.automatic ? m.settings_updates_automatic() : m.settings_updates_asks_nobody()}</p>
		<div>
			<Button variant="outline" disabled={looking} onclick={() => void look()}>
				<RefreshCw aria-hidden="true" class={looking ? 'animate-spin motion-reduce:animate-none' : ''} />
				{looking ? m.settings_updates_checking() : m.settings_updates_check()}
			</Button>
		</div>
	</div>
{/if}
