<script lang="ts">
	import * as m from '#lib/paraglide/messages.js';

	import CanvasSkeleton from './canvas-skeleton.svelte';

	/**
	 * The workflow editor before its workflow and node catalogue arrive.
	 *
	 * It is the editor's own frame with the controls left out: the 40 px
	 * toolbar row (`h-10`, two rows of tools on a phone, the same border, surface and padding as
	 * workflow-editor.svelte's header) and the canvas filling the rest, with
	 * the Execute button's pill where the canvas floats it. Nothing is
	 * selected when the editor opens, so there is no inspector column to hold
	 * a place for. Each toolbar block has the size of the control it stands
	 * for: 24 px for the back link, 28 px (`h-7`, `size-7`) for the buttons.
	 *
	 * The loading sentence stays for screen readers, as a status line; the
	 * picture is hidden from them.
	 */
</script>

<div data-testid="editor-skeleton" aria-busy="true" class="relative flex h-full min-h-0 flex-1 flex-col bg-background">
	<p role="status" class="sr-only">{m.workflows_editor_loading()}</p>
	<div aria-hidden="true" class="flex h-10 shrink-0 items-center gap-1 overflow-hidden border-b border-border bg-card px-2 max-sm:h-19">
		<!-- The breadcrumb: back link, title, divider. -->
		<span class="kf-skeleton size-6 shrink-0 rounded-md"></span>
		<span class="kf-skeleton ml-1 h-4 w-32 shrink-0 rounded-sm"></span>
		<span class="mx-1 h-4 w-px shrink-0 bg-border"></span>
		<!-- Add step, undo, redo, tidy, save, test runs, execute. -->
		<span class="kf-skeleton h-7 w-20 shrink-0 rounded-md"></span>
		<span class="kf-skeleton size-7 shrink-0 rounded-md"></span>
		<span class="kf-skeleton size-7 shrink-0 rounded-md"></span>
		<span class="kf-skeleton size-7 shrink-0 rounded-md"></span>
		<span class="kf-skeleton h-7 w-16 shrink-0 rounded-md"></span>
		<span class="kf-skeleton size-7 shrink-0 rounded-md"></span>
		<span class="kf-skeleton h-7 w-20 shrink-0 rounded-md"></span>
		<!-- The Editor / Executions view tabs, then settings and shortcuts. -->
		<span class="kf-skeleton h-7 w-36 shrink-0 rounded-md"></span>
		<span class="kf-skeleton size-7 shrink-0 rounded-md"></span>
		<span class="kf-skeleton size-7 shrink-0 rounded-md"></span>
		<!-- The state line at the far end. -->
		<span class="kf-skeleton ml-auto mr-1 h-4 w-24 shrink-0 rounded-sm"></span>
	</div>
	<CanvasSkeleton class="min-h-0 flex-1" testid="editor-skeleton-canvas">
		<div aria-hidden="true" class="pointer-events-none absolute inset-x-0 bottom-4 flex justify-center px-3">
			<span class="kf-skeleton block h-7 w-28 rounded-full"></span>
		</div>
	</CanvasSkeleton>
</div>
