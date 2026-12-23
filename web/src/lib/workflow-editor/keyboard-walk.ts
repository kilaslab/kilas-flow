import type { Document } from '#lib/api/generated/models/index.js';

/**
 * Tab through the whole canvas, drawn or not.
 *
 * Svelte Flow draws only the nodes in view, which is what keeps panning a
 * large canvas smooth, so the browser's own Tab knew nothing of the others: on
 * 300 steps it reached 65 of them and left. Here Tab follows the workflow
 * instead of the page. It goes from a step to its own buttons, to the
 * connections that leave it, and on to the next step, and a step that is out of
 * view is brought into view before it takes the focus. Past the last stop, and
 * before the first, Tab leaves the canvas as it leaves anything else.
 */
export type Stop = { kind: 'node' | 'edge'; id: string };

/**
 * Every step in the order the items go through them, each followed by the
 * connections that leave it.
 *
 * A step comes after all the steps before it, and one branch is read to its
 * end before the next one starts, in the order of the outputs. What is
 * attached to a step (its model, its memory, its tools) follows that step. Flows
 * that are not connected are read from the top down, and the sticky notes come
 * last.
 */
export function flowOrder(document: Document, annotations: ReadonlySet<string>): Stop[] {
	const nodes = document.nodes ?? [];
	const known = new Map(nodes.map((node) => [node.id, node]));
	const leaving = new Map<string, Stop[]>();
	const attached = new Map<string, string[]>();
	const next = new Map<string, { port: string; id: string }[]>();
	const entered = new Set<string>();
	const push = <T>(map: Map<string, T[]>, key: string, value: T) => {
		const held = map.get(key);
		if (held) held.push(value);
		else map.set(key, [value]);
	};
	for (const { id, kind, source, target } of document.connections ?? []) {
		if (!known.has(source.nodeId) || !known.has(target.nodeId)) continue;
		push(leaving, source.nodeId, { kind: 'edge', id });
		if (kind === 'main') {
			push(next, source.nodeId, { port: source.port, id: target.nodeId });
			entered.add(target.nodeId);
		} else {
			push(attached, target.nodeId, source.nodeId);
			entered.add(source.nodeId);
		}
	}
	const down = (left: string, right: string) => {
		const [a, b] = [known.get(left)!.position, known.get(right)!.position];
		return a.y - b.y || a.x - b.x;
	};
	const after = (id: string) => [
		...(attached.get(id) ?? []),
		...(next.get(id) ?? []).sort((left, right) => portRank(left.port) - portRank(right.port) || down(left.id, right.id)).map((entry) => entry.id)
	];

	// A depth-first walk that writes each step once everything after it is
	// written, and is then read backwards. Going through the last branch first
	// puts the first one first. Kept on a stack of its own: a chain can be longer
	// than the call stack allows.
	const seen = new Set<string>();
	const written: string[] = [];
	const visit = (root: string) => {
		if (seen.has(root)) return;
		seen.add(root);
		const stack = [{ id: root, rest: after(root) }];
		while (stack.length > 0) {
			const top = stack[stack.length - 1]!;
			const child = top.rest.pop();
			if (child === undefined) {
				written.push(top.id);
				stack.pop();
			} else if (!seen.has(child)) {
				seen.add(child);
				stack.push({ id: child, rest: after(child) });
			}
		}
	};
	const steps = nodes.map((node) => node.id).filter((id) => !annotations.has(id));
	const starts = steps.filter((id) => !entered.has(id)).sort(down);
	// A ring of steps with no way in has no start: its topmost step is one.
	const reached = new Set<string>();
	const spread = (from: string[]) => {
		const queue = [...from];
		while (queue.length > 0) {
			const id = queue.pop()!;
			if (reached.has(id)) continue;
			reached.add(id);
			queue.push(...after(id));
		}
	};
	spread(starts);
	for (const id of steps.filter((step) => !reached.has(step)).sort(down)) {
		if (reached.has(id)) continue;
		starts.push(id);
		spread([id]);
	}
	for (const id of starts.sort(down).reverse()) visit(id);

	const notes = nodes.map((node) => node.id).filter((id) => annotations.has(id));
	return [...written.reverse(), ...notes.sort(down)].flatMap((id): Stop[] => [{ kind: 'node', id }, ...(leaving.get(id) ?? [])]);
}

