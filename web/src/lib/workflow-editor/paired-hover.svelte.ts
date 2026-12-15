/**
 * Which item is under the pointer in one of a node's two data panes, so the
 * pane on the other side can mark the same item before or after the node.
 *
 * The node view and the run inspector each hold one, hand `from(side)` to a
 * pane as its hover callback and `partnerOf(side)` as what to mark.
 */
export class PairedHover {
	#hovered = $state.raw<{ side: 'in' | 'out'; lineage: string[] } | null>(null);

	/** The hover callback for the pane on `side`. */
	from(side: 'in' | 'out'): (lineage: string[] | null) => void {
		return (lineage) => {
			this.#hovered = lineage?.length ? { side, lineage } : null;
		};
	}

	/** The lineage the pane on `side` should mark: the other side's hovered row, if any. */
	partnerOf(side: 'in' | 'out'): string[] | null {
		const hovered = this.#hovered;
		return hovered && hovered.side !== side ? hovered.lineage : null;
	}

	/** Forget the hovered row, as when the run on screen changes under it. */
	clear(): void {
		this.#hovered = null;
	}
}
