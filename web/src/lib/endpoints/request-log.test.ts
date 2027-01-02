import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';

import type { EndpointRequestGapResource, EndpointRequestResource } from '#lib/api/generated/models/index.js';

import { withGaps } from './monitor.js';
import RequestLog from './request-log.svelte';
import StatsNotes from './stats-notes.svelte';

const text = (body: string) => body.replace(/<!--.*?-->/g, '').replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ').trim();

function request(id: number, at: string): EndpointRequestResource {
	return {
		id, at, method: 'GET', pattern: `/v1/r${id}`, status: 200, durationMs: 4, keyPrefix: '', executionId: `exec-${id}`,
		workflowId: 'wf', workflowVersionId: 'v', nodeId: 'trigger'
	};
}

const gap = (from: string, requests: number): EndpointRequestGapResource => ({ from, to: from, requests });

const requests = [request(3, '2026-12-23T10:05:30Z'), request(2, '2026-12-23T10:03:10Z'), request(1, '2026-12-23T10:00:20Z')];

describe('the request list', () => {
	it('puts each gap where its requests are missing', () => {
		const lines = withGaps(requests, [gap('2026-12-23T10:06:00Z', 1), gap('2026-12-23T10:04:00Z', 2), gap('2026-12-23T09:59:00Z', 3)]);
		expect(lines.map((line) => (line.gap ? `gap ${line.gap.requests}` : line.request.id))).toEqual(['gap 1', 3, 'gap 2', 2, 1, 'gap 3']);
	});

	it('has a gap that two pages told of once, and no two lines with one key', () => {
		const slow = [request(4, '2026-12-23T10:30:30Z'), request(3, '2026-12-23T10:10:30Z'), request(2, '2026-12-23T10:20:30Z'), request(1, '2026-12-23T10:08:30Z')];
		const twice = [gap('2026-12-23T10:15:00Z', 100), gap('2026-12-23T10:15:00Z', 120), gap('2026-12-23T10:09:00Z', 1)];
		const lines = withGaps(slow, twice);
		expect(lines.map((line) => (line.gap ? `gap ${line.gap.requests}` : line.request.id))).toEqual([4, 'gap 120', 3, 2, 'gap 1', 1]);
		expect(new Set(lines.map((line) => line.key)).size).toBe(lines.length);
	});

	it('says how many are missing, between the requests that are there', () => {
		const body = render(RequestLog, { props: { requests, gaps: [gap('2026-12-23T10:04:00Z', 12345)] } }).body;
		expect(body.match(/data-testid="api-gap"/g)).toHaveLength(1);
		expect(text(body)).toMatch(/\/v1\/r3 .*Answered but not logged: 12,345 .*\/v1\/r2 .*\/v1\/r1/);
	});

	it('shows no such line when nothing is missing, and only that when nothing else is there', () => {
		expect(render(RequestLog, { props: { requests, gaps: [] } }).body).not.toContain('api-gap');
		const alone = text(render(RequestLog, { props: { requests: [], gaps: [gap('2026-12-23T10:04:00Z', 7)] } }).body);
		expect(alone).toContain('Answered but not logged: 7');
		expect(alone).not.toContain('No request matches');
		expect(text(render(RequestLog, { props: { requests: [], gaps: [], filtered: true } }).body)).toBe('No request matches.');
		expect(text(render(RequestLog, { props: { requests: [], gaps: [] } }).body)).toBe('No requests yet. Each call to your API shows here.');
	});
});

describe('the notes on the figures', () => {
	it('says how many requests the figures leave out, and nothing when that is none', () => {
		expect(text(render(StatsNotes, { props: { sampled: false, missing: 4200 } }).body)).toContain('not in these figures: 4,200.');
		expect(text(render(StatsNotes, { props: { sampled: false, missing: 0 } }).body)).toBe('');
		expect(text(render(StatsNotes, { props: { sampled: true, missing: 0 } }).body)).toContain('newest 20,000');
	});
});
