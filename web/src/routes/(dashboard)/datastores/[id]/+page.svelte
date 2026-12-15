<script lang="ts">
	import { untrack } from 'svelte';

	import { page } from '$app/state';
	import ArrowLeft from '@lucide/svelte/icons/arrow-left';
	import Download from '@lucide/svelte/icons/download';
	import Pencil from '@lucide/svelte/icons/pencil';
	import Plus from '@lucide/svelte/icons/plus';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import Upload from '@lucide/svelte/icons/upload';
	import X from '@lucide/svelte/icons/x';
	import KeyRound from '@lucide/svelte/icons/key-round';

	import { fieldErrors, message } from '#lib/api/http.js';
	import { getDatastore, listDatastores } from '#lib/api/generated/datastores/datastores.js';
	import {
		addDatastoreColumn,
		deleteDatastoreColumn,
		renameDatastoreColumn,
		setDatastoreColumnUnique
	} from '#lib/api/generated/datastore-columns/datastore-columns.js';
	import {
		deleteDatastoreRows,
		insertDatastoreRow,
		listDatastoreRows,
		updateDatastoreRows
	} from '#lib/api/generated/datastore-rows/datastore-rows.js';
	import type {
		DatastoreColumnResource,
		DatastoreResource,
		RowListOutputBodyItemsItem
	} from '#lib/api/generated/models/index.js';
	import FieldError from '#lib/components/dashboard/field-error.svelte';
	import ListStates from '#lib/components/dashboard/list-states.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import SyncedCheckbox from '#lib/components/dashboard/synced-checkbox.svelte';
	import { Input } from '#lib/components/ui/input/index.js';
	import { PageHeader } from '#lib/components/ui/page-header/index.js';
	import * as Table from '#lib/components/ui/table/index.js';
	import {
		appendPage,
		canLoadMore,
		DRAIN_PAGE_LIMIT,
		drainPages,
		emptyPage,
		headerCursor,
		readPage,
		type CursorPage
	} from '#lib/dashboard/cursor-page.js';
	import { describedBy, focusFirstInvalid, FormErrors } from '#lib/dashboard/form-errors.svelte.js';
	import { failedBesideRows } from '#lib/dashboard/list-state.js';
	import { RequestGuard } from '#lib/dashboard/request-guard.js';
	import {
		COLUMN_TYPES,
		cellButtonLabel,
		cellHover,
		cellText,
		coerceValue,
		columnNameProblem,
		columnSpec,
		fileCell,
		typedCell,
		uniqueAllowed,
		displayType,
		gridColumns,
		isSystemColumn,
		wireType,
		type GridColumn
	} from '#lib/datastore/columns.js';
	import {
		downloadExport,
		severityLabel,
		summarizeReport,
		uploadImport,
		type CSVImportReport
	} from '#lib/datastore/transfer.js';
	import { clearFileCell, downloadFileCell, uploadFileCell } from '#lib/datastore/files.js';
	import * as m from '#lib/paraglide/messages.js';
	import { hasStatus } from '#lib/workflow-editor/save-feedback.js';

	const PAGE_SIZE = 20;

	const id = $derived(page.params.id ?? '');

	let detail = $state<DatastoreResource | null>(null);
	let detailFailure = $state<unknown>(null);
	let detailLoading = $state(true);

	let rows = $state<CursorPage<RowListOutputBodyItemsItem>>(emptyPage());
	let loading = $state(true);
	let loadingMore = $state(false);
	let failure = $state<unknown>(null);

	// Row selection is by id: the system column every datastore carries. A
	// record rather than a Set, because the checkbox primitive declares its
	// state `bindable` and a row's membership has no lvalue in a Set.
	let checkState = $state<Record<string, boolean>>({});
	let allChecked = $state(false);
	const pageIDs = $derived(rows.items.map((row) => String(row.id)));
	const selectedIDs = $derived(pageIDs.filter((rowID) => checkState[rowID] === true));

	let rowDialogOpen = $state(false);
	let draft = $state<Record<string, string>>({});
	let boolDraft = $state<Record<string, boolean>>({});
	let rowError = $state<string | null>(null);
	let savingRow = $state(false);

	let columnDialogOpen = $state(false);
	let columnName = $state('');
	let columnType = $state<string>(COLUMN_TYPES[0]);
	// A boolean column holds at most three distinct values and a json column
	// has no one spelling per document, so the engine refuses to make either
	// unique; the box is hidden for them (uniqueAllowed).
	let columnUnique = $state(false);
	let columnRequired = $state(false);
	let columnDefault = $state('');
	let columnOptions = $state('');
	let columnReferences = $state('');
	// A file column's accepted media types as typed; empty takes any file.
	let columnAccept = $state('');
	// The tables a reference column may point into: this workspace's, read
	// when the dialog opens, this one included (a row may point at a sibling).
	let referenceTargets = $state<DatastoreResource[]>([]);
	const columnWire = $derived(wireType(columnType));
	// The Add column dialog's fields by their path in the request body.
	const columnErrors = new FormErrors(['name', 'type', 'default', 'options', 'references', 'accept'] as const);
	let columnForm = $state<HTMLFormElement | null>(null);
	let savingColumn = $state(false);

	let renaming = $state<string | null>(null);
	let renameValue = $state('');
	// The header's inline rename has one field, and its refusal is tied to it.
	let renameError = $state<string | null>(null);
	const headers = $derived<GridColumn[]>(gridColumns(detail?.columns ?? []));
	const userColumns = $derived<DatastoreColumnResource[]>(
		(detail?.columns ?? []).filter((column) => !isSystemColumn(column.name))
	);
	let search = $state('');
	let sortColumn = $state('');
	let sortDirection = $state<'asc' | 'desc'>('asc');
	let editingCell = $state<{ rowID: string; column: string } | null>(null);
	let cellDraft = $state('');
	let cellError = $state<string | null>(null);
	let savingCell = $state(false);
	// The file cell a file is being picked for, or uploaded to; one at a time.
	let fileTarget = $state<{ rowID: string; column: string } | null>(null);
	let fileBusy = $state<string | null>(null);
	let fileInput = $state<HTMLInputElement | null>(null);
	const guard = new RequestGuard();

	const pagingFailure = $derived(
		failedBesideRows({ loading, failed: failure !== null, count: rows.items.length })
	);

	let headerError = $state<string | null>(null);
	let deletingColumn = $state<string | null>(null);
	let removingColumn = $state(false);
	let confirmingRows = $state(false);
	let removingRows = $state(false);
	let transfer = $state<'import' | 'export' | null>(null);
	let transferFile = $state<File | null>(null);
	let transferBusy = $state(false);
	let transferError = $state<string | null>(null);
	let transferReport = $state<CSVImportReport | null>(null);
	let includeSystem = $state(false);
	let savedFilename = $state<string | null>(null);
	// Rows drive the header box: when every row on the page is checked the
	// header follows, and when one is cleared it follows that too. The other
	// direction — header driving the rows — is a user gesture handled in
	// toggleAll, not here, so the two never chase each other.
	$effect(() => {
		allChecked = pageIDs.length > 0 && pageIDs.every((rowID) => checkState[rowID] === true);
	});

	// Keyed on `id` alone. `loadDetail` and `load` read `detail`, `search` and
	// `userColumns` themselves, and `load`'s own dependency (`listParams`)
	// only shows up once a search is typed — so tracking those reads here
	// turned every `loadDetail` response into a re-run of this same effect,
	// which called `load` again, forever (BUG-rytwy7). `untrack` keeps their
	// reads out of this effect's dependency set; this is the pattern at
	// executions/[id]/+page.svelte:119-127.
	//
	// SvelteKit reuses this component instance across a param-only
	// navigation (there is no `{#key id}` wrapper), so an `id` change runs
	// this effect again on the *same* `detail`/`search` state the previous
	// table left behind. Without resetting them, `detailLoading` was already
	// false and `detail` still held the old resource, so the previous
	// table's name and columns stayed on screen — skeleton skipped — until
	// the new detail response landed, and a leftover search term could go on
	// filtering a table it was never typed against. Resetting both here
	// makes an `id` change look like a fresh visit.
	$effect(() => {
		const current = id;
		detail = null;
		search = '';
		sortColumn = '';
		sortDirection = 'asc';
		untrack(() => {
			void loadDetail(current);
			void load(current);
		});
	});

	// Debounced search: settles 250 ms after the last change to `search`
	// before firing one row query. Tracks the id the debounce last saw
	// rather than a one-shot "have I ever run" flag, because the effect
	// above reuses this component across an `id` change and already issues
	// its own immediate `load` for the new id — a one-shot flag would only
	// skip the very first mount, so every later `id` change queued this
	// effect's 250 ms timer as a second, redundant fetch on top of that
	// immediate one.
	let lastSearchID: string | null = null;
	$effect(() => {
		const current = id;
		void search;
		if (lastSearchID !== current) {
			lastSearchID = current;
			return;
		}
		const timer = setTimeout(() => {
			untrack(() => void load(current));
		}, 250);
		return () => clearTimeout(timer);
	});

	async function loadDetail(datastoreID: string) {
		// A refetch (column add/rename/delete, "Try again") never flips this:
		// only the first load, while `detail` is still null, shows the
		// skeleton. Flipping it unconditionally used to unmount the whole
		// body — search box included — on every background refresh.
		if (detail === null) detailLoading = true;
		detailFailure = null;
		try {
			const response = await getDatastore(datastoreID);
			if (response.status !== 200) throw new Error(m.datastores_error_datastore_response());
			detail = response.data;
		} catch (cause) {
			detailFailure = cause;
			detail = null;
		} finally {
			detailLoading = false;
		}
	}
	async function load(datastoreID: string) {
		const token = guard.start();
		loading = true;
		failure = null;
		checkState = {};
		allChecked = false;
		try {
			const response = await listDatastoreRows(datastoreID, listParams());
			if (response.status !== 200) throw new Error(m.datastores_error_row_list_response());
			if (!guard.holds(token)) return;
			rows = readPage(response.data);
		} catch (cause) {
			if (!guard.holds(token)) return;
			failure = cause;
			rows = emptyPage();
		} finally {
			if (guard.holds(token)) loading = false;
		}
	}

	/** Server-side text filter and column sort. The list API carries one
	 * filter triple per user column, so a search fans out as an OR across
	 * every text column. The sort is sent only while its column still
	 * exists, so renaming or deleting the sorted column falls back to id
	 * order instead of a refused query. */
	function listParams(): {
		limit: number;
		match?: string;
		columnName?: string[];
		condition?: string[];
		value?: string[];
		sort?: string[];
	} {
		const sorted = sortColumn && headers.some((column) => column.name === sortColumn);
		const base = sorted ? { limit: PAGE_SIZE, sort: [`${sortColumn}:${sortDirection}`] } : { limit: PAGE_SIZE };
		const trimmed = search.trim();
		if (!trimmed) return base;
		const textColumns = userColumns.filter((column) => column.type === 'text' || column.type === 'string');
		// integer, decimal, dateOnly and reference columns refuse a pattern
		// (PostgreSQL cannot match one against them), so the fallback for a
		// table with no text column leaves them out.
		const patternColumns = userColumns.filter(
			(column) => !['integer', 'decimal', 'dateOnly', 'reference'].includes(column.type)
		);
		const targets = textColumns.length > 0 ? textColumns : patternColumns;
		if (targets.length === 0) return base;
		// The store speaks ilike, not contains: a wrapped %pattern% keeps the
		// search a substring match on both drivers.
		return {
			...base,
			match: 'any',
			columnName: targets.map((column) => column.name),
			condition: targets.map(() => 'ilike'),
			value: targets.map(() => JSON.stringify(`%${trimmed}%`))
		};
	}

	// Rows arrive in the server's order: the sort is a query parameter, so
	// it orders the whole table rather than only the pages already loaded.
	const visibleItems = $derived(rows.items);

	function toggleSort(column: string) {
		if (sortColumn !== column) {
			sortColumn = column;
			sortDirection = 'asc';
		} else {
			sortDirection = sortDirection === 'asc' ? 'desc' : 'asc';
		}
		void load(id);
	}

	function startCellEdit(rowID: string, column: GridColumn, current: unknown) {
		if (column.system || isSystemColumn(column.name)) return;
		// A file cell is set by upload, never typed: the row endpoints refuse one.
		if (!typedCell(column.type)) return;
		editingCell = { rowID, column: column.name };
		cellDraft = current === null || current === undefined ? '' : cellText(current, column);
		cellError = null;
	}

	function cancelCellEdit() {
		editingCell = null;
		cellDraft = '';
		cellError = null;
	}

	async function commitCellEdit(column: GridColumn) {
		const targetCell = editingCell;
		if (!targetCell || savingCell) return;
		const target = rows.items.find((row) => String(row.id) === targetCell.rowID);
		if (!target) {
			cancelCellEdit();
			return;
		}
		const declaration = userColumns.find((candidate) => candidate.name === column.name);
		let next: unknown = cellDraft;
		if (declaration && declaration.type === 'boolean') {
			next = cellDraft.trim().toLowerCase() === 'true';
		} else if (declaration) {
			if (cellDraft.trim() === '') next = null;
			else {
				const coerced = coerceValue(declaration.type, declaration.name, cellDraft, declaration.options ?? []);
				if (!coerced.ok) {
					cellError = coerced.error;
					return;
				}
				next = coerced.value;
			}
		}
		savingCell = true;
		cellError = null;
	try {
		const response = await updateDatastoreRows(id, {
			filter: { type: 'and', filters: [{ columnName: 'id', condition: 'eq', value: Number(targetCell.rowID) }] },
			values: { [column.name]: next }
		});
			if (response.status !== 200) throw new Error(m.datastores_error_row_update_response());
			cancelCellEdit();
			await load(id);
		} catch (error) {
			cellError = message(error);
		} finally {
			savingCell = false;
		}
	}

	function fileKey(rowID: string, column: string): string {
		return `${rowID}\u0000${column}`;
	}

	function pickFile(rowID: string, column: string) {
		if (fileBusy !== null || !fileInput) return;
		fileTarget = { rowID, column };
		cellError = null;
		fileInput.value = '';
		fileInput.click();
	}

	async function runFileAction(rowID: string, column: string, action: () => Promise<unknown>, reload: boolean) {
		if (fileBusy !== null) return;
		fileBusy = fileKey(rowID, column);
		cellError = null;
		try {
			await action();
			if (reload) await load(id);
		} catch (error) {
			cellError = message(error);
		} finally {
			fileBusy = null;
		}
	}

	function uploadPicked(event: Event & { currentTarget: HTMLInputElement }) {
		const file = event.currentTarget.files?.[0];
		const target = fileTarget;
		fileTarget = null;
		if (!file || !target) return;
		void runFileAction(target.rowID, target.column, () => uploadFileCell(id, target.rowID, target.column, file), true);
	}

	async function loadMore() {
		if (!canLoadMore(rows) || loadingMore) return;
		// Joins the request already in flight rather than starting a new one:
		// starting would supersede that request, which would then discard its
		// own answer and leave the page pinned in its loading state.
		const token = guard.current;
		loadingMore = true;
		failure = null;
		try {
			const response = await listDatastoreRows(id, { ...listParams(), cursor: rows.nextCursor });
			if (response.status !== 200) throw new Error(m.datastores_error_row_list_response());
			if (!guard.holds(token)) return;
			rows = appendPage(rows, response.data);
		} catch (cause) {
			if (guard.holds(token)) failure = cause;
		} finally {
			loadingMore = false;
		}
	}

	async function refresh() {
		await loadDetail(id);
		await load(id);
	}

	function openRowDialog() {
		draft = Object.fromEntries(userColumns.map((column) => [column.name, '']));
		boolDraft = Object.fromEntries(
			userColumns.filter((column) => column.type === 'boolean').map((column) => [column.name, false])
		);
		rowError = null;
		rowDialogOpen = true;
	}

	async function saveRow() {
		const values: Record<string, unknown> = {};
		for (const column of userColumns) {
			// A file cell is filled by upload once the row exists.
			if (!typedCell(column.type)) continue;
			if (column.type === 'boolean') {
				values[column.name] = boolDraft[column.name] ?? false;
				continue;
			}
		const coerced = coerceValue(column.type, column.name, draft[column.name] ?? '', column.options ?? []);
		// An empty string means "leave it Null" rather than "store a
		// wrongly-typed zero": the grid shows Null for missing cells.
		if ((draft[column.name] ?? '').trim() === '') continue;
		if (!coerced.ok) {
			rowError = coerced.error;
			return;
		}
		values[column.name] = coerced.value;
		}
		savingRow = true;
		rowError = null;
		try {
			const response = await insertDatastoreRow(id, { values });
			if (response.status !== 201) throw new Error(m.datastores_error_row_insert_response());
			rowDialogOpen = false;
			await load(id);
		} catch (error) {
			rowError = message(error);
		} finally {
			savingRow = false;
		}
	}

	async function saveColumn() {
		columnErrors.reset();
		// The engine's rule, said before the request and in the reader's language.
		const problem = columnNameProblem(columnName.trim(), userColumns.map((column) => column.name));
		if (problem) {
			columnErrors.set('name', problem);
			void focusFirstInvalid(columnForm);
			return;
		}
		const spec = columnSpec({
			name: columnName,
			type: columnType,
			unique: columnUnique,
			required: columnRequired,
			defaultText: columnDefault,
			optionsText: columnOptions,
			references: columnReferences,
			acceptText: columnAccept
		});
		if (!spec.ok) {
			columnErrors.set(spec.field, spec.error);
			void focusFirstInvalid(columnForm);
			return;
		}
		savingColumn = true;
		try {
			const response = await addDatastoreColumn(id, spec.value);
			if (response.status !== 200) throw new Error(m.datastores_error_column_add_response());
			columnDialogOpen = false;
			resetColumnForm();
			await refresh();
		} catch (error) {
			columnErrors.fail(error);
		} finally {
			savingColumn = false;
		}
		// After `savingColumn` is cleared: a disabled control cannot take focus.
		if (columnErrors.blocked) void focusFirstInvalid(columnForm);
	}

	function resetColumnForm() {
		columnName = '';
		columnType = COLUMN_TYPES[0];
		columnUnique = false;
		columnRequired = false;
		columnDefault = '';
		columnOptions = '';
		columnReferences = '';
		columnAccept = '';
	}

	/** Every table of the workspace, for the reference picker; a failure leaves the list empty and the server names the cause. */
	async function loadReferenceTargets() {
		try {
			referenceTargets = await drainPages(async (cursor) => {
				const response = await listDatastores({ limit: DRAIN_PAGE_LIMIT, cursor: cursor || undefined });
				if (response.status !== 200) throw new Error(m.datastores_error_list_response());
				return readPage({ items: response.data.items, nextCursor: headerCursor(response.headers) });
			});
		} catch {
			referenceTargets = [];
		}
	}

	function startRename(column: GridColumn) {
		renaming = column.name;
		renameValue = column.name;
		headerError = null;
		renameError = null;
	}

	function cancelRename() {
		renaming = null;
		renameValue = '';
		renameError = null;
	}

	async function commitRename(column: GridColumn) {
		const next = renameValue.trim();
		if (!next || next === column.name) {
			cancelRename();
			return;
		}
		// The column's own name is left out, so a change of case alone passes.
		const others = userColumns.map((other) => other.name).filter((name) => name !== column.name);
		renameError = columnNameProblem(next, others);
		if (renameError) return;
		try {
			const response = await renameDatastoreColumn(id, column.name, { name: next });
			if (response.status !== 200) throw new Error(m.datastores_error_column_rename_response());
			cancelRename();
			await refresh();
		} catch (error) {
			renameError = fieldErrors(error).name ?? message(error);
		}
	}

	// Making a column unique over rows that already repeat a value answers 409
	// and changes nothing; the server's message says so and shows above the
	// grid like any other header failure.
	let togglingUnique = $state<string | null>(null);
	async function toggleUnique(column: GridColumn) {
		togglingUnique = column.name;
		headerError = null;
		try {
			const response = await setDatastoreColumnUnique(id, column.name, { unique: !column.unique });
			if (response.status !== 200) throw new Error(m.datastores_error_column_unique_response());
			await refresh();
		} catch (error) {
			headerError = message(error);
		} finally {
			togglingUnique = null;
		}
	}

	async function removeColumn() {
		if (!deletingColumn) return;
		removingColumn = true;
		headerError = null;
		try {
			const response = await deleteDatastoreColumn(id, deletingColumn);
			if (response.status !== 204) throw new Error(m.datastores_error_column_delete_response());
			deletingColumn = null;
			await refresh();
		} catch (error) {
			headerError = message(error);
		} finally {
			removingColumn = false;
		}
	}

	async function removeRows() {
		const targets = selectedIDs;
		if (targets.length === 0) return;
		removingRows = true;
		try {
			const response = await deleteDatastoreRows(id, {
				filter: {
					type: 'or',
					filters: targets.map((rowID) => ({
						columnName: 'id',
						condition: 'eq',
						value: Number(rowID)
					}))
				}
			});
			if (response.status !== 200) throw new Error(m.datastores_error_row_delete_response());
			confirmingRows = false;
			await load(id);
		} catch (error) {
			headerError = message(error);
		} finally {
			removingRows = false;
		}
	}

	// The transfer dialog opens fresh every time: a stale report or filename
	// beside a new file picks the wrong story to tell.
	function openTransfer(mode: 'import' | 'export') {
		transfer = mode;
		transferFile = null;
		transferBusy = false;
		transferError = null;
		transferReport = null;
		includeSystem = false;
		savedFilename = null;
	}

	async function runExport() {
		transferBusy = true;
		transferError = null;
		savedFilename = null;
		try {
			const saved = await downloadExport(id, detail?.name ?? '', includeSystem);
			savedFilename = saved.filename;
		} catch (error) {
			transferError = message(error);
		} finally {
			transferBusy = false;
		}
	}

	async function runImport() {
		if (!transferFile) {
			transferError = m.datastores_error_choose_file();
			return;
		}
		transferBusy = true;
		transferError = null;
		transferReport = null;
		try {
			const report = await uploadImport(id, transferFile);
			transferReport = report;
			// A refused file imports nothing, so only a clean report
			// refreshes the grid underneath the dialog.
			if (report.failed.length === 0) await load(id);
		} catch (error) {
			transferError = message(error);
		} finally {
			transferBusy = false;
		}
	}

	// A header-box gesture: the rows follow the box the user just set, and
	// the sync effect above leaves the box alone once they agree.
	function toggleAll(checked: boolean) {
		if (checked) {
			checkState = Object.fromEntries(pageIDs.map((rowID) => [rowID, true]));
			allChecked = true;
		} else {
			checkState = {};
			allChecked = false;
		}
	}

	function isNullCell(row: RowListOutputBodyItemsItem, column: GridColumn): boolean {
		return row[column.name] === null || row[column.name] === undefined;
	}
