<script lang="ts">
	import ArrowRightToLine from '@lucide/svelte/icons/arrow-right-to-line';
	import Play from '@lucide/svelte/icons/play';
	import X from '@lucide/svelte/icons/x';
	import { Dialog as DialogPrimitive } from 'bits-ui';
	import type { Snippet } from 'svelte';

	import type { ExecutionNodeRunResource } from '#lib/api/generated/models/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import RecordedError from '#lib/components/workflow-editor/recorded-error.svelte';
	import RunDataPane from '#lib/components/workflow-editor/run-data-pane.svelte';
	import * as m from '#lib/paraglide/messages.js';
	import type { ExpectedInput } from '#lib/workflow-editor/expected-input.js';
	import { PairedHover } from '#lib/workflow-editor/paired-hover.svelte.js';

	/**
	 * The node view: a double click or Enter on a node opens it over the
	 * canvas with what came in on the left, its parameters in the middle and
	 * what went out on the right (FEAT-eqzpzq AC5). The single-click side rail
	 * stays as it was; this is the roomier place to work on one node with its
	 * data beside it. Schema fields on the left drag into a parameter.
	 */
	let {
		open = $bindable(false),
		name,
		nodeKey,
		run,
		expected = null,
		executionId = null,
		canRunStep,
		onRunStep,
		parameters,
		foot,
		runPicker,
		trigger = false
	}: {
		open?: boolean;
		name: string;
		nodeKey: string;
		/** The node's run in the last execution from this editor, if any. */
		run: ExecutionNodeRunResource | null;
		/** What the steps before it put out, for a node that has no run yet. */
		expected?: ExpectedInput | null;
		/** The execution that run belongs to. */
		executionId?: string | null;
		canRunStep: boolean;
		onRunStep: () => void;
		parameters: Snippet;
		/** Under the parameters, for what the editor has to say about them. */
		foot?: Snippet;
		/** Shown above Output when the node ran more than once. */
		runPicker?: Snippet;
		/** A trigger has no input: its column is left out. */
		trigger?: boolean;
	} = $props();

	// The table row under the pointer: its partner on the other side is
	// marked, so one item can be followed through the node.
	const hover = new PairedHover();

	// Another node, another run of this one, or the view opened again starts
	// with nothing marked: the row that was hovered may not be on screen to
	// say it was left (Escape closes the view under a still pointer).
	$effect(() => {
		void open;
		void nodeKey;
		void run;
		hover.clear();
	});
</script>

