<script lang="ts">
	import { untrack } from 'svelte';

	import { listWorkflows } from '#lib/api/generated/workflows/workflows.js';
	import OptionSelect, { type OptionSelectOption } from '#lib/components/dashboard/option-select.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { DRAIN_PAGE_LIMIT, drainPages, headerCursor, readPage, type CursorPage } from '#lib/dashboard/cursor-page.js';
	import * as m from '#lib/paraglide/messages.js';
	import {
		EMPTY_SETTINGS_FORM,
		errorWorkflowOptions,
		timezoneOptions,
		type SaveDataChoice,
		type SaveFlagChoice,
		type SettingsProblem,
		type WorkflowSettingsForm
	} from '#lib/workflow-editor/workflow-settings.js';

	/**
	 * The workflow's settings the engine honours: its own run budget, the error
	 * workflow, the timezone, and n8n's four settings for which runs are kept. Applying hands the form to the editor, which
	 * writes it into the draft's `settings`; nothing is sent to the server until
	 * the workflow is saved, the same as any other edit on the canvas.
	 */
	let {
		open = $bindable(false),
		workflowId,
		initial,
		onApply
	}: {
		open: boolean;
		/** The workflow being edited, which an error workflow cannot name. */
		workflowId: string;
		/** The form as the draft's settings read now; re-read each time the dialog opens. */
		initial: WorkflowSettingsForm;
		/** Writes the form into the draft; answers what is wrong with it, or null once it took. */
		onApply: (form: WorkflowSettingsForm) => SettingsProblem | null;
	} = $props();

	let form = $state<WorkflowSettingsForm>({ ...EMPTY_SETTINGS_FORM });
	let problem = $state<SettingsProblem | null>(null);
	let workflows = $state<{ id: string; name: string }[]>([]);
	let loadingWorkflows = $state(false);
	let listFailed = $state(false);

	// The runtime's own zone list; absent on a runtime without
	// Intl.supportedValuesOf, where the select still offers UTC and the stored zone.
	const supportedZones: string[] = (() => {
		try {
			return Intl.supportedValuesOf('timeZone');
		} catch {
			return [];
		}
	})();
	const zones = $derived(timezoneOptions(supportedZones, form.timezone));
	const errorOptions = $derived(errorWorkflowOptions(workflows, workflowId, form.errorWorkflow));
	const errorChoices = $derived<OptionSelectOption[]>([
		{ value: '', label: loadingWorkflows ? m.editor_settings_error_workflow_loading() : m.editor_settings_error_workflow_none() },
		...errorOptions.map((option) => ({ value: option.id, label: option.missing ? m.editor_settings_error_workflow_missing({ id: option.id }) : option.name }))
	]);
	const zoneChoices = $derived<OptionSelectOption[]>([{ value: '', label: m.editor_settings_timezone_default() }, ...zones.map((zone) => ({ value: zone, label: zone }))]);
	// Each list is shared by the two rows of its kind.
	const saveDataChoices = $derived<OptionSelectOption<SaveDataChoice>[]>([
		{ value: '', label: m.editor_settings_save_default() },
		{ value: 'all', label: m.editor_settings_save_yes() },
		{ value: 'none', label: m.editor_settings_save_no() }
	]);
	const saveFlagChoices = $derived<OptionSelectOption<SaveFlagChoice>[]>([
		{ value: '', label: m.editor_settings_save_default() },
		{ value: 'true', label: m.editor_settings_save_yes() },
		{ value: 'false', label: m.editor_settings_save_no() }
	]);

	async function fetchPage(cursor: string): Promise<CursorPage<{ id: string; name: string }>> {
		const response = await listWorkflows({ limit: DRAIN_PAGE_LIMIT, cursor: cursor || undefined });
		if (response.status !== 200) throw new Error(m.editor_settings_unexpected_list());
		return readPage({ items: response.data, nextCursor: headerCursor(response.headers) });
	}

	async function loadWorkflows() {
		loadingWorkflows = true;
		listFailed = false;
		try {
			workflows = await drainPages(fetchPage);
		} catch {
			listFailed = true;
		} finally {
			loadingWorkflows = false;
		}
	}

	// Each opening starts from what the draft holds now, so a cancelled edit
	// leaves nothing behind in the form.
	$effect(() => {
		if (!open) return;
		untrack(() => {
			form = { ...initial };
			problem = null;
			void loadWorkflows();
		});
	});

	function apply(event: SubmitEvent) {
		event.preventDefault();
		problem = onApply({ ...form });
		if (problem === null) open = false;
	}

	// The styled select's trigger (FEAT-f3hx3a) at the dialog's text size and
	// full width; its height, border, hover and focus ring are its own.
	const selectClass = 'w-full text-sm';
</script>

