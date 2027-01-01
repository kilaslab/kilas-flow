import { afterEach, describe, expect, it, vi } from 'vitest';

import type { ExecutionResource } from '#lib/api/generated/models/index.js';
import { ApiError } from '#lib/api/http.js';

import type { ChatSendPayload } from './chat';
import { chatKeeper, parseKeptChat } from './chat-kept';
import { ChatSession, type ChatHost } from './chat-session.svelte';
import type { ExecutionEvent } from './event-stream.svelte';

// The conversation the dock's Chat column draws. The closest test,
// chat.test.ts, reads one reply out of one execution; this is what a session
// does around it — the draft, the messages, Send again, Copy to input, Try
// again, ↑ recall — which the column only wires to buttons and keys.

const NODES = [
	{ id: 'chat', name: 'When chat message received' },
	{ id: 'agent', name: 'Sales agent' }
];

function execution(reply: string | null, partial: Partial<ExecutionResource> = {}): ExecutionResource {
	return {
		id: `exec_${reply ?? 'failed'}`,
		workflowId: 'wf_1',
		workflowVersionId: 'ver_1',
		status: 'succeeded',
		trigger: 'manual',
		startedAt: '2026-12-21T00:00:00Z',
		nodeRuns: [
			{ nodeId: 'chat', status: 'succeeded', sequence: 0, attempt: 1, runIndex: 0, startedAt: '', output: [[{ json: {} }]] },
			...(reply === null ? [] : [{ nodeId: 'agent', status: 'succeeded', sequence: 1, attempt: 1, runIndex: 0, startedAt: '', output: [[{ json: { output: reply } }]] }])
		],
		...partial
	};
}

/** A host that answers every message by echoing it, or with `answer`, and records what it was sent. */
function host(answer?: (payload: ChatSendPayload, onEvent: (event: ExecutionEvent) => void) => Promise<ExecutionResource>) {
	const sent: ChatSendPayload[] = [];
	let busy = false;
	const value: ChatHost = {
		send: async (payload, onEvent) => {
			sent.push(payload);
			return answer ? answer(payload, onEvent) : execution(`echo: ${payload.chatInput}`);
		},
		triggerNodeId: () => 'chat',
		nodes: () => NODES,
		busy: () => busy
	};
	return { value, sent, setBusy: (next: boolean) => (busy = next) };
}

