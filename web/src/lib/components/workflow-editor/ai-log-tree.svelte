<script lang="ts">
	import { SvelteSet } from 'svelte/reactivity';
	import Check from '@lucide/svelte/icons/check';
	import ChevronRight from '@lucide/svelte/icons/chevron-right';
	import Clock from '@lucide/svelte/icons/clock';
	import LoaderCircle from '@lucide/svelte/icons/loader-circle';
	import Sparkles from '@lucide/svelte/icons/sparkles';
	import Wrench from '@lucide/svelte/icons/wrench';
	import X from '@lucide/svelte/icons/x';

	import { dateLocale } from '#lib/i18n/date-locale.js';
	import * as m from '#lib/paraglide/messages.js';
	import { callTag, totalTokens, type AiLog } from '#lib/workflow-editor/ai-log.svelte.js';
	import { formatDuration } from '#lib/workflow-editor/execution.js';

	/**
	 * The calls of one AI node as a tree: a model call, the tools it asked
	 * for under it, and the calls a tool made under that.
	 *
	 * Each row reads its own call from the log by id, so a live event redraws
	 * the row it is about and nothing else. The rows are siblings in the DOM
	 * and carry their depth as `aria-level` — the flat form of the WAI-ARIA
	 * tree — which is what lets a row be the focused element with a focus ring
	 * of its own. Selection follows focus: the detail beside the tree shows
	 * the row the arrow keys are on.
	 */
	let {
		log,
		roots,
		label,
		flat = false,
		selected = $bindable(null)
	}: {
		log: AiLog;
		/** The ids of the top-level rows, in order. */
		roots: string[];
		label: string;
		/** Lists `roots` alone, without the calls under them. */
		flat?: boolean;
		selected?: string | null;
	} = $props();

	const collapsed = new SvelteSet<string>();
	let tree: HTMLDivElement | undefined = $state();

	// The one row in the tab sequence: the selected one when it is in this
	// tree, else the first.
	const tabStop = $derived(selected && holds(selected) ? selected : roots[0]);

	/** Whether a call is one of this tree's rows. */
	function holds(id: string): boolean {
		let top = id;
		if (!flat) {
			for (let parent = log.calls.get(top)?.parentId; parent && log.calls.has(parent); parent = log.calls.get(top)?.parentId) top = parent;
		}
		return roots.includes(top);
	}
	// Items are named on the rows only when the node processed more than one.
	const manyItems = $derived(roots.some((id) => (log.calls.get(id)?.item ?? 0) > 0));

	function childrenOf(id: string): string[] {
		return flat ? [] : (log.children.get(id) ?? []);
	}

	function rows(): HTMLElement[] {
		return tree ? Array.from(tree.querySelectorAll<HTMLElement>('[role="treeitem"]')) : [];
	}

	function focusRow(id: string | undefined) {
		if (!id) return;
		selected = id;
		rows()
			.find((row) => row.dataset.call === id)
			?.focus();
	}

	function onKeydown(event: KeyboardEvent) {
		const current = (event.target as HTMLElement).closest<HTMLElement>('[role="treeitem"]');
		const id = current?.dataset.call;
		if (!current || !id) return;
		const visible = rows();
		const index = visible.indexOf(current);
		const kids = childrenOf(id);
		let next: string | undefined;
		switch (event.key) {
			case 'ArrowDown':
				next = visible[index + 1]?.dataset.call;
				break;
			case 'ArrowUp':
				next = visible[index - 1]?.dataset.call;
				break;
			case 'Home':
				next = visible[0]?.dataset.call;
				break;
			case 'End':
				next = visible.at(-1)?.dataset.call;
				break;
			case 'ArrowRight':
				if (kids.length === 0) return;
				if (collapsed.has(id)) collapsed.delete(id);
				else next = kids[0];
				break;
			case 'ArrowLeft':
				if (kids.length > 0 && !collapsed.has(id)) collapsed.add(id);
				else next = current.dataset.parent || undefined;
				break;
			case 'Enter':
			case ' ':
				selected = id;
				break;
			default:
				return;
		}
		event.preventDefault();
		focusRow(next);
	}

	function toggle(event: MouseEvent, id: string) {
		event.stopPropagation();
		if (collapsed.has(id)) collapsed.delete(id);
		else collapsed.add(id);
	}

	const statusLabels: Record<string, () => string> = {
		running: m.executions_ai_status_running,
		waiting: m.executions_status_waiting,
		completed: m.executions_ai_status_completed,
		failed: m.executions_ai_status_failed
	};
</script>

