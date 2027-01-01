<script lang="ts">
	import { SvelteSet } from 'svelte/reactivity';
	import { useQueryClient } from '@tanstack/svelte-query';
	import { goto, preloadCode } from '$app/navigation';
	import { page as route } from '$app/state';
	import { onMount, tick } from 'svelte';
	import FilePlus2 from '@lucide/svelte/icons/file-plus-2';
	import PlugZap from '@lucide/svelte/icons/plug-zap';

	import { message } from '#lib/api/http.js';
	import { activateWorkflow, deactivateWorkflow } from '#lib/api/generated/workflow-lifecycle/workflow-lifecycle.js';
	import {
		createWorkflow,
		deleteWorkflow,
		getWorkflow,
		listWorkflows,
		updateWorkflow
	} from '#lib/api/generated/workflows/workflows.js';
	import type { WorkflowDocumentInput, WorkflowSummary } from '#lib/api/generated/models/index.js';
	import FieldError from '#lib/components/dashboard/field-error.svelte';
	import OptionSelect, { type OptionSelectOption } from '#lib/components/dashboard/option-select.svelte';
	import ListStates from '#lib/components/dashboard/list-states.svelte';
	import RowActions from '#lib/components/dashboard/row-actions.svelte';
	import WorkflowTagChips from '#lib/components/dashboard/workflow-tag-chips.svelte';
	import ActivationNotices from '#lib/components/workflow-editor/activation-notices.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { PageHeader } from '#lib/components/ui/page-header/index.js';
	import { cacheWorkflow, forgetWorkflow } from '#lib/workflow-editor/workflow-cache.js';
	import { activationFailure, activationNotices, dismissNotice, type ActivationNoticeView } from '#lib/workflow-editor/activation.js';
	import {
		buildWorkflowListSearch,
		defaultWorkflowListQuery,
		duplicatedWorkflowInput,
		duplicateName,
		filterWorkflows,
		MAX_TAG_LENGTH,
		MAX_TAGS,
		pageWorkflows,
		parseTagInput,
		parseWorkflowListQuery,
		renamedWorkflowInput,
		tagProblemMessage,
		WORKFLOWS_PER_PAGE,
		workflowCountLabel,
		workflowTagOptions,
		type WorkflowActiveFilter,
		type WorkflowSort
	} from '#lib/dashboard/workflow-list.js';
	import { inAnyOrder } from '#lib/dashboard/bulk-activate.js';
	import { deleteEach } from '#lib/dashboard/bulk-delete.js';
	import { DRAIN_PAGE_LIMIT, drainPages, headerCursor, readPage, type CursorPage } from '#lib/dashboard/cursor-page.js';
	import { describedBy, focusFirstInvalid, FormErrors } from '#lib/dashboard/form-errors.svelte.js';
	import { RequestGuard } from '#lib/dashboard/request-guard.js';
	import { RowFocus } from '#lib/dashboard/row-focus.svelte.js';
	import { exactly, when } from '#lib/dashboard/when.js';
	import type { SampleWorkflow } from '#lib/dashboard/sample-workflows.js';
	import { toast } from 'svelte-sonner';
	import { cn } from '#lib/utils.js';
	import * as m from '#lib/paraglide/messages.js';
	import ImportDialog from './import-dialog.svelte';
	import SampleWorkflows from './sample-workflows.svelte';

	// The editor opens a workflow from this cache, so what is changed here has
	// to reach it: it showed the old name, and "Inactive" over a live workflow.
	const queryClient = useQueryClient();

	// The list is paged by the server, and the search, filter, sort and page
	// controls below work over what the page holds — so the whole list is read
	// before any of them is offered. A single request would be the first page of
	// 100 and would under-count the heading and hide every row past it.
	let allRows = $state<WorkflowSummary[]>([]);
	let loading = $state(true);
	// The rejection itself rather than its text: message() is applied once, at the
	// shell, so this page holds no opinion about how a failure is worded.
	let listFailure = $state<unknown>(null);
	const listGuard = new RequestGuard();
	const rowFocus = new RowFocus();

	/** One page of the workflow listing: rows from the body, cursor from the header. */
	async function fetchWorkflowPage(cursor: string): Promise<CursorPage<WorkflowSummary>> {
		const response = await listWorkflows({ limit: DRAIN_PAGE_LIMIT, cursor: cursor || undefined });
		if (response.status !== 200) throw new Error(m.workflows_unexpected_workflow_list());
		return readPage({ items: response.data, nextCursor: headerCursor(response.headers) });
	}

	async function loadWorkflows() {
		const token = listGuard.start();
		listFailure = null;
		// Rows already on screen stay while a reload runs, exactly as a refetch
		// behaved: only the first load has nothing to show instead of a skeleton.
		loading = allRows.length === 0;
		try {
			const rows = await drainPages(fetchWorkflowPage);
			if (!listGuard.holds(token)) return;
			allRows = rows;
		} catch (cause) {
			if (!listGuard.holds(token)) return;
			listFailure = cause;
		} finally {
			if (listGuard.holds(token)) loading = false;
		}
	}

	onMount(() => void loadWorkflows());

	// Search, filter, sort and page live in the URL (?q=&active=&sort=&page=&tag=)
	// so a narrowed view survives reload and can be linked. Writes use
	// replaceState: a filter keystroke is not a navigation.
	const initialQuery = parseWorkflowListQuery(route.url.search);
	let search = $state(initialQuery.search);
	let activeFilter = $state(initialQuery.active);
	let sort = $state(initialQuery.sort);
	let listPage = $state(initialQuery.page);
	// Lower-cased: the select's option values are the tags' lower-case keys, so a
	// link written as ?tag=PROD still selects the "Prod" option.
	let tagFilter = $state(initialQuery.tag.toLowerCase());
	let selected = $state<Set<string>>(new Set());

	let createOpen = $state(false);
	let name = $state('');
	// The create and rename dialogs name their fields by the path in the
	// request body, which is how the server locates a refusal.
	const createErrors = new FormErrors(['name'] as const);
	let createForm = $state<HTMLFormElement | null>(null);
	let creating = $state(false);
	let sampleBusyKey = $state<string | null>(null);
	let sampleError = $state<string | null>(null);
	/** The rows whose switch is being saved. Each waits only for its own answer. */
	const toggling = new SvelteSet<string>();
	let notices = $state<ActivationNoticeView[]>([]);
	// Names the workflow the notices below belong to. On a list, "the trigger
	// node" is not enough to find the thing that needs configuring.
	let noticesFor = $state<string | null>(null);
	let activationError = $state<string | null>(null);
	let rowError = $state<{ id: string; text: string } | null>(null);
	let rowBusyID = $state<string | null>(null);
	let renameOpen = $state(false);
	let renaming = $state<WorkflowSummary | null>(null);
	let renameName = $state('');
	const renameErrors = new FormErrors(['name', 'tags'] as const);
	let renameForm = $state<HTMLFormElement | null>(null);
	let renameTags = $state('');
	// The field as it was filled in when the dialog opened, to tell whether the
	// user touched it: an untouched field sends the tags read at save time.
	let renameTagsAtOpen = '';
	let deleteOpen = $state(false);
	let deleting = $state<WorkflowSummary | null>(null);
	let deleteError = $state<string | null>(null);
	let bulkBusy = $state(false);
	let bulkError = $state<string | null>(null);
	let bulkDeleteOpen = $state(false);
	// What the bulk delete dialog names and will delete, fixed when it opens.
	let bulkTarget = $state<{ ids: string[]; active: number; preview: string }>({ ids: [], active: 0, preview: '' });
	let bulkDeleteError = $state<string | null>(null);

	// Read from the drained list rather than through a query object: the rows
	// are also used inside a snippet, where the `!isPending && !isError`
	// narrowing that made `.data` non-optional no longer reaches.
	const filtered = $derived(filterWorkflows(allRows, { search, active: activeFilter, sort, tag: tagFilter }));
	// Each tag in the workspace once, plus the one in the URL when no row has it
	// any more, so the select never shows a blank for a link it was given.
	const tagOptions = $derived.by(() => {
		const options = workflowTagOptions(allRows);
		const known = options.some((tag) => tag.toLowerCase() === tagFilter);
		return tagFilter && !known ? [...options, tagFilter] : options;
	});
	const activeOptions = $derived<OptionSelectOption<WorkflowActiveFilter>[]>([
		{ value: 'all', label: m.workflows_state_all() },
		{ value: 'active', label: m.workflows_state_active() },
		{ value: 'draft', label: m.workflows_state_draft() }
	]);
	// The option values are the tags' lower-case keys; the label keeps the case
	// the workspace wrote them in.
	const tagSelectOptions = $derived<OptionSelectOption[]>([
		{ value: '', label: m.workflows_tag_filter_all() },
		...tagOptions.map((tag) => ({ value: tag.toLowerCase(), label: tag }))
	]);
	const sortOptions = $derived<OptionSelectOption<WorkflowSort>[]>([
		{ value: 'updated', label: m.workflows_sort_updated() },
		{ value: 'created', label: m.workflows_sort_created() },
		{ value: 'name', label: m.workflows_sort_name() }
	]);
	const paged = $derived(pageWorkflows(filtered, listPage));
	// A delete on the last page clamps to the page that still has rows,
	// rather than stranding the user on an empty numbered page.
	const rows = $derived(paged.rows);
	const totalPages = $derived(paged.pages);
	const currentPage = $derived(paged.page);

	$effect(() => {
		const query = { search, active: activeFilter, sort, page: listPage, tag: tagFilter };
		const searchText = buildWorkflowListSearch(query);
		const current = route.url.search.startsWith('?') ? route.url.search.slice(1) : route.url.search;
		if (searchText !== current) {
			void goto(`/app/workflows${searchText ? `?${searchText}` : ''}`, { replace: true, reset: false });
		}
	});

	function resetCreateDialog() {
		name = '';
		createErrors.reset();
	}

	// The editor's own files, asked for as soon as somebody is about to need
	// them: naming the workflow takes about as long as they do.
	const warmEditor = () => void preloadCode('/(dashboard)/app/workflows/[id]').catch(() => {});
	$effect(() => {
		if (createOpen) warmEditor();
	});

	async function createNewWorkflow() {
		const trimmedName = name.trim();
		createErrors.reset();
		if (!trimmedName) {
			createErrors.set('name', m.workflows_error_name_required());
			void focusFirstInvalid(createForm);
			return;
		}

		creating = true;
		try {
			const document: WorkflowDocumentInput = {
				schemaVersion: 1,
				name: trimmedName,
				nodes: [],
				connections: [],
				settings: {}
			};
			const response = await createWorkflow(document);
			if (response.status !== 201) throw new Error(m.workflows_unexpected_workflow_create());
			// The dialog stays, busy, until the editor is there: on a slow
			// connection it would otherwise close on a list where nothing
			// happened. Leaving the page takes it away.
			await goto(`/app/workflows/${response.data.id}`);
		} catch (error) {
			createErrors.fail(error);
		} finally {
			creating = false;
		}
		// After `creating` is cleared: a disabled control cannot take focus.
		if (createErrors.blocked) void focusFirstInvalid(createForm);
	}

	/** "Use this" on a sample: the stored document becomes the user's own draft, opened in the editor. */
	async function useSample(sample: SampleWorkflow) {
		if (sampleBusyKey) return;
		sampleBusyKey = sample.key;
		sampleError = null;
		warmEditor();
		try {
			const response = await createWorkflow(sample.document);
			if (response.status !== 201) throw new Error(m.workflows_unexpected_workflow_create());
			await goto(`/app/workflows/${response.data.id}`);
		} catch (error) {
			sampleError = message(error);
		} finally {
			sampleBusyKey = null;
		}
	}

	async function toggleActivation(workflow: WorkflowSummary) {
		if (toggling.has(workflow.id)) return;
		toggling.add(workflow.id);
		activationError = null;
		rowError = null;
		// The previous workflow's notices are about a workflow the user has
		// stopped looking at; carrying them under a new heading would attribute
		// them to the wrong trigger.
		notices = [];
		noticesFor = null;
		try {
			if (workflow.active) {
				const response = await deactivateWorkflow(workflow.id);
				if (response.status !== 200) throw new Error(m.workflows_unexpected_workflow_deactivate());
				cacheWorkflow(queryClient, response.data);
				toast.success(m.workflows_deactivated_toast({ name: workflow.name }));
			} else {
				const response = await activateWorkflow(workflow.id);
				if (response.status !== 200) throw new Error(m.workflows_unexpected_workflow_activate());
				cacheWorkflow(queryClient, response.data);
				notices = activationNotices(response.data.notices, response.data.latestVersion.document.nodes);
				noticesFor = response.data.name;
				toast.success(m.workflows_activated_toast({ name: workflow.name }));
			}
			// In place, under the time it had: re-sorting the list by "recently
			// updated" would move the row out from under the pointer.
			allRows = allRows.map((row) => (row.id === workflow.id ? { ...row, active: !workflow.active } : row));
		} catch (error) {
			// At the row, not only at the top: a row below the fold whose
			// button briefly spins and returns looks like it did nothing.
			rowError = { id: workflow.id, text: activationFailure(error) };
			activationError = `${workflow.name} — ${activationFailure(error)}`;
			// The row is what says whether a workflow is live, so after a failure
			// it is read again: one the server rolled back must not go on claiming
			// otherwise.
			forgetWorkflow(queryClient, workflow.id);
			await loadWorkflows();
		} finally {
			toggling.delete(workflow.id);
		}
	}

	function askRename(workflow: WorkflowSummary) {
		renaming = workflow;
		renameName = workflow.name;
		renameTags = (workflow.tags ?? []).join(', ');
		renameTagsAtOpen = renameTags;
		renameErrors.reset();
		renameOpen = true;
	}

	async function confirmRename() {
		if (!renaming || rowBusyID) return;
		const trimmed = renameName.trim();
		renameErrors.reset();
		if (!trimmed) renameErrors.set('name', m.workflows_error_name_required());
		else if (trimmed.length > 255) renameErrors.set('name', m.workflows_error_name_too_long());
		const tagsEdited = renameTags !== renameTagsAtOpen;
		const parsedTags = parseTagInput(renameTags);
		if (tagsEdited && parsedTags.problem) renameErrors.set('tags', tagProblemMessage(parsedTags.problem));
		if (renameErrors.blocked) {
			void focusFirstInvalid(renameForm);
			return;
		}
		rowBusyID = renaming.id;
		try {
			// Rename goes through the draft save: the document carries the
			// name and the tags, and PUT appends the renamed revision.
			const current = await getWorkflow(renaming.id);
			if (current.status !== 200) throw new Error(m.workflows_unexpected_workflow());
			const document = current.data.latestVersion.document;
			const response = await updateWorkflow(
				renaming.id,
				renamedWorkflowInput(document, trimmed, tagsEdited ? parsedTags.tags : null)
			);
			if (response.status !== 200) throw new Error(m.workflows_unexpected_workflow_rename());
			cacheWorkflow(queryClient, response.data);
			await loadWorkflows();
			renameOpen = false;
			renaming = null;
			toast.success(m.workflows_renamed_toast({ name: trimmed }));
		} catch (error) {
			renameErrors.fail(error);
		} finally {
			rowBusyID = null;
		}
		if (renameErrors.blocked) void focusFirstInvalid(renameForm);
	}

	async function duplicate(workflow: WorkflowSummary) {
		if (rowBusyID) return;
		rowBusyID = workflow.id;
		rowError = null;
		try {
			const current = await getWorkflow(workflow.id);
			if (current.status !== 200) throw new Error(m.workflows_unexpected_workflow());
			const document = current.data.latestVersion.document;
			const taken = new Set(allRows.map((entry) => entry.name));
			const response = await createWorkflow(duplicatedWorkflowInput(document, duplicateName(workflow.name, taken)));
			if (response.status !== 201) throw new Error(m.workflows_unexpected_workflow_duplicate());
			await loadWorkflows();
			await goto(`/app/workflows/${response.data.id}`);
		} catch (error) {
			rowError = { id: workflow.id, text: message(error) };
		} finally {
			rowBusyID = null;
		}
	}

	function askDelete(workflow: WorkflowSummary) {
		deleting = workflow;
		deleteError = null;
		deleteOpen = true;
	}

	async function confirmDelete() {
		if (!deleting || rowBusyID) return;
		rowBusyID = deleting.id;
		deleteError = null;
		try {
			const { id, name } = deleting;
			const response = await deleteWorkflow(id);
			if (response.status !== 204 && response.status !== 200) throw new Error(m.workflows_unexpected_workflow_delete());
			selected = new Set([...selected].filter((entry) => entry !== id));
			// The list's first child is its header, so row 0 is its second.
			const focusNext = rowFocus.leaving(rows.findIndex((row) => row.id === id) + 1);
			await loadWorkflows();
			focusNext(deleteOpen);
			deleteOpen = false;
			deleting = null;
			toast.success(m.workflows_deleted_toast({ name }));
		} catch (error) {
			deleteError = message(error);
		} finally {
			rowBusyID = null;
		}
	}

	async function bulkSetActive(active: boolean) {
		if (bulkBusy || selected.size === 0) return;
		bulkBusy = true;
		bulkError = null;
		try {
			const count = selected.size;
			await inAnyOrder([...selected], async (id) => {
				forgetWorkflow(queryClient, id);
				const response = active ? await activateWorkflow(id) : await deactivateWorkflow(id);
				if (response.status !== 200) throw new Error(
					active ? m.workflows_unexpected_bulk_activate() : m.workflows_unexpected_bulk_deactivate()
				);
			});
			clearSelection();
			await loadWorkflows();
			if (active) toast.success(count === 1 ? m.workflows_bulk_activated_one_toast() : m.workflows_bulk_activated_toast({ count }));
			else toast.success(count === 1 ? m.workflows_bulk_deactivated_one_toast() : m.workflows_bulk_deactivated_toast({ count }));
		} catch (error) {
			bulkError = message(error);
			// Some may have changed before it stopped.
			void loadWorkflows();
		} finally {
			bulkBusy = false;
		}
	}

	function askBulkDelete() {
		// Read from the list: a ticked workflow that is gone from it, deleted in
		// another tab, is not counted or named. In the order the list shows, and
		// ticked rows a filter hides since are among them: they go as well.
		const ticked = allRows.filter((entry) => selected.has(entry.id));
		const chosen = filterWorkflows(ticked, { search: '', active: 'all', sort, tag: '' });
		if (bulkBusy || chosen.length === 0) return;
		const names = chosen.slice(0, 3).map((entry) => entry.name).join(', ');
		bulkTarget = {
			ids: chosen.map((entry) => entry.id),
			active: chosen.filter((entry) => entry.active).length,
			preview: chosen.length > 3 ? `${names} ${m.workflows_and_more({ count: chosen.length - 3 })}` : names
		};
		bulkError = null;
		bulkDeleteError = null;
		bulkDeleteOpen = true;
	}

	async function confirmBulkDelete() {
		if (bulkBusy || bulkTarget.ids.length === 0) return;
		bulkBusy = true;
		bulkDeleteError = null;
		const result = await deleteEach(bulkTarget.ids, deleteWorkflow);
		if (result.deleted.length === 0) {
			// Nothing went, so the dialog still describes what would: it keeps
			// the reason and stays for another try.
			bulkDeleteError = result.firstFailure;
			bulkBusy = false;
			return;
		}
		const gone = new Set(result.deleted);
		const count = gone.size;
		// The list's first child is its header, so row 0 is its second.
		const focusNext = rowFocus.leaving(rows.findIndex((row) => gone.has(row.id)) + 1);
		selected = result.failed === 0 ? new Set() : new Set([...selected].filter((id) => !gone.has(id)));
		await loadWorkflows();
		bulkBusy = false;
		// What could not be deleted stays selected, and so does the button that
		// opened the dialog: focus goes back to it by itself.
		if (result.failed === 0) focusNext(bulkDeleteOpen);
		bulkDeleteOpen = false;
		if (result.failed === 0) toast.success(count === 1 ? m.workflows_bulk_deleted_one_toast() : m.workflows_bulk_deleted_toast({ count }));
		else bulkError = m.workflows_bulk_delete_partial({ deleted: count, failed: result.failed, message: result.firstFailure ?? '' });
	}

	function toggleSelected(id: string, on: boolean) {
		selected = new Set(on ? [...selected, id] : [...selected].filter((entry) => entry !== id));
	}

	function togglePage(on: boolean) {
		const ids = rows.map((entry) => entry.id);
		selected = new Set(on ? [...new Set([...selected, ...ids])] : [...selected].filter((id) => !ids.includes(id)));
	}

	function resetListQuery() {
		const defaults = defaultWorkflowListQuery();
		search = defaults.search;
		activeFilter = defaults.active;
		sort = defaults.sort;
		listPage = defaults.page;
		tagFilter = defaults.tag;
		// The button that was pressed goes away with the filters.
		document.getElementById('workflow-active')?.focus();
	}

	/** Unticks every row. The bar that held the button goes, so focus is given to the box that ticks them. */
	function clearSelection() {
		selected = new Set();
		void tick().then(() => {
			if (document.activeElement === document.body) document.getElementById('workflows-select-all')?.focus();
		});
	}
