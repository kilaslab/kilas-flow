import type { ExecutionResource } from '#lib/api/generated/models/index.js';
import * as m from '#lib/paraglide/messages.js';

import { chatInputOfRun, chatReplyFromExecution, chatReplyTooLate, chatResponderReplies, chatTurnsOfRun, liveChatMessage, newChatSessionId, sentChatMessages, waitingChatQuestion, type ChatSendPayload, type ChatTurn } from './chat';
import { IDLE_RECALL, recall, sentHistory, settleRecall, type RecallDirection, type RecallState } from './chat-history';
import type { ChatKeeper } from './chat-kept';
import { reduceChatStream, settledTools, toolStepsOfRun, type ChatToolStep } from './chat-stream';
import { isTerminalStatus, startsOver, type ExecutionEvent } from './event-stream.svelte';
import { hasStatus } from './save-feedback';
import { validationIssuesFromApiError, withNodeNames, type CanvasValidationIssue } from './validation';

type NamedNode = { id: string; name: string; type?: string; parameters?: unknown };

export type ChatMessage =
	| { id: string; role: 'user'; text: string }
	| {
			id: string;
			role: 'assistant';
			text: string;
			tools: ChatToolStep[];
			/** The run that answered, for its meta line and for the logs. */
			execution: ExecutionResource;
			/** Absent for a run read back after a reload that waited for the person: its time is not the reply's. */
			seconds?: number;
	  }
	| {
			id: string;
			role: 'error';
			text: string;
			/** The message that failed, which Try again sends once more. */
			prompt: string;
			node?: string;
			detail?: string;
			/** Absent when the run was refused before it was queued. */
			execution?: ExecutionResource;
			issues?: CanvasValidationIssue[];
	  }
	/** What a conversation read back after a reload says about itself: nobody in it said this. */
	| { id: string; role: 'note'; text: string; execution?: undefined };

/** What the session needs from the editor it tests. Functions, so each read is current. */
export type ChatHost = {
	/** `onQueued` hears the run's id as soon as there is one, before it ends. */
	send: (payload: ChatSendPayload, onEvent: (event: ExecutionEvent) => void, onQueued: (executionId: string) => void) => Promise<ExecutionResource>;
	triggerNodeId: () => string;
	nodes: () => NamedNode[];
	/** Another run of the workflow is in flight, so nothing can be sent. */
	busy: () => boolean;
	/**
	 * The Chat Trigger answers through Respond to Chat nodes (response mode
	 * responseNodes): the reply is the messages they sent, not the last node's
	 * output. Absent means it does not.
	 */
	respondsWithNodes?: () => boolean;
	/**
	 * Answers the question a run waiting on a Respond to Chat node asked, and
	 * follows the run on until it finishes or asks again. Its stream opens
	 * after event `after`, the pause, as Last-Event-ID would. Absent: a
	 * waiting run is never answered here, and the next message starts a new
	 * run. `until` is the question's own limit, when it has one: an answer
	 * refused after it is sent again as a new run (see chatReplyTooLate).
	 */
	reply?: (executionId: string, payload: ChatSendPayload, onEvent: (event: ExecutionEvent) => void, after: number, until?: string) => Promise<ExecutionResource>;
	/**
	 * Gives up on a run waiting for the chat's reply: Reset session cancels
	 * it, and so does leaving the editor (`leaving`), where the request must
	 * outlive the page.
	 */
	abandon?: (executionId: string, leaving?: boolean) => Promise<void>;
	/** Where the session's ids outlive the page. Absent: a reload starts over. */
	kept?: ChatKeeper;
	/** Reads one of the session's runs back, for `restore`. */
	load?: (executionId: string) => Promise<ExecutionResource>;
	/** Follows a run that was still going when the page was reloaded, as `send` follows its own. */
	follow?: (executionId: string, onEvent: (event: ExecutionEvent) => void) => Promise<ExecutionResource>;
	/** How many minutes the agent's memory keeps a message; null when that is not known. */
	memoryMinutes?: () => number | null;
};

/** How many of a session's runs are read back at the same time. */
const RESTORE_AT_ONCE = 4;

/** How long a run took by its own record. */
function secondsOfRun(execution: ExecutionResource): number | undefined {
	if (!execution.finishedAt) return undefined;
	return Math.max(0.1, Math.round((Date.parse(execution.finishedAt) - Date.parse(execution.startedAt)) / 100) / 10);
}

/**
 * A run of this session waiting on a Respond to Chat node's question. `until`
 * is when the run goes on without an answer (RFC 3339), for a question whose
 * node limits its wait.
 */
export type ChatWait = { executionId: string; question: string; until?: string };

