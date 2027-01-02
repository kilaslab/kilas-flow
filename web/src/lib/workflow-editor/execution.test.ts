import { afterEach, describe, expect, it } from 'vitest';

import type { Connection, Definition, ExecutionNodeRunResource, Node } from '#lib/api/generated/models/index.js';
import { setLocale } from '#lib/i18n/locale.svelte.js';
import {
	binaryAttachments,
	consoleTone,
	edgeItemCounts,
	executionDurationMs,
	formatBytes,
	formatDuration,
	formatTimestamp,
	latestNodeRuns,
	nodeRunStatus,
	nodeRunViews,
	parseConsole,
	printsToConsole,
	runCaption,
	runStepCount,
	runWarnings,
	runState,
	runStateIcon,
	runStateLabel,
	selectableNodeRuns,
	statusIcon,
	statusLabel,
	statusToken,
	statusTone,
	triggerLabel,
	waitingNotice,
	describeError,
	formatDay,
	runFailureLine
} from './execution';

function nodeRun(overrides: Partial<ExecutionNodeRunResource> & { nodeId: string }): ExecutionNodeRunResource {
	return {
		attempt: 1,
		// The Nth time the node ran, distinct from attempt, which counts
		// retries of one run.
		runIndex: 0,
		sequence: 1,
		status: 'succeeded',
		startedAt: '2026-09-05T01:00:00Z',
		...overrides
	};
}

describe('latestNodeRuns', () => {
	it('keeps the final attempt for each node', () => {
		const runs = latestNodeRuns([
			nodeRun({ nodeId: 'a', attempt: 1, sequence: 1, status: 'failed' }),
			nodeRun({ nodeId: 'a', attempt: 2, sequence: 2, status: 'succeeded' }),
			nodeRun({ nodeId: 'b', attempt: 1, sequence: 3 })
		]);

		expect(runs.get('a')?.attempt).toBe(2);
		expect(runs.get('a')?.status).toBe('succeeded');
		expect(runs.get('b')?.attempt).toBe(1);
	});

	it('tolerates a missing trace', () => {
		expect(latestNodeRuns(null).size).toBe(0);
		expect(latestNodeRuns(undefined).size).toBe(0);
	});

	it('does not let a pruned tail row erase a node that ran', () => {
		// The loop body ran three times and then had its bookkeeping row pruned;
		// the canvas used to read that skipped tail as "Not reached".
		const runs = latestNodeRuns([
			nodeRun({ nodeId: 'tag', sequence: 0, status: 'succeeded' }),
			nodeRun({ nodeId: 'tag', sequence: 1, status: 'succeeded' }),
			nodeRun({ nodeId: 'tag', sequence: 2, status: 'succeeded' }),
			nodeRun({ nodeId: 'tag', sequence: 3, status: 'skipped' })
		]);

		expect(runs.get('tag')?.status).toBe('succeeded');
		expect(runs.get('tag')?.sequence).toBe(2);
	});

	it('still shows the deciding attempt of a retried run', () => {
		const runs = latestNodeRuns([
			nodeRun({ nodeId: 'a', attempt: 1, sequence: 1, status: 'succeeded' }),
			nodeRun({ nodeId: 'a', attempt: 2, sequence: 1, status: 'failed' })
		]);

		expect(runs.get('a')?.status).toBe('failed');
	});
});

describe('nodeRunStatus', () => {
	const runs = latestNodeRuns([
		nodeRun({ nodeId: 'ran', status: 'succeeded' }),
		nodeRun({ nodeId: 'broke', status: 'failed' })
	]);

	it('reports the recorded status of a node that ran', () => {
		expect(nodeRunStatus('ran', runs)).toBe('succeeded');
		expect(nodeRunStatus('broke', runs)).toBe('failed');
	});

	it('distinguishes a node that never ran from one that failed', () => {
		expect(nodeRunStatus('never-reached', runs)).toBe('skipped');
	});
});

