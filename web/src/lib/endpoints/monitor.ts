import type { EndpointRequestGapResource, EndpointRequestResource, EndpointResource, EndpointStatsResource } from '#lib/api/generated/models/index.js';

/**
 * The API page's arithmetic, kept out of the component so it can be tested.
 *
 * A route is a method and a pattern. The page lists every route an active
 * workflow serves, whether or not it was called in the window, and every route
 * that was called, whether or not it is still served: a route whose workflow
 * was deactivated an hour ago still owes an account of its last day.
 */
export type RouteRow = {
	method: string;
	pattern: string;
	workflowId: string;
	/** Served now by an active workflow. */
	live: boolean;
	/** The route's address with no host (`/endpoints/<handle>/v1/…`), or null when nothing serves it. */
	url: string | null;
	/** The stats for the window, or null when it was not called in it. */
	stats: EndpointStatsResource | null;
};

export function routeKey(method: string, pattern: string): string {
	return `${method.toUpperCase()} ${pattern}`;
}

export function mergeRoutes(endpoints: readonly EndpointResource[], stats: readonly EndpointStatsResource[]): RouteRow[] {
	const rows = new Map<string, RouteRow>();
	for (const endpoint of endpoints) {
		rows.set(routeKey(endpoint.method, endpoint.pattern), {
			method: endpoint.method.toUpperCase(),
			pattern: endpoint.pattern,
			workflowId: endpoint.workflowId,
			live: true,
			url: endpoint.url,
			stats: null
		});
	}
	for (const item of stats) {
		const key = routeKey(item.method, item.pattern);
		const row = rows.get(key);
		if (row) {
			row.stats = item;
			continue;
		}
		// A GET route also answers HEAD, and the log keeps HEAD as its own
		// method; such a row is live when its GET is.
		const live = item.method.toUpperCase() === 'HEAD' && rows.get(routeKey('GET', item.pattern))?.live === true;
		rows.set(key, { method: item.method.toUpperCase(), pattern: item.pattern, workflowId: item.workflowId, live, url: null, stats: item });
	}
	return [...rows.values()].sort((a, b) =>
		a.pattern === b.pattern ? place(a.method) - place(b.method) || a.method.localeCompare(b.method) : a.pattern < b.pattern ? -1 : 1
	);
}

/** The order an API is read in: what it gives, then what it takes, then what it removes. */
const METHODS = ['GET', 'HEAD', 'POST', 'PUT', 'PATCH', 'DELETE'];
const place = (method: string) => (METHODS.includes(method) ? METHODS.indexOf(method) : METHODS.length);

/** The status family a response falls in, for its badge. */
export function statusFamily(status: number): 'succeeded' | 'cancelled' | 'failed' {
	if (status >= 500) return 'failed';
	if (status >= 400) return 'cancelled';
	return 'succeeded';
}

/** A duration as people read it: whole milliseconds under a second. */
export function formatDuration(ms: number): string {
	if (!Number.isFinite(ms) || ms < 0) return '—';
	if (ms < 1000) return `${Math.round(ms)} ms`;
	const seconds = ms / 1000;
	return `${seconds < 10 ? seconds.toFixed(1) : Math.round(seconds)} s`;
}

/**
 * The share of a route's requests that failed, as a whole percentage, with
 * anything above zero shown as at least 1% so a single error is never "0%".
 */
export function errorShare(stats: EndpointStatsResource): number {
	if (stats.requests <= 0) return 0;
	const errors = stats.clientErrors + stats.serverErrors;
	if (errors === 0) return 0;
	return Math.max(1, Math.round((errors / stats.requests) * 100));
}

/** A line of the request list, by a key of its own: a request, or how many are missing at that place. */
export type RequestLine = { key: string } & ({ request: EndpointRequestResource; gap?: undefined } | { gap: EndpointRequestGapResource; request?: undefined });

/**
 * The request list with its gaps in place, newest first: each before the first
 * request that arrived before it, or at the end. A gap read twice is one, as it
 * was read when more were missing: the count of a minute only grows.
 */
export function withGaps(requests: readonly EndpointRequestResource[], gaps: readonly EndpointRequestGapResource[]): RequestLine[] {
	const byStart = new Map<string, EndpointRequestGapResource>();
	for (const gap of gaps) {
		const known = byStart.get(gap.from);
		if (!known || gap.requests > known.requests) byStart.set(gap.from, gap);
	}
	const places: RequestLine[] = [...byStart.values()].map((gap) => ({ key: `gap ${gap.from}`, gap }));
	const lines: RequestLine[] = [];
	let next = 0;
	for (const request of requests) {
		const at = Date.parse(request.at);
		for (; next < places.length && Date.parse(places[next].gap!.from) > at; next++) lines.push(places[next]);
		lines.push({ key: `request ${request.id}`, request });
	}
	return [...lines, ...places.slice(next)];
}
