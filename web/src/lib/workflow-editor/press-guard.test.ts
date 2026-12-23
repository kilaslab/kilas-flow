import { describe, expect, it } from 'vitest';

import { createPressGuard, PRESS_GUARD_MS } from './press-guard';

const POINTER = { detail: 1 };
const KEY = { detail: 0 };

function guarded() {
	let now = 10_000;
	const guard = createPressGuard(() => now);
	guard.turned(false);
	return { guard, wait: (ms: number) => (now += ms) };
}

describe('the button that is Execute and Stop', () => {
	it('takes a first press, and never the second of a double click', () => {
		const { guard } = guarded();
		expect(guard.takes(POINTER)).toBe(true);
		guard.turned(true);
		expect(guard.takes({ detail: 2 })).toBe(false);
	});

	it('takes a separate press on Stop at once: a run may have to end now', () => {
		const { guard } = guarded();
		guard.turned(true);
		expect(guard.takes(POINTER)).toBe(true);
	});

	it('does not start a run with a Stop that came just after the end', () => {
		const { guard, wait } = guarded();
		guard.turned(true);
		wait(5_000);
		guard.turned(false);
		wait(PRESS_GUARD_MS - 1);
		expect(guard.takes(POINTER)).toBe(false);
		wait(1);
		expect(guard.takes(POINTER)).toBe(true);
	});

	it('does not stop a run with a key pressed twice', () => {
		const { guard, wait } = guarded();
		expect(guard.takes(KEY)).toBe(true);
		guard.turned(true);
		wait(200);
		expect(guard.takes(KEY)).toBe(false);
		wait(PRESS_GUARD_MS);
		expect(guard.takes(KEY)).toBe(true);
	});
});