describe('edgeItemCounts', () => {
	const definitions: Definition[] = [
		{
			type: 'kilasflow.if',
			version: 1,
			displayName: 'IF',
			category: 'Core',
			group: ['transform'],
			source: 'builtin',
			description: '',
			inputs: [{ name: 'main', kind: 'main' }],
			outputs: [
				{ name: 'true', kind: 'main' },
				{ name: 'false', kind: 'main' }
			],
			parameters: [],
			sharedSettings: []
		},
		{
			type: 'kilasflow.set',
			version: 1,
			displayName: 'Set',
			category: 'Core',
			group: ['transform'],
			source: 'builtin',
			description: '',
			inputs: [{ name: 'main', kind: 'main' }],
			outputs: [{ name: 'main', kind: 'main' }],
			parameters: [],
			sharedSettings: []
		}
	];
	const nodes: Node[] = [
		{ id: 'if', name: 'IF', type: 'kilasflow.if', typeVersion: 1, position: { x: 0, y: 0 } },
		{ id: 'yes', name: 'Yes', type: 'kilasflow.set', typeVersion: 1, position: { x: 0, y: 0 } },
		{ id: 'no', name: 'No', type: 'kilasflow.set', typeVersion: 1, position: { x: 0, y: 0 } }
	];
	const connections: Connection[] = [
		{ id: 'c-true', kind: 'main', source: { nodeId: 'if', port: 'true' }, target: { nodeId: 'yes', port: 'main' } },
		{ id: 'c-false', kind: 'main', source: { nodeId: 'if', port: 'false' }, target: { nodeId: 'no', port: 'main' } }
	];

	it('counts the items each branch actually carried', () => {
		const counts = edgeItemCounts(connections, nodes, definitions, [
			nodeRun({ nodeId: 'if', output: [[{ json: { a: 1 } }, { json: { a: 2 } }], [{ json: { a: 3 } }]] })
		]);

		expect(counts.get('c-true')).toBe(2);
		expect(counts.get('c-false')).toBe(1);
	});

	it('sums a loop body’s iterations instead of reading the last one', () => {
		// Tag ran three times for 2, 2 and 1 items, then the runner pruned a
		// bookkeeping row: the edge used to read "0 items" off that tail.
		const counts = edgeItemCounts(connections, nodes, definitions, [
			nodeRun({ nodeId: 'if', sequence: 0, output: [[{ json: { n: 1 } }, { json: { n: 2 } }], []] }),
			nodeRun({ nodeId: 'if', sequence: 1, output: [[{ json: { n: 3 } }, { json: { n: 4 } }], []] }),
			nodeRun({ nodeId: 'if', sequence: 2, output: [[{ json: { n: 5 } }], []] }),
			nodeRun({ nodeId: 'if', sequence: 3, status: 'skipped' })
		]);

		expect(counts.get('c-true')).toBe(5);
		expect(counts.get('c-false')).toBe(0);
	});

	it('counts a retried sequence once, by its latest attempt', () => {
		// A retry replaces its attempt; it does not add another iteration.
		const counts = edgeItemCounts(connections, nodes, definitions, [
			nodeRun({ nodeId: 'if', sequence: 0, attempt: 1, output: [[{ json: { a: 1 } }], []] }),
			nodeRun({ nodeId: 'if', sequence: 0, attempt: 2, output: [[{ json: { a: 1 } }, { json: { a: 2 } }], []] })
		]);

		expect(counts.get('c-true')).toBe(2);
	});

	it('omits a count when the source node produced no recorded output', () => {
		const counts = edgeItemCounts(connections, nodes, definitions, []);

		expect(counts.has('c-true')).toBe(false);
	});

	it('reports an empty branch as zero rather than unknown', () => {
		const counts = edgeItemCounts(connections, nodes, definitions, [
			nodeRun({ nodeId: 'if', output: [[], [{ json: {} }]] })
		]);

		expect(counts.get('c-true')).toBe(0);
		expect(counts.get('c-false')).toBe(1);
	});

	it('counts through a resolved definition when the stored version is newer', () => {
		const imported: Node[] = [
			{ id: 'if', name: 'IF', type: 'kilasflow.if', typeVersion: 2.2, position: { x: 0, y: 0 } },
			{ id: 'yes', name: 'Yes', type: 'kilasflow.set', typeVersion: 3.4, position: { x: 0, y: 0 } },
			{ id: 'no', name: 'No', type: 'kilasflow.set', typeVersion: 3.4, position: { x: 0, y: 0 } }
		];
		const counts = edgeItemCounts(connections, imported, definitions, [
			nodeRun({ nodeId: 'if', output: [[{ json: { a: 1 } }], [{ json: { a: 2 } }, { json: { a: 3 } }]] })
		]);

		expect(counts.get('c-true')).toBe(1);
		expect(counts.get('c-false')).toBe(2);
	});

	it('counts the error branch of a node that continues using its error output', () => {
		// The `error` port is not in the definition — the compiler adds it under
		// onError: continueErrorOutput — so the replay's count (and its handle)
		// must come from the resolved ports, or the failed items' edge vanishes.
		const call: Node = { id: 'call', name: 'Call', type: 'kilasflow.set', typeVersion: 1, position: { x: 0, y: 0 }, settings: { onError: 'continueErrorOutput' } };
		const branch: Connection[] = [
			{ id: 'c-ok', kind: 'main', source: { nodeId: 'call', port: 'main' }, target: { nodeId: 'yes', port: 'main' } },
			{ id: 'c-error', kind: 'main', source: { nodeId: 'call', port: 'error' }, target: { nodeId: 'no', port: 'main' } }
		];
		const counts = edgeItemCounts(branch, [call, ...nodes], definitions, [
			nodeRun({ nodeId: 'call', output: [[], [{ json: { error: 'refused' } }]] })
		]);

		expect(counts.get('c-ok')).toBe(0);
		expect(counts.get('c-error')).toBe(1);
	});
});

describe('formatDuration', () => {
	it('scales the unit to the magnitude', () => {
		expect(formatDuration(0)).toBe('0 ms');
		expect(formatDuration(820)).toBe('820 ms');
		expect(formatDuration(1500)).toBe('1.5 s');
		expect(formatDuration(63_000)).toBe('1 m 3 s');
	});

	it('has nothing to show for an unfinished run', () => {
		expect(formatDuration(null)).toBe('—');
	});
});

describe('executionDurationMs', () => {
	it('measures from start to finish', () => {
		expect(
			executionDurationMs({ startedAt: '2026-09-05T01:00:00.000Z', finishedAt: '2026-09-05T01:00:02.500Z' })
		).toBe(2500);
	});

	it('returns null while a run is still in flight', () => {
		expect(executionDurationMs({ startedAt: '2026-09-05T01:00:00.000Z' })).toBeNull();
	});
});

