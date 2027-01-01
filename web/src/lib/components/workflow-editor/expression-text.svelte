<script lang="ts">
	import { tick } from 'svelte';

	import * as m from '#lib/paraglide/messages.js';
	import { cn } from '#lib/utils.js';
	import { acceptCompletion, assistKey, assistPrefixAt, expressionCompletions, type CompletionCandidate } from '#lib/workflow-editor/expression-assist.js';
	import { COLOURED_LENGTH, expressionPieces, templatePieces } from '#lib/workflow-editor/expression-highlight.js';
	import { placeList } from '#lib/workflow-editor/list-place.js';
	import { typeOver } from '#lib/workflow-editor/parameter.js';

	import TemplateColours from './template-colours.svelte';

	/**
	 * A text box that may hold an expression: a field's own template, one side
	 * of a condition, a Set or key-value row. As an expression it suggests, at
	 * the caret, the fields the step received, the steps before it and the
	 * functions the server runs. Nothing here evaluates.
	 *
	 * A value with line breaks, or a box that asks for `rows`, is a textarea:
	 * an input would flatten it. It grows with its text up to a limit, unless
	 * it was dragged to a height of its own.
	 *
	 * An expression is coloured by a copy of the text laid over the box, letter
	 * on letter, while the box's own text is transparent. So the caret, the
	 * selection, undo and what a screen reader hears stay the browser's own.
	 * The copy lines up because it has the box's classes, its text and its
	 * scroll position, and because a monospace colour changes no width: never
	 * give a piece a weight or a padding of its own.
	 */
	let {
		id,
		label,
		listLabel = label,
		value,
		expression = false,
		rows = 1,
		maxRows = 12,
		placeholder,
		class: className = '',
		describedBy,
		invalid = false,
		nodeNames = [],
		fieldPaths = [],
		suggestOnFocus = false,
		combobox = false,
		oninput,
		onpick,
		ondrop
	}: {
		id?: string;
		/** Its accessible name, for a box no `<label for>` points at. */
		label?: string;
		/** What the suggestions are for, when `label` is left to a `<label for>`. */
		listLabel?: string;
		value: string;
		expression?: boolean;
		rows?: number;
		maxRows?: number;
		placeholder?: string;
		class?: string;
		describedBy?: string;
		invalid?: boolean;
		nodeNames?: readonly string[];
		fieldPaths?: readonly string[];
		/** Suggest as soon as it takes focus: the box a typed `{{` just opened. */
		suggestOnFocus?: boolean;
		/** Announced as a combobox: a field's own expression. A box in a row stays a text box, which may have suggestions too. */
		combobox?: boolean;
		oninput: (event: Event & { currentTarget: HTMLInputElement | HTMLTextAreaElement }) => void;
		/** The template after a suggestion was taken. */
		onpick: (template: string) => void;
		ondrop?: (event: DragEvent) => void;
	} = $props();

	const BOX = 'min-w-0 rounded border border-input bg-background px-1 text-2xs aria-invalid:border-destructive';
	const LINE = `h-7 ${BOX}`;
	const AREA = `min-h-7 w-full resize-y py-1 [scrollbar-width:thin] ${BOX}`;
	/** The box under its coloured copy: only its caret and its selection show. */
	const UNDER = 'text-transparent caret-foreground';
	const OVER = 'pointer-events-none absolute inset-0 min-h-0 resize-none border-transparent bg-transparent select-none forced-colors:hidden';

	const fieldID = $props.id();
	const listID = `suggestions-${fieldID}`;

	let control = $state<HTMLInputElement | HTMLTextAreaElement>();
	let list = $state<HTMLElement>();
	let caret = $state(0);
	let open = $state(false);
	let highlighted = $state(0);

	let copy = $state<HTMLElement>();
	// What the box shows, which is ahead of `value` where the owner stores a
	// keystroke in another form or not at all.
	let drawn = $derived(value);
	// While an input method composes, the browser underlines the text in the
	// text's own colour, so the box shows it itself.
	let composing = $state(false);
	const coloured = $derived(expression && !composing && drawn !== '' && drawn.length <= COLOURED_LENGTH);

	const lines = $derived(value.split('\n').length);
	const multiline = $derived(rows > 1 || lines > 1);
	const boxRows = $derived(Math.min(maxRows, Math.max(rows, lines)));
	const prefix = $derived(expression && open ? assistPrefixAt(value, Math.min(caret, value.length)) : null);
	const options = $derived<CompletionCandidate[]>(prefix === null ? [] : expressionCompletions(prefix, { nodeNames, fieldPaths }).slice(0, 8));
	const shown = $derived(options.length > 0);
	// Clamped rather than reset: a narrower prefix leaves fewer rows than the
	// highlight may be on.
	const active = $derived(Math.min(Math.max(highlighted, 0), Math.max(options.length - 1, 0)));
	const optionID = (index: number) => `${listID}-${index}`;

	function follow() {
		caret = control?.selectionStart ?? value.length;
		// Safari moves a one-line box along with its caret without a scroll event.
		scrolled();
	}

	function typed(event: Event & { currentTarget: HTMLInputElement | HTMLTextAreaElement }) {
		const box = event.currentTarget;
		const at = box.selectionStart;
		highlighted = 0;
		open = true;
		drawn = box.value;
		follow();
		oninput(event);
		// The last line break deleted, a box of one line takes this one's place:
		// the author goes on in it. With the focus left on the page, the next
		// Backspace was the canvas's, which deleted the step.
		void tick().then(() => {
			if (box.isConnected || !control?.isConnected || control === box) return;
			control.focus();
			control.setSelectionRange(at, at);
		});
		// A typed {{ is closed for the author and the caret put between the
		// braces once they are drawn.
		void tick().then(() => tick()).then(follow);
	}

	/** Steps over the braces the editor closed by itself, when the author types them too. */
	function onbeforeinput(event: InputEvent & { currentTarget: HTMLInputElement | HTMLTextAreaElement }) {
		const box = event.currentTarget;
		const at = box.selectionStart;
		if (!expression || event.inputType !== 'insertText' || event.data === null || at === null || at !== box.selectionEnd) return;
		const over = typeOver(box.value, at, event.data);
		if (!over) return;
		event.preventDefault();
		const changed = box.value !== over.value;
		if (changed) box.value = over.value;
		box.setSelectionRange(over.caret, over.caret);
		if (changed) box.dispatchEvent(new InputEvent('input', { bubbles: true }));
		else follow();
	}

	async function take(candidate: CompletionCandidate) {
		if (prefix === null) return;
		const next = acceptCompletion(value, Math.min(caret, value.length), prefix, candidate.insert);
		open = false;
		onpick(next.value);
		await tick();
		control?.focus();
		control?.setSelectionRange(next.caret, next.caret);
		caret = next.caret;
	}

	/**
	 * The keyboard path for the list. The box keeps focus, since it is where the
	 * user is typing, and the arrows move the highlight aria-activedescendant
	 * points at.
	 */
	function onkeydown(event: KeyboardEvent) {
		if (!shown) return;
		const decision = assistKey(active, options.length, event.key);
		if (decision.action === null) return;
		event.preventDefault();
		// Escape puts the list away, not the dialog the box is in.
		event.stopPropagation();
		highlighted = decision.index;
		if (decision.action === 'dismiss') open = false;
		if (decision.action === 'accept') void take(options[decision.index]);
	}

	/** Keeps the coloured copy at the box's scroll position. */
	function scrolled() {
		if (!copy || !control) return;
		copy.scrollTop = control.scrollTop;
		copy.scrollLeft = control.scrollLeft;
	}

	$effect(() => {
		// Drawn anew, or put back after composing: it starts at the top.
		void [copy, drawn];
		scrolled();
	});

	/** Puts the list at its box, which moves as the panel scrolls and grows with its text. */
	function placed() {
		if (!list || !control) return;
		const edges = list.offsetHeight - list.clientHeight;
		const at = placeList(control.getBoundingClientRect(), list.scrollHeight + edges, { width: window.innerWidth, height: window.innerHeight });
		const px = (size: number | null) => (size === null ? 'auto' : `${size}px`);
		Object.assign(list.style, { top: px(at.top), bottom: px(at.bottom), left: px(at.left), width: px(at.width), maxHeight: px(at.maxHeight) });
	}

	$effect(() => {
		const box = control;
		if (!list || !box) return;
		const shownList = list;
		// In the browser's top layer, or the panel it scrolls in cuts it off.
		if (!shownList.matches(':popover-open')) shownList.showPopover();
		const moved = (event: Event) => {
			if (event.target !== shownList) placed();
		};
		// A box that was scrolled out of its panel takes the list with it.
		const sight = new IntersectionObserver(([entry]) => {
			if (!entry.isIntersecting) open = false;
		});
		sight.observe(box);
		window.addEventListener('scroll', moved, true);
		window.addEventListener('resize', moved);
		return () => {
			sight.disconnect();
			window.removeEventListener('scroll', moved, true);
			window.removeEventListener('resize', moved);
		};
	});

	$effect(() => {
		void [options, drawn];
		placed();
	});

	$effect(() => {
		if (!shown) return;
		list?.querySelector(`#${optionID(active)}`)?.scrollIntoView({ block: 'nearest' });
	});

	const shared = $derived({
		id,
		'aria-describedby': describedBy,
		'aria-invalid': invalid || undefined,
		placeholder,
		spellcheck: expression ? ('false' as const) : undefined,
		...(expression
			? { ...(combobox ? { role: 'combobox', 'aria-expanded': shown } : {}), 'aria-controls': shown ? listID : undefined, 'aria-autocomplete': 'list' as const, 'aria-activedescendant': shown ? optionID(active) : undefined }
			: {}),
		onkeydown,
		onbeforeinput,
		oncompositionstart: () => (composing = true),
		oncompositionend: () => (composing = false),
		onscroll: scrolled,
		onkeyup: follow,
		onclick: follow,
		onfocus: () => {
			follow();
			if (suggestOnFocus) open = true;
		},
		// Late, so that a click on a suggestion lands before the list goes.
		onblur: () => setTimeout(() => (open = false), 120),
		ondrop
	});
