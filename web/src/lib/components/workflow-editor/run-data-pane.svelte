<script lang="ts" module>
	import type { DisplayMode } from '#lib/workflow-editor/run-data.js';

	/**
	 * The view each side was last read in, shared by every pane on the page:
	 * a reader who switched Output to JSON expects the next node's Output in
	 * JSON too. Until then Input opens as a schema, the list of fields to build
	 * from, and Output as a table, the rows the node produced.
	 */
	const lastMode = $state<{ in?: DisplayMode; out?: DisplayMode }>({});
</script>

<script lang="ts">
	import Braces from '@lucide/svelte/icons/braces';
	import Brackets from '@lucide/svelte/icons/brackets';
	import ChevronLeft from '@lucide/svelte/icons/chevron-left';
	import ChevronRight from '@lucide/svelte/icons/chevron-right';
	import CircleSlash from '@lucide/svelte/icons/circle-slash';
	import Hash from '@lucide/svelte/icons/hash';
	import Paperclip from '@lucide/svelte/icons/paperclip';
	import Search from '@lucide/svelte/icons/search';
	import ToggleLeft from '@lucide/svelte/icons/toggle-left';
	import Type from '@lucide/svelte/icons/type';
	import { untrack, type Component } from 'svelte';

	import OptionSelect from '#lib/components/dashboard/option-select.svelte';
	import RunDataLeftOut from '#lib/components/workflow-editor/run-data-left-out.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { isEmbedded } from '#lib/embed/embedded.js';
	import { dateLocale } from '#lib/i18n/date-locale.js';
	import * as m from '#lib/paraglide/messages.js';
	import { prettyJSON } from '#lib/workflow-editor/execution.js';
	import {
		cellText,
		fieldExpression,
		highlightParts,
		itemCount,
		matchingItems,
		PAGE_SIZES,
		pairedWith,
		runBranches,
		schemaOf,
		tableColumns,
		valueKind,
		withoutLineage,
		type RunBranch,
		type SchemaField,
		type ValueKind
	} from '#lib/workflow-editor/run-data.js';

	/**
	 * One side of a node run — what came in or what went out — readable as a
	 * table, as JSON or as a schema, with a search over the items.
	 *
	 * The execution inspector, the editor's Last run and the node view all draw
	 * a run through this, so the same item reads the same everywhere. The JSON
	 * view hides the engine's `pairedItem` lineage unless asked: it is
	 * bookkeeping, and it doubled the length of every small payload.
	 */
	let {
		value,
		slot,
		nodeKey,
		title,
		branchLabel,
		dragFields = false,
		fill = false,
		leftOut = 0,
		executionId = null,
		pairedLineage = null,
		onHoverItem
	}: {
		value: unknown;
		slot: 'in' | 'out';
		/** The node the run belongs to; a payload expanded on purpose stays expanded for it only. */
		nodeKey: string;
		/** Heading; defaults to Input or Output. */
		title?: string;
		/** A branch's name, e.g. an IF's "true"; defaults to the port. */
		branchLabel?: (port: number | string) => string;
		/** Schema fields can be dragged into a parameter as an expression. */
		dragFields?: boolean;
		/** Grow to the parent's height instead of capping the body. */
		fill?: boolean;
		/** How large the data is, in bytes, when there was too much of it to load. */
		leftOut?: number;
		/** The execution the data belongs to, to download what was left out. */
		executionId?: string | null;
		/**
		 * The lineage of the row hovered in the pane on the other side of the
		 * node. Rows that are the same item before or after it are marked, so
		 * a reader can follow one item through the node.
		 */
		pairedLineage?: string[] | null;
		/** Told the lineage of the table row under the pointer, and null when it leaves. */
		onHoverItem?: (lineage: string[] | null) => void;
	} = $props();

	const branches = $derived(leftOut > 0 ? [] : runBranches(value, slot));
	const structured = $derived(branches !== null);

	let branchKey = $state<string | null>(null);
	const branch = $derived<RunBranch | null>(branches?.find((candidate) => candidate.key === branchKey) ?? branches?.[0] ?? null);

	// A table writes a nested value as JSON in its cell. A host's customer reads
	// a single item as its fields instead, nested ones under their parent.
	const embedded = isEmbedded();
	const firstMode = $derived<DisplayMode>(slot === 'in' || (embedded && (branch?.items.length ?? 0) <= 1) ? 'schema' : 'table');
	const mode = $derived<DisplayMode>(structured ? (lastMode[slot] ?? firstMode) : 'json');

	let query = $state('');
	let showLineage = $state(false);
	let pageSize = $state<number>(PAGE_SIZES[0]);
	const pageSizeID = $props.id();
	const pageSizeOptions = PAGE_SIZES.map((size) => ({ value: String(size), label: String(size) }));
	let page = $state(0);

	// The row under the pointer, so it can say so while its partner is marked.
	let hoveredIndex = $state<number | null>(null);
	function hoverRow(index: number | null, lineage: string[] | null) {
		hoveredIndex = index;
		onHoverItem?.(lineage);
	}

	// A search, another page, branch or view can take the hovered row off
	// screen without the pointer leaving it, so the marking is dropped too.
	$effect(() => {
		void query;
		void page;
		void branch;
		void mode;
		void value;
		untrack(() => {
			if (hoveredIndex !== null) hoverRow(null, null);
		});
	});

	// A new node or a new search starts on the first page.
	let lastResetKey = '';
	$effect(() => {
		const key = `${nodeKey}|${query}|${branch?.key ?? ''}|${pageSize}`;
		if (key === lastResetKey) return;
		lastResetKey = key;
		page = 0;
	});

	const matches = $derived(branch ? matchingItems(branch.items, query) : []);
	const pageCount = $derived(Math.max(1, Math.ceil(matches.length / pageSize)));
	const pageIndexes = $derived(matches.slice(page * pageSize, page * pageSize + pageSize));
	const columns = $derived(branch ? tableColumns(branch.items) : { columns: [], hidden: 0, scalar: false });
	const hasBinary = $derived(branch?.items.some((item) => item.binary.length > 0) ?? false);
	const schema = $derived(branch ? schemaOf(matches.map((index) => branch.items[index])) : []);
	const total = $derived(branches ? itemCount(branches) : 0);
	// A trigger's item is often `{}`: a schema or table of it would be an empty
	// box, so it says that the items are there and carry nothing.
	const onlyEmpty = $derived(columns.columns.length === 0 && !columns.scalar && !hasBinary);

	/** Payloads over this size are drawn as JSON only on request (it hung the tab). */
	const LARGE_PAYLOAD_CHARS = 200_000;
	const jsonText = $derived(mode === 'json' ? prettyJSON(showLineage ? value : withoutLineage(value)) : '');
	let expanded = $state<Set<string>>(new Set());
	const expandKey = $derived(`${slot}:${nodeKey}`);

	function setMode(next: DisplayMode) {
		lastMode[slot] = next;
	}

	function itemsLabel(count: number): string {
		return count === 1 ? m.ndv_item_count_one() : m.ndv_item_count({ count: count.toLocaleString(dateLocale()) });
	}

	function labelOf(port: number | string): string {
		if (branchLabel) return branchLabel(port);
		return typeof port === 'number' ? m.ndv_output_branch({ index: port + 1 }) : port;
	}

	const KIND_ICON: Record<ValueKind | 'mixed', Component | null> = {
		string: Type,
		number: Hash,
		boolean: ToggleLeft,
		null: CircleSlash,
		empty: CircleSlash,
		object: Braces,
		array: Brackets,
		mixed: null
	};

	function dragField(event: DragEvent, field: SchemaField) {
		if (!event.dataTransfer) return;
		// text/plain is what an <input> or <textarea> inserts on drop, so the
		// expression lands in any parameter field without a drop handler.
		event.dataTransfer.setData('text/plain', fieldExpression(field.path));
		event.dataTransfer.effectAllowed = 'copy';
	}

	const modes: { id: DisplayMode; label: () => string }[] = [
		{ id: 'schema', label: m.ndv_mode_schema },
		{ id: 'table', label: m.ndv_mode_table },
		{ id: 'json', label: m.ndv_mode_json }
	];
