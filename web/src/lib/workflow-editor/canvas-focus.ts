/**
 * Puts keyboard focus on a canvas node after a sheet that showed it closes.
 *
 * A sheet hands focus back to the button that opened it, which leaves the
 * reader in the toolbar or the page header, away from the node they just
 * asked to see, and outside the editor's shortcuts. Focus moves to the node
 * only when nothing else has taken it by then: on a narrow screen the node
 * opens in a properties dialog, which focuses its own close button.
 */
export function settleFocusOnNode(nodeID: string, doc: Document = globalThis.document): void {
	const active = doc.activeElement;
	if (active && active !== doc.body && active.isConnected) return;
	doc.querySelector<HTMLElement>(`.svelte-flow__node[data-id="${CSS.escape(nodeID)}"]`)?.focus({ preventScroll: true });
}
