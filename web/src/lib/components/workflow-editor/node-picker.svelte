<script lang="ts">
	import { tick, untrack } from 'svelte';
	import Search from '@lucide/svelte/icons/search';
	import X from '@lucide/svelte/icons/x';

	import type { Definition } from '#lib/api/generated/models/index.js';
	import * as m from '#lib/paraglide/messages.js';

	import { catalogEntries, entryLabel, fallbackEntry, kindSearchHint, matchedAlias, searchCatalog, switchedOffTrial, type CatalogEntry } from '#lib/workflow-editor/catalog.js';
	import { buildPickerRows, firstPickerRows, movePickerCursor, pickerGroupKey, PICKER_ROWS_PER_STEP, rowsToFill, scrollTopToReveal } from '#lib/workflow-editor/picker-rows.js';
	import { afterExit, afterNextPaint } from '#lib/workflow-editor/motion.js';
	import { railWidth } from '#lib/workflow-editor/rail-width.svelte.js';

	import NodeIcon from './node-icon.svelte';
	import TrialBadge from './trial-badge.svelte';

	let {
		definitions,
		open = $bindable(false),
		triggersOnly = false,
		connecting = false,
		providesKind = null,
		replacing = false,
		suggestedType = null,
		onSelect,
		onDismiss
	}: {
		definitions: Definition[];
		open?: boolean;
		triggersOnly?: boolean;
		/** Opened from an output port, so only nodes that can follow one are offered. */
		connecting?: boolean;
		/** Opened from an attachment slot, so only nodes providing this kind are offered. */
		providesKind?: string | null;
		/** Opened to choose what takes an import placeholder's place. */
		replacing?: boolean;
		/**
		 * The node type to offer first, above the categories, until a search is
		 * typed: the importer's suggestion for a placeholder being replaced.
		 */
		suggestedType?: string | null;
		/** A mode variant arrives with the parameters that select its mode (FEAT-q80xe3). */
		onSelect: (entry: CatalogEntry) => void;
		onDismiss?: () => void;
	} = $props();

	// Tailwind's own classes, so the stylesheet sees them; the timings are the
	// motion tokens, not numbers.
	const PANEL_ENTER = 'animate-in fade-in-0 slide-in-from-right-4 duration-(--kf-dur-panel) ease-(--kf-ease-out)';
	const PANEL_EXIT = 'animate-out fade-out-0 slide-out-to-right-4 duration-(--kf-dur-exit) ease-(--kf-ease-in) fill-mode-forwards';

	let query = $state('');
	let searchInput = $state<HTMLInputElement>();
	let dialogElement = $state<HTMLDivElement>();
	let listElement = $state<HTMLDivElement>();
	let returnFocus = $state<HTMLElement | null>(null);
	let wasOpen = $state(false);
	// Which row the arrow keys are on. The search box keeps focus and points at
	// it with aria-activedescendant, so typing and arrowing do not fight over the
	// keyboard — the same shape as a combobox.
	let activeIndex = $state(0);

	// One entry per node type, at its latest version, and nothing this
	// deployment cannot run: the picker used to list MySQL twice and to offer
	// four arities of the import placeholder, none of which can be activated.
	const catalog = $derived(catalogEntries(definitions, { triggersOnly, acceptsMain: connecting, providesKind: providesKind ?? undefined }));
	const ranked = $derived(searchCatalog(catalog, query));
	// A search that finds nothing still leaves one useful thing to do: most
	// services without a node of their own have an API, and HTTP Request calls
	// it. The fallback is a real row, so the arrows and Enter reach it.
	const fallback = $derived(query.trim() !== '' && ranked.length === 0 ? fallbackEntry(catalog) : null);
	// The suggestion leads only the unsearched list: a search is the user
	// asking for something else, and gets the ranking it always had.
	const rows = $derived(buildPickerRows(fallback ? [fallback] : ranked, query.trim() === '' ? suggestedType : null));
	const active = $derived(rows.flat[activeIndex] ?? null);
	const offTrial = $derived(triggersOnly || providesKind ? null : switchedOffTrial(definitions, query));

	// The panel stays in the DOM while its exit plays (FEAT-ys734v AC2):
	// `present` is whether it is mounted, `leaving` whether it is on its way
	// out. A pre-effect, so a close switches the panel to its exit in the same
	// update that closed it instead of unmounting it first. The search is
	// cleared as the picker opens rather than as it closes, so the list does
	// not jump back to every node while it fades out.
	let present = $state(false);
	let leaving = $state(false);
	let drawnRows = $state(0);
	$effect.pre(() => {
		const isOpen = open;
		untrack(() => {
			if (isOpen) {
				if (!present || leaving) query = '';
				activeIndex = 0;
				if (!present) drawnRows = rowsToFill(globalThis.innerHeight);
				present = true;
				leaving = false;
			} else if (present) {
				leaving = true;
			}
		});
	});

	// The list is drawn in steps as the picker opens (FEAT-ys734v AC2): what
	// fills the panel in its first frame, the rest a few rows a frame below the
	// fold. The arrow keys may run ahead of it: movePickerCursor draws the list
	// down to the row they land on.
	const shownGroups = $derived(firstPickerRows(rows.groups, drawnRows));
	$effect(() => {
		if (!present || leaving || drawnRows >= rows.flat.length) return;
		return afterNextPaint(() => (drawnRows += PICKER_ROWS_PER_STEP));
	});

	// The exit's own animations say when it is over: the token durations in
	// the normal case, the short fade under reduced motion, none at all if a
	// stylesheet turned them off. Reopening mid-exit cancels the wait.
	$effect(() => {
		if (!leaving || !dialogElement) return;
		return afterExit(dialogElement, () => {
			if (open) return;
			present = false;
			leaving = false;
		});
	});

	$effect(() => {
		if (open && !wasOpen) {
			returnFocus = globalThis.document.activeElement instanceof HTMLElement ? globalThis.document.activeElement : null;
			void tick().then(() => searchInput?.focus());
			// Opened with a key from a "+" on the canvas, the button takes the
			// focus back as the press ends, and the typing went nowhere. The
			// search holds it until the press is over.
			const opener = returnFocus;
			const until = performance.now() + 400;
			const hold = () => {
				if (!open) return;
				const focused = globalThis.document.activeElement;
				if (focused === opener || focused === globalThis.document.body) searchInput?.focus();
				if (performance.now() < until) requestAnimationFrame(hold);
			};
			requestAnimationFrame(hold);
			// Reopened while it was leaving, the list is where it was scrolled to.
			void revealActive();
		}
		wasOpen = open;
	});

	// A new result set starts from the top: the previous highlight pointed into
	// a list that no longer exists. Compared against a plain (non-reactive)
	// copy of the inputs so the effect does not re-run on the state it writes.
	let lastQueryKey = '';
	$effect(() => {
		const key = `${query}|${triggersOnly}|${connecting}|${providesKind ?? ''}|${suggestedType ?? ''}`;
		if (lastQueryKey === key) return;
		lastQueryKey = key;
		activeIndex = 0;
		void revealActive();
	});

	/**
	 * Scrolls the list to the row the highlight was just moved to. Only what
	 * moves it from the keyboard calls this: a row under the pointer is in
	 * sight already, and scrolling would pull it from under the pointer.
	 */
	async function revealActive() {
		await tick();
		const row = listElement?.querySelector<HTMLElement>('[role="option"][aria-selected="true"]');
		if (!listElement || !row) return;
		if (activeIndex === 0) {
			// With the heading and the padding above it, not just the row.
			listElement.scrollTop = 0;
			return;
		}
		const top = listElement.getBoundingClientRect().top;
		const box = row.getBoundingClientRect();
		const pinned = row.parentElement?.querySelector('h3')?.offsetHeight ?? 0;
		listElement.scrollTop = scrollTopToReveal({ scrollTop: listElement.scrollTop, height: listElement.clientHeight }, { top: box.top - top, bottom: box.bottom - top }, pinned);
	}

	// A browser may send a mousemove for a pointer that did not move when the
	// list scrolls under it; that one must not take the highlight off the row
	// the arrow keys just reached.
	let pointerAt = '';
	function pointAt(event: MouseEvent, index: number) {
		const at = `${event.screenX},${event.screenY}`;
		if (at === pointerAt) return;
		pointerAt = at;
		activeIndex = index;
	}

	function close() {
		open = false;
		onDismiss?.();
		void tick().then(() => returnFocus?.focus());
	}

	/** Escape closes the picker wherever the focus is: the canvas behind it stays reachable. */
	function closeFromOutside(event: KeyboardEvent) {
		if (!open || event.key !== 'Escape' || (event.target instanceof Node && dialogElement?.contains(event.target))) return;
		event.preventDefault();
		event.stopPropagation();
		close();
	}

	function choose(definition: CatalogEntry) {
		open = false;
		// Deliberately not `onDismiss`: that is the parent's "nothing was chosen"
		// path and it discards the port this picker was opened from, which
		// `onSelect` still needs. The parent also owns focus from here, because
		// the control that opened the picker is usually destroyed by the step it
		// adds — restoring focus to it would silently drop focus on the body.
		onSelect(definition);
	}

	function handleKeydown(event: KeyboardEvent) {
		const moved = movePickerCursor({ active: activeIndex, drawn: drawnRows }, event.key, rows.flat.length);
		if (moved) {
			event.preventDefault();
			activeIndex = moved.active;
			drawnRows = moved.drawn;
			void revealActive();
			return;
		}
		switch (event.key) {
			case 'Escape':
				close();
				return;
			case 'Enter': {
				// "Type a name, press Enter" is how a node creator is used; it
				// previously did nothing at all.
				const row = rows.flat[activeIndex];
				if (!row) return;
				event.preventDefault();
				choose(row.definition);
				return;
			}
			case 'Tab':
				trapFocus(event, dialogElement);
		}
	}

	function trapFocus(event: KeyboardEvent, container: HTMLElement | undefined) {
		if (!container) return;
		const focusable = [...container.querySelectorAll<HTMLElement>('a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])')];
		const first = focusable[0];
		const last = focusable.at(-1);
		if (!first || !last) return;
		if (event.shiftKey && globalThis.document.activeElement === first) {
			event.preventDefault();
			last.focus();
		} else if (!event.shiftKey && globalThis.document.activeElement === last) {
			event.preventDefault();
			first.focus();
		}
	}
