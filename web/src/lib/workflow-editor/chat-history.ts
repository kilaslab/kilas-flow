/**
 * Recalling earlier messages in the chat input with the arrow keys, the way a
 * terminal recalls commands.
 *
 * Testing a chat flow is mostly sending the same few messages again after an
 * edit. ↑ steps back through what this session sent, newest first; ↓ steps
 * forward again and, past the newest, gives back whatever was being typed
 * before the first ↑. A draft starts recalling only with the caret at its
 * very start (an empty input included); once recalling, ↑ goes on from
 * anywhere on the first line and ↓ from anywhere on the last, so the keys
 * still move between the lines of a message that has several.
 *
 * Recalling lasts only while the recalled text is untouched. An edit makes it
 * a draft of its own: ↓ would otherwise replace it with the next message and
 * the edit would be gone, so the keys go back to moving the caret, and ↑ at
 * the very start recalls again with the edited text as the draft to return to.
 */

/** Where the input is in the history: `index` into it, or null while editing the draft. */
export type RecallState = { index: number | null; draft: string };

export const IDLE_RECALL: RecallState = { index: null, draft: '' };

export type RecallDirection = 'older' | 'newer';

/**
 * What a session can recall: the messages it sent, oldest first. A message
 * sent twice in a row is one stop, so ↑ never seems to do nothing.
 */
export function sentHistory(texts: readonly string[]): string[] {
	const history: string[] = [];
	for (const text of texts) {
		if (text !== '' && history.at(-1) !== text) history.push(text);
	}
	return history;
}

/**
 * The recall state as it stands with `current` in the input: idle once the
 * recalled message has been edited, so the edit is a draft like any other.
 */
export function settleRecall(history: readonly string[], state: RecallState, current: string): RecallState {
	if (state.index === null) return state;
	return history[state.index] === current ? state : IDLE_RECALL;
}

/**
 * Whether an arrow key recalls a message rather than moving the caret. The
 * caret has to be collapsed: ↑ at the start of a draft, or on the first line
 * of a recalled message; ↓ on the last line of a recalled message.
 */
export function recallsOnKey(
	direction: RecallDirection,
	value: string,
	selectionStart: number,
	selectionEnd: number,
	recalling: boolean
): boolean {
	if (selectionStart !== selectionEnd) return false;
	if (direction === 'older') return selectionStart === 0 || (recalling && !value.slice(0, selectionStart).includes('\n'));
	return recalling && !value.slice(selectionEnd).includes('\n');
}

/**
 * One step through the history from `state`, with `current` what the input
 * holds now. Null when there is nowhere to go, so the key keeps its ordinary
 * meaning: ↑ on the oldest message, ↓ while not recalling.
 */
export function recall(
	history: readonly string[],
	state: RecallState,
	current: string,
	direction: RecallDirection
): { state: RecallState; text: string } | null {
	if (history.length === 0) return null;
	state = settleRecall(history, state, current);
	if (direction === 'older') {
		if (state.index === null) {
			const index = history.length - 1;
			return { state: { index, draft: current }, text: history[index] };
		}
		if (state.index <= 0) return null;
		const index = Math.min(state.index, history.length) - 1;
		return { state: { index, draft: state.draft }, text: history[index] };
	}
	if (state.index === null) return null;
	if (state.index < history.length - 1) {
		const index = state.index + 1;
		return { state: { index, draft: state.draft }, text: history[index] };
	}
	return { state: IDLE_RECALL, text: state.draft };
}
