/** The longest time between the two clicks of a double click, as Windows ships it. */
const DOUBLE_CLICK_MS = 500;

/**
 * Keeps a dialog open for the second click of a double click.
 *
 * Many people double-click every button. The first click opened the dialog and
 * the second landed on its backdrop, which closed it again: the button seemed
 * to do nothing. A press outside in the first moment is that second click.
 *
 * `opened` is called when the dialog's content is on the page, `outside` wraps
 * the handler for a press outside it, and `backdrop` hears the mouse on the
 * backdrop: that second click takes no focus from the field inside. A later one
 * does, which is what stores a field that is stored as it is left.
 */
export function openingPress(now: () => number = () => performance.now()) {
	let since = -Infinity;
	const opening = () => now() - since < DOUBLE_CLICK_MS;
	return {
		opened: () => {
			since = now();
		},
		outside:
			<E extends Event>(own?: (event: E) => void) =>
			(event: E) => {
				if (opening()) event.preventDefault();
				else own?.(event);
			},
		backdrop: (event: Event) => {
			if (opening()) event.preventDefault();
		}
	};
}
