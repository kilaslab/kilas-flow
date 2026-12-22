import { afterEach, describe, expect, it, vi } from 'vitest';

// FEAT-npc3ge criterion 4: the right rail opens at 360 px, resizes between
// 320 and 560, and remembers the width. The module reads storage when it
// loads, so each case stubs storage first and imports a fresh copy.

function storage(initial: Record<string, string> = {}, blocked = false) {
	const store = new Map(Object.entries(initial));
	const localStorage = {
		getItem: (key: string) => {
			if (blocked) throw new Error('blocked');
			return store.get(key) ?? null;
		},
		setItem: (key: string, value: string) => {
			if (blocked) throw new Error('blocked');
			store.set(key, value);
		}
	};
	vi.stubGlobal('localStorage', localStorage);
	return store;
}

async function load() {
	vi.resetModules();
	return import('./rail-width.svelte');
}

afterEach(() => {
	vi.unstubAllGlobals();
});

describe('right rail width', () => {
	it('opens at 360 px when nothing is stored', async () => {
		const store = storage();
		expect((await load()).railWidth.px).toBe(360);
		// Opening is not a choice: nothing is remembered until a resize.
		expect(store.size).toBe(0);
	});

	it('clamps every set to 320–560 and remembers it', async () => {
		const store = storage();
		const rail = await load();
		rail.setRailWidth(900);
		expect(rail.railWidth.px).toBe(560);
		expect(store.get('kilasflow.rail.width')).toBe('560');
		rail.setRailWidth(100);
		expect(rail.railWidth.px).toBe(320);
		rail.nudgeRailWidth(16);
		expect(rail.railWidth.px).toBe(336);
		expect(store.get('kilasflow.rail.width')).toBe('336');
	});

	it('starts from the stored width, clamped, on the next load', async () => {
		storage({ 'kilasflow.rail.width': '480' });
		expect((await load()).railWidth.px).toBe(480);
		storage({ 'kilasflow.rail.width': '9999' });
		expect((await load()).railWidth.px).toBe(560);
		storage({ 'kilasflow.rail.width': 'wide' });
		expect((await load()).railWidth.px).toBe(360);
		storage({ 'kilasflow.rail.width': '400' });
		expect((await load()).railWidth.px).toBe(400);
	});

	it('still resizes for the session when storage is blocked', async () => {
		storage({}, true);
		const rail = await load();
		expect(rail.railWidth.px).toBe(360);
		rail.setRailWidth(400);
		expect(rail.railWidth.px).toBe(400);
	});
});
