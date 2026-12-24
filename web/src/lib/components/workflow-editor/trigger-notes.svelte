<script lang="ts">
	import PlugZap from '@lucide/svelte/icons/plug-zap';
	import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
	import X from '@lucide/svelte/icons/x';

	import * as m from '#lib/paraglide/messages.js';
	import type { TriggerNote } from '#lib/workflow-editor/trigger-status.svelte.js';

	let {
		notes,
		canShow,
		onShow,
		onDismiss
	}: {
		notes: TriggerNote[];
		/** Whether the canvas has the trigger, which an edit may have removed. */
		canShow: (nodeID: string) => boolean;
		onShow: (nodeID: string) => void;
		onDismiss: (key: string) => void;
	} = $props();
</script>

<!-- Always mounted, or a screen reader says nothing of a line that appears. Each
     problem is said once: not again with its next try, nor because another went. -->
<p class="sr-only" aria-live="polite" aria-relevant="additions">
	{#each notes as note (note.key)}
		<span>{note.tone === 'failing' ? m.trigger_failing({ name: note.name }) : m.trigger_partly({ name: note.name })} {note.problem}</span>
	{/each}
</p>
{#if notes.length > 0}
	<ul class="max-h-32 shrink-0 overflow-y-auto" aria-label={m.trigger_notes_aria()} data-testid="trigger-notes">
		{#each notes as note (note.key)}
			<li
				data-trigger-note={note.tone}
				class="flex items-start gap-2 border-b px-3 py-1 text-xs {note.tone === 'failing' ? 'border-destructive/25 bg-destructive/5' : 'border-warning/30 bg-warning/10'}"
			>
				{#if note.tone === 'failing'}
					<PlugZap aria-hidden="true" class="mt-1 size-3.5 shrink-0 text-destructive" />
				{:else}
					<TriangleAlert aria-hidden="true" class="mt-1 size-3.5 shrink-0 text-warning" />
				{/if}
				<p class="min-w-0 flex-1 py-0 leading-5 wrap-anywhere">
					<span class="font-medium">{note.tone === 'failing' ? m.trigger_failing({ name: note.name }) : m.trigger_partly({ name: note.name })}</span>
					{note.text}
				</p>
				{#if canShow(note.nodeID)}
					<button
						type="button"
						class="h-6 shrink-0 rounded-md border border-border bg-background px-2 font-medium transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-1"
						aria-label={m.trigger_show_aria({ name: note.name })}
						onclick={() => onShow(note.nodeID)}>{m.trigger_show()}</button
					>
				{/if}
				<button
					type="button"
					class="grid size-6 shrink-0 place-items-center rounded-md text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-1"
					title={m.editor_dismiss()}
					aria-label={m.trigger_dismiss_aria({ name: note.name })}
					onclick={() => onDismiss(note.key)}
				>
					<X aria-hidden="true" class="size-3.5" />
				</button>
			</li>
		{/each}
	</ul>
{/if}
