<script lang="ts">
	import type { NodeVisual } from '#lib/workflow-editor/node-visual.js';

	/**
	 * The picture inside a node's tile or badge, at the size `class` gives it.
	 *
	 * One component for the canvas, the replay canvas, the picker and the
	 * inspector, so a node draws the same artwork everywhere. In order:
	 *
	 * 1. artwork a pack ships, from the icon route;
	 * 2. the service's own logo (brand-marks.ts);
	 * 3. the node's lucide glyph, in its family or brand colour.
	 *
	 * Nothing here is rendered through {@html}: a one-colour mark is a path we
	 * ship, bound as an attribute, and every SVG document (a pack's artwork, a
	 * full-colour logo) goes through <img>, which gives it the browser's image
	 * sandbox. The editor is embedded in customer pages, so that matters.
	 */
	let { visual, class: className = 'size-4' }: { visual: NodeVisual; class?: string } = $props();
</script>

{#if visual.iconURL}
	<img src={visual.iconURL} alt="" loading="lazy" decoding="async" class={className} />
{:else if visual.brand?.kind === 'mono'}
	<svg viewBox="0 0 24 24" class={className} data-brand-mark={visual.brand.name} aria-hidden="true" focusable="false">
		<path d={visual.brand.path} style:fill={visual.brand.color} fill-rule={visual.brand.fillRule} />
	</svg>
{:else if visual.brand?.kind === 'color'}
	<img src={visual.brand.src} alt="" decoding="async" class={className} data-brand-mark={visual.brand.name} />
{:else}
	<!-- 1.75 rather than lucide's 2: at the 24-32px the canvas draws a glyph,
	     the default stroke reads heavy and blurs its inner detail. -->
	<visual.icon class={className} style="color: var(--node-accent)" strokeWidth={1.75} aria-hidden="true" />
{/if}
