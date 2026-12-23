<script lang="ts">
	import { tick } from 'svelte';

	import * as m from '#lib/paraglide/messages.js';
	import { cn } from '#lib/utils.js';
	import { acceptCompletion, assistKey, assistPrefixAt, expressionCompletions, type CompletionCandidate } from '#lib/workflow-editor/expression-assist.js';

	import { typeOver } from '#lib/workflow-editor/parameter.js';

	/**
	 * A text box that may hold an expression: a field's own template, one side
	 * of a condition, a Set or key-value row. As an expression it suggests, at
	 * the caret, the fields the step received, the steps before it and the
	 * functions the server runs. Nothing here evaluates.
	 *
	 * A value with line breaks, or a box that asks for `rows`, is a textarea:
	 * an input would flatten it. It grows with its text up to a limit.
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

	const fieldID = $props.id();
	const listID = `suggestions-${fieldID}`;

	let control = $state<HTMLInputElement | HTMLTextAreaElement>();
	let list = $state<HTMLElement>();
	let caret = $state(0);
	let open = $state(false);
	let highlighted = $state(0);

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
	}

	function typed(event: Event & { currentTarget: HTMLInputElement | HTMLTextAreaElement }) {
		highlighted = 0;
		open = true;
		follow();
		oninput(event);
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
		<textarea bind:this={control} aria-label={label} {value} rows={boxRows} class={cn('min-h-7 min-w-0 resize-y rounded border border-input bg-background px-1 py-1 text-2xs aria-invalid:border-destructive', className)} oninput={typed} {...shared}></textarea>
	{:else}
		<input bind:this={control} aria-label={label} {value} class={cn('h-7 min-w-0 rounded border border-input bg-background px-1 text-2xs aria-invalid:border-destructive', className)} oninput={typed} {...shared} />
	{/if}
	{#if shown}
		<!-- Over what is below rather than pushing it down, and as wide as the
		     box it belongs to. -->
		<div id={listID} bind:this={list} role="listbox" aria-label={m.properties_expression_suggestions_aria({ label: listLabel ?? '' })} class="absolute inset-x-0 top-full z-20 mt-1 max-h-48 min-w-56 overflow-y-auto rounded-md border border-border bg-popover p-1 shadow-(--kf-shadow-2)">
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
					<span class="min-w-0 flex-1 truncate">{candidate.insert.trim()}</span>
					<span class="shrink-0 font-sans text-muted-foreground">{candidate.detail}</span>
				</button>
			{/each}
		</div>
	{/if}
</div>
