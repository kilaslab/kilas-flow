<script lang="ts">
	import { page } from '$app/state';

	import * as m from '#lib/paraglide/messages.js';
	import EmbedDatastore from '#lib/embed/embed-datastore.svelte';
	import EmbedShell from '#lib/embed/embed-shell.svelte';

	// One data table as a grid (FEAT-9ep5pw), mounted by the host SDK's
	// mountDatastore. The shell accepts only a datastore session for exactly
	// the table this URL names: a workflow session, a workspace session or a
	// session for another table is refused before the grid mounts, and the
	// server's confinement refuses every request such a token would make.
	const datastoreID = $derived(page.params.id ?? '');
</script>

<EmbedShell
	datastoreId={datastoreID}
	title={(brand) => (brand ? m.embed_datastore_page_title_branded({ brand }) : m.embed_datastore_page_title())}
>
	{#snippet children(session)}
		<EmbedDatastore {session} />
	{/snippet}
</EmbedShell>
