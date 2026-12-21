import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import {
	CHAT_WIDTH_DEFAULT,
	CHAT_WIDTH_MIN,
	DEFAULT_DOCK_LAYOUT,
	DOCK_HEIGHT_DEFAULT,
	DOCK_HEIGHT_MIN,
	LOGS_SIDE_BY_SIDE_MIN,
	LOGS_WIDTH_MIN,
	STORED_SIZE_MAX,
	clampChatWidth,
	clampDockHeight,
	logsColumnLayout,
	parseDockLayout,
	showsOneColumn,
	startChatResize,
	startDockResize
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

	it('leaves the logs at least their minimum in every dock that shows both columns', () => {
		for (const dockWidth of [CHAT_WIDTH_MIN + LOGS_WIDTH_MIN, 700, 900, 1400]) {
			expect(showsOneColumn(false, dockWidth)).toBe(false);
			for (const wanted of [0, CHAT_WIDTH_MIN, 500, 5000]) {
				expect(dockWidth - clampChatWidth(wanted, dockWidth), `${wanted} in ${dockWidth}`).toBeGreaterThanOrEqual(LOGS_WIDTH_MIN);
			}
		}
	});
});

describe('showsOneColumn', () => {
	it('shows one column at a time in a narrow window, or in a dock too narrow for both minimums', () => {
		expect(showsOneColumn(true, 1400)).toBe(true);
		expect(showsOneColumn(false, CHAT_WIDTH_MIN + LOGS_WIDTH_MIN - 1)).toBe(true);
		expect(showsOneColumn(false, CHAT_WIDTH_MIN + LOGS_WIDTH_MIN)).toBe(false);
		// Not measured yet: the window decides.
		expect(showsOneColumn(false, 0)).toBe(false);
	});
});

describe('logsColumnLayout', () => {
	it('stacks the step list over a stacked call browser in a narrow column', () => {
		expect(logsColumnLayout(0, true)).toEqual({ sideBySide: false, browser: 'stack' });
		expect(logsColumnLayout(LOGS_WIDTH_MIN, true)).toEqual({ sideBySide: false, browser: 'stack' });
		expect(logsColumnLayout(LOGS_SIDE_BY_SIDE_MIN - 1, true)).toEqual({ sideBySide: false, browser: 'split' });
	});

	it('puts the step list beside the browser from 36rem, and splits the browser only when what is left can hold it', () => {
		expect(logsColumnLayout(LOGS_SIDE_BY_SIDE_MIN, true)).toEqual({ sideBySide: true, browser: 'stack' });
		expect(logsColumnLayout(900, true)).toEqual({ sideBySide: true, browser: 'split' });
		// Without the step list (no chat) the browser has the whole column.
		expect(logsColumnLayout(LOGS_SIDE_BY_SIDE_MIN, false)).toEqual({ sideBySide: false, browser: 'split' });
		expect(logsColumnLayout(LOGS_WIDTH_MIN, false)).toEqual({ sideBySide: false, browser: 'stack' });
	});
});

describe('the resize handles', () => {
	it('start a drag on the primary button only', () => {
		let prevented = false;
		const secondary = { button: 2, clientX: 0, clientY: 0, pointerId: 1, currentTarget: null, preventDefault: () => (prevented = true) } as unknown as PointerEvent;
		expect(startDockResize(secondary, 900, 320)).toBe(false);
		expect(startChatResize(secondary, 1200, 380)).toBe(false);
		expect(prevented).toBe(false);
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

	it('caps a stored size, so a stale or hostile value never renders huge before the editor is measured', () => {
		expect(parseDockLayout(JSON.stringify({ open: true, height: 1e9, chatWidth: 99_999 }))).toEqual({ open: true, height: STORED_SIZE_MAX, chatWidth: STORED_SIZE_MAX });
		expect(parseDockLayout(JSON.stringify({ height: STORED_SIZE_MAX, chatWidth: 1999.6 }))).toMatchObject({ height: STORED_SIZE_MAX, chatWidth: STORED_SIZE_MAX });
		expect(parseDockLayout(JSON.stringify({ height: Number.MAX_VALUE }))).toMatchObject({ height: STORED_SIZE_MAX });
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
