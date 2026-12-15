/**
 * Puts keyboard focus on a canvas node after a sheet that showed it closes.
 *
 * A sheet hands focus back to the button that opened it, which leaves the
 * reader in the toolbar or the page header, away from the node they just
 * asked to see, and outside the editor's shortcuts. Focus moves to the node
 * only when nothing else has taken it: on a narrow screen the node opens in a
 * properties dialog, which focuses its own close button.
 *
 * The sheet's close-focus hook runs while the sheet is still in the page, so
 * the button pressed in it still holds focus then: focus inside a closing
 * dialog counts as free. And the canvas draws only the nodes in view, so a
 * node the editor is still panning to has no element yet. The check runs again
 * each frame, for about a second, until the node is there to focus or
 * something else has taken focus.
 */
export function settleFocusOnNode(nodeID: string, doc: Document = globalThis.document, nextFrame: (run: () => void) => void = (run) => requestAnimationFrame(run)): void {
	let frames = 0;
	const settle = () => {
		if (!focusIsFree(doc)) return;
		const element = doc.querySelector<HTMLElement>(`.svelte-flow__node[data-id="${CSS.escape(nodeID)}"]`);
		if (element) {
			element.focus({ preventScroll: true });
			return;
		}
		if (frames++ < SETTLE_FRAMES) nextFrame(settle);
	};
	settle();
}

/** About a second at 60 frames a second, well past the editor's 200 ms pan. */
const SETTLE_FRAMES = 60;

function focusIsFree(doc: Document): boolean {
	const active = doc.activeElement;
	if (!active || active === doc.body || !active.isConnected) return true;
	return active.closest('[role="dialog"][data-state="closed"]') !== null;
}
