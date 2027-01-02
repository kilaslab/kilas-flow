<script lang="ts">
	import { onDestroy, tick, untrack } from 'svelte';

	import Check from '@lucide/svelte/icons/check';
	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import ChevronUp from '@lucide/svelte/icons/chevron-up';
	import Logs from '@lucide/svelte/icons/logs';
	import MessageCircle from '@lucide/svelte/icons/message-circle';
	import RotateCcw from '@lucide/svelte/icons/rotate-ccw';

	import type { Connection, Definition, ExecutionResource, Node as WorkflowNode } from '#lib/api/generated/models/index.js';
	import { dateLocale } from '#lib/i18n/date-locale.js';
	import * as m from '#lib/paraglide/messages.js';
	import { AiLog } from '#lib/workflow-editor/ai-log.svelte.js';
	import type { ChatSendPayload } from '#lib/workflow-editor/chat.js';
	import { chatKeeper } from '#lib/workflow-editor/chat-kept.js';
	import { ChatSession } from '#lib/workflow-editor/chat-session.svelte.js';
	import { copyToClipboard } from '#lib/clipboard.js';
	import { CopyFeedback } from '#lib/workflow-editor/copy-feedback.svelte.js';
	import type { ExecutionEvent } from '#lib/workflow-editor/event-stream.svelte.js';
	import {
		CHAT_WIDTH_MIN,
		DOCK_HEIGHT_MIN,
		DOCK_RESIZE_STEP,
		DOCK_STRIP_HEIGHT,
		clampChatWidth,
		clampDockHeight,
		dockLayout,
		setChatWidth,
		setDockHeight,
		setDockOpen,
		showsOneColumn,
		startChatResize,
		startDockResize
	} from '#lib/workflow-editor/logs-dock.svelte.js';
	import { mediaQuery } from '#lib/workflow-editor/media.svelte.js';
	import type { RunLog } from '#lib/workflow-editor/run-log.svelte.js';
	import { runOverview } from '#lib/workflow-editor/run-overview.js';
	import type { CanvasValidationIssue } from '#lib/workflow-editor/validation.js';

	import ChatColumn from './chat-column.svelte';
	import LogsColumn from './logs-column.svelte';

	/**
	 * The dock under the canvas (FEAT-rwitwa): the Chat Trigger's test chat on
	 * the left and the run it started on the right, the way n8n lays them out,
	 * drawn in this editor's own tokens.
	 *
	 * A workflow without a chat trigger gets the Logs column alone, which is the
	 * AI logs strip this replaces, and only where that strip used to appear.
	 * Collapsed, the dock is its header strip; open, it is as tall as the
	 * person dragged it. Both are the person's own choices and outlive the page
	 * (logs-dock.svelte.ts). A run that makes its first AI call opens it too
	 * (`revealed`), for this editor only: that is never stored, so a collapse
	 * stays collapsed after a reload and another workflow does not open on an
	 * empty dock.
	 */
	let {
		workflowId = '',
		chatOwner = null,
		chatTriggerId = null,
		chatNodes = [],
		chatMemory = false,
		chatMemoryMinutes = null,
		chatResponseNodes = false,
		dirty = false,
		unsaved = dirty,
		running = false,
		onSendChat,
		onLoadChatRun,
		onFollowChatRun,
		onReplyChat,
		onAbandonChat,
		onFocusIssue,
		readIssues,
		aiLog,
		runLog,
		nodes,
		connections = [],
		definitions,
		nodeName,
		selectedNodeId = null,
		onSelectNode,
		revealed = $bindable(false)
	}: {
		/** The workflow whose chat this tab keeps across a reload, and whose chat it is (AuthMode.callerId); null keeps nothing. */
		workflowId?: string;
		chatOwner?: string | null;
		/** The chat trigger on the canvas; null shows the Logs column alone. */
		chatTriggerId?: string | null;
		chatNodes?: { id: string; name: string; type?: string; parameters?: unknown }[];
		chatMemory?: boolean;
		/** How long the connected memory keeps a message; null when that is not known. */
		chatMemoryMinutes?: number | null;
		/** The chat trigger answers through Respond to Chat nodes (response mode responseNodes). */
		chatResponseNodes?: boolean;
		dirty?: boolean;
		/** The changes wait for somebody to save them: autosave is off, or does not get through. */
		unsaved?: boolean;
		/** A run of this workflow is in flight, whoever started it. */
		running?: boolean;
		onSendChat: (payload: ChatSendPayload, onEvent: (event: ExecutionEvent) => void, onQueued: (executionId: string) => void) => Promise<ExecutionResource>;
		/** Reads a run of the chat back after a reload. */
		onLoadChatRun?: (executionId: string) => Promise<ExecutionResource>;
		/** Follows a run of the chat that a reload interrupted. */
		onFollowChatRun?: (executionId: string, onEvent: (event: ExecutionEvent) => void) => Promise<ExecutionResource>;
		/** Answers a Respond to Chat node's question in a run the chat started; absent, a waiting run is not answered here. */
		onReplyChat?: (executionId: string, payload: ChatSendPayload, onEvent: (event: ExecutionEvent) => void, after: number, until?: string) => Promise<ExecutionResource>;
		/** Cancels a run left waiting for the chat's answer: the session is reset, or the editor left (`leaving`). */
		onAbandonChat?: (executionId: string, leaving?: boolean) => Promise<void>;
		onFocusIssue?: (issue: CanvasValidationIssue) => void;
		/** The server's issues in the words the canvas uses for them, those fixed since left out. */
		readIssues?: (issues: CanvasValidationIssue[]) => CanvasValidationIssue[];
		/** The editor's latest run: its calls and its steps. */
		aiLog: AiLog;
		runLog: RunLog;
		nodes: WorkflowNode[];
		/** The canvas's wiring, for which nodes are an agent's sub-nodes. */
		connections?: Connection[];
		definitions: Definition[];
		nodeName: (id: string) => string;
		selectedNodeId?: string | null;
		onSelectNode: (id: string) => void;
		/** Opened by the editor for a run's first AI call, until the person toggles the dock themselves. */
		revealed?: boolean;
	} = $props();

	const hasChat = $derived(chatTriggerId !== null);

	// The conversation outlives the collapsed dock, which unmounts the column.
	const session = new ChatSession({
		send: (payload, onEvent, onQueued) => onSendChat(payload, onEvent, onQueued),
		triggerNodeId: () => chatTriggerId ?? '',
		nodes: () => chatNodes,
		busy: () => running,
		respondsWithNodes: () => chatResponseNodes,
		reply: (executionId, payload, onEvent, after, until) => {
			if (!onReplyChat) throw new Error(m.editor_chat_reply_unavailable());
			return onReplyChat(executionId, payload, onEvent, after, until);
		},
		abandon: (executionId, leaving) => onAbandonChat?.(executionId, leaving) ?? Promise.resolve(),
		// An editor is one workflow's for its whole life.
		kept: untrack(() => chatKeeper(workflowId, chatOwner)),
		load: untrack(() => onLoadChatRun),
		follow: untrack(() => onFollowChatRun),
		memoryMinutes: () => chatMemoryMinutes
	});
	// A reload, or coming back to the editor in the same tab, brings the
	// conversation back, once there is a chat to show it in.
	$effect(() => {
		if (hasChat) untrack(() => void session.restore());
	});
	// Leaving the editor may be for good: a run still waiting for its answer
	// is cancelled rather than left until it expires. pagehide covers a closed
	// tab or a full reload, which never destroy the component.
	onDestroy(() => session.leave());
	// The write goes through the app's one copy helper, so success and failure
	// are announced by its toast like every other copy button (FEAT-3ykb4v);
	// the feedback here is only the control's own tick.
	const copy = new CopyFeedback(copyToClipboard);
	$effect(() => () => copy.clear());

	// Any new run is the one to follow; a run picked from an older message
	// gives way to it (ChatSession.runningChanged).
	$effect(() => {
		const now = running;
		untrack(() => session.runningChanged(now));
	});

	const picked = $derived(hasChat ? session.selectedExecution : null);
	const pickedLog = new AiLog();
	$effect(() => {
		const execution = picked;
		untrack(() => {
			pickedLog.clear();
			if (execution) pickedLog.seed(execution.nodeRuns);
		});
	});
	const shownRows = $derived(picked ? runOverview(picked.nodeRuns) : runLog.rows);
	const shownLog = $derived(picked ? pickedLog : aiLog);
	const calls = $derived(shownLog.calls.size);

	let root = $state<HTMLElement>();
	// Seeded from the window, so a stored size is clamped to something near
	// the editor from the first paint, before the observers report.
	let dockWidth = $state(typeof window === 'undefined' ? 0 : window.innerWidth);
	let editorHeight = $state(typeof window === 'undefined' ? 0 : window.innerHeight);

	// Below lg, or in a dock too narrow for both columns' minimums, there is
	// room for one column: the headers become the switch between them. The
	// one shown is the column the person used last (`pane`): side by side,
	// a pointer or focus in a column, or a step picked in the Logs column,
	// makes it that column, so a dock that narrows keeps showing what they
	// were working in. Before either is used it is the chat.
	const narrowWindow = mediaQuery('(max-width: 1023.98px)');
	const narrow = $derived(showsOneColumn(narrowWindow.current, dockWidth));
	let pane = $state<'chat' | 'logs'>('chat');
	const showsChat = $derived(hasChat && (!narrow || pane === 'chat'));
	const showsLogs = $derived(!hasChat || !narrow || pane === 'logs');
	let chatWrap = $state<HTMLElement>();
	let logsWrap = $state<HTMLElement>();
	// The column that holds focus is never the one a narrowing unmounts,
	// even where the last pointer went to the other one without moving focus.
	// A pre effect, so `pane` is settled before the columns render.
	$effect.pre(() => {
		if (!narrow) return;
		untrack(() => {
			const active = typeof document === 'undefined' ? null : document.activeElement;
			if (!active) return;
			if (chatWrap?.contains(active)) pane = 'chat';
			else if (logsWrap?.contains(active)) pane = 'logs';
		});
	});
	// The dock's 70 % cap is of the column it shares with the canvas.
	$effect(() => {
		const parent = root?.parentElement;
		if (!parent) return;
		const observer = new ResizeObserver(() => (editorHeight = parent.clientHeight));
		observer.observe(parent);
		return () => observer.disconnect();
	});
	const height = $derived(clampDockHeight(dockLayout.height, editorHeight));
	const heightMax = $derived(editorHeight > 0 ? clampDockHeight(Number.MAX_SAFE_INTEGER, editorHeight) : undefined);
	const chatWidth = $derived(clampChatWidth(dockLayout.chatWidth, dockWidth));
	const open = $derived(dockLayout.open || revealed);

	let chatColumn = $state<ReturnType<typeof ChatColumn>>();
	let toggleButton = $state<HTMLButtonElement>();
	/**
	 * The control on the canvas that opened the chat — the canvas's Open chat
	 * button or the Chat Trigger's own — which Escape gives focus back to.
	 * Not state: nothing renders from it.
	 */
	let chatOpener: HTMLElement | null = null;

	/** The person opened or collapsed the dock: their choice, stored, and the end of a run's reveal. */
	function setOpen(next: boolean) {
		revealed = false;
		setDockOpen(next);
	}

	/**
	 * Opens the dock on the chat and puts the caret in its input. `opener` is
	 * the canvas control that asked, which Escape returns focus to.
	 */
	export async function openChat(opener: HTMLElement | null = null): Promise<void> {
		chatOpener = opener;
		setOpen(true);
		pane = 'chat';
		await tick();
		chatColumn?.focus();
	}

	/** Whether the chat is on screen: the dock open on its Chat column. */
	export function chatShown(): boolean {
		return open && showsChat;
	}

	/**
	 * The canvas's Open chat / Hide chat button: hides the chat when it is
	 * shown, and otherwise opens it — which, in a dock showing its Logs
	 * column alone, switches to the chat rather than collapsing.
	 */
	export function toggleChat(opener: HTMLElement | null = null): void {
		if (chatShown()) {
			chatOpener = null;
			setOpen(false);
			return;
		}
		void openChat(opener);
	}

	function toggle() {
		chatOpener = null;
		setOpen(!open);
	}

	/** A column header: in one-column mode it picks the column, and otherwise it collapses or opens the dock. */
	function header(which: 'chat' | 'logs') {
		if (narrow && hasChat && (pane !== which || !open)) {
			pane = which;
			setOpen(true);
			return;
		}
		toggle();
	}

	function collapseFromChat() {
		// The column that held focus is gone: focus goes back to the canvas
		// control that opened the chat, or else to the chevron, where the dock
		// can come back from.
		const opener = chatOpener?.isConnected ? chatOpener : null;
		chatOpener = null;
		setOpen(false);
		// The opener may be a node's pill near the canvas's edge: focusing it
		// must not scroll the canvas (as canvas-focus.ts focuses a node).
		void tick().then(() => (opener ?? toggleButton)?.focus({ preventScroll: true }));
	}

	/**
	 * A message's Show in logs: the logs are the column in use now, so in
	 * one-column mode the dock switches to them, and a dock that narrows
	 * later shows them.
	 */
	function showPickedRun() {
		pane = 'logs';
	}

	/** A step picked in the Logs column selects its node, and makes the logs the column in use. */
	function selectStep(nodeId: string) {
		pane = 'logs';
		onSelectNode(nodeId);
	}

	function resetSession() {
		session.reset();
		chatColumn?.focus();
	}

	function onHeightKey(event: KeyboardEvent) {
		const step = event.key === 'ArrowUp' ? DOCK_RESIZE_STEP : event.key === 'ArrowDown' ? -DOCK_RESIZE_STEP : 0;
		if (!step) return;
		event.preventDefault();
		setDockHeight(height + step, editorHeight);
	}

	function onSplitKey(event: KeyboardEvent) {
		const step = event.key === 'ArrowRight' ? DOCK_RESIZE_STEP : event.key === 'ArrowLeft' ? -DOCK_RESIZE_STEP : 0;
		if (!step) return;
		event.preventDefault();
		setChatWidth(chatWidth + step, dockWidth);
	}

	const sessionCopied = $derived(copy.copied('session'));
	const sessionShort = $derived(session.sessionId.slice(0, 5));
	const HEADER_TITLE = 'flex h-full min-w-0 items-center gap-2 text-left text-xs font-semibold';
	const ICON_BUTTON = 'grid size-6 shrink-0 place-items-center rounded-(--kf-radius-sm) text-muted-foreground transition-colors hover:bg-(--kf-hover) hover:text-foreground disabled:pointer-events-none disabled:opacity-40';