/** Outputs named by position ("0", "1") in that order, and the error output last. Any others go by where they lead, from the top down. */
function portRank(port: string): number {
	if (port === 'error') return Number.MAX_SAFE_INTEGER;
	const position = Number(port);
	return Number.isInteger(position) ? position : 0;
}

const ITEM = '.svelte-flow__node[data-id], .svelte-flow__edge[data-id]';
const VIEWPORT = '.svelte-flow__viewport';
/** About half a second: a tile drawn for the first time can take the focus once it was measured. */
const SETTLE_FRAMES = 30;
/** The longest a pan is waited for. One that is cut short, by the wheel or by a panel that opens, never says that it ended. */
const PAN_MS = 400;

export type WalkHost = {
	region: () => HTMLElement | null | undefined;
	stops: () => Stop[];
	/** Brings a step into view, without waiting for an animation where it is not drawn yet. */
	reveal: (nodeID: string, drawn: boolean) => Promise<void> | void;
	/** The step a connection leaves, which is where it is looked for. */
	sourceOf: (edgeID: string) => string | null;
	/** The node on its own that is selected, which is where Shift+Tab comes back to from its panel. */
	selected: () => string | null;
};

export type CanvasWalk = {
	/** Whether Tab pressed on `target` is a step of the walk. */
	owns: (target: EventTarget | null) => boolean;
	/** Takes a Tab the walk owns. Where it leaves the canvas the browser goes on from there itself. */
	tab: (event: KeyboardEvent) => void;
	/** To the first or the last step. */
	jump: (to: 'first' | 'last') => boolean;
	/** Told of each Tab pressed anywhere, before the focus moves. */
	watch: (event: KeyboardEvent) => void;
	/** Told of each focus that lands in the canvas. */
	enter: (event: FocusEvent) => void;
};

