import { describe, expect, it } from 'vitest';

import type { ExecutionResource } from '#lib/api/generated/models/index.js';

import { CHAT_MESSAGE_EVENT, CHAT_TRIGGER_TYPE, chatHasMemory, chatMemoryMinutes, chatMessageOfRun, chatReplyFromExecution, chatResponderReplies, chatRespondsWithNodes, chatTriggerIn, liveChatMessage, sentChatMessages, waitingChatQuestion } from './chat';

function execution(partial: Partial<ExecutionResource>): ExecutionResource {
	return {
		id: 'ex_1',
		workflowId: 'wf_1',
		workflowVersionId: 'ver_1',
		status: 'succeeded',
		trigger: 'manual',
		startedAt: '2026-09-21T00:00:00Z',
		nodeRuns: [],
		...partial
	};
}

describe('chatReplyFromExecution', () => {
	it('reads a string output from the last succeeded node', () => {
		const reply = chatReplyFromExecution(
			execution({
				nodeRuns: [
					{ nodeId: 'chat', status: 'succeeded', sequence: 0, attempt: 1, runIndex: 0, startedAt: '', output: [[{ json: { chatInput: 'hi' } }]] },
					{ nodeId: 'agent', status: 'succeeded', sequence: 1, attempt: 1, runIndex: 0, startedAt: '', output: [[{ json: { output: 'hello there' } }]] }
				]
			}),
			'chat'
		);
		expect(reply).toEqual({ kind: 'reply', text: 'hello there' });
	});

	it('stringifies an object output', () => {
		const reply = chatReplyFromExecution(
			execution({
				nodeRuns: [
					{ nodeId: 'chat', status: 'succeeded', sequence: 0, attempt: 1, runIndex: 0, startedAt: '', output: [[{ json: {} }]] },
					{ nodeId: 'agent', status: 'succeeded', sequence: 1, attempt: 1, runIndex: 0, startedAt: '', output: [[{ json: { output: { answer: 42 } } }]] }
				]
			}),
			'chat'
		);
		expect(reply).toEqual({ kind: 'reply', text: '{"answer":42}' });
	});

	it('falls back to text when output is absent', () => {
		const reply = chatReplyFromExecution(
			execution({
				nodeRuns: [
					{ nodeId: 'chain', status: 'succeeded', sequence: 1, attempt: 1, runIndex: 0, startedAt: '', output: [[{ json: { text: 'from the chain' } }]] }
				]
			}),
			'chat'
		);
		expect(reply).toEqual({ kind: 'reply', text: 'from the chain' });
	});

	it('walks back past a succeeded Set that has neither output nor text', () => {
		const reply = chatReplyFromExecution(
			execution({
				nodeRuns: [
					{ nodeId: 'chat', status: 'succeeded', sequence: 0, attempt: 1, runIndex: 0, startedAt: '', output: [[{ json: { chatInput: 'hi' } }]] },
					{ nodeId: 'agent', status: 'succeeded', sequence: 1, attempt: 1, runIndex: 0, startedAt: '', output: [[{ json: { output: 'from the agent' } }]] },
					{ nodeId: 'set', status: 'succeeded', sequence: 2, attempt: 1, runIndex: 0, startedAt: '', output: [[{ json: { status: 'stored' } }]] }
				]
			}),
			'chat'
		);
		expect(reply).toEqual({ kind: 'reply', text: 'from the agent' });
	});

	it('walks back past skipped nodes and the chat trigger', () => {
		const reply = chatReplyFromExecution(
			execution({
				nodeRuns: [
					{ nodeId: 'chat', status: 'succeeded', sequence: 0, attempt: 1, runIndex: 0, startedAt: '', output: [[{ json: { chatInput: 'hi' } }]] },
					{ nodeId: 'agent', status: 'succeeded', sequence: 1, attempt: 1, runIndex: 0, startedAt: '', output: [[{ json: { output: 'kept' } }]] },
					{ nodeId: 'note', status: 'skipped', sequence: 2, attempt: 1, runIndex: 0, startedAt: '', output: [[{ json: { output: 'nope' } }]] }
				]
			}),
			'chat'
		);
		expect(reply).toEqual({ kind: 'reply', text: 'kept' });
	});

	it('names the last succeeded node when neither output nor text is present', () => {
		const reply = chatReplyFromExecution(
			execution({
				nodeRuns: [
					{ nodeId: 'chat', status: 'succeeded', sequence: 0, attempt: 1, runIndex: 0, startedAt: '', output: [[{ json: { chatInput: 'hi' } }]] },
					{ nodeId: 'http', status: 'succeeded', sequence: 1, attempt: 1, runIndex: 0, startedAt: '', output: [[{ json: { status: 200 } }]] }
				]
			}),
			'chat'
		);
		expect(reply).toEqual({ kind: 'missing', nodeId: 'http' });
	});

	it('surfaces a failed run from execution.error', () => {
		const reply = chatReplyFromExecution(
			execution({
				status: 'failed',
				error: { message: 'model timed out' },
				nodeRuns: [{ nodeId: 'agent', status: 'failed', sequence: 1, attempt: 1, runIndex: 0, startedAt: '' }]
			}),
			'chat'
		);
		expect(reply).toEqual({ kind: 'error', text: 'model timed out' });
	});
});

