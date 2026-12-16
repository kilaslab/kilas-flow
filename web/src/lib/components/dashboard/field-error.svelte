<script lang="ts">
	import CircleAlert from '@lucide/svelte/icons/circle-alert';

	/**
	 * The refusal under a form field.
	 *
	 * It is not a live region. The field it belongs to names this element in
	 * `aria-describedby` and takes focus when a submit fails, which reads the
	 * sentence once; `role="alert"` on top of that reads it twice. A refusal
	 * about the form as a whole, which no field can announce, keeps its alert.
	 *
	 * The icon is there so the line is not told apart from a hint by colour
	 * alone.
	 */
	let { id, text }: { id: string; text: string | null | undefined } = $props();
</script>

{#if text}
	<p {id} data-field-error class="flex items-start gap-1 text-xs leading-5 text-destructive">
		<CircleAlert aria-hidden="true" class="mt-1 size-3.5 shrink-0" />
		<span class="min-w-0 break-words">{text}</span>
	</p>
{/if}
