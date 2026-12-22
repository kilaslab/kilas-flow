/**
 * When the canvas may pan to the selected node.
 *
 * Selecting a node opens the inspector and pans the canvas so the node is not
 * left behind it. A right click selects too, and there the pan was a bug: any
 * move of the canvas closes the node context menu, so on a node near the right
 * edge the editor's own pan closed the menu the moment it opened, and none of
 * its actions could be reached (FEAT-npc3ge). While a menu is open the pan is
 * owed instead, and paid once the menu is done with.
 */
export function createRevealGate(reveal: (nodeID: string) => void) {
	let held = false;
	let owed: string | null = null;
	return {
		/** A menu opened: the canvas stays still under it. */
		hold(): void {
			held = true;
		},
		/** Brings the node into view now, or after the menu that is open. */
		request(nodeID: string): void {
			if (held) {
				owed = nodeID;
				return;
			}
			owed = null;
			reveal(nodeID);
		},
		/**
		 * The menu closed. `pay` is false when the user is pressing or moving
		 * the canvas: a pan then would pull the target out from under the
		 * pointer. The pan stays owed, because a second right click on the same
		 * node changes no selection and so asks for nothing: its menu pays for
		 * the first. Any other selection replaces it.
		 */
		release({ pay }: { pay: boolean }): void {
			held = false;
			if (!pay) return;
			const nodeID = owed;
			owed = null;
			if (nodeID) reveal(nodeID);
		}
	};
}