describe('ChatSession', () => {
	it('sends the draft as a chat message, clears it and appends the reply with its run', async () => {
		const fake = host();
		const session = new ChatSession(fake.value);
		session.draft = '  hello  ';
		expect(session.canSend).toBe(true);

		await session.send();

		expect(fake.sent).toEqual([{ action: 'sendMessage', sessionId: session.sessionId, chatInput: 'hello' }]);
		expect(session.draft).toBe('');
		expect(session.messages.map((message) => [message.role, message.text])).toEqual([
			['user', 'hello'],
			['assistant', 'echo: hello']
		]);
		const reply = session.messages[1];
		expect(reply.role === 'assistant' && reply.execution.id).toBe('exec_echo: hello');
		expect(session.sending).toBe(false);
	});

	it('shows the tools the reply streamed while it runs and keeps them with the reply', async () => {
		const session = new ChatSession(
			host(async (_payload, onEvent) => {
				onEvent({ id: 1, type: 'ai.tool.started', executionId: 'e', nodeId: 'agent', at: '', data: { tool: 'calculator' } });
				onEvent({ id: 2, type: 'node.completed', executionId: 'e', nodeId: 'agent', at: '', status: 'succeeded' });
				expect(session.live.phase).toBe('tool');
				onEvent({ id: 3, type: 'ai.tool.completed', executionId: 'e', nodeId: 'agent', at: '', data: { tool: 'calculator', detail: '391' } });
				return execution('17 × 23 is 391.');
			}).value
		);
		await session.send('what is 17 × 23?');
		const reply = session.messages[1];
		expect(reply.role === 'assistant' && reply.tools.map((tool) => [tool.name, tool.status])).toEqual([['calculator', 'done']]);
		// Only the ai.* events are the stream's; the node event never entered it.
		expect(session.liveEvents).toEqual([]);
	});

	it('shows no tool as running in a finished reply when the stream lost its end', async () => {
		const session = new ChatSession(
			host(async (_payload, onEvent) => {
				onEvent({ id: 1, type: 'ai.tool.started', executionId: 'e', at: '', data: { tool: 'search', call: { id: 'a' } } });
				return execution('Found it');
			}).value
		);
		await session.send('Look it up');
		expect(session.messages.at(-1)).toMatchObject({ role: 'assistant', text: 'Found it', tools: [{ name: 'search', status: 'done' }] });
	});

	it('sends nothing blank, nothing while a reply runs and nothing while another run is in flight', async () => {
		let finish: (value: ExecutionResource) => void = () => {};
		const fake = host(() => new Promise((resolve) => (finish = resolve)));
		const session = new ChatSession(fake.value);
		await session.send('   ');
		expect(fake.sent).toEqual([]);

		// A reply is running: a second message, from the draft or as Send
		// again, waits rather than starting a second run.
		const pending = session.send('first');
		expect(session.sending).toBe(true);
		session.draft = 'second';
		expect(session.canSend).toBe(false);
		await session.send();
		await session.repost(session.messages[0].id);
		expect(fake.sent.map((payload) => payload.chatInput)).toEqual(['first']);
		expect(session.draft).toBe('second');
		finish(execution('done'));
		await pending;
		expect(session.messages.filter((message) => message.role === 'user')).toHaveLength(1);

		// Another run of the workflow is in flight.
		fake.setBusy(true);
		session.draft = 'later';
		expect(session.canSend).toBe(false);
		await session.send();
		expect(fake.sent).toHaveLength(1);
		expect(session.draft).toBe('later');
	});

	it('Send again sends a user message as a new one and leaves the draft alone', async () => {
		const fake = host();
		const session = new ChatSession(fake.value);
		await session.send('price of the blue mug?');
		session.draft = 'half typed';

		await session.repost(session.messages[0].id);

		expect(fake.sent.map((payload) => payload.chatInput)).toEqual(['price of the blue mug?', 'price of the blue mug?']);
		expect(session.messages.filter((message) => message.role === 'user')).toHaveLength(2);
		expect(session.draft).toBe('half typed');
		// Only a user message can be sent again.
		await session.repost(session.messages[1].id);
		expect(fake.sent).toHaveLength(2);
	});

	it('Copy to input puts a user message in the draft to edit, and nothing else', async () => {
		const session = new ChatSession(host().value);
		await session.send('ship to Bandung');
		expect(session.copyToInput(session.messages[1].id)).toBe(false);
		expect(session.copyToInput(session.messages[0].id)).toBe(true);
		expect(session.draft).toBe('ship to Bandung');
	});

	it('names a failed run and Try again sends the message it answered once more', async () => {
		let fail = true;
		const fake = host(async (payload) =>
			fail
				? execution(null, { status: 'failed', error: { message: 'execute node "Sales agent": model turn 1: 404: {"error":{"message":"model \'x\' not found"}}' } })
				: execution(`ok: ${payload.chatInput}`)
		);
		const session = new ChatSession(fake.value);
		await session.send('hello');
		const error = session.messages[1];
		expect(error.role).toBe('error');
		expect(error.role === 'error' && [error.node, error.text, error.prompt, error.execution?.id]).toEqual(['Sales agent', "model 'x' not found", 'hello', 'exec_failed']);

		fail = false;
		await session.retry(error.id);
		expect(fake.sent.map((payload) => payload.chatInput)).toEqual(['hello', 'hello']);
		expect(session.messages.at(-1)?.text).toBe('ok: hello');
	});

	it('turns a refusal into the issues that blocked it, named by node, with the message kept for Try again', async () => {
		const session = new ChatSession(
			host(async () => {
				throw { status: 422, problem: { title: 'Unprocessable Entity', status: 422, errors: [{ message: 'node agent: url is required', value: { code: 'config.required', nodeId: 'agent' } }] } };
			}).value
		);
		await session.send('hi');
		const error = session.messages[1];
		expect(error.role === 'error' && error.issues).toEqual([{ message: 'node Sales agent: url is required', code: 'config.required', nodeID: 'agent' }]);
		expect(error.role === 'error' && error.prompt).toBe('hi');
		expect(error.role === 'error' && error.execution).toBeUndefined();
	});

	it('recalls what it sent with ↑ and gives the draft back with ↓', async () => {
		const session = new ChatSession(host().value);
		await session.send('one');
		await session.send('two');
		session.draft = 'three, unsent';

		expect(session.recall('older')).toBe(true);
		expect(session.draft).toBe('two');
		expect(session.recalling).toBe(true);
		expect(session.recall('older')).toBe(true);
		expect(session.draft).toBe('one');
		expect(session.recall('older')).toBe(false);
		expect(session.recall('newer')).toBe(true);
		expect(session.recall('newer')).toBe(true);
		expect(session.draft).toBe('three, unsent');
		expect(session.recalling).toBe(false);
		expect(session.recall('newer')).toBe(false);
	});

	it('stops recalling once the recalled message is edited, so ↓ keeps the edit', async () => {
		const session = new ChatSession(host().value);
		await session.send('one');
		await session.send('two');
		session.draft = 'half typed';

		session.recall('older');
		expect(session.draft).toBe('two');
		session.draft = 'two, edited';
		expect(session.recalling).toBe(false);
		// ↓ is no longer a recall key, and if it were asked it has nowhere to go.
		expect(session.recall('newer')).toBe(false);
		expect(session.draft).toBe('two, edited');

		// ↑ recalls again, and the edit is the draft ↓ comes back to.
		expect(session.recall('older')).toBe(true);
		expect(session.draft).toBe('two');
		expect(session.recall('newer')).toBe(true);
		expect(session.draft).toBe('two, edited');
	});

	it('Send again and Try again while a message is recalled give back what was typed before ↑', async () => {
		let fail = false;
		const fake = host(async (payload) => (fail ? execution(null, { status: 'failed', error: { message: 'boom' } }) : execution(`echo: ${payload.chatInput}`)));
		const session = new ChatSession(fake.value);
		await session.send('one');
		await session.send('two');

		session.draft = 'half typed';
		session.recall('older');
		expect(session.draft).toBe('two');
		await session.repost(session.messages[0].id);
		expect(fake.sent.at(-1)?.chatInput).toBe('one');
		expect(session.draft).toBe('half typed');
		expect(session.recalling).toBe(false);

		fail = true;
		await session.send('three');
		const error = session.messages.at(-1)!;
		fail = false;
		session.draft = 'still typing';
		session.recall('older');
		expect(session.draft).toBe('three');
		await session.retry(error.id);
		expect(fake.sent.at(-1)?.chatInput).toBe('three');
		expect(session.draft).toBe('still typing');

		// An edit made while the send ran is kept as it is.
		let finish: (value: ExecutionResource) => void = () => {};
		const slow = new ChatSession(host(() => new Promise((resolve) => (finish = resolve))).value);
		slow.messages = session.messages;
		slow.draft = 'typed first';
		slow.recall('older');
		const pending = slow.repost(slow.messages[0].id);
		slow.draft = 'edited while it ran';
		finish(execution('ok'));
		await pending;
		expect(slow.draft).toBe('edited while it ran');
	});

	it('shows a picked message’s run until it is picked again or a new message is sent', async () => {
		const session = new ChatSession(host().value);
		await session.send('first');
		const reply = session.messages[1];
		session.selectRun(reply.id);
		expect(session.selectedExecution?.id).toBe('exec_echo: first');
		session.selectRun(reply.id);
		expect(session.selectedExecution).toBeNull();

		session.selectRun(reply.id);
		await session.send('second');
		expect(session.selectedRun).toBeNull();
	});

	it('lets a run that starts take the logs from a run picked earlier, and a run that stops change nothing', async () => {
		const session = new ChatSession(host().value);
		await session.send('first');
		const reply = session.messages[1];
		session.selectRun(reply.id);
		session.runningChanged(false);
		expect(session.selectedRun).toBe(reply.id);
		// Execute, or a run started elsewhere: the dock calls this as `running` turns true.
		session.runningChanged(true);
		expect(session.selectedRun).toBeNull();
		expect(session.selectedExecution).toBeNull();
	});

	it('keeps the start of the reply in flight, for a counter that outlives the column', async () => {
		let finish: (value: ExecutionResource) => void = () => {};
		const session = new ChatSession(host(() => new Promise((resolve) => (finish = resolve))).value);
		expect(session.startedAt).toBeNull();
		const before = Date.now();
		const pending = session.send('slow one');
		expect(session.startedAt).not.toBeNull();
		expect(session.startedAt!).toBeGreaterThanOrEqual(before);
		finish(execution('done'));
		await pending;
		expect(session.startedAt).toBeNull();
	});

	it('Reset session rotates the id and clears the conversation, but not while a reply runs', async () => {
		let finish: (value: ExecutionResource) => void = () => {};
		const session = new ChatSession(host(() => new Promise((resolve) => (finish = resolve))).value);
		const first = session.sessionId;
		const pending = session.send('hello');
		session.reset();
		expect(session.sessionId).toBe(first);
		finish(execution('hi'));
		await pending;

		session.draft = 'draft';
		session.reset();
		expect(session.sessionId).not.toBe(first);
		expect(session.messages).toEqual([]);
		expect(session.draft).toBe('');
		expect(session.recall('older')).toBe(false);
	});
	describe('a chat answered by Respond to Chat nodes', () => {
		function responders(messages: string[], partial: Partial<ExecutionResource> = {}): ExecutionResource {
			return execution('the agent’s own output', {
				id: 'exec_responders',
				nodeRuns: [
					{ nodeId: 'chat', status: 'succeeded', sequence: 0, attempt: 1, runIndex: 0, startedAt: '', output: [[{ json: {} }]] },
					{ nodeId: 'agent', status: 'succeeded', sequence: 1, attempt: 1, runIndex: 0, startedAt: '', output: [[{ json: { output: 'the agent’s own output' } }]] },
					...messages.map((text, index) => ({
						nodeId: 'respond',
						status: 'succeeded',
						sequence: 2 + index,
						attempt: 1,
						runIndex: index,
						startedAt: '',
						output: [[{ json: {} }]],
						response: { chatMessage: text }
					}))
				],
				...partial
			});
		}

		it('shows each message as its own bubble, in order, instead of the last node’s output, keeping the tools with the first', async () => {
			const session = new ChatSession({
				...host(async (_payload, onEvent) => {
					onEvent({ id: 1, type: 'ai.tool.started', executionId: 'e', nodeId: 'agent', at: '', data: { tool: 'lookup' } });
					onEvent({ id: 2, type: 'ai.tool.completed', executionId: 'e', nodeId: 'agent', at: '', data: { tool: 'lookup', detail: 'ok' } });
					return responders(['One moment…', 'Here is your order.']);
				}).value,
				respondsWithNodes: () => true
			});
			await session.send('where is my order?');
			const replies = session.messages.slice(1);
			expect(replies.map((message) => [message.role, message.text])).toEqual([
				['assistant', 'One moment…'],
				['assistant', 'Here is your order.']
			]);
			expect(replies.every((message) => message.role === 'assistant' && message.execution.id === 'exec_responders')).toBe(true);
			expect(replies[0].role === 'assistant' && replies[0].tools.map((tool) => tool.name)).toEqual(['lookup']);
			expect(replies[1].role === 'assistant' && replies[1].tools).toEqual([]);
		});

		it('shows the messages live as the run sends them, and the run’s record once it ends', async () => {
			let finish: (value: ExecutionResource) => void = () => {};
			let emit: (event: ExecutionEvent) => void = () => {};
			const session = new ChatSession({
				...host((_payload, onEvent) => {
					emit = onEvent;
					return new Promise((resolve) => (finish = resolve));
				}).value,
				respondsWithNodes: () => true
			});
			const pending = session.send('hi');
			emit({ id: 7, type: 'chat.message', executionId: 'e', nodeId: 'respond', at: '', data: { chatMessage: 'One moment…' } });
			emit({ id: 8, type: 'node.completed', executionId: 'e', nodeId: 'respond', at: '', status: 'succeeded' });
			expect(session.liveSent).toEqual([{ key: '7', text: 'One moment…' }]);
			expect(session.messages).toHaveLength(1);

			finish(responders(['One moment…', 'Done.']));
			await pending;
			expect(session.liveSent).toEqual([]);
			expect(session.messages.slice(1).map((message) => message.text)).toEqual(['One moment…', 'Done.']);
		});

		it('keeps what was said before a failure, then the failure with Try again', async () => {
			const session = new ChatSession({
				...host(async () => responders(['Checking…'], { status: 'failed', error: { message: 'execute node "Lookup": node "Lookup": timed out' } })).value,
				respondsWithNodes: () => true
			});
			await session.send('status?');
			const replies = session.messages.slice(1);
			expect(replies.map((message) => message.role)).toEqual(['assistant', 'error']);
			expect(replies[1].role === 'error' && [replies[1].text, replies[1].node, replies[1].prompt]).toEqual(['timed out', 'Lookup', 'status?']);
		});

		it('says the run sent nothing rather than showing the last node', async () => {
			const session = new ChatSession({ ...host(async () => responders([])).value, respondsWithNodes: () => true });
			await session.send('hello');
			const reply = session.messages[1];
			expect(reply.role).toBe('error');
			expect(reply.text).toBe('The run finished without a Respond to Chat node sending a message.');
		});

		it('shows the question a waiting run asked, answers it with the next message, and shows only what follows', async () => {
			const asked = responders(['Let me check.'], { id: 'exec_wait', status: 'waiting', waitingChatMessage: 'Which size?' });
			const answered = responders(['Let me check.', 'Large it is.'], { id: 'exec_wait' });
			const replies: { executionId: string; payload: ChatSendPayload }[] = [];
			const fake = host(async () => asked);
			const session = new ChatSession({
				...fake.value,
				respondsWithNodes: () => true,
				reply: async (executionId, payload) => {
					replies.push({ executionId, payload });
					return answered;
				}
			});

			await session.send('a shirt');
			expect(session.messages.slice(1).map((message) => message.text)).toEqual(['Let me check.', 'Which size?']);
			expect(session.waiting).toEqual({ executionId: 'exec_wait', question: 'Which size?' });

			await session.send('Large');
			expect(fake.sent).toHaveLength(1);
			expect(replies).toEqual([{ executionId: 'exec_wait', payload: { action: 'sendMessage', sessionId: session.sessionId, chatInput: 'Large' } }]);
			expect(session.messages.map((message) => [message.role, message.text])).toEqual([
				['user', 'a shirt'],
				['assistant', 'Let me check.'],
				['assistant', 'Which size?'],
				['user', 'Large'],
				['assistant', 'Large it is.']
			]);
			expect(session.waiting).toBeNull();

			// The run has finished: the next message starts a new one.
			await session.send('another');
			expect(fake.sent).toHaveLength(2);
			expect(replies).toHaveLength(1);
		});

		/** A session whose first message pauses at a question, with its stream played by the test. */
		function pausing(before: ExecutionEvent[]) {
			const resumes: number[] = [];
			let emitReply: (event: ExecutionEvent) => void = () => {};
			let finish: (value: ExecutionResource) => void = () => {};
			const session = new ChatSession({
				...host(async (_payload, onEvent) => {
					for (const event of before) onEvent(event);
					return responders(['Let me check.', 'Hold on.'], { id: 'exec_wait', status: 'waiting', waitingChatMessage: 'Which size?' });
				}).value,
				respondsWithNodes: () => true,
				reply: (_executionId, _payload, onEvent, after) => {
					resumes.push(after);
					emitReply = onEvent;
					return new Promise((resolve) => (finish = resolve));
				}
			});
			return { session, resumes, emit: (event: ExecutionEvent) => emitReply(event), finish: (value: ExecutionResource) => finish(value) };
		}
		const event = (id: number, type: string, chatMessage?: string): ExecutionEvent => ({
			id,
			type,
			executionId: 'exec_wait',
			nodeId: chatMessage === undefined ? undefined : 'respond',
			at: '',
			data: chatMessage === undefined ? undefined : { chatMessage }
		});

		it('resumes after the pause when the record said it waits before the stream delivered all it sent', async () => {
			// The poll saw `waiting` after event 2: "Hold on." and the pause
			// itself had not come through the stream yet.
			const chat = pausing([event(1, 'execution.started'), event(2, 'chat.message', 'Let me check.')]);
			await chat.session.send('a shirt');
			const pending = chat.session.send('Large');
			expect(chat.resumes).toEqual([2]);
			// The server replays what followed event 2: the paused part's tail, then the answered part.
			chat.emit(event(3, 'chat.message', 'Hold on.'));
			chat.emit(event(4, 'execution.waiting'));
			chat.emit(event(5, 'execution.started'));
			chat.emit(event(6, 'chat.message', 'Large it is.'));
			expect(chat.session.liveSent.map((message) => message.text)).toEqual(['Large it is.']);
			chat.finish(responders(['Let me check.', 'Hold on.', 'Large it is.'], { id: 'exec_wait' }));
			await pending;
			expect(chat.session.messages.map((message) => message.text)).toEqual(['a shirt', 'Let me check.', 'Hold on.', 'Which size?', 'Large', 'Large it is.']);
		});

		it('resumes after the pause event, and shows the answered part a restarted server numbers from 1 again', async () => {
			const chat = pausing([event(1, 'execution.started'), event(2, 'chat.message', 'Let me check.'), event(3, 'chat.message', 'Hold on.'), event(4, 'execution.waiting')]);
			await chat.session.send('a shirt');
			const pending = chat.session.send('Large');
			expect(chat.resumes).toEqual([4]);
			// A new process: its ids start over, below the pause.
			chat.emit(event(1, 'execution.started'));
			chat.emit(event(2, 'chat.message', 'Large it is.'));
			expect(chat.session.liveSent.map((message) => message.text)).toEqual(['Large it is.']);
			chat.finish(responders(['Let me check.', 'Hold on.', 'Large it is.'], { id: 'exec_wait' }));
			await pending;
			expect(chat.session.messages.slice(-1).map((message) => message.text)).toEqual(['Large it is.']);
		});

		it('answers once: a refused answer leaves no wait behind, so the next message starts a new run', async () => {
			const fake = host(async () => responders([], { id: 'exec_wait', status: 'waiting', waitingChatMessage: 'Which size?' }));
			const session = new ChatSession({
				...fake.value,
				respondsWithNodes: () => true,
				reply: async () => {
					throw new Error('The question was already answered.');
				}
			});
			await session.send('a shirt');
			await session.send('Large');
			expect(session.messages.at(-1)).toMatchObject({ role: 'error', text: 'The question was already answered.', prompt: 'Large' });
			expect(session.waiting).toBeNull();
			await session.send('again');
			expect(fake.sent.map((payload) => payload.chatInput)).toEqual(['a shirt', 'again']);
		});

		it.each([401, 403])('keeps the question open when the answer is refused with %i before it reached the run', async (status) => {
			const fake = host(async () => responders(['Which size?'], { id: 'exec_wait', status: 'waiting', waitingChatMessage: 'Which size?' }));
			const abandoned: string[] = [];
			const replies: string[] = [];
			let refused = true;
			const session = new ChatSession({
				...fake.value,
				respondsWithNodes: () => true,
				reply: async (executionId, payload) => {
					if (refused) throw new ApiError(status, 'The embed session is not valid.');
					replies.push(`${executionId}: ${payload.chatInput}`);
					return responders(['Which size?', 'Large it is.'], { id: 'exec_wait' });
				},
				abandon: async (executionId) => {
					abandoned.push(executionId);
				}
			});
			await session.send('a shirt');
			await session.send('Large');
			const error = session.messages.at(-1)!;
			expect(error).toMatchObject({ role: 'error', prompt: 'Large' });
			expect(session.waiting).toMatchObject({ executionId: 'exec_wait' });

			// The host sent the next token: Try again answers the same run.
			refused = false;
			await session.retry(error.id);
			expect(replies).toEqual(['exec_wait: Large']);
			expect(fake.sent).toHaveLength(1);
			expect(session.messages.at(-1)).toMatchObject({ role: 'assistant', text: 'Large it is.' });
			session.reset();
			expect(abandoned).toEqual([]);
		});

		describe('a question whose node limits its wait', () => {
			afterEach(() => vi.useRealTimers());

			/** A chat asked "Which size?" for a minute, whose answers end as `reply` says. */
			async function asked(reply: () => Promise<ExecutionResource>) {
				vi.useFakeTimers({ now: new Date('2026-12-22T09:00:00Z') });
				const abandoned: string[] = [];
				let runs = 0;
				const fake = host(async () =>
					++runs === 1
						? responders(['Let me check.'], { id: 'exec_wait', status: 'waiting', waitingChatMessage: 'Which size?', resumeAt: '2026-12-22T09:01:00Z' })
						: responders(['From the top.'], { id: 'exec_new' })
				);
				const replies: string[] = [];
				const session = new ChatSession({
					...fake.value,
					respondsWithNodes: () => true,
					reply: (executionId) => {
						replies.push(executionId);
						return reply();
					},
					abandon: async (executionId) => {
						abandoned.push(executionId);
					}
				});
				await session.send('a shirt');
				return { session, fake, replies, abandoned };
			}

			it("hands the reply its question's limit, so the host knows a late one for what it is", async () => {
				const limits: (string | undefined)[] = [];
				for (const resumeAt of ['2026-12-22T09:01:00Z', undefined]) {
					const session = new ChatSession({
						...host(async () => responders([], { id: 'exec_wait', status: 'waiting', waitingChatMessage: 'Which size?', resumeAt })).value,
						respondsWithNodes: () => true,
						reply: async (_executionId, _payload, _onEvent, _after, until) => {
							limits.push(until);
							return responders(['Large it is.'], { id: 'exec_wait' });
						}
					});
					await session.send('a shirt');
					await session.send('Large');
				}
				expect(limits).toEqual(['2026-12-22T09:01:00Z', undefined]);
			});

			it('stops waiting at the limit, and a message too late starts a new run', async () => {
				const { session, fake, abandoned } = await asked(async () => {
					throw new ApiError(409, 'This run is not waiting for a chat reply.');
				});
				vi.advanceTimersByTime(59_999);
				expect(session.waiting).toEqual({ executionId: 'exec_wait', question: 'Which size?', until: '2026-12-22T09:01:00Z' });
				vi.advanceTimersByTime(1);
				expect(session.waiting).toBeNull();

				await session.send('Large');
				expect(fake.sent.map((payload) => payload.chatInput)).toEqual(['a shirt', 'Large']);
				expect(session.messages.map((message) => [message.role, message.text])).toEqual([
					['user', 'a shirt'],
					['assistant', 'Let me check.'],
					['assistant', 'Which size?'],
					['user', 'Large'],
					['assistant', 'From the top.']
				]);
				// The old run went on by itself: nothing here cancels it.
				session.reset();
				expect(abandoned).toEqual([]);
			});

			it('starts a new run when the old one finished and was not kept', async () => {
				const { session, fake } = await asked(async () => {
					throw new ApiError(404, 'execution not found');
				});
				vi.advanceTimersByTime(60_000);
				await session.send('Large');
				expect(fake.sent.map((payload) => payload.chatInput)).toEqual(['a shirt', 'Large']);
				expect(session.messages.at(-1)).toMatchObject({ role: 'assistant', text: 'From the top.' });
			});

			it('still answers when only this browser thinks the limit passed', async () => {
				const { session, fake, replies } = await asked(async () => responders(['Let me check.', 'Large it is.'], { id: 'exec_wait' }));
				vi.advanceTimersByTime(60_000);
				await session.send('Large');
				expect(replies).toEqual(['exec_wait']);
				expect(fake.sent).toHaveLength(1);
				expect(session.messages.at(-1)).toMatchObject({ role: 'assistant', text: 'Large it is.' });
			});

			it('shows any other refusal rather than starting over', async () => {
				const { session, fake } = await asked(async () => {
					throw new ApiError(500, 'chat reply failed');
				});
				await session.send('Large');
				expect(fake.sent).toHaveLength(1);
				expect(session.messages.at(-1)).toMatchObject({ role: 'error', prompt: 'Large' });
			});

			it('cancels the run when the chat is reset before the limit', async () => {
				const { session, abandoned } = await asked(async () => responders([]));
				session.reset();
				expect(abandoned).toEqual(['exec_wait']);
				vi.advanceTimersByTime(60_000);
				expect(session.waiting).toBeNull();
			});
		});

		it('without a way to answer, a waiting run is not answered here', async () => {
			const fake = host(async () => responders([], { id: 'exec_wait', status: 'waiting', waitingChatMessage: 'Which size?' }));
			const session = new ChatSession({ ...fake.value, respondsWithNodes: () => true });
			await session.send('a shirt');
			await session.send('Large');
			expect(fake.sent.map((payload) => payload.chatInput)).toEqual(['a shirt', 'Large']);
		});

		it('Reset session cancels a run waiting for the answer', async () => {
			const abandoned: string[] = [];
			const session = new ChatSession({
				...host(async () => responders([], { id: 'exec_wait', status: 'waiting', waitingChatMessage: 'Which size?' })).value,
				respondsWithNodes: () => true,
				reply: async () => responders([]),
				abandon: async (executionId) => {
					abandoned.push(executionId);
				}
			});
			await session.send('a shirt');
			session.reset();
			expect(abandoned).toEqual(['exec_wait']);
			expect(session.waiting).toBeNull();
			session.reset();
			expect(abandoned).toEqual(['exec_wait']);
		});

		it('leaving the editor cancels a run waiting for the answer, as a request that outlives the page', async () => {
			const abandoned: [string, boolean | undefined][] = [];
			const session = new ChatSession({
				...host(async () => responders([], { id: 'exec_wait', status: 'waiting', waitingChatMessage: 'Which size?' })).value,
				respondsWithNodes: () => true,
				reply: async () => responders([]),
				abandon: async (executionId, leaving) => {
					abandoned.push([executionId, leaving]);
				}
			});
			await session.send('a shirt');
			session.leave();
			expect(abandoned).toEqual([['exec_wait', true]]);
			expect(session.waiting).toBeNull();
			// pagehide after the unmount, or the other way round: one cancel.
			session.leave();
			expect(abandoned).toHaveLength(1);
		});

		it('a reply still running when the editor is left is cancelled if its run asks again', async () => {
			const abandoned: [string, boolean | undefined][] = [];
			let finish: (value: ExecutionResource) => void = () => {};
			const session = new ChatSession({
				...host(() => new Promise((resolve) => (finish = resolve))).value,
				respondsWithNodes: () => true,
				abandon: async (executionId, leaving) => {
					abandoned.push([executionId, leaving]);
				}
			});
			const pending = session.send('a shirt');
			session.leave();
			expect(abandoned).toEqual([]);
			finish(responders([], { id: 'exec_wait', status: 'waiting', waitingChatMessage: 'Which size?' }));
			await pending;
			expect(abandoned).toEqual([['exec_wait', true]]);
			expect(session.waiting).toBeNull();
		});

		it('a page kept for Back cancels the waiting run but can still ask and wait when it comes back', async () => {
			const abandoned: [string, boolean | undefined][] = [];
			const session = new ChatSession({
				...host(async () => responders([], { id: 'exec_wait', status: 'waiting', waitingChatMessage: 'Which size?' })).value,
				respondsWithNodes: () => true,
				reply: async () => responders([]),
				abandon: async (executionId, leaving) => {
					abandoned.push([executionId, leaving]);
				}
			});
			await session.send('a shirt');
			session.leave(true);
			expect(abandoned).toEqual([['exec_wait', true]]);
			// Back restores the page with this session: a new question waits.
			await session.send('a hat');
			expect(abandoned).toHaveLength(1);
			expect(session.waiting).not.toBeNull();
		});

		it('reads the messages even when the host did not say the trigger answers through them', async () => {
			const session = new ChatSession(host(async () => responders(['From the node.'])).value);
			await session.send('hello');
			expect(session.messages.slice(1).map((message) => message.text)).toEqual(['From the node.']);
		});
	});

	describe('after a reload', () => {
		const MINUTE = 60_000;

		/** One browser tab and its server: each `open` is the editor of `workflowId` after a page load. */
		function tab() {
			const stored = new Map<string, string>();
			const storage = { getItem: (key: string) => stored.get(key) ?? null, setItem: (key: string, value: string) => void stored.set(key, value), removeItem: (key: string) => void stored.delete(key) } as Storage;
			const runs = new Map<string, ExecutionResource>();
			const sent: ChatSendPayload[] = [];
			const abandoned: string[] = [];
			/** Records a run of `chatInput` on the server. */
			const record = (id: string, chatInput: string, partial: Partial<ExecutionResource> = {}) => {
				const run = execution(`echo: ${chatInput}`, { id, input: { chatInput }, startedAt: new Date(Date.now() - 1500).toISOString(), finishedAt: new Date().toISOString(), ...partial });
				runs.set(id, run);
				return run;
			};
			const open = (workflowId = 'wf_1', extra: Partial<ChatHost> = {}, owner = 'usr_1') =>
				new ChatSession({
					...host().value,
					send: async (payload, _onEvent, onQueued) => {
						sent.push(payload);
						const id = `exec_${sent.length}`;
						onQueued(id);
						return record(id, payload.chatInput);
					},
					abandon: async (id) => void abandoned.push(id),
					kept: chatKeeper(workflowId, owner, () => storage),
					load: async (id) => {
						const run = runs.get(id);
						if (!run) throw new ApiError(404, 'not found');
						return run;
					},
					...extra
				});
			return { stored, runs, sent, abandoned, record, open };
		}
		const shown = (session: ChatSession) => session.messages.map((message) => [message.role, message.text]);

		it('brings the session and its messages back, and goes on in the same session', async () => {
			const page = tab();
			const before = page.open();
			await before.send('my name is Budi');
			await before.send('two');

			const after = page.open();
			expect(after.sessionId).toBe(before.sessionId);
			await after.restore();
			expect(shown(after)).toEqual(shown(before));
			const reply = after.messages[1];
			expect(reply.role === 'assistant' && [reply.execution.id, reply.seconds]).toEqual(['exec_1', 1.5]);
			expect(after.recall('older')).toBe(true);
			expect(after.draft).toBe('two');

			await after.send('three');
			expect(page.sent.at(-1)?.sessionId).toBe(before.sessionId);
			// Read back once: the dock may ask again.
			await after.restore();
			expect(after.messages).toHaveLength(6);
			const again = page.open();
			await again.restore();
			expect(again.messages).toHaveLength(6);
		});

		it('keeps ids in the browser and no message', async () => {
			const page = tab();
			const session = page.open();
			await session.send('a secret');
			expect([...page.stored]).toEqual([['kilasflow.chat-session.usr_1.wf_1', JSON.stringify({ sessionId: session.sessionId, runs: ['exec_1'] })]]);
			// Whose chat it is is not known, as in the embedded editor: nothing is kept.
			expect(chatKeeper('wf_1', null)).toBeUndefined();
			expect(chatKeeper('', 'usr_1')).toBeUndefined();
		});

		it('gives the next person in the tab a session of their own, and the first one theirs back', async () => {
			const page = tab();
			const ayu = page.open('wf_1', {}, 'usr_ayu');
			await ayu.send('my name is Ayu');
			const beni = page.open('wf_1', {}, 'usr_beni');
			await beni.restore();
			expect(beni.messages).toEqual([]);
			expect(beni.sessionId).not.toBe(ayu.sessionId);
			await beni.send('hello');
			const back = page.open('wf_1', {}, 'usr_ayu');
			await back.restore();
			expect(shown(back)).toEqual(shown(ayu));
			expect(back.sessionId).toBe(ayu.sessionId);
		});

		it('keeps a session per workflow, and Reset session forgets its own', async () => {
			const page = tab();
			const first = page.open('wf_1');
			const second = page.open('wf_2');
			await first.send('one');
			await second.send('two');
			first.reset();

			const firstAgain = page.open('wf_1');
			await firstAgain.restore();
			expect(firstAgain.sessionId).not.toBe(first.sessionId);
			expect(firstAgain.messages).toEqual([]);
			const secondAgain = page.open('wf_2');
			await secondAgain.restore();
			expect(secondAgain.sessionId).toBe(second.sessionId);
			expect(shown(secondAgain)).toEqual([
				['user', 'two'],
				['assistant', 'echo: two']
			]);
		});

		it('starts over on a storage that holds something else or refuses', async () => {
			for (const raw of ['{', '[]', '{"sessionId":7,"runs":[]}', '{"sessionId":"s"}']) expect(parseKeptChat(raw)).toBeNull();
			expect(parseKeptChat('{"sessionId":"s","runs":["a",1]}')).toEqual({ sessionId: 's', runs: ['a'] });
			const refusing = chatKeeper('wf_1', '', () => {
				throw new Error('blocked');
			});
			const session = tab().open('wf_1', { kept: refusing });
			await session.send('hello');
			expect(session.messages).toHaveLength(2);
		});

		it('sends nothing while it reads, and a reset meanwhile wins', async () => {
			const page = tab();
			await page.open().send('one');
			let answer: () => void = () => {};
			const session = page.open('wf_1', { load: (id) => new Promise((resolve) => (answer = () => resolve(page.runs.get(id)!))) });
			const reading = session.restore();
			session.draft = 'too early';
			expect(session.restoring).toBe(true);
			expect(session.canSend).toBe(false);
			await session.send();
			expect(page.sent).toHaveLength(1);
			session.reset();
			expect(session.restoring).toBe(false);
			answer();
			await reading;
			expect(session.messages).toEqual([]);
		});

		it('says once where runs are gone', async () => {
			const page = tab();
			const before = page.open();
			for (const text of ['one', 'two', 'three']) await before.send(text);
			page.runs.delete('exec_1');
			page.runs.delete('exec_2');
			const after = page.open();
			await after.restore();
			expect(after.messages.map((message) => message.role)).toEqual(['note', 'user', 'assistant']);
			expect(after.messages[0].text).toContain('deleted or could not be loaded');
		});

		it('says which messages the memory no longer keeps, where that is known', async () => {
			const page = tab();
			const before = page.open();
			for (const text of ['old', 'new']) await before.send(text);
			page.record('exec_1', 'old', { finishedAt: new Date(Date.now() - 11 * MINUTE).toISOString() });

			const some = page.open('wf_1', { memoryMinutes: () => 10 });
			await some.restore();
			expect(some.messages.map((message) => message.role)).toEqual(['user', 'assistant', 'note', 'user', 'assistant']);
			expect(some.messages[2].text).toContain('no longer remembers the messages above');

			page.record('exec_2', 'new', { finishedAt: new Date(Date.now() - 11 * MINUTE).toISOString() });
			const all = page.open('wf_1', { memoryMinutes: () => 10 });
			await all.restore();
			expect(all.messages.map((message) => message.role)).toEqual(['user', 'assistant', 'user', 'assistant', 'note']);

			const unknown = page.open('wf_1', { memoryMinutes: () => null });
			await unknown.restore();
			expect(unknown.messages).toHaveLength(4);
		});

		it('keeps a failure with Try again, and the tools a reply used', async () => {
			const page = tab();
			const before = page.open();
			for (const text of ['sum', 'boom']) await before.send(text);
			const call = { item: 0, startedAt: '', status: 'completed' as const };
			page.record('exec_1', 'sum', {
				nodeRuns: [
					{
						nodeId: 'agent',
						status: 'succeeded',
						sequence: 1,
						attempt: 1,
						runIndex: 0,
						startedAt: '',
						output: [[{ json: { output: '42' } }]],
						aiLog: {
							entries: [
								{ ...call, id: 'm', kind: 'model', name: 'gpt' },
								{ ...call, id: 't', parentId: 'm', kind: 'tool', name: 'calculator', input: { expression: '21*2' }, output: '42' },
								// What the tool did inside itself is not a step of the chat.
								{ ...call, id: 'm2', parentId: 't', kind: 'model', name: 'gpt' },
								{ ...call, id: 't2', parentId: 'm2', kind: 'tool', name: 'inner' }
							]
						}
					}
				]
			});
			page.record('exec_2', 'boom', { status: 'failed', error: { message: 'execute node "Sales agent": out of credit' } });

			const after = page.open();
			await after.restore();
			const reply = after.messages[1];
			expect(reply.role === 'assistant' && reply.tools).toEqual([{ key: 'calculator#1', name: 'calculator', status: 'done', input: { expression: '21*2' }, output: '42' }]);
			expect(after.messages[3]).toMatchObject({ role: 'error', text: 'out of credit', node: 'Sales agent', prompt: 'boom' });
			await after.retry(after.messages[3].id);
			expect(page.sent.at(-1)?.chatInput).toBe('boom');
		});

		it('follows a run the reload interrupted, without sending it again', async () => {
			const page = tab();
			const interrupted = page.open('wf_1', {
				send: (payload, _onEvent, onQueued) => {
					onQueued('exec_slow');
					page.record('exec_slow', payload.chatInput, { status: 'running', finishedAt: undefined, nodeRuns: [] });
					return new Promise(() => {});
				}
			});
			void interrupted.send('slow one');

			let finish: (run: ExecutionResource) => void = () => {};
			const followed: string[] = [];
			const after = page.open('wf_1', {
				follow: (id) => {
					followed.push(id);
					return new Promise((resolve) => (finish = resolve));
				}
			});
			const reading = after.restore();
			await vi.waitFor(() => expect(after.sending).toBe(true));
			expect(shown(after)).toEqual([['user', 'slow one']]);
			finish(page.record('exec_slow', 'slow one'));
			await reading;
			expect(followed).toEqual(['exec_slow']);
			expect(page.sent).toEqual([]);
			expect(after.sending).toBe(false);
			expect(shown(after)).toEqual([
				['user', 'slow one'],
				['assistant', 'echo: slow one']
			]);
		});

		describe('a question of a Respond to Chat node', () => {
			const limit = { options: { limitWaitTime: { values: { resumeAmount: 1 } } } };
			const nodes = (parameters: Record<string, unknown> = {}) => () => [...NODES, { id: 'ask', name: 'Ask', type: 'kilasflow.respondToChat', parameters }, { id: 'say', name: 'Say', type: 'kilasflow.respondToChat' }];
			const step = (nodeId: string, sequence: number, partial: Record<string, unknown>) => ({ nodeId, sequence, status: 'succeeded', attempt: 1, runIndex: 0, startedAt: '', ...partial });
			const item = (chatInput: string) => ({ json: { chatInput } });
			const asked = (answer: string) => step('ask', 1, { input: { main: [item('a shirt')] }, output: [[item(answer)]] });
			const said = step('say', 2, { output: [[item('large')]], response: { chatMessage: 'Large it is.' } });

			async function readBack(partial: Partial<ExecutionResource>, parameters?: Record<string, unknown>) {
				const page = tab();
				await page.open().send('a shirt');
				page.record('exec_1', 'a shirt', partial);
				const session = page.open('wf_1', { nodes: nodes(parameters), respondsWithNodes: () => true });
				await session.restore();
				return { page, session };
			}

			it('once answered, shows the answer and says the question is not kept', async () => {
				const { session } = await readBack({ nodeRuns: [asked('large'), said] });
				expect(session.messages.map((message) => message.role)).toEqual(['user', 'note', 'user', 'assistant']);
				expect(session.messages[2].text).toBe('large');
				// The run's time holds the wait, so it is not the reply's.
				expect(session.messages[3]).toMatchObject({ text: 'Large it is.', seconds: undefined });
			});

			it('takes the same words as an answer, unless the question had a limit that may have passed', async () => {
				const answered = await readBack({ nodeRuns: [asked('a shirt'), said] });
				expect(answered.session.messages.map((message) => message.role)).toEqual(['user', 'note', 'user', 'assistant']);
				const lapsed = await readBack({ nodeRuns: [asked('a shirt'), said] }, limit);
				expect(lapsed.session.messages.map((message) => message.role)).toEqual(['user', 'note', 'assistant']);
			});

			it('cancelled by leaving, is not open any more', async () => {
				const { page, session } = await readBack({ status: 'cancelled', nodeRuns: [step('ask', 1, { status: 'cancelled' })] });
				expect(session.messages.map((message) => message.role)).toEqual(['user', 'note']);
				expect(session.messages[1].text).toContain('cancelled before an answer came');
				expect(session.waiting).toBeNull();
				expect(page.abandoned).toEqual([]);
			});

			it('still open because leaving did not get to it, is cancelled now', async () => {
				const { page, session } = await readBack({ status: 'waiting', finishedAt: undefined, waitingChatMessage: 'Which size?', nodeRuns: [] });
				expect(session.messages.map((message) => message.role)).toEqual(['user', 'assistant', 'note']);
				expect(session.messages[1].text).toBe('Which size?');
				expect(session.waiting).toBeNull();
				expect(page.abandoned).toEqual(['exec_1']);
			});
		});
	});
});