</script>

<svelte:head>
	<title>{m.datastores_detail_page_title({ name: detail?.name ?? m.datastores_noun() })}</title>
</svelte:head>

<section class="mx-auto w-full max-w-(--kf-page-max)">
	<a
		href="/datastores"
		class="inline-flex items-center gap-2 rounded text-xs text-muted-foreground underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2"
	>
		<ArrowLeft aria-hidden="true" class="size-3.5" />{m.nav_datastores()}
	</a>

	{#if detailLoading}
		<div aria-live="polite" class="mt-3 overflow-hidden rounded-lg border border-border">
			<p class="sr-only">{m.common_loading({ label: m.datastores_noun() })}</p>
			<div class="h-(--kf-row-h-table) animate-pulse bg-muted/50" aria-hidden="true"></div>
		</div>
	{:else if detailFailure || !detail}
		<div class="mt-3 max-w-lg rounded-lg border border-destructive/25 bg-destructive/5 p-3">
			<!-- A table that is not there will not come back on a retry, so a 404
			     says so and offers the way back instead. -->
			{#if hasStatus(detailFailure, 404)}
				<h1 class="text-sm font-medium">{m.datastores_not_found()}</h1>
				<p class="mt-1 text-xs leading-5 text-muted-foreground">{m.datastores_not_found_body()}</p>
				<Button class="mt-3" href="/datastores">
					<ArrowLeft aria-hidden="true" class="size-3.5" />
					{m.datastores_back_to_datastores()}
				</Button>
			{:else}
				<p class="text-xs font-medium text-destructive">{m.datastores_load_failed()}</p>
				<p class="mt-1 text-xs leading-5 text-muted-foreground">{message(detailFailure)}</p>
				<Button class="mt-3" variant="outline" onclick={() => void loadDetail(id)}>
					{m.common_try_again()}
				</Button>
			{/if}
		</div>
	{:else}
		<div class="mt-2 flex flex-wrap items-center justify-between gap-3">
			<PageHeader title={detail.name}>
				{#snippet description()}
					<p class="text-xs text-muted-foreground">
						{m.datastores_columns_summary({ count: userColumns.length })}
					</p>
				{/snippet}
			</PageHeader>
			<div class="flex flex-wrap gap-2">
				<Button variant="outline" onclick={() => openTransfer('import')}>
					<Upload aria-hidden="true" />{m.datastores_import()}
				</Button>
				<Button variant="outline" onclick={() => openTransfer('export')}>
					<Download aria-hidden="true" />{m.datastores_export()}
				</Button>
				<Button onclick={openRowDialog}>
					<Plus aria-hidden="true" />{m.datastores_add_row()}
				</Button>
				<Button
					
					variant="outline"
					onclick={() => {
						resetColumnForm();
						columnErrors.reset();
						columnDialogOpen = true;
						void loadReferenceTargets();
					}}
				>
					<Plus aria-hidden="true" />{m.datastores_add_column()}
				</Button>
			</div>
		</div>

		{#if selectedIDs.length > 0}
			<div class="mt-3 flex flex-wrap items-center gap-3 rounded-lg border border-border bg-muted/40 px-3 py-2">
				<p class="text-xs text-muted-foreground" role="status">
					{m.datastores_rows_selected({ count: selectedIDs.length })}
				</p>
				<Button type="button" variant="outline" onclick={() => (confirmingRows = true)}>
					<Trash2 aria-hidden="true" />{m.datastores_delete_selected()}
				</Button>
				<Button type="button" variant="ghost" onclick={() => { checkState = {}; allChecked = false; }}>
					{m.datastores_clear_selection()}
				</Button>
			</div>
		{/if}

		{#if headerError}
			<p role="alert" class="mt-3 text-xs text-destructive">{headerError}</p>
		{/if}
		<!-- Above the grid rather than in the header cell: the cell is as wide as
		     the column, and a sentence there would stretch it. The rename input
		     names this line, so it is read with the field. -->
		{#if renameError}<div class="mt-3"><FieldError id="column-rename-error" text={renameError} /></div>{/if}

		<div class="mt-3">
			<div class="mb-3 flex flex-wrap items-center gap-2">
				<label for="datastore-search" class="sr-only">{m.datastores_search_rows()}</label>
				<Input
					id="datastore-search"
					value={search}
					placeholder={m.datastores_search_placeholder()}
					class="max-w-64 text-xs"
					oninput={(event) => (search = event.currentTarget.value)}
				/>
				<p class="text-xs text-muted-foreground" role="status">
					{m.datastores_rows_on_page({ count: rows.items.length })}
				</p>
				{#if cellError}<p role="alert" class="text-xs text-destructive">{cellError}</p>{/if}
				<input bind:this={fileInput} type="file" class="hidden" tabindex="-1" aria-hidden="true" onchange={uploadPicked} />
			</div>
			<ListStates
				label={m.datastores_rows()}
				{loading}
				failed={failure !== null}
				error={failure}
			count={rows.items.length}
			rowClass="h-(--kf-row-h-table)"
			onRetry={() => void load(id)}
			onRetryMore={() => void loadMore()}
				emptyIcon={Plus}
				emptyTitle={m.datastores_empty_rows_title()}
				emptyBody={m.datastores_empty_rows_body()}
			>
				<div class="overflow-hidden rounded-xl border border-border bg-card">
					<Table.Root class="min-w-[44rem]">
						<Table.Caption class="sr-only">{m.datastores_rows_caption({ name: detail.name })}</Table.Caption>
						<Table.Header class="[&_th]:h-7 [&_th]:px-3 [&_th]:text-xs [&_th]:uppercase [&_th]:tracking-wide [&_th]:text-muted-foreground [&_td]:h-(--kf-row-h-table)">
							<Table.Row>
								<Table.Head scope="col" class="w-8">
									<SyncedCheckbox
										label={m.datastores_select_all_rows()}
										checked={allChecked}
										onToggle={(next) => toggleAll(next)}
									/>
								</Table.Head>
								{#each headers as column (column.name)}
									<Table.Head scope="col">
										<span class="inline-flex items-center gap-2 normal-case">
											<button
												type="button"
												class="rounded font-medium hover:underline focus-visible:outline-2 focus-visible:outline-offset-1"
												aria-label={sortColumn === column.name && sortDirection === 'asc'
													? m.datastores_sort_by_descending({ column: column.name })
													: m.datastores_sort_by_ascending({ column: column.name })}
												title={m.datastores_sort_by({ column: column.name })}
												onclick={() => toggleSort(column.name)}
											>
												{column.name}{sortColumn === column.name ? (sortDirection === 'asc' ? ' ▲' : ' ▼') : ''}
											</button>
											{#if renaming === column.name}
												<Input
													class="h-6 w-32 text-xs normal-case"
													value={renameValue}
													aria-label={m.datastores_rename_column_aria({ column: column.name })}
													aria-invalid={renameError ? 'true' : undefined}
													aria-describedby={describedBy(renameError && 'column-rename-error')}
													oninput={(event) => {
														renameValue = event.currentTarget.value;
														renameError = null;
													}}
													onkeydown={(event) => {
														if (event.key === 'Enter') void commitRename(column);
														if (event.key === 'Escape') cancelRename();
													}}
													onblur={() => {
														if (renaming === column.name) void commitRename(column);
													}}
												/>
											{:else}
												{#if !column.system}
													<span class="font-normal text-muted-foreground">· {displayType(column.type)}</span>
													{#if column.required}
														<span class="rounded border border-border px-1 text-[10px] font-normal text-muted-foreground" title={m.datastores_required_title()}>{m.datastores_required_badge()}</span>
													{/if}
													{#if column.unique}
														<span class="rounded border border-border px-1 text-[10px] font-normal text-muted-foreground" title={m.datastores_unique_title()}>{m.datastores_unique_badge()}</span>
													{/if}
													{#if uniqueAllowed(column.type)}
														<Button
															type="button"
															variant="ghost"
															size="icon"
															class="size-6 {column.unique ? 'text-foreground' : 'text-muted-foreground'}"
															aria-pressed={column.unique ? 'true' : 'false'}
															aria-label={column.unique
																? m.datastores_unique_off_aria({ column: column.name })
																: m.datastores_unique_on_aria({ column: column.name })}
															title={column.unique
																? m.datastores_unique_off_aria({ column: column.name })
																: m.datastores_unique_on_aria({ column: column.name })}
															disabled={togglingUnique === column.name}
															onclick={() => toggleUnique(column)}
														>
															<KeyRound aria-hidden="true" class="size-3" />
														</Button>
													{/if}
													<Button
														type="button"
														variant="ghost"
														size="icon"
														class="size-6"
														aria-label={m.datastores_rename_column_aria({ column: column.name })}
														onclick={() => startRename(column)}
													>
														<Pencil aria-hidden="true" class="size-3" />
													</Button>
													<Button
														type="button"
														variant="ghost"
														size="icon"
														class="size-6 text-muted-foreground hover:text-destructive"
														aria-label={m.datastores_delete_column_aria({ column: column.name })}
														onclick={() => {
															headerError = null;
															deletingColumn = column.name;
														}}
													>
														<Trash2 aria-hidden="true" class="size-3" />
													</Button>
												{/if}
											{/if}
										</span>
									</Table.Head>
								{/each}
							</Table.Row>
						</Table.Header>
						<Table.Body>
							{#each visibleItems as row (row.id)}
								{@const rowID = String(row.id)}
								<Table.Row>
									<Table.Cell class="px-3 py-2">
										<SyncedCheckbox
											label={m.datastores_select_row_aria({ row: rowID })}
											checked={checkState[rowID] === true}
											onToggle={(next) => (checkState = { ...checkState, [rowID]: next })}
										/>
									</Table.Cell>
									{#each headers as column (column.name)}
										{@const editing = editingCell?.rowID === rowID && editingCell?.column === column.name}
										<Table.Cell class="max-w-56 truncate px-3 py-2 tabular-nums">
											{#if editing}
												<Input
													value={cellDraft}
													aria-label={m.datastores_edit_cell_aria({ column: column.name, row: rowID })}
													class="h-6 text-xs"
													disabled={savingCell}
													oninput={(event) => (cellDraft = event.currentTarget.value)}
													onkeydown={(event) => {
														if (event.key === 'Enter') void commitCellEdit(column);
														if (event.key === 'Escape') cancelCellEdit();
													}}
													onblur={() => {
														if (editingCell?.rowID === rowID) void commitCellEdit(column);
													}}
												/>
											{:else if !column.system && column.type === 'file'}
												{@const file = fileCell(row[column.name])}
												{@const busy = fileBusy === fileKey(rowID, column.name)}
												<span class="flex max-w-full items-center gap-1">
													{#if file}
														<button type="button" title={cellHover(row[column.name], column)} aria-label={m.datastores_file_download_aria({ name: file.name, column: column.name, row: rowID })} class="flex min-w-0 items-center gap-1 hover:underline" disabled={busy} onclick={() => void runFileAction(rowID, column.name, () => downloadFileCell(id, rowID, column.name, file), false)}>
															<Download class="size-3 shrink-0" />
															<span class="truncate">{file.name}</span>
														</button>
													{:else if isNullCell(row, column)}
														<span class="text-muted-foreground">{m.datastores_null()}</span>
													{:else}
														<span class="truncate" title={cellText(row[column.name], column)}>{cellText(row[column.name], column)}</span>
													{/if}
													<button type="button" title={busy ? m.datastores_file_uploading() : m.datastores_file_upload()} aria-label={m.datastores_file_upload_aria({ column: column.name, row: rowID })} class="shrink-0 text-muted-foreground hover:text-foreground" disabled={busy || fileBusy !== null} onclick={() => pickFile(rowID, column.name)}>
														<Upload class="size-3" />
													</button>
													{#if !isNullCell(row, column)}
														<button type="button" title={m.datastores_file_clear()} aria-label={m.datastores_file_clear_aria({ column: column.name, row: rowID })} class="shrink-0 text-muted-foreground hover:text-destructive" disabled={busy || fileBusy !== null} onclick={() => void runFileAction(rowID, column.name, () => clearFileCell(id, rowID, column.name), true)}>
															<X class="size-3" />
														</button>
													{/if}
												</span>
											{:else if isNullCell(row, column)}
												<button type="button" title={column.system ? m.datastores_cell_readonly_title() : m.datastores_cell_empty_title()} aria-label={cellButtonLabel({ column: column.name, system: column.system, rowID, text: cellText(row[column.name], column), empty: isNullCell(row, column) })} class="text-muted-foreground {column.system ? '' : 'hover:underline'}" onclick={() => startCellEdit(rowID, column, row[column.name])} disabled={column.system}>
													<span>{m.datastores_null()}</span>
												</button>
											{:else}
												<button type="button" title={column.system ? cellHover(row[column.name], column) : m.datastores_cell_value_title({ value: cellHover(row[column.name], column) })} aria-label={cellButtonLabel({ column: column.name, system: column.system, rowID, text: cellText(row[column.name], column), empty: isNullCell(row, column) })} class="max-w-full truncate {column.system ? 'cursor-default' : 'hover:underline'}" onclick={() => startCellEdit(rowID, column, row[column.name])} disabled={column.system}>
													{cellText(row[column.name], column)}
												</button>
											{/if}
										</Table.Cell>
									{/each}
								</Table.Row>
							{/each}
						</Table.Body>
					</Table.Root>
				</div>
				{#if canLoadMore(rows) && !pagingFailure}
					<div class="mt-4 flex justify-center">
						<Button variant="outline" onclick={() => void loadMore()} disabled={loadingMore}>
							{loadingMore ? m.datastores_loading_more() : m.datastores_load_more()}
						</Button>
					</div>
				{/if}
			</ListStates>
		</div>
	{/if}

	<Dialog.Root bind:open={rowDialogOpen}>
		<Dialog.Content aria-describedby="datastore-row-description">
			<Dialog.Header>
				<Dialog.Title>{m.datastores_add_row()}</Dialog.Title>
				<Dialog.Description id="datastore-row-description">
					{m.datastores_add_row_description()}
				</Dialog.Description>
			</Dialog.Header>
			<form class="grid gap-4" onsubmit={(event) => { event.preventDefault(); void saveRow(); }}>
				{#if userColumns.some((column) => !typedCell(column.type))}
					<p class="text-xs leading-5 text-muted-foreground">{m.datastores_row_file_note()}</p>
				{/if}
				{#each userColumns.filter((column) => typedCell(column.type)) as column (column.name)}
					<div class="grid gap-2">
						<label for={column.type === 'boolean' ? undefined : `row-field-${column.name}`} class="text-sm font-medium">
							{column.name}{column.required ? ' *' : ''}
							<span class="ml-1 font-normal text-muted-foreground">· {displayType(column.type)}</span>
						</label>
						{#if column.type === 'boolean'}
							<div class="flex items-center gap-2">
								<SyncedCheckbox
									label={column.name}
									checked={boolDraft[column.name] ?? false}
									onToggle={(next) => (boolDraft = { ...boolDraft, [column.name]: next })}
								/>
								<span class="text-xs text-muted-foreground">{m.datastores_checked_means_true()}</span>
							</div>
						{:else if column.type === 'date' || column.type === 'datetime'}
							<Input
								id={`row-field-${column.name}`}
								type="datetime-local"
								value={draft[column.name] ?? ''}
								oninput={(event) => (draft = { ...draft, [column.name]: event.currentTarget.value })}
							/>
						{:else if column.type === 'number' || column.type === 'integer' || column.type === 'reference'}
							<Input
								id={`row-field-${column.name}`}
								type="number"
								step={column.type === 'number' ? 'any' : '1'}
								value={draft[column.name] ?? ''}
								placeholder={column.type === 'reference' ? '1' : '0'}
								oninput={(event) => (draft = { ...draft, [column.name]: event.currentTarget.value })}
							/>
						{:else if column.type === 'dateOnly'}
							<Input
								id={`row-field-${column.name}`}
								type="date"
								value={draft[column.name] ?? ''}
								oninput={(event) => (draft = { ...draft, [column.name]: event.currentTarget.value })}
							/>
						{:else if column.type === 'options'}
							<select
								id={`row-field-${column.name}`}
								value={draft[column.name] ?? ''}
								onchange={(event) => (draft = { ...draft, [column.name]: event.currentTarget.value })}
								class="h-7 rounded-md border border-input bg-background px-2 text-xs"
							>
								<option value="">{m.datastores_choose_option()}</option>
								{#each column.options ?? [] as option (option)}
									<option value={option}>{option}</option>
								{/each}
							</select>
						{:else if column.type === 'json'}
							<textarea
								id={`row-field-${column.name}`}
								value={draft[column.name] ?? ''}
								rows="3"
								spellcheck={false}
								class="rounded-md border border-input bg-background px-2 py-1 font-mono text-xs"
								oninput={(event) => (draft = { ...draft, [column.name]: event.currentTarget.value })}
							></textarea>
						{:else if column.type === 'decimal'}
							<Input
								id={`row-field-${column.name}`}
								inputmode="decimal"
								value={draft[column.name] ?? ''}
								placeholder="0.00"
								oninput={(event) => (draft = { ...draft, [column.name]: event.currentTarget.value })}
							/>
						{:else}
							<Input
								id={`row-field-${column.name}`}
								value={draft[column.name] ?? ''}
								oninput={(event) => (draft = { ...draft, [column.name]: event.currentTarget.value })}
							/>
						{/if}
					</div>
				{/each}
				{#if rowError}<p role="alert" class="text-sm text-destructive">{rowError}</p>{/if}
				<Dialog.Footer>
					<Button type="button" variant="outline" onclick={() => (rowDialogOpen = false)} disabled={savingRow}>{m.datastores_cancel()}</Button>
					<Button type="submit" disabled={savingRow}>{savingRow ? m.datastores_adding() : m.datastores_add_row()}</Button>
				</Dialog.Footer>
			</form>
		</Dialog.Content>
	</Dialog.Root>

	<Dialog.Root bind:open={columnDialogOpen}>
		<Dialog.Content aria-describedby="datastore-column-description">
			<Dialog.Header>
				<Dialog.Title>{m.datastores_add_column()}</Dialog.Title>
				<Dialog.Description id="datastore-column-description">
					{m.datastores_add_column_description()}
				</Dialog.Description>
			</Dialog.Header>
			<form bind:this={columnForm} novalidate class="grid gap-4" onsubmit={(event) => { event.preventDefault(); void saveColumn(); }}>
				<div class="grid gap-2">
					<label for="column-name" class="text-sm font-medium">{m.datastores_name_label()}</label>
					<Input
						id="column-name"
						bind:value={columnName}
						placeholder={m.datastores_column_name_placeholder()}
						autocomplete="off"
						spellcheck={false}
						aria-invalid={columnErrors.of('name') ? 'true' : undefined}
						aria-describedby={describedBy(columnErrors.of('name') && 'column-name-error', 'column-name-hint')}
						oninput={() => columnErrors.clear('name')}
					/>
					<FieldError id="column-name-error" text={columnErrors.of('name')} />
					<p id="column-name-hint" class="text-xs leading-5 text-muted-foreground">{m.datastores_column_name_hint()}</p>
				</div>
				<div class="grid gap-2">
					<label for="column-type" class="text-sm font-medium">{m.datastores_type_label()}</label>
					<select
						id="column-type"
						bind:value={columnType}
						aria-invalid={columnErrors.of('type') ? 'true' : undefined}
						aria-describedby={describedBy(columnErrors.of('type') && 'column-type-error')}
						onchange={() => columnErrors.clear('type')}
						class="rounded-md border border-input bg-background px-2 text-xs aria-invalid:border-destructive"
					>
						{#each COLUMN_TYPES as option (option)}
							<option value={option}>{option}</option>
						{/each}
					</select>
					<FieldError id="column-type-error" text={columnErrors.of('type')} />
				</div>
				{#if columnWire === 'options'}
					<div class="grid gap-2">
						<label for="column-options" class="text-sm font-medium">{m.datastores_options_label()}</label>
						<textarea
							id="column-options"
							bind:value={columnOptions}
							rows="4"
							aria-invalid={columnErrors.of('options') ? 'true' : undefined}
							aria-describedby={describedBy(columnErrors.of('options') && 'column-options-error', 'column-options-hint')}
							oninput={() => columnErrors.clear('options')}
							class="rounded-md border border-input bg-background px-2 py-1 text-sm aria-invalid:border-destructive"
						></textarea>
						<FieldError id="column-options-error" text={columnErrors.of('options')} />
						<p id="column-options-hint" class="text-xs leading-5 text-muted-foreground">{m.datastores_options_hint()}</p>
					</div>
				{/if}
				{#if columnWire === 'file'}
					<div class="grid gap-2">
						<label for="column-accept" class="text-sm font-medium">{m.datastores_accept_label()}</label>
						<textarea
							id="column-accept"
							bind:value={columnAccept}
							rows="3"
							spellcheck={false}
							aria-invalid={columnErrors.of('accept') ? 'true' : undefined}
							aria-describedby={describedBy(columnErrors.of('accept') && 'column-accept-error', 'column-accept-hint')}
							oninput={() => columnErrors.clear('accept')}
							class="rounded-md border border-input bg-background px-2 py-1 font-mono text-xs aria-invalid:border-destructive"
						></textarea>
						<FieldError id="column-accept-error" text={columnErrors.of('accept')} />
						<p id="column-accept-hint" class="text-xs leading-5 text-muted-foreground">{m.datastores_accept_hint()}</p>
					</div>
				{:else if columnWire === 'reference'}
					<div class="grid gap-2">
						<label for="column-references" class="text-sm font-medium">{m.datastores_references_label()}</label>
						<select
							id="column-references"
							bind:value={columnReferences}
							aria-invalid={columnErrors.of('references') ? 'true' : undefined}
							aria-describedby={describedBy(columnErrors.of('references') && 'column-references-error', 'column-references-hint')}
							onchange={() => columnErrors.clear('references')}
							class="h-7 rounded-md border border-input bg-background px-2 text-xs aria-invalid:border-destructive"
						>
							<option value="">{m.datastores_references_choose()}</option>
							{#each referenceTargets as target (target.id)}
								<option value={target.id}>{target.name}</option>
							{/each}
						</select>
						<FieldError id="column-references-error" text={columnErrors.of('references')} />
						<p id="column-references-hint" class="text-xs leading-5 text-muted-foreground">{m.datastores_references_hint()}</p>
					</div>
				{:else}
					<div class="grid gap-2">
						<label for="column-default" class="text-sm font-medium">{m.datastores_default_label()}</label>
						<Input
							id="column-default"
							bind:value={columnDefault}
							autocomplete="off"
							spellcheck={false}
							aria-invalid={columnErrors.of('default') ? 'true' : undefined}
							aria-describedby={describedBy(columnErrors.of('default') && 'column-default-error', 'column-default-hint')}
							oninput={() => columnErrors.clear('default')}
						/>
						<FieldError id="column-default-error" text={columnErrors.of('default')} />
						<p id="column-default-hint" class="text-xs leading-5 text-muted-foreground">{m.datastores_default_hint()}</p>
					</div>
				{/if}
				{#if columnWire !== 'file'}
					<label class="flex cursor-pointer items-start gap-2 text-xs leading-5">
						<input type="checkbox" bind:checked={columnRequired} class="mt-1" />
						<span>
							{m.datastores_required_label()}
							<span class="block text-muted-foreground">{m.datastores_required_note()}</span>
						</span>
					</label>
				{/if}
				{#if uniqueAllowed(columnWire)}
					<label class="flex cursor-pointer items-start gap-2 text-xs leading-5">
						<input type="checkbox" bind:checked={columnUnique} class="mt-1" />
						<span>
							{m.datastores_unique_label()}
							<span class="block text-muted-foreground">{m.datastores_unique_note()}</span>
						</span>
					</label>
				{/if}
				{#if columnErrors.form}<p role="alert" class="text-sm text-destructive">{columnErrors.form}</p>{/if}
				<Dialog.Footer>
					<Button type="button" variant="outline" onclick={() => (columnDialogOpen = false)} disabled={savingColumn}>{m.datastores_cancel()}</Button>
					<Button type="submit" disabled={savingColumn}>{savingColumn ? m.datastores_adding() : m.datastores_add_column()}</Button>
				</Dialog.Footer>
			</form>
		</Dialog.Content>
	</Dialog.Root>

	<Dialog.Root open={deletingColumn !== null} onOpenChange={(open) => { if (!open) deletingColumn = null; }}>
		<Dialog.Content aria-describedby="column-delete-description">
			<Dialog.Header>
				<Dialog.Title>{m.datastores_delete_column_title({ column: deletingColumn ?? '' })}</Dialog.Title>
				<Dialog.Description id="column-delete-description">
					{m.datastores_delete_column_description()}
				</Dialog.Description>
			</Dialog.Header>
			{#if headerError}<p role="alert" class="text-sm text-destructive">{headerError}</p>{/if}
			<Dialog.Footer>
				<Button type="button" variant="outline" onclick={() => (deletingColumn = null)} disabled={removingColumn}>{m.datastores_cancel()}</Button>
				<Button type="button" variant="destructive" onclick={() => void removeColumn()} disabled={removingColumn}>
					{removingColumn ? m.datastores_deleting() : m.datastores_delete_column_submit()}
				</Button>
			</Dialog.Footer>
		</Dialog.Content>
	</Dialog.Root>

	<Dialog.Root bind:open={confirmingRows}>
		<Dialog.Content aria-describedby="rows-delete-description">
			<Dialog.Header>
				<Dialog.Title>{m.datastores_delete_rows_title({ count: selectedIDs.length })}</Dialog.Title>
				<Dialog.Description id="rows-delete-description">
					{m.datastores_delete_rows_description()}
				</Dialog.Description>
			</Dialog.Header>
			{#if headerError}<p role="alert" class="text-sm text-destructive">{headerError}</p>{/if}
			<Dialog.Footer>
				<Button type="button" variant="outline" onclick={() => (confirmingRows = false)} disabled={removingRows}>{m.datastores_cancel()}</Button>
				<Button type="button" variant="destructive" onclick={() => void removeRows()} disabled={removingRows}>
					{removingRows ? m.datastores_deleting() : m.datastores_delete_rows_submit()}
				</Button>
			</Dialog.Footer>
		</Dialog.Content>
	</Dialog.Root>

	<Dialog.Root open={transfer !== null} onOpenChange={(open) => { if (!open) transfer = null; }}>
		<Dialog.Content aria-describedby="transfer-description">
			<Dialog.Header>
				<Dialog.Title>{transfer === 'import' ? m.datastores_import_rows_title() : m.datastores_export_rows_title()}</Dialog.Title>
				<Dialog.Description id="transfer-description">
					{#if transfer === 'import'}
						{m.datastores_import_description()}
					{:else}
						{m.datastores_export_description()}
					{/if}
				</Dialog.Description>
			</Dialog.Header>

			{#if transfer === 'export'}
				<label class="flex cursor-pointer items-start gap-2 text-xs leading-5">
					<input type="checkbox" bind:checked={includeSystem} class="mt-1" />
					<span>
						{m.datastores_include_system_columns()}
						<span class="block text-muted-foreground">
							{m.datastores_system_columns_note()}
						</span>
					</span>
				</label>
			{:else}
				<div class="grid gap-2">
					<label for="transfer-file" class="text-xs font-medium">{m.datastores_csv_file_label()}</label>
					<input
						id="transfer-file"
						type="file"
						accept=".csv,text/csv"
						class="text-xs"
						onchange={(event) => {
							transferFile = event.currentTarget.files?.[0] ?? null;
							transferError = null;
						}}
					/>
					<p class="text-xs leading-5 text-muted-foreground">
						{m.datastores_import_header_note()}
					</p>
				</div>
			{/if}

			{#if transferError}
				<p role="alert" class="text-xs leading-5 text-destructive">{transferError}</p>
			{/if}
			{#if savedFilename}
				<p role="status" class="text-xs leading-5 text-muted-foreground">{m.datastores_saved({ filename: savedFilename })}</p>
			{/if}
			{#if transferReport}
				{#if transferReport.failed.length === 0}
					<p role="status" class="text-xs leading-5 text-muted-foreground">{summarizeReport(transferReport)}</p>
				{:else}
					<section aria-label={m.datastores_blocking_diagnostics_aria()} class="grid gap-2">
						<div class="flex flex-wrap items-baseline gap-x-2">
							<h3 class="text-xs font-semibold">
								{m.datastores_blocking_heading()} <span class="font-normal text-muted-foreground">· {transferReport.failed.length}</span>
							</h3>
							<p class="w-full text-xs leading-5 text-muted-foreground">
								{m.datastores_import_refused()}
							</p>
						</div>
						<ul class="grid gap-2">
							{#each transferReport.failed as issue (`${issue.line}-${issue.column}`)}
								<li class="flex flex-wrap items-baseline gap-x-2 rounded-lg border border-border px-3 py-2 text-xs leading-5">
									<span class="inline-flex items-center rounded-full border border-destructive/30 bg-destructive/10 px-2 py-0 text-[0.6875rem] font-medium text-destructive">{severityLabel(issue.severity)}</span>
									<span class="font-mono text-[0.6875rem] text-muted-foreground">{m.datastores_issue_line({ line: issue.line, column: issue.column })}</span>
									<span class="w-full text-muted-foreground">{issue.reason}</span>
								</li>
							{/each}
						</ul>
					</section>
				{/if}
			{/if}

			<Dialog.Footer>
				<Button type="button" variant="outline" onclick={() => (transfer = null)}>
					{savedFilename || transferReport ? m.datastores_done() : m.datastores_cancel()}
				</Button>
				{#if transfer === 'import'}
					<Button type="button" onclick={() => void runImport()} disabled={transferBusy || !transferFile}>
						{transferBusy ? m.datastores_uploading() : m.datastores_upload()}
					</Button>
				{:else}
					<Button type="button" onclick={() => void runExport()} disabled={transferBusy}>
						{transferBusy ? m.datastores_downloading() : m.datastores_download()}
					</Button>
				{/if}
			</Dialog.Footer>
		</Dialog.Content>
	</Dialog.Root>
</section>