export function createCanvasWalk(host: WalkHost, nextFrame: (run: () => void) => void = (run) => requestAnimationFrame(run)): CanvasWalk {
	/** Where the focus is going while the step is still being drawn, and where it `landed` while the view still moves. */
	let going: { stop: Stop; landed: boolean } | null = null;
	let tabbed: 1 | -1 | 0 = 0;

	const stopOf = (target: EventTarget | null): Stop | null => {
		if (!(target instanceof Element)) return null;
		const actions = target.closest<HTMLElement>('[data-edge-actions]');
		if (actions) return { kind: 'edge', id: actions.dataset.edgeActions ?? '' };
		const item = target.closest<HTMLElement>(ITEM);
		if (!item || !host.region()?.contains(item)) return null;
		return { kind: item.classList.contains('svelte-flow__edge') ? 'edge' : 'node', id: item.dataset.id ?? '' };
	};
	const itemOf = ({ kind, id }: Stop) => host.region()?.querySelector<HTMLElement>(`.svelte-flow__${kind}[data-id="${CSS.escape(id)}"]`) ?? null;
	/** An item and the buttons that belong to it, in the order Tab takes them. */
	const partsOf = (stop: Stop): HTMLElement[] => {
		const item = itemOf(stop);
		if (!item) return [];
		const holder = stop.kind === 'edge' ? host.region()?.querySelector(`[data-edge-actions="${CSS.escape(stop.id)}"]`) : item;
		const inside = holder?.querySelectorAll<HTMLElement>('button:not([disabled]), a[href], [tabindex]') ?? [];
		return [item, ...[...inside].filter((element) => element.tabIndex >= 0)];
	};
	const take = (stop: Stop, direction: 1 | -1): boolean => {
		const parts = partsOf(stop);
		const part = direction > 0 ? parts[0] : parts[parts.length - 1];
		part?.focus({ preventScroll: true });
		return part !== undefined && part.ownerDocument.activeElement === part;
	};
	const same = (left: Stop | null, right: Stop | null) => left !== null && right !== null && left.kind === right.kind && left.id === right.id;

	const frame = () => new Promise<void>((done) => nextFrame(done));

	/** Focuses the stop at `index`, or the nearest one past it that can be: a wire whose port is gone is not drawn at all. */
	async function go(stops: Stop[], index: number, direction: 1 | -1): Promise<void> {
		for (let at = index; stops[at]; at += direction) {
			const stop = stops[at]!;
			const mine = { stop, landed: false };
			going = mine;
			const drawn = itemOf(stop) !== null;
			const node = stop.kind === 'node' ? stop.id : drawn ? null : host.sourceOf(stop.id);
			// In view already is the usual case, and there the focus moves within
			// the key press, as the browser's own would.
			let moving = true;
			const pan = node ? host.reveal(node, drawn) : undefined;
			const moved = Promise.race([Promise.resolve(pan), ...(pan ? [new Promise<void>((done) => setTimeout(done, PAN_MS))] : [])]).finally(() => (moving = false));
			if (!drawn) await moved;
			for (let tries = stop.kind === 'edge' ? 2 : SETTLE_FRAMES; going === mine && !take(stop, direction) && tries > 0; tries -= 1) await frame();
			if (going !== mine) return;
			if (!holds(stop)) continue;
			// As steps come into view the page puts them in order, and one that is
			// moved in it loses the focus to nothing. It gets it back.
			mine.landed = true;
			for (let still = 0; still < 2; still = moving ? 0 : still + 1) {
				await frame();
				if (going !== mine || !host.region()) return;
				if (focusIsNowhere()) take(stop, direction);
			}
			break;
		}
		going = null;
	}
	const holds = (stop: Stop) => partsOf(stop).some((part) => part === part.ownerDocument.activeElement);
	const focusIsNowhere = () => {
		const page = host.region()?.ownerDocument;
		return page !== undefined && (page.activeElement === null || page.activeElement === page.body);
	};

	/**
	 * Puts the focus on a mark at the canvas's edge, so that the browser's own
	 * Tab, still to come, goes on to whatever is next on the page.
	 */
	function leave(direction: 1 | -1): void {
		const viewport = host.region()?.querySelector(VIEWPORT);
		if (!viewport) return;
		const mark = viewport.ownerDocument.createElement('span');
		mark.tabIndex = -1;
		mark.style.outline = 'none';
		mark.addEventListener('blur', () => mark.remove(), { once: true });
		if (direction > 0) viewport.parentElement?.append(mark);
		else viewport.parentElement?.prepend(mark);
		mark.focus({ preventScroll: true });
	}

	return {
		// A step that is gone from the page while the next one is drawn leaves the focus on the page itself.
		owns: (target) => stopOf(target) !== null || (going !== null && (target === host.region() || target === host.region()?.ownerDocument.body)),
		tab(event) {
			const direction = event.shiftKey ? -1 : 1;
			// Only a Tab that the browser moves comes in from outside.
			tabbed = 0;
			const from = (going?.landed ? stopOf(event.target) : null) ?? going?.stop ?? stopOf(event.target);
			if (!from) return;
			if (!going || going.landed) {
				const parts = partsOf(from);
				const part = parts[parts.indexOf(event.target as HTMLElement) + direction];
				if (parts.includes(event.target as HTMLElement) && part) {
					event.preventDefault();
					part.focus({ preventScroll: true });
					return;
				}
			}
			const stops = host.stops();
			const at = stops.findIndex((stop) => same(stop, from));
			if (at < 0) return;
			if (!stops[at + direction]) {
				going = null;
				leave(direction);
				return;
			}
			event.preventDefault();
			void go(stops, at + direction, direction);
		},
		jump(to) {
			const stops = host.stops();
			const steps = stops.filter((stop) => stop.kind === 'node');
			const step = to === 'first' ? steps[0] : steps[steps.length - 1];
			if (!step) return false;
			void go(stops, stops.indexOf(step), 1);
			return true;
		},
		watch(event) {
			if (event.key !== 'Tab') return;
			tabbed = event.shiftKey ? -1 : 1;
			// The focus moves right after the key's listeners have run.
			setTimeout(() => (tabbed = 0));
		},
		enter(event) {
			const direction = tabbed;
			const from = event.relatedTarget;
			if (direction === 0 || (going && !going.landed) || !stopOf(event.target)) return;
			if (from instanceof Element && from.closest(VIEWPORT) && host.region()?.contains(from)) return;
			const stops = host.stops();
			const selected = direction < 0 ? host.selected() : null;
			const back = selected ? stops.findIndex((stop) => stop.kind === 'node' && stop.id === selected) : -1;
			tabbed = 0;
			// The browser lands on whatever is first or last on the page. For one that
			// is drawn out of sight it scrolls the canvas's boxes, which are not for scrolling.
			for (let box: Element | null = event.target as Element; box; box = box === host.region() ? null : box.parentElement) {
				if (box.scrollTop !== 0 || box.scrollLeft !== 0) box.scrollTo(0, 0);
			}
			void go(stops, direction > 0 ? 0 : back >= 0 ? back : stops.length - 1, back >= 0 ? 1 : direction);
		}
	};
}
