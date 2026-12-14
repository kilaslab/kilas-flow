import { getContext, setContext } from 'svelte';
import { SvelteMap, SvelteSet } from 'svelte/reactivity';

import type { NodeRunView } from './execution';

const KEY = Symbol('kilasflow.run-overlay');

/** What one connection shows for a run. */
export type EdgeRunView = {
	/** Items the connection carried, summed across its source's runs. */
	items?: number;
	/** The source node is running, so data is about to travel this wire. */
	running?: boolean;
};

/**
 * The run a canvas is showing, keyed by node and by connection.
 *
 * Nodes and edges are rendered by Svelte Flow, so there is no prop path to
 * them, and writing run state into the flow's node objects would hand it a new
 * array on every live event. A reactive map read through context instead means
 * an event re-renders the one tile and the wires it is about: a tile reads its
 * own key and nothing else.
 */
export type RunOverlay = {
	nodes: SvelteMap<string, NodeRunView>;
	edges: SvelteMap<string, EdgeRunView>;
	/**
	 * Nodes edited since the run, or downstream of an edit (FEAT-p1k6ve):
	 * their badges, and the counts on the wires they feed, are from before
	 * the edit. Only the editor fills it; a replay shows a run of its own graph.
	 */
	stale: SvelteSet<string>;
};

export function createRunOverlay(): RunOverlay {
	return { nodes: new SvelteMap(), edges: new SvelteMap(), stale: new SvelteSet() };
}

/** Makes `held` hold what `next` holds, touching only the keys that changed. */
export function syncRunSet(held: Set<string>, next: ReadonlySet<string>): void {
	for (const key of [...held]) if (!next.has(key)) held.delete(key);
	for (const key of next) if (!held.has(key)) held.add(key);
}

export function setRunOverlay(overlay: RunOverlay): void {
	setContext(KEY, overlay);
}

/** Undefined on a canvas that shows no run. */
export function getRunOverlay(): RunOverlay | undefined {
	return getContext<RunOverlay | undefined>(KEY);
}

function sameView(left: object, right: object): boolean {
	const leftRecord = left as Record<string, unknown>;
	const rightRecord = right as Record<string, unknown>;
	const keys = new Set([...Object.keys(leftRecord), ...Object.keys(rightRecord)]);
	for (const key of keys) if (leftRecord[key] !== rightRecord[key]) return false;
	return true;
}

/**
 * Makes `held` say what `next` says, writing only the keys whose view changed.
 *
 * A write to a reactive map wakes whoever reads that key, so an unchanged view
 * must not be written again: that is what keeps a 200-node canvas from
 * re-rendering on every event. Returns how many keys it wrote or removed.
 */
export function syncRunViews<View extends object>(held: Map<string, View>, next: ReadonlyMap<string, View>): number {
	let writes = 0;
	for (const key of [...held.keys()]) {
		if (next.has(key)) continue;
		held.delete(key);
		writes += 1;
	}
	for (const [key, view] of next) {
		const current = held.get(key);
		if (current && sameView(current, view)) continue;
		held.set(key, view);
		writes += 1;
	}
	return writes;
}
