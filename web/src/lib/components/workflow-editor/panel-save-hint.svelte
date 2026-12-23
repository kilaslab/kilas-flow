<script lang="ts">
	import Save from '@lucide/svelte/icons/save';
	import { onMount, tick } from 'svelte';

	import * as m from '#lib/paraglide/messages.js';
	import { ariaKeyShortcuts, shortcutKeys, withShortcut } from '#lib/workflow-editor/shortcuts.js';

	/**
	 * The foot of a step's panel while the draft has unsaved changes. What is
	 * typed in the panel is on the canvas at once and nowhere else, and Save was
	 * only in the toolbar, which the node view covers.
	 */
	let { saving, mac, onSave }: { saving: boolean; mac: boolean; onSave: () => Promise<void> } = $props();

	let foot: HTMLElement;
	// It comes in with the first letter typed and takes a row from the panel: a
	// box that was the last one in view must not go under it.
	onMount(() => {
		const active = document.activeElement;
		if (active instanceof HTMLElement && foot.parentElement?.contains(active)) active.scrollIntoView({ block: 'nearest' });
	});

	/** Saved, the row is gone with the button that had the focus: it goes to the panel. */
	async function save() {
		const panel = foot.closest<HTMLElement>('[tabindex="-1"]');
		await onSave();
		await tick();
		if (!foot?.isConnected && (document.activeElement === null || document.activeElement === document.body)) panel?.focus({ preventScroll: true });
	}
</script>

<div bind:this={foot} data-testid="panel-save-hint" class="flex shrink-0 items-center gap-2 border-t border-border bg-card px-3 py-1 text-xs text-muted-foreground">
	<span aria-hidden="true" class="size-1.5 shrink-0 rounded-full bg-warning"></span>
	<span class="min-w-0 flex-1 truncate">{m.editor_state_unsaved()}</span>
	<button
		type="button"
		class="inline-flex h-6 shrink-0 items-center gap-1 rounded-md border border-border px-2 font-medium text-foreground transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-1 disabled:opacity-50"
		disabled={saving}
		title={withShortcut(m.common_save(), 'save', mac)}
		aria-label={saving ? undefined : m.editor_shortcut_save()}
		aria-keyshortcuts={ariaKeyShortcuts('save', mac)}
		onclick={() => void save()}
	>
		<Save aria-hidden="true" class="size-3.5" />{saving ? m.editor_saving() : m.common_save()}
		{#if !saving}<kbd class="hidden font-sans text-2xs font-normal text-muted-foreground sm:inline">{shortcutKeys('save', mac)}</kbd>{/if}
	</button>
</div>
