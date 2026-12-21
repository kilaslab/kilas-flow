<script lang="ts">
	import X from '@lucide/svelte/icons/x';

	import * as m from '#lib/paraglide/messages.js';
	import type { CanvasValidationIssue } from '#lib/workflow-editor/validation.js';

	/**
	 * The toast for a run the server refused (FEAT-ktasef): what blocked it,
	 * each line naming its node and the reason, and each one a way to that
	 * node. The list under the toolbar says the same and stays; this is the
	 * answer that appears where the user is looking when Execute does nothing.
	 */
	let {
		issues,
		onFocus,
		onDismiss
	}: {
		issues: CanvasValidationIssue[];
		onFocus: (issue: CanvasValidationIssue) => void;
		onDismiss: () => void;
	} = $props();

	// A toast is a glance: the first few, and a count of the rest, which the
	// list under the toolbar carries in full.
	const SHOWN = 3;
	const shown = $derived(issues.slice(0, SHOWN));
	const hidden = $derived(issues.length - shown.length);
</script>

<div data-testid="run-issues-toast" class="w-(--width) rounded-(--kf-radius-md) border border-border bg-popover p-3 text-popover-foreground shadow-(--kf-shadow-2)">
	<div class="flex items-center gap-2">
		<p class="min-w-0 flex-1 text-xs font-semibold">{m.editor_chat_blocked()}</p>
		<button type="button" class="grid size-6 shrink-0 place-items-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground" aria-label={m.editor_dismiss()} onclick={onDismiss}>
			<X aria-hidden="true" class="size-3.5" />
		</button>
	</div>
	<ul class="mt-1 space-y-1">
		{#each shown as issue, index (index)}
			<li class="text-xs leading-5">
				{#if issue.nodeID}
					<button type="button" class="rounded text-left text-(--kf-accent-text) underline underline-offset-2" onclick={() => onFocus(issue)}>{issue.message}</button>
				{:else}
					<span>{issue.message}</span>
				{/if}
			</li>
		{/each}
	</ul>
	{#if hidden > 0}
		<p class="mt-1 text-xs text-muted-foreground">{m.editor_run_blocked_more({ count: hidden })}</p>
	{/if}
</div>
