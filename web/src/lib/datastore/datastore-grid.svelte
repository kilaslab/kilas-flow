<script lang="ts">
	import { tick, untrack } from 'svelte';

	import ArrowLeft from '@lucide/svelte/icons/arrow-left';
	import Download from '@lucide/svelte/icons/download';
	import Plus from '@lucide/svelte/icons/plus';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import Upload from '@lucide/svelte/icons/upload';
	import X from '@lucide/svelte/icons/x';
	import Rows3 from '@lucide/svelte/icons/rows-3';
	import SearchX from '@lucide/svelte/icons/search-x';

	import { fieldErrors, message } from '#lib/api/http.js';
	import { getDatastore, listDatastores } from '#lib/api/generated/datastores/datastores.js';
	import {
		addDatastoreColumn,
		deleteDatastoreColumn,
		renameDatastoreColumn,
		setDatastoreColumnUnique
	} from '#lib/api/generated/datastore-columns/datastore-columns.js';
	import {
		countDatastoreRows,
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
	import FilePicker from '#lib/components/dashboard/file-picker.svelte';
	import OptionSelect from '#lib/components/dashboard/option-select.svelte';
	import ListStates from '#lib/components/dashboard/list-states.svelte';
	import RowActions, { type RowAction } from '#lib/components/dashboard/row-actions.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import SyncedCheckbox from '#lib/components/dashboard/synced-checkbox.svelte';
	import { EmptyState } from '#lib/components/ui/empty-state/index.js';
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
		suggestedColumnName,
		columnBadges,
		columnFormFields,
		columnSpec,
		fileCell,
		formatFileSize,
		rowInputKind,
		sortable,
		typedCell,
		columnTitle,
		shortCellText,
		uniqueAllowed,
		typeName,
		figures,
		gridColumns,
		isSystemColumn,
		type GridColumn
	} from '#lib/datastore/columns.js';
	import { clearFileCell, downloadFileCell, fileCellActions, uploadFileCell } from '#lib/datastore/files.js';
	import {
		downloadExport,
		severityLabel,
		summarizeReport,
		importZone,
		uploadImport,
		type CSVImportReport
	} from '#lib/datastore/transfer.js';
	import * as m from '#lib/paraglide/messages.js';
	import { toast } from 'svelte-sonner';
	import { hasStatus } from '#lib/workflow-editor/save-feedback.js';
	import CreateApiDialog from './create-api-dialog.svelte';
	import GridCellEditor from './grid-cell-editor.svelte';
	import GridFilterBar from './grid-filter-bar.svelte';
	import { filterParam, gridFilter, liveConditions, searchConditions, type ApiFilterCondition, type FilterMatch } from './grid-filter';

	/**
	 * One data table as a grid: its columns and their types, rows paged by the
	 * server's cursor, a search box and condition filters, sort by a column,
	 * inline cell edits, file cells (download, upload, clear), adding and
	 * deleting rows, CSV import and export, and — on the dashboard only — the
	 * column editor.
	 *
	 * The dashboard's detail page and the embedded grid (FEAT-9ep5pw,
	 * /embed/datastores/{id}) both render this one component. The embed turns
	 * off the column editor (no embed session may change a schema) and, on a
	 * read-only session, every row write, a file cell's upload and clear
	 * included (its download is a read and stays); what it hides is a matter of what
	 * is worth showing, and the server's embed confinement is what refuses.
	 */
	let {
		datastoreId,
		canWriteRows = true,
		canManageColumns = true,
		canCreateApi = true,
		backHref,
		onDetail,
		onRowsChanged,
		onFailure
	}: {
		datastoreId: string;
		/** Cell edits, new rows, row deletes, CSV import, and a file cell's upload and clear. */
		canWriteRows?: boolean;
		/** Add, rename, delete and make unique a column. */
		canManageColumns?: boolean;
		/** "Create REST API": a workflow serving the table, opened in the editor. Dashboard only. */
		canCreateApi?: boolean;
		/** Where a table that does not exist offers to go back to; no way back is offered without it. */
		backHref?: string;
		/** The table's definition each time it is read, or null when it could not be. */
		onDetail?: (detail: DatastoreResource | null) => void;
		/** Rows the server accepted a change to, after the change. */
		onRowsChanged?: (change: 'inserted' | 'updated' | 'deleted' | 'imported', count: number) => void;
		/** A read or a write that failed, by family. */
		onFailure?: (code: 'not-found' | 'load-failed' | 'write-failed', message: string) => void;
	} = $props();

	const PAGE_SIZE = 50;
	// The most conditions one filter may hold, and so the most rows one request deletes.
	const MAX_FILTER_CONDITIONS = 100;
	// The most rows read again in one go to put a change on screen.
	const MAX_RELOADED_ROWS = DRAIN_PAGE_LIMIT;

	const id = $derived(datastoreId);

	let detail = $state<DatastoreResource | null>(null);
	let detailFailure = $state<unknown>(null);
	let detailLoading = $state(true);

	let rows = $state<CursorPage<RowListOutputBodyItemsItem>>(emptyPage());
	let loading = $state(true);
	let loadingMore = $state(false);
	let failure = $state<unknown>(null);
	// Whether this table's rows were read once: from then on they stay, dimmed,
	// while other ones are read.
	let loadedOnce = $state(false);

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
	const columnFields = $derived(columnFormFields(columnType));
	// The Add column dialog's fields by their path in the request body.
	const columnErrors = new FormErrors(['name', 'type', 'default', 'options', 'references', 'accept'] as const);
	let columnForm = $state<HTMLFormElement | null>(null);
	let savingColumn = $state(false);

	let renaming = $state<string | null>(null);
	let renameValue = $state('');
	let renameError = $state<string | null>(null);
	let renameForm = $state<HTMLFormElement | null>(null);
	let savingRename = $state(false);
	const headers = $derived<GridColumn[]>(gridColumns(detail?.columns ?? []));
	// A table whose columns this reader cannot change is read, not built: its
	// headers are titles, and what only the builder needs (types, the count of
	// columns, a whole identifier) stays out of the cells.
	const reading = $derived(!canManageColumns);
	const emptyText = $derived(reading ? '—' : m.datastores_null());
	const titleOf = (column: { name: string }) => (reading ? columnTitle(column) : column.name);
	const textOf = (value: unknown, column: GridColumn) => (reading ? shortCellText(value, column) : cellText(value, column));
	const userColumns = $derived<DatastoreColumnResource[]>(
		(detail?.columns ?? []).filter((column) => !isSystemColumn(column.name))
	);
	let search = $state('');
	let filterMatch = $state<FilterMatch>('and');
	let filterConditions = $state<ApiFilterCondition[]>([]);
	/** Rows matching the current filter in the whole table, or null while unknown. */
	let total = $state<number | null>(null);
	let sortColumn = $state('');
	let sortDirection = $state<'asc' | 'desc'>('asc');
	let editingCell = $state<{ rowID: string; column: string } | null>(null);
	let cellError = $state<string | null>(null);
	/** A value that was refused after the reader had gone on to another cell. */
	let refused = $state.raw<{ key: string; draft: string; reason: string; text: string } | null>(null);
	/** The cell whose value is on its way to the server. */
	let savingCell = $state<string | null>(null);
	let filterBar = $state<ReturnType<typeof GridFilterBar> | null>(null);
	let gridElement = $state<HTMLElement | null>(null);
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
		rows = emptyPage();
		loadedOnce = false;
		editingCell = null;
		cellError = null;
		refused = null;
		search = '';
		filterConditions = [];
		filterMatch = 'and';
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
			onDetail?.(detail);
		} catch (cause) {
			detailFailure = cause;
			detail = null;
			onDetail?.(null);
			onFailure?.(hasStatus(cause, 404) ? 'not-found' : 'load-failed', message(cause));
		} finally {
			detailLoading = false;
		}
	}
	/**
	 * Reads the rows from the top. The ones on screen stay until the answer is
	 * in. `keep` is a reread of the same list after a change to it: as many
	 * rows are read as were loaded, and the ticked ones stay ticked, so the
	 * reader is not sent back to the first page.
	 */
	async function load(datastoreID: string, keep = false) {
		const token = guard.start();
		const wanted = keep ? Math.min(MAX_RELOADED_ROWS, Math.max(PAGE_SIZE, rows.items.length + (canLoadMore(rows) ? 0 : 1))) : PAGE_SIZE;
		loading = true;
		failure = null;
		if (!keep) checkState = {};
		const filter = filterParam(currentFilter());
		try {
			const response = await listDatastoreRows(datastoreID, { ...listParams(), limit: wanted });
			if (response.status !== 200) throw new Error(m.datastores_error_row_list_response());
			if (!guard.holds(token)) return;
			rows = readPage(response.data);
			loadedOnce = true;
			// A page with nothing after it is its own count.
			if (!canLoadMore(rows)) total = rows.items.length;
			else {
				if (!keep) total = null;
				void loadTotal(datastoreID, filter, token);
			}
		} catch (cause) {
			if (!guard.holds(token)) return;
			failure = cause;
			rows = emptyPage();
			total = null;
			onFailure?.(hasStatus(cause, 404) ? 'not-found' : 'load-failed', message(cause));
		} finally {
			if (guard.holds(token)) loading = false;
		}
	}

	/** The applied conditions on columns the table still has (see liveConditions). */
	const appliedConditions = $derived(liveConditions(filterConditions, headers));

	/** The reader's conditions AND the search box, as the API's one filter. */
	function currentFilter() {
		return gridFilter(filterMatch, appliedConditions, searchConditions(search, headers));
	}

	/** Filter and column sort, both on the server. The sort is sent only
	 * while its column still exists, so renaming or deleting the sorted
	 * column falls back to id order instead of a refused query. */
	function listParams(): { limit: number; filter?: string; sort?: string[] } {
		const sorted = sortColumn && headers.some((column) => column.name === sortColumn);
		return {
			limit: PAGE_SIZE,
			...filterParam(currentFilter()),
			...(sorted ? { sort: [`${sortColumn}:${sortDirection}`] } : {})
		};
	}

	/** How many rows match in the whole table: the "20 of 1,200" beside the
	 * page. A count that fails leaves the total unknown rather than failing
	 * the grid, and a count that lands after a newer load is dropped. */
	async function loadTotal(datastoreID: string, filter: { filter?: string }, token: number) {
		try {
			const response = await countDatastoreRows(datastoreID, filter);
			if (response.status === 200 && guard.holds(token)) total = response.data.count;
		} catch {
			// Unknown, not wrong: the page still shows how many rows it holds.
		}
	}

	function applyFilter(match: FilterMatch, conditions: ApiFilterCondition[]) {
		filterMatch = match;
		filterConditions = conditions;
		void load(id);
	}

	/** Rereads the definition and the first page, keeping filters and sort.
	 * True when both reads succeeded; a failure is already on screen, and the
	 * embed answers the host's `refresh` with it rather than with success. */
	export async function refresh(): Promise<boolean> {
		await loadDetail(id);
		await load(id, true);
		return detailFailure === null && failure === null;
	}

	/** Reads again what could not be read, as "Try again" does: rows on screen stay, and the page after them is read. */
	export function retryFailed(): void {
		if (detailFailure !== null) void loadDetail(id);
		if (pagingFailure) void loadMore();
		else if (failure !== null) void load(id);
	}

	/** Whether the rows shown are a search's or a filter's, not the whole table. */
	const narrowed = $derived(search.trim() !== '' || appliedConditions.length > 0);

	function clearNarrowing() {
		const wasSearching = search !== '';
		search = '';
		filterConditions = [];
		filterMatch = 'and';
		filterBar?.reset();
		// Clearing the search box starts its own read.
		if (!wasSearching) void load(id);
		focusSearch();
	}

	/** Where focus goes when the control that had it is gone with what it did. */
	function focusSearch() {
		setTimeout(() => {
			const active = document.activeElement;
			if (!active || active === document.body) document.getElementById('datastore-search')?.focus();
		});
	}

	/** One row again, after a change that only the server can spell out. */
	async function rereadRow(rowID: string) {
		const response = await listDatastoreRows(id, { limit: 1, ...filterParam({ type: 'and', filters: [{ columnName: 'id', condition: 'eq', value: Number(rowID) }] }) });
		if (response.status === 200) replaceRow(rowID, readPage(response.data).items[0]);
	}

	/** Puts a changed row where it is: a sort or a filter is applied again by the reader, not under them. */
	function replaceRow(rowID: string, next: RowListOutputBodyItemsItem | undefined) {
		if (next) rows = { ...rows, items: rows.items.map((row) => (String(row.id) === rowID ? { ...row, ...next } : row)) };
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

	const cellKey = (rowID: string, column: string) => `${rowID}:${column}`;

	function startCellEdit(rowID: string, column: GridColumn) {
		if (!canWriteRows || column.system || isSystemColumn(column.name)) return;
		// A file cell is set by upload, never typed: the row endpoints refuse one.
		if (!typedCell(column.type)) return;
		editingCell = { rowID, column: column.name };
		cellError = refused?.key === cellKey(rowID, column.name) ? refused.reason : null;
	}

	/** Ends the edit of a cell, unless another one has been opened meanwhile. */
	function endCellEdit(rowID: string, column: string, stay: boolean) {
		if (editingCell?.rowID !== rowID || editingCell.column !== column) return;
		editingCell = null;
		cellError = null;
		if (refused?.key === cellKey(rowID, column)) refused = null;
		if (!stay) return;
		void tick().then(() => gridElement?.querySelector<HTMLElement>(`[data-cell="${CSS.escape(cellKey(rowID, column))}"]`)?.focus());
	}

	const notSaved = (rowID: string, column: GridColumn, draft: string, reason: string) => ({
		key: cellKey(rowID, column.name),
		draft,
		reason,
		text: m.datastores_cell_not_saved({ column: titleOf(column), row: rowID, error: reason })
	});

	async function commitCellEdit(rowID: string, column: GridColumn, draft: string, stay: boolean) {
		const key = cellKey(rowID, column.name);
		// The field that closes loses focus as it goes, and leaving a field saves
		// it: an edit that has ended is not saved again.
		if (savingCell === key || editingCell?.rowID !== rowID || editingCell.column !== column.name) return;
		const declaration = userColumns.find((candidate) => candidate.name === column.name);
		let next: unknown = draft;
		if (declaration) {
			if (draft.trim() === '') next = null;
			else {
				const coerced = coerceValue(declaration.type, titleOf(declaration), draft, declaration.options ?? []);
				if (!coerced.ok) {
					cellError = coerced.error;
					// Left for another cell, what was typed waits there and says so.
					if (!stay) refused = notSaved(rowID, column, draft, coerced.error);
					return;
				}
				next = coerced.value;
			}
		}
		savingCell = key;
		cellError = null;
		// The same grid goes on to show another table, whose rows count from 1 too.
		const table = id;
		try {
			const response = await updateDatastoreRows(table, {
				filter: { type: 'and', filters: [{ columnName: 'id', condition: 'eq', value: Number(rowID) }] },
				values: { [column.name]: next }
			});
			if (response.status !== 200) throw new Error(m.datastores_error_row_update_response());
			if (table !== id) return;
			replaceRow(rowID, response.data.rows?.[0] ?? { [column.name]: next });
			if (refused?.key === key) refused = null;
			endCellEdit(rowID, column.name, stay);
			onRowsChanged?.('updated', 1);
		} catch (error) {
			const text = message(error);
			onFailure?.('write-failed', text);
			if (table !== id) {
				toast.error(text);
				return;
			}
			if (editingCell?.rowID === rowID && editingCell.column === column.name) {
				cellError = text;
				return;
			}
			// Another cell is open by now: the error is not that one's. It
			// names its own cell, and what was typed waits there.
			refused = notSaved(rowID, column, draft, text);
		} finally {
			if (savingCell === key) savingCell = null;
		}
	}

	function pickFile(rowID: string, column: string) {
		if (!canWriteRows || fileBusy !== null || !fileInput) return;
		fileTarget = { rowID, column };
		cellError = null;
		fileInput.value = '';
		fileInput.click();
	}

	/** One file action at a time. An upload or a clear changes the row, so it
	 * rereads that row and tells the host; a download changes nothing. */
	async function runFileAction(rowID: string, column: string, action: () => Promise<unknown>, write: boolean) {
		if (fileBusy !== null) return;
		fileBusy = cellKey(rowID, column);
		cellError = null;
		try {
			await action();
			if (write) {
				onRowsChanged?.('updated', 1);
				await rereadRow(rowID);
			}
		} catch (error) {
			cellError = message(error);
			if (write) onFailure?.('write-failed', cellError);
		} finally {
			fileBusy = null;
		}
	}

	function uploadPicked(event: Event & { currentTarget: HTMLInputElement }) {
		const file = event.currentTarget.files?.[0];
		const target = fileTarget;
		fileTarget = null;
		if (!file || !target || !canWriteRows) return;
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
		const coerced = coerceValue(column.type, titleOf(column), draft[column.name] ?? '', column.options ?? []);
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
			toast.success(m.datastores_row_added());
			onRowsChanged?.('inserted', 1);
			await load(id, true);
		} catch (error) {
			rowError = message(error);
			onFailure?.('write-failed', rowError);
		} finally {
			savingRow = false;
		}
	}

	// A name as people write one ("Nama lengkap") is refused for its space, so
	// the name it could have is a press away while they type it.
	const columnSuggestion = $derived(suggestedColumnName(columnName, userColumns.map((column) => column.name)));
	const renameSuggestion = $derived(suggestedColumnName(renameValue, userColumns.map((column) => column.name)));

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
			toast.success(m.datastores_column_added({ column: spec.value.name }));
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

	async function commitRename() {
		const column = renaming;
		if (column === null || savingRename) return;
		const next = renameValue.trim();
		if (next === column) {
			renaming = null;
			return;
		}
		// The column's own name is left out, so a change of case alone passes.
		const others = userColumns.map((other) => other.name).filter((name) => name !== column);
		renameError = columnNameProblem(next, others);
		if (renameError) {
			void focusFirstInvalid(renameForm);
			return;
		}
		savingRename = true;
		try {
			const response = await renameDatastoreColumn(id, column, { name: next });
			if (response.status !== 200) throw new Error(m.datastores_error_column_rename_response());
			renaming = null;
			toast.success(m.datastores_column_renamed({ column: next }));
			await refresh();
		} catch (error) {
			renameError = fieldErrors(error).name ?? message(error);
		} finally {
			savingRename = false;
		}
		if (renameError) void focusFirstInvalid(renameForm);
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
			toast.success(column.unique ? m.datastores_column_repeats_allowed({ column: column.name }) : m.datastores_column_made_unique({ column: column.name }));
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
			toast.success(m.datastores_column_deleted({ column: deletingColumn }));
			deletingColumn = null;
			await refresh();
		} catch (error) {
			headerError = message(error);
		} finally {
			removingColumn = false;
		}
	}

	/** What a column's menu offers. */
	function columnActions(column: GridColumn): RowAction[] {
		return [
			{ label: m.datastores_rename_column(), onSelect: () => startRename(column) },
			...(uniqueAllowed(column.type)
				? [{ label: column.unique ? m.datastores_allow_repeats() : m.datastores_make_unique(), disabled: togglingUnique !== null, onSelect: () => void toggleUnique(column) }]
				: []),
			{
				label: m.datastores_delete_column_submit(),
				destructive: true,
				onSelect: () => {
					headerError = null;
					deletingColumn = column.name;
				}
			}
		];
	}

	async function removeRows() {
		const targets = selectedIDs;
		if (targets.length === 0) return;
		removingRows = true;
		try {
			for (let from = 0; from < targets.length; from += MAX_FILTER_CONDITIONS) {
				const batch = targets.slice(from, from + MAX_FILTER_CONDITIONS);
				const response = await deleteDatastoreRows(id, {
					filter: {
						type: 'or',
						filters: batch.map((rowID) => ({
							columnName: 'id',
							condition: 'eq',
							value: Number(rowID)
						}))
					}
				});
				if (response.status !== 200) throw new Error(m.datastores_error_row_delete_response());
				onRowsChanged?.('deleted', batch.length);
				// The rows go from what is loaded: the cursor Load more resumes from
				// does not move when rows above it are gone.
				const gone = new Set(batch);
				rows = { ...rows, items: rows.items.filter((row) => !gone.has(String(row.id))) };
				if (total !== null) total = Math.max(0, total - batch.length);
			}
			confirmingRows = false;
			toast.success(m.datastores_rows_deleted({ count: targets.length }));
			checkState = {};
			if (rows.items.length === 0 && canLoadMore(rows)) await load(id);
		} catch (error) {
			headerError = message(error);
			onFailure?.('write-failed', headerError);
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
			toast.success(m.datastores_saved({ filename: saved.filename }));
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
			if (report.failed.length === 0) {
				if (report.inserted > 0) onRowsChanged?.('imported', report.inserted);
				await load(id, true);
			}
		} catch (error) {
			transferError = message(error);
			onFailure?.('write-failed', transferError);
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


{#if detailLoading}
	<!-- The shape of what comes: the name, the search box, the rows. -->
	<div aria-live="polite">
		<p class="sr-only">{m.common_loading({ label: m.datastores_noun() })}</p>
		<div class="mt-3 grid gap-3" aria-hidden="true">
			<div class="kf-skeleton h-9 w-48 rounded-md"></div>
			<div class="kf-skeleton h-7 w-64 rounded-md"></div>
			<div class="overflow-hidden rounded-xl border border-border bg-card">
				{#each Array(8) as _}
					<div class="flex h-(--kf-row-h-table) items-center gap-6 border-b border-border px-3 last:border-0">
						<span class="kf-skeleton block h-3 w-8 rounded-sm"></span>
						<span class="kf-skeleton block h-3 w-1/4 rounded-sm"></span>
						<span class="kf-skeleton block h-3 w-1/5 rounded-sm"></span>
					</div>
				{/each}
			</div>
		</div>
	</div>
{:else if detailFailure || !detail}
	<div class="mt-3 max-w-lg rounded-lg border border-destructive/25 bg-destructive/5 p-3">
		<!-- A table that is not there will not come back on a retry, so a 404
		     says so and offers the way back instead. -->
		{#if hasStatus(detailFailure, 404)}
			<h1 class="text-sm font-medium">{m.datastores_not_found()}</h1>
			<p class="mt-1 text-xs leading-5 text-muted-foreground">{m.datastores_not_found_body()}</p>
			{#if backHref}
				<Button class="mt-3" href={backHref}>
					<ArrowLeft aria-hidden="true" class="size-3.5" />
					{m.datastores_back_to_datastores()}
				</Button>
			{/if}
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
				{#if !reading}
					<p class="text-xs text-muted-foreground">
						{m.datastores_column_count({ count: userColumns.length })}
					</p>
				{/if}
			{/snippet}
		</PageHeader>
		<div class="flex flex-wrap gap-2">
			{#if canWriteRows}
				<Button variant="outline" onclick={() => openTransfer('import')}>
					<Upload aria-hidden="true" />{m.datastores_import()}
				</Button>
			{/if}
			<Button variant="outline" onclick={() => openTransfer('export')}>
				<Download aria-hidden="true" />{m.datastores_export()}
			</Button>
			{#if canCreateApi}
				<CreateApiDialog datastoreId={id} tableName={detail.name} />
			{/if}
			{#if canWriteRows}
				<!-- A row needs a column to fill, so on a new table the column is the next step. -->
				<Button variant={canManageColumns && userColumns.length === 0 ? 'outline' : 'default'} onclick={openRowDialog}>
					<Plus aria-hidden="true" />{m.datastores_add_row()}
				</Button>
			{/if}
			{#if canManageColumns}
				<Button
					variant={userColumns.length === 0 ? 'default' : 'outline'}
					onclick={() => {
						resetColumnForm();
						columnErrors.reset();
						columnDialogOpen = true;
						void loadReferenceTargets();
					}}
				>
					<Plus aria-hidden="true" />{m.datastores_add_column()}
				</Button>
			{/if}
		</div>
	</div>

	{#if canWriteRows && selectedIDs.length > 0}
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

	<div class="mt-3">
		<div class="mb-3 flex flex-wrap items-center gap-2">
			<label for="datastore-search" class="sr-only">{m.datastores_search_rows()}</label>
			<Input
				id="datastore-search"
				type="search"
				value={search}
				placeholder={m.datastores_search_placeholder()}
				class="max-w-64 text-xs"
				oninput={(event) => (search = event.currentTarget.value)}
			/>
			<GridFilterBar bind:this={filterBar} columns={headers} {titleOf} active={appliedConditions.length} onApply={applyFilter} />
			<p class="text-xs tabular-nums text-muted-foreground" role="status">
				{total === null
					? m.datastores_rows_on_page({ count: rows.items.length })
					: m.datastores_rows_of_total({ count: rows.items.length, total })}
			</p>
			{#if refused && !(editingCell && refused.key === cellKey(editingCell.rowID, editingCell.column))}<p role="alert" data-testid="datastore-cell-refused" class="text-xs text-destructive">{refused.text}</p>{/if}
			{#if cellError}<p id="datastore-cell-error" role="alert" class="text-xs text-destructive">{cellError}</p>{/if}
			{#if canWriteRows}
				<input bind:this={fileInput} type="file" class="hidden" tabindex="-1" aria-hidden="true" onchange={uploadPicked} />
			{/if}
		</div>
		<ListStates
			label={m.datastores_rows()}
			loading={loading && !loadedOnce}
			failed={failure !== null}
			error={failure}
			count={failure !== null ? rows.items.length : 1}
			rows={8}
			rowClass="h-(--kf-row-h-table)"
			onRetry={() => void load(id)}
			onRetryMore={() => void loadMore()}
			emptyIcon={Rows3}
			emptyTitle={m.datastores_empty_rows_title()}
			emptyBody={m.datastores_empty_rows_body()}
		>
			<!-- An empty table keeps its header: the columns are what the reader
			     built, and what a search looked through. -->
			<div bind:this={gridElement} class="overflow-hidden rounded-xl border border-border bg-card transition-opacity duration-(--kf-dur-fast) {loading ? 'opacity-60' : ''}" aria-busy={loading}>
				<Table.Root class="min-w-[44rem]">
					<Table.Caption class="sr-only">{m.datastores_rows_caption({ name: detail.name })}</Table.Caption>
					<Table.Header class="[&_th]:h-7 [&_th]:px-3 [&_th]:text-xs [&_th]:font-medium [&_th]:text-muted-foreground [&_td]:h-(--kf-row-h-table)">
						<Table.Row>
							{#if canWriteRows}
								<Table.Head scope="col" class="w-8">
									<SyncedCheckbox
										label={m.datastores_select_all_rows()}
										checked={allChecked}
										onToggle={(next) => toggleAll(next)}
									/>
								</Table.Head>
							{/if}
							{#each headers as column (column.name)}
								<Table.Head scope="col" class={figures(column) ? 'text-right' : ''} aria-sort={sortColumn === column.name ? (sortDirection === 'asc' ? 'ascending' : 'descending') : undefined}>
									<span class="inline-flex items-center gap-2 normal-case">
										{#if sortable(column.type)}
											<button
												type="button"
												class="rounded font-medium hover:underline focus-visible:outline-2 focus-visible:outline-offset-1"
												aria-label={sortColumn === column.name && sortDirection === 'asc'
													? m.datastores_sort_by_descending({ column: titleOf(column) })
													: m.datastores_sort_by_ascending({ column: titleOf(column) })}
												title={m.datastores_sort_by({ column: titleOf(column) })}
												onclick={() => toggleSort(column.name)}
											>
												{titleOf(column)}{sortColumn === column.name ? (sortDirection === 'asc' ? ' ▲' : ' ▼') : ''}
											</button>
										{:else}
											<!-- The engine sorts neither a file nor a json column, and a refused sort fails the whole query. -->
											<span class="font-medium">{titleOf(column)}</span>
										{/if}
										{#if !column.system && !reading}
											<span class="font-normal text-muted-foreground">· {typeName(column.type)}</span>
											{#each columnBadges(column) as badge (badge)}
												<span class="rounded border border-border px-1 text-2xs font-normal text-muted-foreground" title={badge === 'required' ? m.datastores_required_title() : m.datastores_unique_title()}>{badge === 'required' ? m.datastores_required_badge() : m.datastores_unique_badge()}</span>
											{/each}
											<RowActions label={m.datastores_column_actions({ column: column.name })} actions={columnActions(column)} />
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
								{#if canWriteRows}
									<Table.Cell class="px-3 py-2">
										<SyncedCheckbox
											label={m.datastores_select_row_aria({ row: rowID })}
											checked={checkState[rowID] === true}
											onToggle={(next) => (checkState = { ...checkState, [rowID]: next })}
										/>
									</Table.Cell>
								{/if}
								{#each headers as column (column.name)}
									{@const editing = editingCell?.rowID === rowID && editingCell?.column === column.name}
									{@const locked = column.system || !canWriteRows}
									<Table.Cell class="max-w-56 px-3 py-2 tabular-nums {editing ? 'relative' : 'truncate'} {figures(column) ? 'text-right' : ''}">
										{#if editing}
											<GridCellEditor
												{column}
												value={row[column.name]}
												typed={refused?.key === cellKey(rowID, column.name) ? refused.draft : undefined}
												label={m.datastores_edit_cell_aria({ column: titleOf(column), row: rowID })}
												{emptyText}
												textOf={(value) => textOf(value, column)}
												saving={savingCell === cellKey(rowID, column.name)}
												invalid={cellError !== null}
												errorId="datastore-cell-error"
												onCommit={(draft, stay) => void commitCellEdit(rowID, column, draft, stay)}
												onCancel={(stay) => endCellEdit(rowID, column.name, stay)}
											/>
										{:else if !column.system && column.type === 'file'}
											{@const file = fileCell(row[column.name])}
											{@const empty = isNullCell(row, column)}
											{@const actions = fileCellActions(canWriteRows, file !== null, empty)}
											{@const busy = fileBusy === cellKey(rowID, column.name)}
											<span class="flex max-w-full items-center gap-1">
												{#if file && actions.download}
													<button type="button" title={cellHover(row[column.name], column)} aria-label={m.datastores_file_download_aria({ name: file.name, column: column.name, row: rowID })} class="flex min-w-0 items-center gap-1 hover:underline" disabled={busy} onclick={() => void runFileAction(rowID, column.name, () => downloadFileCell(id, rowID, column.name, file), false)}>
														<Download aria-hidden="true" class="size-3.5 shrink-0" />
														<span class="truncate">{file.name}</span>
														<span class="shrink-0 text-muted-foreground">{formatFileSize(file.size)}</span>
													</button>
												{:else if empty}
													<span class="text-muted-foreground">{emptyText}</span>
												{:else}
													<span class="truncate" title={cellText(row[column.name], column)}>{cellText(row[column.name], column)}</span>
												{/if}
												{#if actions.upload}
													<button type="button" title={busy ? m.datastores_file_uploading() : m.datastores_file_upload()} aria-label={m.datastores_file_upload_aria({ column: column.name, row: rowID })} class="shrink-0 text-muted-foreground hover:text-foreground" disabled={fileBusy !== null} onclick={() => pickFile(rowID, column.name)}>
														<Upload aria-hidden="true" class="size-3.5" />
													</button>
												{/if}
												{#if actions.clear}
													<button type="button" title={m.datastores_file_clear()} aria-label={m.datastores_file_clear_aria({ column: column.name, row: rowID })} class="shrink-0 text-muted-foreground hover:text-destructive" disabled={fileBusy !== null} onclick={() => void runFileAction(rowID, column.name, () => clearFileCell(id, rowID, column.name), true)}>
														<X aria-hidden="true" class="size-3.5" />
													</button>
												{/if}
											</span>
										{:else if isNullCell(row, column)}
											{#if canWriteRows}
												<button type="button" title={column.system ? m.datastores_cell_readonly_title() : m.datastores_cell_empty_title()} aria-label={cellButtonLabel({ column: titleOf(column), system: column.system, rowID, text: textOf(row[column.name], column), empty: isNullCell(row, column) })} class="text-muted-foreground {column.system ? '' : 'hover:underline'}" data-cell={cellKey(rowID, column.name)} onclick={() => startCellEdit(rowID, column)} disabled={locked}>
													<span>{emptyText}</span>
												</button>
											{:else}
												<span class="text-muted-foreground">{emptyText}</span>
											{/if}
										{:else}
											{#if canWriteRows}
												<button type="button" title={column.system ? cellHover(row[column.name], column) : m.datastores_cell_value_title({ value: cellHover(row[column.name], column) })} aria-label={cellButtonLabel({ column: titleOf(column), system: column.system, rowID, text: textOf(row[column.name], column), empty: isNullCell(row, column) })} class="max-w-full truncate {column.system ? 'cursor-default' : 'hover:underline'}" data-cell={cellKey(rowID, column.name)} onclick={() => startCellEdit(rowID, column)} disabled={locked}>
													{textOf(row[column.name], column)}
												</button>
											{:else}
												<span title={cellHover(row[column.name], column)}>{textOf(row[column.name], column)}</span>
											{/if}
										{/if}
									</Table.Cell>
								{/each}
							</Table.Row>
						{/each}
					</Table.Body>
				</Table.Root>
				{#if visibleItems.length === 0}
					{#if narrowed}
						<EmptyState class="min-h-40 rounded-none border-0" icon={SearchX} title={m.datastores_no_match_title()} body={m.datastores_no_match_body()}>
							{#snippet action()}
								<Button class="mt-3" variant="outline" onclick={clearNarrowing}>{m.datastores_no_match_clear()}</Button>
							{/snippet}
						</EmptyState>
					{:else}
						<EmptyState
							class="min-h-40 rounded-none border-0"
							icon={Rows3}
							title={m.datastores_empty_rows_title()}
							body={canManageColumns && userColumns.length === 0 ? m.datastores_empty_columns_body() : canWriteRows ? m.datastores_empty_rows_body() : undefined}
						/>
					{/if}
				{/if}
			</div>
			{#if canLoadMore(rows) && !pagingFailure}
				<div class="mt-4 flex justify-center">
					<Button variant="outline" onclick={() => void loadMore()} aria-disabled={loadingMore}>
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
				{@const kind = rowInputKind(column.type)}
				<div class="grid gap-2">
					<label for={kind === 'boolean' ? undefined : `row-field-${column.name}`} class="text-sm font-medium">
						{titleOf(column)}{column.required ? ' *' : ''}
						{#if !reading}<span class="ml-1 font-normal text-muted-foreground">· {typeName(column.type)}</span>{/if}
					</label>
					{#if kind === 'boolean'}
						<div class="flex items-center gap-2">
							<SyncedCheckbox
								label={titleOf(column)}
								checked={boolDraft[column.name] ?? false}
								onToggle={(next) => (boolDraft = { ...boolDraft, [column.name]: next })}
							/>
							<span class="text-xs text-muted-foreground">{m.datastores_checked_means_true()}</span>
						</div>
					{:else if kind === 'datetime'}
						<Input
							id={`row-field-${column.name}`}
							type="datetime-local"
							value={draft[column.name] ?? ''}
							oninput={(event) => (draft = { ...draft, [column.name]: event.currentTarget.value })}
						/>
					{:else if kind === 'number'}
						<Input
							id={`row-field-${column.name}`}
							type="number"
							step={column.type === 'number' ? 'any' : '1'}
							value={draft[column.name] ?? ''}
							placeholder={column.type === 'reference' ? '1' : '0'}
							oninput={(event) => (draft = { ...draft, [column.name]: event.currentTarget.value })}
						/>
					{:else if kind === 'dateOnly'}
						<Input
							id={`row-field-${column.name}`}
							type="date"
							value={draft[column.name] ?? ''}
							oninput={(event) => (draft = { ...draft, [column.name]: event.currentTarget.value })}
						/>
					{:else if kind === 'options'}
						<OptionSelect
							id={`row-field-${column.name}`}
							value={draft[column.name] ?? ''}
							options={[{ value: '', label: m.datastores_choose_option() }, ...(column.options ?? []).map((option) => ({ value: option, label: option }))]}
							class="w-full"
							onchange={(next) => (draft = { ...draft, [column.name]: next })}
						/>
					{:else if kind === 'json'}
						<textarea
							id={`row-field-${column.name}`}
							value={draft[column.name] ?? ''}
							rows="3"
							spellcheck={false}
							class="rounded-md border border-input bg-background px-2 py-1 font-mono text-xs"
							oninput={(event) => (draft = { ...draft, [column.name]: event.currentTarget.value })}
						></textarea>
					{:else if kind === 'decimal'}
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
				{#if columnSuggestion}
					<Button type="button" variant="outline" size="xs" class="justify-self-start font-mono" onclick={() => { if (columnSuggestion) columnName = columnSuggestion; columnErrors.clear('name'); void tick().then(() => document.getElementById('column-name')?.focus()); }}>{m.datastores_column_name_use({ name: columnSuggestion })}</Button>
				{/if}
				<p id="column-name-hint" class="text-xs leading-5 text-muted-foreground">{m.datastores_column_name_hint()}</p>
			</div>
			<div class="grid gap-2">
				<label for="column-type" class="text-sm font-medium">{m.datastores_type_label()}</label>
				<OptionSelect
					id="column-type"
					bind:value={columnType}
					options={COLUMN_TYPES.map((option) => ({ value: option, label: typeName(option).toLowerCase() === option ? typeName(option) : `${typeName(option)} (${option})` }))}
					aria-invalid={columnErrors.of('type') ? 'true' : undefined}
					aria-describedby={describedBy(columnErrors.of('type') && 'column-type-error')}
					onchange={() => columnErrors.clear('type')}
					class="w-full"
				/>
				<FieldError id="column-type-error" text={columnErrors.of('type')} />
			</div>
			{#if columnFields.options}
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
			{#if columnFields.accept}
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
			{/if}
			{#if columnFields.references}
				<div class="grid gap-2">
					<label for="column-references" class="text-sm font-medium">{m.datastores_references_label()}</label>
					<OptionSelect
						id="column-references"
						bind:value={columnReferences}
						options={[{ value: '', label: m.datastores_references_choose() }, ...referenceTargets.map((target) => ({ value: target.id, label: target.name }))]}
						aria-invalid={columnErrors.of('references') ? 'true' : undefined}
						aria-describedby={describedBy(columnErrors.of('references') && 'column-references-error', 'column-references-hint')}
						onchange={() => columnErrors.clear('references')}
						class="w-full"
					/>
					<FieldError id="column-references-error" text={columnErrors.of('references')} />
					<p id="column-references-hint" class="text-xs leading-5 text-muted-foreground">{m.datastores_references_hint()}</p>
				</div>
			{:else if columnFields.default}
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
			{#if columnFields.required}
				<label class="flex cursor-pointer items-start gap-2 text-xs leading-5">
					<input type="checkbox" bind:checked={columnRequired} class="mt-1" />
					<span>
						{m.datastores_required_label()}
						<span class="block text-muted-foreground">{m.datastores_required_note()}</span>
					</span>
				</label>
			{/if}
			{#if columnFields.unique}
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

<Dialog.Root open={renaming !== null} onOpenChange={(open) => { if (!open && !savingRename) renaming = null; }}>
	<Dialog.Content aria-describedby="column-rename-description" onCloseAutoFocus={focusSearch}>
		<Dialog.Header>
			<Dialog.Title>{m.datastores_rename_column()}</Dialog.Title>
			<Dialog.Description id="column-rename-description">{m.datastores_rename_column_description()}</Dialog.Description>
		</Dialog.Header>
		<form bind:this={renameForm} novalidate class="grid gap-4" onsubmit={(event) => { event.preventDefault(); void commitRename(); }}>
			<div class="grid gap-2">
				<label for="column-rename" class="text-sm font-medium">{m.datastores_name_label()}</label>
				<Input
					id="column-rename"
					bind:value={renameValue}
					autocomplete="off"
					spellcheck={false}
					aria-invalid={renameError ? 'true' : undefined}
					aria-describedby={describedBy(renameError && 'column-rename-error', 'column-rename-hint')}
					oninput={() => (renameError = null)}
				/>
				<FieldError id="column-rename-error" text={renameError} />
				{#if renameSuggestion}
					<Button type="button" variant="outline" size="xs" class="justify-self-start font-mono" onclick={() => { if (renameSuggestion) renameValue = renameSuggestion; renameError = null; void tick().then(() => document.getElementById('column-rename')?.focus()); }}>{m.datastores_column_name_use({ name: renameSuggestion })}</Button>
				{/if}
				<p id="column-rename-hint" class="text-xs leading-5 text-muted-foreground">{m.datastores_column_name_hint()}</p>
			</div>
			<Dialog.Footer>
				<Button type="button" variant="outline" onclick={() => (renaming = null)} disabled={savingRename}>{m.datastores_cancel()}</Button>
				<Button type="submit" disabled={savingRename}>{savingRename ? m.datastores_saving() : m.datastores_rename_column()}</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>

<Dialog.Root open={deletingColumn !== null} onOpenChange={(open) => { if (!open) deletingColumn = null; }}>
	<Dialog.Content aria-describedby="column-delete-description" onCloseAutoFocus={focusSearch}>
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
	<Dialog.Content aria-describedby="rows-delete-description" onCloseAutoFocus={focusSearch}>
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
				<FilePicker
					id="transfer-file"
					accept=".csv,text/csv"
					fileName={transferFile?.name ?? null}
					onchange={(event) => {
						transferFile = event.currentTarget.files?.[0] ?? null;
						transferError = null;
					}}
				/>
				<p class="text-xs leading-5 text-muted-foreground">
					{m.datastores_import_header_note({ zone: importZone() })}
				</p>
			</div>
		{/if}

		{#if transferError}
			<p role="alert" class="text-xs leading-5 text-destructive">{transferError}</p>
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
								<span class="inline-flex items-center rounded-full border border-destructive/30 bg-destructive/10 px-2 py-0 text-2xs font-medium text-destructive">{severityLabel(issue.severity)}</span>
								<span class="font-mono text-2xs text-muted-foreground">{m.datastores_issue_line({ line: issue.line, column: issue.column })}</span>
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