</script>

{#snippet highlighted(text: string)}
	{#each highlightParts(text, query) as part, index (index)}{#if part.match}<mark class="rounded-sm bg-primary/25 text-foreground">{part.text}</mark>{:else}{part.text}{/if}{/each}
{/snippet}

{#snippet schemaRows(fields: SchemaField[], depth: number)}
	{#each fields as field (field.path)}
		{@const Icon = KIND_ICON[field.kind]}
		<li>
			<!-- svelte-ignore a11y_no_static_element_interactions (dragging a field is a mouse shortcut for typing its expression; the field path is in the title and the JSON view) -->
			<div
				class="flex min-w-0 items-center gap-2 rounded-md py-1 pr-2 {dragFields ? 'cursor-grab hover:bg-muted active:cursor-grabbing' : ''}"
				style:padding-left="{depth * 16 + 4}px"
				draggable={dragFields ? 'true' : undefined}
				ondragstart={dragFields ? (event) => dragField(event, field) : undefined}
				title={dragFields ? m.ndv_drag_field_hint({ expression: fieldExpression(field.path) }) : field.path}
				data-schema-field={field.path}
			>
				<span class="grid size-4 shrink-0 place-items-center text-muted-foreground" role="img" aria-label={field.kind}>
					{#if Icon}<Icon aria-hidden="true" class="size-3.5" />{:else}<span aria-hidden="true" class="text-2xs">±</span>{/if}
				</span>
				<span class="shrink-0 rounded-sm bg-muted px-1 font-mono text-2xs leading-5">{@render highlighted(field.key)}</span>
				{#if field.sample !== undefined}
					<span class="min-w-0 truncate text-xs text-muted-foreground {field.kind === 'null' ? 'italic' : ''}">{@render highlighted(field.sample)}</span>
				{:else if field.children.length === 0 && (field.kind === 'object' || field.kind === 'array')}
					<span class="text-xs italic text-muted-foreground">{m.ndv_schema_empty()}</span>
				{/if}
			</div>
			{#if field.children.length > 0}
				<ul>{@render schemaRows(field.children, depth + 1)}</ul>
			{/if}
		</li>
	{/each}
{/snippet}

<!-- Filling a column of the node view it is that column's content, and the
     column is the region with this name: two of one name cannot be told apart. -->
<section class="flex min-h-0 flex-col {fill ? 'h-full' : ''}" data-run-pane={slot} aria-label={fill ? undefined : title ?? (slot === 'in' ? m.executions_input() : m.executions_output())}>
	<header class="flex shrink-0 flex-wrap items-center gap-2 pb-2">
		<h3 class="text-sm font-medium">{title ?? (slot === 'in' ? m.executions_input() : m.executions_output())}</h3>
		{#if structured && !leftOut}
			<span class="text-xs text-muted-foreground" data-testid="run-pane-count">{query.trim() && branch ? m.ndv_search_matches({ shown: matches.length.toLocaleString(dateLocale()), total: itemsLabel(branch.items.length) }) : itemsLabel(total)}</span>
		{/if}
		<!-- In a narrow column of the node view the search field gives way first,
		     then goes on a line of its own: a row wider than the column used to push
		     the whole dialog sideways. -->
		<span class="ml-auto flex min-w-0 flex-wrap items-center justify-end gap-2">
			{#if structured && total > 0}
				<label class="focus-within-ring flex h-6 max-w-32 min-w-16 flex-[1_1_4rem] items-center gap-1 rounded-md border border-border px-2">
					<Search aria-hidden="true" class="size-3.5 shrink-0 text-muted-foreground" />
					<span class="sr-only">{m.ndv_search_aria({ pane: title ?? (slot === 'in' ? m.executions_input() : m.executions_output()) })}</span>
					<input bind:value={query} class="focus-delegate min-w-0 flex-1 bg-transparent text-xs placeholder:text-muted-foreground" placeholder={m.ndv_search_placeholder()} />
				</label>
			{/if}
			{#if structured && !leftOut}
				<span role="radiogroup" aria-label={m.ndv_mode_aria()} class="inline-flex items-center rounded-md border border-border">
					{#each modes as option (option.id)}
						<button
							type="button"
							role="radio"
							aria-checked={mode === option.id}
							data-mode={option.id}
							class="h-6 rounded-sm px-2 text-xs transition-colors focus-visible:outline-2 focus-visible:outline-offset-1 {mode === option.id ? 'bg-muted font-medium text-foreground' : 'text-muted-foreground hover:text-foreground'}"
							onclick={() => setMode(option.id)}>{option.label()}</button
						>
					{/each}
				</span>
			{/if}
		</span>
	</header>

	{#if branches && branches.length > 1}
		<div role="tablist" aria-label={m.ndv_branches_aria()} class="flex shrink-0 flex-wrap gap-1 pb-2">
			{#each branches as candidate (candidate.key)}
				<button
					type="button"
					role="tab"
					aria-selected={branch?.key === candidate.key}
					class="h-6 rounded-md border px-2 text-xs transition-colors focus-visible:outline-2 focus-visible:outline-offset-1 {branch?.key === candidate.key ? 'border-border bg-muted font-medium text-foreground' : 'border-transparent text-muted-foreground hover:text-foreground'}"
					onclick={() => (branchKey = candidate.key)}>{labelOf(candidate.port)} · {itemsLabel(candidate.items.length)}</button
				>
			{/each}
		</div>
	{/if}

	<div class="min-h-0 overflow-auto rounded-lg border border-border {fill ? 'flex-1' : 'max-h-96'}" data-run-body={mode}>
		{#if leftOut > 0}
			<RunDataLeftOut bytes={leftOut} {executionId} />
		{:else if mode === 'json'}
			{#if jsonText.length > LARGE_PAYLOAD_CHARS && !expanded.has(expandKey)}
				<div class="p-3">
					<p class="text-xs leading-5 text-muted-foreground">{m.executions_payload_too_large({ count: jsonText.length.toLocaleString(dateLocale()) })}</p>
					<Button class="mt-2" variant="outline" onclick={() => (expanded = new Set(expanded).add(expandKey))}>{m.executions_show_anyway()}</Button>
				</div>
			{:else}
				<pre data-run-payload={slot} class="bg-muted p-3 font-mono text-2xs leading-5 break-all whitespace-pre-wrap">{jsonText}</pre>
			{/if}
		{:else if !branch || branch.items.length === 0}
			<div class="px-3 py-6 text-center">
				<p class="text-xs font-medium">{m.ndv_no_items()}</p>
				<p class="mt-1 text-xs text-muted-foreground">{slot === 'in' ? m.ndv_no_items_in() : m.ndv_no_items_out()}</p>
			</div>
		{:else if matches.length === 0}
			<p class="px-3 py-6 text-center text-xs text-muted-foreground">{m.ndv_no_match({ query: query.trim() })}</p>
		{:else if onlyEmpty}
			<p class="px-3 py-6 text-center text-xs text-muted-foreground" data-testid="run-only-empty">{m.ndv_only_empty({ count: itemsLabel(matches.length) })}</p>
		{:else if mode === 'schema'}
			<ul class="p-1" aria-label={m.ndv_mode_schema()}>{@render schemaRows(schema, 0)}</ul>
		{:else}
			<table class="w-full border-collapse text-xs" data-testid="run-table">
				<thead class="sticky top-0 z-10 bg-card">
					<tr class="border-b border-border text-left">
						<th scope="col" class="w-8 px-2 py-1 font-medium text-muted-foreground">#</th>
						{#if columns.scalar && columns.columns.length === 0}
							<th scope="col" class="px-2 py-1 font-medium">{m.ndv_value_column()}</th>
						{/if}
						{#each columns.columns as column (column)}
							<th scope="col" class="max-w-60 truncate px-2 py-1 font-medium whitespace-nowrap">{@render highlighted(column)}</th>
						{/each}
						{#if hasBinary}
							<th scope="col" class="px-2 py-1 font-medium">{m.ndv_binary_column()}</th>
						{/if}
					</tr>
				</thead>
				<!-- svelte-ignore a11y_no_noninteractive_element_interactions (leaving the rows only clears the partner marking) -->
				<tbody onmouseleave={onHoverItem ? () => hoverRow(null, null) : undefined}>
					{#each pageIndexes as index (index)}
						{@const item = branch.items[index]}
						{@const record = item.json !== null && typeof item.json === 'object' && !Array.isArray(item.json) ? (item.json as Record<string, unknown>) : null}
						{@const paired = pairedWith(pairedLineage, item.lineage)}
						<!-- svelte-ignore a11y_no_noninteractive_element_interactions (hovering a row only marks its partner on the other side; the data is the same without it) -->
						<tr
							class="border-b border-border last:border-b-0 {paired ? 'bg-(--kf-selection-row) shadow-[inset_2px_0_0_var(--kf-selection)]' : 'hover:bg-muted/50'}"
							data-item-index={index}
							data-paired={paired ? 'true' : undefined}
							data-hovered={hoveredIndex === index ? 'true' : undefined}
							onmouseenter={onHoverItem ? () => hoverRow(index, item.lineage ?? null) : undefined}
						>
							<td class="px-2 py-1 align-top text-muted-foreground tabular-nums">{index + 1}</td>
							{#if columns.scalar && columns.columns.length === 0}
								<td class="px-2 py-1 align-top">{@render highlighted(cellText(item.json))}</td>
							{/if}
							{#each columns.columns as column (column)}
								{@const cell = record ? record[column] : undefined}
								{@const kind = valueKind(cell)}
								<td class="max-w-60 px-2 py-1 align-top break-words {kind === 'null' || kind === 'empty' ? 'italic text-muted-foreground' : kind === 'object' || kind === 'array' ? 'font-mono text-2xs' : ''}">
									{#if kind === 'empty'}<span class="sr-only">{m.ndv_cell_empty()}</span>{:else}{@render highlighted(cellText(cell))}{/if}
								</td>
							{/each}
							{#if hasBinary}
								<td class="px-2 py-1 align-top">
									{#if item.binary.length > 0}
										<span class="inline-flex items-center gap-1 text-muted-foreground"><Paperclip aria-hidden="true" class="size-3.5" />{item.binary.join(', ')}</span>
									{/if}
								</td>
							{/if}
						</tr>
					{/each}
				</tbody>
			</table>
			{#if columns.hidden > 0}
				<p class="border-t border-border px-2 py-1 text-xs text-muted-foreground">{m.ndv_more_columns({ count: columns.hidden })}</p>
			{/if}
		{/if}
	</div>

	{#if mode === 'json' && structured}
		<label class="mt-2 flex shrink-0 items-center gap-2 text-xs text-muted-foreground">
			<input type="checkbox" bind:checked={showLineage} class="size-3.5" />
			{m.ndv_show_lineage()}
		</label>
	{:else if mode === 'table' && matches.length > PAGE_SIZES[0]}
		<nav aria-label={m.ndv_pages_aria()} class="mt-2 flex shrink-0 items-center gap-2 text-xs text-muted-foreground">
			<button type="button" class="grid size-6 place-items-center rounded-md border border-border transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-1 disabled:opacity-40" disabled={page === 0} aria-label={m.ndv_previous_page()} onclick={() => (page = Math.max(page - 1, 0))}>
				<ChevronLeft aria-hidden="true" class="size-3.5" />
			</button>
			<span class="tabular-nums">{m.ndv_page_range({ from: (page * pageSize + 1).toLocaleString(dateLocale()), to: Math.min((page + 1) * pageSize, matches.length).toLocaleString(dateLocale()), total: matches.length.toLocaleString(dateLocale()) })}</span>
			<button type="button" class="grid size-6 place-items-center rounded-md border border-border transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-offset-1 disabled:opacity-40" disabled={page >= pageCount - 1} aria-label={m.ndv_next_page()} onclick={() => (page = Math.min(page + 1, pageCount - 1))}>
				<ChevronRight aria-hidden="true" class="size-3.5" />
			</button>
			<!-- The label sits beside the styled select rather than around it, so
			     the trigger's name is "Per page" and not its shown value too. -->
			<span class="ml-auto flex items-center gap-1">
				<label for={`${pageSizeID}-page-size`}>{m.ndv_page_size()}</label>
				<OptionSelect id={`${pageSizeID}-page-size`} value={String(pageSize)} options={pageSizeOptions} class="h-6 min-w-14 tabular-nums" contentClass="min-w-14" onchange={(size) => (pageSize = Number(size))} />
			</span>
		</nav>
	{/if}
</section>