</script>

<svelte:head>
	<title>{m.workflows_page_title()}</title>
</svelte:head>

<section class="mx-auto w-full max-w-(--kf-page-max)">
	<PageHeader title={m.nav_workflows()}>
		{#snippet description()}
			<p class="text-xs text-muted-foreground">
				{#if !loading && listFailure === null}{m.workflows_in_workspace({ count: allRows.length })}{:else}{m.workflows_subtitle()}{/if}
			</p>
		{/snippet}
		{#snippet actions()}
			<ImportDialog workflows={allRows} onImported={() => void loadWorkflows()} />
			<Dialog.Root bind:open={createOpen} onOpenChange={(open) => !open && resetCreateDialog()}>
			<Dialog.Trigger>
				{#snippet child({ props })}
					<Button {...props}>
						<FilePlus2 aria-hidden="true" />
						{m.workflows_new()}
					</Button>
				{/snippet}
			</Dialog.Trigger>
			<Dialog.Content aria-describedby="new-workflow-description">
				<Dialog.Header>
					<Dialog.Title>{m.workflows_create_title()}</Dialog.Title>
					<Dialog.Description id="new-workflow-description">{m.workflows_create_description()}</Dialog.Description>
				</Dialog.Header>
				<form bind:this={createForm} novalidate class="grid gap-4" onsubmit={(event) => { event.preventDefault(); void createNewWorkflow(); }}>
					<div class="grid gap-2">
						<label for="workflow-name" class="text-sm font-medium">{m.workflows_name_label()}</label>
						<Input
							id="workflow-name"
							bind:value={name}
							placeholder={m.workflows_name_placeholder()}
							maxlength={255}
							aria-invalid={createErrors.of('name') ? 'true' : undefined}
							aria-describedby={describedBy(createErrors.of('name') && 'workflow-name-error')}
							oninput={() => createErrors.clear('name')}
							autofocus
						/>
						<FieldError id="workflow-name-error" text={createErrors.of('name')} />
					</div>
					{#if createErrors.form}<p role="alert" class="text-sm text-destructive">{createErrors.form}</p>{/if}
					<Dialog.Footer>
						<Button type="button" variant="outline" onclick={() => (createOpen = false)} disabled={creating}>{m.workflows_cancel()}</Button>
						<Button type="submit" disabled={creating}>{creating ? m.workflows_creating() : m.workflows_create_submit()}</Button>
					</Dialog.Footer>
				</form>
			</Dialog.Content>
		</Dialog.Root>
		{/snippet}
	</PageHeader>

	{#if activationError}
		<p role="alert" class="mt-4 rounded-lg border border-destructive/25 bg-destructive/5 px-3 py-1 text-xs text-destructive">{m.workflows_activation_failed({ message: activationError })}</p>
	{/if}
	<ActivationNotices
		{notices}
		heading={noticesFor ? m.workflows_notices_heading({ name: noticesFor }) : undefined}
		class="mt-4 overflow-hidden rounded-lg border border-warning/30"
		onDismiss={(key) => (notices = dismissNotice(notices, key))}
	/>

	<!-- On a phone the tag filter joins the row it is in: it comes with the data,
	     and a row of its own would push the list down. -->
	<div class={cn('mt-4 grid items-end gap-3 sm:flex sm:flex-wrap', tagOptions.length > 0 ? 'grid-cols-[minmax(0,2fr)_minmax(0,2fr)_minmax(0,3fr)]' : 'grid-cols-2')}>
		<div class="col-span-full grid gap-1">
			<label for="workflow-search" class="text-xs font-medium text-muted-foreground">{m.workflows_search_label()}</label>
			<input id="workflow-search" type="search" bind:value={search} placeholder={m.workflows_search_placeholder()} class="h-7 w-full rounded-lg border border-input bg-transparent px-2 text-xs transition-colors hover:border-(--kf-border-hover) sm:w-60 dark:bg-input/30" oninput={() => (listPage = 1)} />
		</div>
		<div class="grid gap-1">
			<label for="workflow-active" class="text-xs font-medium text-muted-foreground">{m.workflows_state_label()}</label>
			<OptionSelect id="workflow-active" bind:value={activeFilter} options={activeOptions} class="w-full sm:w-auto sm:min-w-28" onchange={() => (listPage = 1)} />
		</div>
		{#if tagOptions.length > 0}
			<div class="grid gap-1">
				<label for="workflow-tag" class="text-xs font-medium text-muted-foreground">{m.workflows_tag_filter_label()}</label>
				<OptionSelect id="workflow-tag" bind:value={tagFilter} options={tagSelectOptions} class="w-full sm:w-auto sm:min-w-28 sm:max-w-40" onchange={() => (listPage = 1)} />
			</div>
		{/if}
		<div class="grid gap-1">
			<label for="workflow-sort" class="text-xs font-medium text-muted-foreground">{m.workflows_sort_label()}</label>
			<OptionSelect id="workflow-sort" bind:value={sort} options={sortOptions} class="w-full sm:w-auto sm:min-w-28" onchange={() => (listPage = 1)} />
		</div>
	</div>
	{#if bulkError}
		<p role="alert" class="mt-4 rounded-lg border border-destructive/25 bg-destructive/5 px-3 py-1 text-xs text-destructive">{bulkError}</p>
	{/if}
	{#if selected.size > 0}
		<div class="mt-4 flex flex-wrap items-center gap-2 rounded-lg border border-border bg-muted/40 px-3 py-2">
			<p class="text-xs font-medium">{m.workflows_selected({ count: selected.size })}</p>
			<Button variant="outline" aria-disabled={bulkBusy} onclick={() => void bulkSetActive(true)}>{m.workflows_activate()}</Button>
			<Button variant="outline" aria-disabled={bulkBusy} onclick={() => void bulkSetActive(false)}>{m.workflows_deactivate()}</Button>
			<Button variant="ghost" class="text-destructive" disabled={bulkBusy} onclick={askBulkDelete}>{m.workflows_delete()}</Button>
			<Button variant="ghost" disabled={bulkBusy} onclick={clearSelection}>{m.workflows_clear()}</Button>
		</div>
	{/if}

	<div class="mt-4">
		<ListStates
			label={m.nav_workflows()}
			loading={loading}
			failed={listFailure !== null}
			error={listFailure}
			count={rows.length}
			rows={4}
			onRetry={() => void loadWorkflows()}
			emptyIcon={FilePlus2}
			emptyTitle={allRows.length === 0 ? m.workflows_empty_title() : m.workflows_empty_filtered_title()}
			emptyBody={allRows.length === 0 ? m.workflows_empty_body() : m.workflows_empty_filtered_body()}
		>
			{#snippet emptyAction()}
				{#if allRows.length === 0}
					<div class="mt-3 flex flex-wrap justify-center gap-2">
						<Button onclick={() => (createOpen = true)}>
							<FilePlus2 aria-hidden="true" />
							{m.workflows_new()}
						</Button>
						<ImportDialog workflows={allRows} onImported={() => void loadWorkflows()} />
					</div>
				{:else}
					<Button class="mt-3" variant="outline" onclick={resetListQuery}>{m.workflows_clear_filters()}</Button>
				{/if}
			{/snippet}
		<div class="overflow-hidden rounded-lg border border-border">
			<ul bind:this={rowFocus.list} aria-label={m.nav_workflows()} class="divide-y divide-border">
				<li class="flex items-center gap-3 border-b border-border bg-muted/40 px-3 py-1">
					<input id="workflows-select-all" type="checkbox" checked={rows.length > 0 && rows.every((entry) => selected.has(entry.id))} onchange={(event) => togglePage(event.currentTarget.checked)} aria-label={m.workflows_select_all()} class="size-3.5 accent-primary" />
					<span class="text-2xs tabular-nums text-muted-foreground">{workflowCountLabel(filtered.length, allRows.length)} · {m.workflows_page_of({ page: currentPage, pages: totalPages })}</span>
					{#if totalPages > 1}
						<span class="ml-auto flex items-center gap-1">
							<Button variant="ghost" class="h-6 px-2 text-xs" disabled={currentPage <= 1} onclick={() => (listPage = currentPage - 1)}>{m.workflows_previous()}</Button>
							<Button variant="ghost" class="h-6 px-2 text-xs" disabled={currentPage >= totalPages} onclick={() => (listPage = currentPage + 1)}>{m.workflows_next()}</Button>
						</span>
					{/if}
				</li>
				{#each rows as workflow (workflow.id)}
					<li class="flex min-h-(--kf-row-h) items-center gap-2 transition-colors hover:bg-muted/50">
						<input type="checkbox" checked={selected.has(workflow.id)} onchange={(event) => toggleSelected(workflow.id, event.currentTarget.checked)} aria-label={m.workflows_select_row({ name: workflow.name })} class="ml-3 size-3.5 shrink-0 accent-primary" />
						<a href={`/app/workflows/${workflow.id}`} class="flex h-(--kf-row-h) min-w-0 flex-1 items-center gap-3 focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-ring">
								<span aria-hidden="true" class="size-1.5 shrink-0 rounded-full {workflow.active ? 'bg-success' : 'bg-muted-foreground/40'}"></span>
								<span class="min-w-0 flex-1 truncate text-sm font-medium" title={workflow.name}>{workflow.name}</span>
								<WorkflowTagChips tags={workflow.tags ?? []} />
								{#if workflow.active && workflow.failingTriggers}
									<span class="inline-flex shrink-0 items-center gap-1 text-2xs text-destructive" title={m.trigger_active_failing()} data-testid="workflow-trigger-failing">
										<PlugZap aria-hidden="true" class="size-3.5" /><span class="max-sm:sr-only">{m.workflows_trigger_failing()}</span>
									</span>
								{/if}
								<span class="hidden shrink-0 text-2xs text-muted-foreground sm:inline">{workflow.active ? m.workflows_state_active() : m.workflows_state_draft()}</span>
								<span class="sr-only sm:hidden">{workflow.active ? m.workflows_state_active() : m.workflows_state_draft()}</span>
								<!-- A fixed width, right-aligned, so the times line up down the
								     list like a column. -->
								<span class="hidden w-36 shrink-0 text-right text-2xs tabular-nums text-muted-foreground md:inline-block" title={exactly(workflow.updatedAt)} data-testid="workflow-updated">
									<span class="sr-only">{m.workflows_updated_label()}{' '}</span>{when(workflow.updatedAt)}
								</span>
							</a>
							{#if rowError?.id === workflow.id}
								<p role="alert" class="hidden max-w-64 truncate text-2xs text-destructive xl:block" title={rowError.text}>{rowError.text}</p>
							{/if}
							<!-- On and off is one switch, as a list of workflows reads at a
							     glance; the label beside the name says which state it is in. -->
							<span class="inline-flex shrink-0 items-center" title={toggling.has(workflow.id) ? (workflow.active ? m.workflows_deactivating() : m.workflows_activating()) : workflow.active ? m.workflows_deactivate() : m.workflows_activate()}>
								<Switch
									bind:checked={() => workflow.active, () => void toggleActivation(workflow)}
									aria-label={m.workflows_active_switch({ name: workflow.name })}
									data-testid="workflow-active-switch"
								/>
							</span>
							<span class="mr-2 inline-flex shrink-0">
								<RowActions
									label={m.common_actions_for({ name: workflow.name })}
									actions={[
										{ label: m.workflows_rename(), onSelect: () => askRename(workflow) },
										{ label: m.workflows_duplicate(), onSelect: () => void duplicate(workflow) },
										{ label: m.workflows_delete(), destructive: true, onSelect: () => askDelete(workflow) }
									]}
								/>
							</span>
						</li>
					{/each}
				</ul>
			</div>
			{#if totalPages > 1}
				<div class="mt-4 flex items-center justify-center gap-2">
					<Button variant="outline" disabled={currentPage <= 1} onclick={() => (listPage = currentPage - 1)}>{m.workflows_previous()}</Button>
					<span class="text-xs tabular-nums text-muted-foreground">{m.workflows_page_of({ page: currentPage, pages: totalPages })} · {workflowCountLabel(filtered.length, allRows.length)}</span>
					<Button variant="outline" disabled={currentPage >= totalPages} onclick={() => (listPage = currentPage + 1)}>{m.workflows_next()}</Button>
				</div>
			{/if}
		</ListStates>
		{#if !loading && listFailure === null && allRows.length === 0}
			<SampleWorkflows busyKey={sampleBusyKey} error={sampleError} onUse={(sample) => void useSample(sample)} />
		{/if}
	</div>

	<Dialog.Root bind:open={renameOpen}>
		<Dialog.Content aria-describedby="rename-workflow-description">
			<Dialog.Header>
				<Dialog.Title>{m.workflows_rename_title()}</Dialog.Title>
				<Dialog.Description id="rename-workflow-description">{m.workflows_rename_description()}</Dialog.Description>
			</Dialog.Header>
			<form bind:this={renameForm} novalidate class="grid gap-4" onsubmit={(event) => { event.preventDefault(); void confirmRename(); }}>
				<div class="grid gap-2">
					<label for="rename-workflow-name" class="text-sm font-medium">{m.workflows_name_label()}</label>
					<Input
						id="rename-workflow-name"
						bind:value={renameName}
						maxlength={255}
						aria-invalid={renameErrors.of('name') ? 'true' : undefined}
						aria-describedby={describedBy(renameErrors.of('name') && 'rename-workflow-name-error')}
						oninput={() => renameErrors.clear('name')}
					/>
					<FieldError id="rename-workflow-name-error" text={renameErrors.of('name')} />
				</div>
				<div class="grid gap-2">
					<label for="rename-workflow-tags" class="text-sm font-medium">{m.workflows_tags_label()}</label>
					<Input
						id="rename-workflow-tags"
						bind:value={renameTags}
						placeholder={m.workflows_tags_input_placeholder()}
						aria-invalid={renameErrors.of('tags') ? 'true' : undefined}
						aria-describedby={describedBy(renameErrors.of('tags') && 'rename-workflow-tags-error', 'rename-workflow-tags-hint')}
						oninput={() => renameErrors.clear('tags')}
					/>
					<FieldError id="rename-workflow-tags-error" text={renameErrors.of('tags')} />
					<p id="rename-workflow-tags-hint" class="text-xs leading-5 text-muted-foreground">{m.workflows_tags_input_hint({ max: MAX_TAGS, length: MAX_TAG_LENGTH })}</p>
				</div>
				{#if renameErrors.form}<p role="alert" class="text-sm text-destructive">{renameErrors.form}</p>{/if}
				<Dialog.Footer>
					<Button type="button" variant="outline" onclick={() => (renameOpen = false)} disabled={rowBusyID !== null}>{m.workflows_cancel()}</Button>
					<Button type="submit" disabled={rowBusyID !== null}>{rowBusyID ? m.workflows_renaming() : m.workflows_rename()}</Button>
				</Dialog.Footer>
			</form>
		</Dialog.Content>
	</Dialog.Root>

	<Dialog.Root bind:open={deleteOpen}>
		<Dialog.Content aria-describedby="delete-workflow-description" onCloseAutoFocus={rowFocus.onCloseAutoFocus}>
			<Dialog.Header>
				<Dialog.Title>{m.workflows_delete_title({ name: deleting?.name ?? m.workflows_noun() })}</Dialog.Title>
				<Dialog.Description id="delete-workflow-description">
					{#if deleting?.active}{m.workflows_delete_active_note()}{' '}{/if}{m.workflows_delete_description()}
				</Dialog.Description>
			</Dialog.Header>
			{#if deleteError}<p role="alert" class="text-sm text-destructive">{deleteError}</p>{/if}
			<Dialog.Footer>
				<Button type="button" variant="outline" onclick={() => (deleteOpen = false)} disabled={rowBusyID !== null}>{m.workflows_cancel()}</Button>
				<Button type="button" variant="destructive" onclick={() => void confirmDelete()} disabled={rowBusyID !== null}>{rowBusyID ? m.workflows_deleting() : m.workflows_delete()}</Button>
			</Dialog.Footer>
		</Dialog.Content>
	</Dialog.Root>

	<!-- Closing is refused while the deletes are in flight: they would carry on
	     behind a dialog that no longer shows what they did. -->
	<Dialog.Root bind:open={bulkDeleteOpen} onOpenChange={(next) => { if (!next && bulkBusy) bulkDeleteOpen = true; }}>
		<Dialog.Content aria-describedby="bulk-delete-description" onCloseAutoFocus={rowFocus.onCloseAutoFocus}>
			<Dialog.Header>
				<Dialog.Title>{m.workflows_bulk_delete_title({ count: bulkTarget.ids.length })}</Dialog.Title>
				<Dialog.Description id="bulk-delete-description">
					{m.workflows_bulk_delete_description({ preview: bulkTarget.preview })}
					{#if bulkTarget.active > 0}{bulkTarget.ids.length === 1 ? m.workflows_delete_active_note() : m.workflows_bulk_delete_active_note({ count: bulkTarget.active })}{/if}
				</Dialog.Description>
			</Dialog.Header>
			{#if bulkDeleteError}<p role="alert" class="text-sm text-destructive">{bulkDeleteError}</p>{/if}
			<Dialog.Footer>
				<Button type="button" variant="outline" onclick={() => (bulkDeleteOpen = false)} disabled={bulkBusy}>{m.workflows_cancel()}</Button>
				<Button type="button" variant="destructive" onclick={() => void confirmBulkDelete()} disabled={bulkBusy}>{bulkBusy ? m.workflows_deleting() : m.workflows_delete()}</Button>
			</Dialog.Footer>
		</Dialog.Content>
	</Dialog.Root>
</section>
