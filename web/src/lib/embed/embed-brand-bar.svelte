<script lang="ts">
	import * as m from '$lib/paraglide/messages.js';
	import type { EmbedBranding } from './session.svelte';

	/**
	 * The host's name and logo across the top of an embedded surface, shown
	 * only when the session's branding carries one of them. The editor, the
	 * run list and the trace all draw it, so a host's frame reads as one
	 * product whichever surface it opened.
	 */
	let { branding, readOnly = false }: { branding: EmbedBranding; readOnly?: boolean } = $props();
</script>

{#if branding.name || branding.logoUrl}
	<div class="flex h-10 shrink-0 items-center gap-2 border-b border-border px-2">
		{#if branding.logoUrl}
			<img src={branding.logoUrl} alt="" class="h-5 w-auto" />
		{/if}
		{#if branding.name}
			<span class="truncate text-[0.8125rem] font-semibold tracking-tight">{branding.name}</span>
		{/if}
		{#if readOnly}
			<span class="ml-auto rounded-full border border-border bg-muted px-2 py-0 text-xs text-muted-foreground">{m.editor_state_read_only()}</span>
		{/if}
	</div>
{/if}
