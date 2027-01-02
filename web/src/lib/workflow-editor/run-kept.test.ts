import { describe, expect, it } from 'vitest';

import { runKeeper } from './run-kept';

function memory(): Storage {
	const held = new Map<string, string>();
	return {
		getItem: (key: string) => held.get(key) ?? null,
		setItem: (key: string, value: string) => void held.set(key, value),
		removeItem: (key: string) => void held.delete(key)
	} as unknown as Storage;
}

describe('runKeeper', () => {
	it('keeps one run for each person and workflow', () => {
		const store = memory();
		const ayu = runKeeper('wf_1', 'ayu', () => store)!;
		ayu.write('exec_1');
		expect(runKeeper('wf_1', 'ayu', () => store)!.read()).toBe('exec_1');
		expect(runKeeper('wf_1', 'budi', () => store)!.read()).toBeNull();
		expect(runKeeper('wf_2', 'ayu', () => store)!.read()).toBeNull();
		ayu.forget();
		expect(ayu.read()).toBeNull();
	});

	it('keeps nothing where nobody says who is there, or for a workflow that is not saved', () => {
		expect(runKeeper('wf_1', null)).toBeUndefined();
		expect(runKeeper('', 'ayu')).toBeUndefined();
	});

	it('goes on without a storage that refuses', () => {
		const keeper = runKeeper('wf_1', '', () => {
			throw new Error('blocked');
		})!;
		keeper.write('exec_1');
		expect(keeper.read()).toBeNull();
		expect(() => keeper.forget()).not.toThrow();
	});
});
