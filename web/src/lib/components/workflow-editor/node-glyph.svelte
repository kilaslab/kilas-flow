<script lang="ts">
	import { nodeGlyphKind, type NodeVisual } from '#lib/workflow-editor/node-visual.js';

	/**
	 * The picture inside a node's tile or badge, at the size `class` gives it.
	 *
	 * One component for the canvas, the replay canvas, the picker and the
	 * inspector, so a node draws the same artwork everywhere. In order:
	 *
	 * 1. the service's own logo (brand-marks.ts);
	 * 2. artwork the node type serves from the icon route, ours in the node's
	 *    colour and a pack's as it is;
	 * 3. the node's lucide glyph, in its family or brand colour.
	 *
	 * nodeGlyphKind explains why the logo outranks served artwork.
	 *
	 * Nothing here is rendered through {@html}: a one-colour mark is a path we
	 * ship, bound as an attribute, and every SVG document (a pack's artwork, a
	 * full-colour logo) goes through <img>, which gives it the browser's image
	 * sandbox. The editor is embedded in customer pages, so that matters.
	 *
	 * `class` sizes a logo or served artwork; `iconClass` sizes the lucide
	 * glyph, which keeps to the icon scale (14, 16 or 20 px, FEAT-38je8w) and
	 * so may be smaller than the logo drawn in the same place.
	 */
	let {
		visual,
		class: className = 'size-4',
		iconClass = className
	}: { visual: NodeVisual; class?: string; iconClass?: string } = $props();
	const kind = $derived(nodeGlyphKind(visual));
</script>

{#if kind === 'brand-mono' && visual.brand?.kind === 'mono'}
	<svg viewBox="0 0 24 24" class={className} data-brand-mark={visual.brand.name} aria-hidden="true" focusable="false">
		<path d={visual.brand.path} style:fill={visual.brand.color} fill-rule={visual.brand.fillRule} />
	</svg>
{:else if kind === 'brand-color' && visual.brand?.kind === 'color'}
	<img src={visual.brand.src} alt="" decoding="async" class={className} data-brand-mark={visual.brand.name} />
{:else if kind === 'artwork' && visual.iconURL}
	<img src={visual.iconURL} alt="" loading="lazy" decoding="async" class={className} />
{:else if kind === 'artwork-mono' && visual.iconURL}
	<span class="inline-block {className}" style="background-color: var(--node-accent); mask: url('{visual.iconURL}') center / contain no-repeat" data-node-artwork aria-hidden="true"></span>
{:else}
	<!-- Stroke comes from the global lucide rule in app.css (1.5 px, non-scaling). -->
	<visual.icon class={iconClass} style="color: var(--node-accent)" aria-hidden="true" />
{/if}
