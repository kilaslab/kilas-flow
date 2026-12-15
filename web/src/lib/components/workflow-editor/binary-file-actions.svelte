<script lang="ts">
	import Download from '@lucide/svelte/icons/download';
	import Eye from '@lucide/svelte/icons/eye';
	import { onDestroy } from 'svelte';
	import { toast } from 'svelte-sonner';

	import { ApiError } from '#lib/api/http.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import {
		PREVIEW_TEXT_LIMIT,
		type PreviewKind,
		downloadName,
		fetchExecutionBinary,
		previewKind,
		previewText,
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

	type Preview =
		| { state: 'loading' }
		| { state: 'failed'; detail: string }
		| { state: 'none' }
		| { state: 'media'; kind: 'image' | 'pdf'; url: string }
		| { state: 'text'; text: string; truncated: boolean };

	let open = $state(false);
	let preview = $state.raw<Preview>({ state: 'loading' });
	let downloading = $state(false);
	// Bumped on every open, so a slow fetch from an earlier open cannot
	// overwrite what a later one shows.
	let generation = 0;
	let objectURL: string | null = null;

	function release() {
		if (objectURL) URL.revokeObjectURL(objectURL);
		objectURL = null;
	}

	function reason(error: unknown): string {
		if (error instanceof ApiError) return error.message;
		return error instanceof Error ? error.message : String(error);
	}

	async function view() {
		const mine = ++generation;
		release();
		preview = { state: 'loading' };
		open = true;
		try {
			const blob = await fetchExecutionBinary(executionId, binaryId);
			if (mine !== generation) return;
			const kind: PreviewKind | null = previewKind(blob.type);
			if (kind === 'image' || kind === 'pdf') {
				objectURL = URL.createObjectURL(blob);
				preview = { state: 'media', kind, url: objectURL };
			} else if (kind === 'text' || kind === 'json') {
				const shown = await previewText(blob, kind);
				if (mine !== generation) return;
				preview = { state: 'text', ...shown };
			} else {
				preview = { state: 'none' };
			}
		} catch (error) {
			if (mine === generation) preview = { state: 'failed', detail: reason(error) };
		}
	}

	async function download() {
		if (downloading) return;
		downloading = true;
		try {
			saveBlob(await fetchExecutionBinary(executionId, binaryId, true), name);
		} catch (error) {
			toast.error(m.executions_binary_download_failed({ detail: reason(error) }));
		} finally {
			downloading = false;
		}
	}

	$effect(() => {
		if (open) return;
		// Closing drops the bytes and stops any fetch still on its way.
		generation += 1;
		release();
	});

	onDestroy(release);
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
