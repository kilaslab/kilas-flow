import { describe, expect, it } from 'vitest';

import { IDLE_RECALL, recall, recallsOnKey, sentHistory, settleRecall, type RecallState } from './chat-history';

// Standalone: nothing else in the editor walks a history with the arrow keys.

/** Presses ↑ or ↓ `times` times from `state`, returning where it ends and what each step put in the input. */
function press(history: string[], state: RecallState, current: string, direction: 'older' | 'newer', times = 1) {
	const texts: string[] = [];
	for (let index = 0; index < times; index += 1) {
		const step = recall(history, state, current, direction);
		if (!step) break;
		state = step.state;
		current = step.text;
		texts.push(step.text);
	}
	return { state, current, texts };
}

describe('sentHistory', () => {
	it('keeps what was sent, oldest first, with a message sent twice in a row as one stop', () => {
		expect(sentHistory(['hello', 'hello', 'price?', 'hello', ''])).toEqual(['hello', 'price?', 'hello']);
	});
});

describe('recall', () => {
	const history = ['first', 'second', 'third'];

	it('steps back from the newest and stops at the oldest, leaving ↑ to the caret there', () => {
		const { state, texts } = press(history, IDLE_RECALL, '', 'older', 3);
		expect(texts).toEqual(['third', 'second', 'first']);
		expect(state.index).toBe(0);
		expect(recall(history, state, 'first', 'older')).toBeNull();
	});

	it('steps forward again and hands back the draft that was being typed before the first ↑', () => {
		const back = press(history, IDLE_RECALL, 'half a thought', 'older', 2);
		expect(back.current).toBe('second');
		const forward = press(history, back.state, back.current, 'newer', 2);
		expect(forward.texts).toEqual(['third', 'half a thought']);
		expect(forward.state).toEqual(IDLE_RECALL);
	});

	it('treats an edited recalled message as a draft: ↓ keeps it, ↑ recalls with it as the draft to return to', () => {
		const back = press(history, IDLE_RECALL, 'half a thought', 'older');
		expect(back.current).toBe('third');
		expect(settleRecall(history, back.state, 'third')).toBe(back.state);
		expect(settleRecall(history, back.state, 'third, edited')).toEqual(IDLE_RECALL);

		expect(recall(history, back.state, 'third, edited', 'newer')).toBeNull();
		const again = press(history, back.state, 'third, edited', 'older');
		expect(again.current).toBe('third');
		expect(press(history, again.state, again.current, 'newer').current).toBe('third, edited');
	});

	it('does nothing on ↓ while the input is not a recalled message, or with nothing sent', () => {
		expect(recall(history, IDLE_RECALL, 'draft', 'newer')).toBeNull();
		expect(recall([], IDLE_RECALL, 'draft', 'older')).toBeNull();
	});
});

describe('recallsOnKey', () => {
	it('starts recalling a draft only from its very start, so ↑ still moves the caret inside it', () => {
		expect(recallsOnKey('older', '', 0, 0, false)).toBe(true);
		expect(recallsOnKey('older', 'line one\nline two', 0, 0, false)).toBe(true);
		expect(recallsOnKey('older', 'half typed', 10, 10, false)).toBe(false);
		expect(recallsOnKey('older', 'selected', 0, 4, false)).toBe(false);
	});

	it('goes on recalling from anywhere on the first line, with the caret where the last step left it', () => {
		expect(recallsOnKey('older', 'second', 6, 6, true)).toBe(true);
		expect(recallsOnKey('older', 'line one\nline two', 12, 12, true)).toBe(false);
	});

	it('steps forward only from the last line of a recalled message', () => {
		expect(recallsOnKey('newer', 'third', 5, 5, true)).toBe(true);
		expect(recallsOnKey('newer', 'third', 2, 2, true)).toBe(true);
		expect(recallsOnKey('newer', 'line one\nline two', 3, 3, true)).toBe(false);
		expect(recallsOnKey('newer', 'my draft', 8, 8, false)).toBe(false);
	});
});
