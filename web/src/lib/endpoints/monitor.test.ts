import { describe, expect, it } from 'vitest';

import type { EndpointResource, EndpointStatsResource } from '#lib/api/generated/models/index.js';
import { errorShare, formatDuration, mergeRoutes, statusFamily } from '#lib/endpoints/monitor.js';

function endpoint(method: string, pattern: string): EndpointResource {
	return {
		method, pattern, version: 'v1', parameters: [], summary: '', authentication: 'none',
		workflowId: `wf ${pattern}`, nodeId: 'trigger', url: `/endpoints/acme${pattern}`
	};
}

function stats(method: string, pattern: string, requests: number, clientErrors = 0, serverErrors = 0): EndpointStatsResource {
	return {
		method, pattern, requests, clientErrors, serverErrors, p50Ms: 5, p95Ms: 9,
		lastAt: '2026-12-15T10:00:00Z', workflowId: `old ${pattern}`, nodeId: 'trigger'
	};
}

describe('the API page routes', () => {
	it('lists every served route and every called one, once each, by pattern, what it reads before what it changes', () => {
		const rows = mergeRoutes(
			[endpoint('POST', '/v1/users'), endpoint('GET', '/v1/users'), endpoint('GET', '/v1/idle')],
			[stats('GET', '/v1/users', 10), stats('DELETE', '/v1/gone', 2), stats('HEAD', '/v1/users', 1), stats('HEAD', '/v1/gone', 1)]
		);
		expect(rows.map((row) => `${row.method} ${row.pattern} ${row.live ? 'live' : 'off'} ${row.stats?.requests ?? '-'}`)).toEqual([
			'HEAD /v1/gone off 1',
			'DELETE /v1/gone off 2',
			'GET /v1/idle live -',
			'GET /v1/users live 10',
			'HEAD /v1/users live 1',
			'POST /v1/users live -'
		]);
	});

	it('keeps the served workflow over the one the stats last saw', () => {
		const [row] = mergeRoutes([endpoint('get', '/v1/a')], [stats('GET', '/v1/a', 1)]);
		expect(row.workflowId).toBe('wf /v1/a');
		expect(row.method).toBe('GET');
	});

	it('carries the address of a served route, and none for one only the log knows', () => {
		const rows = mergeRoutes([endpoint('GET', '/v1/a')], [stats('DELETE', '/v1/gone', 1)]);
		expect(rows.map((row) => row.url)).toEqual(['/endpoints/acme/v1/a', null]);
	});

	it('is empty with nothing served and nothing called', () => {
		expect(mergeRoutes([], [])).toEqual([]);
	});
});

describe('the API page figures', () => {
	it('names a status by its family, 499 a client one', () => {
		expect([200, 204, 304, 400, 429, 499, 500, 504].map(statusFamily)).toEqual([
			'succeeded', 'succeeded', 'succeeded', 'cancelled', 'cancelled', 'cancelled', 'failed', 'failed'
		]);
	});

	it('reads a duration in ms under a second and s above', () => {
		expect([0, 12.4, 999, 1000, 1540, 12_400, -1, Number.NaN].map(formatDuration)).toEqual([
			'0 ms', '12 ms', '999 ms', '1.0 s', '1.5 s', '12 s', '—', '—'
		]);
	});

	it('never rounds one error down to 0%', () => {
		expect(errorShare(stats('GET', '/v1/a', 1000, 1))).toBe(1);
		expect(errorShare(stats('GET', '/v1/a', 4, 1, 1))).toBe(50);
		expect(errorShare(stats('GET', '/v1/a', 10))).toBe(0);
		expect(errorShare(stats('GET', '/v1/a', 0))).toBe(0);
	});
});
