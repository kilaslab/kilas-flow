<script lang="ts">
	import Replace from '@lucide/svelte/icons/replace';
	import TriangleAlert from '@lucide/svelte/icons/triangle-alert';

	import type { Node } from '#lib/api/generated/models/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { importReason } from '#lib/workflow-editor/import-reasons.svelte.js';
	import { placeholderNotes } from '#lib/workflow-editor/placeholder.js';

	/**
	 * What an import's unsupported placeholder is, in place of its parameters.
	 *
	 * The placeholder's parameters are the capsule the importer keeps so an
	 * export can give n8n its node back: the original type, its version and the
	 * whole original node. Shown as fields they read as settings to fill in,
	 * and a key deleted from the capsule changed what the export restored. So
	 * the panel says what the node was and why it cannot run, offers the way
	 * out, and shows the capsule as text that cannot be edited.
	 *
	 * Why it cannot run and what to use instead are what the importer stored
	 * beside the capsule, from the same table its import report reads. A
	 * placeholder imported before it stored them says only what the capsule
	 * can.
	 */
	let {
		node,
		readOnly = false,
		onReplace,
		suggestedReplacement = null
	}: {
		node: Node;
		readOnly?: boolean;
		/** Opens the node picker to put another node in this one's place. */
		onReplace?: () => void;
		/** The display name of the suggested node, when the picker can offer it first. */
		suggestedReplacement?: string | null;
	} = $props();

	const notes = $derived(placeholderNotes(node));

	// The ids aria-labelledby and aria-describedby name. Not built from the
	// node's id: an imported node keeps n8n's id, which may hold a space, and
	// an id reference is a space-separated list, so it would name two ids that
	// do not exist.
	const uid = $props.id();
	const headingID = `${uid}-heading`;
	const replacementID = `${uid}-replacement`;
	const replaceHintID = `${uid}-replace-hint`;

	const originalType = $derived(typeof node.parameters?.originalType === 'string' && node.parameters.originalType !== '' ? node.parameters.originalType : null);
	const originalVersion = $derived(
		typeof node.parameters?.originalTypeVersion === 'number' || typeof node.parameters?.originalTypeVersion === 'string' ? String(node.parameters.originalTypeVersion) : null
	);
	// The n8n node's own settings are what a reader wants to see; the rest of
	// the capsule (its id, position and type) is already said above.
	const original = $derived.by(() => {
		let capsule = node.parameters?.original;
		// Workflows imported before the capsule was structured keep it as a
		// JSON string; one that does not parse is still shown as it is.
		if (typeof capsule === 'string') {
			if (capsule.trim() === '') return null;
			try {
				capsule = JSON.parse(capsule) as unknown;
			} catch {
				return capsule;
			}
		}
		if (!capsule || typeof capsule !== 'object') return null;
		const parameters = (capsule as Record<string, unknown>).parameters;
		const shown = parameters && typeof parameters === 'object' && Object.keys(parameters).length > 0 ? parameters : capsule;
		return JSON.stringify(shown, null, 2);
	});
</script>

<div class="grid min-w-0 gap-3" data-unsupported-summary>
	<section class="grid gap-2 rounded-lg border border-destructive/25 bg-destructive/5 p-2" aria-labelledby={headingID}>
		<h3 id={headingID} class="flex items-center gap-2 text-xs font-semibold text-destructive">
			<TriangleAlert aria-hidden="true" class="size-3.5 shrink-0" />{m.properties_unsupported_heading()}
		</h3>
		{#if originalType || !notes.reason}
			<p class="text-xs leading-5 wrap-anywhere text-foreground" data-unsupported-origin>
				{#if notes.reason && originalType && originalVersion}
					<!-- The stored reason says why; this line only says what it was. -->
					{m.properties_unsupported_origin({ type: originalType, version: originalVersion })}
				{:else if notes.reason && originalType}
					{m.properties_unsupported_origin_no_version({ type: originalType })}
				{:else if originalType && originalVersion}
					{m.properties_unsupported_summary({ type: originalType, version: originalVersion })}
				{:else if originalType}
					{m.properties_unsupported_summary_no_version({ type: originalType })}
				{:else}
					{m.editor_unsupported_body()}
				{/if}
			</p>
		{/if}
		{#if notes.reason}
			<p class="text-xs leading-5 wrap-anywhere text-foreground" data-unsupported-reason>{importReason(notes.reason)}</p>
		{/if}
		<p class="text-xs leading-5 text-muted-foreground">{m.properties_unsupported_blocks()}</p>
	</section>

	{#if notes.hint}
		<section class="grid gap-1" aria-labelledby={replacementID} data-unsupported-replacement>
			<h3 id={replacementID} class="text-xs font-semibold">{m.properties_unsupported_suggestion_heading()}</h3>
			<p class="text-xs leading-5 wrap-anywhere text-foreground">{importReason(notes.hint)}</p>
		</section>
	{/if}

	{#if onReplace && !readOnly}
		<div class="grid gap-2">
			<Button type="button" variant="default" class="w-fit" data-testid="replace-node" aria-describedby={replaceHintID} onclick={onReplace}>
				<Replace aria-hidden="true" class="size-3.5" />{m.properties_unsupported_replace()}
			</Button>
			<p id={replaceHintID} class="text-2xs leading-4 text-muted-foreground">
				{suggestedReplacement ? m.properties_unsupported_replace_hint_suggested({ name: suggestedReplacement }) : m.properties_unsupported_replace_hint()}
			</p>
		</div>
	{/if}

	{#if original}
		<details class="group grid min-w-0 gap-2" data-unsupported-original>
			<summary class="cursor-pointer text-xs font-medium select-none">{m.properties_unsupported_original()}</summary>
			<p class="mt-2 text-2xs leading-4 text-muted-foreground">{m.properties_unsupported_original_hint()}</p>
			<!-- A scroll box has to take focus, or its overflow cannot be read from
			     the keyboard. -->
			<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
			<pre class="mt-2 max-h-72 overflow-auto rounded-md border border-border bg-muted/40 p-2 font-mono text-2xs leading-4 whitespace-pre" role="region" tabindex="0" aria-label={m.properties_unsupported_original()}>{original}</pre>
		</details>
	{/if}
</div>
