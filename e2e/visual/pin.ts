import type { Page, Route } from '@playwright/test';

// What a run cannot make identical, pinned instead of masked, so the pictures
// still show it. The product surfaces and the embedded ones share it.

const FIXED_NOW = new Date('2026-03-02T10:00:00.000Z');
const FIXED_BASE = Date.parse('2026-03-02T09:00:00.000Z');
const ISO = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$/;

function collectTimes(value: unknown, into: Set<string>): void {
	if (typeof value === 'string') {
		if (ISO.test(value)) into.add(value);
	} else if (Array.isArray(value)) {
		for (const item of value) collectTimes(item, into);
	} else if (value && typeof value === 'object') {
		for (const item of Object.values(value)) collectTimes(item, into);
	}
}

function pinTimes(value: unknown, pinned: Map<string, string>): unknown {
	if (typeof value === 'string') return pinned.get(value) ?? value;
	if (Array.isArray(value)) return value.map((item) => pinTimes(item, pinned));
	if (value && typeof value === 'object') {
		const out: Record<string, unknown> = {};
		for (const [key, item] of Object.entries(value)) {
			// Durations a server measured are wall-clock noise.
			out[key] = /^(?:durationMs|duration_ms|elapsedMs)$/.test(key) && typeof item === 'number' ? 1240 : pinTimes(item, pinned);
		}
		return out;
	}
	return value;
}

/** Rewrites the timestamps of every JSON API response the page reads. */
export async function pinResponses(page: Page): Promise<void> {
	await page.clock.setFixedTime(FIXED_NOW);
	await page.route('**/api/v1/**', async (route: Route) => {
		const request = route.request();
		if (request.method() !== 'GET' || (request.headers()['accept'] ?? '').includes('text/event-stream')) {
			await route.continue();
			return;
		}
		const response = await route.fetch();
		if (!(response.headers()['content-type'] ?? '').includes('application/json')) {
			await route.fulfill({ response });
			return;
		}
		const body = await response.json();
		const seen = new Set<string>();
		collectTimes(body, seen);
		const order = [...seen].sort((a, b) => Date.parse(a) - Date.parse(b));
		const pinned = new Map(order.map((time, index) => [time, new Date(FIXED_BASE + index * 60_000).toISOString()]));
		// The rewritten body has its own length: the original's length and
		// encoding headers must not travel with it.
		const headers = { ...response.headers() };
		delete headers['content-length'];
		delete headers['content-encoding'];
		await route.fulfill({ status: response.status(), headers, json: pinTimes(body, pinned) });
	});
}
