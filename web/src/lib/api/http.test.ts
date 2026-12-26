import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { ApiError, apiDownload, apiFetch, errorStatus, fieldErrors, holdPage, message, ServerUnreachableError, onEmbedUnauthorized, setEmbedToken, setSignedOutListener } from './http';

const fetchMock = vi.fn<typeof fetch>();

vi.stubGlobal('fetch', fetchMock);

afterEach(() => {
	fetchMock.mockReset();
});

describe('apiFetch', () => {
	it('sends a relative JSON request and returns the response envelope Orval expects', async () => {
		fetchMock.mockResolvedValue(
			new Response(JSON.stringify({ status: 'ok' }), {
				status: 200,
				headers: { 'Content-Type': 'application/json' }
			})
		);

		const result = await apiFetch<{ data: { status: string }; status: number; headers: Headers }>(
			'/api/v1/health',
			{ method: 'GET' }
		);

		expect(result).toMatchObject({ data: { status: 'ok' }, status: 200 });
		expect(result.headers).toBeInstanceOf(Headers);

		expect(fetchMock).toHaveBeenCalledWith(
			'/api/v1/health',
			expect.objectContaining({ method: 'GET' })
		);
		expect(new Headers(fetchMock.mock.calls[0]?.[1]?.headers).get('accept')).toBe('application/json');
	});

	it('serializes object bodies as JSON without overwriting caller headers', async () => {
		fetchMock.mockResolvedValue(new Response(null, { status: 204 }));

		await expect(
			apiFetch<void>('/api/v1/workflows/workflow_1', {
				method: 'PUT',
				body: { name: 'Draft' },
				headers: { 'X-Request-ID': 'request_1' }
			})
		).resolves.toMatchObject({ data: undefined, status: 204 });

		const init = fetchMock.mock.calls[0]?.[1];
		expect(init?.body).toBe('{"name":"Draft"}');
		expect(new Headers(init?.headers).get('content-type')).toBe('application/json');
		expect(new Headers(init?.headers).get('x-request-id')).toBe('request_1');
	});

	it('keeps RFC 9457 problem details on non-success responses', async () => {
		fetchMock.mockResolvedValue(
			new Response(JSON.stringify({ title: 'Validation failed', status: 422, detail: 'name is required' }), {
				status: 422,
				headers: { 'Content-Type': 'application/problem+json' }
			})
		);

		await expect(apiFetch('/api/v1/workflows', { method: 'POST', body: {} })).rejects.toMatchObject({
			name: 'ApiError',
			status: 422,
			message: 'name is required',
			problem: { title: 'Validation failed', status: 422 }
		} satisfies Partial<ApiError>);
	});

	it('passes abort signals through and preserves the cancellation error', async () => {
		const controller = new AbortController();
		const cancellation = new DOMException('The request was cancelled', 'AbortError');
		fetchMock.mockImplementation((_url, init) => {
			expect(init?.signal).toBe(controller.signal);
			return Promise.reject(cancellation);
		});

		await expect(apiFetch('/api/v1/health', { signal: controller.signal })).rejects.toBe(cancellation);
	});

	it('rejects absolute and backslash-prefixed URLs before making a browser request', async () => {
		await expect(apiFetch('https://other.example/api/v1/workflows')).rejects.toThrow(
			'KilasFlow API URLs must be same-origin paths'
		);
		await expect(apiFetch('/\\\\other.example/api/v1/workflows')).rejects.toThrow(
			'KilasFlow API URLs must be same-origin paths'
		);
		expect(fetchMock).not.toHaveBeenCalled();
	});

	it('tells the embed listener about a 401 on the frame\'s own identity, once per refusal', async () => {
		// An embedded frame has no sign-in route to land on: its token is the
		// whole identity, and only its host can mint a replacement. The
		// listener is the frame's route to the `kilasflow:unauthorized` event.
		setEmbedToken('tok-401', 'https://host.example');
		const refused = new Response(JSON.stringify({ title: 'Unauthorized', status: 401 }), {
			status: 401,
			headers: { 'Content-Type': 'application/problem+json' }
		});
		fetchMock.mockResolvedValueOnce(refused).mockResolvedValueOnce(refused);

		const unauthorized = vi.fn();
		const forget = onEmbedUnauthorized(unauthorized);
		try {
			await expect(apiFetch('/api/v1/workflows/wf-1')).rejects.toMatchObject({ status: 401 });
			await expect(apiDownload('/api/v1/datastores/ds-1/rows/export')).rejects.toMatchObject({ status: 401 });
			expect(unauthorized).toHaveBeenCalledTimes(2);
		} finally {
			forget();
			setEmbedToken(null);
		}
	});

	it('tells the surface below again once the one opened over it is closed', async () => {
		setEmbedToken('tok-401', 'https://host.example');
		fetchMock.mockImplementation(async () => new Response('{}', { status: 401 }));
		const list = vi.fn();
		const trace = vi.fn();
		const forgetList = onEmbedUnauthorized(list);
		const forgetTrace = onEmbedUnauthorized(trace);
		try {
			await expect(apiFetch('/api/v1/executions/ex-1')).rejects.toMatchObject({ status: 401 });
			expect([list.mock.calls.length, trace.mock.calls.length]).toEqual([0, 1]);
			forgetTrace();
			await expect(apiFetch('/api/v1/executions')).rejects.toMatchObject({ status: 401 });
			expect([list.mock.calls.length, trace.mock.calls.length]).toEqual([1, 1]);
		} finally {
			forgetList();
			setEmbedToken(null);
			fetchMock.mockReset();
		}
	});

	it('stays silent on a 401 the dashboard, not an embed, received', async () => {
		fetchMock.mockResolvedValueOnce(
			new Response(JSON.stringify({ title: 'Unauthorized', status: 401 }), {
				status: 401,
				headers: { 'Content-Type': 'application/problem+json' }
			})
		);

		const unauthorized = vi.fn();
		const forget = onEmbedUnauthorized(unauthorized);
		try {
			await expect(apiFetch('/api/v1/workflows/wf-1')).rejects.toMatchObject({ status: 401 });
			expect(unauthorized).not.toHaveBeenCalled();
		} finally {
			forget();
		}
	});
});

