// New file: nothing tested a save scheduler before. The closest, save-feedback.test.ts,
// covers pure text helpers without timers.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { AUTOSAVE_DELAY_MS, Autosave } from './autosave';

describe('Autosave', () => {
	beforeEach(() => vi.useFakeTimers());
	afterEach(() => vi.useRealTimers());

	function setup(took = true) {
		const save = vi.fn(async () => took);
		return { save, autosave: new Autosave<object>(save) };
	}

	it('saves once the edits pause, not on every one', async () => {
		const { save, autosave } = setup();
		const first = {};
		const second = {};
		autosave.schedule(first, true);
		await vi.advanceTimersByTimeAsync(AUTOSAVE_DELAY_MS - 100);
		autosave.schedule(second, true);
		await vi.advanceTimersByTimeAsync(AUTOSAVE_DELAY_MS - 100);
		expect(save).not.toHaveBeenCalled();
		await vi.advanceTimersByTimeAsync(100);
		expect(save).toHaveBeenCalledTimes(1);
		expect(save).toHaveBeenCalledWith(second);
	});

	it('does nothing while the editor is not ready to save', async () => {
		const { save, autosave } = setup();
		const draft = {};
		autosave.schedule(draft, true);
		autosave.schedule(draft, false);
		await vi.advanceTimersByTimeAsync(AUTOSAVE_DELAY_MS * 2);
		expect(save).not.toHaveBeenCalled();
	});

	it('does not send a refused draft again, and goes on after the next edit', async () => {
		const { save, autosave } = setup(false);
		const refused = {};
		autosave.schedule(refused, true);
		await vi.advanceTimersByTimeAsync(AUTOSAVE_DELAY_MS);
		expect(save).toHaveBeenCalledTimes(1);
		autosave.schedule(refused, true);
		await vi.advanceTimersByTimeAsync(AUTOSAVE_DELAY_MS * 2);
		expect(save).toHaveBeenCalledTimes(1);
		const edited = {};
		autosave.schedule(edited, true);
		await vi.advanceTimersByTimeAsync(AUTOSAVE_DELAY_MS);
		expect(save).toHaveBeenCalledTimes(2);
	});

	// The editor's effect re-schedules while the save is in flight (its
	// `saving` flips back before the outcome is known); that must not start a
	// second try of the draft the server is about to refuse.
	it('does not send a draft twice when rescheduled while its save is in flight', async () => {
		const refused = {};
		let autosave!: Autosave<object>;
		const save = vi.fn(async (draft: object) => {
			autosave.schedule(draft, false);
			autosave.schedule(draft, true);
			return false;
		});
		autosave = new Autosave<object>(save);
		autosave.schedule(refused, true);
		await vi.advanceTimersByTimeAsync(AUTOSAVE_DELAY_MS * 3);
		expect(save).toHaveBeenCalledTimes(1);
	});

	it('saves an edit made while a save was in flight, once that save ends', async () => {
		const first = {};
		const edited = {};
		let autosave!: Autosave<object>;
		const save = vi.fn(async (draft: object) => {
			if (draft === first) autosave.schedule(edited, true);
			return true;
		});
		autosave = new Autosave<object>(save);
		autosave.schedule(first, true);
		await vi.advanceTimersByTimeAsync(AUTOSAVE_DELAY_MS * 3);
		expect(save.mock.calls.map(([draft]) => draft)).toEqual([first, edited]);
	});

	// A manual Save the server refused is the same draft autosave would send.
	it('does not send a draft refused by a manual save, even when already scheduled', async () => {
		const { save, autosave } = setup();
		const refused = {};
		autosave.schedule(refused, true);
		autosave.refuse(refused);
		autosave.schedule(refused, true);
		await vi.advanceTimersByTimeAsync(AUTOSAVE_DELAY_MS * 2);
		expect(save).not.toHaveBeenCalled();
		const edited = {};
		autosave.schedule(edited, true);
		await vi.advanceTimersByTimeAsync(AUTOSAVE_DELAY_MS);
		expect(save).toHaveBeenCalledWith(edited);
	});

	it('drops a pending save when cancelled', async () => {
		const { save, autosave } = setup();
		autosave.schedule({}, true);
		autosave.cancel();
		await vi.advanceTimersByTimeAsync(AUTOSAVE_DELAY_MS * 2);
		expect(save).not.toHaveBeenCalled();
	});
});
