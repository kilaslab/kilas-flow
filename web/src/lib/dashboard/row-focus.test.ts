import { afterEach, describe, expect, it, vi } from 'vitest';

import { RowFocus } from './row-focus.svelte.js';

// The suite runs without a DOM, so the list is a stand-in with the few
// members RowFocus reads; e2e/tests/row-actions.spec.ts has the real one.

type Row = { isConnected: boolean; querySelector: () => { focus: () => void } | null };

function list(...rows: { name: string; menu?: boolean }[]) {
	const focused: string[] = [];
	const heading = { tabIndex: 0, focus: () => focused.push('heading') };
	const children: Row[] = rows.map(({ name, menu = true }) => ({
		isConnected: true,
		querySelector: () => (menu ? { focus: () => focused.push(name) } : null)
	}));
	const rowFocus = new RowFocus();
	rowFocus.list = { children, closest: () => ({ querySelector: () => heading }) } as unknown as HTMLElement;
	return { focused, children, rowFocus };
}

/** Closes the dialog: whether its own focus return was taken over. */
function close(rowFocus: RowFocus): boolean {
	const preventDefault = vi.fn();
	rowFocus.onCloseAutoFocus({ preventDefault } as unknown as Event);
	return preventDefault.mock.calls.length > 0;
}

afterEach(() => vi.unstubAllGlobals());

describe('focus after a row is deleted', () => {
	it.each([
		['the next row', 1, [], 'c'],
		['the row before the last one', 2, [], 'b'],
		['the nearest row left when several went', 0, [1], 'c']
	])('goes to %s', (_, index, alsoGone, expected) => {
		const { focused, children, rowFocus } = list({ name: 'a' }, { name: 'b' }, { name: 'c' });
		const after = rowFocus.leaving(index);
		for (const gone of [index, ...alsoGone]) children[gone].isConnected = false;
		after(true);
		expect(focused).toEqual([]);
		expect(close(rowFocus)).toBe(true);
		expect(focused).toEqual([expected]);
	});

	it('skips a row without a menu, and the row itself when it stays without one', () => {
		const { focused, rowFocus } = list({ name: 'a' }, { name: 'revoked now' }, { name: 'revoked before', menu: false });
		rowFocus.leaving(1)(true);
		close(rowFocus);
		expect(focused).toEqual(['a']);
	});

	it('goes to the heading when no row is left', () => {
		const { focused, children, rowFocus } = list({ name: 'a' });
		const after = rowFocus.leaving(0);
		children[0].isConnected = false;
		after(true);
		close(rowFocus);
		expect(focused).toEqual(['heading']);
	});

	it('leaves a cancelled dialog its own focus return, also after an earlier delete', () => {
		const { rowFocus } = list({ name: 'a' }, { name: 'b' });
		expect(close(rowFocus)).toBe(false);
		rowFocus.leaving(0)(true);
		expect(close(rowFocus)).toBe(true);
		expect(close(rowFocus)).toBe(false);
	});

	it('without an open dialog, moves focus only when it was lost, and leaves the next dialog alone', async () => {
		const body = {};
		const document = { body, activeElement: body as object };
		vi.stubGlobal('document', document);
		const { focused, rowFocus } = list({ name: 'a' }, { name: 'b' });
		rowFocus.leaving(0)(false);
		await vi.waitFor(() => expect(focused).toEqual(['b']));
		document.activeElement = {};
		rowFocus.leaving(0)(false);
		await new Promise((resolve) => setTimeout(resolve));
		expect(focused).toEqual(['b']);
		expect(close(rowFocus)).toBe(false);
	});
});