/** A message a Respond to Chat node sent while its run is still going. */
export type LiveChatMessage = { key: string; text: string };

/**
 * One test conversation with a Chat Trigger: its session id, its messages,
 * the draft being typed and the reply streaming in.
 *
 * It lives in the dock rather than in the chat column, so collapsing the dock
 * (which unmounts the column) keeps the conversation and a reply that is
 * still running; only Reset session starts over. A reload, or leaving the
 * editor and coming back in the same tab, brings it back too: the ids of the
 * session and its runs are kept (chat-kept.ts) and `restore` reads the runs
 * again. Everything the column does
 * — send, Send again, Copy to input, Try again, ↑ recall — is a method here,
 * which is also what lets the wiring be tested without a DOM.
 */
export class ChatSession {
	sessionId = $state(newChatSessionId());
	/** Raw: a message holds its whole execution, which must not be deep-proxied. */
	messages = $state.raw<ChatMessage[]>([]);
	draft = $state('');
	sending = $state(false);
	/** The kept conversation is being read back; nothing is sent until it is there. */
	restoring = $state(false);
	/** The `ai.*` events of the reply in flight; node events are the logs' business. */
	liveEvents = $state.raw<ExecutionEvent[]>([]);
	/**
	 * The messages the run in flight's Respond to Chat nodes sent so far, as
	 * they arrive; the finished run's own record replaces them.
	 */
	liveSent = $state.raw<LiveChatMessage[]>([]);
	/** The message whose run the logs show in place of the latest run. */
	selectedRun = $state<string | null>(null);
	/**
	 * When the reply in flight was asked for (epoch ms), null while none is.
	 * Kept here rather than in the column, so collapsing the dock and opening
	 * it again mid-reply goes on counting from the send, not from zero.
	 */
	startedAt = $state<number | null>(null);
	/**
	 * The run waiting for this session's answer, which the next message
	 * answers instead of starting a new run; null while none waits.
	 */
	waiting = $state<ChatWait | null>(null);

	readonly live = $derived(reduceChatStream(this.liveEvents));
	readonly history = $derived(sentHistory(this.messages.flatMap((message) => (message.role === 'user' ? [message.text] : []))));
	readonly selectedExecution = $derived.by((): ExecutionResource | null => {
		const message = this.messages.find((candidate) => candidate.id === this.selectedRun);
		return message && message.role !== 'user' ? (message.execution ?? null) : null;
	});

	/**
	 * The last question, once its limit passed by this browser's clock. The
	 * run has gone on by itself, so nothing here says it waits and nothing
	 * cancels it. The server's clock decides, though: the next message is
	 * still offered as the answer, and starts a new run when it comes too late.
	 */
	#lapsed: ChatWait | null = null;
	#limitTimer: ReturnType<typeof setTimeout> | undefined;

	#host: ChatHost;
	#recall: RecallState = IDLE_RECALL;
	/** The messages of the waiting run already in the conversation, by key, so its next part adds only what follows. */
	#shown = new Set<string>();
	/**
	 * The waiting run's pause in its event stream: its `execution.waiting`
	 * event, or the last event seen when the run's record said it waits before
	 * that event arrived. The resumed run's stream opens after it.
	 */
	#pausedAfter = 0;
	/** The editor went away: a run that asks now has nobody to answer it. */
	#left = false;
	/** The session's runs, in order: with its id, all that is kept of it. */
	#runs: string[] = [];
	/** The runs kept before this page was loaded, until they are read back. */
	#unread: string[] = [];

	constructor(host: ChatHost) {
		this.#host = host;
		const kept = host.kept?.read();
		if (kept) {
			this.sessionId = kept.sessionId;
			this.#runs = kept.runs;
			this.#unread = kept.runs;
		}
	}

	get canSend(): boolean {
		return !this.sending && !this.restoring && !this.#host.busy() && this.draft.trim() !== '';
	}

