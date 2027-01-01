/** The most a list of suggestions takes of the window before it scrolls. */
const TALLEST = 192;
const NARROWEST = 224;
/** Between the list and its box, and between the list and the edge of the window. */
const GAP = 4;

export interface ListPlace {
	/** From the top of the window; null for a list that stands on `bottom`. */
	top: number | null;
	bottom: number | null;
	left: number;
	width: number;
	maxHeight: number;
}

/**
 * Where a list of suggestions goes in the window: under its box, or over it where the
 * list does not fit under it and there is more room above.
 *
 * It is worked out against the window because the panel the box is in scrolls, and would
 * cut the list off at its own edge.
 */
export function placeList(box: { top: number; bottom: number; left: number; width: number }, tall: number, view: { width: number; height: number }): ListPlace {
	const wanted = Math.min(tall, TALLEST);
	const under = view.height - box.bottom - 2 * GAP;
	const over = box.top - 2 * GAP;
	const below = under >= wanted || under >= over;
	const width = Math.min(Math.max(box.width, NARROWEST), view.width - 2 * GAP);
	return {
		top: below ? box.bottom + GAP : null,
		bottom: below ? null : view.height - box.top + GAP,
		left: Math.max(GAP, Math.min(box.left, view.width - width - GAP)),
		width,
		maxHeight: Math.max(0, Math.min(TALLEST, below ? under : over))
	};
}
