/**
 * The embedded execution history (FEAT-t58m89): which run a frame was asked
 * to trace, which runs its list shows, and how often a trace is re-read.
 *
 * Pure on purpose, like `commands.ts`: web/ has no component harness for
 * effects, so every decision the trace and the list make about a URL, a
 * filter or a poll lives here where a unit test can hold it. The components
 * own fetching and rendering; this module owns the rules.
 */

import type { ListExecutionsParams } from '#lib/api/generated/models/index.js';
import { EXECUTION_STATUSES, type ExecutionStatusFilter } from '#lib/dashboard/execution-list.js';
import { isTerminalStatus } from '#lib/workflow-editor/event-stream.svelte.js';
import { EXECUTION_TRIGGERS, type ExecutionTrigger } from '#lib/workflow-editor/execution.js';

/** The query parameter that turns an embed frame into a trace of one run. */
export const EXECUTION_PARAM = 'execution';

/**
 * What the `?execution=` parameter asked for.
 *
 * `none` keeps the frame on its own surface (the editor, or the list).
 * `invalid` is a parameter that is present but cannot be an execution id: the
 * host asked for a trace, so the frame shows the not-found card rather than
 * quietly falling back to the editor, and the value never reaches a request
 * path — the generated client interpolates ids into the URL unescaped, so an
 * id carrying `/` or `..` would address another endpoint.
 */
export type ExecutionParam = { kind: 'none' } | { kind: 'invalid' } | { kind: 'id'; id: string };

/**
 * The characters an execution id is made of. Server ids are `exec_` and a
 * UUIDv7, but a store may hold ids written by other means, so this admits the
 * URL-safe set rather than that one shape, and caps the length well above it.
 */
const EXECUTION_ID = /^[A-Za-z0-9_.:-]{1,128}$/;

/**
 * What the parsers read: a query string, or a page's own params, which
 * SvelteKit 3 hands out read-only.
 */
export type SearchParamsLike = string | Pick<URLSearchParams, 'get' | 'has'>;

function searchParams(search: SearchParamsLike): Pick<URLSearchParams, 'get' | 'has'> {
	if (typeof search !== 'string') return search;
	return new URLSearchParams(search.startsWith('?') ? search.slice(1) : search);
}

/** Reads `?execution=` off a frame's query string. */
export function parseExecutionParam(search: SearchParamsLike): ExecutionParam {
	const params = searchParams(search);
	if (!params.has(EXECUTION_PARAM)) return { kind: 'none' };
	const raw = (params.get(EXECUTION_PARAM) ?? '').trim();
	// A dot-only id is a path segment, not a name, whatever the charset says.
	if (!EXECUTION_ID.test(raw) || /^\.+$/.test(raw)) return { kind: 'invalid' };
	return { kind: 'id', id: raw };
}

/** The filters an embedded run list offers: one status and one trigger. */
export interface EmbedRunFilters {
	status: ExecutionStatusFilter;
	trigger: ExecutionTrigger | '';
}

export const NO_EMBED_RUN_FILTERS: EmbedRunFilters = { status: '', trigger: '' };

/**
 * Reads the list's filters from its query string.
 *
 * The host sets the first ones through `mountExecutions({ filters })`, which
 * writes them here; the frame then keeps them here as the reader changes
 * them, so a trace opened from the list and closed again comes back to the
 * same filtered list. A value this build does not know is dropped rather than
 * sent: the server would refuse it with a 422, and a list that opens on an
 * error because the host misspelt "failed" helps no one.
 */
export function parseEmbedRunFilters(search: SearchParamsLike): EmbedRunFilters {
	const params = searchParams(search);
	const status = params.get('status') ?? '';
	const trigger = params.get('trigger') ?? '';
	return {
		status: (EXECUTION_STATUSES as readonly string[]).includes(status) ? (status as ExecutionStatusFilter) : '',
		trigger: (EXECUTION_TRIGGERS as readonly string[]).includes(trigger) ? (trigger as ExecutionTrigger) : ''
	};
}

/**
 * The list's query string (without `?`): its filters, and the run whose trace
 * is open over it, if any. Unset filters are left out, so a list with none
 * has a bare URL.
 */
export function embedRunsSearch(filters: EmbedRunFilters, executionId: string | null = null): string {
	const params = new URLSearchParams();
	if (filters.status) params.set('status', filters.status);
	if (filters.trigger) params.set('trigger', filters.trigger);
	if (executionId) params.set(EXECUTION_PARAM, executionId);
	return params.toString();
}

/** The list's own path inside the frame, with the query `embedRunsSearch` builds. */
export function embedRunsPath(workflowId: string, filters: EmbedRunFilters, executionId: string | null = null): string {
	const search = embedRunsSearch(filters, executionId);
	return `/embed/${encodeURIComponent(workflowId)}/executions${search ? `?${search}` : ''}`;
}

/**
 * How many runs one page of the embedded list asks for.
 *
 * Smaller than the dashboard's fifty: an embed is usually a panel inside a
 * host page rather than a page of its own, and "Load more" is right there.
 */
export const EMBED_RUNS_PAGE_LIMIT = 25;

/**
 * The listing request for one page of the embedded list.
 *
 * `workflowId` is always sent, and always the session's own: the server's
 * scope gate refuses an embed session's listing unless it names exactly the
 * workflow the session was minted for (scope.go, `/executions`), so leaving it
 * out would turn the whole list into a 403.
 */
export function embedRunsParams(workflowId: string, filters: EmbedRunFilters, cursor = ''): ListExecutionsParams {
	return {
		workflowId,
		limit: EMBED_RUNS_PAGE_LIMIT,
		...(filters.status ? { status: [filters.status] } : {}),
		...(filters.trigger ? { trigger: filters.trigger } : {}),
		...(cursor ? { cursor } : {})
	};
}

/** How often an embedded trace of a run that has not finished is re-read. */
export const TRACE_POLL_INTERVAL_MS = 2000;

/**
 * Whether, and how often, an embedded trace re-reads its run.
 *
 * The dashboard follows a running execution over its event stream. An embed
 * cannot: `EventSource` sends no headers, and the embed token travels only as
 * one, so the frame polls the trace instead — the same thing its editor does
 * while a run it started is in flight. A run that has finished never changes
 * again, so it is read once and left alone.
 */
export function traceRefetchInterval(status: string | null | undefined): number | false {
	if (!status) return false;
	return isTerminalStatus(status) ? false : TRACE_POLL_INTERVAL_MS;
}