	/** Whether ↑/↓ step through the history: the input holds a recalled message, untouched. */
	get recalling(): boolean {
		return settleRecall(this.history, this.#recall, this.draft).index !== null;
	}

	/**
	 * Sends `text`, or the draft when none is given. Only a send from the draft
	 * clears it: Send again and Try again leave whatever is being typed alone.
	 * If the input held a recalled message when one of those was pressed, what
	 * was being typed before ↑ is what comes back once the send is done, since
	 * the recalled text was only being looked at.
	 */
	async send(text?: string): Promise<void> {
		const fromDraft = text === undefined;
		const chatInput = (text ?? this.draft).trim();
		if (!chatInput || this.sending || this.restoring || this.#host.busy()) return;
		const browsing = !fromDraft && this.recalling ? this.#recall : null;
		if (fromDraft) {
			this.draft = '';
			this.#recall = IDLE_RECALL;
		}
		// A new message is the run the logs should follow.
		this.selectedRun = null;
		this.#append({ id: crypto.randomUUID(), role: 'user', text: chatInput });
		await this.#answer(chatInput);
		// Still on the same recalled message, untouched: give the draft back.
		if (browsing && this.#recall === browsing && this.recalling) {
			this.draft = browsing.draft;
			this.#recall = IDLE_RECALL;
		}
	}

	/**
	 * Gets the reply to `chatInput`, the conversation's last message, by
	 * sending it. `unfinished` is its run instead, when a reload interrupted
	 * the reply: that run is followed from its start.
	 */
	async #answer(chatInput: string, unfinished?: ExecutionResource): Promise<void> {
		this.sending = true;
		this.startedAt = unfinished ? Date.parse(unfinished.startedAt) : Date.now();
		this.liveEvents = [];
		this.liveSent = [];
		// A waiting run is answered once: the next message starts a new run,
		// unless the run asks again or the answer never reached it (below).
		const answering = this.#host.reply ? (this.waiting ?? this.#lapsed) : null;
		this.#setWaiting(null);
		if (!answering) {
			this.#shown = new Set();
			this.#pausedAfter = 0;
		}
		const after = this.#pausedAfter;
		// Where this run's stream stands: its last event, and its pause once
		// it pauses. Event ids count within one server process, so neither is
		// compared with the resumed stream's ids, which start over at 1 after
		// a restart; the server opens that stream after the pause instead.
		let lastEvent = 0;
		let pausedAt = 0;
		// The resumed part of a run begins with its own execution.started.
		// Anything before it is the paused part, which the server replays when
		// the pause above was only the last event seen: the run's record said
		// it waits before its stream had delivered all it sent.
		let resumed = !answering;
		const started = performance.now();
		try {
			const payload: ChatSendPayload = { action: 'sendMessage', sessionId: this.sessionId, chatInput };
			const onEvent = (event: ExecutionEvent) => {
				if (!resumed) {
					if (event.type !== 'execution.started') return;
					resumed = true;
				}
				lastEvent = event.id;
				if (event.type === 'execution.waiting') pausedAt = event.id;
				// What it said until now comes again.
				if (startsOver(event)) {
					this.liveEvents = [];
					this.liveSent = [];
				}
				if (event.type.startsWith('ai.')) this.liveEvents = [...this.liveEvents, event];
				const sent = liveChatMessage(event);
				if (sent !== null) this.liveSent = [...this.liveSent, { key: String(event.id), text: sent }];
			};
			const start = () =>
				unfinished && this.#host.follow
					? this.#host.follow(unfinished.id, onEvent)
					: this.#host.send(payload, onEvent, (executionId) => {
							this.#runs = [...this.#runs, executionId];
							this.#host.kept?.write({ sessionId: this.sessionId, runs: this.#runs });
						});
			const execution =
				answering && this.#host.reply
					? await this.#host.reply(answering.executionId, payload, onEvent, after, answering.until).catch((error: unknown) => {
							// Too late for a question with a limit: the run went on
							// without the answer, so the message starts a new one.
							if (!chatReplyTooLate(error, answering.until)) throw error;
							this.#shown = new Set();
							this.#pausedAfter = 0;
							resumed = true;
							return start();
						})
					: await start();
			const seconds = Math.max(0.1, Math.round((performance.now() - started) / 100) / 10);
			const nodes = this.#host.nodes();
			// A run whose Respond to Chat nodes sent messages is answered by them,
			// even if the trigger was switched away from responseNodes since.
			const sent = sentChatMessages(execution);
			const question = waitingChatQuestion(execution);
			const replies: ChatTurn[] = unfinished
				? this.#turnsOf(execution)
				: this.#host.respondsWithNodes?.() || sent.length > 0 || question !== null
					? chatResponderReplies(execution, nodes, this.#shown)
					: [chatReplyFromExecution(execution, this.#host.triggerNodeId(), nodes)];
			if (question !== null && this.#left) {
				// Asked after the editor went away: nobody is left to answer it.
				void this.#host.abandon?.(execution.id, true).catch(() => {});
			} else if (question !== null) {
				this.#shown = new Set(sent.map((message) => message.key));
				this.#pausedAfter = pausedAt || lastEvent;
				this.#setWaiting({ executionId: execution.id, question, ...(execution.resumeAt ? { until: execution.resumeAt } : {}) });
			}
			if (unfinished) this.#showRun(replies, chatInput, execution);
			else this.#show(replies, chatInput, execution, settledTools(reduceChatStream(this.liveEvents).tools, execution), seconds);
		} catch (error) {
			// Refused for who sent it, before the run was touched (an embed
			// session whose token ran out, until its host sends the next one):
			// the question is still open, so Try again answers it and Reset
			// session still cancels its run.
			if (answering && !resumed && (hasStatus(error, 401) || hasStatus(error, 403))) this.#setWaiting(answering);
			const issues = withNodeNames(validationIssuesFromApiError(error), this.#host.nodes());
			if (issues.length > 0) {
				this.#append({ id: crypto.randomUUID(), role: 'error', text: m.editor_chat_blocked(), prompt: chatInput, issues });
			} else {
				const text = error instanceof Error && error.message ? error.message : m.editor_chat_send_failed({ error: String(error) });
				this.#append({ id: crypto.randomUUID(), role: 'error', text, prompt: chatInput });
			}
		} finally {
			this.sending = false;
			this.startedAt = null;
			this.liveEvents = [];
			this.liveSent = [];
		}
	}

	/**
	 * Reads the kept conversation back after a reload, from the record of each
	 * of its runs. Once: later calls find nothing left to read.
	 *
	 * A question still open is over, as it is whenever the editor is left: its
	 * run is cancelled if leaving did not get to it. A run still going is
	 * followed to its reply.
	 */
	async restore(): Promise<void> {
		const { load } = this.#host;
		const ids = this.#unread;
		this.#unread = [];
		if (!load || ids.length === 0) return;
		const session = this.sessionId;
		const runs: (ExecutionResource | null)[] = [];
		this.restoring = true;
		for (let from = 0; from < ids.length; from += RESTORE_AT_ONCE) {
			runs.push(...(await Promise.all(ids.slice(from, from + RESTORE_AT_ONCE).map((id) => load(id).catch(() => null)))));
			// Reset session, or the editor left, while they were read.
			if (this.#left || this.sessionId !== session) return;
		}
		this.restoring = false;

		const memoryMinutes = this.#host.memoryMinutes?.() ?? null;
		const forgottenBefore = memoryMinutes === null ? 0 : Date.now() - memoryMinutes * 60_000;
		let forgotten = false;
		const sayForgotten = () => this.#append({ id: crypto.randomUUID(), role: 'note', text: m.editor_chat_memory_expired() });
		let missing = false;
		for (const run of runs) {
			const prompt = run && chatInputOfRun(run);
			if (run) {
				const expired = Date.parse(run.finishedAt ?? '') < forgottenBefore;
				if (forgotten && !expired) sayForgotten();
				forgotten = expired;
			}
			if (!run || prompt === null) {
				// Deleted since, or not kept at all by its workflow's settings.
				if (!missing) this.#append({ id: crypto.randomUUID(), role: 'note', text: m.editor_chat_runs_missing() });
				missing = true;
				continue;
			}
			missing = false;
			this.#append({ id: crypto.randomUUID(), role: 'user', text: prompt });
			if (waitingChatQuestion(run) !== null) {
				void this.#host.abandon?.(run.id).catch(() => {});
				this.#showRun([...this.#turnsOf(run), { kind: 'unanswered' }], prompt, run);
			} else if (run === runs.at(-1) && !isTerminalStatus(run.status) && this.#host.follow) {
				await this.#answer(prompt, run);
			} else {
				this.#showRun(this.#turnsOf(run), prompt, run);
			}
		}
		if (forgotten) sayForgotten();
	}

	#turnsOf(run: ExecutionResource): ChatTurn[] {
		return chatTurnsOfRun(run, this.#host.triggerNodeId(), this.#host.nodes(), this.#host.respondsWithNodes?.());
	}

	/** Shows a run as its record tells it, when this page did not see it from the start. */
	#showRun(turns: ChatTurn[], prompt: string, run: ExecutionResource) {
		const waited = turns.some((turn) => turn.kind === 'asked' || turn.kind === 'unanswered');
		this.#show(turns, prompt, run, toolStepsOfRun(run.nodeRuns), waited ? undefined : secondsOfRun(run));
	}

	#show(turns: ChatTurn[], prompt: string, execution: ExecutionResource, tools: ChatToolStep[], seconds: number | undefined) {
		for (const turn of turns) {
			const id = crypto.randomUUID();
			if (turn.kind === 'reply') {
				// The tools the run used belong to the first thing it said.
				this.#append({ id, role: 'assistant', text: turn.text, tools, execution, seconds });
				tools = [];
			} else if (turn.kind === 'answer') {
				this.#append({ id, role: 'user', text: turn.text });
				prompt = turn.text;
			} else if (turn.kind === 'asked' || turn.kind === 'unanswered') {
				this.#append({ id, role: 'note', text: turn.kind === 'asked' ? m.editor_chat_question_gone() : m.editor_chat_question_unanswered() });
			} else if (turn.kind === 'error') {
				this.#append({ id, role: 'error', text: turn.text, prompt, node: turn.node, detail: turn.detail, execution });
			} else if (turn.kind === 'silent') {
				this.#append({ id, role: 'error', text: m.editor_chat_no_message_sent(), prompt, execution });
			} else {
				const node = this.#host.nodes().find((candidate) => candidate.id === turn.nodeId)?.name || m.editor_chat_last_node();
				this.#append({ id, role: 'error', text: m.editor_chat_reply_missing({ node }), prompt, execution });
			}
		}
	}

	/** Sends a user message's text again, as a new message. */
	async repost(messageId: string): Promise<void> {
		const message = this.messages.find((candidate) => candidate.id === messageId);
		if (message?.role === 'user') await this.send(message.text);
	}

	/** Sends the message an error answered, once more. */
	async retry(messageId: string): Promise<void> {
		const message = this.messages.find((candidate) => candidate.id === messageId);
		if (message?.role === 'error') await this.send(message.prompt);
	}

	/** Puts a user message's text in the input to edit before sending. False when there is no such message. */
	copyToInput(messageId: string): boolean {
		const message = this.messages.find((candidate) => candidate.id === messageId);
		if (message?.role !== 'user') return false;
		this.draft = message.text;
		this.#recall = IDLE_RECALL;
		return true;
	}

	/**
	 * One ↑ or ↓ step through what this session sent. False when there is
	 * nowhere to go, so the key keeps its ordinary meaning.
	 */
	recall(direction: RecallDirection): boolean {
		const step = recall(this.history, this.#recall, this.draft, direction);
		if (!step) return false;
		this.#recall = step.state;
		this.draft = step.text;
		return true;
	}

	/**
	 * The workflow started or stopped running, whoever started it. A run that
	 * starts is the one the logs follow, so a run picked from an earlier
	 * message gives way to it; one that stops changes nothing.
	 */
	runningChanged(running: boolean): void {
		if (running) this.selectedRun = null;
	}

	/** Shows a message's run in the logs, or the latest run again when it is already shown. */
	selectRun(messageId: string | null): void {
		this.selectedRun = messageId === this.selectedRun ? null : messageId;
	}

	/**
	 * A new session id and an empty conversation; not while a reply is
	 * running. A run waiting for this session's answer would wait for nobody,
	 * so it is cancelled rather than left to expire.
	 */
	reset(): void {
		if (this.sending) return;
		this.#abandonWaiting(false);
		this.sessionId = newChatSessionId();
		this.#runs = [];
		this.#unread = [];
		this.#host.kept?.write(null);
		this.restoring = false;
		this.messages = [];
		this.draft = '';
		this.selectedRun = null;
		this.#recall = IDLE_RECALL;
	}

	/**
	 * The editor is going away (the dock unmounts, or the page is left or
	 * closed). Nobody may come back, so a run waiting for its answer is
	 * cancelled, best effort and without holding anything up, and a reply
	 * still running is cancelled if it asks again. The ids stay kept, so a
	 * dock opened later in this tab brings the conversation back (restore),
	 * with that question shown as unanswered.
	 *
	 * `persisted` is pagehide's flag for a page kept in the back-forward
	 * cache: Back brings this same session back, so only the waiting run is
	 * cancelled and the session is not marked as left, or every later
	 * question in it would be cancelled the moment it was asked.
	 */
	leave(persisted = false): void {
		if (!persisted) this.#left = true;
		this.#abandonWaiting(true);
	}

	#abandonWaiting(leaving: boolean) {
		const waiting = this.waiting;
		this.#setWaiting(null);
		this.#shown = new Set();
		this.#pausedAfter = 0;
		if (waiting) void this.#host.abandon?.(waiting.executionId, leaving).catch(() => {});
	}

	/** Follows the open question, and lets go of one whose limit passes. */
	#setWaiting(waiting: ChatWait | null) {
		clearTimeout(this.#limitTimer);
		this.waiting = waiting;
		this.#lapsed = null;
		if (!waiting?.until) return;
		this.#limitTimer = setTimeout(
			() => {
				this.waiting = null;
				this.#lapsed = waiting;
			},
			Math.max(0, Date.parse(waiting.until) - Date.now())
		);
	}

	#append(message: ChatMessage) {
		this.messages = [...this.messages, message];
	}
}
