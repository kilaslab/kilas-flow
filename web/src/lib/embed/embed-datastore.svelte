<script lang="ts">
	import DatastoreGrid from '#lib/datastore/datastore-grid.svelte';
	import { isRefreshCommand, refreshReply, type CommandReply } from './commands';
	import EmbedBrandBar from './embed-brand-bar.svelte';
	import { linkToHost, notifyHost } from './host-link.svelte';
	import { SCOPE_DATASTORE_WRITE, scopeAllows, type EmbedSession } from './session.svelte';

	/**
	 * One data table, embedded (FEAT-9ep5pw), mounted by the host SDK's
	 * mountDatastore at /embed/datastores/{id}.
	 *
	 * It is the dashboard's own grid with the column editor off — no embed
	 * session may change a table's schema — and, without datastore:write,
	 * every row write off too. The brand bar, theme and accent come from the
	 * shell, exactly as the editor's do. Row changes the server accepted go to
	 * the host as `rows-changed`, failures as `error`, and the host's
	 * `refresh` command rereads the table in place.
	 */
	let { session }: { session: EmbedSession } = $props();

	const canWrite = $derived(scopeAllows(session, SCOPE_DATASTORE_WRITE));
	let grid = $state<ReturnType<typeof DatastoreGrid> | null>(null);

	async function refresh(requestId: string): Promise<CommandReply> {
		if (!grid) return { requestId, ok: false, code: 'not-ready', message: 'The grid has not opened its table yet.' };
		return refreshReply(requestId, await grid.refresh());
	}

	linkToHost(
		() => session,
		'datastore',
		(command) => (isRefreshCommand(command) ? refresh(command.requestId) : null),
		() => grid?.retryFailed()
	);
</script>

<EmbedBrandBar branding={session.branding} readOnly={!canWrite} />
<div class="min-h-0 flex-1 overflow-auto p-3" data-embed-datastore>
	<DatastoreGrid
		bind:this={grid}
		datastoreId={session.datastoreId ?? ''}
		canWriteRows={canWrite}
		canManageColumns={false}
		canCreateApi={false}
		onRowsChanged={(change, count) => notifyHost(session, 'rows-changed', { change, count })}
		onFailure={(code, message) => notifyHost(session, 'error', { code, message })}
	/>
</div>