</script>

<svelte:window onpagehide={(event) => session.leave(event.persisted)} />

<!-- A column's title. Wide, it fills its header so a click anywhere there
     collapses or opens the dock, and it is out of the tab order because the
     chevron does the same; narrow, it is the switch to its column, a tab stop
     that says whether its column is the one shown. -->
{#snippet chatTitle(tab: boolean)}
	<button
		type="button"
		class="{HEADER_TITLE} {tab ? 'px-1' : 'flex-1'} {tab && !(pane === 'chat' && open) ? 'text-muted-foreground' : ''}"
		tabindex={tab ? 0 : -1}
		aria-pressed={tab ? pane === 'chat' && open : undefined}
		onclick={() => header('chat')}
	>
		<MessageCircle aria-hidden="true" class="size-3.5 shrink-0 text-muted-foreground" />
		<span class="truncate">{m.editor_chat()}</span>
	</button>
{/snippet}

{#snippet logsTitle(tab: boolean)}
	<button
		type="button"
		class="{HEADER_TITLE} {tab ? 'px-1' : 'flex-1'} {tab && !(pane === 'logs' && open) ? 'text-muted-foreground' : ''}"
		tabindex={tab ? 0 : -1}
		aria-pressed={tab ? pane === 'logs' && open : undefined}
		onclick={() => header('logs')}
	>
		<Logs aria-hidden="true" class="size-3.5 shrink-0 text-muted-foreground" />
		<span class="truncate">{hasChat ? m.editor_logs() : m.executions_ai_logs()}</span>
		{#if calls > 0}
			<span class="shrink-0 font-normal text-muted-foreground tabular-nums">{m.executions_ai_logs_count({ count: calls.toLocaleString(dateLocale()) })}</span>
		{/if}
	</button>
{/snippet}

<!-- The session the chat runs as, which a click copies whole, and the reset
     that starts another. The chip keeps its label; a copy that worked shows
     as a tick beside it, and the app's toast says whether it worked. Its
     accessible name starts with the visible label (WCAG 2.5.3). -->
{#snippet sessionControls()}
	<button
		type="button"
		class="ml-auto inline-flex h-6 min-w-0 items-center gap-1 rounded-(--kf-radius-xs) border border-border px-2 font-mono text-2xs text-muted-foreground transition-colors hover:bg-(--kf-hover) hover:text-foreground"
		title={session.sessionId}
		aria-label={m.editor_chat_session_copy({ id: sessionShort })}
		data-testid="workflow-chat-session"
		data-copied={sessionCopied ? 'true' : undefined}
		onclick={() => void copy.copy('session', session.sessionId)}
	>
		{#if sessionCopied}<Check aria-hidden="true" class="size-3.5 shrink-0 text-success" data-testid="workflow-chat-session-copied" />{/if}
		<span class="truncate">{m.editor_chat_session({ id: sessionShort })}</span>
	</button>
	<button type="button" class={ICON_BUTTON} title={m.editor_chat_reset()} aria-label={m.editor_chat_reset()} disabled={session.sending} data-testid="workflow-chat-new" onclick={resetSession}>
		<RotateCcw aria-hidden="true" class="size-3.5" />
	</button>
{/snippet}

<!-- Said while the logs show an earlier message's run rather than the latest. -->
{#snippet pickedControls()}
	<span class="hidden min-w-0 truncate text-2xs text-muted-foreground sm:inline">{m.editor_logs_earlier_run()}</span>
	<button
		type="button"
		class="inline-flex h-6 shrink-0 items-center rounded-(--kf-radius-sm) border border-border px-2 text-2xs font-medium transition-colors hover:bg-(--kf-hover)"
		onclick={() => session.selectRun(null)}
	>
		{m.editor_logs_show_latest()}
	</button>
{/snippet}

{#snippet chevron()}
	<button
		bind:this={toggleButton}
		type="button"
		class={ICON_BUTTON}
		title={open ? m.editor_logs_dock_collapse() : m.editor_logs_dock_expand()}
		aria-label={hasChat ? m.editor_logs_dock_aria() : m.executions_ai_logs()}
		aria-expanded={open}
		aria-controls={open ? 'logs-dock-body' : undefined}
		data-testid="logs-dock-toggle"
		onclick={toggle}
	>
		{#if open}<ChevronDown aria-hidden="true" class="size-3.5" />{:else}<ChevronUp aria-hidden="true" class="size-3.5" />{/if}
	</button>
{/snippet}

<!-- `nokey`: Svelte Flow's Backspace and Delete leave the canvas selection
     alone while focus is anywhere in the dock, not only in its fields.
     `data-owns-keys` does the same for the editor's own shortcuts
     (shortcuts.ts controlOwnsKey): only save still reaches the canvas. -->
<section
	bind:this={root}
	bind:clientWidth={dockWidth}
	data-owns-keys
	data-testid="logs-dock"
	data-open={open ? 'true' : 'false'}
	aria-label={hasChat ? m.editor_logs_dock_aria() : m.executions_ai_logs()}
	class="nokey relative flex shrink-0 flex-col border-t border-border bg-card"
	style:height={open ? `${height}px` : undefined}
>
	{#if open}
		<!-- The top edge resizes the dock: the WAI-ARIA window-splitter pattern,
		     as the right rail's grip, so a separator that is focusable and
		     valued earns its keyboard handler. A focused handle owns its keys
		     (shortcuts.ts controlOwnsKey), and `nokey` keeps Svelte Flow's
		     Backspace from deleting the canvas selection from here. -->
		<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
		<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
		<div
			role="separator"
			aria-orientation="horizontal"
			aria-label={m.editor_logs_dock_resize()}
			aria-valuemin={DOCK_HEIGHT_MIN}
			aria-valuemax={heightMax}
			aria-valuenow={height}
			tabindex="0"
			title={m.editor_logs_dock_resize()}
			data-testid="logs-dock-resize"
			class="nokey absolute inset-x-0 top-0 z-10 h-2 -translate-y-1/2 cursor-row-resize touch-none transition-colors hover:bg-(--kf-selection)/40 focus-visible:outline-2 focus-visible:-outline-offset-2"
			onpointerdown={(event) => startDockResize(event, editorHeight, height)}
			onkeydown={onHeightKey}
		></div>
	{/if}

	<div class="flex shrink-0 items-stretch {open ? 'border-b border-border' : ''}" style:height="{DOCK_STRIP_HEIGHT}px">
		{#if hasChat && !narrow}
			<div class="flex shrink-0 items-center gap-1 border-r border-border px-2" style:width="{chatWidth}px">
				{@render chatTitle(false)}
				{#if open}{@render sessionControls()}{/if}
			</div>
			<div class="flex min-w-0 flex-1 items-center gap-2 px-2">
				{@render logsTitle(false)}
				{#if open && picked}{@render pickedControls()}{/if}
				{@render chevron()}
			</div>
		{:else if hasChat}
			<div class="flex min-w-0 flex-1 items-center gap-1 px-2">
				{@render chatTitle(true)}
				{@render logsTitle(true)}
				<div class="ml-auto flex min-w-0 items-center gap-1">
					{#if open && pane === 'chat'}{@render sessionControls()}{/if}
					{#if open && pane === 'logs' && picked}{@render pickedControls()}{/if}
				</div>
				{@render chevron()}
			</div>
		{:else}
			<div class="flex min-w-0 flex-1 items-center gap-2 px-2">
				{@render logsTitle(false)}
				{@render chevron()}
			</div>
		{/if}
	</div>

	{#if open}
		<div id="logs-dock-body" class="relative flex min-h-0 flex-1 animate-in fade-in-0 duration-(--kf-dur-base) ease-(--kf-ease-out)">
			{#if showsChat}
				<!-- The column wrappers listen, they do not act: a pointer or focus
				     in a column only records it as the one in use (`pane`). -->
				<!-- svelte-ignore a11y_no_static_element_interactions -->
				<div
					bind:this={chatWrap}
					class="min-h-0 shrink-0 {narrow ? 'w-full' : 'border-r border-border'}"
					style:width={narrow ? undefined : `${chatWidth}px`}
					onfocusin={() => (pane = 'chat')}
					onpointerdown={() => (pane = 'chat')}
				>
					<ChatColumn bind:this={chatColumn} {session} {copy} hasMemory={chatMemory} {dirty} {unsaved} busy={running} {onFocusIssue} {readIssues} onShowRun={showPickedRun} onEscape={collapseFromChat} />
				</div>
				{#if !narrow}
					<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
					<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
					<div
						role="separator"
						aria-orientation="vertical"
						aria-label={m.editor_logs_chat_resize()}
						aria-valuemin={CHAT_WIDTH_MIN}
						aria-valuemax={dockWidth > 0 ? clampChatWidth(Number.MAX_SAFE_INTEGER, dockWidth) : undefined}
						aria-valuenow={chatWidth}
						tabindex="0"
						title={m.editor_logs_chat_resize()}
						data-testid="logs-dock-split"
						class="nokey absolute inset-y-0 z-10 w-2 -translate-x-1/2 cursor-col-resize touch-none transition-colors hover:bg-(--kf-selection)/40 focus-visible:outline-2 focus-visible:-outline-offset-2"
						style:left="{chatWidth}px"
						onpointerdown={(event) => startChatResize(event, dockWidth, chatWidth)}
						onkeydown={onSplitKey}
					></div>
				{/if}
			{/if}
			{#if showsLogs}
				<!-- svelte-ignore a11y_no_static_element_interactions -->
				<div bind:this={logsWrap} class="min-h-0 min-w-0 flex-1" onfocusin={() => (pane = 'logs')} onpointerdown={() => (pane = 'logs')}>
					<LogsColumn
						rows={shownRows}
						executionId={picked ? picked.id : runLog.execution?.id}
						log={shownLog}
						live={!picked && running}
						overview={hasChat}
						{nodes}
						{connections}
						{definitions}
						{nodeName}
						{selectedNodeId}
						onSelectNode={selectStep}
						emptyText={m.executions_ai_logs_empty_editor()}
						asking={picked ? null : runLog.asking}
					/>
				</div>
			{/if}
		</div>
	{/if}
</section>
