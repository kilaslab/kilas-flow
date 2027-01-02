<script lang="ts">
	import { tick, untrack } from 'svelte';
	import SquareArrowOutUpRight from '@lucide/svelte/icons/square-arrow-out-up-right';

	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { dateLocale } from '#lib/i18n/date-locale.js';
	import * as m from '#lib/paraglide/messages.js';
	import { answersFrom, submissionItem, type FormAnswers, type FormSampleField } from '#lib/workflow-editor/form-sample.js';
	import { parseSampleInput } from '#lib/workflow-editor/sample-input.js';

	import CodeEditor from './code-editor.svelte';
	import FormSampleFields from './form-sample-fields.svelte';
	import ListenForRequest from './listen-for-request.svelte';

	/**
	 * The sample request a manual run of a webhook trigger starts from
	 * (FEAT-bfrkyk). A Form trigger asks its own questions, with an example
	 * answer in each; the same submission can be written as JSON instead. Text
	 * that is not one JSON object is refused here, with the reason, and
	 * nothing runs.
	 */
	let {
		open = $bindable(false),
		name,
		initial,
		form = null,
		listen = null,
		onRun
	}: {
		open: boolean;
		/** The trigger the run starts from. */
		name: string;
		/** What the editor opens on: the last sample, or the default. Undefined for a form never tried. */
		initial: string | undefined;
		/** The form's questions, when the trigger is one, and its public page: `url` once saved, answering while `live`. */
		form?: { fields: FormSampleField[]; url: string | null; live: boolean } | null;
		/** Set while the trigger can wait for one real request: its workflow is saved and not active. */
		listen?: { workflowId: string; nodeId: string; onPrepare: () => Promise<boolean> } | null;
		onRun: (text: string, input: Record<string, unknown>) => void;
	} = $props();

	let text = $state('');
	let problem = $state<string | null>(null);
	let asJson = $state(false);
	let answers = $state.raw<FormAnswers>({});
	let missing = $state<string[]>([]);
	let element = $state<HTMLFormElement>();
	/** Said over the sample once it is a request that really came. */
	let arrived = $state<string | null>(null);

	function take(request: unknown, files: number) {
		text = pretty(request);
		problem = null;
		const time = new Intl.DateTimeFormat(dateLocale(), { hour: '2-digit', minute: '2-digit' }).format(new Date());
		arrived = files > 0 ? `${m.editor_listen_got({ time })} ${m.editor_listen_files()}` : m.editor_listen_got({ time });
	}

	$effect(() => {
		if (!open) return;
		untrack(() => {
			text = initial ?? '';
			problem = null;
			arrived = null;
			asJson = false;
			missing = [];
			if (form) answers = answersFrom(form.fields, initial);
		});
	});

	const asForm = $derived(form !== null && !asJson);
	const pretty = (value: unknown) => JSON.stringify(value, null, 2);

	function switchView() {
		if (!form) return;
		if (asJson) answers = answersFrom(form.fields, text);
		else text = pretty(submissionItem(form.fields, answers));
		problem = null;
		missing = [];
		asJson = !asJson;
	}

	function run(event: SubmitEvent) {
		event.preventDefault();
		if (form && !asJson) {
			missing = form.fields.filter((field) => field.required && field.kind !== 'file' && (answers[field.label] ?? '').toString().trim() === '').map((field) => field.label);
			if (missing.length > 0) {
				void tick().then(() => element?.querySelector<HTMLElement>('[aria-invalid="true"]:is(input, textarea, button), [aria-invalid="true"] button')?.focus());
				return;
			}
			const item = submissionItem(form.fields, answers);
			onRun(pretty(item), item);
			return;
		}
		const result = parseSampleInput(text);
		if (result.error !== undefined) {
			problem = result.error;
			return;
		}
		onRun(text, result.value);
	}
</script>

<Dialog.Root bind:open>
	<Dialog.Content size={asForm ? 'md' : 'lg'} aria-describedby="sample-input-description" data-testid="sample-input-dialog">
		<Dialog.Header>
			<Dialog.Title>{form ? m.editor_form_test_title({ name }) : m.editor_sample_input_title({ name })}</Dialog.Title>
			<Dialog.Description id="sample-input-description">{form ? m.editor_form_test_description() : m.editor_sample_input_description()}</Dialog.Description>
		</Dialog.Header>
		<form bind:this={element} novalidate class="grid min-w-0 gap-4" onsubmit={run}>
			{#if form && !asJson}
				<FormSampleFields fields={form.fields} bind:answers {missing} />
			{:else}
				{#if listen && !form}<ListenForRequest {...listen} onRequest={take} />{/if}
				<div class="grid min-w-0 gap-2">
					{#if arrived}<p role="status" class="text-xs text-success" data-testid="sample-input-arrived">{arrived}</p>{/if}
					<label for="sample-input-json" class="text-sm font-medium">{form ? m.editor_form_test_json_label() : m.editor_sample_input_label()}</label>
					{#key name}
						<CodeEditor
							id="sample-input-json"
							value={text}
							language="json"
							label={form ? m.editor_form_test_json_label() : m.editor_sample_input_label()}
							rows={12}
							onChange={(next) => {
								text = next;
								problem = null;
							}}
						/>
					{/key}
					{#if !form}<p class="text-xs text-muted-foreground">{m.editor_sample_input_hint()}</p>{/if}
					{#if problem}<p role="alert" class="text-sm text-destructive" data-testid="sample-input-error">{problem}</p>{/if}
				</div>
			{/if}
			{#if form}
				<div class="flex flex-wrap items-center gap-x-4 gap-y-2 text-xs text-muted-foreground">
					<button type="button" class="rounded-sm underline underline-offset-2 hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2" onclick={switchView}>{asJson ? m.editor_form_test_as_form() : m.editor_form_test_as_json()}</button>
					{#if form.url && form.live}
						<a href={form.url} target="_blank" rel="noopener" class="inline-flex items-center gap-1 rounded-sm underline underline-offset-2 hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2">{m.editor_form_test_open()}<SquareArrowOutUpRight aria-hidden="true" class="size-3.5" /><span class="sr-only"> ({m.editor_view_execution_new_tab()})</span></a>
					{:else}
						<span>{m.editor_form_test_not_live()}</span>
					{/if}
				</div>
			{/if}
			<Dialog.Footer>
				<Button type="button" variant="outline" onclick={() => (open = false)}>{m.workflows_cancel()}</Button>
				<Button type="submit" data-testid="sample-input-run">{asForm ? m.editor_form_test_run() : m.editor_sample_input_run()}</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