describe('chatTriggerIn', () => {
	it('finds the chat trigger by type, ignoring canvas selection', () => {
		expect(chatTriggerIn([{ id: 'a', type: 'kilasflow.manual' }, { id: 'c', type: CHAT_TRIGGER_TYPE }])?.id).toBe('c');
		expect(chatTriggerIn([{ id: 'a', type: 'kilasflow.manual' }])).toBeUndefined();
	});
});

describe('chatReplyFromExecution failures', () => {
	const providerError =
		'model turn 1: model request failed with status 404: {"error":{"message":"model \'no-such-model\' not found","type":"not_found_error","param":null,"code":null}}';

	it('names the failed node and lifts the provider message out of its JSON', () => {
		const reply = chatReplyFromExecution(
			execution({
				status: 'failed',
				error: { message: `execute node "agent": node "AI Agent": ${providerError}` },
				nodeRuns: [
					{ nodeId: 'chat', status: 'succeeded', sequence: 0, attempt: 1, runIndex: 0, startedAt: '' },
					{ nodeId: 'agent', status: 'failed', sequence: 1, attempt: 1, runIndex: 0, startedAt: '', error: { message: `node "AI Agent": ${providerError}` } }
				]
			}),
			'chat',
			[{ id: 'agent', name: 'AI Agent' }]
		);
		expect(reply).toEqual({
			kind: 'error',
			node: 'AI Agent',
			text: "model 'no-such-model' not found",
			detail: 'model turn 1: model request failed with status 404'
		});
	});

	it('strips the engine prefixes from a plain error', () => {
		const reply = chatReplyFromExecution(
			execution({
				status: 'failed',
				error: { message: 'execute node "set": node "Format": cannot read toUpperCase() of undefined' },
				nodeRuns: [{ nodeId: 'set', status: 'failed', sequence: 1, attempt: 1, runIndex: 0, startedAt: '' }]
			}),
			'chat',
			[{ id: 'set', name: 'Format' }]
		);
		expect(reply).toEqual({ kind: 'error', node: 'Format', text: 'cannot read toUpperCase() of undefined' });
	});
});

describe('chatReplyFromExecution failures named by the run', () => {
	it('reads the node name from the run error when no node run carries it', () => {
		const reply = chatReplyFromExecution(
			execution({
				status: 'failed',
				error: { message: 'execute node "Call billing": upstream said no' },
				nodeRuns: []
			}),
			'chat',
			[]
		);
		expect(reply).toEqual({ kind: 'error', node: 'Call billing', text: 'upstream said no' });
	});
});

describe('chatHasMemory', () => {
	it('is true only when a memory sub-node is wired to something', () => {
		const nodes = [
			{ id: 'agent', type: 'kilasflow.agent' },
			{ id: 'mem', type: 'kilasflow.memoryBuffer' }
		];
		const wired = [{ id: 'c1', kind: 'ai_memory', source: { nodeId: 'mem', port: 'memory' }, target: { nodeId: 'agent', port: 'memory' } }];
		expect(chatHasMemory(nodes, wired)).toBe(true);
		expect(chatHasMemory(nodes, [])).toBe(false);
		expect(chatHasMemory([{ id: 'agent', type: 'kilasflow.agent' }], [])).toBe(false);
	});

	it('counts the Postgres and Redis chat memories too', () => {
		for (const type of ['kilasflow.memoryPostgresChat', 'kilasflow.memoryRedisChat']) {
			const nodes = [
				{ id: 'agent', type: 'kilasflow.agent' },
				{ id: 'mem', type }
			];
			const wired = [{ id: 'c1', kind: 'ai_memory', source: { nodeId: 'mem', port: 'memory' }, target: { nodeId: 'agent', port: 'memory' } }];
			expect(chatHasMemory(nodes, wired)).toBe(true);
		}
	});
});

describe('chatMemoryMinutes', () => {
	const wire = (nodeId: string) => ({ kind: 'ai_memory', source: { nodeId } });
	const simple = (id: string, maxAgeMinutes?: unknown) => ({ id, type: 'kilasflow.memoryBuffer', parameters: { maxAgeMinutes } });

	it('reads the age as the server does: unset, 0 or under a minute is a day', () => {
		expect(chatMemoryMinutes([simple('a', 30)], [wire('a')])).toBe(30);
		for (const age of [undefined, 0, 0.5]) expect(chatMemoryMinutes([simple('a', age)], [wire('a')])).toBe(1440);
		expect(chatMemoryMinutes([simple('a', 30), simple('b', 60)], [wire('a'), wire('b')])).toBe(60);
	});

	it('is null where the age is not known: no memory, an expression, a memory kept elsewhere', () => {
		expect(chatMemoryMinutes([simple('a', 30)], [])).toBeNull();
		expect(chatMemoryMinutes([simple('a', { mode: 'expression', value: '{{ 5 }}' })], [wire('a')])).toBeNull();
		expect(chatMemoryMinutes([simple('a', 30), { id: 'b', type: 'kilasflow.memoryRedisChat' }], [wire('a'), wire('b')])).toBeNull();
	});
});

