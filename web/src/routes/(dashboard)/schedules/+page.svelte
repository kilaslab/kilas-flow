<script lang="ts">
	import { onMount } from 'svelte';
	import CalendarClock from '@lucide/svelte/icons/calendar-clock';
	import CircleAlert from '@lucide/svelte/icons/circle-alert';
	import Pencil from '@lucide/svelte/icons/pencil';

	import { message } from '#lib/api/http.js';
	import {
		createSchedule,
		deleteSchedule,
		listSchedules,
		listScheduleTimezones,
		previewSchedule,
		updateSchedule
	} from '#lib/api/generated/schedules/schedules.js';
	import { listWorkflows } from '#lib/api/generated/workflows/workflows.js';
	import type { SchedulePreviewResource, ScheduleResource, WorkflowSummary } from '#lib/api/generated/models/index.js';
	import FieldError from '#lib/components/dashboard/field-error.svelte';
	import ListStates from '#lib/components/dashboard/list-states.svelte';
	import RowActions from '#lib/components/dashboard/row-actions.svelte';
	import SearchSelect from '#lib/components/dashboard/search-select.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { PageHeader } from '#lib/components/ui/page-header/index.js';
	import { StatusBadge } from '#lib/components/ui/status-badge/index.js';
	import { cronFieldCount, DEFAULT_CRON_ZONE, formatRunTime, joinCronZone, splitCronZone } from '#lib/dashboard/cron-fields.js';
	import { DRAIN_PAGE_LIMIT, drainPages, headerCursor, readPage, type CursorPage } from '#lib/dashboard/cursor-page.js';
	import { describedBy, focusFirstInvalid, FormErrors } from '#lib/dashboard/form-errors.svelte.js';
	import { RequestGuard } from '#lib/dashboard/request-guard.js';
	import { RowFocus } from '#lib/dashboard/row-focus.svelte.js';
	import { currentLocale } from '#lib/i18n/locale.svelte.js';
	import * as m from '#lib/paraglide/messages.js';
	import { toast } from 'svelte-sonner';
	import { formatTimestamp } from '#lib/workflow-editor/run-words.js';

	// Both lists are paged by the server, so one request is only the first page
	// of each: the schedules are read to the end before they are shown, and so
	// are the workflows whose names the rows carry and whose picker the form
	// offers — a workflow past the first page would otherwise show as a bare id
	// and be unselectable.
	let rows = $state<ScheduleResource[]>([]);
	let workflows = $state<WorkflowSummary[]>([]);
	let loading = $state(true);
	let listFailure = $state<unknown>(null);
	const listGuard = new RequestGuard();
	const rowFocus = new RowFocus();

	/** One page of the schedule listing: rows from the body, cursor from the header. */
	async function fetchSchedulePage(cursor: string): Promise<CursorPage<ScheduleResource>> {
		const response = await listSchedules({ limit: DRAIN_PAGE_LIMIT, cursor: cursor || undefined });
		if (response.status !== 200) throw new Error(m.schedules_error_list());
		return readPage({ items: response.data, nextCursor: headerCursor(response.headers) });
	}

	/** One page of the workflow listing, read only for the names and the picker. */
	async function fetchWorkflowPage(cursor: string): Promise<CursorPage<WorkflowSummary>> {
		const response = await listWorkflows({ limit: DRAIN_PAGE_LIMIT, cursor: cursor || undefined });
		if (response.status !== 200) throw new Error(m.schedules_error_workflows());
		return readPage({ items: response.data, nextCursor: headerCursor(response.headers) });
	}

	async function loadSchedules() {
		const token = listGuard.start();
		listFailure = null;
		loading = rows.length === 0;
		try {
			// The schedules are what this page is about; the workflow names are
			// read alongside them and failing to get them must not hide the
			// rows, so that half is allowed to come back empty.
			const [schedules, names] = await Promise.all([
				drainPages(fetchSchedulePage),
				drainPages(fetchWorkflowPage).catch(() => [] as WorkflowSummary[])
			]);
			if (!listGuard.holds(token)) return;
			rows = schedules;
			workflows = names;
		} catch (cause) {
			if (!listGuard.holds(token)) return;
			listFailure = cause;
		} finally {
			if (listGuard.holds(token)) loading = false;
		}
	}

	onMount(() => void loadSchedules());

	let editorOpen = $state(false);
	let editing = $state<ScheduleResource | null>(null);
	let workflowID = $state('');
	// The form keeps the expression in two controls: the cron fields, and the
	// zone they are read in. A schedule stores them as one string, the zone as
	// a `TZ=` prefix, which is how the scheduler takes it.
	let cron = $state('0 * * * *');
	let zone = $state(DEFAULT_CRON_ZONE);
	let active = $state(true);
	let saving = $state(false);
	// The form's fields by their path in the request body, which is how the
	// server locates a refusal.
	const errors = new FormErrors(['workflowId', 'cron'] as const);
	let form = $state<HTMLFormElement | null>(null);
	let deleteOpen = $state(false);
	let pendingDelete = $state<ScheduleResource | null>(null);
	let deleting = $state(false);
	let deleteError = $state<string | null>(null);

	const workflowNames = $derived(new Map(workflows.map((workflow) => [workflow.id, workflow.name])));
	const activeWorkflows = $derived(workflows.filter((workflow) => workflow.active));
	// Activated workflows first, since only they can be scheduled; the rest are
	// listed after them, unchoosable and saying why, so a workflow that seems
	// to be missing is explained instead of absent.
	const workflowOptions = $derived(
		[...workflows]
			.sort((left, right) => Number(right.active) - Number(left.active) || left.name.localeCompare(right.name))
			.map((workflow) => ({
				value: workflow.id,
				label: workflow.active ? workflow.name : m.schedules_option_not_activated({ name: workflow.name }),
				disabled: !workflow.active
			}))
	);

	// The zones the server can read a schedule in. Until they arrive, and if
	// they never do, the picker still offers UTC and the schedule's own zone.
	let zones = $state<string[]>([]);
	const zoneOptions = $derived([...new Set([DEFAULT_CRON_ZONE, ...zones, zone])].map((name) => ({ value: name, label: name })));
	async function loadZones() {
		if (zones.length > 0) return;
		try {
			const response = await listScheduleTimezones();
			if (response.status === 200) zones = response.data.timezones ?? [];
		} catch {
			// The picker keeps UTC and the current zone; a save still goes through.
		}
	}

	// What the expression means and when it next runs, as the server's parser
	// reads it: the page computes neither. A refusal is the parser's sentence.
	let preview = $state<SchedulePreviewResource | null>(null);
	let previewError = $state<string | null>(null);
	const previewGuard = new RequestGuard();
	$effect(() => {
		if (!editorOpen) return;
		const expression = joinCronZone(zone, cron);
		const locale = currentLocale();
		const fields = cronFieldCount(expression);
		const token = previewGuard.start();
		if (fields < 5 || fields > 6) {
			preview = null;
			previewError = null;
			return;
		}
		// A short pause, so a request goes out for the expression someone
		// stopped at and not for every key on the way there.
		const timer = setTimeout(async () => {
			try {
				const response = await previewSchedule({ cron: expression, locale });
				if (!previewGuard.holds(token)) return;
				if (response.status !== 200) throw new Error(m.schedules_error_save());
				preview = response.data;
				previewError = null;
			} catch (error) {
				if (!previewGuard.holds(token)) return;
				preview = null;
				previewError = message(error);
			}
		}, 250);
		return () => clearTimeout(timer);
	});

	// What most schedules are, for a reader who does not write cron.
	const PRESETS = [
		{ cron: '0 * * * *', label: m.schedules_preset_hourly },
		{ cron: '0 9 * * *', label: m.schedules_preset_daily },
		{ cron: '0 9 * * 1-5', label: m.schedules_preset_weekdays },
		{ cron: '0 9 * * 1', label: m.schedules_preset_weekly },
		{ cron: '0 9 1 * *', label: m.schedules_preset_monthly }
	];

	/** A pasted `TZ=Area/City ` prefix moves to the zone picker, so the zone is only ever in one place. */
	function onCronInput() {
		errors.clear('cron');
		if (!/^(TZ|CRON_TZ)=\S+\s/.test(cron)) return;
		const split = splitCronZone(cron);
		zone = split.zone;
		cron = split.fields;
	}

	/** A stored run time on the reader's own clock, labelled with its zone. */
	function rowTime(value: string | undefined): string {
		if (!value || new Date(value).getUTCFullYear() <= 1) return formatTimestamp(value);
		return formatRunTime(value);
	}

	/** The reader's own zone: "at 9" means nine where they are, not in UTC. */
	function readerZone(): string {
		return Intl.DateTimeFormat().resolvedOptions().timeZone || DEFAULT_CRON_ZONE;
	}

	function openCreate() {
		editing = null;
		// With one activated workflow there is nothing to choose; with several,
		// the choice is the reader's, not whichever happens to sort first.
		workflowID = activeWorkflows.length === 1 ? activeWorkflows[0].id : '';
		cron = '0 * * * *';
		zone = readerZone();
		active = true;
		errors.reset();
		editorOpen = true;
		void loadZones();
	}

	function workflowName(schedule: ScheduleResource): string {
		return workflowNames.get(schedule.workflowId) ?? schedule.workflowId;
	}

	/** Names a row for its controls: a workflow can have several schedules, so the name alone is not enough. */
	function rowName(schedule: ScheduleResource): string {
		return `${workflowName(schedule)} (${schedule.cron})`;
	}

	/** A row owned by a Schedule Trigger node is edited on the canvas, never
	 * here: editing it here would put the list out of sync with the node. */
	function triggerOwned(schedule: ScheduleResource): boolean {
		return Boolean(schedule.nodeId);
	}

	/** Warns rather than refuses: the scheduler silently pauses schedules of
	 * inactive workflows, so saving Active for one must say it will not run. */
	function inactiveWarning(schedule: ScheduleResource): string | null {
		if (!schedule.active) return null;
		const workflow = workflows.find((candidate) => candidate.id === schedule.workflowId);
		if (workflow && !workflow.active) return m.schedules_inactive_warning();
		return null;
	}

	function openEdit(schedule: ScheduleResource) {
		editing = schedule;
		workflowID = schedule.workflowId;
		({ zone, fields: cron } = splitCronZone(schedule.cron));
		active = schedule.active;
		errors.reset();
		editorOpen = true;
		void loadZones();
	}

	async function save() {
		errors.reset();
		if (!workflowID) errors.set('workflowId', m.schedules_error_choose_workflow());
		// Only the field count is checked here; what each field may hold is the
		// server parser's to say.
		const fields = cronFieldCount(cron);
		if (fields === 0) errors.set('cron', m.schedules_error_cron_required());
		else if (fields < 5 || fields > 6) errors.set('cron', m.schedules_error_cron_fields({ count: fields }));
		if (errors.blocked) {
			void focusFirstInvalid(form);
			return;
		}
		saving = true;
		try {
			const body = { workflowId: workflowID, cron: joinCronZone(zone, cron), active };
			const response = editing ? await updateSchedule(editing.id, body) : await createSchedule(body);
			if (response.status !== 200 && response.status !== 201) throw new Error(m.schedules_error_save());
			await loadSchedules();
			editorOpen = false;
			toast.success(m.schedules_saved_toast());
		} catch (error) {
			errors.fail(error);
		} finally {
			saving = false;
		}
		// After `saving` is cleared: a disabled control cannot take focus.
		if (errors.blocked) void focusFirstInvalid(form);
	}

	function askDelete(schedule: ScheduleResource) {
		if (triggerOwned(schedule)) return;
		pendingDelete = schedule;
		deleteError = null;
		deleteOpen = true;
	}

	async function confirmDelete() {
		if (!pendingDelete || deleting) return;
		const id = pendingDelete.id;
		deleting = true;
		deleteError = null;
		try {
			await deleteSchedule(id);
			const focusNext = rowFocus.leaving(rows.findIndex((row) => row.id === id));
			await loadSchedules();
			focusNext(deleteOpen);
			deleteOpen = false;
			toast.success(m.schedules_deleted_toast());
		} catch (error) {
			deleteError = message(error);
		} finally {
			deleting = false;
		}
	}
