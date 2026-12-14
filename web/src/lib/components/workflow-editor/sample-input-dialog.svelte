<script lang="ts">
	import { untrack } from 'svelte';

	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { parseSampleInput } from '#lib/workflow-editor/sample-input.js';

	import CodeEditor from './code-editor.svelte';

	/**
	 * The sample request a manual run of a webhook trigger starts from
	 * (FEAT-bfrkyk). Text that is not one JSON object is refused here, with the
	 * reason, and nothing runs.
	 */
	let {
		open = $bindable(false),
		name,
		initial,
		onRun
	}: {
		open: boolean;
		/** The trigger the run starts from. */
		name: string;
		/** What the editor opens on: the last sample, or the default. */
		initial: string;
		onRun: (text: string, input: Record<string, unknown>) => void;
	} = $props();

	let text = $state('');
	let problem = $state<string | null>(null);

	$effect(() => {
		if (!open) return;
		untrack(() => {
			text = initial;
			problem = null;
		});
	});

	function run(event: SubmitEvent) {
		event.preventDefault();
		const result = parseSampleInput(text);
		if (result.error !== undefined) {
			problem = result.error;
			return;
		}
		onRun(text, result.value);
	}
</script>

<Dialog.Root bind:open>
	<Dialog.Content class="sm:max-w-2xl" aria-describedby="sample-input-description" data-testid="sample-input-dialog">
		<Dialog.Header>
			<Dialog.Title>{m.editor_sample_input_title({ name })}</Dialog.Title>
			<Dialog.Description id="sample-input-description">{m.editor_sample_input_description()}</Dialog.Description>
		</Dialog.Header>
		<form class="grid min-w-0 gap-3" onsubmit={run}>
			<div class="grid min-w-0 gap-2">
				<label for="sample-input-json" class="text-sm font-medium">{m.editor_sample_input_label()}</label>
				{#key name}
					<CodeEditor
						id="sample-input-json"
						value={text}
						language="json"
						label={m.editor_sample_input_label()}
						rows={12}
						onChange={(next) => {
							text = next;
							problem = null;
						}}
					/>
				{/key}
				<p class="text-xs text-muted-foreground">{m.editor_sample_input_hint()}</p>
				{#if problem}<p role="alert" class="text-sm text-destructive" data-testid="sample-input-error">{problem}</p>{/if}
			</div>
			<Dialog.Footer>
				<Button type="button" variant="outline" onclick={() => (open = false)}>{m.workflows_cancel()}</Button>
				<Button type="submit" data-testid="sample-input-run">{m.editor_sample_input_run()}</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
