<script lang="ts">
	import { tick } from 'svelte';

	import Check from '@lucide/svelte/icons/check';
	import ChevronRight from '@lucide/svelte/icons/chevron-right';
	import CircleAlert from '@lucide/svelte/icons/circle-alert';
	import CircleCheck from '@lucide/svelte/icons/circle-check';
	import Copy from '@lucide/svelte/icons/copy';
	import LoaderCircle from '@lucide/svelte/icons/loader-circle';
	import MessageCircle from '@lucide/svelte/icons/message-circle';
	import PencilLine from '@lucide/svelte/icons/pencil-line';
	import RefreshCw from '@lucide/svelte/icons/refresh-cw';
	import Repeat2 from '@lucide/svelte/icons/repeat-2';
	import Send from '@lucide/svelte/icons/send';

	import { isEmbedded } from '#lib/embed/embedded.js';
	import * as m from '#lib/paraglide/messages.js';
	import { recallsOnKey } from '#lib/workflow-editor/chat-history.js';
	import type { ChatSession } from '#lib/workflow-editor/chat-session.svelte.js';
	import type { ChatToolStep } from '#lib/workflow-editor/chat-stream.js';
	import type { CopyFeedback } from '#lib/workflow-editor/copy-feedback.svelte.js';
	import type { CanvasValidationIssue } from '#lib/workflow-editor/validation.js';

	import ChatMarkdown from './chat-markdown.svelte';

	/**
	 * The Chat column of the dock under the canvas (FEAT-rwitwa): the
	 * conversation with the workflow's Chat Trigger and the input that sends
	 * the next message.
	 *
	 * The conversation itself is the dock's `ChatSession`, so this column can
	 * unmount with the collapsed dock and come back to the same messages. What
	 * stays here is what only exists on screen: the scroll position, the
	 * elapsed counter and where focus goes.
	 */
	let {
		session,
		copy,
		hasMemory = false,
		dirty = false,
		unsaved = dirty,
		busy = false,
		onFocusIssue,
		readIssues = (issues) => issues,
		onShowRun,
		onEscape
	}: {
		session: ChatSession;
		/** Shared with the session chip, so only the control that was used shows its tick. */
		copy: CopyFeedback;
		/** A memory sub-node is wired in, so the conversation is remembered between messages. */
		hasMemory?: boolean;
		/** The canvas has unsaved changes; sending saves them first. */
		dirty?: boolean;
		/** They wait for somebody to save them, which the line over the box says. Autosave's second and a half does not. */
		unsaved?: boolean;
		/** Another run of this workflow is in progress. */
		busy?: boolean;
		onFocusIssue?: (issue: CanvasValidationIssue) => void;
		/** The server's issues in the words the canvas uses for them, those fixed since left out. */
		readIssues?: (issues: CanvasValidationIssue[]) => CanvasValidationIssue[];
		/** A message's run was picked for the logs, which a narrow dock has to switch to. */
		onShowRun?: () => void;
		/** Escape in the column: the dock collapses, as Close used to close the floating chat. */
		onEscape?: () => void;
	} = $props();

	const embedded = isEmbedded();
	let section = $state<HTMLElement>();
	let list = $state<HTMLDivElement>();
	let input = $state<HTMLTextAreaElement>();

	const live = $derived(session.live);

	// A local reasoning model can think for a minute before its first word; a
	// ticking counter is what tells the person the run is alive, not frozen.
	// It counts from the session's start time, so a column remounted by
	// reopening the dock mid-reply picks up where it was.
	let elapsed = $state(0);
	$effect(() => {
		const started = session.startedAt;
		if (started === null) return;
		const update = () => (elapsed = Math.max(0, Math.floor((Date.now() - started) / 1000)));
		update();
		const timer = setInterval(update, 1000);
		return () => clearInterval(timer);
	});

	// Keep the newest content in view while the reply streams in, but only if
	// the reader has not scrolled up to read something earlier.
	let pinnedToEnd = true;
	function onScroll() {
		if (!list) return;
		pinnedToEnd = list.scrollHeight - list.scrollTop - list.clientHeight < 32;
	}
	$effect(() => {
		void session.messages.length;
		void live.text;
		void live.tools.length;
		void session.sending;
		if (pinnedToEnd) void tick().then(() => list && (list.scrollTop = list.scrollHeight));
	});

	/** Puts the caret in the input, at the end of whatever it holds. */
	export function focus() {
		if (!input) return;
		input.focus();
		input.setSelectionRange(input.value.length, input.value.length);
	}

	/**
	 * Runs one of the session's sends and then hands the input back, so the
	 * next message is one motion away — unless the person has gone somewhere
	 * else on the page while the reply ran.
	 */
	async function run(action: Promise<void>) {
		pinnedToEnd = true;
		await action;
		await tick();
		const active = globalThis.document?.activeElement;
		if (!active || active === globalThis.document.body || section?.contains(active)) focus();
	}

	function onKeydown(event: KeyboardEvent) {
		if (event.isComposing) return;
		if (event.key === 'Enter' && !event.shiftKey) {
			event.preventDefault();
			void run(session.send());
			return;
		}
		if ((event.key === 'ArrowUp' || event.key === 'ArrowDown') && !event.shiftKey && !event.altKey && !event.metaKey && !event.ctrlKey) {
			const target = event.currentTarget as HTMLTextAreaElement;
			const direction = event.key === 'ArrowUp' ? 'older' : 'newer';
			if (!recallsOnKey(direction, target.value, target.selectionStart, target.selectionEnd, session.recalling)) return;
			if (!session.recall(direction)) return;
			event.preventDefault();
			// The recalled text is in the draft on the next render; the caret
			// goes to its end, where ↓ continues and typing appends.
			void tick().then(focus);
		}
	}

	function onSectionKeydown(event: KeyboardEvent) {
		if (event.key !== 'Escape' || event.isComposing || !onEscape) return;
		event.stopPropagation();
		onEscape();
	}

	function copyToInput(messageId: string) {
		if (session.copyToInput(messageId)) void tick().then(focus);
	}

	function preview(value: unknown): string {
		if (value === undefined || value === null) return '';
		let text: string;
		if (typeof value === 'string') {
			// Tool results arrive JSON-encoded; show the value, not its quoting.
			try {
				const parsed = JSON.parse(value) as unknown;
				text = typeof parsed === 'string' ? parsed : JSON.stringify(parsed, null, 2);
			} catch {
				text = value;
			}
		} else {
			text = JSON.stringify(value, null, 2);
		}
		return text.length > 1200 ? `${text.slice(0, 1200)}…` : text;
	}

	function runningTool(tools: ChatToolStep[]): string {
		for (let index = tools.length - 1; index >= 0; index -= 1) {
			if (tools[index].status === 'running') return tools[index].name;
		}
		return '';
	}

	function toolLabel(name: string): string {
		return name.replace(/[_-]+/g, ' ');
	}

	// The hover actions under a message. Hidden until the message is hovered
	// or holds focus, always shown to a coarse pointer, which cannot hover.
	const ACTIONS =
		'flex items-center gap-1 opacity-0 transition-opacity group-hover/message:opacity-100 group-focus-within/message:opacity-100 pointer-coarse:opacity-100 motion-reduce:transition-none';
	const ACTION = 'grid size-6 place-items-center rounded-(--kf-radius-sm) text-muted-foreground transition-colors hover:bg-(--kf-hover) hover:text-foreground disabled:pointer-events-none disabled:opacity-40';
