import { describe, expect, it, vi } from 'vitest';

import { createRunStop } from './run-stop';

describe('stopping a run', () => {
	it('cancels the run it follows', async () => {
		const cancel = vi.fn(async () => undefined);
		const run = createRunStop(cancel);
		run.begin();
		run.named('exec-1');
		await run.stop();
		expect(cancel).toHaveBeenCalledExactlyOnceWith('exec-1');
	});

	it('keeps a stop asked for before the run has a name, and cancels it then', async () => {
		const cancel = vi.fn(async () => undefined);
		const run = createRunStop(cancel);
		run.begin();
		const stopped = run.stop();
		expect(cancel).not.toHaveBeenCalled();
		run.named('exec-2');
		await stopped;
		expect(cancel).toHaveBeenCalledExactlyOnceWith('exec-2');
	});

	// "Stopping…" stayed on the button for good: the late cancel failed unheard.
	it('says that such a late cancel failed', async () => {
		const run = createRunStop(async () => Promise.reject(new Error('502')));
		run.begin();
		const stopped = run.stop();
		run.named('exec-3');
		await expect(stopped).rejects.toThrow('502');
	});

	it('does not leave the asker waiting for a run that never started', async () => {
		const cancel = vi.fn(async () => undefined);
		const run = createRunStop(cancel);
		run.begin();
		const stopped = run.stop();
		run.ended();
		await expect(stopped).resolves.toBeUndefined();
		run.begin();
		run.named('exec-4');
		expect(cancel).not.toHaveBeenCalled();
	});
});
