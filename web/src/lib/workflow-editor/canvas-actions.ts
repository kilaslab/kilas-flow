import { getContext, setContext } from 'svelte';

const KEY = Symbol('kilasflow.canvas-actions');

/**
 * What a node on the canvas can ask the editor to do.
 *
 * Nodes are rendered by Svelte Flow rather than by the editor's own markup, so
 * there is no prop path between them. Context carries the few actions a node
 * needs; everything else stays with the editor, which owns the document.
 *
 * Each member is a function so a node reads the current value at call time and
 * cannot capture a stale one.
 */
export type CanvasActions = {
	readOnly: () => boolean;
	/** Adds a step already connected to this output port. */
	addFrom: (nodeID: string, port: string) => void;
	/**
	 * Fills an attachment slot — an agent's model, memory or tool.
	 *
	 * Filtered by the port's kind so the picker offers only what can attach
	 * there; the tile lands under the slot already wired to it.
	 */
	addAttached: (nodeID: string, port: string, kind: string) => void;
	remove: (nodeID: string) => void;
	/** Splices a new step into this connection, between the two nodes it joins. */
	splice: (edgeID: string) => void;
	removeEdge: (edgeID: string) => void;
	/** Opens the inline rename editor on this node (F2, or a double click). */
	rename: (nodeID: string) => void;
	/** Selects the node and opens its inspector (a double click, as in n8n). */
	open: (nodeID: string) => void;
	/** Disables this node, or enables it when it is already disabled (its toolbar button). */
	toggleDisabled: (nodeID: string) => void;
	/** Whether the canvas can run a step now: the host can run, and nothing is running or previewed. */
	canRun: () => boolean;
	/** Whether this canvas runs steps at all. The run button stays, dimmed, while one is running, so it keeps the focus it was pressed with. */
	offersRun: () => boolean;
	/** Runs up to and including this node, feeding what still holds from the last run (n8n's "Execute step"). */
	runStep: (nodeID: string) => void;
	/**
	 * Whether this node is the Chat Trigger the dock's chat runs: the canvas
	 * can chat (an enabled chat trigger is on it and the host can run) and it
	 * is that trigger. Only that node offers Open chat, so a second Chat
	 * Trigger never opens a chat that runs another one.
	 */
	isChatTarget: (nodeID: string) => boolean;
	/** Opens the dock on the chat with the caret in its input: a Chat Trigger's own run action. `opener` gets focus back when Escape closes the chat. */
	openChat: (opener?: HTMLElement) => void;
	/** Pins this node's last output, or unpins it; with no output to pin it opens the pinned-data editor. */
	togglePinned: (nodeID: string) => void;
	/** Opens the pinned-data editor on this node. */
	editPinned: (nodeID: string) => void;
	/** Whether one node is selected and no more, which is when it shows its toolbar. */
	isOnlyNodeSelected: () => boolean;
	/** Whether this connection is all that is selected, which is when it shows its actions unhovered. */
	isSelectedAlone: (edgeID: string) => boolean;
	/** Writes back what was typed on a sticky note. */
	writeNote: (nodeID: string, content: string) => void;
	/** Says what a note being written holds so far; `writeNote` ends it. */
	typeNote: (nodeID: string, content: string) => void;
	/** Writes back the size a sticky note was dragged to. */
	resize: (nodeID: string, width: number, height: number) => void;
};

export function setCanvasActions(actions: CanvasActions): void {
	setContext(KEY, actions);
}

/** Undefined on a read-only canvas that never provided them, such as the replay. */
export function getCanvasActions(): CanvasActions | undefined {
	return getContext<CanvasActions | undefined>(KEY);
}