describe('binaryAttachments', () => {
	it('flattens every reference a run produced, keeping where it came from', () => {
		const attachments = binaryAttachments([
			[
				{ json: { caption: 'hi' }, binary: { data: { id: 'bin-1', fileName: 'a.png', mediaType: 'image/png', size: 2048 } } },
				{ json: { caption: 'no attachment' } }
			],
			[{ json: {}, binary: { report: { id: 'bin-2' }, receipt: { id: 'bin-3' } } }]
		]);

		expect(attachments.map((attachment) => [attachment.port, attachment.item, attachment.property, attachment.reference.id])).toEqual([
			[0, 0, 'data', 'bin-1'],
			[1, 0, 'report', 'bin-2'],
			[1, 0, 'receipt', 'bin-3']
		]);
	});

	it('ignores anything that is not a reference', () => {
		// A node run's output is server JSON, not a typed value, so the shape is
		// checked rather than trusted: a `binary` key holding a string is a bug
		// somewhere, not something to render as an attachment.
		expect(binaryAttachments(null)).toEqual([]);
		expect(binaryAttachments([null, 'nope'])).toEqual([]);
		expect(binaryAttachments([[{ binary: 'not an object' }]])).toEqual([]);
		expect(binaryAttachments([[{ binary: { data: { fileName: 'no id' } } }]])).toEqual([]);
	});
});

describe('formatBytes', () => {
	it('reads the way a download dialog does', () => {
		expect(formatBytes(0)).toBe('0 B');
		expect(formatBytes(999)).toBe('999 B');
		expect(formatBytes(1000)).toBe('1.0 kB');
		expect(formatBytes(2048)).toBe('2.0 kB');
		expect(formatBytes(15_000)).toBe('15 kB');
		expect(formatBytes(16_777_216)).toBe('17 MB');
	});

	it('says so when the size is missing rather than showing a zero', () => {
		expect(formatBytes(undefined)).toBe('unknown size');
		expect(formatBytes(-1)).toBe('unknown size');
		expect(formatBytes(Number.NaN)).toBe('unknown size');
	});
});

