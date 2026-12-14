<script lang="ts">
	import Paperclip from '@lucide/svelte/icons/paperclip';

	import type { ExecutionNodeRunResource } from '#lib/api/generated/models/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { binaryAttachments, errorDetail, errorTitle, executionDurationMs, formatBytes, formatDuration, formatTimestamp, prettyJSON } from '#lib/workflow-editor/execution.js';

	/**
	 * What one run of a node recorded: its error, input, output and
	 * attachments.
	 *
	 * The execution page's inspector and the editor's "Last run" section both
	 * show this (FEAT-ktasef), so a run reads the same wherever it is opened.
	 * `nodeKey` names the node the run belongs to: a payload the reader chose
	 * to expand stays expanded for that node only.
	 */
	let { run, nodeKey }: { run: ExecutionNodeRunResource | null; nodeKey: string } = $props();

	// Payloads never leave the server's binary store, so this lists what an
	// attachment *is* — name, type, size — and never tries to render one.
	const attachments = $derived(binaryAttachments(run?.output));

	/** Payloads over this size are hidden behind an explicit opt-in: dumping
	 * megabytes of JSON into <pre> blocks is what made realistic runs hang
	 * the tab. The count still shows, so nothing reads as missing. */
	const LARGE_PAYLOAD_CHARS = 200_000;

	function payloadSize(value: unknown): number {
		return prettyJSON(value).length;
	}

	/** The "(1,234 chars)" note that sits beside Input and Output. */
	function payloadChars(value: unknown): string {
		return ` (${m.executions_char_count({ count: payloadSize(value).toLocaleString() })})`;
	}

	let expandedPayloads = $state<Set<string>>(new Set());

	function expandPayload(key: string) {
		expandedPayloads = new Set(expandedPayloads).add(key);
	}
</script>

{#snippet payload(slot: 'in' | 'out', value: unknown)}
	{@const key = `${slot}:${nodeKey}`}
	<div>
		<h3 class="text-sm font-medium">{slot === 'in' ? m.executions_input() : m.executions_output()}{payloadChars(value)}</h3>
		{#if payloadSize(value) > LARGE_PAYLOAD_CHARS && !expandedPayloads.has(key)}
			<div class="mt-2 rounded-lg border border-border bg-muted/40 p-3">
				<p class="text-xs leading-5 text-muted-foreground">{m.executions_payload_too_large({ count: payloadSize(value).toLocaleString() })}</p>
				<Button class="mt-2" variant="outline" onclick={() => expandPayload(key)}>{m.executions_show_anyway()}</Button>
			</div>
		{:else}
			<pre data-run-payload={slot} class="mt-2 max-h-96 overflow-auto rounded-lg bg-muted p-3 font-mono text-[0.6875rem] leading-5 break-all whitespace-pre-wrap">{prettyJSON(value)}</pre>
		{/if}
	</div>
{/snippet}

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
	{@render payload('in', run.input)}
	{@render payload('out', run.output)}
	{#if attachments.length > 0}
		<div>
			<h3 class="text-sm font-medium">{m.executions_attachments()}</h3>
			<ul class="mt-2 space-y-2">
				{#each attachments as attachment (`${attachment.port}:${attachment.item}:${attachment.property}`)}
					<li class="flex items-start gap-2 rounded-lg border border-border px-3 py-2">
						<Paperclip class="mt-1 size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
						<div class="min-w-0">
							<p class="truncate text-xs font-medium">{attachment.reference.fileName || attachment.property}</p>
							<p class="mt-1 text-xs text-muted-foreground">
								{attachment.reference.mediaType || m.executions_unknown_media_type()} · {formatBytes(attachment.reference.size)} · {m.executions_attachment_item({ index: attachment.item + 1 })}
							</p>
						</div>
					</li>
				{/each}
			</ul>
			<p class="mt-2 text-xs text-muted-foreground">{m.executions_contents_server_held()}</p>
		</div>
	{/if}
	<p class="text-xs text-muted-foreground">
		{formatTimestamp(run.startedAt)} · {formatDuration(executionDurationMs(run))}
	</p>
{/if}