<Dialog.Root bind:open>
	<Dialog.Content aria-describedby="workflow-settings-description" data-testid="workflow-settings-dialog">
		<Dialog.Header>
			<Dialog.Title>{m.editor_settings_title()}</Dialog.Title>
			<Dialog.Description id="workflow-settings-description">{m.editor_settings_description()}</Dialog.Description>
		</Dialog.Header>
		<form class="grid gap-4" onsubmit={apply}>
			<div class="grid gap-2">
				<label for="workflow-setting-timeout" class="text-sm font-medium">{m.editor_settings_timeout_label()}</label>
				<Input
					id="workflow-setting-timeout"
					type="text"
					inputmode="decimal"
					bind:value={form.timeoutSeconds}
					disabled={form.noTimeout}
					placeholder={m.editor_settings_timeout_placeholder()}
					aria-describedby="workflow-setting-timeout-hint"
					aria-invalid={problem === 'timeout'}
				/>
				<label class="flex items-center gap-2 text-sm">
					<input type="checkbox" bind:checked={form.noTimeout} class="size-4 shrink-0 accent-primary focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring" />
					{m.editor_settings_no_timeout()}
				</label>
				<p id="workflow-setting-timeout-hint" class="text-xs text-muted-foreground">{m.editor_settings_timeout_hint()}</p>
				{#if problem === 'timeout'}<p role="alert" class="text-sm text-destructive">{m.editor_settings_timeout_invalid()}</p>{/if}
			</div>

			{#if initial.oldTexts}
				<div class="grid gap-2">
					<label class="flex items-center gap-2 text-sm">
						<input type="checkbox" bind:checked={form.oldTexts} aria-describedby="workflow-setting-old-texts-hint" class="size-4 shrink-0 accent-primary focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring" />
						{m.editor_settings_old_texts()}
					</label>
					<p id="workflow-setting-old-texts-hint" class="text-xs text-muted-foreground">{m.editor_settings_old_texts_hint()}</p>
				</div>
			{/if}

			<div class="grid gap-2">
				<label for="workflow-setting-error-workflow" class="text-sm font-medium">{m.editor_settings_error_workflow_label()}</label>
				<OptionSelect id="workflow-setting-error-workflow" bind:value={form.errorWorkflow} options={errorChoices} aria-describedby="workflow-setting-error-workflow-hint" class={selectClass} />
				<p id="workflow-setting-error-workflow-hint" class="text-xs text-muted-foreground">{m.editor_settings_error_workflow_hint()}</p>
				{#if listFailed}<p role="alert" class="text-sm text-destructive">{m.editor_settings_error_workflow_failed()}</p>{/if}
			</div>

			<div class="grid gap-2">
				<label for="workflow-setting-timezone" class="text-sm font-medium">{m.editor_settings_timezone_label()}</label>
				<OptionSelect id="workflow-setting-timezone" bind:value={form.timezone} options={zoneChoices} aria-describedby="workflow-setting-timezone-hint" class={selectClass} />
				<p id="workflow-setting-timezone-hint" class="text-xs text-muted-foreground">{m.editor_settings_timezone_hint()}</p>
			</div>

			<fieldset class="grid gap-2" aria-describedby="workflow-setting-saving-hint">
				<legend class="mb-2 text-sm font-medium">{m.editor_settings_saving_legend()}</legend>
				{#each [{ field: 'saveError', label: m.editor_settings_save_error_label() }, { field: 'saveSuccess', label: m.editor_settings_save_success_label() }] as const as row (row.field)}
					<div class="grid grid-cols-[1fr_minmax(0,12rem)] items-center gap-2">
						<label for="workflow-setting-{row.field}" class="text-sm">{row.label}</label>
						<OptionSelect id="workflow-setting-{row.field}" bind:value={form[row.field]} options={saveDataChoices} class={selectClass} />
					</div>
				{/each}
				{#each [{ field: 'saveManual', label: m.editor_settings_save_manual_label() }, { field: 'saveProgress', label: m.editor_settings_save_progress_label() }] as const as row (row.field)}
					<div class="grid grid-cols-[1fr_minmax(0,12rem)] items-center gap-2">
						<label for="workflow-setting-{row.field}" class="text-sm">{row.label}</label>
						<OptionSelect id="workflow-setting-{row.field}" bind:value={form[row.field]} options={saveFlagChoices} class={selectClass} />
					</div>
				{/each}
				<p id="workflow-setting-saving-hint" class="text-xs text-muted-foreground">{m.editor_settings_saving_hint()}</p>
			</fieldset>

			<Dialog.Footer>
				<Button type="button" variant="outline" onclick={() => (open = false)}>{m.workflows_cancel()}</Button>
				<Button type="submit">{m.editor_settings_apply()}</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
