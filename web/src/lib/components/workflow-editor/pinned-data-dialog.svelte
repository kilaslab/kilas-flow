<script lang="ts">
	import { untrack } from 'svelte';

	import type { Item } from '#lib/api/generated/models/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { formatPinnedData, parsePinnedData, pinnedDataLimitLabel } from '#lib/workflow-editor/pinned-data.js';

	import CodeEditor from './code-editor.svelte';

	/**
	 * The pinned data of one node, as JSON (FEAT-70j6dn).
	 *
	 * Saving hands the items to the editor, which writes them into the draft's
	 * `pinData`; nothing reaches the server until the workflow is saved or run,
	 * the same as any other edit on the canvas. Text that is not a list of
	 * items is refused here, with the reason, and the pin is left as it was.
	 */
	let {
		open = $bindable(false),
		name,
		items,
		pinned,
		note = null,
		onSave,
		onUnpin
	}: {
		open: boolean;
		/** The node the pin belongs to. */
		name: string;
		/** What the editor opens on: the node's pin, or its last output. */
		items: Item[];
		/** The node has a pin now, so it can be removed from here. */
		pinned: boolean;
		/** Why the editor opened without the node's output, when it did. */
		note?: string | null;
		onSave: (items: Item[]) => void;
		onUnpin: () => void;
	} = $props();

	let text = $state('');
	let problem = $state<string | null>(null);

	$effect(() => {
		if (!open) return;
		untrack(() => {
			text = formatPinnedData(items);
			problem = null;
		});
	});

	function save(event: SubmitEvent) {
		event.preventDefault();
		const result = parsePinnedData(text);
		if (result.error !== undefined) {
			problem = result.error;
			return;
		}
		onSave(result.items);
	}
</script>

<Dialog.Root bind:open>
	<Dialog.Content class="sm:max-w-2xl" aria-describedby="pinned-data-description" data-testid="pinned-data-dialog">
		<Dialog.Header>
			<Dialog.Title>{m.editor_pinned_title({ name })}</Dialog.Title>
			<Dialog.Description id="pinned-data-description">{m.editor_pinned_description()}</Dialog.Description>
		</Dialog.Header>
		<form class="grid min-w-0 gap-3" onsubmit={save}>
			{#if note}<p class="text-sm text-muted-foreground" data-testid="pinned-data-note">{note}</p>{/if}
			<div class="grid min-w-0 gap-2">
				<label for="pinned-data-json" class="text-sm font-medium">{m.editor_pinned_label()}</label>
				{#key name}
					<CodeEditor
						id="pinned-data-json"
						value={text}
						language="json"
						label={m.editor_pinned_label()}
						rows={14}
						onChange={(next) => {
							text = next;
							problem = null;
						}}
					/>
				{/key}
				<p class="text-xs text-muted-foreground">{m.editor_pinned_hint({ limit: pinnedDataLimitLabel() })}</p>
				{#if problem}<p role="alert" class="text-sm text-destructive" data-testid="pinned-data-error">{problem}</p>{/if}
			</div>
			<Dialog.Footer>
				{#if pinned}
					<Button type="button" variant="outline" class="sm:mr-auto" data-testid="pinned-data-unpin" onclick={onUnpin}>{m.editor_pinned_unpin()}</Button>
				{/if}
				<Button type="button" variant="outline" onclick={() => (open = false)}>{m.workflows_cancel()}</Button>
				<!-- An existing pin is being changed, not made: the label says which. -->
				<Button type="submit" data-testid="pinned-data-save">{pinned ? m.common_save() : m.editor_pinned_save()}</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