</script>

<svelte:window onkeydowncapture={closeFromOutside} />

{#if present}
	<!-- A panel on the right edge, over the canvas but not hiding it: the
	     step being added is placed next to what the user is looking at, so the
	     canvas stays in view (no backdrop, no blur; FEAT-ys734v). While it
	     leaves it is inert and hidden from assistive technology, and clicks go
	     through to the canvas. -->
	<div class="absolute inset-0 z-40 flex justify-end {leaving ? 'pointer-events-none' : ''}" role="presentation" inert={leaving} aria-hidden={leaving ? 'true' : undefined}>
		<!-- Clicking away is how a picker is expected to close. Hidden from
		     assistive technology because Escape and the close button already
		     serve that path. -->
		<button type="button" tabindex="-1" aria-hidden="true" class="absolute inset-0 cursor-default" onclick={close}></button>
		<!-- The picker opens at the right rail's remembered width (FEAT-npc3ge):
		     one rail width settings for the inspector, the version panel and
		     this picker, clamped to the viewport on small screens. -->
		<!-- Enters over --kf-dur-panel on --kf-ease-out and leaves over
		     --kf-dur-exit on --kf-ease-in, sliding in from and out to the right
		     edge it sits on. Under reduced motion app.css keeps only the fade. -->
		<div bind:this={dialogElement} style="width: min({railWidth.px}px, 100%)" class="nokey focus-region relative flex h-full flex-col overflow-hidden border-l border-border bg-popover shadow-(--kf-shadow-3) {leaving ? PANEL_EXIT : PANEL_ENTER}" data-motion={leaving ? 'exit' : 'enter'} role="dialog" aria-modal="true" aria-labelledby="node-picker-title" tabindex="-1" data-testid="node-picker" onkeydown={handleKeydown}>
			<div class="flex shrink-0 items-center gap-2 px-3 pt-3 pb-1">
				<h2 id="node-picker-title" class="min-w-0 flex-1 truncate text-sm font-semibold">{replacing ? m.canvas_picker_title_replace() : triggersOnly ? m.canvas_picker_title_trigger() : connecting ? m.canvas_picker_title_connected() : m.canvas_picker_title()}</h2>
				<button type="button" class="grid size-6 shrink-0 place-items-center rounded-md text-muted-foreground hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-1" aria-label={m.canvas_picker_close_aria()} onclick={close}>
					<X aria-hidden="true" class="size-3.5" />
				</button>
			</div>
			<div class="focus-within-ring-inset flex items-center gap-2 border-b border-border px-2 py-2">
				<Search aria-hidden="true" class="size-4 shrink-0 text-muted-foreground" />
				<label class="sr-only" for="node-picker-search">{m.canvas_picker_search_label()}</label>
				<input
					id="node-picker-search"
					bind:this={searchInput}
					bind:value={query}
					class="focus-delegate h-6 min-w-0 flex-1 bg-transparent text-sm placeholder:text-muted-foreground"
					placeholder={triggersOnly ? m.canvas_picker_search_triggers() : providesKind ? kindSearchHint(providesKind) : m.canvas_picker_search_placeholder()}
					role="combobox"
					aria-expanded="true"
					aria-controls="node-picker-list"
					aria-autocomplete="list"
					aria-activedescendant={active?.id}
				/>
			</div>

			{#if offTrial}
				<p class="shrink-0 border-b border-border px-3 py-2 text-2xs leading-4 text-muted-foreground" role="note" data-testid="node-picker-trial-off">{m.canvas_picker_trial_off({ name: offTrial.displayName, reason: offTrial.unavailable ?? '' })}</p>
			{/if}
			<div id="node-picker-list" bind:this={listElement} role="listbox" aria-label={m.canvas_picker_list_aria()} class="min-h-0 flex-1 overflow-y-auto p-1">
				{#if rows.flat.length === 0}
					<p class="px-3 py-10 text-center text-xs text-muted-foreground">
						{#if query.trim()}{m.canvas_picker_no_match({ query: query.trim() })}{:else}{m.canvas_picker_no_candidates()}{/if}
					</p>
				{:else if fallback}
					{@const row = rows.flat[0]}
					<div role="group" aria-labelledby="node-picker-fallback">
						<p id="node-picker-fallback" class="px-2 pb-2 pt-2 text-xs text-muted-foreground">{m.canvas_picker_fallback_hint({ query: query.trim() })}</p>
						<button
							type="button"
							id={row.id}
							role="option"
							tabindex="-1"
							aria-selected="true"
							class="flex min-h-10 w-full items-center gap-3 rounded-lg px-2 py-1 text-left transition-colors aria-selected:bg-(--kf-hover) aria-selected:shadow-[inset_2px_0_0_var(--kf-selection)] focus-visible:bg-(--kf-hover) focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-ring"
							onclick={() => choose(row.definition)}
						>
							<NodeIcon definition={row.definition} />
							<span class="min-w-0 flex-1">
								<span class="block truncate text-sm font-medium leading-tight">{m.canvas_picker_fallback_use()}</span>
								{#if row.definition.description}
									<span class="mt-1 block truncate text-2xs leading-tight text-muted-foreground">{row.definition.description}</span>
								{/if}
							</span>
						</button>
					</div>
				{:else}
					{#each shownGroups as group (pickerGroupKey(group))}
						{@const headingID = group.suggested ? 'node-picker-suggested' : `node-${pickerGroupKey(group)}`}
						<div role="group" aria-labelledby={headingID}>
							<!-- Sticky, so a long group still says which category the rows under
							     the pointer belong to. -->
							<!-- It names the group; a list box may hold no heading. -->
							<h3 id={headingID} role="presentation" class="sticky -top-1 z-10 bg-popover px-2 pb-1 pt-2 text-2xs font-semibold uppercase tracking-wider text-muted-foreground">{group.suggested ? m.canvas_picker_suggested() : group.parts ? m.canvas_picker_parts({ category: group.category }) : group.category}</h3>
							{#each group.rows as row (row.id)}
								{@const alias = matchedAlias(row.definition, query)}
								<button
									type="button"
									id={row.id}
									role="option"
									tabindex="-1"
									aria-selected={row.index === activeIndex}
									class="flex min-h-10 w-full items-center gap-3 rounded-lg px-2 py-1 text-left transition-colors aria-selected:bg-(--kf-hover) aria-selected:shadow-[inset_2px_0_0_var(--kf-selection)] focus-visible:bg-(--kf-hover) focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-ring"
									onclick={() => choose(row.definition)}
									onmousemove={(event) => pointAt(event, row.index)}
								>
									<NodeIcon definition={row.definition} />
									<span class="min-w-0 flex-1">
										<span class="flex items-center gap-2">
											<span class="truncate text-sm font-medium leading-tight">{entryLabel(row.definition)}</span>
											{#if row.definition.trial}<TrialBadge />{/if}
										</span>
										{#if alias || row.definition.description}
											<span class="mt-1 block truncate text-2xs leading-tight text-muted-foreground">
												{#if alias}{m.canvas_picker_matched_alias({ alias })}{#if row.definition.description}{' · '}{/if}{/if}{row.definition.description ?? ''}
											</span>
										{/if}
									</span>
								</button>
							{/each}
						</div>
					{/each}
				{/if}
			</div>

			<p class="shrink-0 border-t border-border px-2 py-1 text-2xs text-muted-foreground">
				{m.canvas_picker_footer({ shown: ranked.length, total: catalog.length })}
			</p>
		</div>
	</div>
{/if}
