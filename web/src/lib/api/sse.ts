/**
 * A minimal Server-Sent Events reader over `fetch`.
 *
 * `EventSource` cannot send request headers, and the embedded editor has no
 * session cookie: its identity rides in `X-KilasFlow-Embed` headers. So the
 * embed reads the same `text/event-stream` endpoint through `fetch`, which
 * can carry them, and this module turns the byte stream back into named
 * events with the shape `EventSource` listeners expect.
 *
 * It implements the parts of the SSE format the KilasFlow server emits:
 * `event:`, `data:` (joined with newlines when repeated), `id:`, comments and
 * blank-line dispatch, with LF, CRLF or CR line endings. It does not
 * reconnect: callers poll the durable trace as the source of truth, so a
 * dropped stream only means progress shows a poll later.
 */

export type SSEMessage = { event: string; data: string; lastEventId: string };

/** Incremental SSE parser. Feed it decoded text in any chunking. */
export function createSSEParser(dispatch: (message: SSEMessage) => void) {
	let buffer = '';
	let event = '';
	let data: string[] = [];
	let lastEventId = '';
	let pendingCR = false;

	function line(raw: string) {
		if (raw === '') {
			if (data.length > 0) {
				dispatch({ event: event || 'message', data: data.join('\n'), lastEventId });
			}
			event = '';
			data = [];
			return;
		}
		if (raw.startsWith(':')) return;
		const colon = raw.indexOf(':');
		const field = colon === -1 ? raw : raw.slice(0, colon);
		let value = colon === -1 ? '' : raw.slice(colon + 1);
		if (value.startsWith(' ')) value = value.slice(1);
		switch (field) {
			case 'event':
				event = value;
				break;
			case 'data':
				data.push(value);
				break;
			case 'id':
				if (!value.includes('\0')) lastEventId = value;
				break;
		}
	}

	return {
		push(chunk: string) {
			buffer += chunk;
			let start = 0;
			for (let i = 0; i < buffer.length; i++) {
				const ch = buffer[i];
				if (ch === '\n' && pendingCR) {
					// Second half of a CRLF split across chunks or lines.
					pendingCR = false;
					start = i + 1;
					continue;
				}
				pendingCR = false;
				if (ch === '\n' || ch === '\r') {
					line(buffer.slice(start, i));
					if (ch === '\r') pendingCR = true;
					start = i + 1;
				}
			}
			buffer = buffer.slice(start);
		}
	};
}

type Listener = (event: MessageEvent<string>) => void;

/**
 * Opens `url` as an event stream through `fetch` with the given headers and
 * returns an object with `EventSource`'s listener and close surface.
 */
export function fetchEventSource(
	url: string,
	headers: Headers,
	fetchImpl: typeof fetch = fetch
): { addEventListener(name: string, listener: Listener): void; close(): void } {
	const listeners = new Map<string, Set<Listener>>();
	const controller = new AbortController();
	const parser = createSSEParser(({ event, data, lastEventId }) => {
		const set = listeners.get(event);
		if (!set) return;
		const message = new MessageEvent<string>(event, { data, lastEventId });
		for (const listener of set) listener(message);
	});

	headers.set('Accept', 'text/event-stream');
	void (async () => {
		try {
			const response = await fetchImpl(url, {
				headers,
				signal: controller.signal,
				cache: 'no-store'
			});
			if (!response.ok || !response.body) return;
			const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
			for (;;) {
				const { value, done } = await reader.read();
				if (done) break;
				parser.push(value);
			}
			parser.push('\n');
		} catch {
			// Aborted or dropped: the caller's polling carries on regardless.
		}
	})();

	return {
		addEventListener(name, listener) {
			let set = listeners.get(name);
			if (!set) listeners.set(name, (set = new Set()));
			set.add(listener);
		},
		close() {
			controller.abort();
		}
	};
}