</script>

<svelte:head>
	<title>{m.schedules_page_title()}</title>
</svelte:head>

<section class="mx-auto w-full max-w-(--kf-page-max)">
	<PageHeader title={m.nav_schedules()}>
		{#snippet description()}
			<p class="text-xs text-muted-foreground">
				{m.schedules_description()}
			</p>
		{/snippet}
		{#snippet actions()}
			<Button onclick={openCreate} disabled={loading} class="w-full sm:w-auto sm:shrink-0">
				<CalendarClock aria-hidden="true" />
				{m.schedules_new()}
			</Button>
		{/snippet}
	</PageHeader>

	{#if deleteError && !deleteOpen}
		<p role="alert" class="mt-4 rounded-lg border border-destructive/25 bg-destructive/5 px-3 py-1 text-xs text-destructive">{deleteError}</p>
	{/if}

	<div class="mt-4">
		<ListStates
			label={m.nav_schedules()}
			loading={loading}
			failed={listFailure !== null}
			error={listFailure}
			count={rows.length}
			rows={2}
			rowClass="h-(--kf-row-h-2line)"
			onRetry={() => void loadSchedules()}
			emptyIcon={CalendarClock}
			emptyTitle={m.schedules_empty_title()}
			emptyBody={m.schedules_empty_body()}
		>
			<ul bind:this={rowFocus.list} aria-label={m.nav_schedules()} class="divide-y divide-border overflow-hidden rounded-lg border border-border">
				{#each rows as schedule (schedule.id)}
					{@const expression = splitCronZone(schedule.cron)}
					<li class="flex min-h-(--kf-row-h-2line) items-center gap-3 px-3 py-1">
						<div class="min-w-0 flex-1">
							<p class="truncate text-sm font-medium" title={workflowName(schedule)}>{workflowName(schedule)}</p>
							<p class="truncate text-xs text-muted-foreground" title={`${schedule.cron} ${m.schedules_row_timing({ next: rowTime(schedule.nextRunAt), last: rowTime(schedule.lastRunAt) })}`}>
								<code class="font-mono">{expression.fields}</code> {expression.zone}
								{#if schedule.everyWeeks}{m.schedules_row_weeks({ count: schedule.everyWeeks })}
								{:else if schedule.everyDays}{m.schedules_row_days({ count: schedule.everyDays })}
								{:else if schedule.everyMonths}{m.schedules_row_months({ count: schedule.everyMonths })}
								{:else if schedule.everyHours}{m.schedules_row_hours({ count: schedule.everyHours })}
								{:else if schedule.everyMinutes}{m.schedules_row_minutes({ count: schedule.everyMinutes })}{/if}
								{m.schedules_row_timing({ next: rowTime(schedule.nextRunAt), last: rowTime(schedule.lastRunAt) })}
							</p>
							{#if triggerOwned(schedule)}
								<p class="text-2xs text-muted-foreground">{m.schedules_trigger_managed()} <a class="text-(--kf-accent-text) underline underline-offset-2" href={`/app/workflows/${schedule.workflowId}`}>{m.schedules_open_in_editor()}</a>.</p>
							{:else if inactiveWarning(schedule)}
								<p class="text-2xs text-warning" role="note">{inactiveWarning(schedule)}</p>
							{/if}
						</div>
					<StatusBadge
						status={schedule.active ? 'active' : 'paused'}
						label={schedule.active ? m.schedules_active() : m.schedules_paused()}
					/>
						<!-- A trigger's row offers nothing here: the line above says where it
						     is edited. The room stays, so the badges line up. -->
						<span class="flex w-13 shrink-0 justify-end">
							{#if !triggerOwned(schedule)}
								<RowActions
									label={m.common_actions_for({ name: rowName(schedule) })}
									primary={{ icon: Pencil, label: m.schedules_edit_aria({ name: rowName(schedule) }), onclick: () => openEdit(schedule) }}
									actions={[{ label: m.schedules_delete(), destructive: true, onSelect: () => askDelete(schedule) }]}
								/>
							{/if}
						</span>
					</li>
				{/each}
			</ul>
		</ListStates>
	</div>

	<Dialog.Root bind:open={deleteOpen}>
		<Dialog.Content aria-describedby="delete-schedule-description" onCloseAutoFocus={rowFocus.onCloseAutoFocus}>
			<Dialog.Header>
				<Dialog.Title>{m.schedules_delete_title({ name: pendingDelete ? rowName(pendingDelete) : '' })}</Dialog.Title>
				<Dialog.Description id="delete-schedule-description">{m.schedules_delete_description()}</Dialog.Description>
			</Dialog.Header>
			{#if deleteError}<p role="alert" class="text-sm text-destructive">{deleteError}</p>{/if}
			<Dialog.Footer>
				<Button type="button" variant="outline" onclick={() => (deleteOpen = false)} disabled={deleting}>{m.schedules_cancel()}</Button>
				<Button type="button" variant="destructive" onclick={() => void confirmDelete()} disabled={deleting}>{deleting ? m.schedules_deleting() : m.schedules_delete()}</Button>
			</Dialog.Footer>
		</Dialog.Content>
	</Dialog.Root>

	<Dialog.Root bind:open={editorOpen}>
		<Dialog.Content aria-describedby="schedule-form-description">
			<Dialog.Header>
				<Dialog.Title>{editing ? m.schedules_edit_title() : m.schedules_new()}</Dialog.Title>
				<Dialog.Description id="schedule-form-description">
					{m.schedules_form_description()}
				</Dialog.Description>
			</Dialog.Header>
			<!-- novalidate: the form says what is wrong itself, under the field, in
			     the reader's language. -->
			<form bind:this={form} novalidate class="grid gap-4" onsubmit={(event) => { event.preventDefault(); void save(); }}>
				<div class="grid gap-2">
					<label for="schedule-workflow" class="text-sm font-medium">{m.schedules_field_workflow()}</label>
					<SearchSelect
						id="schedule-workflow"
						bind:value={workflowID}
						options={workflowOptions}
						disabled={Boolean(editing)}
						placeholder={m.schedules_workflow_placeholder()}
						emptyText={m.schedules_workflow_no_match()}
						toggleLabel={m.schedules_workflow_toggle()}
						invalid={Boolean(errors.of('workflowId'))}
						describedby={describedBy(errors.of('workflowId') && 'schedule-workflow-error', !editing && activeWorkflows.length === 0 && 'schedule-workflow-hint')}
						onchange={() => errors.clear('workflowId')}
					/>
					<FieldError id="schedule-workflow-error" text={errors.of('workflowId')} />
					{#if !editing && activeWorkflows.length === 0}
						<p id="schedule-workflow-hint" class="text-xs leading-5 text-muted-foreground">{m.schedules_no_active_workflows()}</p>
					{/if}
				</div>
				<div class="grid gap-2">
					<label for="schedule-cron" class="text-sm font-medium">{m.schedules_field_cron()}</label>
					<div role="group" aria-label={m.schedules_presets()} class="flex flex-wrap gap-1" data-testid="schedule-presets">
						{#each PRESETS as preset (preset.cron)}
							<button
								type="button"
								class="rounded-full border px-2 py-1 text-2xs transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-1 {cron.trim() === preset.cron ? 'border-(--kf-selection) bg-(--kf-selection)/10 text-(--kf-accent-text)' : 'border-border text-muted-foreground'}"
								aria-pressed={cron.trim() === preset.cron}
								onclick={() => { cron = preset.cron; errors.clear('cron'); }}
							>{preset.label()}</button>
						{/each}
					</div>
					<Input
						id="schedule-cron"
						bind:value={cron}
						spellcheck={false}
						autocomplete="off"
						class="font-mono"
						aria-invalid={errors.of('cron') ? 'true' : undefined}
						aria-describedby={describedBy(errors.of('cron') && 'schedule-cron-error', 'schedule-cron-hint')}
						oninput={onCronInput}
					/>
					<FieldError id="schedule-cron-error" text={errors.of('cron')} />
					<!-- What the hint promises is what internal/scheduler's parser takes:
					     five fields, or six with seconds first. -->
					<p id="schedule-cron-hint" class="text-xs leading-5 text-muted-foreground">{m.schedules_cron_hint_prefix()} <code class="font-mono">0 9 * * 1-5</code> {m.schedules_cron_hint_suffix()}</p>
				</div>
				<div class="grid gap-2">
					<label for="schedule-timezone" class="text-sm font-medium">{m.schedules_field_timezone()}</label>
					<SearchSelect
						id="schedule-timezone"
						bind:value={zone}
						options={zoneOptions}
						placeholder={m.schedules_timezone_placeholder()}
						emptyText={m.schedules_timezone_no_match()}
						toggleLabel={m.schedules_timezone_toggle()}
					/>
				</div>
				<!-- The server's reading of the expression above. It keeps its height
				     whatever it holds, so the form does not jump as someone types. -->
				<div data-schedule-preview aria-live="polite" class="min-h-28 rounded-lg border border-border bg-muted/40 px-3 py-2 text-xs leading-5">
					<!-- A refusal already shown under the field is not said twice. -->
					{#if previewError && !errors.of('cron')}
						<p class="flex items-start gap-1 text-destructive">
							<CircleAlert aria-hidden="true" class="mt-1 size-3.5 shrink-0" />
							<span class="min-w-0 break-words">{previewError}</span>
						</p>
					{:else if preview && !previewError}
						<p class="text-sm font-medium text-foreground">{preview.description}</p>
						<p class="mt-1 text-muted-foreground">{m.schedules_preview_next()}</p>
						<ol aria-label={m.schedules_preview_next()} class="tabular-nums">
							{#each preview.nextRuns ?? [] as run (run)}
								<li>{formatRunTime(run, preview.timezone)}</li>
							{/each}
						</ol>
					{:else}
						<p class="text-muted-foreground">{m.schedules_preview_pending()}</p>
					{/if}
				</div>
				<label class="flex h-7 items-center gap-2 rounded-md border border-input px-2 text-xs">
					<input type="checkbox" bind:checked={active} />
					<span>{m.schedules_active()}</span>
				</label>
				{#if errors.form}<p role="alert" class="text-sm text-destructive">{errors.form}</p>{/if}
				<Dialog.Footer>
					<Button type="button" variant="outline" onclick={() => (editorOpen = false)} disabled={saving}>{m.schedules_cancel()}</Button>
					<Button type="submit" disabled={saving}>{saving ? m.schedules_saving() : m.schedules_save()}</Button>
				</Dialog.Footer>
			</form>
		</Dialog.Content>
	</Dialog.Root>
</section>