</script>

<div class="relative grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)]">
	{#if multiline}
		<textarea bind:this={control} aria-label={label} {value} rows={boxRows} style:--box-rows={boxRows} style:--box-max-rows={Math.max(maxRows, rows)} class={cn(AREA, className, coloured && UNDER)} oninput={typed} {...shared}></textarea>
		{#if coloured}
			<!-- It scrolls as the box does, so a scrollbar takes the same width from
			     both, and is out of the tab order, which a scrolling element joins. -->
			<div bind:this={copy} aria-hidden="true" tabindex="-1" data-template-colours class={cn(AREA, className, OVER, 'overflow-auto wrap-break-word whitespace-pre-wrap')} style:scrollbar-color="transparent transparent"><TemplateColours pieces={templatePieces(drawn)} />{#if drawn.endsWith('\n')}<br />{/if}</div>
		{/if}
	{:else}
		<input bind:this={control} aria-label={label} {value} class={cn(LINE, className, coloured && UNDER)} oninput={typed} {...shared} />
		{#if coloured}
			<div aria-hidden="true" data-template-colours class={cn(LINE, className, OVER, 'flex items-center')}><div bind:this={copy} class="min-w-0 flex-1 overflow-hidden whitespace-pre"><TemplateColours pieces={templatePieces(drawn)} /><span class="inline-block w-2"></span></div></div>
		{/if}
	{/if}
	{#if shown}
		<!-- Over what is below rather than pushing it down, and as wide as the
		     box it belongs to. -->
		<div id={listID} bind:this={list} popover="manual" role="listbox" aria-label={m.properties_expression_suggestions_aria({ label: listLabel ?? '' })} class="fixed inset-auto m-0 max-h-48 overflow-y-auto rounded-md border border-border bg-popover p-1 text-popover-foreground shadow-(--kf-shadow-2)">
			{#each options as candidate, index (candidate.insert)}
				<button
					type="button"
					id={optionID(index)}
					role="option"
					tabindex="-1"
					aria-selected={index === active}
					class="flex w-full items-center gap-2 rounded px-1 py-1 text-left font-mono text-2xs hover:bg-muted aria-selected:bg-accent focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-ring"
					onmousedown={(event) => {
						event.preventDefault();
						void take(candidate);
					}}
					onmousemove={() => (highlighted = index)}
				>
					<span class="min-w-0 flex-1 truncate"><TemplateColours pieces={expressionPieces(candidate.insert.trim())} /></span>
					<span class="shrink-0 font-sans text-muted-foreground">{candidate.detail}</span>
				</button>
			{/each}
		</div>
	{/if}
</div>

<style>
	/* Its rows are its least height, and it grows from there with its text,
	   wrapped lines included. A height it was dragged to is an inline one, and
	   wins. The calc adds the box's own padding and border. */
	textarea {
		field-sizing: content;
	}
	/* The coloured copy is hidden then, and Firefox would keep the box's text
	   transparent. */
	@media (forced-colors: active) {
		textarea,
		input {
			color: FieldText;
		}
	}
	textarea:not([style*=' height:']) {
		min-height: calc(var(--box-rows) * 1lh + 0.5rem + 2px);
		max-height: calc(var(--box-max-rows) * 1lh + 0.5rem + 2px);
	}
</style>
