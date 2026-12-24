import type { ExecutionNodeRunResource, Item } from '#lib/api/generated/models/index.js';
import * as m from '#lib/paraglide/messages.js';

/**
 * Pinned data as a person types it (FEAT-70j6dn).
 *
 * A pin is a list of items, each `{ json: {...} }`. The editor shows and takes
 * the payloads alone, a JSON array of objects, because that is what a person
 * copies out of an API response; the wrapped form an export carries is read
 * too. Binary attachments cannot be pinned: they belong to the execution that
 * made them.
 */

/** The most one node's pinned data may weigh as JSON. The document is saved, diffed and sent whole on every edit. */
export const PINNED_DATA_LIMIT_BYTES = 256 * 1024;

export type PinnedDataResult = { items: Item[]; error?: undefined } | { items?: undefined; error: string };

function isRecord(value: unknown): value is Record<string, unknown> {
	return value !== null && typeof value === 'object' && !Array.isArray(value);
}

const ITEM_KEYS = new Set(['json', 'binary', 'pairedItem']);

/** An object written as an item (`{ json: {...} }`) rather than as a payload. */
function isWrapped(value: Record<string, unknown>): boolean {
	return isRecord(value.json) && Object.keys(value).every((key) => ITEM_KEYS.has(key));
}

function formatBytes(bytes: number): string {
	return bytes < 1024 ? `${bytes} B` : `${Math.ceil(bytes / 1024)} KB`;
}

export const pinnedDataLimitLabel = (): string => formatBytes(PINNED_DATA_LIMIT_BYTES);

/**
 * Reads what was typed into the pinned-data editor.
 *
 * An array of objects, or one object standing for one item. `[]` is a valid
 * pin of no items, but only when it is typed: an empty field is refused, so
 * nobody pins an empty output by accident.
 */
export function parsePinnedData(text: string): PinnedDataResult {
	if (text.trim() === '') return { error: m.editor_pinned_error_empty() };
	const bytes = new TextEncoder().encode(text).length;
	let parsed: unknown;
	try {
		parsed = JSON.parse(text);
	} catch (error) {
		return { error: m.editor_pinned_error_syntax({ detail: error instanceof Error ? error.message : String(error) }) };
	}
	const list = Array.isArray(parsed) ? parsed : isRecord(parsed) ? [parsed] : null;
	if (list === null) return { error: m.editor_pinned_error_shape() };
	const items: Item[] = [];
	for (const [index, entry] of list.entries()) {
		if (!isRecord(entry)) return { error: m.editor_pinned_error_item({ index: index + 1 }) };
		if (!isWrapped(entry)) {
			items.push({ json: entry });
			continue;
		}
		if (isRecord(entry.binary) && Object.keys(entry.binary).length > 0) return { error: m.editor_pinned_error_binary({ index: index + 1 }) };
		items.push({ json: entry.json as Item['json'] });
	}
	// Measured as typed: indentation counts, and a person who hits the limit
	// can see the number fall as they trim.
	if (bytes > PINNED_DATA_LIMIT_BYTES) return { error: m.editor_pinned_error_size({ size: formatBytes(bytes), limit: pinnedDataLimitLabel() }) };
	return { items };
}

/**
 * The editor's text for a pin: the payloads, indented. A payload that would
 * read back as a wrapped item is written wrapped, so saving unchanged text
 * never changes the pin.
 */
export function formatPinnedData(items: readonly Item[]): string {
	const payloads = items.map((item) => {
		const json = (item.json ?? {}) as Record<string, unknown>;
		return isWrapped(json) ? { json } : json;
	});
	return JSON.stringify(payloads, null, 2);
}

/** Why a node's last run has nothing to pin. */
export type PinBlock = 'none' | 'binary' | 'too-large' | 'redacted';

/**
 * What the server writes in a stored trace in place of a value under a
 * credential-shaped key (`execution.RedactedValue`). An output holding it is
 * not what the node emitted, so pinning it would feed the marker downstream
 * as if it were data; the engine refuses to reuse such an output for the same
 * reason.
 */
export const REDACTED_VALUE = '[redacted]';

function holdsRedaction(value: unknown): boolean {
	if (value === REDACTED_VALUE) return true;
	if (Array.isArray(value)) return value.some(holdsRedaction);
	if (isRecord(value)) return Object.values(value).some(holdsRedaction);
	return false;
}

/**
 * What pinning a node from its last run would pin: the items of its first
 * output, payloads only. `redacted` when the stored output holds the server's
 * redaction marker: the real value was a secret and is not in the trace.
 *
 * `none` when the run recorded no output for it (it never ran, was skipped or
 * failed): pinning that would pin an empty output behind the user's back.
 */
export function pinnableOutput(run: Pick<ExecutionNodeRunResource, 'status' | 'output' | 'omitted'> | null | undefined): { items: Item[]; blocked?: undefined } | { items?: undefined; blocked: PinBlock } {
	if (!run || (run.status !== 'succeeded' && run.status !== 'reused' && run.status !== 'pinned')) return { blocked: 'none' };
	if (run.omitted?.output) return { blocked: 'too-large' };
	const first = Array.isArray(run.output) ? (run.output as unknown[])[0] : undefined;
	if (!Array.isArray(first)) return { blocked: 'none' };
	const items: Item[] = [];
	for (const entry of first as unknown[]) {
		if (!isRecord(entry)) return { blocked: 'none' };
		if (isRecord(entry.binary) && Object.keys(entry.binary).length > 0) return { blocked: 'binary' };
		items.push({ json: (isRecord(entry.json) ? entry.json : {}) as Item['json'] });
	}
	if (holdsRedaction(items)) return { blocked: 'redacted' };
	if (new TextEncoder().encode(JSON.stringify(items)).length > PINNED_DATA_LIMIT_BYTES) return { blocked: 'too-large' };
	return { items };
}