{#snippet empty(title: string, body: string, action?: { label: string; testid: string; run: () => void })}
	<div class="grid h-full place-items-center p-4 text-center">
		<div class="max-w-60">
			<p class="text-xs font-medium">{title}</p>
			<p class="mt-1 text-xs leading-5 text-muted-foreground">{body}</p>
			{#if action}
				<!-- The way out of an empty pane is in it: the run that fills it. -->
				<button
					type="button"
					data-testid={action.testid}
					class="mt-3 inline-flex h-7 items-center gap-1 rounded-md border border-border px-2 text-xs font-medium transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-2 disabled:cursor-not-allowed disabled:opacity-40"
					disabled={!canRunStep}
					onclick={action.run}><Play aria-hidden="true" class="size-3.5" />{action.label}</button
				>
			{/if}
		</div>
	</div>
{/snippet}

<Dialog.Root bind:open>
	<Dialog.Portal>
		<Dialog.Overlay />
		<!-- Clipped, not hidden: a box that only hides its overflow is still scrolled
		     when something in it takes focus, and then its left edge is gone. -->
		<DialogPrimitive.Content
			data-testid="node-view"
			aria-describedby={undefined}
			class="nokey focus-region fixed inset-4 z-50 flex flex-col overflow-clip rounded-xl bg-popover text-sm text-popover-foreground shadow-(--kf-shadow-3) ring-1 ring-foreground/10 data-open:duration-(--kf-dur-panel) data-open:ease-(--kf-ease-out) data-closed:duration-(--kf-dur-exit) data-closed:ease-(--kf-ease-in) data-open:animate-in data-open:fade-in-0 data-open:zoom-in-95 data-closed:animate-out data-closed:fade-out-0 data-closed:zoom-out-95 lg:inset-8"
		>
			<header class="flex h-10 shrink-0 items-center gap-2 border-b border-border px-3">
				<DialogPrimitive.Title class="min-w-0 truncate text-sm font-semibold">{name}</DialogPrimitive.Title>
				<span class="ml-auto flex items-center gap-2">
					<button
						type="button"
						data-testid="node-view-run-step"
						class="inline-flex h-7 items-center gap-1 rounded-md bg-primary px-2 text-xs font-semibold text-primary-foreground shadow-sm transition-colors hover:bg-(--kf-accent-hover) active:bg-(--kf-accent-press) focus-visible:outline-2 focus-visible:outline-offset-2 disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:bg-primary"
						disabled={!canRunStep}
						aria-label={m.canvas_node_run_step_aria({ name })}
						onclick={onRunStep}><Play aria-hidden="true" class="size-3.5" />{m.canvas_menu_run_step()}</button
					>
					<DialogPrimitive.Close class="grid size-7 place-items-center rounded-md text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-1" aria-label={m.ndv_close()}>
						<X aria-hidden="true" class="size-4" />
					</DialogPrimitive.Close>
				</span>
			</header>

			<div class="grid min-h-0 flex-1 {trigger ? 'grid-cols-[minmax(0,3fr)_minmax(0,2fr)]' : 'grid-cols-[minmax(0,1fr)_minmax(0,26rem)_minmax(0,1fr)]'}">
				{#if !trigger}
					<section aria-label={m.executions_input()} class="flex min-h-0 flex-col bg-muted/40 p-3" data-node-view-column="in">
						{#if run}
							<RunDataPane value={run.input} slot="in" {nodeKey} leftOut={run.omitted?.input} {executionId} dragFields fill pairedLineage={hover.partnerOf('in')} onHoverItem={hover.from('in')} />
						{:else if expected}
							<p class="shrink-0 pb-2 text-xs leading-5 text-muted-foreground" data-testid="node-view-expected-input">{m.ndv_input_expected({ steps: expected.from.join(', ') })}</p>
							<div class="min-h-0 flex-1"><RunDataPane value={expected.value} slot="in" {nodeKey} {executionId} dragFields fill /></div>
						{:else}
							{@render empty(m.ndv_no_input_title(), m.ndv_no_input_body(), { label: m.canvas_menu_run_step(), testid: 'node-view-run-step-input', run: onRunStep })}
						{/if}
					</section>
				{/if}

				<section aria-label={m.ndv_parameters()} class="flex min-h-0 flex-col border-x border-border bg-card" data-node-view-column="parameters">
					<div class="min-h-0 flex-1">{@render parameters()}</div>
					{#if !trigger && (run || expected)}
						<p class="flex shrink-0 items-center gap-1 border-t border-border px-3 py-1 text-2xs leading-4 text-muted-foreground">
							<ArrowRightToLine aria-hidden="true" class="size-3.5 shrink-0" />{m.ndv_drag_hint()}
						</p>
					{/if}
					{@render foot?.()}
				</section>

				<section aria-label={m.executions_output()} class="flex min-h-0 flex-col gap-2 bg-muted/40 p-3" data-node-view-column="out">
					{#if runPicker}{@render runPicker()}{/if}
					{#if run?.error}
						<div class="shrink-0 rounded-lg border border-destructive/40 bg-destructive/5 px-3 py-2">
							<RecordedError error={run.error} recordClass="max-h-40 bg-background" />
						</div>
					{/if}
					{#if run}
						<div class="min-h-0 flex-1"><RunDataPane value={run.output} slot="out" {nodeKey} leftOut={run.omitted?.output} {executionId} fill pairedLineage={hover.partnerOf('out')} onHoverItem={hover.from('out')} /></div>
					{:else}
						{@render empty(m.ndv_no_output_title(), m.ndv_no_output_body(), { label: m.canvas_menu_run_step(), testid: 'node-view-run-step-empty', run: onRunStep })}
					{/if}
				</section>
			</div>
		</DialogPrimitive.Content>
	</Dialog.Portal>
</Dialog.Root>