describe('a session that ended', () => {
	const assign = vi.fn();
	const listener = vi.fn();
	beforeEach(() => {
		vi.stubGlobal('window', { location: { pathname: '/app/workflows/wf-1', search: '', assign } });
		fetchMock.mockImplementation(async () => new Response('{}', { status: 401 }));
		setSignedOutListener(listener);
	});
	afterEach(() => {
		setSignedOutListener(null);
		vi.stubGlobal('window', undefined);
		assign.mockReset();
		listener.mockReset();
	});
	const refused = (url: string, options = {}) => expect(apiFetch(url, options)).rejects.toMatchObject({ status: 401 });

	it('sends a page with nothing to lose to the sign-in page', async () => {
		await refused('/api/v1/workflows');
		expect(assign).toHaveBeenCalledWith('/login?next=%2Fapp%2Fworkflows%2Fwf-1');
		expect(listener).not.toHaveBeenCalled();
	});

	it('keeps a page whose save was refused, or that holds unsaved edits', async () => {
		await refused('/api/v1/workflows/wf-1', { method: 'PUT', body: {} });
		const letGo = holdPage();
		await refused('/api/v1/workflows/wf-1');
		expect(listener).toHaveBeenCalledTimes(2);
		expect(assign).not.toHaveBeenCalled();
		letGo();
		letGo();
		await refused('/api/v1/workflows/wf-1');
		expect(assign).toHaveBeenCalledTimes(1);
	});
});

describe('wording a failed request for a user', () => {
	// The status used to lead the sentence ("422 — …"). In front of a message
	// about a form field it told the person filling the form in nothing they
	// could act on, so the server's sentence is now the whole message
	// (FEAT-tjcr13). The status stays on the error for code that branches on it.
	it('shows the server\'s sentence without the status in front of it', () => {
		const refused = new ApiError(422, 'Cron expression needs 5 fields.');
		expect(message(refused)).toBe('Cron expression needs 5 fields.');
		expect(message(new ApiError(404, 'Workflow not found'))).toBe('Workflow not found');
		expect(refused.status).toBe(422);
	});

	// HTTP/2 has no reason phrase, so a failure whose body was not a problem
	// document arrives with an empty message; an empty alert says nothing.
	it('falls back to a sentence for an API failure that carried no text', () => {
		expect(message(new ApiError(502, ''))).toBe('The request could not be completed.');
	});

	// A local failure — a rejected fetch, a thrown guard — has no status to
	// name, and prefixing one would be inventing it.
	it('passes a plain error through without inventing a status for it', () => {
		expect(message(new Error('Unexpected workflow-list response'))).toBe(
			'Unexpected workflow-list response'
		);
	});

	// Rendering String(error) here is how "[object Object]" reaches a user.
	it.each([[{ detail: 'nope' }], ['nope'], [undefined], [null]])(
		'falls back to a sentence rather than stringifying %o',
		(thrown) => {
			expect(message(thrown)).toBe('The request could not be completed.');
		}
	);
});

