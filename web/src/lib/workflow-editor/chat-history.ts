/**
 * Recalling earlier messages in the chat input with the arrow keys, the way a
 * terminal recalls commands.
 *
 * Testing a chat flow is mostly sending the same few messages again after an
 * edit. ↑ steps back through what this session sent, newest first; ↓ steps
 * forward again and, past the newest, gives back whatever was being typed
 * before the first ↑. Only a caret at the very start (an empty input
 * included) recalls with ↑, and only a caret at the very end while recalling
 * moves forward with ↓, so the keys still move between the lines of a draft
 * that has several.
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
 * Whether an arrow key recalls a message rather than moving the caret: ↑ with
 * the caret collapsed at the start, ↓ with it collapsed at the end of a
 * recalled message.
 */
export function recallsOnKey(
	direction: RecallDirection,
	value: string,
	selectionStart: number,
	selectionEnd: number,
	recalling: boolean
): boolean {
	if (selectionStart !== selectionEnd) return false;
	if (direction === 'older') return selectionStart === 0;
	return recalling && selectionStart === value.length;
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
