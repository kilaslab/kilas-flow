<script lang="ts">
	import Download from '@lucide/svelte/icons/download';
	import Eye from '@lucide/svelte/icons/eye';
	import { onDestroy, untrack } from 'svelte';
	import { toast } from 'svelte-sonner';

	import { message } from '#lib/api/http.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import {
		PREVIEW_TEXT_LIMIT,
		type Preview,
		downloadName,
		fetchExecutionBinary,
		loadPreview,
		previewKind,
		saveBlob
	} from '#lib/workflow-editor/binary-file.js';
	import { formatBytes } from '#lib/workflow-editor/execution.js';

	/**
	 * View and Download for one file a run recorded (FEAT-eqzpzq).
	 *
	 * "View" is offered only for the types the server lets show inline, and
	 * what it draws is decided again from the type the server answered with,
	 * so a file stored as HTML or SVG can be saved but never opened here.
	 * Bytes are fetched only when asked for, never to fill a list.
	 */
	let {
		executionId,
		binaryId,
		fileName,
		mediaType,
		property
	}: {
		executionId: string;
		binaryId: string;
		fileName?: string | null;
		mediaType?: string | null;
		/** The `binary` property the file sits under, its name when it has none. */
		property: string;
	} = $props();

	const name = $derived(downloadName(fileName, property));
	const viewable = $derived(previewKind(mediaType) !== null);

	let open = $state(false);
	let preview = $state.raw<Preview>({ state: 'loading' });
	let downloading = $state(false);
	// The fetch for the open dialog, aborted when the dialog closes, another
	// open starts, or the component goes; a fetch that lost its place never
	// writes into the preview.
	let pending: AbortController | null = null;
	// The image or PDF on show. Kept until the next open or the component
	// goes, so the dialog's closing animation still has something to draw.
	let objectURL: string | null = null;

	function stop() {
		pending?.abort();
		pending = null;
	}

	function release() {
		if (objectURL) URL.revokeObjectURL(objectURL);
		objectURL = null;
	}

	async function view() {
		stop();
		release();
		const mine = new AbortController();
		pending = mine;
		preview = { state: 'loading' };
		open = true;
		try {
			const blob = await fetchExecutionBinary(executionId, binaryId, false, mine.signal);
			if (mine.signal.aborted) return;
			const shown = await loadPreview(blob, (bytes) => (objectURL = URL.createObjectURL(bytes)));
			if (mine.signal.aborted) return;
			preview = shown;
		} catch (error) {
			if (!mine.signal.aborted) preview = { state: 'failed', detail: message(error) };
		} finally {
			if (pending === mine) pending = null;
		}
	}

	async function download() {
		if (downloading) return;
		downloading = true;
		try {
			saveBlob(await fetchExecutionBinary(executionId, binaryId, true), name);
		} catch (error) {
			toast.error(m.executions_binary_download_failed({ detail: message(error) }));
		} finally {
			downloading = false;
		}
	}

	// Closing stops a fetch still on its way.
	$effect(() => {
		if (!open) untrack(stop);
	});

	// The same row can be handed another file (a later run of the node): what
	// the dialog shows belongs to the file it was opened for, so it closes.
	$effect(() => {
		void binaryId;
		void executionId;
		untrack(() => {
			open = false;
		});
	});

	onDestroy(() => {
		stop();
		release();
	});
</script>

<div class="flex shrink-0 items-center gap-1" data-testid="binary-file-actions">
	{#if viewable}
		<Button size="xs" variant="ghost" onclick={view} aria-label={m.executions_binary_view_label({ name })} data-testid="binary-file-view">
			<Eye aria-hidden="true" />{m.executions_binary_view()}
		</Button>
	{/if}
	<Button
		size="xs"
		variant="ghost"
		onclick={download}
		disabled={downloading}
		aria-label={m.executions_binary_download_label({ name })}
		data-testid="binary-file-download"
	>
		<Download aria-hidden="true" />{m.executions_binary_download()}
	</Button>
</div>

<Dialog.Root bind:open>
	<Dialog.Content class="sm:max-w-3xl" data-testid="binary-file-dialog">
		<Dialog.Header>
			<Dialog.Title class="truncate pr-8">{name}</Dialog.Title>
			<Dialog.Description>{mediaType || m.executions_unknown_media_type()}</Dialog.Description>
		</Dialog.Header>
		<div class="min-w-0" data-testid="binary-file-preview" data-state={preview.state}>
			{#if preview.state === 'loading'}
				<p class="text-sm text-muted-foreground" role="status">{m.executions_binary_loading()}</p>
			{:else if preview.state === 'failed'}
				<p class="text-sm text-destructive" role="alert">{m.executions_binary_failed({ detail: preview.detail })}</p>
			{:else if preview.state === 'none'}
				<p class="text-sm text-muted-foreground">{m.executions_binary_no_preview()}</p>
			{:else if preview.state === 'media' && preview.kind === 'image'}
				<img src={preview.url} alt={name} class="mx-auto max-h-[70dvh] max-w-full rounded-lg object-contain" />
			{:else if preview.state === 'media'}
				<iframe src={preview.url} title={name} class="h-[70dvh] w-full rounded-lg border border-border"></iframe>
			{:else}
				{#if preview.truncated}
					<p class="mb-2 text-xs text-muted-foreground" data-testid="binary-file-truncated">
						{m.executions_binary_truncated({ size: formatBytes(PREVIEW_TEXT_LIMIT) })}
					</p>
				{/if}
				<pre
					class="max-h-[60dvh] overflow-auto rounded-lg bg-muted/50 p-3 font-mono text-[0.6875rem] leading-5 break-all whitespace-pre-wrap"
					data-testid="binary-file-text">{preview.text}</pre>
			{/if}
		</div>
		<Dialog.Footer>
			<Button variant="outline" onclick={download} disabled={downloading} data-testid="binary-file-dialog-download">
				<Download aria-hidden="true" />{m.executions_binary_download()}
			</Button>
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>
