import { describe, expect, it } from 'vitest';
import { createSSEParser, fetchEventSource, type SSEMessage } from './sse';

function parse(chunks: string[]): SSEMessage[] {
	const out: SSEMessage[] = [];
	const parser = createSSEParser((message) => out.push(message));
	for (const chunk of chunks) parser.push(chunk);
	return out;
}

describe('createSSEParser', () => {
	it('dispatches named events with data and id on a blank line', () => {
		expect(parse(['id: 3\nevent: node.started\ndata: {"a":1}\n\n'])).toEqual([{ event: 'node.started', data: '{"a":1}', lastEventId: '3' }]);
	});

	it('joins repeated data lines and defaults the event name to message', () => {
		expect(parse(['data: one\ndata: two\n\n'])).toEqual([{ event: 'message', data: 'one\ntwo', lastEventId: '' }]);
	});

	it('handles chunks split mid-line and CRLF split across chunks', () => {
		expect(parse(['event: x\r', '\ndata: hel', 'lo\r\n\r', '\n'])).toEqual([{ event: 'x', data: 'hello', lastEventId: '' }]);
	});

	it('ignores comments, unknown fields and events without data', () => {
		expect(parse([': keepalive\n\nretry: 10\nevent: y\n\nevent: z\ndata:\n\n'])).toEqual([{ event: 'z', data: '', lastEventId: '' }]);
	});

	it('keeps the last id across events and treats bare CR as a line end', () => {
		expect(parse(['id: 7\rdata: a\r\rdata: b\r\r'])).toEqual([
			{ event: 'message', data: 'a', lastEventId: '7' },
			{ event: 'message', data: 'b', lastEventId: '7' }
		]);
	});
});

describe('fetchEventSource', () => {
	it('sends the given headers and delivers events to listeners', async () => {
		let seen: Headers | undefined;
		const body = new ReadableStream<Uint8Array>({
			start(controller) {
				const enc = new TextEncoder();
				controller.enqueue(enc.encode('event: execution.finished\ndata: {"type":"exec'));
				controller.enqueue(enc.encode('ution.finished"}\n\n'));
				controller.close();
			}
		});
		const fake = (async (_url: string, init?: RequestInit) => {
			seen = new Headers(init?.headers);
			return new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } });
		}) as typeof fetch;
		const headers = new Headers({ 'X-KilasFlow-Embed': 'tok' });
		const source = fetchEventSource('/api/v1/executions/e1/events', headers, fake);
		const got = await new Promise<string>((resolve) => source.addEventListener('execution.finished', (event) => resolve(event.data)));
		expect(got).toBe('{"type":"execution.finished"}');
		expect(seen?.get('X-KilasFlow-Embed')).toBe('tok');
		expect(seen?.get('Accept')).toBe('text/event-stream');
		source.close();
	});

	it('aborts the request on close', async () => {
		let signal: AbortSignal | undefined;
		const fake = (async (_url: string, init?: RequestInit) => {
			signal = init?.signal ?? undefined;
			return new Promise<Response>(() => {});
		}) as typeof fetch;
		const source = fetchEventSource('/x', new Headers(), fake);
		await Promise.resolve();
		source.close();
		expect(signal?.aborted).toBe(true);
	});
});
