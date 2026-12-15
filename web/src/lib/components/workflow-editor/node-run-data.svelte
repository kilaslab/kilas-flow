<script lang="ts">
	import Paperclip from '@lucide/svelte/icons/paperclip';

	import type { ExecutionNodeRunResource } from '#lib/api/generated/models/index.js';
	import BinaryFileActions from '#lib/components/workflow-editor/binary-file-actions.svelte';
	import RunDataPane from '#lib/components/workflow-editor/run-data-pane.svelte';
	import * as m from '#lib/paraglide/messages.js';
	import { PairedHover } from '#lib/workflow-editor/paired-hover.svelte.js';
	import { filesHeldBy } from '#lib/workflow-editor/binary-file.js';
	import { binaryAttachments, errorDetail, errorTitle, executionDurationMs, formatBytes, formatDuration, formatTimestamp, prettyJSON } from '#lib/workflow-editor/execution.js';

	/**
	 * What one run of a node recorded: its error, input, output and
	 * attachments.
	 *
	 * The execution page's inspector and the editor's "Last run" section both
	 * show this (FEAT-ktasef), so a run reads the same wherever it is opened.
 * Input and Output are drawn by RunDataPane: table, JSON or schema.
	 * `nodeKey` names the node the run belongs to: a payload the reader chose
	 * to expand stays expanded for that node only.
	 */
	let {
		run,
		nodeKey,
		executionId = null
	}: {
		run: ExecutionNodeRunResource | null;
		nodeKey: string;
		/** The execution the run belongs to. Without it files are listed but not fetched. */
		executionId?: string | null;
	} = $props();

	// The list says what an attachment *is* — name, type, size — and fetches
	// no bytes until View or Download asks for them.
	const attachments = $derived(binaryAttachments(run?.output));
	const fetchFrom = $derived(filesHeldBy(executionId, run?.status));

	// Hovering a table row on one side marks the same item on the other.
	const hover = new PairedHover();
	$effect(() => {
		void nodeKey;
		void run;
		hover.clear();
	});

</script>

{#if !run}
	<p class="text-sm leading-6 text-muted-foreground">{m.executions_node_unreached()}</p>
{:else}
	{#if run.error}
		<div>
			<h3 class="text-sm font-medium text-destructive">{m.executions_error()}</h3>
			<p class="mt-1 text-xs font-medium break-words text-destructive">{errorTitle(run.error)}</p>
			{#if errorDetail(run.error)}
				<p class="mt-1 text-xs leading-5 break-words text-muted-foreground">{errorDetail(run.error)}</p>
			{/if}
			<details class="mt-2">
				<summary class="cursor-pointer text-xs text-muted-foreground underline-offset-4 hover:underline">{m.executions_full_error_json()}</summary>
				<pre class="mt-2 overflow-x-auto rounded-lg bg-destructive/5 p-3 font-mono text-[0.6875rem] leading-5 break-all whitespace-pre-wrap text-destructive">{prettyJSON(run.error)}</pre>
			</details>
		</div>
	{/if}
	<RunDataPane value={run.input} slot="in" {nodeKey} pairedLineage={hover.partnerOf('in')} onHoverItem={hover.from('in')} />
	<RunDataPane value={run.output} slot="out" {nodeKey} pairedLineage={hover.partnerOf('out')} onHoverItem={hover.from('out')} />
	{#if attachments.length > 0}
		<div>
			<h3 class="text-sm font-medium">{m.executions_attachments()}</h3>
			<ul class="mt-2 space-y-2">
				{#each attachments as attachment (`${attachment.port}:${attachment.item}:${attachment.property}`)}
					<li class="flex items-start gap-2 rounded-lg border border-border px-3 py-2">
						<Paperclip class="mt-1 size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
						<div class="min-w-0 flex-1">
							<p class="truncate text-xs font-medium">{attachment.reference.fileName || attachment.property}</p>
							<p class="mt-1 text-xs text-muted-foreground">
								{attachment.reference.mediaType || m.executions_unknown_media_type()} · {formatBytes(attachment.reference.size)} · {m.executions_attachment_item({ index: attachment.item + 1 })}
							</p>
						</div>
						{#if fetchFrom}
							<BinaryFileActions
								executionId={fetchFrom}
								binaryId={attachment.reference.id}
								fileName={attachment.reference.fileName}
								mediaType={attachment.reference.mediaType}
								property={attachment.property}
							/>
						{/if}
					</li>
				{/each}
			</ul>
			{#if fetchFrom}<p class="mt-2 text-xs text-muted-foreground">{m.executions_contents_server_held()}</p>{/if}
		</div>
	{/if}
	<p class="text-xs text-muted-foreground">
		{formatTimestamp(run.startedAt)} · {formatDuration(executionDurationMs(run))}
	</p>
{/if}
