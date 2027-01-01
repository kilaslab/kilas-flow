import { describe, expect, it } from 'vitest';

import { ApiError } from '#lib/api/http.js';

import { inAnyOrder } from './bulk-activate';

describe('inAnyOrder', () => {
	/** Each workflow with the one it calls, which has to be active first. */
	function server(calls: Record<string, string>) {
		const active: string[] = [];
		const change = async (id: string) => {
			if (calls[id] && !active.includes(calls[id])) throw new ApiError(422, `${id} calls ${calls[id]}`);
			active.push(id);
		};
		return { active, change };
	}

	it('comes back to a caller once what it calls is active', async () => {
		const { active, change } = server({ a: 'b', b: 'c' });
		await inAnyOrder(['a', 'b', 'c'], change);
		expect(active).toEqual(['c', 'b', 'a']);
	});

	it('activates what it can and then names the first refusal', async () => {
		const { active, change } = server({ a: 'gone', b: 'a' });
		await expect(inAnyOrder(['a', 'b', 'c'], change)).rejects.toThrow('a calls gone');
		expect(active).toEqual(['c']);
	});

	it('stops at once when it is no refusal', async () => {
		const asked: string[] = [];
		const change = async (id: string) => {
			asked.push(id);
			throw new ApiError(401, 'signed out');
		};
		await expect(inAnyOrder(['a', 'b'], change)).rejects.toThrow('signed out');
		expect(asked).toEqual(['a']);
	});
});
