import { afterAll, beforeAll, describe, expect, it } from 'vitest';

import { settleFocusOnNode } from './canvas-focus.js';

/**
 * Where focus goes after a report sheet shows a node and closes.
 *
 * web/ has no DOM in its unit tests, so the document is a small stand-in:
 * what matters is which element holds focus when the sheet's hook runs, and
 * whether the node is focused then or on the next frame.
 */

type Fake = { focused: string | null; isConnected: boolean; closest: (selector: string) => unknown; focus: () => void };

function fakeDocument(active: 'body' | 'closing' | 'open' | 'detached' | 'canvas') {
	const node: Fake = { focused: null, isConnected: true, closest: () => null, focus: () => {} };
	const body = { isConnected: true, closest: () => null };
	const element = {
		isConnected: active !== 'detached',
		closest: (selector: string) => (selector.includes('data-state="closed"') && active === 'closing' ? {} : null)
	};
	const doc = {
		body,
		activeElement: active === 'body' ? body : (element as unknown),
		querySelector: (selector: string) => (selector === '.svelte-flow__node[data-id="n-1"]' ? node : null)
	};
	node.focus = () => {
		node.focused = 'n-1';
		doc.activeElement = node;
	};
	return { doc: doc as unknown as Document, node };
}

const realCSS = globalThis.CSS;
beforeAll(() => {
	globalThis.CSS = { escape: (value: string) => value } as unknown as typeof CSS;
});
afterAll(() => {
	globalThis.CSS = realCSS;
});

describe('settleFocusOnNode', () => {
	it('focuses the node when the pressed button is still inside the closing sheet', () => {
		const { doc, node } = fakeDocument('closing');
		settleFocusOnNode('n-1', doc, () => {});
		expect(node.focused).toBe('n-1');
	});

	it('focuses the node when focus fell to the page or a removed element', () => {
		for (const active of ['body', 'detached'] as const) {
			const { doc, node } = fakeDocument(active);
			settleFocusOnNode('n-1', doc, () => {});
			expect(node.focused).toBe('n-1');
		}
	});

	it('leaves focus where an open dialog put it', () => {
		const { doc, node } = fakeDocument('open');
		let later: (() => void) | undefined;
		settleFocusOnNode('n-1', doc, (run) => (later = run));
		later?.();
		expect(node.focused).toBeNull();
	});

	it('waits for a node the canvas has not drawn yet, while focus stays free', () => {
		const { doc, node } = fakeDocument('body');
		let drawn = false;
		const query = doc.querySelector.bind(doc);
		(doc as unknown as { querySelector: (selector: string) => unknown }).querySelector = (selector: string) => (drawn ? query(selector) : null);
		const frames: (() => void)[] = [];
		settleFocusOnNode('n-1', doc, (run) => frames.push(run));
		for (let frame = 0; frame < 5; frame++) frames.shift()?.();
		expect(node.focused).toBeNull();
		drawn = true;
		frames.shift()?.();
		expect(node.focused).toBe('n-1');
		expect(frames).toHaveLength(0);
	});

	it('stops waiting when something else takes focus', () => {
		const { doc, node } = fakeDocument('body');
		const query = doc.querySelector.bind(doc);
		let drawn = false;
		(doc as unknown as { querySelector: (selector: string) => unknown }).querySelector = (selector: string) => (drawn ? query(selector) : null);
		const frames: (() => void)[] = [];
		settleFocusOnNode('n-1', doc, (run) => frames.push(run));
		(doc as unknown as { activeElement: unknown }).activeElement = { isConnected: true, closest: () => null };
		drawn = true;
		frames.shift()?.();
		expect(node.focused).toBeNull();
		expect(frames).toHaveLength(0);
	});

	it('gives up on a node that never appears', () => {
		const { doc, node } = fakeDocument('body');
		let frames = 0;
		const queue: (() => void)[] = [];
		settleFocusOnNode('gone', doc, (run) => {
			frames++;
			queue.push(run);
		});
		while (queue.length > 0) queue.shift()?.();
		expect(node.focused).toBeNull();
		expect(frames).toBeLessThanOrEqual(60);
	});
});
