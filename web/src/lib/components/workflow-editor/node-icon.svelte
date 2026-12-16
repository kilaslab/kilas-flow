<script lang="ts">
	import type { Definition } from '#lib/api/generated/models/index.js';
	import { nodeVisual } from '#lib/workflow-editor/node-visual.js';
	import NodeGlyph from './node-glyph.svelte';

	/**
	 * A node's icon at whatever size the surface needs. The canvas, the picker,
	 * and the inspector all render this, so a node looks the same everywhere it
	 * appears and the mapping lives in exactly one place.
	 */
	let {
		definition,
		size = 'md',
		muted = false,
		label
	}: {
		definition: Definition;
		size?: 'sm' | 'md' | 'lg';
		muted?: boolean;
		/** Give the icon an accessible name where it is the only cue for something. */
		label?: string;
	} = $props();

	const visual = $derived(nodeVisual(definition));
	const box = { sm: 'size-6 rounded-md', md: 'size-8 rounded-lg', lg: 'size-10 rounded-xl' };
	// The picture fills about 60% of its badge: enough for a logo's detail to
	// read in a picker row, with room for the badge's tint to frame it. A
	// lucide glyph stops at 20 px, the top of the icon scale (FEAT-38je8w).
	const glyph = { sm: 'size-4', md: 'size-5', lg: 'size-6' };
	const icon = { sm: 'size-4', md: 'size-5', lg: 'size-5' };
</script>

<span
	role={label ? 'img' : undefined}
	aria-label={label}
	aria-hidden={label ? undefined : 'true'}
	class="grid shrink-0 place-items-center border {box[size]}"
	style={`--node-accent: ${visual.accent}; border-color: color-mix(in oklch, var(--node-accent) 28%, transparent); background: color-mix(in oklch, var(--node-accent) ${muted ? 8 : 14}%, transparent)`}
>
	<NodeGlyph {visual} class={glyph[size]} iconClass={icon[size]} />
</span>
