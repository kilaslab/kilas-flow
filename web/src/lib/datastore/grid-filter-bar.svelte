<script lang="ts">
	import ListFilter from '@lucide/svelte/icons/list-filter';
	import Plus from '@lucide/svelte/icons/plus';
	import X from '@lucide/svelte/icons/x';

	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import type { GridColumn } from './columns';
	import {
		compileRows,
		conditionLabel,
		conditionsFor,
		needsValue,
		newFilterRow,
		retargetRow,
		type ApiFilterCondition,
		type FilterConditionName,
		type FilterMatch,
		type FilterRow
	} from './grid-filter';

	/**
	 * The data table grid's condition filter (FEAT-9ep5pw): rows of column,
	 * operator and value, joined by all or any, sent as the API's own filter.
	 * Edits stay local until Apply, so typing a value does not query the
	 * table on every keystroke; Clear drops every condition at once.
	 */
	let {
		columns,
		active = 0,
		onApply
	}: {
		columns: GridColumn[];
		/** How many conditions the grid is filtered by now, for the toggle's count. */
		active?: number;
		onApply: (match: FilterMatch, conditions: ApiFilterCondition[]) => void;
	} = $props();

	let open = $state(false);
	let match = $state<FilterMatch>('and');
	let rows = $state<FilterRow[]>([]);
	let error = $state<string | null>(null);
	let sequence = 0;

	function addRow() {
		rows = [...rows, newFilterRow(++sequence, columns)];
		error = null;
	}

	function toggle() {
		open = !open;
		if (open && rows.length === 0 && columns.length > 0) addRow();
	}

	function update(id: number, change: Partial<FilterRow>) {
		rows = rows.map((row) => (row.id === id ? { ...row, ...change } : row));
		error = null;
	}

	function setColumn(id: number, name: string) {
		const column = columns.find((candidate) => candidate.name === name);
		if (!column) return;
		rows = rows.map((row) => (row.id === id ? retargetRow(row, column) : row));
		error = null;
	}

	function removeRow(id: number) {
		rows = rows.filter((row) => row.id !== id);
		error = null;
		if (rows.length === 0) onApply(match, []);
	}

	function apply() {
		const compiled = compileRows(rows, columns);
		if (!compiled.ok) {
			error = compiled.error;
			return;
		}
		error = null;
		onApply(match, compiled.conditions);
	}

	function clear() {
		rows = [];
		error = null;
		onApply(match, []);
	}

	function columnOf(row: FilterRow): GridColumn | undefined {
		return columns.find((candidate) => candidate.name === row.column);
	}
</script>

<div class="contents">
	<Button type="button" variant="outline" aria-expanded={open} aria-controls="datastore-filter-panel" onclick={toggle}>
		<ListFilter aria-hidden="true" />
		{active > 0 ? m.datastores_filter_toggle_active({ count: active }) : m.datastores_filter_toggle()}
	</Button>
	{#if open}
		<form
			id="datastore-filter-panel"
			aria-label={m.datastores_filter_panel_aria()}
			class="grid w-full gap-2 rounded-lg border border-border bg-muted/30 p-2"
			onsubmit={(event) => {
				event.preventDefault();
				apply();
			}}
		>
			{#if rows.length > 1}
				<div class="flex items-center gap-2 text-xs">
					<label for="datastore-filter-match" class="text-muted-foreground">{m.datastores_filter_match_label()}</label>
					<select id="datastore-filter-match" bind:value={match} class="h-7 rounded-md border border-input bg-background px-1 text-xs">
						<option value="and">{m.datastores_filter_match_all()}</option>
						<option value="or">{m.datastores_filter_match_any()}</option>
					</select>
				</div>
			{/if}
			<ul class="grid gap-2">
				{#each rows as row, index (row.id)}
					{@const column = columnOf(row)}
					<li class="flex flex-wrap items-center gap-2">
						<label for={`filter-column-${row.id}`} class="sr-only">{m.datastores_filter_column_aria({ index: index + 1 })}</label>
						<select
							id={`filter-column-${row.id}`}
							value={row.column}
							class="h-7 max-w-44 rounded-md border border-input bg-background px-1 text-xs"
							onchange={(event) => setColumn(row.id, event.currentTarget.value)}
						>
							{#each columns as option (option.name)}
								<option value={option.name}>{option.name}</option>
							{/each}
						</select>
						<label for={`filter-condition-${row.id}`} class="sr-only">{m.datastores_filter_condition_aria({ index: index + 1 })}</label>
						<select
							id={`filter-condition-${row.id}`}
							value={row.condition}
							class="h-7 rounded-md border border-input bg-background px-1 text-xs"
							onchange={(event) => update(row.id, { condition: event.currentTarget.value as FilterConditionName })}
						>
							{#each column ? conditionsFor(column) : [] as condition (condition)}
								<option value={condition}>{conditionLabel(condition)}</option>
							{/each}
						</select>
						{#if needsValue(row.condition)}
							<Input
								value={row.value}
								aria-label={m.datastores_filter_value_aria({ index: index + 1 })}
								placeholder={m.datastores_filter_value_placeholder()}
								class="h-7 max-w-52 text-xs"
								oninput={(event) => update(row.id, { value: event.currentTarget.value })}
							/>
						{/if}
						<Button
							type="button"
							variant="ghost"
							size="icon"
							class="size-7"
							aria-label={m.datastores_filter_remove_aria({ index: index + 1 })}
							onclick={() => removeRow(row.id)}
						>
							<X aria-hidden="true" class="size-3.5" />
						</Button>
					</li>
				{/each}
			</ul>
			{#if error}<p role="alert" class="text-xs text-destructive">{error}</p>{/if}
			<div class="flex flex-wrap gap-2">
				<Button type="button" variant="ghost" onclick={addRow} disabled={columns.length === 0}>
					<Plus aria-hidden="true" />{m.datastores_filter_add()}
				</Button>
				<Button type="submit" disabled={rows.length === 0}>{m.datastores_filter_apply()}</Button>
				<Button type="button" variant="outline" onclick={clear} disabled={rows.length === 0 && active === 0}>{m.datastores_filter_clear()}</Button>
			</div>
		</form>
	{/if}
</div>
