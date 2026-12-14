<script lang="ts">
	import Pin from '@lucide/svelte/icons/pin';

	import * as m from '#lib/paraglide/messages.js';
	import { runState, runStateIcon, runStateLabel, type NodeRunView } from '#lib/workflow-editor/execution.js';

	/**
	 * The badges of the run-state language (FEAT-4bvcrb), for the editor node
	 * and the replay node alike.
	 *
	 * The tile's border and ring come from the `data-run-state` rules in
	 * app.css, keyed on the attribute the node's wrapper carries; this draws
	 * what a border cannot say. Each badge has a silhouette of its own — a pill
	 * for success, a triangle for a warning, a square for an error, a disc for
	 * running and waiting, and the pin in the opposite corner — so the states
	 * stay apart without colour. The state is exposed as an image with a name:
	 * the tile's own accessible name belongs to Svelte Flow, and a badge that
	 * is only a `title` reaches nobody who cannot hover.
	 */
	let { view = null, pinned = false, stale = false }: { view?: NodeRunView | null; pinned?: boolean; stale?: boolean } = $props();

	const visual = $derived(runState(view));
	const Icon = $derived(runStateIcon(visual));
	// A badge from before an edit says so in its name, not only in its fade.
	const label = $derived(view ? (stale ? `${runStateLabel(view)}, ${m.canvas_run_stale()}` : runStateLabel(view)) : '');
	// Only the success pill has room for a count; a warning says its reason
	// in its name, and an empty output is said by the triangle, not by a zero.
	const count = $derived(view && visual === 'success' && view.items !== undefined ? view.items : null);
</script>

{#if view && Icon}
	<span class="kf-run-badge" data-run-badge={visual} role="img" aria-label={label} title={label}>
		<Icon class="kf-run-badge-icon" aria-hidden="true" strokeWidth={3} />
		{#if count !== null}<span class="kf-run-badge-count">{count}</span>{/if}
	</span>
{/if}

{#if pinned}
	<!-- The document pins this node's output, so a manual run feeds the pinned items
	     instead of executing it. One marker is the whole cue; the P key toggles it. -->
	<span class="kf-run-badge" data-run-badge="pin" role="img" aria-label={m.canvas_node_pinned()} title={m.canvas_node_pinned_title()}>
		<Pin class="kf-run-badge-icon" aria-hidden="true" strokeWidth={3} />
	</span>
{/if}