</script>

{#snippet toolSteps(tools: ChatToolStep[], liveList: boolean)}
	<ul class="space-y-1" data-testid="workflow-chat-tools">
		{#each tools as tool (tool.key)}
			<li class="rounded-(--kf-radius-sm) border border-border/70 bg-background/40">
				<details class="group" open={liveList && tool.status === 'running'}>
					<summary class="flex cursor-pointer list-none items-center gap-2 px-2 py-1 text-2xs text-muted-foreground select-none [&::-webkit-details-marker]:hidden">
						<ChevronRight aria-hidden="true" class="size-3.5 shrink-0 transition-transform duration-(--kf-dur-base) group-open:rotate-90 motion-reduce:transition-none" />
						{#if tool.status === 'running'}
							<LoaderCircle aria-hidden="true" class="size-3.5 shrink-0 animate-spin text-info motion-reduce:animate-none" />
						{:else if tool.status === 'failed'}
							<CircleAlert aria-hidden="true" class="size-3.5 shrink-0 text-destructive" />
						{:else}
							<CircleCheck aria-hidden="true" class="size-3.5 shrink-0 text-success" />
						{/if}
						<span class="min-w-0 truncate font-medium text-foreground">{toolLabel(tool.name)}</span>
						{#if tool.status === 'failed'}<span class="text-destructive">· {m.editor_chat_tool_failed()}</span>{/if}
					</summary>
					<div class="space-y-1 border-t border-border/70 px-2 py-1">
						{#if tool.input !== undefined}
							<p class="text-2xs font-medium tracking-wide text-muted-foreground uppercase">{m.editor_chat_tool_input()}</p>
							<pre class="max-h-32 overflow-auto rounded bg-background/70 px-1 py-1 font-mono text-2xs leading-4 whitespace-pre-wrap">{preview(tool.input)}</pre>
						{/if}
						{#if tool.status === 'failed'}
							<pre class="max-h-32 overflow-auto rounded bg-(--kf-danger-subtle) px-1 py-1 font-mono text-2xs leading-4 whitespace-pre-wrap text-destructive">{tool.error}</pre>
						{:else if tool.output !== undefined}
							<p class="text-2xs font-medium tracking-wide text-muted-foreground uppercase">{m.editor_chat_tool_output()}</p>
							<pre class="max-h-32 overflow-auto rounded bg-background/70 px-1 py-1 font-mono text-2xs leading-4 whitespace-pre-wrap">{preview(tool.output)}</pre>
						{/if}
					</div>
				</details>
			</li>
		{/each}
	</ul>
{/snippet}

<!-- The meta line under a reply or a failed run: how long it took, the run
     in the logs, and the run's own page. -->
{#snippet runMeta(messageId: string, executionId: string, seconds: number | undefined)}
	{#if seconds !== undefined}
		<span class="tabular-nums">{m.editor_chat_took({ seconds: String(seconds) })}</span>
		<span aria-hidden="true">·</span>
	{/if}
	<button
		type="button"
		class="rounded-(--kf-radius-xs) underline-offset-2 hover:text-foreground hover:underline aria-pressed:font-medium aria-pressed:text-(--kf-accent-text)"
		aria-pressed={session.selectedRun === messageId}
		data-testid="workflow-chat-show-run"
		onclick={() => {
			session.selectRun(messageId);
			if (session.selectedRun === messageId) onShowRun?.();
		}}
	>
		{m.editor_chat_show_in_logs()}
	</button>
	<!-- The run's page is the dashboard's: following it in a host's frame would
	     put the editor, and what is not saved in it, out of the page. -->
	{#if !embedded}
		<span aria-hidden="true">·</span>
		<a class="underline-offset-2 hover:text-foreground hover:underline" href={`/executions/${executionId}`}>{m.editor_view_execution()}</a>
	{/if}
{/snippet}

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<section bind:this={section} data-testid="workflow-chat-panel" class="flex h-full min-h-0 flex-col" aria-label={m.editor_chat()} onkeydown={onSectionKeydown}>
	<div
		bind:this={list}
		onscroll={onScroll}
		class="min-h-0 flex-1 overflow-y-auto px-3 py-3"
		data-testid="workflow-chat-messages"
		aria-live="polite"
		aria-busy={session.sending}
	>
		{#if session.restoring}
			<p class="text-2xs text-muted-foreground" data-testid="workflow-chat-restoring">{m.editor_chat_restoring()}</p>
		{:else if session.messages.length === 0 && !session.sending}
			<div class="flex h-full flex-col items-center justify-center gap-2 px-4 text-center">
				<MessageCircle aria-hidden="true" class="size-5 text-muted-foreground" />
				<p class="text-xs text-muted-foreground">{m.editor_chat_empty()}</p>
				{#if hasMemory}
					<p class="text-2xs leading-4 text-muted-foreground" data-testid="workflow-chat-memory-notice">{m.editor_chat_memory_notice()}</p>
				{/if}
			</div>
		{/if}

		<div class="space-y-4">
			{#each session.messages as message, index (message.id)}
				{#if message.role === 'user'}
					<div class="group/message flex items-end justify-end gap-1" data-role="user" role="group" aria-label={m.editor_chat_you()}>
						<div class={ACTIONS} role="group" aria-label={m.editor_chat_message_actions()}>
							<button type="button" class={ACTION} title={m.editor_chat_send_again()} aria-label={m.editor_chat_send_again()} disabled={session.sending || busy} data-testid="workflow-chat-repost" onclick={() => void run(session.repost(message.id))}>
								<Repeat2 aria-hidden="true" class="size-3.5" />
							</button>
							<button type="button" class={ACTION} title={m.editor_chat_copy_to_input()} aria-label={m.editor_chat_copy_to_input()} data-testid="workflow-chat-copy-to-input" onclick={() => copyToInput(message.id)}>
								<PencilLine aria-hidden="true" class="size-3.5" />
							</button>
						</div>
						<p class="max-w-[85%] min-w-0 rounded-(--kf-radius-md) rounded-br-(--kf-radius-xs) bg-muted px-3 py-2 text-xs leading-5 break-words whitespace-pre-wrap text-foreground">{message.text}</p>
					</div>
				{:else if message.role === 'assistant'}
					{@const copied = copy.copied(message.id)}
					<!-- A run that sent several messages (Respond to Chat) gets one
					     meta line, under the last thing it said. -->
					{@const next = session.messages[index + 1]}
					{@const runContinues = next !== undefined && next.role !== 'user' && next.execution?.id === message.execution.id}
					<div class="group/message space-y-2" data-role="assistant" role="group" aria-label={m.editor_chat_answer()}>
						{#if message.tools.length > 0}
							{@render toolSteps(message.tools, false)}
						{/if}
						<div class="text-xs leading-5 text-foreground">
							<ChatMarkdown text={message.text} />
						</div>
						<div class="flex min-h-6 flex-wrap items-center gap-x-2 text-2xs text-muted-foreground">
							{#if !runContinues}
								{@render runMeta(message.id, message.execution.id, message.seconds)}
							{/if}
							<!-- A copy that worked shows as the tick; the app's toast says
							     whether it worked, failure included. -->
							<div class="ml-auto flex items-center gap-2">
								<div class={ACTIONS} role="group" aria-label={m.editor_chat_message_actions()}>
									<button type="button" class={ACTION} title={m.editor_chat_copy()} aria-label={m.editor_chat_copy()} data-testid="workflow-chat-copy" onclick={() => void copy.copy(message.id, message.text)}>
										{#if copied}<Check aria-hidden="true" class="size-3.5 text-success" />{:else}<Copy aria-hidden="true" class="size-3.5" />{/if}
									</button>
								</div>
							</div>
						</div>
					</div>
				{:else if message.role === 'note'}
					<p class="border-l-2 border-border pl-2 text-2xs leading-4 text-muted-foreground" data-role="note">{message.text}</p>
				{:else}
					<div class="space-y-1 rounded-(--kf-radius-md) border border-destructive/30 bg-(--kf-danger-subtle) px-3 py-2 text-xs leading-5 text-destructive" data-role="error">
						<p class="flex items-start gap-2 font-medium">
							<CircleAlert aria-hidden="true" class="mt-1 size-3.5 shrink-0" />
							<span>{message.node ? m.editor_chat_node_failed({ node: message.node }) : message.text}</span>
						</p>
						{#if message.node}
							<p class="text-foreground">{message.text}</p>
						{/if}
						{#if message.detail}
							<p class="font-mono text-2xs leading-4 text-destructive">{message.detail}</p>
						{/if}
						{#if message.issues && message.issues.length > 0}
							<ul class="space-y-1 pt-0">
								{#each readIssues(message.issues) as issue, index (index)}
									<li>
										{#if issue.nodeID && onFocusIssue}
											<button
												type="button"
												class="text-left text-foreground underline decoration-destructive/50 underline-offset-2 hover:decoration-destructive"
												onclick={() => onFocusIssue?.(issue)}
											>
												{issue.message}
											</button>
										{:else}
											<span class="text-foreground">{issue.message}</span>
										{/if}
									</li>
								{/each}
							</ul>
						{/if}
						<div class="flex flex-wrap items-center gap-x-2 pt-1 text-2xs text-destructive">
							<button
								type="button"
								class="inline-flex h-6 items-center gap-1 rounded-(--kf-radius-sm) border border-destructive/40 px-2 font-medium transition-colors hover:bg-destructive/10 disabled:pointer-events-none disabled:opacity-40"
								disabled={session.sending || busy}
								data-testid="workflow-chat-retry"
								onclick={() => void run(session.retry(message.id))}
							>
								<RefreshCw aria-hidden="true" class="size-3.5" />{m.common_try_again()}
							</button>
							{#if message.execution}
								{@render runMeta(message.id, message.execution.id, undefined)}
							{/if}
						</div>
					</div>
				{/if}
			{/each}

			{#if session.sending}
				<div class="space-y-2" data-testid="workflow-chat-pending">
					<!-- Its own role: a message still arriving is not yet one of the
					     run's replies, which the run's record adds once it is done. -->
					{#each session.liveSent as sent (sent.key)}
						<div class="text-xs leading-5 text-foreground" data-role="assistant-live" data-testid="workflow-chat-live-message">
							<ChatMarkdown text={sent.text} />
						</div>
					{/each}
					{#if live.tools.length > 0}
						{@render toolSteps(live.tools, true)}
					{/if}
					{#if live.text}
						<div class="text-xs leading-5 text-foreground" data-testid="workflow-chat-streaming">
							<ChatMarkdown text={live.text} />
						</div>
					{:else}
						<div class="inline-flex items-center gap-2 py-1 text-2xs text-muted-foreground">
							<span class="flex gap-1" aria-hidden="true">
								<span class="size-1.5 animate-bounce rounded-full bg-muted-foreground/70 motion-reduce:animate-none"></span>
								<span class="size-1.5 animate-bounce rounded-full bg-muted-foreground/70 [animation-delay:var(--kf-dur-fast)] motion-reduce:animate-none"></span>
								<span class="size-1.5 animate-bounce rounded-full bg-muted-foreground/70 [animation-delay:calc(var(--kf-dur-fast)*2)] motion-reduce:animate-none"></span>
							</span>
							<span>
								{#if dirty}{m.editor_chat_saving()}{:else if live.phase === 'tool'}{m.editor_chat_using_tool({ tool: toolLabel(runningTool(live.tools)) })}{:else}{m.editor_chat_thinking()}{/if}
							</span>
							{#if elapsed >= 2}<span class="text-muted-foreground tabular-nums" data-testid="workflow-chat-elapsed">{m.editor_chat_took({ seconds: String(elapsed) })}</span>{/if}
						</div>
					{/if}
				</div>
			{/if}
		</div>
	</div>

	{#if session.waiting && !session.sending}
		<p class="shrink-0 border-t border-border bg-(--kf-info-subtle) px-3 py-1 text-2xs leading-4 text-foreground" data-testid="workflow-chat-waiting">
			{m.editor_chat_waiting_hint()}
		</p>
	{:else if unsaved && !session.sending}
		<p class="shrink-0 border-t border-border bg-warning/10 px-3 py-1 text-2xs leading-4 text-foreground" data-testid="workflow-chat-unsaved">
			{m.editor_chat_unsaved()}
		</p>
	{:else if busy && !session.sending}
		<p class="shrink-0 border-t border-border px-3 py-1 text-2xs leading-4 text-muted-foreground">{m.editor_chat_busy()}</p>
	{/if}

	<form
		class="shrink-0 border-t border-border p-2"
		onsubmit={(event) => {
			event.preventDefault();
			void run(session.send());
		}}
	>
		<div class="focus-within-ring flex items-end gap-2 rounded-(--kf-radius-md) border border-border bg-background px-2 py-1 transition-colors">
			<label class="sr-only" for="workflow-chat-input">{session.waiting ? m.editor_chat_answer_placeholder() : m.editor_chat_placeholder()}</label>
			<textarea
				id="workflow-chat-input"
				data-testid="workflow-chat-input"
				bind:this={input}
				bind:value={session.draft}
				rows="1"
				class="field-sizing-content max-h-32 min-h-6 min-w-0 flex-1 resize-none bg-transparent text-xs leading-6 focus-delegate placeholder:text-muted-foreground"
				placeholder={session.waiting ? m.editor_chat_answer_placeholder() : m.editor_chat_placeholder()}
				aria-describedby="workflow-chat-hint"
				onkeydown={onKeydown}
			></textarea>
			<button
				type="submit"
				data-testid="workflow-chat-send"
				class="grid size-6 shrink-0 place-items-center rounded-(--kf-radius-sm) bg-primary text-primary-foreground transition-[opacity,transform] hover:opacity-90 active:scale-95 disabled:cursor-not-allowed disabled:opacity-40 motion-reduce:transition-none"
				disabled={!session.canSend}
				aria-label={m.editor_chat_send()}
				title={m.editor_chat_hint()}
			>
				{#if session.sending}<LoaderCircle aria-hidden="true" class="size-3.5 animate-spin motion-reduce:animate-none" />{:else}<Send aria-hidden="true" class="size-3.5" />{/if}
			</button>
		</div>
		<!-- Enter sends: the convention every chat follows, so it is told to a
		     screen reader with the input rather than printed under it. -->
		<p id="workflow-chat-hint" class="sr-only">{m.editor_chat_hint()}</p>
	</form>
</section>
