import type { EndpointKeyResource, EndpointResource } from '#lib/api/generated/models/index.js';

/**
 * The endpoint key section's rules, kept out of the component so they can be
 * tested.
 *
 * An endpoint key is what a caller sends to an API Endpoint whose
 * authentication is API key. A key may be scoped to some of those endpoints,
 * written as `METHOD /v1/path`; the server reads each entry with the same
 * parser its router uses and ignores parameter names, so `GET /v1/users/:id`
 * and `GET /v1/users/:userId` are one endpoint. The form offers only the
 * endpoints served now that take a key, which is the only place a scope
 * entry can matter.
 */

/** The server's limits on a key (create-endpoint-key). */
export const KEY_NAME_MAX = 64;
export const KEY_RATE_MAX = 100_000;
export const KEY_SCOPE_MAX = 100;

/** A scope entry with its parameter names erased, so renamed parameters compare equal. */
export function scopeKey(entry: string): string {
	const trimmed = entry.trim();
	const space = trimmed.indexOf(' ');
	if (space < 0) return trimmed.toUpperCase();
	const method = trimmed.slice(0, space).toUpperCase();
	const path = trimmed
		.slice(space + 1)
		.trim()
		.split('/')
		.map((segment) => (segment.startsWith(':') ? ':' : segment))
		.join('/')
		.replace(/\/+$/, '');
	return `${method} ${path || '/'}`;
}

/**
 * The endpoints a key can be scoped to: those served now whose authentication
 * is API key, as `METHOD /v1/path`, once each, in path then method order.
 */
export function scopeOptions(endpoints: readonly EndpointResource[]): string[] {
	const seen = new Map<string, string>();
	for (const endpoint of endpoints) {
		if (endpoint.authentication !== 'apiKey') continue;
		const entry = `${endpoint.method.toUpperCase()} ${endpoint.pattern}`;
		const key = scopeKey(entry);
		if (!seen.has(key)) seen.set(key, entry);
	}
	return [...seen.values()].sort((a, b) => {
		const [methodA, pathA] = [a.slice(0, a.indexOf(' ')), a.slice(a.indexOf(' ') + 1)];
		const [methodB, pathB] = [b.slice(0, b.indexOf(' ')), b.slice(b.indexOf(' ') + 1)];
		return pathA === pathB ? methodA.localeCompare(methodB) : pathA < pathB ? -1 : 1;
	});
}

/** `served` is null when the served endpoints are not known yet. */
export type ScopeEntry = { entry: string; served: boolean | null };

/**
 * A key's scope as the list shows it: null when the key may call every
 * endpoint that takes a key, otherwise each entry and whether an endpoint
 * that takes a key serves it now. An entry nothing serves is not an error,
 * since a workflow may be off for a while, but the key calls nothing there.
 * With no list of served endpoints (still loading, or it failed) nothing is
 * marked, rather than every entry looking dead.
 */
export function describeScope(
	key: Pick<EndpointKeyResource, 'endpoints'>,
	endpoints: readonly EndpointResource[] | null
): ScopeEntry[] | null {
	const entries = key.endpoints ?? [];
	if (entries.length === 0) return null;
	if (endpoints === null) return entries.map((entry) => ({ entry, served: null }));
	const served = new Set(scopeOptions(endpoints).map(scopeKey));
	return entries.map((entry) => ({ entry, served: served.has(scopeKey(entry)) }));
}

/** The create form's fields, named by their path in the request body so a server refusal lands under the same field. */
export type KeyField = 'name' | 'rateLimitPerMinute' | 'endpoints';

export type KeyForm = { name: string; rateLimit: string; scoped: boolean; endpoints: readonly string[] };
export type KeyFormProblem = 'nameRequired' | 'nameTooLong' | 'rateInvalid' | 'scopeEmpty' | 'scopeTooMany';
export type KeyFormResult =
	| { ok: true; body: { name: string; rateLimitPerMinute: number; endpoints?: string[] } }
	| { ok: false; problems: Partial<Record<KeyField, KeyFormProblem>> };

/**
 * Checks the create form the way the server will and builds its body. The
 * name is trimmed and counted in characters, not UTF-16 units, as the server
 * counts it. An empty rate limit is no limit of its own. A scoped key with no
 * endpoint ticked is refused here: the server would read an empty list as
 * every endpoint, the opposite of what the form said.
 */
export function readKeyForm(form: KeyForm): KeyFormResult {
	const problems: Partial<Record<KeyField, KeyFormProblem>> = {};
	const name = form.name.trim();
	if (name === '') problems.name = 'nameRequired';
	else if ([...name].length > KEY_NAME_MAX) problems.name = 'nameTooLong';

	const rateText = form.rateLimit.trim();
	let rate = 0;
	if (rateText !== '') {
		rate = /^\d+$/.test(rateText) ? Number(rateText) : Number.NaN;
		if (!Number.isSafeInteger(rate) || rate > KEY_RATE_MAX) problems.rateLimitPerMinute = 'rateInvalid';
	}

	const endpoints = [...new Set(form.endpoints)];
	if (form.scoped && endpoints.length === 0) problems.endpoints = 'scopeEmpty';
	else if (form.scoped && endpoints.length > KEY_SCOPE_MAX) problems.endpoints = 'scopeTooMany';

	if (Object.keys(problems).length > 0) return { ok: false, problems };
	return {
		ok: true,
		body: { name, rateLimitPerMinute: rate, ...(form.scoped ? { endpoints } : {}) }
	};
}