{#snippet row(id: string, level: number, parent: string, position: number, size: number)}
	{@const call = log.calls.get(id)}
	{#if call}
		{@const kids = childrenOf(id)}
		{@const open = !collapsed.has(id)}
		{@const tokens = totalTokens(call)}
		{@const tag = callTag(call)}
		<!-- The tree handles the keys for every row (onKeydown), so a row needs
		     no key handler of its own beside its click. -->
		<!-- svelte-ignore a11y_click_events_have_key_events -->
		<div
			role="treeitem"
			data-call={id}
			data-parent={parent}
			data-testid="ai-call-row"
			aria-level={level}
			aria-posinset={position}
			aria-setsize={size}
			aria-selected={selected === id}
			aria-expanded={kids.length > 0 ? open : undefined}
			tabindex={tabStop === id ? 0 : -1}
			class="focus-inset flex h-7 cursor-default items-center gap-1 pr-2 text-xs transition-colors duration-(--kf-dur-fast) hover:bg-(--kf-hover) focus-visible:outline-2 focus-visible:outline-ring aria-selected:bg-(--kf-selection-row) aria-selected:shadow-[inset_2px_0_0_var(--kf-selection)]"
			style:padding-left="{8 + (level - 1) * 16}px"
			onclick={() => (selected = id)}
			onfocus={() => (selected = id)}
		>
			{#if kids.length > 0}
				<!-- The arrow keys open and close a row; this is the same thing
				     for a pointer, so it is not a second tab stop. -->
				<span aria-hidden="true" class="grid size-4 shrink-0 place-items-center rounded-(--kf-radius-xs) text-muted-foreground hover:bg-(--kf-pressed)" onclick={(event) => toggle(event, id)}>
					<ChevronRight class="size-3.5 transition-transform duration-(--kf-dur-fast) motion-reduce:transition-none {open ? 'rotate-90' : ''}" />
				</span>
			{:else}
				<span aria-hidden="true" class="size-4 shrink-0"></span>
			{/if}
			{#if call.kind === 'tool'}
				<Wrench aria-hidden="true" class="size-3.5 shrink-0 text-muted-foreground" />
			{:else}
				<Sparkles aria-hidden="true" class="size-3.5 shrink-0 text-muted-foreground" />
			{/if}
			<span class="sr-only">{call.kind === 'tool' ? m.executions_ai_kind_tool() : m.executions_ai_kind_model()}:</span>
			<span class="min-w-0 truncate font-medium" title={call.name}>{call.name}</span>
			{#if manyItems && level === 1}
				<span class="shrink-0 text-muted-foreground">{m.executions_ai_item({ n: call.item + 1 })}</span>
			{/if}
			{#if tag}
				<span data-testid="ai-call-tag" class="shrink-0 text-muted-foreground">{tag.kind === 'step' ? m.executions_ai_step({ n: tag.n }) : tag.kind === 'summary' ? m.executions_ai_summary() : m.executions_ai_repair({ n: tag.n })}</span>
			{/if}
			<span class="ml-auto flex shrink-0 items-center gap-2 pl-2 text-muted-foreground tabular-nums">
				<!-- In a narrow list the name comes first: "s." beside its tokens said
				     nothing, and the call's detail has them. -->
				{#if tokens !== null}<span class="hidden @3xs:inline">{m.executions_ai_tokens({ count: tokens.toLocaleString(dateLocale()) })}</span>{/if}
				{#if call.durationMs !== undefined}<span>{formatDuration(call.durationMs)}</span>{/if}
				{#if call.status === 'running'}
					<LoaderCircle aria-hidden="true" class="size-3.5 animate-spin text-(--kf-info) motion-reduce:animate-none" />
				{:else if call.status === 'waiting'}
					<Clock aria-hidden="true" class="size-3.5 text-(--kf-info)" />
				{:else if call.status === 'failed'}
					<X aria-hidden="true" class="size-3.5 text-(--kf-danger)" />
				{:else}
					<Check aria-hidden="true" class="size-3.5 text-(--kf-success)" />
				{/if}
				<span class="sr-only">{(statusLabels[call.status] ?? statusLabels.completed)()}</span>
			</span>
		</div>
		{#if open}
			{#each kids as kid, index (kid)}
				{@render row(kid, level + 1, id, index + 1, kids.length)}
			{/each}
		{/if}
	{/if}
{/snippet}

<!-- svelte-ignore a11y_interactive_supports_focus -->
<div bind:this={tree} class="@container" role="tree" aria-label={label} onkeydown={onKeydown}>
	{#each roots as id, index (id)}
		{@render row(id, 1, '', index + 1, roots.length)}
	{/each}
</div>
