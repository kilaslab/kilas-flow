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
 * the button pressed in it still holds focus then. Focus inside a closing
 * dialog counts as free, and the check runs once more on the next frame for
 * anything that lets focus fall to the page body as it leaves.
 */
export function settleFocusOnNode(nodeID: string, doc: Document = globalThis.document, nextFrame: (run: () => void) => void = (run) => requestAnimationFrame(run)): void {
	const settle = () => {
		if (!focusIsFree(doc)) return;
		doc.querySelector<HTMLElement>(`.svelte-flow__node[data-id="${CSS.escape(nodeID)}"]`)?.focus({ preventScroll: true });
	};
	settle();
	nextFrame(settle);
}

function focusIsFree(doc: Document): boolean {
	const active = doc.activeElement;
	if (!active || active === doc.body || !active.isConnected) return true;
	return active.closest('[role="dialog"][data-state="closed"]') !== null;
}
