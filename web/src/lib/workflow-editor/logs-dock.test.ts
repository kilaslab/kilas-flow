import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import {
	CHAT_WIDTH_DEFAULT,
	CHAT_WIDTH_MIN,
	DEFAULT_DOCK_LAYOUT,
	DOCK_HEIGHT_DEFAULT,
	DOCK_HEIGHT_MIN,
	LOGS_WIDTH_MIN,
	clampChatWidth,
	clampDockHeight,
	parseDockLayout
} from './logs-dock.svelte';

// The closest test is the right rail's width (rail-width.svelte.ts has none of
// its own; its clamp is three lines). The dock has two sizes that depend on
// the editor around it and a stored record that has to survive anything
// another build wrote, so both halves are pinned here.

describe('clampDockHeight', () => {
	it('keeps the dock between its minimum and 70 % of the editor', () => {
		expect(clampDockHeight(320, 900)).toBe(320);
		expect(clampDockHeight(100, 900)).toBe(DOCK_HEIGHT_MIN);
		expect(clampDockHeight(2000, 900)).toBe(630);
	});

	it('keeps the minimum in an editor too short for it, and the stored height before the editor is measured', () => {
		expect(clampDockHeight(400, 200)).toBe(DOCK_HEIGHT_MIN);
		expect(clampDockHeight(500, 0)).toBe(500);
		expect(clampDockHeight(Number.NaN, 900)).toBe(DOCK_HEIGHT_DEFAULT);
	});
});

describe('clampChatWidth', () => {
	it('keeps the chat at least 280 px and leaves the logs their minimum', () => {
		expect(clampChatWidth(380, 1200)).toBe(380);
		expect(clampChatWidth(120, 1200)).toBe(CHAT_WIDTH_MIN);
		expect(clampChatWidth(1100, 1200)).toBe(1200 - LOGS_WIDTH_MIN);
	});

	it('gives the chat its minimum in a dock too narrow for both', () => {
		expect(clampChatWidth(400, 500)).toBe(CHAT_WIDTH_MIN);
		expect(clampChatWidth(Number.POSITIVE_INFINITY, 0)).toBe(CHAT_WIDTH_DEFAULT);
	});
});

describe('parseDockLayout', () => {
	it('reads back what was stored', () => {
		expect(parseDockLayout(JSON.stringify({ open: true, height: 420, chatWidth: 460 }))).toEqual({ open: true, height: 420, chatWidth: 460 });
	});

	it('falls back field by field on anything it does not recognise', () => {
		expect(parseDockLayout(null)).toEqual(DEFAULT_DOCK_LAYOUT);
		expect(parseDockLayout('not json')).toEqual(DEFAULT_DOCK_LAYOUT);
		expect(parseDockLayout('[1,2]')).toEqual(DEFAULT_DOCK_LAYOUT);
		expect(parseDockLayout(JSON.stringify({ open: 'yes', height: 40, chatWidth: 'wide' }))).toEqual({ open: false, height: DOCK_HEIGHT_MIN, chatWidth: CHAT_WIDTH_DEFAULT });
	});
});

describe('the stored layout', () => {
	// The layout is read once, when the module loads, so each case loads a
	// fresh copy over its own storage.
	beforeEach(() => vi.resetModules());
	afterEach(() => vi.unstubAllGlobals());

	function storage(initial: Record<string, string> = {}, blocked = false) {
		const store = new Map(Object.entries(initial));
		return {
			store,
			getItem: (key: string) => {
				if (blocked) throw new Error('blocked');
				return store.get(key) ?? null;
			},
			setItem: (key: string, value: string) => {
				if (blocked) throw new Error('blocked');
				store.set(key, value);
			}
		};
	}

	it('starts from what the last page stored and writes every change back', async () => {
		const local = storage({ 'kilasflow.logs-dock': JSON.stringify({ open: true, height: 400, chatWidth: 420 }) });
		vi.stubGlobal('localStorage', local);
		const dock = await import('./logs-dock.svelte');
		expect({ ...dock.dockLayout }).toEqual({ open: true, height: 400, chatWidth: 420 });

		dock.setDockOpen(false);
		dock.setDockHeight(5000, 1000);
		dock.setChatWidth(300, 1200);
		expect(JSON.parse(local.store.get('kilasflow.logs-dock')!)).toEqual({ open: false, height: 700, chatWidth: 300 });
	});

	it('works for the session on storage that refuses to be read or written', async () => {
		vi.stubGlobal('localStorage', storage({}, true));
		const dock = await import('./logs-dock.svelte');
		expect({ ...dock.dockLayout }).toEqual(DEFAULT_DOCK_LAYOUT);
		dock.setDockOpen(true);
		expect(dock.dockLayout.open).toBe(true);
	});
});
