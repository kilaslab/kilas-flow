import { describe, expect, it } from 'vitest';

import { ApiError, ServerUnreachableError } from '#lib/api/http.js';

import { runFailure } from './run-failure';

const limited = { until: '2026-12-22T09:01:00Z' };

describe('runFailure', () => {
	it('says nothing of a chat reply that came after the limit of its question', () => {
		expect(runFailure(new ApiError(409, 'This run is not waiting for a chat reply.'), limited)).toBeNull();
		// The run went on, finished and was not kept.
		expect(runFailure(new ApiError(404, 'execution not found'), limited)).toBeNull();
	});

	it.each([
		['a refusal of a reply to a question with no limit', new ApiError(409, 'The question was already answered.'), {}],
		['a reply refused for its sender', new ApiError(403, 'names no actor'), limited],
		['a reply the server failed on', new ApiError(500, 'chat reply failed'), limited],
		['a reply that never arrived', new ServerUnreachableError(new TypeError('Failed to fetch')), limited],
		['a conflict of a run that answers nothing, or of a reply already taken', new ApiError(409, 'conflict'), undefined]
	])('tells the host of %s', (_, error, reply) => {
		expect(runFailure(error, reply)).toEqual({ code: 'run-failed', message: expect.stringContaining(error.message) });
	});
});