describe('Respond to Chat messages', () => {
	const sent = (nodeId: string, sequence: number, chatMessage: unknown, status = 'succeeded') => ({
		nodeId,
		status,
		sequence,
		attempt: 1,
		runIndex: 0,
		startedAt: '',
		output: [[{ json: { chatInput: 'hi' } }]],
		response: { chatMessage }
	});

	it('reads the trigger’s response mode', () => {
		expect(chatRespondsWithNodes({ parameters: { options: { responseMode: 'responseNodes' } } })).toBe(true);
		expect(chatRespondsWithNodes({ parameters: { options: { responseMode: 'lastNode' } } })).toBe(false);
		expect(chatRespondsWithNodes({ parameters: {} })).toBe(false);
		expect(chatRespondsWithNodes(undefined)).toBe(false);
	});

	it('reads a node run’s message the way the public chat does: a string chatMessage only', () => {
		expect(chatMessageOfRun({ response: { chatMessage: 'Hello' } })).toBe('Hello');
		expect(chatMessageOfRun({ response: { chatMessage: '' } })).toBe('');
		expect(chatMessageOfRun({ response: { chatMessage: 3 } })).toBeNull();
		expect(chatMessageOfRun({ response: { statusCode: 200 } })).toBeNull();
		expect(chatMessageOfRun({ response: undefined })).toBeNull();
	});

	it('lists the messages in the order the nodes ran, a node in a loop once per run, skipping runs that did not succeed', () => {
		const messages = sentChatMessages(
			execution({
				nodeRuns: [
					sent('later', 4, 'Third'),
					sent('ask', 1, 'First'),
					sent('ask', 2, 'Second'),
					sent('broken', 3, 'never sent', 'failed'),
					{ nodeId: 'agent', status: 'succeeded', sequence: 5, attempt: 1, runIndex: 0, startedAt: '', output: [[{ json: { output: 'not a chat message' } }]] }
				]
			})
		);
		expect(messages).toEqual([
			{ key: 'ask#1', nodeId: 'ask', text: 'First' },
			{ key: 'ask#2', nodeId: 'ask', text: 'Second' },
			{ key: 'later#4', nodeId: 'later', text: 'Third' }
		]);
	});

	it('answers with the messages, then the failure; a run that sent nothing is silent, not the last node', () => {
		expect(chatResponderReplies(execution({ nodeRuns: [sent('a', 1, 'One'), sent('b', 2, 'Two')] }))).toEqual([
			{ kind: 'reply', text: 'One' },
			{ kind: 'reply', text: 'Two' }
		]);
		const failed = chatResponderReplies(
			execution({ status: 'failed', error: { message: 'execute node "Lookup": node "Lookup": timed out' }, nodeRuns: [sent('a', 1, 'One moment…')] })
		);
		expect(failed).toEqual([
			{ kind: 'reply', text: 'One moment…' },
			{ kind: 'error', text: 'timed out', node: 'Lookup' }
		]);
		expect(
			chatResponderReplies(
				execution({ nodeRuns: [{ nodeId: 'agent', status: 'succeeded', sequence: 1, attempt: 1, runIndex: 0, startedAt: '', output: [[{ json: { output: 'ignored' } }]] }] })
			)
		).toEqual([{ kind: 'silent' }]);
	});

	it('ends with the question a waiting run asked, after what it sent that is not already shown', () => {
		const waiting = execution({ status: 'waiting', waitingChatMessage: 'Which size?', nodeRuns: [sent('a', 1, 'Earlier'), sent('b', 3, 'Checking stock…')] });
		expect(waitingChatQuestion(waiting)).toBe('Which size?');
		expect(chatResponderReplies(waiting, [], new Set(['a#1']))).toEqual([
			{ kind: 'reply', text: 'Checking stock…' },
			{ kind: 'reply', text: 'Which size?' }
		]);
		expect(waitingChatQuestion(execution({ status: 'waiting' }))).toBeNull();
		expect(waitingChatQuestion(execution({ status: 'succeeded', waitingChatMessage: 'stale' }))).toBeNull();
	});

	it('reads a live chat.message event, and nothing else', () => {
		expect(liveChatMessage({ type: CHAT_MESSAGE_EVENT, data: { chatMessage: 'On it' } })).toBe('On it');
		expect(liveChatMessage({ type: 'webhook.response', data: { chatMessage: 'On it' } })).toBeNull();
		expect(liveChatMessage({ type: CHAT_MESSAGE_EVENT, data: 'On it' })).toBeNull();
	});
});
