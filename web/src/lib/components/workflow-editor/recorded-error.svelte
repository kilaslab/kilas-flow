<script lang="ts">
	import * as m from '#lib/paraglide/messages.js';
	import { describeError, prettyJSON } from '#lib/workflow-editor/execution.js';

	/**
	 * A failure a run recorded: the sentence that says what went wrong, and the
	 * record as it was written (request, status, code) folded under it.
	 *
	 * The node's data view, the editor's open node and the execution page all
	 * draw it, so one failure reads the same in each.
	 */
	let {
		error,
		nameNode = false,
		recordClass = ''
	}: {
		error: unknown;
		/** Say which node failed, where the failure is not shown beside it. */
		nameNode?: boolean;
		recordClass?: string;
	} = $props();

	const described = $derived(describeError(error));
</script>

<p class="text-xs font-medium break-words whitespace-pre-line text-destructive" data-testid="recorded-error">
	{nameNode && described.node ? `${described.node}: ${described.sentence}` : described.sentence}
</p>
<details class="mt-2">
	<summary class="cursor-pointer text-xs text-muted-foreground underline-offset-4 hover:underline">{m.executions_technical_detail()}</summary>
	<pre class="mt-2 overflow-auto rounded-lg p-3 font-mono text-2xs leading-5 break-all whitespace-pre-wrap text-muted-foreground {recordClass}">{prettyJSON(error)}</pre>
</details>
