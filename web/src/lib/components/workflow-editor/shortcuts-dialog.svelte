<script lang="ts">
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { singleKeys } from '#lib/workflow-editor/single-keys.svelte.js';
	import { SHORTCUT_REFERENCE, formatKeys } from '#lib/workflow-editor/shortcuts.js';

	/**
	 * Every key the canvas knows, from the keymap itself, so a shortcut cannot
	 * exist in the handler and be missing from the list a user reads.
	 *
	 * The app's own dialog: Escape closes it, focus moves into it and goes back
	 * to where it was.
	 */
	let { open = $bindable(false), mac }: { open?: boolean; mac: boolean } = $props();
</script>

<Dialog.Root bind:open>
	<Dialog.Content size="md" aria-describedby={undefined} data-testid="shortcuts-dialog">
		<Dialog.Header>
			<Dialog.Title>{m.editor_keyboard_shortcuts()}</Dialog.Title>
		</Dialog.Header>
		<!-- Read down, then across: the order of the reference is kept. -->
		<dl class="gap-x-8 text-xs sm:columns-2">
			{#each SHORTCUT_REFERENCE as shortcut (shortcut.action)}
				<div class="flex break-inside-avoid items-center justify-between gap-4 py-1">
					<dt class="min-w-0">{shortcut.label()}</dt>
					<dd class="flex shrink-0 items-center gap-1 text-muted-foreground">
						{#each formatKeys(shortcut.keys, mac).split(' / ') as keys, index (keys)}
							{#if index > 0}<span aria-hidden="true">/</span>{/if}
							<kbd class="rounded-(--kf-radius-xs) border border-border bg-muted px-1 font-sans text-2xs">{keys}</kbd>
						{/each}
					</dd>
				</div>
			{/each}
		</dl>
		<div class="flex items-center justify-between gap-4 border-t border-border pt-3 text-xs">
			<div class="min-w-0">
				<p id="single-keys-label" class="font-medium">{m.editor_single_keys()}</p>
				<p id="single-keys-help" class="mt-1 text-muted-foreground">{m.editor_single_keys_help()}</p>
			</div>
			<Switch checked={singleKeys.on} aria-labelledby="single-keys-label" aria-describedby="single-keys-help" onCheckedChange={(checked) => singleKeys.set(checked)} />
		</div>
	</Dialog.Content>
</Dialog.Root>
