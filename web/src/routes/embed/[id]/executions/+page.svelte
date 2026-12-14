<script lang="ts">
	import { page } from '$app/state';

	import * as m from '#lib/paraglide/messages.js';
	import EmbedExecutions from '#lib/embed/embed-executions.svelte';
	import EmbedShell from '#lib/embed/embed-shell.svelte';

	// The session workflow's run history (FEAT-t58m89), mounted by the host
	// SDK's mountExecutions. It is a frame of its own, with its own handshake:
	// the list, and the trace a row opens over it, never leave this route.
	const workflowID = $derived(page.params.id ?? '');
</script>

<EmbedShell
	workflowId={workflowID}
	title={(brand) => (brand ? m.embed_executions_page_title_branded({ brand }) : m.embed_executions_page_title())}
>
	{#snippet children(session)}
		<EmbedExecutions {session} />
	{/snippet}
</EmbedShell>
