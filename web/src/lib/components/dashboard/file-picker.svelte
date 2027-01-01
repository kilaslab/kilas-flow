<script lang="ts">
	import Upload from '@lucide/svelte/icons/upload';

	import * as m from '#lib/paraglide/messages.js';
	import { cn } from '#lib/utils.js';

	/**
	 * A file field drawn in the dashboard's own controls (FEAT-f3hx3a): a native
	 * `<input type="file">` painted its operating-system button, light grey even
	 * in the dark theme.
	 *
	 * The input itself is still the control, only visually hidden: it keeps its
	 * place in the tab order, its name from the field's `<label for={id}>`, and
	 * Enter or Space on it opens the system picker, so nothing about how a
	 * keyboard or a screen reader reaches it changes. What shows is a button
	 * drawn as a second label for the input (a click on it opens the picker
	 * with no script) and the chosen file's name beside it; the frame draws the
	 * focus ring while the hidden input has focus. A file dropped on the frame
	 * is handed to the input as if it had been picked, and the same change
	 * event fires.
	 */
	let {
		id,
		accept,
		ref = $bindable(null),
		fileName = null,
		onchange,
		multiple = false,
		disabled = false,
		describedby,
		class: className,
		'data-testid': testid
	}: {
		id: string;
		accept?: string;
		/** The hidden input, for a caller that clears it. */
		ref?: HTMLInputElement | null;
		/** The chosen file's name, as the caller keeps it; null for none. */
		fileName?: string | null;
		onchange?: (event: Event & { currentTarget: HTMLInputElement }) => void;
		/** Whether several files can be chosen. */
		multiple?: boolean;
		disabled?: boolean;
		describedby?: string;
		class?: string;
		'data-testid'?: string;
	} = $props();

	let dragging = $state(false);

	function drop(event: DragEvent) {
		event.preventDefault();
		dragging = false;
		const files = event.dataTransfer?.files;
		if (disabled || !ref || !files || files.length === 0) return;
		ref.files = files;
		ref.dispatchEvent(new Event('change', { bubbles: true }));
	}
</script>

<!-- A group, so the drop handlers sit on an element with a role; the
     input inside is what is named and focused. -->
<div
	role="group"
	class={cn(
		'focus-within-ring relative flex h-7 min-w-0 items-center gap-2 rounded-lg border border-dashed border-input pr-2 transition-colors hover:border-(--kf-border-hover) data-dragging:border-solid data-dragging:border-(--kf-focus) data-dragging:bg-accent dark:bg-input/30',
		disabled && 'pointer-events-none opacity-50',
		className
	)}
	data-dragging={dragging || undefined}
	data-testid={testid}
	ondragover={(event) => {
		if (disabled) return;
		event.preventDefault();
		dragging = true;
	}}
	ondragleave={() => (dragging = false)}
	ondrop={drop}
>
	<input
		{id}
		bind:this={ref}
		type="file"
		{accept}
		{multiple}
		{disabled}
		aria-describedby={[`${id}-chosen`, describedby].filter(Boolean).join(' ')}
		class="focus-delegate sr-only"
		onchange={(event) => onchange?.(event)}
	/>
	<label
		id={`${id}-button`}
		for={id}
		class="inline-flex h-full shrink-0 cursor-pointer items-center gap-1 rounded-l-lg border-r border-input bg-secondary px-2 text-xs font-medium text-secondary-foreground transition-colors select-none hover:bg-accent active:bg-(--kf-pressed)"
	>
		<Upload aria-hidden="true" class="size-3.5" />
		{m.common_choose_file()}
	</label>
	<span id={`${id}-chosen`} class="min-w-0 flex-1 truncate text-xs {fileName ? 'font-mono text-foreground' : 'text-muted-foreground'}" title={fileName ?? undefined}>
		{fileName ?? m.common_no_file_chosen()}
	</span>
</div>