describe('a request nobody answered', () => {
	it.each([
		['apiFetch', () => apiFetch('/api/v1/workflows')],
		['apiDownload', () => apiDownload('/api/v1/datastores/ds_1/export')]
	])('%s says so in words, whatever the browser called it', async (_name, request) => {
		fetchMock.mockRejectedValue(new TypeError('Failed to fetch'));
		const error = await request().catch((reason: unknown) => reason);
		expect(error).toBeInstanceOf(ServerUnreachableError);
		expect(message(error)).toBe('The server could not be reached. Check your connection and try again.');
		expect(errorStatus(error)).toBeNull();
	});

	it('leaves an abort what it is, because callers ignore it', async () => {
		const aborted = new DOMException('The operation was aborted.', 'AbortError');
		fetchMock.mockRejectedValue(aborted);
		await expect(apiFetch('/api/v1/workflows')).rejects.toBe(aborted);
	});

	it("keeps a mistake in the app's own code for the console", () => {
		const logged = vi.spyOn(console, 'error').mockImplementation(() => {});
		expect(message(new TypeError("Cannot read properties of undefined (reading 'id')"))).toBe('The request could not be completed.');
		expect(logged).toHaveBeenCalled();
		logged.mockRestore();
	});
});

describe('the status of a failed request', () => {
	it('is the answer status of an API failure, and null for anything that got no answer', () => {
		expect(errorStatus(new ApiError(403, 'Forbidden'))).toBe(403);
		expect(errorStatus(new ApiError(503, ''))).toBe(503);
		expect(errorStatus(new TypeError('Failed to fetch'))).toBeNull();
		expect(errorStatus({ status: 403 })).toBeNull();
		expect(errorStatus(undefined)).toBeNull();
	});
});

describe('placing a refusal on the field it is about', () => {
	const problem = (errors: Array<{ message: string; location?: string }>) =>
		new ApiError(422, 'validation failed', { title: 'Unprocessable Entity', status: 422, detail: 'validation failed', errors });

	// The server locates a handler's refusal and a schema failure the same
	// way, `body.` and the field's path, so one reader serves both.
	it('keys each refusal by its path inside the request body', () => {
		expect(
			fieldErrors(
				problem([
					{ message: 'Cron expression needs 5 fields.', location: 'body.cron' },
					{ message: 'Column name "a b" is not valid.', location: 'body.columns[1].name' }
				])
			)
		).toEqual({ cron: 'Cron expression needs 5 fields.', 'columns[1].name': 'Column name "a b" is not valid.' });
	});

	it('keeps the first refusal of a field, which is the one that stopped it', () => {
		expect(
			fieldErrors(
				problem([
					{ message: 'expected length >= 1', location: 'body.name' },
					{ message: 'expected string to match pattern', location: 'body.name' }
				])
			)
		).toEqual({ name: 'expected length >= 1' });
	});

	// A refusal about the body as a whole, a query parameter or another
	// resource belongs to the form's own alert, not to an input.
	it('leaves out refusals that name no body field', () => {
		expect(
			fieldErrors(
				problem([
					{ message: 'workflow draft is invalid', location: 'body' },
					{ message: 'limit is too large', location: 'query.limit' },
					{ message: 'active workflow "Intake" uses it', location: 'workflows/wf_1' },
					{ message: 'no location at all' }
				])
			)
		).toEqual({});
	});

	it.each([[new ApiError(500, 'boom')], [new Error('offline')], ['nope'], [undefined]])(
		'finds no field in %o',
		(thrown) => {
			expect(fieldErrors(thrown)).toEqual({});
		}
	);
});

/**
 * The reason message() moved here at all was that seven components had each
 * declared their own, and two had drifted. Nothing in the type system stops an
 * eighth from being written, so this reads the source tree instead.
 */
describe('the components that render a failed request', () => {
	const source = fileURLToPath(new URL('../..', import.meta.url));

	function svelteFiles(directory: string): string[] {
		return readdirSync(directory, { withFileTypes: true }).flatMap((entry) => {
			const path = join(directory, entry.name);
			if (entry.isDirectory()) return svelteFiles(path);
			return entry.name.endsWith('.svelte') ? [path] : [];
		});
	}

	it('declares no message() of its own', () => {
		const declarations = svelteFiles(source).filter((path) =>
			/\bfunction message\s*\(|\bconst message\s*=\s*(?:\(|function|async)/.test(
				readFileSync(path, 'utf8')
			)
		);

		expect(declarations).toEqual([]);
	});

	// The stronger form of the same rule, and the one that actually caught
	// something: the eighth copy was called errorMessage, so a check against
	// the name would have walked straight past it. Recognising an ApiError in
	// order to word it is what makes a component a second opinion on this,
	// whatever the function ends up being called.
	it('leaves recognising an ApiError to this module', () => {
		const opinions = svelteFiles(source).filter((path) =>
			/instanceof ApiError/.test(readFileSync(path, 'utf8'))
		);

		expect(opinions).toEqual([]);
	});

	// A guard against the guard: if the walker ever stopped finding files —
	// a moved directory, a changed extension — the assertion above would pass
	// by looking at nothing at all.
	it('is looking at the components that exist', () => {
		expect(svelteFiles(source).length).toBeGreaterThan(20);
	});
});