describe('formatTimestamp', () => {
	it('reads a real timestamp as a locale date and time', () => {
		expect(formatTimestamp('2026-09-05T01:02:03Z')).not.toBe('—');
	});

	it('says so when the timestamp is missing or unparsable, rather than showing a date', () => {
		expect(formatTimestamp(undefined)).toBe('—');
		expect(formatTimestamp('not a date')).toBe('—');
	});

	// "0001-01-01T00:00:00Z" is robfig/cron's zero time, which an impossible
	// cron used to have stored as lastRunAt/nextRunAt and rendered as "Jan 1,
	// 07:07:12" (BUG-g7ffj1). It is not a run that happened, so it reads the
	// same as no timestamp at all.
	it('treats the zero time as absent rather than a real date in year 1', () => {
		expect(formatTimestamp('0001-01-01T00:00:00Z')).toBe('—');
	});

	// The embed passes its session's locale, so an Indonesian host's dates
	// read in Indonesian whatever the browser's own language is.
	it('formats in the locale it is given', () => {
		const iso = new Date(new Date().getFullYear(), 7, 5, 1, 2, 3).toISOString();
		expect(formatTimestamp(iso, 'id')).toBe(new Date(iso).toLocaleString('id', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' }));
		expect(formatTimestamp(iso, 'id')).not.toBe(formatTimestamp(iso, 'en'));
	});

	it('names the year of a date that is not from this one', () => {
		const year = new Date().getFullYear();
		const day = (of: number) => formatTimestamp(new Date(of, 7, 5, 1, 2, 3).toISOString(), 'en');
		expect(day(year)).not.toContain(String(year));
		expect(day(year - 7)).toContain(String(year - 7));
		expect(day(year + 1)).toContain(String(year + 1));
	});
});

describe('formatDay', () => {
	it('writes the day itself, whatever the reader\'s time zone', () => {
		expect(formatDay('2001-05-12', 'en-US')).toBe('May 12, 2001');
		expect(formatDay('2001-05-12', 'id')).toBe('12 Mei 2001');
	});
});

describe('describeError', () => {
	it('says a sentence of ours in the reader\'s language', () => {
		setLocale('id');
		try {
			expect(describeError({ code: 'node.failed', message: 'node "Unik": no item has a field called telepon, so there is nothing to compare' })).toEqual({ node: 'Unik', sentence: 'Tidak ada item yang punya field telepon, jadi tidak ada yang bisa dibandingkan' });
		} finally {
			setLocale('en');
		}
	});

	// The texts internal/routing/refusal_test.go holds the server to.
	it.each([
		['node "Send": POST /v1/messages returned 409 (resource conversation, operation sendMessage): This is a trial: nothing is sent.', 'Send', 'This is a trial: nothing is sent.'],
		['node "Say \\"hi\\"": POST /v1/messages returned 409 (resource conversation, operation sendMessage): Closed', 'Say "hi"', 'Closed'],
		['node "Pay": POST /v1/messages/this chat/pay returned 409 (resource conversation, operation sendMessage): This is a trial: nothing is sent.', 'Pay', 'This is a trial: nothing is sent.']
	])('leads with what the service said: %s', (message, node, sentence) => {
		expect(describeError({ code: 'node.failed', message })).toEqual({ node, sentence });
	});

	it('reads the run\'s record as it reads the node\'s', () => {
		const refused = 'node "Send": POST /v1/messages returned 409 (resource conversation, operation sendMessage): This is a trial: nothing is sent.';
		expect(describeError({ code: 'execution.failed', message: `execute ${refused}` })).toEqual(describeError({ code: 'node.failed', message: refused }));
		expect(describeError({ message: 'execute node "Stop": No stock left' })).toEqual({ node: 'Stop', sentence: 'No stock left' });
		expect(describeError({ message: 'execute node "agent": node "AI Agent": timed out' })).toEqual({ node: 'AI Agent', sentence: 'timed out' });
	});

	it('gives the editor one line, and the status when nothing was recorded', () => {
		expect(runFailureLine({ status: 'failed', error: { message: 'execute node "Stop": No stock left' } })).toBe('Stop: No stock left');
		expect(runFailureLine({ status: 'cancelled', error: null })).toBe('Execution cancelled.');
	});

	it('keeps the status of a refusal the service did not explain', () => {
		const error = 'node "Send": POST /v1/messages returned 409 (resource conversation, operation sendMessage)';
		expect(describeError(error).sentence).toBe('POST /v1/messages returned 409 (resource conversation, operation sendMessage)');
	});

	it('leaves any other failure as it was written', () => {
		expect(describeError({ message: 'dial tcp: connection refused' })).toEqual({ sentence: 'dial tcp: connection refused' });
		expect(describeError({ message: 'node "Get": response is not JSON: EOF' })).toEqual({ node: 'Get', sentence: 'response is not JSON: EOF' });
		expect(describeError({ code: 'execution.timeout' })).toEqual({ sentence: 'execution.timeout' });
		for (const written of ['HTTP call to the shop returned 500: ask Budi', 'A request to the warehouse returned 404: check the address', 'GET the invoice, it returned 404: ask Budi']) {
			expect(describeError({ message: `node "Stop": ${written}` })).toEqual({ node: 'Stop', sentence: written });
		}
		expect(describeError(null).sentence).not.toBe('');
	});
});

describe('triggerLabel', () => {
	afterEach(() => setLocale('en'));

	it('names every recorded trigger in the reader language', () => {
		expect(triggerLabel('hostEvent')).toBe('Host event');
		expect(triggerLabel('subworkflow')).toBe('Sub-workflow');
		expect(triggerLabel('queue')).toBe('Message queue');
		setLocale('id');
		expect(triggerLabel('schedule')).toBe('Jadwal');
		expect(triggerLabel('queue')).toBe('Antrean pesan');
	});

	it('falls back to the capitalised token for a trigger this build does not know', () => {
		expect(triggerLabel('carrierPigeon')).toBe('CarrierPigeon');
	});
});

// A timer wait used to read "Waiting for approval" with an approval page,
// because the API linked one for every wait.
describe('waitingNotice', () => {
	it('shows the question first, with the page that answers it', () => {
		expect(waitingNotice({ waitingQuestion: 'Refund 40?', resumeUrl: '/form-waiting/tok', resumeAt: '2026-09-23T10:05:00Z' })).toEqual({
			kind: 'question',
			question: 'Refund 40?',
			url: '/form-waiting/tok'
		});
		// An embed session is told the question and not the link that answers it.
		expect(waitingNotice({ waitingQuestion: 'Refund 40?' })).toEqual({ kind: 'question', question: 'Refund 40?', url: undefined });
	});

	it('offers the approval page only to a run waiting on an approval', () => {
		expect(waitingNotice({ approvalUrl: '/approve/tok', resumeUrl: '/resume/tok' })).toEqual({ kind: 'approval', approvalUrl: '/approve/tok' });
		expect(waitingNotice({ approvalUrl: '/approve/tok', resumeAt: '2026-09-23T10:05:00Z' })).toEqual({ kind: 'approval', approvalUrl: '/approve/tok', resumeAt: '2026-09-23T10:05:00Z' });
	});

	it('says when a timer wait resumes, with no approval to record', () => {
		expect(waitingNotice({ resumeUrl: '/resume/tok', resumeAt: '2026-09-23T10:05:00Z' })).toEqual({ kind: 'timer', resumeAt: '2026-09-23T10:05:00Z' });
	});

	it("gives a run that waits for a form the form's address, with or without a limit", () => {
		expect(waitingNotice({ resumeUrl: 'https://flows.example/form-waiting/tok' })).toEqual({ kind: 'form', url: 'https://flows.example/form-waiting/tok' });
		expect(waitingNotice({ resumeUrl: '/form-waiting/tok', resumeAt: '2026-09-23T10:05:00Z' })).toEqual({ kind: 'form', url: '/form-waiting/tok', resumeAt: '2026-09-23T10:05:00Z' });
		// Only the page itself: a base path that happens to say so is none.
		expect(waitingNotice({ resumeUrl: 'https://form-waiting/resume/tok' }).kind).toBe('call');
	});

	it('shows what the chat was asked, which has no link', () => {
		expect(waitingNotice({ waitingChatMessage: 'Which size?' })).toEqual({ kind: 'chat', question: 'Which size?' });
		expect(waitingNotice({ waitingChatMessage: '', resumeAt: '2026-09-23T10:05:00Z' })).toEqual({ kind: 'chat', question: '', resumeAt: '2026-09-23T10:05:00Z' });
	});

	it('falls back to a wait that resumes on a call when there is neither', () => {
		expect(waitingNotice({ resumeUrl: '/resume/tok' })).toEqual({ kind: 'call', url: '/resume/tok' });
		expect(waitingNotice({ resumeUrl: '/resume/tok', resumeMethod: 'GET' })).toEqual({ kind: 'call', url: '/resume/tok', method: 'GET' });
		expect(waitingNotice({})).toEqual({ kind: 'call' });
	});
});

describe('printsToConsole', () => {
	it('offers the Console tab for the nodes that print, and no other', () => {
		expect(printsToConsole('kilasflow.jsCode')).toBe(true);
		expect(printsToConsole('kilasflow.pyCode')).toBe(true);
		expect(printsToConsole('kilasflow.codingAgent')).toBe(true);
		expect(printsToConsole('kilasflow.set')).toBe(false);
		expect(printsToConsole(undefined)).toBe(false);
	});
});

describe('parseConsole', () => {
	it('reads lines and the truncation flag off the server-typed unknown value', () => {
		const parsed = parseConsole({
			lines: [
				{ level: 'log', text: 'hello', at: '2026-09-05T01:00:00Z' },
				{ level: 'error', text: 'boom' }
			],
			truncated: true
		});

		expect(parsed).toEqual({
			lines: [
				{ level: 'log', text: 'hello', at: '2026-09-05T01:00:00Z' },
				{ level: 'error', text: 'boom', at: undefined }
			],
			truncated: true
		});
	});

	it('defaults a missing level to log and drops a line with no text', () => {
		const parsed = parseConsole({ lines: [{ text: 'no level' }, { level: 'warn' }, 'not an object'] });

		expect(parsed?.lines).toEqual([{ level: 'log', text: 'no level', at: undefined }]);
	});

	it('reports nothing for a node that never printed, rather than an empty object', () => {
		expect(parseConsole(undefined)).toBeNull();
		expect(parseConsole(null)).toBeNull();
		expect(parseConsole({ lines: [] })).toBeNull();
	});

	it('keeps a bare truncation flag even with no lines to show', () => {
		expect(parseConsole({ lines: [], truncated: true })).toEqual({ lines: [], truncated: true });
	});
});

describe('consoleTone', () => {
	it('makes error and warn stand out and debug recede', () => {
		expect(consoleTone('error')).toBe('text-destructive');
		expect(consoleTone('warn')).toBe('text-warning');
		expect(consoleTone('debug')).toBe('text-muted-foreground');
	});

	it('leaves log and info in the default tone', () => {
		expect(consoleTone('log')).toBe('');
		expect(consoleTone('info')).toBe('');
	});
});

describe('statusLabel', () => {
	it('names the statuses a run reports, and capitalises a token no catalog carries', () => {
		expect(statusLabel('queued')).toBe('Queued');
		expect(statusLabel('succeeded')).toBe('Succeeded');
		expect(statusLabel('cancelling')).toBe('Cancelling');
		// The client-only status of a node the execution never reached.
		expect(statusLabel('skipped')).toBe('Not reached');
		// A trigger token is not a status: no catalog carries one, in either
		// locale, so it keeps the capitalised token.
		expect(statusLabel('subworkflow')).toBe('Subworkflow');
	});
});

describe('the status→token map (FEAT-r8ph93)', () => {
	it('puts every run, workflow and revision state on a semantic register', () => {
		expect(statusToken('succeeded')).toBe('success');
		expect(statusToken('published')).toBe('success');
		expect(statusToken('active')).toBe('success');
		expect(statusToken('failed')).toBe('danger');
		expect(statusToken('running')).toBe('info');
		expect(statusToken('queued')).toBe('info');
		expect(statusToken('waiting')).toBe('info');
		expect(statusToken('cancelled')).toBe('warning');
		expect(statusToken('cancelling')).toBe('warning');
		expect(statusToken('unpublished')).toBe('warning');
		// Neutral, never the accent: a marker, not a state of health.
		expect(statusToken('skipped')).toBe('neutral');
		expect(statusToken('pinned')).toBe('neutral');
		expect(statusToken('draft')).toBe('neutral');
		expect(statusToken('paused')).toBe('neutral');
		expect(statusToken('manual')).toBe('neutral');
	});

	it('paints badges on the subtle tints and never on the accent or the raw palette', () => {
		for (const status of [
			'succeeded', 'failed', 'running', 'queued', 'waiting', 'cancelled', 'cancelling', 'skipped', 'pinned'
		]) {
			const tone = statusTone(status);
			expect(tone, status).not.toMatch(/primary|accent/);
			expect(tone, status).not.toMatch(/(?:red|green|emerald|violet|amber|neutral|blue|sky)-\d/);
		}
		expect(statusTone('succeeded')).toContain('bg-(--kf-success-subtle)');
		expect(statusTone('failed')).toContain('bg-(--kf-danger-subtle)');
		expect(statusTone('running')).toContain('bg-(--kf-info-subtle)');
		expect(statusTone('waiting')).toContain('bg-(--kf-info-subtle)');
		expect(statusTone('cancelled')).toContain('bg-(--kf-warning-subtle)');
		expect(statusTone('skipped')).toBe('bg-muted text-muted-foreground border-border');
	});

	it('pairs a status with a glyph so colour is never the only carrier', () => {
		for (const status of [
			'succeeded', 'failed', 'running', 'queued', 'waiting', 'cancelled', 'cancelling', 'skipped', 'pinned', 'draft'
		]) {
			expect(statusIcon(status), status).not.toBeNull();
		}
		// A status the map does not know gets a dot, not a wrong glyph.
		expect(statusIcon('manual')).toBeNull();
	});
});

describe('the Indonesian catalog', () => {
	// The locale is process-wide module state, and every other case in this file
	// reads the base locale, so each one here puts it back.
	afterEach(() => setLocale('en'));

	it('labels a status in Indonesian and leaves a token the catalog does not carry alone', () => {
		setLocale('id');

		expect(statusLabel('succeeded')).toBe('Berhasil');
		expect(statusLabel('failed')).toBe('Gagal');
		// The client-only status a node that never ran carries.
		expect(statusLabel('skipped')).toBe('Tidak tercapai');
		// A server trigger token is not a status: no catalog carries it in either
		// locale, so it keeps the capitalised token.
		expect(statusLabel('manual')).toBe('Manual');
	});

	it('renders durations, sizes and the empty placeholder from the Indonesian catalog', () => {
		setLocale('id');

		expect(formatDuration(1500)).toBe('1.5 detik');
		expect(formatDuration(63_000)).toBe('1 menit 3 detik');
		expect(formatDuration(null)).toBe('—');
		expect(formatBytes(undefined)).toBe('ukuran tidak diketahui');
		expect(formatTimestamp(undefined)).toBe('—');
	});
});

// FEAT-4bvcrb: the run-state language both canvases draw from.
describe('the run-state language (FEAT-4bvcrb)', () => {
	const set: Definition = {
		type: 'kilasflow.set',
		version: 1,
		displayName: 'Set',
		category: 'Core',
		group: ['transform'],
		source: 'builtin',
		description: '',
		inputs: [{ name: 'main', kind: 'main' }],
		outputs: [{ name: 'main', kind: 'main' }],
		parameters: [],
		sharedSettings: []
	};
	const node = (id: string, settings?: Node['settings']): Node => ({ id, name: id, type: 'kilasflow.set', typeVersion: 1, position: { x: 0, y: 0 }, settings });
	const items = (count: number, json: Record<string, unknown> = {}) => Array.from({ length: count }, () => ({ json }));

	it('folds every status onto one of the states, and a run that never happened onto none', () => {
		expect(runState({ status: 'running' })).toBe('running');
		expect(runState({ status: 'succeeded' })).toBe('success');
		expect(runState({ status: 'succeeded', issue: 'tolerated' })).toBe('warning');
		expect(runState({ status: 'cancelled' })).toBe('warning');
		expect(runState({ status: 'failed' })).toBe('error');
		expect(runState({ status: 'waiting' })).toBe('waiting');
		expect(runState({ status: 'skipped' })).toBe('skipped');
		// A pinned node never ran: the pin badge is its whole cue.
		expect(runState({ status: 'pinned' })).toBeNull();
		// Fed from the last run by a partial one: it has data, and the caption says whose.
		expect(runState({ status: 'reused' })).toBe('success');
		expect(runCaption({ status: 'reused', items: 2 })).toBe('from the last run');
		expect(statusLabel('reused')).toBe('Reused');
		expect(statusToken('reused')).toBe('neutral');
		expect(runState(null)).toBeNull();
	});

	it('gives every state that has a badge a glyph of its own', () => {
		const glyphs = (['running', 'success', 'warning', 'error', 'waiting'] as const).map((state) => runStateIcon(state));
		expect(new Set(glyphs).size).toBe(5);
		expect(glyphs).not.toContain(null);
		expect(runStateIcon('skipped')).toBeNull();
		expect(runStateIcon(null)).toBeNull();
	});

	it('counts a node’s items over its ports and its runs, and how often it ran', () => {
		const views = nodeRunViews([node('loop-body')], [set], [
			nodeRun({ nodeId: 'loop-body', sequence: 2, runIndex: 0, output: [items(2)] }),
			nodeRun({ nodeId: 'loop-body', sequence: 4, runIndex: 1, output: [items(3)] }),
			// A retry replaces its attempt, and a pruned tail row counts nothing.
			nodeRun({ nodeId: 'loop-body', sequence: 4, runIndex: 1, attempt: 2, output: [items(1)] }),
			nodeRun({ nodeId: 'loop-body', sequence: 6, status: 'skipped' })
		]);
		expect(views.get('loop-body')).toEqual({ status: 'succeeded', items: 3, runs: 2 });
	});

	it('counts the tries of a node that retries on failure as one run', () => {
		// Each try has a row and a sequence of its own.
		const views = nodeRunViews([node('call')], [set], [
			nodeRun({ nodeId: 'call', sequence: 1, attempt: 1, status: 'failed' }),
			nodeRun({ nodeId: 'call', sequence: 2, attempt: 2, status: 'failed' }),
			nodeRun({ nodeId: 'call', sequence: 3, attempt: 3, output: [items(2)] })
		]);
		expect(views.get('call')).toEqual({ status: 'succeeded', items: 2, runs: 1 });
	});

	it('marks a node that only succeeded by continuing past a failure', () => {
		const views = nodeRunViews(
			[node('regular', { onError: 'continueRegularOutput' }), node('branch', { onError: 'continueErrorOutput' }), node('legacy', { continueOnFail: true }), node('strict')],
			[set],
			[
				nodeRun({ nodeId: 'regular', sequence: 1, output: [items(2, { error: { message: 'boom' } })] }),
				nodeRun({ nodeId: 'branch', sequence: 2, output: [items(1), items(1, { error: { message: 'boom' } })] }),
				nodeRun({ nodeId: 'legacy', sequence: 3, output: [items(1, { error: 'boom' })] }),
				// A field named `error` on a node that stops on failure is data.
				nodeRun({ nodeId: 'strict', sequence: 4, output: [items(1, { error: 'just a field' })] })
			]
		);
		expect(views.get('regular')?.issue).toBe('tolerated');
		expect(views.get('branch')?.issue).toBe('tolerated');
		expect(views.get('legacy')?.issue).toBe('tolerated');
		expect(views.get('strict')?.issue).toBeUndefined();
		expect(runState(views.get('regular'))).toBe('warning');
	});

	it('marks a node that put out nothing, but not one that failed or recorded no output', () => {
		const views = nodeRunViews([node('empty'), node('failed'), node('unrecorded')], [set], [
			nodeRun({ nodeId: 'empty', sequence: 1, output: [[]] }),
			nodeRun({ nodeId: 'failed', sequence: 2, status: 'failed', output: [[]] }),
			nodeRun({ nodeId: 'unrecorded', sequence: 3 })
		]);
		expect(views.get('empty')).toEqual({ status: 'succeeded', items: 0, runs: 1, issue: 'empty' });
		expect(views.get('failed')?.issue).toBeUndefined();
		expect(views.get('unrecorded')).toEqual({ status: 'succeeded', runs: 1 });
	});

	// FEAT-p1k6ve: a count a user can trust, and a warning only where zero is wrong.
	const loop: Definition = {
		...set,
		type: 'kilasflow.loop',
		displayName: 'Loop Over Items',
		loopEntry: true,
		outputs: [
			{ name: 'done', kind: 'main' },
			{ name: 'loop', kind: 'main' }
		]
	};
	const filter: Definition = { ...set, type: 'kilasflow.filter', displayName: 'Filter' };
	const typed = (id: string, type: string): Node => ({ ...node(id), type });

	it('counts a loop over 5 items as 5, not once per port', () => {
		const iterations = [1, 2, 3, 4, 5].map((index) =>
			nodeRun({ nodeId: 'loop', sequence: index * 2, runIndex: index - 1, input: { main: items(index === 1 ? 5 : 1) }, output: [[], items(1)] })
		);
		const finish = nodeRun({ nodeId: 'loop', sequence: 12, runIndex: 5, input: { main: items(1) }, output: [items(5), []] });
		expect(nodeRunViews([typed('loop', 'kilasflow.loop')], [loop], [...iterations, finish]).get('loop')).toEqual({ status: 'succeeded', items: 5, runs: 6 });
		// Mid-run the loop has handed out three batches and finished nothing.
		expect(nodeRunViews([typed('loop', 'kilasflow.loop')], [loop], iterations.slice(0, 3)).get('loop')?.items).toBe(3);
		// A loop over nothing finishes at once with nothing, and that is no warning.
		const none = nodeRunViews([typed('loop', 'kilasflow.loop')], [loop], [nodeRun({ nodeId: 'loop', sequence: 1, input: { main: [] }, output: [[], []] })]);
		expect(none.get('loop')).toEqual({ status: 'succeeded', items: 0, runs: 1 });
	});

	it('does not warn about no output where zero items is a normal answer', () => {
		const views = nodeRunViews(
			[typed('filter', 'kilasflow.filter'), typed('dedupe', 'kilasflow.removeDuplicates'), node('starved'), node('unknown'), node('lost')],
			[set, filter],
			[
				// A Filter whose conditions matched nothing, and a dedupe that saw every item before.
				nodeRun({ nodeId: 'filter', sequence: 1, input: { main: items(4) }, output: [[]] }),
				nodeRun({ nodeId: 'dedupe', sequence: 2, input: { main: items(2) }, output: [[]] }),
				// Nothing in, nothing out.
				nodeRun({ nodeId: 'starved', sequence: 3, input: { main: [] }, output: [[]] }),
				// No recorded input: the run cannot say, so the warning stays.
				nodeRun({ nodeId: 'unknown', sequence: 4, output: [[]] }),
				// Items in and none out on a node that transforms them is the case the warning is for.
				nodeRun({ nodeId: 'lost', sequence: 5, input: { main: items(3) }, output: [[]] })
			]
		);
		expect(views.get('filter')).toEqual({ status: 'succeeded', items: 0, runs: 1 });
		expect(views.get('dedupe')?.issue).toBeUndefined();
		expect(views.get('starved')?.issue).toBeUndefined();
		expect(views.get('unknown')?.issue).toBe('empty');
		expect(views.get('lost')?.issue).toBe('empty');
		expect(runState(views.get('lost'))).toBe('warning');
	});

	it('steps through the runs a badge counts, without the pruned bookkeeping row', () => {
		const group = [
			nodeRun({ nodeId: 'body', sequence: 2, runIndex: 0, output: [items(1)] }),
			nodeRun({ nodeId: 'body', sequence: 4, runIndex: 1, output: [items(1)] }),
			nodeRun({ nodeId: 'body', sequence: 6, runIndex: 2, output: [items(1)] }),
			nodeRun({ nodeId: 'body', sequence: 8, runIndex: 3, status: 'skipped' })
		];
		expect(selectableNodeRuns(group)).toHaveLength(3);
		expect(nodeRunViews([node('body')], [set], group).get('body')?.runs).toBe(3);
		// A node that was never reached keeps its row, so the inspector can say so.
		const unreached = [nodeRun({ nodeId: 'later', status: 'skipped' })];
		expect(selectableNodeRuns(unreached)).toEqual(unreached);
	});

	it('says the state in words, with the count, the runs and the resume time', () => {
		expect(runStateLabel({ status: 'succeeded', items: 3, runs: 2 })).toBe('Succeeded, 3 items, 2 runs');
		expect(runStateLabel({ status: 'succeeded', items: 1, runs: 1 })).toBe('Succeeded, 1 item');
		expect(runStateLabel({ status: 'succeeded', items: 0, issue: 'empty' })).toBe('Succeeded, no output data');
		expect(runStateLabel({ status: 'succeeded', items: 2, issue: 'tolerated' })).toBe('Succeeded, continued past an error, 2 items');
		expect(runStateLabel({ status: 'failed' })).toBe('Failed');
		expect(runStateLabel({ status: 'waiting', resumeAt: '2026-09-05T01:00:00Z' })).toMatch(/^Waiting, Resumes at /);
	});

	it('captions a loop body with its run count and a timer wait with when it resumes', () => {
		expect(runCaption({ status: 'succeeded', runs: 3 })).toBe('3 runs');
		expect(runCaption({ status: 'succeeded', runs: 1 })).toBeNull();
		// Why a success reads as a warning is said under the node, not only
		// in the badge's tooltip.
		expect(runCaption({ status: 'succeeded', items: 0, runs: 1, issue: 'empty' })).toBe('no output data');
		expect(runCaption({ status: 'succeeded', items: 2, runs: 3, issue: 'tolerated' })).toBe('continued past an error, 3 runs');
		expect(runCaption({ status: 'waiting', resumeAt: '2026-09-05T01:00:00Z' })).toMatch(/^Resumes at /);
		// An approval or webhook wait has no time to name.
		expect(runCaption({ status: 'waiting' })).toBeNull();
		expect(runCaption(null)).toBeNull();
	});
});

describe('runWarnings', () => {
	const nodes = [
		{ id: 'save', type: 'kilasflow.datastore' },
		{ id: 'code', type: 'kilasflow.jsCode' }
	];
	const printed = (...lines: [string, string][]) => ({ lines: lines.map(([level, text]) => ({ level, text })) });

	it('lists what the server warned about, once a step', () => {
		expect(
			runWarnings(
				[
					{ nodeId: 'save', console: printed(['warn', 'Not saved: a']) },
					{ nodeId: 'save', console: printed(['warn', 'Not saved: a'], ['warn', 'Not saved: b'], ['log', 'plain']) }
				],
				nodes
			)
		).toEqual([
			{ nodeID: 'save', text: 'Not saved: a' },
			{ nodeID: 'save', text: 'Not saved: b' }
		]);
	});

	it('stops at twenty', () => {
		const lines = Array.from({ length: 5000 }, (_, index): [string, string] => ['warn', `Not saved: field${index}`]);
		expect(runWarnings([{ nodeId: 'save', console: printed(...lines) }], nodes)).toHaveLength(20);
	});

	it('leaves what a Code node printed to its Console tab', () => {
		expect(runWarnings([{ nodeId: 'code', console: printed(['warn', 'mine']) }], nodes)).toEqual([]);
		expect(runWarnings(null, null)).toEqual([]);
	});
});

describe('runStepCount', () => {
	const port = [{ name: 'main' }];
	const definitions = [
		{ type: 'step', inputs: port, outputs: port },
		{ type: 'note', inputs: [], outputs: null }
	];
	const nodes = [{ id: 'a', type: 'step' }, { id: 'b', type: 'step' }, { id: 'c', type: 'step' }, { id: 'off', type: 'step', disabled: true }, { id: 'n', type: 'note' }];
	const run = (nodeId: string, status = 'succeeded') => ({ nodeId, status });

	it('counts the steps a run went through, not the notes or the ones switched off', () => {
		expect(runStepCount([run('a'), run('a'), run('b'), run('c', 'skipped')], nodes, definitions)).toEqual({ ran: 2, total: 3 });
	});

	it('has nothing to add when every step ran, or when none is known to have', () => {
		expect(runStepCount([run('a'), run('b'), run('c')], nodes, definitions)).toBeNull();
		expect(runStepCount([], nodes, definitions)).toBeNull();
	});
});
