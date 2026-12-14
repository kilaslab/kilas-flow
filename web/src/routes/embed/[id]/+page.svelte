<script lang="ts">
	import { page } from '$app/state';

	import EmbedEditor from '#lib/embed/embed-editor.svelte';
	import EmbedExecutionTrace from '#lib/embed/embed-execution-trace.svelte';
	import EmbedShell from '#lib/embed/embed-shell.svelte';
	import { parseExecutionParam } from '#lib/embed/executions.js';

	const workflowID = $derived(page.params.id ?? '');
	// `?execution=<id>` asks for a read-only trace of one past run instead of
	// the editor (FEAT-t58m89). The same session opens either: a trace is a
	// read, and the server's ownership check is what keeps it to this
	// workflow's runs.
	const execution = $derived(parseExecutionParam(page.url.searchParams));
</script>

<EmbedShell workflowId={workflowID}>
	{#snippet children(session)}
		{#if execution.kind === 'none'}
			<EmbedEditor {session} />
		{:else}
			<EmbedExecutionTrace {session} executionId={execution.kind === 'id' ? execution.id : null} />
		{/if}
	{/snippet}
</EmbedShell>
