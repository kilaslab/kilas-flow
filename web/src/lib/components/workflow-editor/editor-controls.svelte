<script lang="ts">
	import { tick } from 'svelte';

	import { ControlButton, Controls, useStore, useSvelteFlow } from '@xyflow/svelte';
	import Maximize from '@lucide/svelte/icons/maximize';
	import Minus from '@lucide/svelte/icons/minus';
	import Plus from '@lucide/svelte/icons/plus';
	import WandSparkles from '@lucide/svelte/icons/wand-sparkles';

	import * as m from '#lib/paraglide/messages.js';
	import { fitPadding } from '#lib/workflow-editor/canvas-chrome.js';
	import { canvasDuration } from '#lib/workflow-editor/motion.js';
	import { ariaKeyShortcuts, isMacPlatform, withShortcut } from '#lib/workflow-editor/shortcuts.js';

	/**
	 * Canvas chrome that lives *inside* SvelteFlow so tidy can fit the view
	 * afterwards. Parent owns the document mutation; this only triggers it and
	 * re-frames the viewport, like the magic-wand control in n8n.
	 *
	 * The zoom and fit buttons are drawn here rather than by the library's
	 * Controls so each one can name its own key in its tooltip and in
	 * `aria-keyshortcuts`; the library gives every button the same extra
	 * props. They move the viewport the way the keys do, over the same
	 * --kf-dur-canvas (motion.ts).
	 */
	let {
		locked = false,
		narrow = false,
		onTidy
	}: {
		locked?: boolean;
		narrow?: boolean;
		onTidy: () => void;
	} = $props();

	const flow = useSvelteFlow();
	const store = useStore();
	const mac = isMacPlatform(globalThis.navigator);
	const atMax = $derived(store.viewport.zoom >= store.maxZoom);
	const atMin = $derived(store.viewport.zoom <= store.minZoom);

	async function tidyUp() {
		if (locked) return;
		onTidy();
		await tick();
		await flow.fitView({ padding: fitPadding(narrow), maxZoom: 1, duration: canvasDuration() });
	}
</script>

<Controls showLock={false} showZoom={false} showFitView={false}>
	{#snippet children()}
		<ControlButton
			type="button"
			class="svelte-flow__controls-zoomin"
			title={withShortcut(m.canvas_zoom_in(), 'zoom-in', mac)}
			aria-label={m.canvas_zoom_in()}
			aria-keyshortcuts={ariaKeyShortcuts('zoom-in', mac)}
			disabled={atMax}
			data-testid="zoom-in"
			onclick={() => void flow.zoomIn({ duration: canvasDuration() })}
		>
			<Plus aria-hidden="true" class="size-3.5" />
		</ControlButton>
		<ControlButton
			type="button"
			class="svelte-flow__controls-zoomout"
			title={withShortcut(m.canvas_zoom_out(), 'zoom-out', mac)}
			aria-label={m.canvas_zoom_out()}
			aria-keyshortcuts={ariaKeyShortcuts('zoom-out', mac)}
			disabled={atMin}
			data-testid="zoom-out"
			onclick={() => void flow.zoomOut({ duration: canvasDuration() })}
		>
			<Minus aria-hidden="true" class="size-3.5" />
		</ControlButton>
		<ControlButton
			type="button"
			class="svelte-flow__controls-fitview"
			title={withShortcut(m.canvas_fit_view(), 'fit-view', mac)}
			aria-label={m.canvas_fit_view()}
			aria-keyshortcuts={ariaKeyShortcuts('fit-view', mac)}
			data-testid="fit-view"
			onclick={() => void flow.fitView({ padding: fitPadding(narrow), maxZoom: 1, duration: canvasDuration() })}
		>
			<Maximize aria-hidden="true" class="size-3.5" />
		</ControlButton>
		{#if !locked}
			<ControlButton
				type="button"
				title={withShortcut(m.canvas_tidy(), 'tidy', mac)}
				aria-label={m.canvas_tidy()}
				aria-keyshortcuts={ariaKeyShortcuts('tidy', mac)}
				data-testid="tidy-up"
				onclick={() => void tidyUp()}
			>
				<WandSparkles aria-hidden="true" class="size-3.5" />
			</ControlButton>
		{/if}
	{/snippet}
</Controls>
