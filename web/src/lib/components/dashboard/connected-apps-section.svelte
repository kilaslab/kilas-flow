<script lang="ts">
	import { onMount } from 'svelte';
	import Blocks from '@lucide/svelte/icons/blocks';
	import { toast } from 'svelte-sonner';

	import { disconnectApp, listConnectedApps } from '#lib/api/generated/auth/auth.js';
	import type { ConnectedAppResource } from '#lib/api/generated/models/index.js';
	import { message } from '#lib/api/http.js';
	import ListStates from '#lib/components/dashboard/list-states.svelte';
	import RowActions from '#lib/components/dashboard/row-actions.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { RequestGuard } from '#lib/dashboard/request-guard.js';
	import { RowFocus } from '#lib/dashboard/row-focus.svelte.js';
	import { whenInline } from '#lib/dashboard/when.js';
	import * as m from '#lib/paraglide/messages.js';

	/**
	 * Settings → Connected apps: the apps somebody let in to /mcp from the
	 * connect-app page. Where apps can't sign in (mcp.oauth is off) it only shows
	 * when some are left from before.
	 */
	let { signIn }: { signIn: boolean } = $props();

	let rows = $state<ConnectedAppResource[]>([]);
	let loading = $state(true);
	let listFailure = $state<unknown>(null);
	const listGuard = new RequestGuard();
	const rowFocus = new RowFocus();

	let ending = $state<ConnectedAppResource | null>(null);
	let endingBusy = $state(false);
	let endError = $state<string | null>(null);

	const address = `${window.location.origin}/mcp`;

	const MAY: Record<string, () => string> = {
		'workflow:read': m.settings_apps_may_read,
		'workflow:write': m.settings_apps_may_write,
		'workflow:run': m.settings_apps_may_run,
		'workflow:activate': m.settings_apps_may_activate
	};

	async function load() {
		const token = listGuard.start();
		listFailure = null;
		loading = rows.length === 0;
		try {
			const response = await listConnectedApps();
			if (response.status !== 200) throw new Error(m.settings_apps_error_unexpected());
			if (!listGuard.holds(token)) return;
			rows = response.data.items ?? [];
		} catch (cause) {
			if (!listGuard.holds(token)) return;
			listFailure = cause;
		} finally {
			if (listGuard.holds(token)) loading = false;
		}
	}

	onMount(() => void load());

	function may(app: ConnectedAppResource): string {
		return (app.scopes ?? []).map((scope) => MAY[scope]?.() ?? scope).join(', ');
	}

	/** Who let it in and when it was last here, in the row and in its hover text. */
	function facts(app: ConnectedAppResource, when: (at: string) => string): string {
		const parts = [app.host, m.settings_apps_by({ email: app.email }), m.settings_key_created({ at: when(app.createdAt) })];
		if (app.lastUsedAt) parts.push(m.settings_key_last_used({ at: when(app.lastUsedAt) }));
		return parts.join(' ');
	}

	async function confirmEnd() {
		if (!ending || endingBusy) return;
		endingBusy = true;
		endError = null;
		try {
			const { id, name } = ending;
			const response = await disconnectApp(id);
			if (response.status !== 204) throw new Error(m.settings_apps_error_unexpected());
			const focusNext = rowFocus.leaving(rows.findIndex((row) => row.id === id));
			await load();
			focusNext(ending !== null);
			ending = null;
			toast.success(m.settings_apps_disconnected_toast({ name }));
		} catch (error) {
			endError = message(error);
		} finally {
			endingBusy = false;
		}
	}
</script>

{#if signIn || rows.length > 0}
	<section aria-label={m.settings_apps()} class="rounded-xl border border-border bg-card p-4">
		<h2 class="text-sm font-semibold">{m.settings_apps()}</h2>
		<p class="mt-1 text-xs leading-5 text-muted-foreground">
			{#if signIn}
				{m.settings_apps_description()} <code class="font-mono text-2xs wrap-anywhere text-foreground select-all">{address}</code>
			{:else}
				{m.settings_apps_off()}
			{/if}
		</p>

		<div class="mt-4">
			<ListStates
				label={m.settings_apps()}
				{loading}
				failed={listFailure !== null}
				error={listFailure}
				count={rows.length}
				rows={2}
				rowClass="h-(--kf-row-h-2line)"
				onRetry={() => void load()}
				emptyIcon={Blocks}
				emptyTitle={m.settings_apps_empty_title()}
				emptyBody={m.settings_apps_empty_body()}
			>
				<ul bind:this={rowFocus.list} aria-label={m.settings_apps()} class="divide-y divide-border overflow-hidden rounded-lg border border-border">
					{#each rows as app (app.id)}
						<li class="flex min-h-(--kf-row-h-2line) items-center gap-3 px-3 py-1">
							<div class="min-w-0 flex-1">
								<p class="truncate text-sm font-medium">{app.name}</p>
								<p class="truncate text-xs text-muted-foreground" title={facts(app, (at) => at)}>{facts(app, whenInline)}</p>
								<p class="truncate text-xs text-muted-foreground" title={may(app)}>{may(app)}</p>
							</div>
							<RowActions
								label={m.common_actions_for({ name: app.name })}
								actions={[{ label: m.settings_apps_disconnect(), destructive: true, onSelect: () => { endError = null; ending = app; } }]}
							/>
						</li>
					{/each}
				</ul>
			</ListStates>
		</div>

		<Dialog.Root open={ending !== null} onOpenChange={(open) => !open && (ending = null)}>
			<Dialog.Content aria-describedby="disconnect-app-description" onCloseAutoFocus={rowFocus.onCloseAutoFocus}>
				<Dialog.Header>
					<Dialog.Title>{m.settings_apps_disconnect_title({ name: ending?.name ?? '' })}</Dialog.Title>
					<Dialog.Description id="disconnect-app-description">{m.settings_apps_disconnect_description()}</Dialog.Description>
				</Dialog.Header>
				{#if endError}<p role="alert" class="text-sm text-destructive">{endError}</p>{/if}
				<Dialog.Footer>
					<Button type="button" variant="outline" onclick={() => (ending = null)} disabled={endingBusy}>{m.settings_cancel()}</Button>
					<Button type="button" variant="destructive" onclick={() => void confirmEnd()} disabled={endingBusy}>
						{endingBusy ? m.settings_apps_disconnecting() : m.settings_apps_disconnect()}
					</Button>
				</Dialog.Footer>
			</Dialog.Content>
		</Dialog.Root>
	</section>
{/if}
