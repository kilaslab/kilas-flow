<script lang="ts">
	import type { TemplatePart, TemplatePiece } from '#lib/workflow-editor/expression-highlight.js';

	/** The pieces of a template in their colours, and nothing between them. */
	let { pieces }: { pieces: readonly TemplatePiece[] } = $props();

	const COLOUR: Record<TemplatePart, string | undefined> = {
		text: undefined,
		brace: 'text-(--kf-accent-text)',
		data: 'text-(--code-keyword)',
		function: 'text-(--code-function)',
		string: 'text-(--code-string)',
		literal: 'text-(--code-number)',
		keyword: 'text-(--code-function)'
	};
</script>

{#each pieces as { part, text }, index (index)}<span class={COLOUR[part]}>{text}</span>{/each}
