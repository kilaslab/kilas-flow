<script lang="ts">
	import type { SVGAttributes } from 'svelte/elements';

	/**
	 * The Coding Agent's glyph: a robot between code brackets.
	 *
	 * lucide has no such icon, so this one is drawn here, on lucide's 24-unit
	 * grid with its round 2-unit stroke. The `lucide` class puts it under the
	 * stroke rules app.css sets for every icon.
	 */
	let { class: className, ...rest }: SVGAttributes<SVGSVGElement> = $props();
</script>

<svg
	xmlns="http://www.w3.org/2000/svg"
	width="24"
	height="24"
	viewBox="0 0 24 24"
	fill="none"
	stroke="currentColor"
	stroke-width="2"
	stroke-linecap="round"
	stroke-linejoin="round"
	{...rest}
	class={['lucide lucide-code-bot', className]}
>
	<path d="M4.5 7.5 1 12.5l3.5 5" />
	<path d="m19.5 7.5 3.5 5-3.5 5" />
	<path d="M12 7.5V4" />
	<rect x="7" y="7.5" width="10" height="10" rx="2.5" />
	<path d="M10.25 11.75v1.5" />
	<path d="M13.75 11.75v1.5" />
</svg>
