import type { OptionsLoader } from '#lib/api/generated/models/index.js';
import { message } from '#lib/api/http.js';

/**
 * How long a loader waits before it fires.
 *
 * The effect re-runs as soon as something it depends on changes — typing into
 * the very field a loader reads — and every one of those runs used to be a
 * request. A short wait turns a burst of keystrokes into the one request the
 * user's last keystroke actually asks for.
 */
export const LOAD_DEBOUNCE_MS = 250;

/** How many distinct answers are worth remembering. */
const CACHE_LIMIT = 32;

/**
 * What a loader's answer depends on.
 *
 * The loader itself declares the parameters it reads, so those values are the
 * whole dependency: a keystroke in any *other* parameter of the node must not
 * produce a request, which is what happened when the effect tracked the node.
 * The loader's identity and the credential are in the key because two loaders
 * can share a dependency (a resource locator's modes) and the same list can
 * differ per credential. What the loader takes out of the answer is in it too:
 * one service list can fill one field with ids and another with names.
 */
export function loaderSignature(
	loader: OptionsLoader | undefined,
	values: Record<string, unknown>,
	contextKey = ''
): string {
	if (!loader) return '';
	const dependencies = (loader.dependsOn ?? []).map((key) => `${key}=${scalar(values[key])}`);
	const taken = [loader.itemsPath ?? '', loader.valueField ?? '', loader.labelTemplate ?? ''];
	return [contextKey, loader.source, loader.name ?? '', loader.endpoint ?? '', ...taken, ...dependencies].join('|');
}

function scalar(value: unknown): string {
	if (value === null || value === undefined) return '';
	if (typeof value === 'string') return value;
	if (typeof value === 'number' || typeof value === 'boolean') return String(value);
	try {
		return JSON.stringify(value);
	} catch {
		return '';
	}
}

/** The requests on their way, by the cache their answers go to. */
const onTheWay = new WeakMap<object, Map<string, Promise<unknown>>>();

/**
 * The answer another field already asked for, or this one's own request. A node
 * with ten rows has ten pickers of the same list, and opens as one request.
 */
function askOnce<T>(key: string, load: () => Promise<T>, cache: Map<string, T> | undefined): Promise<T> {
	if (!cache) return load();
	const remembered = cache.get(key);
	if (remembered !== undefined) return Promise.resolve(remembered);
	const pending = onTheWay.get(cache) ?? new Map<string, Promise<unknown>>();
	onTheWay.set(cache, pending);
	const asked = pending.get(key) as Promise<T> | undefined;
	if (asked) return asked;
	const request = load().finally(() => pending.delete(key));
	pending.set(key, request);
	return request;
}

/**
 * Runs a loader once per dependency key, debounced, and hands the answer to the
 * caller.
 *
 * Returns the effect's cleanup: a key that changes cancels the pending call, so
 * an answer for a dependency the user has already moved on from can never land.
 * Failures are reported through `fail` rather than thrown: the request used to
 * reject into the console with the dropdown left silently empty.
 */
export function loadSoon<T>(options: {
	key: string;
	load: () => Promise<T>;
	apply: (result: T) => void;
	/** What to show when the loader refuses; `reason` is the server's own message. */
	fail: (reason: string) => T;
	cache?: Map<string, T>;
	/** Whether an answer is worth remembering. An empty list is not: what is missing from it may be made next. */
	keep?: (result: T) => boolean;
	delay?: number;
}): () => void {
	const { key, load, apply, fail, cache, keep = () => true, delay = LOAD_DEBOUNCE_MS } = options;
	if (key === '') return () => {};

	const remembered = cache?.get(key);
	if (remembered !== undefined) {
		apply(remembered);
		return () => {};
	}

	let cancelled = false;
	const timer = setTimeout(() => {
		void askOnce(key, load, cache)
			.then((result) => {
				if (cancelled) return;
				if (cache && keep(result)) {
					// A failure is deliberately not cached: the next visit should try
					// again rather than replay a 502 forever.
					cache.set(key, result);
					if (cache.size > CACHE_LIMIT) cache.clear();
				}
				apply(result);
			})
			.catch((error: unknown) => {
				if (!cancelled) apply(fail(message(error)));
			});
	}, delay);

	return () => {
		cancelled = true;
		clearTimeout(timer);
	};
}

/**
 * Whether a loader lists what this server itself holds: its data tables, its
 * workflows. The person may have made one a moment ago in another tab, so such
 * a list is asked for each time and never remembered.
 */
export function listsOwnRecords(loader: OptionsLoader | undefined): boolean {
	return loader?.source === 'internal' && !loader.credentialType;
}
